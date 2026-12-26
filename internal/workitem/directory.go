package workitem

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/platform/authz"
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
