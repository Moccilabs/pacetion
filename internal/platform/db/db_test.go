package db_test

import (
	"context"
	"crypto/rand"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Moccilabs/pacetion/internal/platform/db"
	"github.com/Moccilabs/pacetion/internal/platform/dbtest"
	"github.com/Moccilabs/pacetion/migrations"
)

func TestMain(m *testing.M) { dbtest.Main(m) }

// CI gate for AD-2: a new table needs a policy or a place on the list.
func TestEveryTableHasAPolicyOrIsListedAsGlobal(t *testing.T) {
	t.Parallel()
	pool := dbtest.Pool(t, dbtest.New(t).OwnerURL())
	problems, err := tablesWithoutIsolation(t, pool)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range problems {
		t.Error(p)
	}

	// Prove that the check itself catches a forgotten policy.
	for table, ddl := range map[string]string{
		"no_policy":   "CREATE TABLE no_policy (id uuid, workspace_id uuid NOT NULL)",
		"not_forced":  "CREATE TABLE not_forced (id uuid, workspace_id uuid NOT NULL); ALTER TABLE not_forced ENABLE ROW LEVEL SECURITY; CREATE POLICY p ON not_forced USING (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid)",
		"open_policy": "CREATE TABLE open_policy (id uuid, workspace_id uuid NOT NULL); ALTER TABLE open_policy ENABLE ROW LEVEL SECURITY; ALTER TABLE open_policy FORCE ROW LEVEL SECURITY; CREATE POLICY p ON open_policy USING (true)",
		"no_column":   "CREATE TABLE no_column (id uuid)",
		"open_check":  "CREATE TABLE open_check (id uuid, workspace_id uuid NOT NULL); ALTER TABLE open_check ENABLE ROW LEVEL SECURITY; ALTER TABLE open_check FORCE ROW LEVEL SECURITY; CREATE POLICY p ON open_check USING (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid) WITH CHECK (true)",
		"open_insert": "CREATE TABLE open_insert (id uuid, workspace_id uuid NOT NULL); ALTER TABLE open_insert ENABLE ROW LEVEL SECURITY; ALTER TABLE open_insert FORCE ROW LEVEL SECURITY; CREATE POLICY p ON open_insert USING (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid); CREATE POLICY extra ON open_insert FOR INSERT WITH CHECK (true)",
	} {
		if _, err := pool.Exec(t.Context(), ddl); err != nil {
			t.Fatal(err)
		}
		problems, err := tablesWithoutIsolation(t, pool)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.ContainsFunc(problems, func(p string) bool { return strings.Contains(p, table) }) {
			t.Errorf("the check accepts table %s", table)
		}
	}
}

