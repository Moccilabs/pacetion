// Package db opens the database and checks that this build may use it.
package db

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pressly/goose/v3"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivermigrate"
	"golang.org/x/mod/semver"

	"github.com/Moccilabs/pacetion/internal/platform/version"
	"github.com/Moccilabs/pacetion/migrations"
)

// connectTimeout is how long to wait for PostgreSQL to accept connections at start.
const connectTimeout = 30 * time.Second

// PostgreSQL error codes.
const (
	undefinedTable        = "42P01"
	insufficientPrivilege = "42501"
	cannotConnectNow      = "57P03" // still starting up
)

// Open connects as the limited role and refuses to continue when the role could get
// around Row-Level Security or when the schema does not fit this build.
func Open(ctx context.Context, url string) (*pgxpool.Pool, error) {
	pool, err := open(ctx, url)
	if err != nil {
		return nil, err
	}
	if err := errors.Join(checkRole(ctx, pool), checkSchema(ctx, pool)); err != nil {
		pool.Close()
		return nil, err
	}
	return pool, nil
}

func open(ctx context.Context, url string) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		// The parse error can quote the URL, which contains the password.
		return nil, errors.New("the database URL is not a valid PostgreSQL URL")
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()
	for {
		err := pool.Ping(ctx)
		if err == nil {
			return pool, nil
		}
		// When PostgreSQL answers with an error, such as a wrong password, waiting will not help.
		var pgErr *pgconn.PgError
		answered := errors.As(err, &pgErr) && pgErr.Code != cannotConnectNow
		if !answered {
			select {
			case <-ctx.Done():
			case <-time.After(500 * time.Millisecond):
				continue
			}
		}
		pool.Close()
		return nil, fmt.Errorf("connect to database: %w", err)
	}
}

func checkRole(ctx context.Context, pool *pgxpool.Pool) error {
	var role string
	var bypasses, owns bool
	err := pool.QueryRow(ctx, `
		SELECT current_user,
		       EXISTS (SELECT FROM pg_roles r
		               WHERE (r.rolsuper OR r.rolbypassrls) AND pg_has_role(current_user, r.oid, 'MEMBER')),
		       EXISTS (SELECT FROM pg_class c
		               WHERE c.relnamespace = 'public'::regnamespace AND c.relkind IN ('r', 'p')
		                 AND pg_has_role(current_user, c.relowner, 'MEMBER'))`).
		Scan(&role, &bypasses, &owns)
	if err != nil {
		return fmt.Errorf("inspect database role: %w", err)
	}
	if bypasses || owns {
		return fmt.Errorf("the database role %q can get around workspace isolation: "+
			"PACETION_DATABASE_URL must use the limited role created by `pacetion migrate`, "+
			"not a superuser, a BYPASSRLS role or the owner of the tables", role)
	}
	return nil
}

func checkSchema(ctx context.Context, pool *pgxpool.Pool) error {
	const hint = "run `pacetion migrate` first"

	var applied int64
	var minVersion string
	err := pool.QueryRow(ctx, `
		SELECT (SELECT coalesce(max(version_id), 0) FROM goose_db_version WHERE is_applied), min_app_version
		FROM schema_info`).Scan(&applied, &minVersion)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && (pgErr.Code == undefinedTable || pgErr.Code == insufficientPrivilege) {
		return fmt.Errorf("the app role finds no Pacetion schema (%s): %s", pgErr.Message, hint)
	}
	if err != nil {
		return fmt.Errorf("read schema version: %w", err)
	}

	needed, err := LatestSchema()
	if err != nil {
		return err
	}
	if applied < needed {
		return fmt.Errorf("the database schema is at version %d but this build needs %d: %s", applied, needed, hint)
	}
	if semver.Compare("v"+version.Version, "v"+minVersion) < 0 {
		return fmt.Errorf("this is Pacetion %s but the database needs %s or newer: start that version, or go back "+
			"with `pacetion restore -replace` and the backup from before the upgrade", version.Version, minVersion)
	}

	river, err := rivermigrate.New(riverpgxv5.New(pool), nil)
	if err != nil {
		return fmt.Errorf("load River migrations: %w", err)
	}
	if result, err := river.Validate(ctx, nil); err != nil {
		return fmt.Errorf("check the job queue schema: %w", err)
	} else if !result.OK {
		return fmt.Errorf("the job queue schema is out of date: %s", hint)
	}
	return nil
}

// SchemaVersion returns the version of the last applied migration, or 0 when there is no
// Pacetion schema.
func SchemaVersion(ctx context.Context, pool *pgxpool.Pool) (int64, error) {
	var applied int64
	err := pool.QueryRow(ctx, "SELECT coalesce(max(version_id), 0) FROM goose_db_version WHERE is_applied").Scan(&applied)
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && pgErr.Code == undefinedTable {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("read schema version: %w", err)
	}
	return applied, nil
}

// LatestSchema returns the schema version that this build needs.
func LatestSchema() (int64, error) { return LatestIn(migrations.FS) }

// LatestIn returns the newest version among migration files.
func LatestIn(migrations fs.FS) (int64, error) {
	files, err := fs.Glob(migrations, "*.sql")
	if err != nil {
		return 0, err
	}
	var latest int64
	for _, name := range files {
		v, err := goose.NumericComponent(name)
		if err != nil {
			return 0, fmt.Errorf("migration file %s: %w", name, err)
		}
		latest = max(latest, v)
	}
	return latest, nil
}
