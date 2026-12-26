package db_test

import (
	"strings"
	"testing"

	"github.com/Moccilabs/pacetion/internal/platform/dbtest"
)

// E18-REQ-05: demos can be deleted at any time, and only by a transaction for the demo. Everybody
// else's workspace stays protected as before, also from such a transaction.
func TestOnlyDemosCanBePurgedEarly(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	app := dbtest.Pool(t, d.AppURL())
	exec := func(statements ...string) error {
		tx, err := app.Begin(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback(t.Context())
		for _, statement := range statements {
			if _, err := tx.Exec(t.Context(), statement); err != nil {
				return err
			}
		}
		return tx.Commit(t.Context())
	}
	const enter = "SELECT set_config('app.demo', 'on', true)"
	must := func(statements ...string) {
		t.Helper()
		if err := exec(statements...); err != nil {
			t.Fatalf("%q: %v", statements, err)
		}
	}
	must("INSERT INTO workspaces (id, name, slug) VALUES (gen_random_uuid(), 'Acme', 'acme')")
	must(enter, "INSERT INTO workspaces (id, name, slug, is_demo) VALUES (gen_random_uuid(), 'Demo', 'demo-1', true), (gen_random_uuid(), 'Demo', 'demo-2', true)")

	for _, statements := range [][]string{
		{"DELETE FROM workspaces WHERE slug = 'acme'"},
		{enter, "DELETE FROM workspaces WHERE slug = 'acme'"},
		{enter, "DELETE FROM workspaces"},
		{"DELETE FROM workspaces WHERE slug = 'demo-1'"},
		{"SELECT set_config('app.demo', 'off', true)", "DELETE FROM workspaces WHERE slug = 'demo-1'"},
		{enter, "UPDATE workspaces SET is_demo = true WHERE slug = 'acme'"},
		{"UPDATE workspaces SET is_demo = true WHERE slug = 'acme'"},
		{enter, "UPDATE workspaces SET is_demo = false WHERE slug = 'demo-1'"},
		{enter, "INSERT INTO workspaces (id, name, slug) VALUES (gen_random_uuid(), 'Acme', 'acme') ON CONFLICT (slug) DO UPDATE SET is_demo = true"},
		{"INSERT INTO workspaces (id, name, slug, is_demo) VALUES (gen_random_uuid(), 'New', 'new', true)"},
	} {
		if err := exec(statements...); err == nil {
			t.Errorf("the app may run %q", statements)
		} else if !strings.Contains(err.Error(), "SQLSTATE 42501") {
			t.Errorf("%q fails for another reason: %v", statements, err)
		}
	}
	must(enter, "DELETE FROM workspaces WHERE slug = 'demo-1'")
	var left int
	if err := app.QueryRow(t.Context(), "SELECT count(*) FROM workspaces").Scan(&left); err != nil || left != 2 {
		t.Errorf("%d workspaces are left, want 2 (%v)", left, err)
	}
}
