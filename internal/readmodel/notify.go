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

// UnreadNotification is what an email or a direct message says about a notification.
type UnreadNotification struct {
	ID          uuid.UUID
	Kind        string
	InApp       bool
	Actor       string     // or the service that did it; empty when the account is gone, or when nobody did it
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

// Member is somebody in the workspace, and whether Slack knows them.
type Member struct {
	ID          uuid.UUID
	Name, Email string
	// LookedUp is false until Slack was asked about this address.
	LookedUp, Matched bool
}

// Everyone returns the addresses of all members.
func (Directory) Everyone(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID) (map[uuid.UUID]string, error) {
	rows, err := store.New(tx).ListEveryone(ctx, workspaceID)
	emails := make(map[uuid.UUID]string, len(rows))
	for _, row := range rows {
		emails[row.ID] = row.Email
	}
	return emails, err
}

// SlackPeople returns the next members by name. after is the last one of the page before, or nil.
func (Directory) SlackPeople(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, after *uuid.UUID, limit int) ([]Member, error) {
	rows, err := store.New(tx).ListSlackPeople(ctx, store.ListSlackPeopleParams{WorkspaceID: workspaceID, After: after, MaxRows: int32(limit)})
	members := make([]Member, len(rows))
	for n, row := range rows {
		members[n] = Member(row)
	}
	return members, err
}

// integrationNames has what people call the services that events name.
var integrationNames = map[string]string{"github": "GitHub"}

// Unread returns what waits for an email to the actor about one of these kinds, is still unread and
// may be seen by them now, the latest first: all of it, and the content of the first ones.
func (Directory) Unread(ctx context.Context, tx pgx.Tx, actor authz.Actor, kinds []string, limit int) ([]WaitingNotification, []UnreadNotification, error) {
	q := store.New(tx)
	scope := authz.Scope(actor, authz.ProjectView)
	found, err := q.ListToSend(ctx, store.ListToSendParams{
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
	unread, err := contents(ctx, q, actor, first, "email")
	return waiting, unread, err
}

// ToSlack returns the content of a notification that is meant for a direct message to the actor, if it is
// about one of these kinds, still unread, and may be seen by them now. Otherwise it returns nil.
func (Directory) ToSlack(ctx context.Context, tx pgx.Tx, actor authz.Actor, kinds []string, id uuid.UUID) (*UnreadNotification, error) {
	q := store.New(tx)
	scope := authz.Scope(actor, authz.ProjectView)
	found, err := q.ListToSend(ctx, store.ListToSendParams{
		WorkspaceID: actor.WorkspaceID, UserID: actor.UserID, Reasons: filled(kinds), AllProjects: scope.All, Projects: filled(scope.Projects), Retention: retention, InSlack: &id,
	})
	if err != nil || len(found) == 0 {
		return nil, err
	}
	unread, err := contents(ctx, q, actor, []uuid.UUID{id}, "slack")
	if err != nil || len(unread) == 0 {
		return nil, err
	}
	return &unread[0], nil
}

// contents returns what these notifications say in a channel, the latest first.
func contents(ctx context.Context, q *store.Queries, actor authz.Actor, ids []uuid.UUID, channel string) ([]UnreadNotification, error) {
	scope := authz.Scope(actor, authz.ProjectView)
	rows, err := q.ListNotifications(ctx, store.ListNotificationsParams{
		WorkspaceID: actor.WorkspaceID, UserID: actor.UserID, AllProjects: scope.All, Projects: filled(scope.Projects), Channel: channel, Only: ids, MaxRows: int32(len(ids)),
	})
	if err != nil {
		return nil, err
	}
	bodies, err := toNotifications(ctx, q, actor, rows)
	if err != nil {
		return nil, err
	}
	unread := make([]UnreadNotification, len(rows))
	for n, row := range rows {
		body := bodies[n]
		u := UnreadNotification{ID: row.ID, Kind: row.Reason, InApp: row.InApp, Actor: row.ActorName, Project: row.Identifier, DueDate: row.DueDate}
		if row.Integration != "" {
			u.Actor = integrationNames[row.Integration]
		}
		if body.WorkItem != nil {
			u.Code, u.Title = body.WorkItem.Code, body.WorkItem.Title
		}
		if body.Page != nil {
			u.PageID, u.Title = &body.Page.ID, body.Page.Title
			if u.Title == "" {
				u.Title = untitled
			}
		}
		if body.Cycle != nil {
			u.Title, u.Open = body.Cycle.Name, body.Cycle.OpenCount
		}
		if row.RemindsOf != nil {
			u.DueDate = row.RemindsOf
		}
		if body.Comment != nil {
			u.Comment = body.Comment.Excerpt
		}
		u.Described = body.InDescription
		if body.Status != nil {
			u.From, u.To, u.Completed = body.Status.From, body.Status.To, body.Status.Completed
		}
		unread[n] = u
	}
	return unread, nil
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

// EndingCycle is a cycle that somebody still has work items in.
type EndingCycle struct {
	ID, ProjectID, AssigneeID uuid.UUID
	EndsOn                    time.Time // the start of the last day in UTC
	Timezone                  string    // of the assignee, or of the workspace until they have chosen one
}

// EndingCycles returns the cycles that end in these days and are not completed, once for each person
// who has work items in them that are not completed or archived. It does not say whether they may
// still see them.
func (Directory) EndingCycles(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, first, last time.Time) ([]EndingCycle, error) {
	rows, err := store.New(tx).ListEndingCycles(ctx, store.ListEndingCyclesParams{
		WorkspaceID: workspaceID, FirstDay: pgtype.Date{Time: first, Valid: true}, LastDay: pgtype.Date{Time: last, Valid: true},
	})
	cycles := make([]EndingCycle, len(rows))
	for n, row := range rows {
		cycles[n] = EndingCycle{ID: row.ID, ProjectID: row.ProjectID, AssigneeID: row.AssigneeID, EndsOn: row.EndsOn.Time, Timezone: row.Timezone}
	}
	return cycles, err
}
