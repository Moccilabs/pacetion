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
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// DB hands out transactions and single queries, never bare connections.
type DB struct {
	pool *pgxpool.Pool
}

// New wraps a pool that connects as the limited role.
func New(pool *pgxpool.Pool) *DB { return &DB{pool: pool} }

// InWorkspace runs fn in one transaction that sees only the given workspace.
// The outermost caller opens it and passes tx on to other modules (AD-4).
func (db *DB) InWorkspace(ctx context.Context, workspaceID uuid.UUID, fn func(tx pgx.Tx) error) error {
	return db.in(ctx, workspaceID, "BEGIN", fn)
}

// InSnapshot is like InWorkspace for a transaction that only reads, and sees the workspace as
// it is at the start, however long it takes.
func (db *DB) InSnapshot(ctx context.Context, workspaceID uuid.UUID, fn func(tx pgx.Tx) error) error {
	return db.in(ctx, workspaceID, "BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY", fn)
}

func (db *DB) in(ctx context.Context, workspaceID uuid.UUID, begin string, fn func(tx pgx.Tx) error) error {
	if workspaceID == uuid.Nil {
		return errors.New("tenancy: no workspace ID")
	}
	// Together with BEGIN, so that it is no extra round trip. An ID needs no escaping.
	options := pgx.TxOptions{BeginQuery: begin + "; SELECT set_config('app.workspace_id', '" + workspaceID.String() + "', true)"}
	return pgx.BeginTxFunc(ctx, db.pool, options, fn)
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

// Querier is what one query needs. The queries that sqlc generates accept it.
type Querier interface {
	Exec(ctx context.Context, sql string, arguments ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// ReadGlobal runs fn for a single query on tables listed in migrations/global_tables.txt. PostgreSQL
// makes a transaction of it by itself, which spares the two round trips for BEGIN and COMMIT. That
// matters for what every request asks. Workspace tables return no rows here either.
func (db *DB) ReadGlobal(fn func(q Querier) error) error { return fn(db.pool) }

// Ping reports whether the database answers.
func (db *DB) Ping(ctx context.Context) error { return db.pool.Ping(ctx) }
