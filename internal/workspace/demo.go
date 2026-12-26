package workspace

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/event"
	"github.com/Moccilabs/pacetion/internal/platform/timezone"
	"github.com/Moccilabs/pacetion/internal/workspace/store"
)

// joinedDemo stands in the event of somebody who is in a workspace because it is a demo.
const joinedDemo = "demo"

// DemoInput describes the workspace of a demo.
type DemoInput struct {
	ID                   uuid.UUID
	Name, Slug, Timezone string
	OwnerID              uuid.UUID
	Members              map[uuid.UUID]authz.Role // everyone but the owner
}

// AddDemo creates the workspace of a demo with everyone who belongs to it. tx is inside that
// workspace, and has created the accounts.
func (s *Service) AddDemo(ctx context.Context, tx pgx.Tx, in DemoInput) error {
	q := store.New(tx)
	if err := q.EnterDemo(ctx); err != nil {
		return err
	}
	if !timezone.Valid(in.Timezone) {
		in.Timezone = timezone.UTC
	}
	if _, err := s.add(ctx, tx, in.OwnerID, store.CreateWorkspaceParams{
		ID: in.ID, Name: in.Name, Slug: in.Slug, UseCases: []string{}, Timezone: in.Timezone, IsDemo: true,
	}); err != nil {
		return explainSlugTaken(err)
	}
	for userID, role := range in.Members {
		id, err := uuid.NewV7()
		if err != nil {
			return err
		}
		if _, err := q.AddMember(ctx, store.AddMemberParams{ID: id, WorkspaceID: in.ID, UserID: userID, Role: string(role)}); err != nil {
			return err
		}
		if err := s.publishMember(ctx, tx, event.MemberJoined, in.ID, userID, userID, map[string]event.Change{"role": {New: role}, "via": {New: joinedDemo}}); err != nil {
			return err
		}
	}
	return nil
}

// PurgeDemo deletes the workspace of a demo with everything in it, and its files soon after. Any
// other workspace stays, whatever its ID says: the database refuses to delete it. tx is inside the
// workspace. One that is gone already is no error.
func (s *Service) PurgeDemo(ctx context.Context, tx pgx.Tx, id uuid.UUID) error {
	q := store.New(tx)
	if err := q.EnterDemo(ctx); err != nil {
		return err
	}
	purged, err := q.PurgeDemo(ctx, id)
	if err != nil {
		return fmt.Errorf("delete the workspace of a demo: %w", err)
	}
	if purged == 0 {
		return nil
	}
	return s.files.RemoveWorkspace(ctx, tx, id)
}
