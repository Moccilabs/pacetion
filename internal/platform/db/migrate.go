package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"path"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivermigrate"

	"github.com/Moccilabs/pacetion/migrations"
)

// schemaLockID keeps commands apart that change the schema or need it to stand still.
const schemaLockID = 7_223_849_110

// filesLockID keeps the deletion of stored files apart from backups.
const filesLockID = 7_223_849_111

// ErrSchemaLocked says that another command holds the lock that TryLockSchema wants.
var ErrSchemaLocked = errors.New("another migration, backup or restore is running")

// Migrate brings the schema up to date as the owner role and prepares the limited
// role that `serve` and `worker` use. Running it again is safe. It makes no backup: the
// command `migrate` uses backup.Upgrade, which does.
func Migrate(ctx context.Context, ownerURL, appURL string, log *slog.Logger) error {
	app, err := ParseAppRole(appURL)
	if err != nil {
		return err
	}
	pool, err := OpenOwner(ctx, ownerURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	unlock, err := LockSchema(ctx, pool)
	if err != nil {
		return err
	}
	defer unlock()
	return MigrateLocked(ctx, pool, migrations.FS, app, log)
}

// OpenOwner connects as the role that owns the tables. Only `migrate`, `backup` and
// `restore` may do this (AD-2).
func OpenOwner(ctx context.Context, ownerURL string) (*pgxpool.Pool, error) {
	return open(ctx, ownerURL)
}

// LockSchema waits for running migrations, backups and restores, and keeps the next ones
// waiting until unlock is called.
func LockSchema(ctx context.Context, pool *pgxpool.Pool) (unlock func(), err error) {
	return lockSchema(ctx, pool, "SELECT true FROM pg_advisory_lock($1)")
}

// ShareSchema waits for a running migration or restore, and keeps the next one waiting
// until unlock is called.
func ShareSchema(ctx context.Context, pool *pgxpool.Pool) (unlock func(), err error) {
	return lockSchema(ctx, pool, "SELECT true FROM pg_advisory_lock_shared($1)")
}

// TryLockSchema takes the lock of `migrate`, or returns ErrSchemaLocked.
func TryLockSchema(ctx context.Context, pool *pgxpool.Pool) (unlock func(), err error) {
	return lockSchema(ctx, pool, "SELECT pg_try_advisory_lock($1)")
}

// ShareFiles keeps contents of files from being deleted until unlock is called, so that a backup
// finds every file that its dump of the database mentions.
func ShareFiles(ctx context.Context, pool *pgxpool.Pool) (unlock func(), err error) {
	return lock(ctx, pool, "SELECT true FROM pg_advisory_lock_shared($1)", filesLockID)
}

// TryLockFiles returns whether contents of files may be deleted until tx ends.
func TryLockFiles(ctx context.Context, tx pgx.Tx) (ok bool, err error) {
	err = tx.QueryRow(ctx, "SELECT pg_try_advisory_xact_lock($1)", filesLockID).Scan(&ok)
	return ok, err
}

func lockSchema(ctx context.Context, pool *pgxpool.Pool, query string) (func(), error) {
	return lock(ctx, pool, query, schemaLockID)
}

func lock(ctx context.Context, pool *pgxpool.Pool, query string, id int64) (func(), error) {
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return nil, err
	}
	var locked bool
	if err := conn.QueryRow(ctx, query, id).Scan(&locked); err != nil {
		conn.Release()
		return nil, fmt.Errorf("take a lock for the whole installation: %w", err)
	}
	if !locked {
		conn.Release()
		return nil, ErrSchemaLocked
	}
	return func() {
		// Closing the connection releases the lock, whatever state it is in. But PostgreSQL does that a
		// moment later, and whoever tries to take the lock right after this must not find it held.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		c := conn.Hijack()
		_, _ = c.Exec(ctx, "SELECT pg_advisory_unlock_all()")
		_ = c.Close(ctx)
	}, nil
}

// MigrateLocked is Migrate for a caller that already holds the lock. files has the
// migrations of the schema.
func MigrateLocked(ctx context.Context, pool *pgxpool.Pool, files fs.FS, app AppRole, log *slog.Logger) error {
	sqlDB := stdlib.OpenDBFromPool(pool)
	defer sqlDB.Close()
	if err := migrateSchema(ctx, sqlDB, files, log); err != nil {
		return err
	}
	if err := migrateRiver(ctx, pool, log); err != nil {
		return err
	}
	if err := ensureAppRole(ctx, pool, app); err != nil {
		return err
	}
	log.InfoContext(ctx, "database is ready", "app_role", app.Name)
	return nil
}

func migrateSchema(ctx context.Context, sqlDB *sql.DB, files fs.FS, log *slog.Logger) error {
	provider, err := goose.NewProvider(goose.DialectPostgres, sqlDB, files)
	if err != nil {
		return fmt.Errorf("load migrations: %w", err)
	}
	results, err := provider.Up(ctx)
	partial, failed := errors.AsType[*goose.PartialError](err)
	if failed {
		results = partial.Applied
	}
	for _, r := range results {
		log.InfoContext(ctx, "applied migration", "version", r.Source.Version, "duration", r.Duration.Round(time.Millisecond).String())
	}
	if failed {
		return fmt.Errorf("migration %s failed: %w", path.Base(partial.Failed.Source.Path), partial.Err)
	}
	if err != nil {
		return fmt.Errorf("migrate schema: %w", err)
	}
	return nil
}

