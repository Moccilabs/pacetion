package workitem

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/event"
	"github.com/Moccilabs/pacetion/internal/workitem/store"
)

// Upkeep keeps work items right when their project changes. It works inside the transactions
// of the modules project and planning, which hold the lock on the project or on the whole workspace, and
// have checked that the actor may do it. Archived items change too, because they can come back.
type Upkeep struct {
	events   *event.Publisher
	users    Users
	projects Surroundings
	texts    TextRemover
}

// Surroundings is what the upkeep needs to know about projects. project.Directory explains the
// methods.
type Surroundings interface {
	StatusNames(ctx context.Context, tx pgx.Tx, workspaceID, projectID uuid.UUID) (map[uuid.UUID]string, error)
	StatusCategories(ctx context.Context, tx pgx.Tx, workspaceID, projectID uuid.UUID) (map[uuid.UUID]string, error)
	HoldArchived(ctx context.Context, tx pgx.Tx, workspaceID, projectID uuid.UUID) (identifier string, archived bool, err error)
}

// TextRemover deletes the descriptions.
type TextRemover interface {
	Delete(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, ownerType string, ownerIDs []uuid.UUID) error
}

// NewUpkeep returns it.
func NewUpkeep(jobs *river.Client[pgx.Tx], users Users, projects Surroundings, texts TextRemover) *Upkeep {
	return &Upkeep{events: event.NewPublisher(jobs), users: users, projects: projects, texts: texts}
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
	names, err := u.projects.StatusNames(ctx, tx, actor.WorkspaceID, projectID)
	if err != nil {
		return err
	}
	categories, err := u.projects.StatusCategories(ctx, tx, actor.WorkspaceID, projectID)
	if err != nil {
		return err
	}
	change := event.Change{
		Old: from, New: to, OldName: names[from], NewName: names[to], OldCategory: categories[from], NewCategory: categories[to],
	}
	events := make([]event.Event, len(rows))
	for n, row := range rows {
		events[n] = changed(actor, projectID, row.ID, event.WorkItemUpdated, row.Version, map[string]event.Change{"status_id": change})
	}
	return u.events.Publish(ctx, tx, events...)
}

// ClearCycle takes all work items out of a cycle that is about to be deleted.
func (u *Upkeep) ClearCycle(ctx context.Context, tx pgx.Tx, actor authz.Actor, projectID, cycleID uuid.UUID, name string) error {
	rows, err := store.New(tx).ClearCycle(ctx, store.ClearCycleParams{WorkspaceID: actor.WorkspaceID, ProjectID: projectID, CycleID: cycleID})
	if err != nil {
		return err
	}
	events := make([]event.Event, len(rows))
	for n, row := range rows {
		events[n] = changed(actor, projectID, row.ID, event.WorkItemUpdated, row.Version, map[string]event.Change{"cycle_id": {Old: cycleID, OldName: name}})
	}
	return u.events.Publish(ctx, tx, events...)
}

