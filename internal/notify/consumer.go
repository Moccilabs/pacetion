// Package notify owns the inbox: what tells somebody that others did something which matters to
// them, and which work items they follow.
//
// Nothing calls it to notify somebody. It learns of everything from events (AD-4).
package notify

import (
	"bytes"
	"cmp"
	"context"
	"maps"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/notify/store"
	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/event"
)

// Members is what this module needs to know about workspaces.
type Members interface {
	// About returns the name, the part of the URL and the timezone of a workspace. ok is false when
	// it is archived.
	About(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID) (name, slug, timezone string, ok bool, err error)
	// Roles returns the roles of the users, without those who are not in the workspace.
	Roles(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, userIDs ...uuid.UUID) (map[uuid.UUID]authz.Role, error)
	// IDs returns all workspaces. It works outside of them.
	IDs(ctx context.Context, tx pgx.Tx) ([]uuid.UUID, error)
}

// Projects is what this module needs to know about projects.
type Projects interface {
	// WithAccess returns the actor with the projects they may see and lead.
	WithAccess(ctx context.Context, tx pgx.Tx, actor authz.Actor) (authz.Actor, error)
	// Archived returns the archived projects, which the inbox shows nothing of.
	Archived(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID) ([]uuid.UUID, error)
}

// Involvement is what this module needs to know about the people of a work item.
type Involvement interface {
	// Involved returns everyone who created a work item, has it, or has commented on it, and since
	// when. It also returns these former assignees, who may have nothing to do with it any more.
	// ok is false when there is no such work item.
	Involved(ctx context.Context, tx pgx.Tx, workspaceID, id uuid.UUID, former ...uuid.UUID) (since map[uuid.UUID]time.Time, ok bool, err error)
}

// Why somebody is notified, which is also the kind that they can turn off (see kinds). Nobody hears
// of one event twice: in each channel, the first reason in this list counts that is on there.
const (
	mention    = "mention"
	assignment = "assignment"
	comment    = "comment"
	status     = "status"
	dueDate    = "due_date" // a reminder, which no event causes
	cycleEnds  = "cycle"    // the same about a cycle
)

const (
	followed = "followed"
	muted    = "muted"
)

// statusPause is how long somebody has to leave the status alone until the next change of it is
// a notification of its own.
const statusPause = 5 * time.Minute

// Consumer fills the inboxes, and queues emails if the installation sends any, and direct messages
// where Slack is connected. It can handle an event again, and events in any order.
func Consumer(members Members, projects Projects, items Involvement, sendsEmail bool, slack SlackConnections) event.Consumer {
	c := consumer{teller{members, projects, byEmail{sendsEmail}, bySlack{slack}}, items}
	return event.Consumer{Name: "notify.inbox", Wants: wants, Only: only, Handle: c.handle}
}

// only are the changes of a work item that somebody may hear of. What else changes, such as the
// cycle of everything that is left when one is completed, costs nothing here.
var only = map[event.Type][]string{event.WorkItemUpdated: {"assignee_id", "status_id"}}

// wants leaves out imports: nobody wants to hear of every row. Who follows their work items is found
// out when something happens to them later.
func wants(t event.Type, imported bool) bool {
	switch t {
	case event.WorkItemCreated, event.WorkItemUpdated, event.CommentCreated, event.CommentUpdated, event.WorkItemMentioned, event.PageMentioned:
		return !imported
	}
	return false
}

type consumer struct {
	teller
	items Involvement
}