func migrateRiver(ctx context.Context, pool *pgxpool.Pool, log *slog.Logger) error {
	migrator, err := rivermigrate.New(riverpgxv5.New(pool), &rivermigrate.Config{Logger: log})
	if err != nil {
		return fmt.Errorf("load River migrations: %w", err)
	}
	if _, err := migrator.Migrate(ctx, rivermigrate.DirectionUp, nil); err != nil {
		return fmt.Errorf("migrate River: %w", err)
	}
	return nil
}

// AppRole is the limited role that `serve` and `worker` use.
type AppRole struct{ Name, Password string }

// ParseAppRole reads the limited role from PACETION_DATABASE_URL.
func ParseAppRole(appURL string) (AppRole, error) {
	cfg, err := pgx.ParseConfig(appURL)
	if err != nil {
		return AppRole{}, errors.New("PACETION_DATABASE_URL is not a valid PostgreSQL URL")
	}
	if cfg.User == "" || cfg.Password == "" {
		return AppRole{}, errors.New("PACETION_DATABASE_URL must contain a user and a password")
	}
	return AppRole{Name: cfg.User, Password: cfg.Password}, nil
}

// Statement returns the SQL that creates the role, or updates its password if it exists.
// It refuses a role that could get around Row-Level Security.
func (r AppRole) Statement(ctx context.Context, tx pgx.Tx) (statement string, exists bool, err error) {
	var isOwner, tooPowerful bool
	err = tx.QueryRow(ctx, `
		SELECT $1 = current_user,
		       EXISTS (SELECT FROM pg_roles WHERE rolname = $1),
		       EXISTS (SELECT FROM pg_roles WHERE rolname = $1 AND (rolsuper OR rolbypassrls))`,
		r.Name).Scan(&isOwner, &exists, &tooPowerful)
	if err != nil {
		return "", false, fmt.Errorf("inspect role %s: %w", r.Name, err)
	}
	if isOwner {
		return "", false, fmt.Errorf("PACETION_DATABASE_URL and PACETION_OWNER_DATABASE_URL both use the role %q; the app needs its own limited role", r.Name)
	}
	if tooPowerful {
		return "", false, fmt.Errorf("role %q is a superuser or has BYPASSRLS; choose another role for PACETION_DATABASE_URL", r.Name)
	}
	verb := "CREATE"
	if exists {
		verb = "ALTER"
	}
	// CREATE ROLE takes no parameters, so let PostgreSQL do the quoting.
	if err := tx.QueryRow(ctx, "SELECT format('%s ROLE %I LOGIN PASSWORD %L', $1::text, $2::text, $3::text)",
		verb, r.Name, r.Password).Scan(&statement); err != nil {
		return "", false, fmt.Errorf("quote role: %w", err)
	}
	return statement, exists, nil
}

// ensureAppRole prepares the limited role and grants it row access. The role never gets
// the right to change the schema.
func ensureAppRole(ctx context.Context, pool *pgxpool.Pool, app AppRole) error {
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		role := app.Name
		statement, _, err := app.Statement(ctx, tx)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, statement); err != nil {
			return fmt.Errorf("prepare role %s: %w", role, err)
		}

		quoted := pgx.Identifier{role}.Sanitize()
		for _, grant := range []string{
			"GRANT USAGE ON SCHEMA public TO %s",
			"GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO %s",
			"GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA public TO %s",
			// The app reads the schema version but never changes it.
			"REVOKE INSERT, UPDATE, DELETE ON goose_db_version, schema_info, river_migration FROM %s",
			// Events are a record of what happened: append only.
			"REVOKE UPDATE, DELETE ON events, instance_events FROM %s",
			// So is the audit log, and that this installation has one.
			"REVOKE UPDATE, DELETE ON audit_entries, audit_recording FROM %s",
		} {
			if _, err := tx.Exec(ctx, fmt.Sprintf(grant, quoted)); err != nil {
				return fmt.Errorf("grant access to role %s: %w", role, err)
			}
		}
		// Only the scripts that make backups write here. Schemas from before the metrics do not have it.
		var hasBackups bool
		if err := tx.QueryRow(ctx, "SELECT to_regclass('public.backup_status') IS NOT NULL").Scan(&hasBackups); err != nil {
			return fmt.Errorf("look for the table of backups: %w", err)
		}
		if hasBackups {
			if _, err := tx.Exec(ctx, "REVOKE INSERT, UPDATE, DELETE ON backup_status FROM "+quoted); err != nil {
				return fmt.Errorf("grant access to role %s: %w", role, err)
			}
		}
		// Nobody else may call it. Schemas from before the search do not have it.
		var search *string
		if err := tx.QueryRow(ctx, "SELECT to_regprocedure('public.search_work_items(text, boolean, uuid[], int)')::text").Scan(&search); err != nil {
			return fmt.Errorf("look for the search function: %w", err)
		}
		if search != nil {
			if _, err := tx.Exec(ctx, fmt.Sprintf("GRANT EXECUTE ON FUNCTION %s TO %s", *search, quoted)); err != nil {
				return fmt.Errorf("grant the search to role %s: %w", role, err)
			}
		}
		// In the same transaction that lets the app in: the upgrade is over (MarkUpgrade).
		if _, err := tx.Exec(ctx, "COMMENT ON TABLE goose_db_version IS NULL"); err != nil {
			return fmt.Errorf("note the end of the upgrade: %w", err)
		}
		return nil
	})
}
