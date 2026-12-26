package connection

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/platform/secret"
	"github.com/Moccilabs/pacetion/internal/platform/tenancy"
)

// The states of a connection.
const (
	StateDraft     = "draft" // not connected, or only prepared
	StateConnected = "connected"
	StateReconnect = "reconnect" // it no longer works
)

// ProblemSecrets is never stored: it means that this server cannot read the secrets.
const ProblemSecrets = "secrets_unreadable"

// ErrConflict is for a change of a version that is no longer the latest.
var ErrConflict = httpapi.NewProblem(http.StatusConflict, "version_conflict",
	"Someone else changed this in the meantime. Look at the latest version and try again.")

// Seen is the connection that somebody has in a form.
type Seen struct {
	ID      *uuid.UUID // nil when the client does not say it
	Version int32
}

// IsLatest reports whether nobody has changed the connection since. The version alone does not say
// that: one that somebody has made after disconnecting starts to count again.
func (s Seen) IsLatest(row Connection) bool {
	return s.Version == row.Version && (s.ID == nil || *s.ID == row.ID)
}

// Invalid returns a 422 that names the fields.
func Invalid(problems ...error) error {
	return huma.Error422UnprocessableEntity("Check the highlighted fields.", problems...)
}

// IsNotFound reports whether an error is a 404.
func IsNotFound(err error) bool {
	var problem *httpapi.Problem
	return errors.As(err, &problem) && problem.Status == http.StatusNotFound
}

// MayManage returns a 403 for those who may not change the settings of the workspace.
func MayManage(actor authz.Actor) error {
	if !authz.Can(actor, authz.WorkspaceManage, authz.Resource{WorkspaceID: actor.WorkspaceID}) {
		return httpapi.Forbidden()
	}
	return nil
}

// Roles is what this package needs to know about members.
type Roles interface {
	// HoldRoles returns the roles of the users, without those who are not in the workspace.
	// The roles stay as they are until the transaction ends. The error is a 404 when the
	// workspace is gone.
	HoldRoles(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, userIDs ...uuid.UUID) (map[uuid.UUID]authz.Role, error)
}

// Change runs a command of someone who may manage the workspace. The role may have changed since the
// request started, so it is read again, and stays as it is until the transaction ends. That locks the
// workspace first, before the connection and everything that belongs to it.
func Change(ctx context.Context, db *tenancy.DB, members Roles, actor authz.Actor, fn func(tx pgx.Tx) error) error {
	return db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		roles, err := members.HoldRoles(ctx, tx, actor.WorkspaceID, actor.UserID)
		if err != nil {
			return err
		}
		role, ok := roles[actor.UserID]
		if !ok {
			return httpapi.NotFound()
		}
		actor.Role = role
		if err := MayManage(actor); err != nil {
			return err
		}
		return fn(tx)
	})
}

// StateOf says whether a connection works. problem is a code, or empty.
func StateOf(row Connection, problem string) string {
	switch {
	case row.ConnectedAt == nil:
		return StateDraft
	case problem != "":
		return StateReconnect
	}
	return StateConnected
}

// Problem returns why a connection has to be made again, or "", for the result of Secrets. Any other
// error of it comes back.
func Problem(ctx context.Context, row Connection, secretsErr error) (string, error) {
	switch {
	case errors.Is(secretsErr, secret.ErrUnreadable):
		slog.WarnContext(ctx, "a connection has to be made again: PACETION_SECRET_KEY has changed", "provider", row.Provider, "connection_id", row.ID)
		return ProblemSecrets, nil
	case secretsErr != nil:
		return "", secretsErr
	case row.Problem != nil:
		return *row.Problem, nil
	}
	return "", nil
}
