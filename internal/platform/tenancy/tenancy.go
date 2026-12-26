// Package tenancy is the only way for modules to reach the database.
//
// Tables that belong to a workspace have a Row-Level Security policy on
// app.workspace_id. InWorkspace sets it for one transaction. Without it, those
// tables look empty and refuse new rows.
package tenancy

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// DB hands out transactions, never bare connections.
type DB struct {
	pool *pgxpool.Pool
}

// New wraps a pool that connects as the limited role.
func New(pool *pgxpool.Pool) *DB { return &DB{pool: pool} }

// InWorkspace runs fn in one transaction that sees only the given workspace.
// The outermost caller opens it and passes tx on to other modules (AD-4).
func (db *DB) InWorkspace(ctx context.Context, workspaceID uuid.UUID, fn func(tx pgx.Tx) error) error {
	return db.in(ctx, workspaceID, pgx.TxOptions{}, fn)
}

// InSnapshot is like InWorkspace for a transaction that only reads, and sees the workspace as
// it is at the start, however long it takes.
func (db *DB) InSnapshot(ctx context.Context, workspaceID uuid.UUID, fn func(tx pgx.Tx) error) error {
	return db.in(ctx, workspaceID, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, fn)
}

func (db *DB) in(ctx context.Context, workspaceID uuid.UUID, options pgx.TxOptions, fn func(tx pgx.Tx) error) error {
	if workspaceID == uuid.Nil {
		return errors.New("tenancy: no workspace ID")
	}
	return pgx.BeginTxFunc(ctx, db.pool, options, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT set_config('app.workspace_id', $1, true)", workspaceID.String()); err != nil {
			return fmt.Errorf("enter workspace: %w", err)
		}
		return fn(tx)
	})
}

// Visit calls fn inside one workspace after the other, in a transaction that is about several of
// them, such as what happened to an account or to the installation. Afterwards the transaction is
// where it was before.
func Visit(ctx context.Context, tx pgx.Tx, workspaceIDs []uuid.UUID, fn func(workspaceID uuid.UUID) error) error {
	enter := func(id string) error {
		if _, err := tx.Exec(ctx, "SELECT set_config('app.workspace_id', $1, true)", id); err != nil {
			return fmt.Errorf("enter workspace: %w", err)
		}
		return nil
	}
	var before string
	if err := tx.QueryRow(ctx, "SELECT coalesce(current_setting('app.workspace_id', true), '')").Scan(&before); err != nil {
		return fmt.Errorf("read the workspace of the transaction: %w", err)
	}
	for _, id := range workspaceIDs {
		if err := enter(id.String()); err != nil {
			return err
		}
		if err := fn(id); err != nil {
			return err
		}
	}
	return enter(before)
}

// InGlobal runs fn in one transaction for tables listed in migrations/global_tables.txt.
// Workspace tables return no rows inside it.
func (db *DB) InGlobal(ctx context.Context, fn func(tx pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, db.pool, fn)
}

// Ping reports whether the database answers.
func (db *DB) Ping(ctx context.Context) error { return db.pool.Ping(ctx) }
