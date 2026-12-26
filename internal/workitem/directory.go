package workitem

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/workitem/store"
)

// Directory answers questions of other modules about work items, inside their transactions.
type Directory struct{}

// Involved returns everyone who created a work item, has it, or has commented on it, whether they
// still see it or not. ok is false when there is no such work item.
func (Directory) Involved(ctx context.Context, tx pgx.Tx, workspaceID, id uuid.UUID) (people []uuid.UUID, ok bool, err error) {
	q := store.New(tx)
	rows, err := q.ListItems(ctx, store.ListItemsParams{WorkspaceID: workspaceID, Ids: []uuid.UUID{id}})
	if err != nil || len(rows) == 0 {
		return nil, false, err
	}
	people, err = q.ListInvolved(ctx, store.ListInvolvedParams{WorkspaceID: workspaceID, ID: id})
	return people, true, err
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