// MoveUnfinished puts everything that is not completed in one cycle into another one, or out of
// any if to is nil, because of an event. It returns how many work items these were, without
// archived ones: those go along, so that they are not in a completed cycle when they come back.
func (u *Upkeep) MoveUnfinished(ctx context.Context, tx pgx.Tx, actor authz.Actor, projectID, from uuid.UUID, fromName string, to *uuid.UUID, toName string, cause event.Event) (moved int, err error) {
	categories, err := u.projects.StatusCategories(ctx, tx, actor.WorkspaceID, projectID)
	if err != nil {
		return 0, err
	}
	done := []uuid.UUID{} // NULL would match nothing
	for id, category := range categories {
		if category == "done" {
			done = append(done, id)
		}
	}
	rows, err := store.New(tx).MoveUnfinished(ctx, store.MoveUnfinishedParams{
		WorkspaceID: actor.WorkspaceID, ProjectID: projectID, FromCycle: from, ToCycle: to, Done: done,
	})
	if err != nil {
		return 0, err
	}
	change := event.Change{Old: from, New: to, OldName: fromName}
	if to != nil {
		change.NewName = toName
	}
	events := make([]event.Event, len(rows))
	for n, row := range rows {
		events[n] = changed(actor, projectID, row.ID, event.WorkItemUpdated, row.Version, map[string]event.Change{"cycle_id": change}).CausedBy(cause)
		if !row.Archived {
			moved++
		}
	}
	return moved, u.events.Publish(ctx, tx, events...)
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

// deleteBatch is how many work items one transaction deletes for good.
const deleteBatch = 100

// DeleteExpired deletes some of the work items for good that were archived longer than the
// retention ago, and says whether there may be more. What remains of each is an event with its
// code. The sub-tasks that stay lose their parent in a new version, with an event without an actor.
func (u *Upkeep) DeleteExpired(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID) (more bool, err error) {
	q := store.New(tx)
	projectID, err := q.FindExpired(ctx, store.FindExpiredParams{WorkspaceID: workspaceID, Retention: retention})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	identifier, _, err := u.projects.HoldArchived(ctx, tx, workspaceID, projectID)
	if err != nil {
		return false, err
	}
	rows, err := q.LockExpired(ctx, store.LockExpiredParams{WorkspaceID: workspaceID, ProjectID: projectID, Retention: retention, MaxRows: deleteBatch})
	if err != nil {
		return false, err
	}
	ids, events := make([]uuid.UUID, len(rows)), make([]event.Event, len(rows))
	for n, row := range rows {
		ids[n] = row.ID
		events[n] = event.Event{
			WorkspaceID: workspaceID, ProjectID: projectID, Type: event.WorkItemDeleted, SubjectType: subject, SubjectID: row.ID,
			Changes: map[string]event.Change{"code": {Old: code(identifier, row.Number)}},
		}
	}
	orphans, err := q.ClearParents(ctx, store.ClearParentsParams{WorkspaceID: workspaceID, ProjectID: projectID, Ids: ids})
	if err != nil {
		return false, err
	}
	for _, row := range orphans {
		// Only the code: the title of the parent is deleted for good.
		change := event.Change{Old: row.ParentID, OldName: code(identifier, row.ParentNumber)}
		events = append(events, changed(authz.Actor{WorkspaceID: workspaceID}, projectID, row.ID, event.WorkItemUpdated, row.Version, map[string]event.Change{"parent_id": change}))
	}
	if err := u.delete(ctx, tx, q, workspaceID, ids); err != nil {
		return false, err
	}
	return true, u.events.Publish(ctx, tx, events...)
}

// DeleteSome deletes some of the work items of a project that is deleted for good, and says
// whether there are more. The event about the project stands for them.
func (u *Upkeep) DeleteSome(ctx context.Context, tx pgx.Tx, workspaceID, projectID uuid.UUID) (more bool, err error) {
	q := store.New(tx)
	ids, err := q.LockSome(ctx, store.LockSomeParams{WorkspaceID: workspaceID, ProjectID: projectID, MaxRows: deleteBatch})
	if err != nil {
		return false, err
	}
	return len(ids) == deleteBatch, u.delete(ctx, tx, q, workspaceID, ids)
}

// delete removes work items with everything that belongs to them. Labels, links and comments
// go with the row.
func (u *Upkeep) delete(ctx context.Context, tx pgx.Tx, q *store.Queries, workspaceID uuid.UUID, ids []uuid.UUID) error {
	if len(ids) == 0 {
		return nil
	}
	if err := q.DeleteItems(ctx, store.DeleteItemsParams{WorkspaceID: workspaceID, Ids: ids}); err != nil {
		return err
	}
	if err := u.texts.Delete(ctx, tx, workspaceID, subject, ids); err != nil {
		return err
	}
	return event.Forget(ctx, tx, ids...)
}