func (c consumer) handle(ctx context.Context, tx pgx.Tx, e event.Event) error {
	reasons := map[uuid.UUID][]string{} // of people who are meant themselves
	if e.Type == event.PageMentioned || e.Type == event.WorkItemMentioned {
		// Nobody follows a page, and being mentioned is no reason to follow a work item. So only those who
		// are mentioned hear of it.
		for _, id := range ids(e.Changes["mentioned_ids"].New) {
			reasons[id] = []string{mention}
		}
		delete(reasons, e.ActorID)
		about := notice{WorkspaceID: e.WorkspaceID, ProjectID: e.ProjectID, EventID: e.ID, ActorID: actorOf(e)}
		if e.Type == event.PageMentioned {
			about.PageID = &e.SubjectID
		} else {
			about.WorkItemID = &e.SubjectID
		}
		return c.tell(ctx, tx, about, reasons)
	}
	news := "" // the reason of those who only follow
	following := []uuid.UUID{e.ActorID}
	var former []uuid.UUID
	switch e.Type {
	case event.WorkItemCreated, event.WorkItemUpdated:
		assignee, assigned := e.Changes["assignee_id"]
		for _, id := range ids(assignee.New) {
			reasons[id] = append(reasons[id], assignment)
		}
		if _, ok := e.Changes["status_id"]; ok && e.Type == event.WorkItemUpdated {
			news = status
		}
		if news == "" && !assigned {
			return nil
		}
		// Changing a work item is no reason to follow it. Having had it is one.
		former, following = ids(assignee.Old), ids(assignee.New)
	case event.CommentCreated, event.CommentUpdated:
		mentioned := e.Changes["mentioned_ids"]
		before := ids(mentioned.Old)
		for _, id := range ids(mentioned.New) {
			if !slices.Contains(before, id) {
				reasons[id] = append(reasons[id], mention)
			}
		}
		if e.Type == event.CommentCreated {
			news = comment
		}
	default:
		return nil
	}

	since, ok, err := c.items.Involved(ctx, tx, e.WorkspaceID, e.SubjectID, former...)
	if err != nil || !ok {
		return err
	}
	for _, id := range following {
		// Meanwhile somebody else may have the work item, or the comment is deleted.
		if _, ok := since[id]; !ok && id != uuid.Nil {
			since[id] = e.CreatedAt
		}
	}
	// The row may come long after somebody began to follow, and numbers count from that day.
	follow := store.FollowItemParams{WorkspaceID: e.WorkspaceID, WorkItemID: e.SubjectID}
	for id, at := range since {
		follow.UserIds, follow.Since = append(follow.UserIds, id), append(follow.Since, at)
	}
	q := store.New(tx)
	if err := q.FollowItem(ctx, follow); err != nil {
		return err
	}
	if news != "" {
		followers, err := q.ListFollowers(ctx, store.ListFollowersParams{WorkspaceID: e.WorkspaceID, WorkItemID: e.SubjectID})
		if err != nil {
			return err
		}
		for _, id := range followers {
			reasons[id] = append(reasons[id], news)
		}
	}
	delete(reasons, e.ActorID)
	about := notice{WorkspaceID: e.WorkspaceID, ProjectID: e.ProjectID, WorkItemID: &e.SubjectID, EventID: e.ID, ActorID: actorOf(e)}
	if comments := ids(e.Changes["comment_id"].New); len(comments) > 0 {
		about.CommentID = &comments[0]
	}
	return c.tell(ctx, tx, about, reasons)
}

func actorOf(e event.Event) *uuid.UUID {
	if e.ActorID == uuid.Nil {
		return nil
	}
	return &e.ActorID
}

// notice is what one notification is about.
type notice struct {
	WorkspaceID, ProjectID uuid.UUID
	// One of them. Only the reminder that a cycle ends is about a cycle, and only a mention can be about a page.
	WorkItemID, CycleID, PageID *uuid.UUID
	// EventID is the event, or stands for something that nobody did. Nobody hears of it twice.
	EventID            uuid.UUID
	ActorID, CommentID *uuid.UUID
	DueDate            *time.Time // only of a reminder
}

// teller adds notifications.
type teller struct {
	members      Members
	projects     Projects
	email, slack channel
}

