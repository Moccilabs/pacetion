package project

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
)

// The commands that fill a demo. They follow the same rules as anyone who does this by hand.

// AddProject creates a project that everyone in the workspace sees, and returns its ID.
func (s *Service) AddProject(ctx context.Context, actor authz.Actor, name, identifier, description string, leadID uuid.UUID) (uuid.UUID, error) {
	visibility := Open
	p, err := s.create(ctx, actor, settings{
		Name: &name, Identifier: &identifier, Description: &description, Visibility: &visibility, Lead: httpapi.Optional[uuid.UUID]{Sent: true, Value: &leadID},
	})
	return p.ID, err
}

// AddLabel creates a label of a group, area or type, and returns its ID.
func (s *Service) AddLabel(ctx context.Context, actor authz.Actor, group, name, color string) (uuid.UUID, error) {
	label, err := s.createLabel(ctx, actor, labelFields{Group: group, Name: name, Color: color})
	return label.ID, err
}

// StatusIDs returns the statuses that a project has, in their order.
func (s *Service) StatusIDs(ctx context.Context, workspaceID, projectID uuid.UUID) (ids []uuid.UUID, err error) {
	err = s.db.InWorkspace(ctx, workspaceID, func(tx pgx.Tx) (err error) {
		ids, _, err = Directory{}.Statuses(ctx, tx, workspaceID, projectID)
		return err
	})
	return ids, err
}
