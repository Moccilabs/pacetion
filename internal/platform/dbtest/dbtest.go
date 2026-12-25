// Package dbtest gives every test its own migrated database, so tests run in parallel.
package dbtest

import (
	"context"
	"crypto/rand"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Moccilabs/pacetion/internal/platform/db"
)

// envURL points to a PostgreSQL superuser on a server that is only used for tests.
const envURL = "PACETION_TEST_DATABASE_URL"

var (
	server   *url.URL
	template string
	appRole  string
)

// Main prepares a migrated template database for the tests of one package. Call it from TestMain.
func Main(m *testing.M) {
	os.Exit(run(m))
}

func run(m *testing.M) int {
	raw := os.Getenv(envURL)
	if raw == "" {
		fmt.Fprintf(os.Stderr, "%s is not set. Run the tests with `make test`, which starts a database.\n", envURL)
		return 1
	}
	var err error
	if server, err = url.Parse(raw); err != nil {
		fmt.Fprintf(os.Stderr, "%s is not a URL\n", envURL)
		return 1
	}
	suffix := strings.ToLower(rand.Text()[:10])
	template, appRole = "tpl_"+suffix, "app_"+suffix
	ctx := context.Background()
	defer func() {
		_ = admin(ctx, "DROP DATABASE IF EXISTS "+template+" WITH (FORCE)")
		_ = admin(ctx, "DROP ROLE IF EXISTS "+appRole)
	}()
	if err := admin(ctx, "CREATE DATABASE "+template); err != nil {
		fmt.Fprintln(os.Stderr, "create template database:", err)
		return 1
	}
	d := Database{name: template}
	if err := db.Migrate(ctx, d.OwnerURL(), d.AppURL(), slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		fmt.Fprintln(os.Stderr, "migrate template database:", err)
		return 1
	}
	return m.Run()
}

// Database is one test's own database.
type Database struct{ name string }

// New returns a migrated database that is dropped when the test ends.
func New(t testing.TB) Database {
	t.Helper()
	return create(t, " TEMPLATE "+template)
}

// NewEmpty returns a database without any tables.
func NewEmpty(t testing.TB) Database {
	t.Helper()
	return create(t, "")
}

func create(t testing.TB, options string) Database {
	t.Helper()
	d := Database{name: "test_" + strings.ToLower(rand.Text())}
	if err := admin(t.Context(), "CREATE DATABASE "+d.name+options); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := admin(context.Background(), "DROP DATABASE "+d.name+" WITH (FORCE)"); err != nil {
			t.Error(err)
		}
	})
	return d
}

// OwnerURL connects as the owner of the tables, like `migrate` does.
func (d Database) OwnerURL() string {
	u := *server
	u.Path = "/" + d.name
	return u.String()
}

// AppURL connects as the limited role, like `serve` does.
func (d Database) AppURL() string { return d.URLFor(appRole, "app-password") }

// URLFor connects as any role.
func (d Database) URLFor(role, password string) string {
	u := *server
	u.Path = "/" + d.name
	u.User = url.UserPassword(role, password)
	return u.String()
}

// Pool opens a pool that is closed when the test ends.
func Pool(t testing.TB, url string) *pgxpool.Pool {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func admin(ctx context.Context, sql string) error {
	conn, err := pgx.Connect(ctx, server.String())
	if err != nil {
		return err
	}
	defer conn.Close(ctx)
	_, err = conn.Exec(ctx, sql)
	return err
}