// tell adds one notification for each of these people who may see the project now, and has not
// turned all of their reasons off. The most important one comes first.
func (t teller) tell(ctx context.Context, tx pgx.Tx, about notice, reasons map[uuid.UUID][]string) error {
	if len(reasons) == 0 {
		return nil
	}
	// Always in the same order, so that two events never wait for each other.
	people := slices.SortedFunc(maps.Keys(reasons), func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	roles, err := t.members.Roles(ctx, tx, about.WorkspaceID, people...)
	if err != nil {
		return err
	}
	q := store.New(tx)
	settings, err := loadSettings(ctx, q, about.WorkspaceID, people...)
	if err != nil {
		return err
	}
	toEmail, err := t.email.isOpen(ctx, tx, about.WorkspaceID)
	if err != nil {
		return err
	}
	toSlack, err := t.slack.isOpen(ctx, tx, about.WorkspaceID)
	if err != nil {
		return err
	}
	var told []uuid.UUID
	for _, id := range people {
		role, ok := roles[id]
		if !ok {
			continue
		}
		wanted := settings[id].choose(reasons[id])
		if !toEmail {
			wanted.Email = ""
		}
		if !toSlack {
			wanted.Slack = ""
		}
		if wanted == (delivery{}) {
			continue
		}
		person, err := t.projects.WithAccess(ctx, tx, authz.Actor{UserID: id, WorkspaceID: about.WorkspaceID, Role: role})
		if err != nil {
			return err
		}
		if !authz.Can(person, authz.ProjectView, authz.Resource{WorkspaceID: about.WorkspaceID, ProjectID: about.ProjectID}) {
			continue
		}
		if err := q.LockInbox(ctx, store.LockInboxParams{WorkspaceID: about.WorkspaceID, UserID: id}); err != nil {
			return err
		}
		notificationID, err := add(ctx, q, about, id, wanted)
		if err != nil {
			return err
		}
		if notificationID == uuid.Nil {
			continue
		}
		if wanted.InApp != "" {
			told = append(told, id)
		}
		if wanted.Email != "" {
			if err := t.email.queue(ctx, tx, about.WorkspaceID, id, notificationID); err != nil {
				return err
			}
		}
		if wanted.Slack != "" {
			if err := t.slack.queue(ctx, tx, about.WorkspaceID, id, notificationID); err != nil {
				return err
			}
		}
	}
	return event.AnnounceInboxChanged(ctx, tx, about.WorkspaceID, told...)
}

// add tells one person of something, and returns the ID of the notification, or uuid.Nil if they have
// known it already.
func add(ctx context.Context, q *store.Queries, about notice, userID uuid.UUID, wanted delivery) (uuid.UUID, error) {
	reason := cmp.Or(wanted.InApp, wanted.Email, wanted.Slack)
	var emailReason, slackReason *string
	if wanted.Email != "" {
		emailReason = &wanted.Email
	}
	if wanted.Slack != "" {
		slackReason = &wanted.Slack
	}
	// One that also says something else, in another channel, stands for its own event only.
	if reason == status && isStatus(emailReason) && isStatus(slackReason) {
		rows, err := q.LockStatusNotifications(ctx, store.LockStatusNotificationsParams{WorkspaceID: about.WorkspaceID, WorkItemID: *about.WorkItemID, UserID: userID, ActorID: about.ActorID})
		if err != nil {
			return uuid.Nil, err
		}
		if slices.ContainsFunc(rows, func(n store.Notification) bool { return covers(n, about.EventID) }) {
			return uuid.Nil, nil
		}
		for _, n := range rows {
			if n.ReadAt == nil && n.DoneAt == nil && n.SnoozedUntil == nil && n.InApp == (wanted.InApp != "") && isStatus(n.EmailReason) && isStatus(n.SlackReason) && near(n, about.EventID) {
				if bytes.Compare(about.EventID[:], n.EventID[:]) < 0 {
					n.EventID = about.EventID // the jobs of two events ran in the other order
				} else {
					n.LastEventID = about.EventID
				}
				return n.ID, q.StretchNotification(ctx, store.StretchNotificationParams{
					WorkspaceID: n.WorkspaceID, ID: n.ID, EventID: n.EventID, LastEventID: n.LastEventID, EmailReason: emailReason, SlackReason: slackReason,
				})
			}
		}
	}
	id, err := uuid.NewV7()
	if err != nil {
		return uuid.Nil, err
	}
	added, err := q.CreateNotification(ctx, store.CreateNotificationParams{
		ID: id, WorkspaceID: about.WorkspaceID, UserID: userID, ProjectID: about.ProjectID, WorkItemID: about.WorkItemID, CycleID: about.CycleID, PageID: about.PageID, CommentID: about.CommentID, ActorID: about.ActorID,
		Reason: reason, EventID: about.EventID, DueDate: about.DueDate, InApp: wanted.InApp != "", EmailReason: emailReason, SlackReason: slackReason,
	})
	if err != nil || added == 0 {
		return uuid.Nil, err
	}
	return id, nil
}

// isStatus reports whether a channel says that the status has changed, or nothing.
func isStatus(reason *string) bool { return reason == nil || *reason == status }

// covers reports whether a notification already stands for an event. The IDs of events grow with time.
func covers(n store.Notification, eventID uuid.UUID) bool {
	return bytes.Compare(n.EventID[:], eventID[:]) <= 0 && bytes.Compare(eventID[:], n.LastEventID[:]) <= 0
}

// near reports whether an event happened shortly before or after those of a notification.
func near(n store.Notification, eventID uuid.UUID) bool {
	at := when(eventID)
	return at.Before(when(n.LastEventID).Add(statusPause)) && at.After(when(n.EventID).Add(-statusPause))
}

// when returns the time in the ID of an event.
func when(id uuid.UUID) time.Time { return time.Unix(id.Time().UnixTime()) }

// ids returns the IDs in a value of an event: one, a list, or none.
func ids(value any) (found []uuid.UUID) {
	values, ok := value.([]any)
	if !ok {
		values = []any{value}
	}
	for _, v := range values {
		text, _ := v.(string)
		if id, err := uuid.Parse(text); err == nil {
			found = append(found, id)
		}
	}
	return found
}
