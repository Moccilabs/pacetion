package notify

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"html/template"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"

	"github.com/Moccilabs/pacetion/internal/notify/store"
	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/mail"
)

const (
	// emailDelay is how long somebody has to read a notification before an email tells them.
	// email.html and the text name it too.
	emailDelay = 5 * time.Minute
	// emailPatience is how long an email is tried when the mail server does not take it.
	emailPatience = 24 * time.Hour
	// maxRetryPause is the longest time between two attempts, and so how late an email arrives after
	// the mail server is back.
	maxRetryPause = 30 * time.Minute
	// maxListed is how many notifications an email shows. It only counts the others.
	maxListed = 20
)

// Mailer sends one email.
type Mailer interface {
	Send(ctx context.Context, m mail.Message) error
}

// Reader finds what needs the tables of several modules.
type Reader interface {
	// Unread returns what waits for an email to the actor about one of these kinds, is still unread
	// and may be seen by them now, the latest first: all of it, and the content of the first ones.
	Unread(ctx context.Context, tx pgx.Tx, actor authz.Actor, kinds []string, limit int) ([]Waiting, []Unread, error)
	// ToSlack returns the content of a notification that waits for a direct message to the actor. It is
	// nil unless it is about one of these kinds, still unread, and may be seen by them now.
	ToSlack(ctx context.Context, tx pgx.Tx, actor authz.Actor, kinds []string, id uuid.UUID) (*Unread, error)
	// DueItems returns the work items that are due in these days, not completed, and have an assignee.
	DueItems(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, first, last time.Time) ([]DueItem, error)
	// EndingCycles returns the cycles that end in these days and are not completed, once for each
	// person who has work items in them that are not completed.
	EndingCycles(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, first, last time.Time) ([]EndingCycle, error)
}

// Waiting is a notification that an email is about.
type Waiting struct {
	ID   uuid.UUID
	Kind string
	At   time.Time
}

// Unread is the content of a notification.
type Unread struct {
	ID          uuid.UUID
	Kind        string
	InApp       bool
	Actor       string     // empty when the account is gone, or for a reminder
	PageID      *uuid.UUID // of the page, when it is about one
	Code, Title string     // of the work item, or only the name of a cycle or a page
	Project     string     // its identifier
	Open        int        // how many work items the recipient still has in a cycle
	Comment     string     // how it begins
	Described   bool       // for a mention that is in the description of the work item
	DueDate     *time.Time // of the work item, or for a reminder the date that it is about
	From, To    string     // names of statuses
	Completed   bool
}

type emailArgs struct {
	WorkspaceID uuid.UUID `json:"workspace_id"`
	UserID      uuid.UUID `json:"user_id"`
}

func (emailArgs) Kind() string { return "notify.email" }

// InsertOpts implements river.JobArgsWithInsertOpts. The first notification starts the clock, and
// the email takes along whatever arrives until then. When only younger ones are left, it waits for
// the oldest of these. Each notification gives up on its own, after emailPatience, so the job itself
// has no reason to.
func (emailArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{ScheduledAt: time.Now().Add(emailDelay), MaxAttempts: 1000, UniqueOpts: river.UniqueOpts{ByArgs: true, ByState: unfinished}}
}

// queueEmail makes sure that an email will be sent to somebody. It needs their LockInbox: whoever
// holds it knows whether the job that is there now has already looked for the last time.
func queueEmail(ctx context.Context, tx pgx.Tx, workspaceID, userID uuid.UUID) error {
	_, err := river.ClientFromContext[pgx.Tx](ctx).InsertTx(ctx, tx, emailArgs{WorkspaceID: workspaceID, UserID: userID}, nil)
	return err
}

// emailWorker sends one email about everything that somebody has not read.
type emailWorker struct {
	river.WorkerDefaults[emailArgs]
	Jobs
}

// NextRetry implements river.Worker: after 1 second, 16 seconds, 81 seconds and so on.
func (w *emailWorker) NextRetry(job *river.Job[emailArgs]) time.Time {
	pause := maxRetryPause
	if n := time.Duration(job.Attempt); n < 7 {
		pause = n * n * n * n * time.Second
	}
	return time.Now().Add(pause)
}