// tablesWithoutIsolation checks both expressions of every policy: USING applies to all
// commands but INSERT, WITH CHECK to all that write. Without WITH CHECK, USING replaces it.
func tablesWithoutIsolation(t *testing.T, pool *pgxpool.Pool) ([]string, error) {
	rows, err := pool.Query(t.Context(), `
		SELECT c.relname, c.relrowsecurity AND c.relforcerowsecurity,
		       EXISTS (SELECT FROM pg_attribute a WHERE a.attrelid = c.oid AND a.attname = 'workspace_id' AND a.attnotnull),
		       EXISTS (SELECT FROM pg_policy p WHERE p.polrelid = c.oid),
		       NOT EXISTS (SELECT FROM pg_policy p WHERE p.polrelid = c.oid AND (
		           p.polcmd <> 'a' AND COALESCE(pg_get_expr(p.polqual, p.polrelid), '') NOT LIKE '%workspace_id = %app.workspace_id%'
		           OR p.polcmd IN ('a', 'w', '*') AND COALESCE(pg_get_expr(COALESCE(p.polwithcheck, p.polqual), p.polrelid), '')
		                                              NOT LIKE '%workspace_id = %app.workspace_id%'))
		FROM pg_class c
		WHERE c.relnamespace = 'public'::regnamespace AND c.relkind IN ('r', 'p')
		ORDER BY 1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	global := migrations.GlobalTables()
	var problems, tables []string
	for rows.Next() {
		var name string
		var forced, hasColumn, hasPolicy, isolates bool
		if err := rows.Scan(&name, &forced, &hasColumn, &hasPolicy, &isolates); err != nil {
			return nil, err
		}
		tables = append(tables, name)
		if !slices.Contains(global, name) && !(forced && hasColumn && hasPolicy && isolates) {
			problems = append(problems, fmt.Sprintf("table %s needs a NOT NULL workspace_id, forced Row-Level Security and a policy on app.workspace_id, "+
				"or a line in migrations/global_tables.txt", name))
		}
	}
	for _, name := range global {
		if !slices.Contains(tables, name) {
			problems = append(problems, fmt.Sprintf("migrations/global_tables.txt lists %s, but there is no such table", name))
		}
	}
	return problems, rows.Err()
}

// Foreign keys between workspace tables must include workspace_id, otherwise a row
// could point into another workspace.
func TestForeignKeysBetweenWorkspaceTablesIncludeTheWorkspace(t *testing.T) {
	t.Parallel()
	pool := dbtest.Pool(t, dbtest.New(t).OwnerURL())
	rows, err := pool.Query(t.Context(), `
		SELECT f.conname FROM pg_constraint f
		JOIN pg_class child ON child.oid = f.conrelid AND child.relrowsecurity
		JOIN pg_class parent ON parent.oid = f.confrelid AND parent.relrowsecurity
		WHERE f.contype = 'f' AND NOT EXISTS (
			SELECT FROM pg_attribute a WHERE a.attrelid = f.conrelid AND a.attnum = ANY (f.conkey) AND a.attname = 'workspace_id')`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		t.Errorf("foreign key %s does not include workspace_id", name)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
}

func TestMigrateTwiceIsSafe(t *testing.T) {
	t.Parallel()
	d := dbtest.NewEmpty(t)
	role := newRole(t, d, "")
	for range 2 {
		if err := db.Migrate(t.Context(), d.OwnerURL(), d.URLFor(role, "it's secret"), slog.New(slog.DiscardHandler)); err != nil {
			t.Fatal(err)
		}
	}
	pool, err := db.Open(t.Context(), d.URLFor(role, "it's secret"))
	if err != nil {
		t.Fatal(err)
	}
	pool.Close()
}

func TestMigrateRefusesPowerfulAppRole(t *testing.T) {
	t.Parallel()
	d := dbtest.NewEmpty(t)
	if err := db.Migrate(t.Context(), d.OwnerURL(), d.OwnerURL(), slog.New(slog.DiscardHandler)); err == nil {
		t.Error("migrate accepted the owner as app role")
	}
	role := newRole(t, d, "BYPASSRLS")
	if err := db.Migrate(t.Context(), d.OwnerURL(), d.URLFor(role, "x"), slog.New(slog.DiscardHandler)); err == nil {
		t.Error("migrate accepted a BYPASSRLS role as app role")
	}
}

// E01-REQ-02: the app refuses to run with a role that could get around isolation.
func TestOpenRefusesRolesThatCanBypassIsolation(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	for name, options := range map[string]string{
		"superuser":           "SUPERUSER",
		"bypassrls":           "BYPASSRLS",
		"member of bypassrls": "IN ROLE " + newRole(t, d, "BYPASSRLS"),
		"member of the owner": "IN ROLE postgres",
	} {
		t.Run(name, func(t *testing.T) {
			role := newRole(t, d, options)
			pool, err := db.Open(t.Context(), d.URLFor(role, "x"))
			if err == nil {
				pool.Close()
				t.Fatal("Open accepted the role")
			}
			if !strings.Contains(err.Error(), "workspace isolation") {
				t.Errorf("unhelpful error: %v", err)
			}
		})
	}
	pool, err := db.Open(t.Context(), d.AppURL())
	if err != nil {
		t.Fatalf("Open refused the limited role: %v", err)
	}
	pool.Close()
}

func TestAppRoleCannotTurnOffIsolation(t *testing.T) {
	t.Parallel()
	pool := dbtest.Pool(t, dbtest.New(t).AppURL())
	for _, sql := range []string{
		"ALTER TABLE events DISABLE ROW LEVEL SECURITY",
		"ALTER TABLE events NO FORCE ROW LEVEL SECURITY",
		"DROP POLICY workspace_isolation ON events",
		"ALTER ROLE current_user BYPASSRLS",
		"SET ROLE postgres",
		"CREATE TABLE sneaky (id int)",
		"UPDATE events SET type = 'changed'",
		"DELETE FROM events",
		"UPDATE schema_info SET min_app_version = '0.0.0'",
	} {
		if _, err := pool.Exec(t.Context(), sql); err == nil {
			t.Errorf("the app role may run %q", sql)
		}
	}
	// With this setting PostgreSQL fails instead of filtering: it does not bypass.
	if _, err := pool.Exec(t.Context(), "SET row_security = off; SELECT * FROM events"); err == nil {
		t.Error("the app role may read events with row_security off")
	}
}

func TestOpenRefusesWrongSchema(t *testing.T) {
	t.Parallel()
	t.Run("not migrated", func(t *testing.T) {
		d := dbtest.NewEmpty(t)
		assertOpenFails(t, d, "pacetion migrate")
	})
	t.Run("migration missing", func(t *testing.T) {
		d := dbtest.New(t)
		exec(t, d, "DELETE FROM goose_db_version WHERE version_id > 0")
		assertOpenFails(t, d, "pacetion migrate")
	})
	t.Run("app too old", func(t *testing.T) {
		d := dbtest.New(t)
		exec(t, d, "UPDATE schema_info SET min_app_version = '99.0.0'")
		assertOpenFails(t, d, "99.0.0")
	})
}

func assertOpenFails(t *testing.T, d dbtest.Database, want string) {
	t.Helper()
	pool, err := db.Open(t.Context(), d.AppURL())
	if err == nil {
		pool.Close()
		t.Fatal("Open succeeded")
	}
	if !strings.Contains(err.Error(), want) {
		t.Errorf("error %q does not mention %q", err, want)
	}
}

func exec(t *testing.T, d dbtest.Database, sql string) {
	t.Helper()
	if _, err := dbtest.Pool(t, d.OwnerURL()).Exec(t.Context(), sql); err != nil {
		t.Fatal(err)
	}
}

func newRole(t *testing.T, d dbtest.Database, options string) string {
	t.Helper()
	role := "role_" + strings.ToLower(rand.Text())
	exec(t, d, "CREATE ROLE "+role+" LOGIN PASSWORD 'x' "+options)
	t.Cleanup(func() {
		// Runs before the database is dropped, so its grants have to go first.
		conn, err := pgx.Connect(context.Background(), d.OwnerURL())
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close(context.Background())
		if _, err := conn.Exec(context.Background(), "DROP OWNED BY "+role+"; DROP ROLE "+role); err != nil {
			t.Error(err)
		}
	})
	return role
}
