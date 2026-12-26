package workspace

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/workspace/store"
)

// Directory answers questions of other modules about members, inside their transactions.
type Directory struct{}

// HoldRoles returns the roles of the users. Those who are not in the workspace are missing.
// Roles and memberships stay as they are until the transaction ends. Call it before locking
// anything else: a change of a role locks the workspace first too, so the two never wait
// for each other. It returns a 404 if the workspace has been archived.
func (Directory) HoldRoles(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, userIDs ...uuid.UUID) (map[uuid.UUID]authz.Role, error) {
	q := store.New(tx)
	if _, err := q.ShareWorkspace(ctx, workspaceID); errors.Is(err, pgx.ErrNoRows) {
		return nil, httpapi.NotFound()
	} else if err != nil {
		return nil, err
	}
	rows, err := q.ListRoles(ctx, store.ListRolesParams{WorkspaceID: workspaceID, UserIds: userIDs})
	roles := make(map[uuid.UUID]authz.Role, len(rows))
	for _, row := range rows {
		roles[row.UserID] = authz.Role(row.Role)
	}
	return roles, err
}

// Owners returns everyone who owns a workspace that was created before that time and is not
// archived. It works outside of them.
func (Directory) Owners(ctx context.Context, tx pgx.Tx, createdBefore time.Time) ([]uuid.UUID, error) {
	return store.New(tx).ListOwnerIDs(ctx, createdBefore)
}

// IDs returns all workspaces, also archived ones, which can come back. It works outside of them.
func (Directory) IDs(ctx context.Context, tx pgx.Tx) ([]uuid.UUID, error) {
	return store.New(tx).ListWorkspaceIDs(ctx)
}

// Lasting returns all workspaces but those that are archived for too long to come back: whoever
// writes to one of them waits for its purge, and fails. It works outside of them.
func (Directory) Lasting(ctx context.Context, tx pgx.Tx) ([]uuid.UUID, error) {
	return store.New(tx).ListLastingWorkspaceIDs(ctx, retention)
}

// LastingOfUser returns those of them that an account belongs to.
func (Directory) LastingOfUser(ctx context.Context, tx pgx.Tx, userID uuid.UUID) ([]uuid.UUID, error) {
	return store.New(tx).ListLastingWorkspaceIDsOfUser(ctx, store.ListLastingWorkspaceIDsOfUserParams{UserID: userID, Retention: retention})
}
