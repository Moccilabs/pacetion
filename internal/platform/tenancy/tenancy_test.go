package tenancy_test

import (
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/platform/dbtest"
	"github.com/Moccilabs/pacetion/internal/platform/tenancy"
)

func TestMain(m *testing.M) { dbtest.Main(m) }

func addEvent(tx pgx.Tx, t *testing.T, workspaceID uuid.UUID) error {
	_, err := tx.Exec(t.Context(), `INSERT INTO events (id, workspace_id, type, subject_type, subject_id)
		VALUES ($1, $2, 'test.happened', 'test', $1)`, uuid.New(), workspaceID)
	return err
}

func countEvents(tx pgx.Tx, t *testing.T) (n int) {
	t.Helper()
	if err := tx.QueryRow(t.Context(), "SELECT count(*) FROM events").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// INV-1: Row-Level Security hides other workspaces even from a query without a filter.
func TestTransactionsSeeOnlyTheirWorkspace(t *testing.T) {
	t.Parallel()
	pool := dbtest.Pool(t, dbtest.New(t).AppURL())
	db := tenancy.New(pool)
	ctx := t.Context()

	a, b := uuid.New(), uuid.New()
	for id, slug := range map[uuid.UUID]string{a: "alpha", b: "beta"} {
		if _, err := pool.Exec(ctx, "INSERT INTO workspaces (id, name, slug) VALUES ($1, $2, $2)", id, slug); err != nil {
			t.Fatal(err)
		}
		if err := db.InWorkspace(ctx, id, func(tx pgx.Tx) error { return addEvent(tx, t, id) }); err != nil {
			t.Fatal(err)
		}
	}

	check := func(name string, want int, run func(func(pgx.Tx) error) error) {
		t.Helper()
		if err := run(func(tx pgx.Tx) error {
			if got := countEvents(tx, t); got != want {
				t.Errorf("%s: sees %d events, want %d", name, got, want)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	inGlobal := func(fn func(pgx.Tx) error) error { return db.InGlobal(ctx, fn) }
	check("inside a workspace", 1, func(fn func(pgx.Tx) error) error { return db.InWorkspace(ctx, a, fn) })
	// The pool reuses the connection, so this also proves that the setting does not leak.
	for range 5 {
		check("without a workspace", 0, inGlobal)
	}

	err := db.InWorkspace(ctx, a, func(tx pgx.Tx) error { return addEvent(tx, t, b) })
	if err == nil {
		t.Error("a transaction for one workspace wrote into another")
	}
	if err := db.InGlobal(ctx, func(tx pgx.Tx) error { return addEvent(tx, t, a) }); err == nil {
		t.Error("a transaction without a workspace wrote a workspace row")
	}
}

// E03-REQ-13: a long transaction sees nothing of what others do meanwhile.
func TestInSnapshot(t *testing.T) {
	t.Parallel()
	pool := dbtest.Pool(t, dbtest.New(t).AppURL())
	db := tenancy.New(pool)
	id := uuid.New()
	if _, err := pool.Exec(t.Context(), "INSERT INTO workspaces (id, name, slug) VALUES ($1, 'a', 'a')", id); err != nil {
		t.Fatal(err)
	}
	add := func() error {
		return db.InWorkspace(t.Context(), id, func(tx pgx.Tx) error { return addEvent(tx, t, id) })
	}
	if err := add(); err != nil {
		t.Fatal(err)
	}
	if err := db.InSnapshot(t.Context(), id, func(tx pgx.Tx) error {
		before := countEvents(tx, t)
		if err := add(); err != nil {
			return err
		}
		if after := countEvents(tx, t); before != 1 || after != 1 {
			t.Errorf("sees %d events and then %d, want 1", before, after)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.InSnapshot(t.Context(), id, func(tx pgx.Tx) error { return addEvent(tx, t, id) }); err == nil {
		t.Error("a transaction that only reads wrote something")
	}
}

func TestInWorkspace(t *testing.T) {
	t.Parallel()
	pool := dbtest.Pool(t, dbtest.New(t).AppURL())
	db := tenancy.New(pool)
	if err := db.InWorkspace(t.Context(), uuid.Nil, func(pgx.Tx) error { return nil }); err == nil {
		t.Error("InWorkspace accepted an empty workspace ID")
	}

	// An error rolls everything back.
	id, boom := uuid.New(), errors.New("boom")
	err := db.InWorkspace(t.Context(), id, func(tx pgx.Tx) error {
		if _, err := tx.Exec(t.Context(), "INSERT INTO workspaces (id, name, slug) VALUES ($1, 'x', 'gone')", id); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("got %v", err)
	}
	var n int
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM workspaces").Scan(&n); err != nil || n != 0 {
		t.Errorf("%d workspaces after rollback (err %v)", n, err)
	}
}

// Something about an account belongs to several workspaces at once.
func TestVisit(t *testing.T) {
	t.Parallel()
	pool := dbtest.Pool(t, dbtest.New(t).AppURL())
	db := tenancy.New(pool)
	a, b := uuid.New(), uuid.New()
	for id, slug := range map[uuid.UUID]string{a: "alpha", b: "beta"} {
		if _, err := pool.Exec(t.Context(), "INSERT INTO workspaces (id, name, slug) VALUES ($1, $2, $2)", id, slug); err != nil {
			t.Fatal(err)
		}
	}
	visit := func(tx pgx.Tx) error {
		return tenancy.Visit(t.Context(), tx, []uuid.UUID{a, b}, func(id uuid.UUID) error { return addEvent(tx, t, id) })
	}
	if err := db.InWorkspace(t.Context(), a, func(tx pgx.Tx) error {
		if err := visit(tx); err != nil {
			return err
		}
		if n := countEvents(tx, t); n != 1 {
			t.Errorf("back in the first workspace, the transaction sees %d events, want 1", n)
		}
		return addEvent(tx, t, a)
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.InGlobal(t.Context(), func(tx pgx.Tx) error {
		if err := visit(tx); err != nil {
			return err
		}
		if n := countEvents(tx, t); n != 0 {
			t.Errorf("outside again, the transaction sees %d events", n)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.InWorkspace(t.Context(), b, func(tx pgx.Tx) error {
		if n := countEvents(tx, t); n != 2 {
			t.Errorf("the second workspace has %d events, want 2", n)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
