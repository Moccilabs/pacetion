package notify

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/Moccilabs/pacetion/internal/notify/store"
	"github.com/Moccilabs/pacetion/internal/platform/authz"
)

const (
	// SlackQueue has the direct messages, so that waiting for Slack never takes the place of other jobs.
	SlackQueue = "slack"
	// slackPatience is how long a message is tried while Slack is down. The inbox has it anyway.
	slackPatience = 24 * time.Hour
	// maxSlackPause is the longest time between two attempts.
	maxSlackPause = 5 * time.Minute
	// finishTime is what is left to store what became of a message when the server stops.
	finishTime = 5 * time.Second
)

// What became of a direct message. See migrations/00028_slack.sql.
const (
	slackWaiting = "waiting"
	slackSending = "sending"
	slackSent    = "sent"
	slackDropped = "dropped"
)

// SlackConnection is what somebody who chooses their notifications has to know about it.
type SlackConnection struct {
	Account string // such as acme.slack.com, or empty without a connection
	Works   bool   // false when it has to be connected again
}

// SlackConnections knows which workspaces have connected Slack.
type SlackConnections interface {
	Slack(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID) (SlackConnection, error)
}

// SlackMessage is what a direct message says. None of it is formatted, whatever signs are in it.
type SlackMessage struct {
	Lead   string // who did what
	Item   string // the code and the title, which lead to URL
	URL    string
	Detail string // one more line, or empty
}

// SlackResult is what became of a message that had to go out.
type SlackResult struct {
	Sent bool
	// Again means that nothing was sent, and that it may work later.
	Again bool
	// After is how long Slack wants to be left alone, if it has said so.
	After time.Duration
	// Err is why it was not sent, for the log: it never has a secret in it. It is nil when that is
	// nothing special, such as for somebody who is not in Slack.
	Err error
}

// WriteSlack writes a message right before it goes out. It returns nil if it may not go out any more.
type WriteSlack func(ctx context.Context) (*SlackMessage, error)

// Slack sends direct messages.
type Slack interface {
	SlackConnections
	Send(ctx context.Context, workspaceID, userID uuid.UUID, write WriteSlack) SlackResult
}

// DropSlack gives up on every direct message of a workspace that has not gone out: the connection
// has ended, and a new one starts with new notifications.
func DropSlack(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID) error {
	return store.New(tx).DropSlack(ctx, workspaceID)
}

type slackArgs struct {
	WorkspaceID    uuid.UUID `json:"workspace_id"`
	NotificationID uuid.UUID `json:"notification_id"`
}

func (slackArgs) Kind() string { return "notify.slack" }

// InsertOpts implements river.JobArgsWithInsertOpts. The message gives up on its own after
// slackPatience.
func (slackArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: SlackQueue, MaxAttempts: 1000}
}

func queueSlack(ctx context.Context, tx pgx.Tx, workspaceID, notificationID uuid.UUID) error {
	_, err := river.ClientFromContext[pgx.Tx](ctx).InsertTx(ctx, tx, slackArgs{WorkspaceID: workspaceID, NotificationID: notificationID}, nil)
	return err
}

// slackWorker sends one direct message, and never the same one twice. It is marked before it goes
// out. When nobody knows afterwards whether it arrived, because the server was killed or the answer
// got lost, it is not sent again: Slack only lets an app look for it that may read conversations,
// which this one may not, and the inbox has it.
type slackWorker struct {
	river.WorkerDefaults[slackArgs]
	Jobs
}

// NextRetry implements river.Worker: after 1 second, 16 seconds, 81 seconds and so on.
func (w *slackWorker) NextRetry(job *river.Job[slackArgs]) time.Time {
	pause := maxSlackPause
	if n := time.Duration(job.Attempt); n < 5 {
		pause = min(pause, n*n*n*n*time.Second)
	}
	return time.Now().Add(pause)
}

