package workspace

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/quota"
	"github.com/Moccilabs/pacetion/internal/workspace/store"
)

// takesSeat tells whether a member with this role takes one of the seats of a plan.
func takesSeat(role authz.Role) bool { return role != authz.Guest }

// countSeats counts the members and the open invites that take a seat. Members with a closed account
// take none.
func (s *Service) countSeats(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID) (int64, error) {
	q := store.New(tx)
	members, err := q.ListSeatIDs(ctx, workspaceID)
	if err != nil {
		return 0, err
	}
	seats, err := s.users.CountOpen(ctx, tx, members)
	if err != nil {
		return 0, err
	}
	invites, err := q.CountSeatInvites(ctx, workspaceID)
	return seats + invites, err
}

// holdSeats waits until nobody else fills a seat. The lock comes after the one on the workspace and
// before those on links, invites and members.
func (s *Service) holdSeats(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID) (*quota.Held, error) {
	return s.limits.Hold(ctx, tx, workspaceID, quota.Seats)
}
