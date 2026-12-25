package db

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivermigrate"
)

const (
	// cutOffTimeout is a little longer than PostgreSQL lets a client take to sign in.
	cutOffTimeout = 70 * time.Second
	// settleTime is much longer than a connection needs to become visible after PostgreSQL
	// checked that its role may log in.
	settleTime = 2 * time.Second
)

// Pending tells whether MigrateLocked would change the schema. The database must already
// have one: see SchemaVersion.
func Pending(ctx context.Context, pool *pgxpool.Pool, files fs.FS) (bool, error) {
	sqlDB := stdlib.OpenDBFromPool(pool)
	defer sqlDB.Close()
	provider, err := goose.NewProvider(goose.DialectPostgres, sqlDB, files)
	if err != nil {
		return false, fmt.Errorf("load migrations: %w", err)
	}
	if pending, err := provider.HasPending(ctx); err != nil {
		return false, fmt.Errorf("look for pending migrations: %w", err)
	} else if pending {
		return true, nil
	}
	river, err := rivermigrate.New(riverpgxv5.New(pool), &rivermigrate.Config{Logger: slog.New(slog.DiscardHandler)})
	if err != nil {
		return false, fmt.Errorf("load River migrations: %w", err)
	}
	result, err := river.Validate(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("look for pending River migrations: %w", err)
	}
	return !result.OK, nil
}

// LockedOut tells whether the role exists but may not log in, as ShutOut leaves it.
func (r AppRole) LockedOut(ctx context.Context, pool *pgxpool.Pool) (locked bool, err error) {
	err = pool.QueryRow(ctx, "SELECT EXISTS (SELECT FROM pg_roles WHERE rolname = $1 AND NOT rolcanlogin)", r.Name).Scan(&locked)
	if err != nil {
		return false, fmt.Errorf("inspect role %s: %w", r.Name, err)
	}
	return locked, nil
}

// LockOut returns the SQL that keeps the role from logging in.
func (r AppRole) LockOut() string {
	return "ALTER ROLE " + pgx.Identifier{r.Name}.Sanitize() + " NOLOGIN;"
}

// LetIn returns the SQL that undoes ShutOut. It does nothing when there is no such role, or
// when it is one that ShutOut refuses.
func (r AppRole) LetIn() string {
	return "DO $let_in$ BEGIN IF EXISTS (SELECT FROM pg_catalog.pg_roles WHERE rolname = '" + strings.ReplaceAll(r.Name, "'", "''") +
		"' AND NOT rolcanlogin AND NOT rolsuper AND NOT rolbypassrls) THEN ALTER ROLE " + pgx.Identifier{r.Name}.Sanitize() +
		" LOGIN; END IF; END $let_in$;"
}

// ShutOut keeps the limited role out of the server and ends its connections to this
// database, so that nothing is written until MigrateLocked succeeds or the caller runs
// LetIn. After an error, the role can be locked out as well.
func ShutOut(ctx context.Context, pool *pgxpool.Pool, app AppRole) error {
	var exists bool
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) (err error) {
		// Never lock out the owner or a superuser because of a mistake in the configuration.
		_, exists, err = app.Statement(ctx, tx)
		return err
	})
	if err != nil {
		return err
	}
	if err := refuseOtherWriters(ctx, pool, app); err != nil {
		return err
	}
	if !exists {
		return nil
	}
	if _, err := pool.Exec(ctx, app.LockOut()); err != nil {
		return fmt.Errorf("lock out role %s: %w", app.Name, err)
	}
	return disconnect(ctx, pool, app)
}

// refuseOtherWriters finds an app that uses another role than this configuration, for
// example because PACETION_DATABASE_URL changed. ShutOut would not stop it.
func refuseOtherWriters(ctx context.Context, pool *pgxpool.Pool, app AppRole) error {
	var other string
	err := pool.QueryRow(ctx, `
		SELECT a.usename FROM pg_stat_activity a JOIN pg_roles r ON r.oid = a.usesysid
		WHERE a.datname = current_database() AND a.usename NOT IN ($1, current_user) AND NOT r.rolsuper
		  AND EXISTS (SELECT FROM pg_class c WHERE c.relnamespace = 'public'::regnamespace AND c.relkind IN ('r', 'p')
		              AND has_table_privilege(a.usesysid, c.oid, 'INSERT'))
		LIMIT 1`, app.Name).Scan(&other)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("look for other connections: %w", err)
	}
	return fmt.Errorf("the role %q is connected and can write to this database, but PACETION_DATABASE_URL names the role %q: "+
		"stop the program that uses %q, for example with `docker compose stop app`, and try again", other, app.Name, other)
}