func (w *slackWorker) Work(ctx context.Context, job *river.Job[slackArgs]) error {
	workspaceID, id := job.Args.WorkspaceID, job.Args.NotificationID
	var userID uuid.UUID
	var message *SlackMessage
	if err := w.DB.InWorkspace(ctx, workspaceID, func(tx pgx.Tx) error {
		q := store.New(tx)
		row, err := q.LockForSlack(ctx, store.LockForSlackParams{WorkspaceID: workspaceID, ID: id, Patience: slackPatience})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		userID = row.UserID
		switch {
		case row.SlackState == slackSending && row.SlackJob != nil && *row.SlackJob == job.ID:
			slog.WarnContext(ctx, "a direct message in Slack was interrupted and is not sent again", "notification_id", id)
			return q.SetSlackState(ctx, store.SetSlackStateParams{WorkspaceID: workspaceID, ID: id, State: slackDropped})
		case row.SlackState != slackWaiting:
			return nil
		}
		if !row.IsLate {
			if message, err = w.write(ctx, tx, workspaceID, row.UserID, row.SlackReason, id); err != nil {
				return err
			}
		}
		if message == nil {
			return q.SetSlackState(ctx, store.SetSlackStateParams{WorkspaceID: workspaceID, ID: id, State: slackDropped})
		}
		return q.SetSlackState(ctx, store.SetSlackStateParams{WorkspaceID: workspaceID, ID: id, State: slackSending, Job: &job.ID})
	}); err != nil {
		return fmt.Errorf("write a direct message: %w", err)
	}
	if message == nil {
		return nil
	}

	result := w.Slack.Send(ctx, workspaceID, userID, func(ctx context.Context) (*SlackMessage, error) { return w.rewrite(ctx, workspaceID, id, job.ID) })
	state := slackDropped
	switch {
	case result.Sent:
		state = slackSent
	case result.Again:
		state = slackWaiting
	case result.Err != nil:
		slog.WarnContext(ctx, "a direct message in Slack was not sent", "notification_id", id, "error", result.Err)
	}
	// The message may have gone out while the server stops, so this does not end with ctx. If it fails
	// anyway, the message still counts as being sent, and the next attempt gives up.
	finishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), finishTime)
	defer cancel()
	if err := w.DB.InWorkspace(finishCtx, workspaceID, func(tx pgx.Tx) error {
		return store.New(tx).FinishSlack(finishCtx, store.FinishSlackParams{WorkspaceID: workspaceID, ID: id, State: state, Job: job.ID})
	}); err != nil {
		return fmt.Errorf("store what became of a direct message: %w", err)
	}
	switch {
	case state != slackWaiting:
		return nil
	case result.After > 0:
		return river.JobSnooze(result.After)
	}
	return result.Err
}

// rewrite writes the message once more: whoever got it may have lost access while Slack answered
// something else. It returns nil when it is no longer for this job to send, because the notification is
// gone, or has become news again, which another job sends.
func (w *slackWorker) rewrite(ctx context.Context, workspaceID, id uuid.UUID, jobID int64) (message *SlackMessage, err error) {
	err = w.DB.InWorkspace(ctx, workspaceID, func(tx pgx.Tx) error {
		row, err := store.New(tx).LockForSlack(ctx, store.LockForSlackParams{WorkspaceID: workspaceID, ID: id, Patience: slackPatience})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil || row.SlackState != slackSending || row.SlackJob == nil || *row.SlackJob != jobID {
			return err
		}
		message, err = w.write(ctx, tx, workspaceID, row.UserID, row.SlackReason, id)
		return err
	})
	return message, err
}

// write returns what the message says, or nil when the person may not or does not want to know it at
// this moment, or knows it already.
func (w *slackWorker) write(ctx context.Context, tx pgx.Tx, workspaceID, userID uuid.UUID, kind string, id uuid.UUID) (*SlackMessage, error) {
	_, slug, timezone, ok, err := w.Members.About(ctx, tx, workspaceID)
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
	if err != nil || !all[userID].of(kind).Slack {
		return nil, err
	}
	actor, err := w.Projects.WithAccess(ctx, tx, authz.Actor{UserID: userID, WorkspaceID: workspaceID, Role: role})
	if err != nil {
		return nil, err
	}
	about, err := w.Reader.ToSlack(ctx, tx, actor, []string{kind}, id)
	if err != nil || about == nil {
		return nil, err
	}
	_, chosen, err := w.Users.Contact(ctx, tx, userID)
	if err != nil {
		return nil, err
	}
	if chosen != "" {
		timezone = chosen
	}
	m := slackMessage(*about, today(timezone), w.Links.subject(slug, *about))
	return &m, nil
}

// slackMessage says who did what to which work item. What people have written, such as a comment, is
// left out: Slack keeps a message, also after somebody has lost access.
func slackMessage(u Unread, today time.Time, address string) SlackMessage {
	lead, detail := words(u, today)
	switch u.Kind {
	case mention, comment, assignment:
		detail = ""
	}
	return SlackMessage{Lead: lead, Item: u.item(), URL: address, Detail: detail}
}
