package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivermigrate"

	"github.com/Moccilabs/pacetion/migrations"
)

// migrateLockID keeps two `migrate` runs on the same database apart.
const migrateLockID = 7_223_849_110

// Migrate brings the schema up to date as the owner role and prepares the limited
// role that `serve` and `worker` use. Running it again is safe.
func Migrate(ctx context.Context, ownerURL, appURL string, log *slog.Logger) error {
	appConfig, err := pgx.ParseConfig(appURL)
	if err != nil {
		return errors.New("PACETION_DATABASE_URL is not a valid PostgreSQL URL")
	}
	if appConfig.User == "" || appConfig.Password == "" {
		return errors.New("PACETION_DATABASE_URL must contain a user and a password")
	}

	pool, err := open(ctx, ownerURL)
	if err != nil {
		return err
	}
	defer pool.Close()

	lock, err := pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer lock.Release()
	if _, err := lock.Exec(ctx, "SELECT pg_advisory_lock($1)", migrateLockID); err != nil {
		return fmt.Errorf("take the migration lock: %w", err)
	}
	defer func() {
		// A closed connection releases the lock too, so a failure here is harmless.
		_, _ = lock.Exec(context.WithoutCancel(ctx), "SELECT pg_advisory_unlock($1)", migrateLockID)
	}()

	sqlDB := stdlib.OpenDBFromPool(pool)
	defer sqlDB.Close()
	if err := migrateSchema(ctx, sqlDB, log); err != nil {
		return err
	}
	if err := migrateRiver(ctx, pool, log); err != nil {
		return err
	}
	if err := ensureAppRole(ctx, pool, appConfig.User, appConfig.Password); err != nil {
		return err
	}
	log.InfoContext(ctx, "database is ready", "app_role", appConfig.User)
	return nil
}

func migrateSchema(ctx context.Context, sqlDB *sql.DB, log *slog.Logger) error {
	provider, err := goose.NewProvider(goose.DialectPostgres, sqlDB, migrations.FS)
	if err != nil {
		return fmt.Errorf("load migrations: %w", err)
	}
	results, err := provider.Up(ctx)
	if err != nil {
		return fmt.Errorf("migrate schema: %w", err)
	}
	for _, r := range results {
		log.InfoContext(ctx, "applied migration", "version", r.Source.Version, "duration", r.Duration.Round(time.Millisecond).String())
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

// ensureAppRole creates the limited role, or updates its password, and grants it
// row access. The role never gets the right to change the schema.
func ensureAppRole(ctx context.Context, pool *pgxpool.Pool, role, password string) error {
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		var isOwner, exists, tooPowerful bool
		err := tx.QueryRow(ctx, `
			SELECT $1 = current_user,
			       EXISTS (SELECT FROM pg_roles WHERE rolname = $1),
			       EXISTS (SELECT FROM pg_roles WHERE rolname = $1 AND (rolsuper OR rolbypassrls))`,
			role).Scan(&isOwner, &exists, &tooPowerful)
		if err != nil {
			return fmt.Errorf("inspect role %s: %w", role, err)
		}
		if isOwner {
			return fmt.Errorf("PACETION_DATABASE_URL and PACETION_OWNER_DATABASE_URL both use the role %q; the app needs its own limited role", role)
		}
		if tooPowerful {
			return fmt.Errorf("role %q is a superuser or has BYPASSRLS; choose another role for PACETION_DATABASE_URL", role)
		}

		verb := "CREATE"
		if exists {
			verb = "ALTER"
		}
		var statement string
		// CREATE ROLE takes no parameters, so let PostgreSQL do the quoting.
		if err := tx.QueryRow(ctx, "SELECT format('%s ROLE %I LOGIN PASSWORD %L', $1::text, $2::text, $3::text)",
			verb, role, password).Scan(&statement); err != nil {
			return fmt.Errorf("quote role: %w", err)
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
		} {
			if _, err := tx.Exec(ctx, fmt.Sprintf(grant, quoted)); err != nil {
				return fmt.Errorf("grant access to role %s: %w", role, err)
			}
		}
		return nil
	})
}