func disconnect(ctx context.Context, pool *pgxpool.Pool, app AppRole) error {
	const how = "stop it, for example with `docker compose stop app`, and try again"
	var lockedOut time.Time
	var seesAll bool // otherwise connections that are signing in are invisible
	err := pool.QueryRow(ctx, "SELECT clock_timestamp(), pg_has_role(current_user, 'pg_read_all_stats', 'USAGE')").Scan(&lockedOut, &seesAll)
	if err != nil {
		return fmt.Errorf("inspect the owner role: %w", err)
	}
	if !seesAll {
		return waitForStoppedApp(ctx, pool, app, how)
	}
	for deadline := time.Now().Add(cutOffTimeout); ; {
		_, err := pool.Exec(ctx, `SELECT pg_terminate_backend(pid) FROM pg_stat_activity
			WHERE datname = current_database() AND usename = $1`, app.Name)
		if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && pgErr.Code == insufficientPrivilege {
			return fmt.Errorf("Pacetion is running, and the owner role may not disconnect it (%s): %s", pgErr.Message, how)
		}
		if err != nil {
			return fmt.Errorf("disconnect the running app: %w", err)
		}
		// A connection without a user is still signing in. If it began before the role was
		// locked out, it may have passed that check already.
		var connected bool
		err = pool.QueryRow(ctx, `SELECT EXISTS (SELECT FROM pg_stat_activity
			WHERE datname = current_database() AND usename = $1
			   OR usesysid IS NULL AND backend_type = 'client backend' AND backend_start <= $2)`, app.Name, lockedOut).Scan(&connected)
		if err != nil {
			return fmt.Errorf("look for the running app: %w", err)
		}
		if !connected {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("Pacetion is still connected to the database after %s: %s", cutOffTimeout, how)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// waitForStoppedApp accepts only an app that the admin has stopped: no connection of it may
// be there or show up shortly after the role was locked out.
func waitForStoppedApp(ctx context.Context, pool *pgxpool.Pool, app AppRole, how string) error {
	for deadline := time.Now().Add(settleTime); time.Now().Before(deadline); {
		var connected bool
		err := pool.QueryRow(ctx, "SELECT EXISTS (SELECT FROM pg_stat_activity WHERE datname = current_database() AND usename = $1)", app.Name).Scan(&connected)
		if err != nil {
			return fmt.Errorf("look for the running app: %w", err)
		}
		if connected {
			return fmt.Errorf("Pacetion is running, and the owner role may not see all connections (pg_read_all_stats): %s", how)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
	return nil
}

// While an upgrade runs, a comment on goose's table names the backups from before it. It
// belongs to the schema it describes: an undo or a restore brings back the old one, and
// only an upgrade that was killed leaves it behind.
const upgradeMark = "Pacetion upgrade in progress. Backups from before it: "

// UnfinishedUpgrade returns the backups that MarkUpgrade noted, if that upgrade was killed.
func UnfinishedUpgrade(ctx context.Context, pool *pgxpool.Pool) (backups []string, err error) {
	var comment string
	err = pool.QueryRow(ctx, "SELECT coalesce(obj_description('goose_db_version'::regclass, 'pg_class'), '')").Scan(&comment)
	if err != nil {
		return nil, fmt.Errorf("look for an unfinished upgrade: %w", err)
	}
	if names, ok := strings.CutPrefix(comment, upgradeMark); ok {
		return strings.Fields(names), nil
	}
	return nil, nil
}

// MarkUpgrade notes the backups that were made before the first migration. A successful
// MigrateLocked removes the note.
func MarkUpgrade(ctx context.Context, pool *pgxpool.Pool, backups []string) error {
	var statement string
	err := pool.QueryRow(ctx, "SELECT format('COMMENT ON TABLE goose_db_version IS %L', $1::text)", upgradeMark+strings.Join(backups, " ")).Scan(&statement)
	if err == nil {
		_, err = pool.Exec(ctx, statement)
	}
	if err != nil {
		return fmt.Errorf("note the start of the upgrade: %w", err)
	}
	return nil
}
