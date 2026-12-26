// Package connection keeps what a workspace has connected with other services: the settings, the
// secrets, and the address for webhooks. What a service can do is for the package of that service.
package connection

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/integration/connection/store"
	"github.com/Moccilabs/pacetion/internal/platform/export"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/platform/secret"
)

// Connection is one with one service. Without ConnectedAt it is only prepared.
type Connection = store.IntegrationConnection

// Connections works inside the transactions of the modules for the services.
type Connections struct {
	box     *secret.Box
	allowed Allowed
}

// Allowed returns a problem when a workspace may not connect anything new. Connections that are there
// go on. tx is inside the workspace.
type Allowed func(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID) error

// New returns it.
func New(box *secret.Box, allowed Allowed) *Connections {
	return &Connections{box: box, allowed: allowed}
}

// Prepare returns the connection with a service, and makes one if there is none yet. Its ID stays
// the same until it is deleted.
func (c *Connections) Prepare(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, provider string) (Connection, error) {
	q := store.New(tx)
	id := uuid.New()
	added, err := q.AddConnection(ctx, store.AddConnectionParams{ID: id, WorkspaceID: workspaceID, Provider: provider})
	if err != nil {
		return Connection{}, err
	}
	if added > 0 {
		if err := c.allowed(ctx, tx, workspaceID); err != nil {
			return Connection{}, err
		}
		if err := q.AddAddress(ctx, store.AddAddressParams{ConnectionID: id, WorkspaceID: workspaceID}); err != nil {
			return Connection{}, err
		}
	}
	return c.Get(ctx, tx, workspaceID, provider)
}

// List returns everything that a workspace has connected or prepared.
func (c *Connections) List(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID) ([]Connection, error) {
	return store.New(tx).ListConnections(ctx, workspaceID)
}

// Get returns the connection with a service, or a 404.
func (c *Connections) Get(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, provider string) (Connection, error) {
	row, err := store.New(tx).GetConnection(ctx, store.GetConnectionParams{WorkspaceID: workspaceID, Provider: provider})
	return row, orNotFound(err)
}

// Lock does the same, and nobody else changes it until the transaction ends.
func (c *Connections) Lock(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, provider string) (Connection, error) {
	row, err := store.New(tx).LockConnection(ctx, store.LockConnectionParams{WorkspaceID: workspaceID, Provider: provider})
	return row, orNotFound(err)
}

// Workspace returns the workspace whose connection has this ID. It works outside of them. ok is
// false when there is none.
func (c *Connections) Workspace(ctx context.Context, tx pgx.Tx, id uuid.UUID) (workspaceID uuid.UUID, ok bool, err error) {
	workspaceID, err = store.New(tx).FindWorkspace(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, false, nil
	}
	return workspaceID, err == nil, err
}

// Save stores everything but the secrets. Whoever changes what a form shows raises Version.
func (c *Connections) Save(ctx context.Context, tx pgx.Tx, row Connection) (Connection, error) {
	if row.ConnectedAt != nil {
		before, err := c.Get(ctx, tx, row.WorkspaceID, row.Provider)
		if err != nil {
			return Connection{}, err
		}
		if before.ConnectedAt == nil { // a draft from when it was allowed
			if err := c.allowed(ctx, tx, row.WorkspaceID); err != nil {
				return Connection{}, err
			}
		}
	}
	return store.New(tx).SaveConnection(ctx, store.SaveConnectionParams{
		WorkspaceID: row.WorkspaceID, ID: row.ID, Settings: row.Settings, Account: row.Account, Problem: row.Problem,
		ConnectedBy: row.ConnectedBy, ConnectedAt: row.ConnectedAt, Version: row.Version,
	})
}

// SaveSecrets encrypts secrets and stores them by their names.
func (c *Connections) SaveSecrets(ctx context.Context, tx pgx.Tx, row Connection, secrets map[string]string) error {
	for name, value := range secrets {
		sealed, err := c.box.Seal(row.WorkspaceID, field(row, name), value)
		if err != nil {
			return err
		}
		if err := store.New(tx).SaveSecret(ctx, store.SaveSecretParams{WorkspaceID: row.WorkspaceID, ConnectionID: row.ID, Name: name, Value: sealed}); err != nil {
			return fmt.Errorf("store the secret %s: %w", name, err)
		}
	}
	return nil
}

// Secrets returns all secrets of a connection by their names. The error is secret.ErrUnreadable when
// PACETION_SECRET_KEY is another one than when they were stored, such as after a restore.
func (c *Connections) Secrets(ctx context.Context, tx pgx.Tx, row Connection) (map[string]string, error) {
	stored, err := store.New(tx).ListSecrets(ctx, store.ListSecretsParams{WorkspaceID: row.WorkspaceID, ConnectionID: row.ID})
	if err != nil {
		return nil, err
	}
	secrets := make(map[string]string, len(stored))
	for _, s := range stored {
		if secrets[s.Name], err = c.box.Open(row.WorkspaceID, field(row, s.Name), s.Value); err != nil {
			return nil, fmt.Errorf("the secret %s of the connection with %s: %w", s.Name, row.Provider, err)
		}
	}
	return secrets, nil
}

func field(row Connection, name string) string { return row.Provider + "/" + name }

// Delete forgets a connection with its secrets. Its address for webhooks never works again.
func (c *Connections) Delete(ctx context.Context, tx pgx.Tx, row Connection) error {
	return store.New(tx).DeleteConnection(ctx, store.DeleteConnectionParams{WorkspaceID: row.WorkspaceID, ID: row.ID})
}

func orNotFound(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return httpapi.NotFound()
	}
	return err
}

// RegisterExport adds the tables of this package to the export of a workspace.
func RegisterExport(r *export.Registry) {
	r.Add(export.Table{
		Name: "integration_connections", About: "What the workspace has connected with other services. The secrets are not in the export.",
		Columns: "id provider settings account problem created_at connected_by connected_at version",
	})
	r.LeaveOut("integration_secrets", "Private keys and other secrets, which never leave the server. Connect again to use another installation.")
	r.LeaveOut("integration_addresses", "It leads from a webhook to this workspace, on this installation only.")
}
