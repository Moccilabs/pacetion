package workitem

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/event"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/workitem/store"
)

// Directory answers questions of other modules about work items, inside their transactions.
type Directory struct{}

// Involved returns everyone who created a work item, has it, or has commented on it, and since when,
// whether they still see it or not. It also says when these former assignees got it. ok is false
// when there is no such work item.
func (Directory) Involved(ctx context.Context, tx pgx.Tx, workspaceID, id uuid.UUID, former ...uuid.UUID) (since map[uuid.UUID]time.Time, ok bool, err error) {
	q := store.New(tx)
	rows, err := q.ListItems(ctx, store.ListItemsParams{WorkspaceID: workspaceID, Ids: []uuid.UUID{id}})
	if err != nil || len(rows) == 0 {
		return nil, false, err
	}
	people, err := q.ListInvolved(ctx, store.ListInvolvedParams{WorkspaceID: workspaceID, ID: id, Former: former})
	since = make(map[uuid.UUID]time.Time, len(people))
	for _, person := range people {
		since[person.UserID] = person.Since
	}
	return since, true, err
}

// Numbered returns the IDs of the work items of a project with these numbers, also of archived ones.
// Numbers without a work item are missing.
func (Directory) Numbered(ctx context.Context, tx pgx.Tx, workspaceID, projectID uuid.UUID, numbers []int32) (map[int32]uuid.UUID, error) {
	rows, err := store.New(tx).ListItemsByNumber(ctx, store.ListItemsByNumberParams{WorkspaceID: workspaceID, ProjectID: projectID, Numbers: numbers})
	ids := make(map[int32]uuid.UUID, len(rows))
	for _, row := range rows {
		ids[row.Number] = row.ID
	}
	return ids, err
}

// ProjectsOf returns the project of each work item, also of archived ones.
func (Directory) ProjectsOf(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, ids []uuid.UUID) (map[uuid.UUID]uuid.UUID, error) {
	rows, err := store.New(tx).ListItems(ctx, store.ListItemsParams{WorkspaceID: workspaceID, Ids: ids})
	projects := make(map[uuid.UUID]uuid.UUID, len(rows))
	for _, row := range rows {
		projects[row.ID] = row.ProjectID
	}
	return projects, err
}

// MoveByIntegration gives a work item another status because of an event at another service, and says
// whether it did. The caller holds the project. No person stands behind the change, so there is
// nobody whose permission counts, and nobody who has seen a version. In return it leaves alone what
// people have finished: an archived work item, and one whose status has the category done.
func (s *Service) MoveByIntegration(ctx context.Context, tx pgx.Tx, id, statusID uuid.UUID, cause event.Event) (moved bool, err error) {
	c := command{tx: tx, q: store.New(tx), actor: authz.Actor{WorkspaceID: cause.WorkspaceID}}
	rows, err := c.q.LockItems(ctx, store.LockItemsParams{WorkspaceID: cause.WorkspaceID, Ids: []uuid.UUID{id}})
	if err != nil || len(rows) == 0 || rows[0].ArchivedAt != nil {
		return false, err
	}
	row := rows[0]
	categories, err := s.projects.StatusCategories(ctx, tx, row.WorkspaceID, row.ProjectID)
	if err != nil || categories[statusID] == "" || categories[row.StatusID] == "done" {
		return false, err
	}
	in := fields{StatusID: &statusID}
	changes := in.apply(&row, nil)
	if len(changes) == 0 {
		return false, nil
	}
	if row, err = s.save(ctx, c, row, nil, changes); err != nil {
		return false, err
	}
	if err := s.name(ctx, c, row.ProjectID, changes); err != nil {
		return false, err
	}
	e := changed(c.actor, row.ProjectID, row.ID, event.WorkItemUpdated, row.Version, changes).CausedBy(cause)
	e.Integration = cause.Integration
	return true, s.events.Publish(ctx, tx, e)
}

// Open returns the ID of the work item that ref stands for: an ID, or a code such as WEB-12. The
// error is a 404 when it is archived, or when the actor may not see it.
func (s *Service) Open(ctx context.Context, tx pgx.Tx, actor authz.Actor, ref string) (uuid.UUID, error) {
	id, err := s.find(ctx, tx, actor.WorkspaceID, ref)
	if err != nil {
		return uuid.Nil, err
	}
	row, _, err := s.see(ctx, tx, actor, id)
	if err == nil && row.ArchivedAt != nil {
		err = httpapi.NotFound()
	}
	return id, err
}
