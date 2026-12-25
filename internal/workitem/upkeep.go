package workitem

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/event"
	"github.com/Moccilabs/pacetion/internal/workitem/store"
)

// Upkeep keeps work items right when their project changes. It works inside the transactions
// of the project module, which holds the lock on the project or on the whole workspace, and
// has checked that the actor may do it. Archived items change too, because they can come back.
type Upkeep struct {
	events *event.Publisher
	users  Users
	names  Names
}

// Names is what the upkeep needs to know, so that histories can still tell what something was called.
type Names interface {
	StatusNames(ctx context.Context, tx pgx.Tx, workspaceID, projectID uuid.UUID) (map[uuid.UUID]string, error)
}

// NewUpkeep returns it.
func NewUpkeep(jobs *river.Client[pgx.Tx], users Users, names Names) *Upkeep {
	return &Upkeep{events: event.NewPublisher(jobs), users: users, names: names}
}

// CountInStatus counts the work items with a status.
func (*Upkeep) CountInStatus(ctx context.Context, tx pgx.Tx, workspaceID, projectID, statusID uuid.UUID) (int, error) {
	count, err := store.New(tx).CountInStatus(ctx, store.CountInStatusParams{WorkspaceID: workspaceID, ProjectID: projectID, StatusID: statusID})
	return int(count), err
}

// ChangeStatus gives all work items with one status another one of the same project.
func (u *Upkeep) ChangeStatus(ctx context.Context, tx pgx.Tx, actor authz.Actor, projectID, from, to uuid.UUID) error {
	rows, err := store.New(tx).ReplaceStatus(ctx, store.ReplaceStatusParams{WorkspaceID: actor.WorkspaceID, ProjectID: projectID, FromStatus: from, ToStatus: to})
	if err != nil {
		return err
	}
	names, err := u.names.StatusNames(ctx, tx, actor.WorkspaceID, projectID)
	if err != nil {
		return err
	}
	change := event.Change{Old: from, New: to, OldName: names[from], NewName: names[to]}
	events := make([]event.Event, len(rows))
	for n, row := range rows {
		events[n] = changed(actor, projectID, row.ID, event.WorkItemUpdated, row.Version, map[string]event.Change{"status_id": change})
	}
	return u.events.Publish(ctx, tx, events...)
}

// Assignees returns everyone who has a work item of the project.
func (*Upkeep) Assignees(ctx context.Context, tx pgx.Tx, workspaceID, projectID uuid.UUID) ([]uuid.UUID, error) {
	return store.New(tx).ListAssignees(ctx, store.ListAssigneesParams{WorkspaceID: workspaceID, ProjectID: projectID})
}

// Unassign takes the work items away from someone, except in some projects.
func (u *Upkeep) Unassign(ctx context.Context, tx pgx.Tx, actor authz.Actor, userID uuid.UUID, except authz.ProjectScope) error {
	if except.All {
		return nil
	}
	projects := except.Projects
	if projects == nil {
		projects = []uuid.UUID{} // NULL would match nothing
	}
	rows, err := store.New(tx).ClearAssignee(ctx, store.ClearAssigneeParams{WorkspaceID: actor.WorkspaceID, UserID: userID, ExceptProjects: projects})
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		return nil
	}
	names, err := u.users.Names(ctx, tx, []uuid.UUID{userID})
	if err != nil {
		return err
	}
	events := make([]event.Event, len(rows))
	for n, row := range rows {
		events[n] = changed(actor, row.ProjectID, row.ID, event.WorkItemUpdated, row.Version, map[string]event.Change{"assignee_id": {Old: userID, OldName: names[userID]}})
	}
	return u.events.Publish(ctx, tx, events...)
}
