package db_test

import (
	"log/slog"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/Moccilabs/pacetion/internal/platform/db"
	"github.com/Moccilabs/pacetion/internal/platform/dbtest"
	"github.com/Moccilabs/pacetion/migrations"
)

// auditVersion is the migration that adds the audit log.
const auditVersion = 16

// E16-REQ-05: in an installation that was upgraded from the version before, the role of the app can
// add entries and read them, and nothing else. Only the end of the workspace takes them away.
func TestNobodyChangesTheAuditLog(t *testing.T) {
	t.Parallel()
	d := dbtest.NewEmpty(t)
	owner := dbtest.Pool(t, d.OwnerURL())
	upTo := func(run func(*goose.Provider) error) {
		t.Helper()
		sqlDB := stdlib.OpenDBFromPool(owner)
		defer sqlDB.Close()
		provider, err := goose.NewProvider(goose.DialectPostgres, sqlDB, migrations.FS)
		if err != nil {
			t.Fatal(err)
		}
		if err := run(provider); err != nil {
			t.Fatal(err)
		}
	}
	upTo(func(p *goose.Provider) error { _, err := p.UpTo(t.Context(), auditVersion-1); return err })
	for _, statement := range []string{
		"INSERT INTO workspaces (id, name, slug) VALUES ('00000000-0000-0000-0000-000000000001', 'Acme', 'acme')",
		"INSERT INTO workspaces (id, name, slug, archived_at) VALUES ('00000000-0000-0000-0000-000000000002', 'Old', 'old', now() - INTERVAL '90 days')",
		"INSERT INTO workspaces (id, name, slug, archived_at) VALUES ('00000000-0000-0000-0000-000000000003', 'Recent', 'recent', now() - INTERVAL '89 days')",
	} {
		if _, err := owner.Exec(t.Context(), statement); err != nil {
			t.Fatal(err)
		}
	}
	role := newRole(t, d, "")
	if err := db.Migrate(t.Context(), d.OwnerURL(), d.URLFor(role, "x"), slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}

	pool, err := db.Open(t.Context(), d.URLFor(role, "x"))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	app, err := pool.Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer app.Release()
	enter := func(id string) {
		t.Helper()
		if _, err := app.Exec(t.Context(), "SELECT set_config('app.workspace_id', $1, false)", id); err != nil {
			t.Fatal(err)
		}
	}
	count := func() (n int) {
		t.Helper()
		if err := app.QueryRow(t.Context(), "SELECT count(*) FROM audit_entries").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	const acme, old = "00000000-0000-0000-0000-000000000001", "00000000-0000-0000-0000-000000000002"
	const add = "INSERT INTO audit_entries (id, workspace_id, event, subject_type) VALUES (gen_random_uuid(), $1, 'member.joined', 'person')"
	for _, id := range []string{old, acme} {
		enter(id)
		if _, err := app.Exec(t.Context(), add, id); err != nil {
			t.Fatalf("the app cannot add an entry: %v", err)
		}
	}
	if _, err := app.Exec(t.Context(), add, old); err == nil {
		t.Error("the app may add an entry to another workspace")
	}
	if _, err := app.Exec(t.Context(), "INSERT INTO audit_recording DEFAULT VALUES"); err != nil {
		t.Fatal(err)
	}

	for _, statement := range []string{
		"UPDATE audit_entries SET event = 'other'",
		"DELETE FROM audit_entries",
		"TRUNCATE audit_entries",
		"TRUNCATE workspaces CASCADE",
		"DROP TABLE audit_entries",
		"ALTER TABLE audit_entries DISABLE ROW LEVEL SECURITY",
		"ALTER TABLE workspaces DISABLE TRIGGER ALL",
		"DROP TRIGGER workspaces_refuse_early_purge ON workspaces",
		"SELECT id FROM audit_entries FOR UPDATE",
		"INSERT INTO audit_entries (id, workspace_id, event, subject_type) SELECT id, workspace_id, 'other', subject_type FROM audit_entries ON CONFLICT (id) DO UPDATE SET event = 'other'",
		"UPDATE audit_recording SET since = now()",
		"DELETE FROM audit_recording",
		"DELETE FROM workspaces WHERE slug = 'acme'",
		"DELETE FROM workspaces WHERE slug = 'recent'",
		"UPDATE workspaces SET archived_at = now() - INTERVAL '91 days' WHERE slug = 'acme'",
		"UPDATE workspaces SET archived_at = now() - INTERVAL '1 second' WHERE slug = 'acme'",
		"UPDATE workspaces SET archived_at = '-infinity' WHERE slug = 'recent'",
		"UPDATE workspaces SET archived_at = now() + INTERVAL '1 day' WHERE slug = 'acme'",
		"INSERT INTO workspaces (id, name, slug, archived_at) VALUES (gen_random_uuid(), 'New', 'new', now() - INTERVAL '91 days')",
		"INSERT INTO workspaces (id, name, slug) VALUES (gen_random_uuid(), 'Acme', 'acme') ON CONFLICT (slug) DO UPDATE SET archived_at = now() - INTERVAL '91 days'",
		"MERGE INTO workspaces w USING (SELECT 'acme' AS slug) s ON w.slug = s.slug WHEN MATCHED THEN UPDATE SET archived_at = now() - INTERVAL '91 days'",
		// One that may be purged would get the ID, and with it the entries, of another.
		`UPDATE workspaces SET id = CASE slug WHEN 'acme' THEN gen_random_uuid() ELSE '00000000-0000-0000-0000-000000000001' END WHERE slug IN ('acme', 'old')`,
	} {
		_, err := app.Exec(t.Context(), statement)
		if err == nil {
			t.Errorf("the app role may run %q", statement)
		} else if text := err.Error(); !strings.Contains(text, "SQLSTATE 42501") {
			t.Errorf("%q fails for another reason: %v", statement, err)
		}
	}
	if n := count(); n != 1 {
		t.Fatalf("%d entries after all of that, want 1", n)
	}

	// Deleting and restoring still work, also late in a transaction, and so do the settings of a
	// workspace that was deleted before.
	for _, statement := range []string{
		"BEGIN",
		"SELECT pg_sleep(0.05)",
		"UPDATE workspaces SET archived_at = now() WHERE slug = 'acme'",
		"COMMIT",
		"UPDATE workspaces SET archived_at = NULL WHERE slug = 'acme'",
		"UPDATE workspaces SET name = 'Older' WHERE slug = 'old'",
	} {
		if _, err := app.Exec(t.Context(), statement); err != nil {
			t.Fatalf("the app cannot run %q: %v", statement, err)
		}
	}

	// The end of a workspace takes its entries along, and no others.
	enter("")
	if tag, err := app.Exec(t.Context(), "DELETE FROM workspaces WHERE slug = 'old'"); err != nil || tag.RowsAffected() != 1 {
		t.Fatalf("the app cannot purge a workspace after 90 days: %v", err)
	}
	var left string
	if err := owner.QueryRow(t.Context(), "SELECT string_agg(workspace_id::text, ' ') FROM audit_entries").Scan(&left); err != nil || left != acme {
		t.Errorf("entries of %q are left (%v), want only those of Acme", left, err)
	}

	// The way back works too.
	upTo(func(p *goose.Provider) error { _, err := p.DownTo(t.Context(), auditVersion-1); return err })
	upTo(func(p *goose.Provider) error { _, err := p.Up(t.Context()); return err })
}