func (w *emailWorker) Work(ctx context.Context, job *river.Job[emailArgs]) error {
	if w.Mailer == nil {
		return river.JobCancel(errors.New("SMTP is no longer configured"))
	}
	workspaceID, userID := job.Args.WorkspaceID, job.Args.UserID
	inbox := store.LockInboxParams{WorkspaceID: workspaceID, UserID: userID}
	var l *letter
	var until time.Time
	var wait time.Duration
	if err := w.DB.InWorkspace(ctx, workspaceID, func(tx pgx.Tx) (err error) {
		q := store.New(tx)
		if err := q.LockInbox(ctx, inbox); err != nil {
			return err
		}
		if err := q.GiveUpEmails(ctx, store.GiveUpEmailsParams{WorkspaceID: workspaceID, UserID: userID, Age: emailPatience}); err != nil {
			return err
		}
		if l, err = w.write(ctx, tx, workspaceID, userID); err != nil {
			return err
		}
		if err := q.KeepEmails(ctx, store.KeepEmailsParams{WorkspaceID: workspaceID, UserID: userID, Ids: l.ids()}); err != nil {
			return err
		}
		if len(l.ids()) == 0 {
			_, err := river.JobCompleteTx[*riverpgxv5.Driver](ctx, tx, job)
			return err
		}
		if until, err = q.GetClock(ctx); err != nil {
			return err
		}
		// The one that started the clock may have been read since. The latest comes first.
		wait = emailDelay - until.Sub(l.Waiting[len(l.Waiting)-1].At)
		return nil
	}); err != nil {
		return fmt.Errorf("write the email: %w", err)
	}
	if len(l.ids()) == 0 {
		return nil
	}
	if wait > 0 {
		return river.JobSnooze(wait)
	}
	message, err := l.message()
	if err != nil {
		return fmt.Errorf("write the email: %w", err)
	}
	if err := w.Mailer.Send(ctx, message); err != nil {
		return err
	}
	// When this fails, the email goes out again. That is better than one that never does.
	return w.DB.InWorkspace(ctx, workspaceID, func(tx pgx.Tx) error {
		q := store.New(tx)
		if err := q.LockInbox(ctx, inbox); err != nil {
			return err
		}
		if err := q.FinishEmails(ctx, store.FinishEmailsParams{WorkspaceID: workspaceID, UserID: userID, Ids: l.ids(), Until: until}); err != nil {
			return err
		}
		if _, err := river.JobCompleteTx[*riverpgxv5.Driver](ctx, tx, job); err != nil {
			return err
		}
		// What arrived meanwhile found this job, and queued none of its own.
		more, err := q.AwaitsEmail(ctx, store.AwaitsEmailParams{WorkspaceID: workspaceID, UserID: userID})
		if err != nil || !more {
			return err
		}
		return queueEmail(ctx, tx, workspaceID, userID)
	})
}

// letter is what an email says.
type letter struct {
	To, Workspace, Slug string
	Today               time.Time // where the recipient is, as the start of that day in UTC
	Waiting             []Waiting
	Listed              []Unread
	links               *Links
	target              unsubscribeTarget
}

func (l *letter) ids() []uuid.UUID {
	ids := []uuid.UUID{}
	if l != nil {
		for _, w := range l.Waiting {
			ids = append(ids, w.ID)
		}
	}
	return ids
}

// write collects what the recipient may see at this moment. It returns nil when there is nobody to
// write to.
func (w *emailWorker) write(ctx context.Context, tx pgx.Tx, workspaceID, userID uuid.UUID) (*letter, error) {
	name, slug, timezone, ok, err := w.Members.About(ctx, tx, workspaceID)
	if err != nil || !ok {
		return nil, err
	}
	roles, err := w.Members.Roles(ctx, tx, workspaceID, userID)
	if err != nil {
		return nil, err
	}
	role, ok := roles[userID]
	if !ok {
		return nil, nil
	}
	all, err := loadSettings(ctx, store.New(tx), workspaceID, userID)
	if err != nil {
		return nil, err
	}
	actor, err := w.Projects.WithAccess(ctx, tx, authz.Actor{UserID: userID, WorkspaceID: workspaceID, Role: role})
	if err != nil {
		return nil, err
	}
	waiting, listed, err := w.Reader.Unread(ctx, tx, actor, all[userID].emailed(), maxListed)
	if err != nil {
		return nil, err
	}
	email, chosen, err := w.Users.Contact(ctx, tx, userID)
	if err != nil {
		return nil, err
	}
	if chosen != "" {
		timezone = chosen
	}
	l := &letter{
		To: email, Workspace: name, Slug: slug, Today: today(timezone), Waiting: waiting, Listed: listed,
		links: w.Links, target: unsubscribeTarget{WorkspaceID: workspaceID, UserID: userID},
	}
	for _, kind := range kinds {
		if slices.ContainsFunc(waiting, func(w Waiting) bool { return w.Kind == kind.Name }) {
			l.target.Kinds = append(l.target.Kinds, kind.Name)
		}
	}
	return l, nil
}

// message returns the email. Its ID is the same whenever the same is sent again, so that mail
// programs show it once. With something new in it, it is another email.
func (l *letter) message() (mail.Message, error) {
	d := l.data()
	var html bytes.Buffer
	if err := emailHTML.Execute(&html, d); err != nil {
		return mail.Message{}, err
	}
	sum := sha256.New()
	for _, w := range l.Waiting {
		sum.Write(w.ID[:])
		sum.Write(binary.BigEndian.AppendUint64(nil, uint64(w.At.UnixMicro())))
	}
	return mail.Message{
		To: l.To, Subject: d.Title, Text: d.text(), HTML: html.String(), Unsubscribe: l.links.unsubscribe(l.target),
		ID: "notifications." + hex.EncodeToString(sum.Sum(nil)[:16]),
	}, nil
}

