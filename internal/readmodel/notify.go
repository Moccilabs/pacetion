package readmodel

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/readmodel/store"
)

// Directory answers questions of other modules, inside their transactions.
type Directory struct{}

// WaitingNotification is one that an email has to be sent about.
type WaitingNotification struct {
	ID   uuid.UUID
	Kind string // its reason
	At   time.Time
}

// UnreadNotification is what an email says about a notification.
type UnreadNotification struct {
	ID          uuid.UUID
	Kind        string
	InApp       bool
	Actor       string // empty when the account is gone, or when nobody did it
	Code, Title string
	Comment     string     // how it begins
	DueDate     *time.Time // of the work item, or for a reminder the date that it is about
	From, To    string     // names of statuses
	Completed   bool
}

// Unread returns what waits for an email to the actor about one of these kinds, is still unread and
// may be seen by them now, the latest first: all of it, and the content of the first ones.
func (Directory) Unread(ctx context.Context, tx pgx.Tx, actor authz.Actor, kinds []string, limit int) ([]WaitingNotification, []UnreadNotification, error) {
	q := store.New(tx)
	scope := authz.Scope(actor, authz.ProjectView)
	found, err := q.ListForEmail(ctx, store.ListForEmailParams{
		WorkspaceID: actor.WorkspaceID, UserID: actor.UserID, Reasons: filled(kinds), AllProjects: scope.All, Projects: filled(scope.Projects), Retention: retention,
	})
	if err != nil || len(found) == 0 {
		return nil, nil, err
	}
	waiting := make([]WaitingNotification, len(found))
	first := []uuid.UUID{}
	for n, row := range found {
		waiting[n] = WaitingNotification{ID: row.ID, Kind: row.Reason, At: row.ShownAt}
		if n < limit {
			first = append(first, row.ID)
		}
	}
	rows, err := q.ListNotifications(ctx, store.ListNotificationsParams{
		WorkspaceID: actor.WorkspaceID, UserID: actor.UserID, AllProjects: scope.All, Projects: filled(scope.Projects), ForEmail: true, Only: first, MaxRows: int32(limit),
	})
	if err != nil {
		return nil, nil, err
	}
	bodies, err := toNotifications(ctx, q, actor, rows)
	if err != nil {
		return nil, nil, err
	}
	unread := make([]UnreadNotification, len(rows))
	for n, row := range rows {
		body := bodies[n]
		u := UnreadNotification{ID: row.ID, Kind: row.Reason, InApp: row.InApp, Actor: row.ActorName, Code: body.WorkItem.Code, Title: body.WorkItem.Title, DueDate: row.DueDate}
		if row.RemindsOf != nil {
			u.DueDate = row.RemindsOf
		}
		if body.Comment != nil {
			u.Comment = body.Comment.Excerpt
		}
		if body.Status != nil {
			u.From, u.To, u.Completed = body.Status.From, body.Status.To, body.Status.Completed
		}
		unread[n] = u
	}
	return waiting, unread, nil
}

// DueItem is a work item that is due and not completed.
type DueItem struct {
	ID, ProjectID, AssigneeID uuid.UUID
	DueDate                   time.Time // the start of that day in UTC
	Timezone                  string    // of the assignee, or of the workspace until they have chosen one
}

// DueItems returns what is due in these days, is not completed or archived, and has an assignee. It
// does not say whether they may still see it.
func (Directory) DueItems(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, first, last time.Time) ([]DueItem, error) {
	rows, err := store.New(tx).ListDueItems(ctx, store.ListDueItemsParams{
		WorkspaceID: workspaceID, FirstDay: pgtype.Date{Time: first, Valid: true}, LastDay: pgtype.Date{Time: last, Valid: true},
	})
	items := make([]DueItem, len(rows))
	for n, row := range rows {
		items[n] = DueItem{ID: row.ID, ProjectID: row.ProjectID, AssigneeID: row.AssigneeID, DueDate: row.DueDate.Time, Timezone: row.Timezone}
	}
	return items, err
}
