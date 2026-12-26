// Package notify owns the inbox: what tells somebody that others did something which matters to
// them, and which work items they follow.
//
// Nothing calls it to notify somebody. It learns of everything from events (AD-4).
package notify

import (
	"bytes"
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

// Why somebody is notified. Nobody hears of one event twice: the first reason in this list counts.
const (
	mention    = "mention"
	assignment = "assignment"
	comment    = "comment"
	status     = "status"
)

const (
	followed = "followed"
	muted    = "muted"
)

// subject is what events call a work item.
const subject = "work_item"

// statusPause is how long somebody has to leave the status alone until the next change of it is
// a notification of its own.
const statusPause = 5 * time.Minute

// Consumer fills the inboxes. It can handle an event again, and events in any order.
func Consumer(members Members, projects Projects, items Involvement) event.Consumer {
	c := consumer{members, projects, items}
	return event.Consumer{Name: "notify.inbox", Handle: c.handle}
}

type consumer struct {
	members  Members
	projects Projects
	items    Involvement
}

func (c consumer) handle(ctx context.Context, tx pgx.Tx, e event.Event) error {
	// Nobody wants to hear of every row of an import. Who follows its work items is found out
	// when something happens to them later.
	if e.SubjectType != subject || e.ImportID != uuid.Nil {
		return nil
	}
	reasons := map[uuid.UUID]string{} // of people who are meant themselves
	news := ""                        // the reason of those who only follow
	following := []uuid.UUID{e.ActorID}
	var former []uuid.UUID
	switch e.Type {
	case event.WorkItemCreated, event.WorkItemUpdated:
		assignee, assigned := e.Changes["assignee_id"]
		for _, id := range ids(assignee.New) {
			reasons[id] = assignment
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
				reasons[id] = mention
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
			if reasons[id] == "" {
				reasons[id] = news
			}
		}
	}
	delete(reasons, e.ActorID)
	return c.tell(ctx, tx, e, reasons)
}

// tell adds one notification for each of these people who may see the project now.
func (c consumer) tell(ctx context.Context, tx pgx.Tx, e event.Event, reasons map[uuid.UUID]string) error {
	if len(reasons) == 0 {
		return nil
	}
	// Always in the same order, so that two events never wait for each other.
	people := slices.SortedFunc(maps.Keys(reasons), func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	roles, err := c.members.Roles(ctx, tx, e.WorkspaceID, people...)
	if err != nil {
		return err
	}
	q := store.New(tx)
	var told []uuid.UUID
	for _, id := range people {
		role, ok := roles[id]
		if !ok {
			continue
		}
		person, err := c.projects.WithAccess(ctx, tx, authz.Actor{UserID: id, WorkspaceID: e.WorkspaceID, Role: role})
		if err != nil {
			return err
		}
		if !authz.Can(person, authz.ProjectView, authz.Resource{WorkspaceID: e.WorkspaceID, ProjectID: e.ProjectID}) {
			continue
		}
		if err := q.LockInbox(ctx, store.LockInboxParams{WorkspaceID: e.WorkspaceID, UserID: id}); err != nil {
			return err
		}
		changed, err := add(ctx, q, e, id, reasons[id])
		if err != nil {
			return err
		}
		if changed {
			told = append(told, id)
		}
	}
	return event.AnnounceInboxChanged(ctx, tx, e.WorkspaceID, told...)
}

// add tells one person of an event, and reports whether their inbox is different now.
func add(ctx context.Context, q *store.Queries, e event.Event, userID uuid.UUID, reason string) (bool, error) {
	var actor *uuid.UUID
	if e.ActorID != uuid.Nil {
		actor = &e.ActorID
	}
	if reason == status {
		rows, err := q.LockStatusNotifications(ctx, store.LockStatusNotificationsParams{WorkspaceID: e.WorkspaceID, WorkItemID: e.SubjectID, UserID: userID, ActorID: actor})
		if err != nil {
			return false, err
		}
		if slices.ContainsFunc(rows, func(n store.Notification) bool { return covers(n, e.ID) }) {
			return false, nil
		}
		for _, n := range rows {
			if n.ReadAt == nil && n.DoneAt == nil && n.SnoozedUntil == nil && near(n, e.ID) {
				if bytes.Compare(e.ID[:], n.EventID[:]) < 0 {
					n.EventID = e.ID // the jobs of two events ran in the other order
				} else {
					n.LastEventID = e.ID
				}
				return true, q.StretchNotification(ctx, store.StretchNotificationParams{WorkspaceID: n.WorkspaceID, ID: n.ID, EventID: n.EventID, LastEventID: n.LastEventID})
			}
		}
	}
	id, err := uuid.NewV7()
	if err != nil {
		return false, err
	}
	params := store.CreateNotificationParams{
		ID: id, WorkspaceID: e.WorkspaceID, UserID: userID, ProjectID: e.ProjectID, WorkItemID: e.SubjectID, ActorID: actor, Reason: reason, EventID: e.ID,
	}
	if about := ids(e.Changes["comment_id"].New); len(about) > 0 {
		params.CommentID = &about[0]
	}
	added, err := q.CreateNotification(ctx, params)
	return added > 0, err
}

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
