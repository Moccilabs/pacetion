package workitem

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/platform/authz"
)

// The commands that fill a demo. They follow the same rules as anyone who does this by hand.

// AddItems creates work items at the end of a project, in their order, and returns their IDs.
func (s *Service) AddItems(ctx context.Context, actor authz.Actor, projectID uuid.UUID, items []NewItem) (ids []uuid.UUID, err error) {
	err = s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		rows, err := s.addMany(ctx, tx, actor, projectID, uuid.Nil, items)
		ids = make([]uuid.UUID, len(rows))
		for n, row := range rows {
			ids[n] = row.ID
		}
		return err
	})
	return ids, err
}

// AddComment adds a comment to a work item. <@ID> in the text mentions somebody.
func (s *Service) AddComment(ctx context.Context, actor authz.Actor, itemID uuid.UUID, text string) error {
	_, err := s.comment(ctx, actor, itemID.String(), text, nil)
	return err
}
