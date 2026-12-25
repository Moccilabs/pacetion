package workspace

import (
	"context"
	"errors"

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

// IDs returns all workspaces, also archived ones, which can come back. It works outside of them.
func (Directory) IDs(ctx context.Context, tx pgx.Tx) ([]uuid.UUID, error) {
	return store.New(tx).ListWorkspaceIDs(ctx)
}