//go:embed email.html
var emailSource string

var emailHTML = template.Must(template.New("email").Parse(emailSource))

type emailData struct {
	Title    string
	Entries  []emailEntry
	More     int
	Inbox    string
	Stops    []emailStop
	Settings string
}

// emailEntry is one notification: what happened, to which work item, cycle or page, and one more line.
type emailEntry struct{ Lead, Item, Detail, URL string }

// emailStop is a link that turns off emails about one kind.
type emailStop struct{ Name, URL string }

func (l *letter) data() emailData {
	total := len(l.Waiting)
	d := emailData{Title: fmt.Sprintf("%d unread notifications in %s", total, l.Workspace), More: total - len(l.Listed), Inbox: l.links.inbox(l.Slug), Settings: l.links.settings(l.Slug)}
	if total == 1 {
		d.Title = "1 unread notification in " + l.Workspace
	}
	for _, u := range l.Listed {
		lead, detail := words(u, l.Today)
		d.Entries = append(d.Entries, emailEntry{Lead: lead, Item: u.item(), Detail: detail, URL: l.links.about(l.Slug, u)})
	}
	for _, kind := range l.target.Kinds {
		target := l.target
		target.Kinds = []string{kind}
		d.Stops = append(d.Stops, emailStop{Name: stopNames[kind], URL: l.links.unsubscribe(target)})
	}
	return d
}

// stopNames is what the email calls the kinds.
var stopNames = map[string]string{mention: "mentions", assignment: "assignments", status: "status changes", comment: "comments", dueDate: "due dates", cycleEnds: "cycle reminders"}

// item names what a notification is about: a work item by its code and title, or a cycle.
func (u Unread) item() string { return strings.TrimSpace(u.Code + " " + u.Title) }

// words says the same as the inbox: what happened, and a line about it that can be empty.
func words(u Unread, today time.Time) (lead, detail string) {
	actor := u.Actor
	if actor == "" {
		actor = "Someone"
	}
	switch u.Kind {
	case mention:
		if u.PageID != nil {
			return actor + " mentioned you in a page", ""
		}
		if u.Described {
			return actor + " mentioned you in a description", ""
		}
		return actor + " mentioned you", u.Comment
	case comment:
		return actor + " commented", u.Comment
	case assignment:
		if u.DueDate != nil {
			detail = "Due " + date(*u.DueDate, today)
		}
		return actor + " assigned you", detail
	case status:
		switch {
		case u.Completed:
			return actor + " completed", "Marked as done"
		case u.From == u.To && u.To != "":
			return actor + " changed status", "Back to " + u.To
		case u.To != "":
			return actor + " changed status", u.From + " → " + u.To
		}
		return actor + " changed status", ""
	case dueDate:
		if u.DueDate != nil {
			return "Due " + soon(*u.DueDate, today), ""
		}
	case cycleEnds:
		detail = fmt.Sprintf("You have %d open work items in it", u.Open)
		if u.Open == 1 {
			detail = "You have 1 open work item in it"
		}
		if u.DueDate != nil {
			return "Cycle ends " + soon(*u.DueDate, today), detail
		}
	}
	return "Something changed", ""
}

// today returns the day that it is in a timezone, as the start of that day in UTC.
func today(timezone string) time.Time {
	at, err := time.LoadLocation(timezone)
	if err != nil {
		at = time.UTC
	}
	year, month, day := time.Now().In(at).Date()
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}

// soon returns "tomorrow", "today", or the same as date.
func soon(day, today time.Time) string {
	switch {
	case day.Equal(today.AddDate(0, 0, 1)):
		return "tomorrow"
	case day.Equal(today):
		return "today"
	}
	return date(day, today)
}

// date returns "25 Nov", or "4 Jan 2027" when that is another year.
func date(day, today time.Time) string {
	if day.Year() == today.Year() {
		return day.Format("2 Jan")
	}
	return day.Format("2 Jan 2006")
}

// text says the same as email.html, for mail programs without HTML.
func (d emailData) text() string {
	var b strings.Builder
	line := func(parts ...string) { b.WriteString(strings.Join(parts, "") + "\n") }
	line(d.Title, "\n")
	for _, e := range d.Entries {
		line(e.Lead)
		line(e.Item)
		if e.Detail != "" {
			line(e.Detail)
		}
		line(e.URL, "\n")
	}
	if d.More > 0 {
		line(fmt.Sprintf("and %d more\n", d.More))
	}
	line("Open inbox: ", d.Inbox, "\n")
	line("You get this email because these notifications stayed unread for 5 minutes.\n")
	for _, stop := range d.Stops {
		line("Stop emails about ", stop.Name, ": ", stop.URL)
	}
	line("Choose what you get: ", d.Settings)
	return b.String()
}
