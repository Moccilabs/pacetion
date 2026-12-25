package backup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Moccilabs/pacetion/internal/platform/db"
	"github.com/Moccilabs/pacetion/internal/platform/dbtest"
	"github.com/Moccilabs/pacetion/migrations"
)

// Migrations of a next version. The second one runs outside a transaction.
const (
	addTable = `-- +goose Up
CREATE TABLE next_things (id int PRIMARY KEY);
INSERT INTO next_things SELECT generate_series(1, 10);
UPDATE users SET name = 'changed by the upgrade';
DELETE FROM workspaces WHERE slug = 'w1';`
	addIndex = `-- +goose NO TRANSACTION
-- +goose Up
CREATE INDEX CONCURRENTLY events_type_idx ON events (type);`
	breaks = `-- +goose Up
DROP TABLE invites;
UPDATE schema_info SET min_app_version = '99.0.0';
SELECT 1 / 0;`
	works  = "-- +goose Up\nALTER TABLE users ADD COLUMN nickname text;"
	sleeps = "-- +goose Up\nSELECT pg_sleep(100);"
)

// nextVersion returns a folder with the real migrations and further ones.
func nextVersion(t *testing.T, further ...string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.CopyFS(dir, migrations.FS); err != nil {
		t.Fatal(err)
	}
	for i, sql := range further {
		setMigration(t, dir, i, sql)
	}
	return dir
}

func setMigration(t *testing.T, dir string, i int, sql string) {
	t.Helper()
	write(t, filepath.Join(dir, fmt.Sprintf("9000%d_next.sql", i+1)), sql)
}

// installed is an installation with data, and with an app role of its own: an upgrade locks
// that role out, and roles belong to the whole server.
type installed struct {
	Installation
	database dbtest.Database
	dataDir  string
	log      *syncBuffer
}

func install(t *testing.T, further ...string) installed {
	t.Helper()
	role := newRole(t)
	d := dbtest.New(t)
	log := &syncBuffer{}
	i := installed{database: d, dataDir: t.TempDir(), log: log, Installation: Installation{
		OwnerDatabaseURL: d.OwnerURL(), DatabaseURL: d.URLFor(role, "old password"), SecretKey: testKey, BackupDir: t.TempDir(),
		Log: slog.New(slog.NewTextHandler(log, nil)),
	}}
	if err := db.Migrate(t.Context(), i.OwnerDatabaseURL, i.DatabaseURL, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	execute(t, d.OwnerURL(), sampleData)
	write(t, filepath.Join(i.dataDir, "files/ab/0001"), "a local file")
	i.migrations = os.DirFS(nextVersion(t, further...))
	return i
}

func (i installed) state(t *testing.T) string {
	t.Helper()
	return state(t, i.database, i.dataDir, i.DatabaseURL)
}

func (i installed) backups(t *testing.T) []string { t.Helper(); return names(t, i.BackupDir) }

// goBack restores a backup from before an upgrade like the old version does.
func (i installed) goBack(t *testing.T, name string, change ...func(*Target)) error {
	t.Helper()
	target := Target{OwnerDatabaseURL: i.OwnerDatabaseURL, DatabaseURL: i.DatabaseURL, SecretKey: testKey, DataDir: i.dataDir,
		Replace: true, Log: slog.New(slog.NewTextHandler(t.Output(), nil))}
	for _, c := range change {
		c(&target)
	}
	_, err := Restore(t.Context(), filepath.Join(i.BackupDir, name), target)
	return err
}

func mustFail(t *testing.T, err error, mentions ...string) {
	t.Helper()
	if err == nil {
		t.Fatal("no error")
	}
	for _, want := range mentions {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the error does not mention %q: %v", want, err)
		}
	}
	if strings.Contains(err.Error(), "old password") || strings.Contains(err.Error(), testKey) {
		t.Errorf("the error shows a secret: %v", err)
	}
}

// eventually waits until a query of the owner returns true.
func eventually(t *testing.T, d dbtest.Database, condition string, args ...any) {
	t.Helper()
	conn, err := pgx.Connect(t.Context(), d.OwnerURL())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		var ok bool
		if err := conn.QueryRow(t.Context(), "SELECT "+condition, args...).Scan(&ok); err != nil {
			t.Fatal(err)
		}
		if ok {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("never true: %s", condition)
		}
	}
}

// E05-REQ-07: a verified backup exists and its name is logged before the first migration.
func TestUpgrade(t *testing.T) {
	t.Parallel()
	needClient(t)
	i := install(t, addTable, addIndex, works)
	app := dbtest.Pool(t, i.DatabaseURL)
	if err := app.Ping(t.Context()); err != nil {
		t.Fatal(err)
	}
	before := i.state(t)
	if err := Upgrade(t.Context(), i.Installation); err != nil {
		t.Fatal(err)
	}
	backups := i.backups(t)
	if len(backups) != 1 || !upgradeName.MatchString(backups[0]) {
		t.Fatalf("backups = %v", backups)
	}
	log := i.log.String()
	written, migrated := strings.Index(log, backups[0]), strings.Index(log, "applied migration")
	if written < 0 || migrated < written {
		t.Errorf("the log does not name the backup before the first migration:\n%s", log)
	}
	if strings.Contains(log, "old password") || strings.Contains(log, testKey) {
		t.Errorf("the log shows a secret:\n%s", log)
	}
	m, _, err := verify(t.Context(), filepath.Join(i.BackupDir, backups[0]))
	if err != nil || !m.DatabaseOnly || m.Files() != 0 {
		t.Errorf("manifest = %+v, %v", m, err)
	}
	eventually(t, i.database, "(SELECT count(*) = 10 FROM next_things)")
	if backups, err := db.UnfinishedUpgrade(t.Context(), dbtest.Pool(t, i.OwnerDatabaseURL)); err != nil || backups != nil {
		t.Errorf("the upgrade looks unfinished: %v, %v", backups, err)
	}

	// Nothing is pending any more: no backup, and the app stays connected.
	conn, err := pgx.Connect(t.Context(), i.DatabaseURL)
	if err != nil {
		t.Fatalf("the app cannot connect after the upgrade: %v", err)
	}
	defer conn.Close(context.Background())
	again := i.Installation
	again.BackupDir = filepath.Join(i.BackupDir, "missing")
	if err := Upgrade(t.Context(), again); err != nil {
		t.Error(err)
	}
	if err := conn.Ping(t.Context()); err != nil {
		t.Errorf("a start without pending migrations disconnected the app: %v", err)
	}
	if got := i.backups(t); !slices.Equal(got, backups) {
		t.Errorf("a start without pending migrations made a backup: %v", got)
	}
	conn.Close(t.Context())
	app.Close()

	// E05-REQ-12: the old version goes back, and local files stay.
	write(t, filepath.Join(i.dataDir, "files/cd/0002"), "added after the upgrade")
	if err := i.goBack(t, backups[0]); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(i.dataDir, "files/cd/0002")); err != nil {
		t.Error(err)
	}
	if err := os.RemoveAll(filepath.Join(i.dataDir, "files/cd")); err != nil {
		t.Fatal(err)
	}
	if after := i.state(t); after != before {
		t.Errorf("after going back:\n%s\nbefore the upgrade\n%s", after, before)
	}
}

// E05-REQ-07: nothing to lose, no backup.
func TestFreshDatabaseNeedsNoBackup(t *testing.T) {
	t.Parallel()
	role := newRole(t)
	d := dbtest.NewEmpty(t)
	in := Installation{OwnerDatabaseURL: d.OwnerURL(), DatabaseURL: d.URLFor(role, "x"), SecretKey: testKey,
		BackupDir: filepath.Join(t.TempDir(), "missing"), Log: slog.New(slog.DiscardHandler)}
	for range 2 {
		if err := Upgrade(t.Context(), in); err != nil {
			t.Fatal(err)
		}
	}
	pool, err := db.Open(t.Context(), in.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	pool.Close()
}

// E05-REQ-08: every table, right and row is as before, and the old app gets in again.
func TestFailedUpgradeIsUndone(t *testing.T) {
	t.Parallel()
	needClient(t)
	for name, tc := range map[string]struct {
		further []string
		prepare string
		change  func(context.CancelFunc, installed)
		want    string
	}{
		"third migration": {further: []string{addTable, addIndex, breaks}, want: "90003_next.sql"},
		"third migration outside a transaction": {further: []string{addTable, addIndex, strings.Replace(breaks, "-- +goose Up", "-- +goose NO TRANSACTION\n-- +goose Up", 1)},
			want: "90003_next.sql"},
		// This database claims that migrations are missing, but their tables exist already.
		"River": {further: []string{addTable, addIndex}, prepare: "DELETE FROM river_migration WHERE version > 1", want: "migrate River"},
		"other programs in the database": {further: []string{addTable, breaks}, want: "90002_next.sql", prepare: `
			CREATE SCHEMA "Other one"; CREATE TABLE "Other one".notes (id int); CREATE EXTENSION pg_trgm;
			CREATE INDEX users_name_trgm ON users USING gin (name gin_trgm_ops)`},
		"stopped by the admin": {further: []string{addTable, sleeps}, want: "interrupted", change: func(stop context.CancelFunc, i installed) {
			eventually(t, i.database, "EXISTS (SELECT FROM pg_stat_activity WHERE datname = current_database() AND state = 'active' AND query LIKE '%pg_sleep(100)%' AND pid <> pg_backend_pid())")
			stop()
		}},
	} {
		t.Run(name, func(t *testing.T) {
			i := install(t, tc.further...)
			if tc.prepare != "" {
				execute(t, i.OwnerDatabaseURL, tc.prepare)
			}
			app := dbtest.Pool(t, i.DatabaseURL)
			if err := app.Ping(t.Context()); err != nil {
				t.Fatal(err)
			}
			before := i.state(t)
			ctx, stop := context.WithCancel(t.Context())
			defer stop()
			if tc.change != nil {
				go tc.change(stop, i)
			}
			err := Upgrade(ctx, i.Installation)
			backups := i.backups(t)
			if len(backups) != 1 {
				t.Fatalf("backups = %v, error = %v", backups, err)
			}
			mustFail(t, err, tc.want, backups[0], "as it was before the upgrade")
			if after := i.state(t); after != before {
				t.Errorf("not undone:\n%s\nbefore\n%s", after, before)
			}
			// The same process with the same password, without a restart.
			if err := retry(func() error { return app.Ping(t.Context()) }); err != nil {
				t.Errorf("the old app cannot connect: %v", err)
			}
		})
	}
}

// retry allows for connections in a pool that the upgrade ended.
func retry(f func() error) (err error) {
	for range 20 {
		if err = f(); err == nil {
			return nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return err
}

// E05-REQ-08: what the old app confirmed is still there after a failure and after a success.
// Half of the writers sign in for every write, to hit the moment when the role is locked out.
func TestNoConfirmedWriteIsLost(t *testing.T) {
	t.Parallel()
	needClient(t)
	for name, last := range map[string]string{"failure": breaks, "success": works} {
		t.Run(name, func(t *testing.T) {
			i := install(t, addIndex, last)
			ctx, stop := context.WithCancel(t.Context())
			var (
				mu        sync.Mutex
				confirmed []uuid.UUID
				refused   atomic.Int32
				writers   sync.WaitGroup
			)
			const insert = "INSERT INTO workspaces (id, name, slug) VALUES ($1, 'x', $2)"
			pool := dbtest.Pool(t, i.DatabaseURL)
			for n := range 8 {
				writers.Go(func() {
					for ctx.Err() == nil {
						id := uuid.New()
						var err error
						if n%2 == 0 {
							_, err = pool.Exec(ctx, insert, id, id.String())
						} else {
							err = writeOnce(ctx, i.DatabaseURL, insert, id, id.String())
						}
						if err != nil {
							refused.Add(1)
							continue
						}
						mu.Lock()
						confirmed = append(confirmed, id)
						mu.Unlock()
					}
				})
			}
			count := func() int { mu.Lock(); defer mu.Unlock(); return len(confirmed) }
			waitFor := func(more int) {
				t.Helper()
				for target, deadline := count()+more, time.Now().Add(20*time.Second); count() < target; time.Sleep(5 * time.Millisecond) {
					if time.Now().After(deadline) {
						t.Fatal("the app cannot write")
					}
				}
			}
			waitFor(50)
			err := Upgrade(t.Context(), i.Installation)
			waitFor(50) // the old app is back, without a restart
			stop()
			writers.Wait()
			if (err != nil) != (name == "failure") {
				t.Errorf("upgrade: %v", err)
			}
			if refused.Load() == 0 {
				t.Error("the app was never cut off")
			}
			var found int
			owner := dbtest.Pool(t, i.OwnerDatabaseURL)
			if err := owner.QueryRow(t.Context(), "SELECT count(*) FROM workspaces WHERE id = ANY ($1)", confirmed).Scan(&found); err != nil {
				t.Fatal(err)
			}
			if found != len(confirmed) {
				t.Errorf("%d of %d confirmed rows are there", found, len(confirmed))
			}
			t.Logf("%d confirmed, %d refused", len(confirmed), refused.Load())
		})
	}
}

func writeOnce(ctx context.Context, url, sql string, args ...any) error {
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		return err
	}
	defer conn.Close(context.WithoutCancel(ctx))
	_, err = conn.Exec(ctx, sql, args...)
	return err
}

// E05-REQ-08, E05-REQ-09: these stop before the first migration.
func TestUpgradeThatCannotStart(t *testing.T) {
	t.Parallel()
	needClient(t)
	full := os.Getenv("PACETION_TEST_SMALL_DIR") // a file system of 2 MB
	if full == "" {
		t.Fatal("PACETION_TEST_SMALL_DIR is not set")
	}
	const moreThanFits = `INSERT INTO events (id, workspace_id, type, subject_type, subject_id, changes)
		SELECT gen_random_uuid(), w.id, 'x', 'x', w.id, jsonb_build_object('n', (SELECT string_agg(gen_random_uuid()::text, '') FROM generate_series(1, 20) WHERE n > 0))
		FROM workspaces w, generate_series(1, 500) n`
	for name, tc := range map[string]struct {
		prepare string
		change  func(*testing.T, *installed)
		cutOff  bool // the app was disconnected and is allowed in again
		want    []string
	}{
		"not enough space": {prepare: moreThanFits, want: []string{"not enough disk space", " needs ", "MB free", full},
			change: func(_ *testing.T, i *installed) { i.BackupDir = full }},
		"disk fills up": {prepare: moreThanFits, cutOff: true, want: []string{"disk is full", " needs up to ", "MB free", full},
			change: func(_ *testing.T, i *installed) {
				i.BackupDir = full
				calls := 0
				i.freeSpace = func(dir string) (int64, bool) {
					if calls++; calls == 1 {
						return 1 << 40, true // someone else fills the disk after the check
					}
					return freeSpace(dir)
				}
			}},
		"no backup folder": {want: []string{"PACETION_BACKUP_DIR"},
			change: func(_ *testing.T, i *installed) { i.BackupDir = filepath.Join(i.BackupDir, "missing") }},
		"another app role is connected": {want: []string{"docker compose stop app", "can write"}, change: func(t *testing.T, i *installed) {
			i.DatabaseURL = i.database.URLFor(newRole(t), "new role")
		}},
	} {
		t.Run(name, func(t *testing.T) {
			i := install(t, addTable)
			if tc.prepare != "" {
				execute(t, i.OwnerDatabaseURL, tc.prepare)
			}
			appURL := i.DatabaseURL
			app, err := pgx.Connect(t.Context(), appURL)
			if err != nil {
				t.Fatal(err)
			}
			defer app.Close(context.Background())
			tc.change(t, &i)
			before := state(t, i.database, i.dataDir, appURL)
			mustFail(t, Upgrade(t.Context(), i.Installation), append(tc.want, "database is as it was")...)
			if after := state(t, i.database, i.dataDir, appURL); after != before {
				t.Errorf("changed:\n%s\nbefore\n%s", after, before)
			}
			if err := app.Ping(t.Context()); (err != nil) != tc.cutOff {
				t.Errorf("the connection of the app: %v", err)
			}
			if err := writeOnce(t.Context(), appURL, "SELECT 1"); err != nil {
				t.Errorf("the app cannot connect again: %v", err)
			}
			if _, err := os.Stat(i.BackupDir); err == nil {
				if left := i.backups(t); len(left) > 0 {
					t.Errorf("left %v", left)
				}
			}
		})
	}
}

// E05-REQ-08: an owner that is no superuser needs two rights to cut the app off. Without
// them, the admin has to stop the app.
func TestUpgradeWithoutTheRightToDisconnect(t *testing.T) {
	t.Parallel()
	needClient(t)
	d := dbtest.NewEmpty(t)
	owner, app := limitedOwner(t, d)
	execute(t, d.OwnerURL(), "ALTER ROLE "+owner+" BYPASSRLS")
	in := Installation{OwnerDatabaseURL: d.URLFor(owner, "x"), DatabaseURL: d.URLFor(app, "x"), SecretKey: testKey,
		Log: slog.New(slog.NewTextHandler(t.Output(), nil))}
	if err := Upgrade(t.Context(), in); err != nil {
		t.Fatal(err)
	}
	execute(t, in.OwnerDatabaseURL, sampleData)
	in.migrations = os.DirFS(nextVersion(t, addTable, breaks))
	empty := t.TempDir()
	before := state(t, d, empty, in.DatabaseURL)
	for _, tc := range []struct {
		grant     string
		connected bool
		want      string
	}{
		{"", true, "docker compose stop app"},
		{"", false, "90002_next.sql"},
		{"pg_signal_backend", true, "docker compose stop app"}, // connections that are signing in stay invisible
		{"pg_read_all_stats", true, "90002_next.sql"},
	} {
		if tc.grant != "" {
			execute(t, d.OwnerURL(), "GRANT "+tc.grant+" TO "+owner)
		}
		in.BackupDir = t.TempDir()
		var conn *pgx.Conn
		if tc.connected {
			var err error
			if conn, err = pgx.Connect(t.Context(), in.DatabaseURL); err != nil {
				t.Fatal(err)
			}
		}
		mustFail(t, Upgrade(t.Context(), in), tc.want)
		started := tc.want == "90002_next.sql"
		if got := len(names(t, in.BackupDir)); (got == 1) != started {
			t.Errorf("%+v: %d backups", tc, got)
		}
		if conn != nil {
			if err := conn.Ping(t.Context()); (err != nil) != started {
				t.Errorf("%+v: the connection of the app: %v", tc, err)
			}
			conn.Close(context.Background())
			eventually(t, d, "NOT EXISTS (SELECT FROM pg_stat_activity WHERE datname = current_database() AND usename = $1)", app)
		}
		if after := state(t, d, empty, in.DatabaseURL); after != before {
			t.Errorf("%+v changed:\n%s\nbefore\n%s", tc, after, before)
		}
	}
}

const helperVariable = "PACETION_TEST_UPGRADE"

// helperConfig says what the helper does: an upgrade, or a restore if File is set.
type helperConfig struct {
	OwnerDatabaseURL, DatabaseURL, SecretKey, BackupDir string
	Migrations                                          string
	File, DataDir                                       string
}

// helper is the whole program when a test starts this binary to kill it.
func helper(config string) int {
	var c helperConfig
	if err := json.Unmarshal([]byte(config), &c); err != nil {
		fmt.Println(err)
		return 2
	}
	log := slog.New(slog.NewTextHandler(os.Stdout, nil))
	var err error
	if c.File != "" {
		_, err = Restore(context.Background(), c.File, Target{OwnerDatabaseURL: c.OwnerDatabaseURL, DatabaseURL: c.DatabaseURL,
			SecretKey: c.SecretKey, DataDir: c.DataDir, Replace: true, Log: log})
	} else {
		err = Upgrade(context.Background(), Installation{OwnerDatabaseURL: c.OwnerDatabaseURL, DatabaseURL: c.DatabaseURL,
			SecretKey: c.SecretKey, BackupDir: c.BackupDir, Log: log, migrations: os.DirFS(c.Migrations)})
	}
	if err != nil {
		fmt.Println(err)
		return 1
	}
	return 0
}

// kill runs an upgrade in another process and kills it once condition is true.
func (i installed) kill(t *testing.T, migrations, condition string) {
	t.Helper()
	i.killHelper(t, helperConfig{Migrations: migrations}, condition)
}

func (i installed) killHelper(t *testing.T, c helperConfig, condition string) {
	t.Helper()
	c.OwnerDatabaseURL, c.DatabaseURL, c.SecretKey, c.BackupDir, c.DataDir = i.OwnerDatabaseURL, i.DatabaseURL, i.SecretKey, i.BackupDir, i.dataDir
	config, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), helperVariable+"="+string(config))
	cmd.Stdout, cmd.Stderr = t.Output(), t.Output()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	eventually(t, i.database, "EXISTS (SELECT FROM pg_stat_activity WHERE datname = current_database() AND pid <> pg_backend_pid() AND "+condition+")")
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err == nil {
		t.Fatal("the program ended before it was killed")
	}
}

// hold keeps a lock until release is called.
func hold(t *testing.T, url, lock string) (release func()) {
	t.Helper()
	conn, err := pgx.Connect(t.Context(), url)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(t.Context(), "BEGIN; "+lock); err != nil {
		t.Fatal(err)
	}
	release = func() { _ = conn.Close(context.Background()) }
	t.Cleanup(release)
	return release
}

// E05-REQ-08: running `migrate` again after it was killed is safe.
func TestKilledUpgrade(t *testing.T) {
	t.Parallel()
	needClient(t)

	t.Run("during the backup", func(t *testing.T) {
		i := install(t)
		// pg_dump waits for this lock. The space check does not look at partitioned tables.
		execute(t, i.OwnerDatabaseURL, "CREATE TABLE blocker (id int) PARTITION BY LIST (id)")
		before := i.state(t)
		release := hold(t, i.OwnerDatabaseURL, "LOCK TABLE blocker IN ACCESS EXCLUSIVE MODE")
		next := nextVersion(t, addTable, breaks)
		i.kill(t, next, "application_name = 'pg_dump' AND wait_event_type = 'Lock'")
		release()
		if err := writeOnce(t.Context(), i.DatabaseURL, "SELECT 1"); err == nil {
			t.Error("the app got in while the upgrade was unfinished")
		}
		i.migrations = os.DirFS(next)
		// No migration ran, so the app gets in again although this attempt cannot start.
		full := i.Installation
		full.freeSpace = func(string) (int64, bool) { return 0, true }
		mustFail(t, Upgrade(t.Context(), full), "not enough disk space", tempPrefix, "database is as it was")
		if after := i.state(t); after != before {
			t.Errorf("changed:\n%s\nbefore\n%s", after, before)
		}
		mustFail(t, Upgrade(t.Context(), i.Installation), "90002_next.sql", "as it was before the upgrade")
		if after := i.state(t); after != before {
			t.Errorf("not undone:\n%s\nbefore\n%s", after, before)
		}
		setMigration(t, next, 1, works)
		if err := Upgrade(t.Context(), i.Installation); err != nil {
			t.Error(err)
		}
	})

	t.Run("between migrations", func(t *testing.T) {
		i := install(t)
		before := i.state(t)
		next := nextVersion(t, addTable, sleeps)
		i.kill(t, next, "state = 'active' AND query LIKE '%pg_sleep(100)%'")
		first := beforeUpgrade(t, i)
		if len(first) != 1 {
			t.Fatalf("backups = %v", i.backups(t))
		}
		// The old version must not let the app in, or forget the name of the backup.
		between := i.state(t)
		old, full := i.Installation, i.Installation
		old.migrations = nil
		mustFail(t, Upgrade(t.Context(), old), "between two versions", "restore -replace "+first[0], "newer version again")
		full.migrations = os.DirFS(next)
		full.freeSpace = func(string) (int64, bool) { return 0, true }
		mustFail(t, Upgrade(t.Context(), full), "not enough disk space", "stays disconnected", first[0])
		if after := i.state(t); after != between || !strings.Contains(after, first[0]) {
			t.Errorf("changed:\n%s\nbefore\n%s", after, between)
		}
		i.migrations = os.DirFS(next)
		setMigration(t, next, 1, breaks)
		// More failures than backups are kept. The first one stays: only it has the old version.
		for range upgradesToKeep + 1 {
			mustFail(t, Upgrade(t.Context(), i.Installation), "90002_next.sql", first[0])
		}
		if got := beforeUpgrade(t, i); len(got) != upgradesToKeep+1 || got[0] != first[0] {
			t.Errorf("kept %v, want %s and the newest %d", got, first[0], upgradesToKeep)
		}
		if !strings.Contains(i.log.String(), "interrupted") || !strings.Contains(i.log.String(), first[0]) {
			t.Errorf("the log does not name the first backup:\n%s", i.log.String())
		}
		if err := writeOnce(t.Context(), i.DatabaseURL, "SELECT 1"); err != nil {
			t.Errorf("the app cannot connect: %v", err)
		}
		setMigration(t, next, 1, works)
		if err := Upgrade(t.Context(), i.Installation); err != nil {
			t.Fatal(err)
		}
		eventually(t, i.database, "(SELECT count(*) = 10 FROM next_things)")
		if err := i.goBack(t, first[0]); err != nil {
			t.Fatal(err)
		}
		if after := i.state(t); after != before {
			t.Errorf("after going back:\n%s\nbefore\n%s", after, before)
		}
	})

	t.Run("after the last migration", func(t *testing.T) {
		i := install(t, addTable)
		if err := Upgrade(t.Context(), i.Installation); err != nil {
			t.Fatal(err)
		}
		done := i.state(t)
		app, err := db.ParseAppRole(i.DatabaseURL)
		if err != nil {
			t.Fatal(err)
		}
		// What is there before the last transaction, which lets the app in.
		if err := db.MarkUpgrade(t.Context(), dbtest.Pool(t, i.OwnerDatabaseURL), i.backups(t)); err != nil {
			t.Fatal(err)
		}
		execute(t, i.OwnerDatabaseURL, app.LockOut())
		if err := Upgrade(t.Context(), i.Installation); err != nil {
			t.Fatal(err)
		}
		if after := i.state(t); after != done {
			t.Errorf("not finished:\n%s\nwant\n%s", after, done)
		}
	})

	t.Run("during the undo", func(t *testing.T) {
		i := install(t)
		before := i.state(t)
		// These migrations do not need the lock that is held here, but the undo does.
		next := nextVersion(t, "-- +goose Up\nCREATE TABLE next_things (id int);", "-- +goose Up\nSELECT 1 / 0;")
		release := hold(t, i.OwnerDatabaseURL, "LOCK TABLE users IN ACCESS SHARE MODE")
		i.kill(t, next, "application_name = 'psql' AND wait_event_type = 'Lock' AND query LIKE '%DROP SCHEMA public%'")
		release()
		eventually(t, i.database, "NOT EXISTS (SELECT FROM pg_stat_activity WHERE datname = current_database() AND application_name = 'psql')")
		if err := writeOnce(t.Context(), i.DatabaseURL, "SELECT 1"); err == nil {
			t.Error("the app got in between two versions")
		}
		first := beforeUpgrade(t, i)
		setMigration(t, next, 1, works)
		i.migrations = os.DirFS(next)
		if err := Upgrade(t.Context(), i.Installation); err != nil {
			t.Fatal(err)
		}
		if err := writeOnce(t.Context(), i.DatabaseURL, "SELECT nickname FROM users"); err != nil {
			t.Error(err)
		}
		if err := i.goBack(t, first[0]); err != nil {
			t.Fatal(err)
		}
		if after := i.state(t); after != before {
			t.Errorf("after going back:\n%s\nbefore\n%s", after, before)
		}
	})
}

func beforeUpgrade(t *testing.T, i installed) []string {
	t.Helper()
	found, err := backupsNamed(i.BackupDir, upgradeName)
	if err != nil {
		t.Fatal(err)
	}
	return found
}

// E05-REQ-08: the undo locks the app out first, because the upgrade may have let it in. When
// the undo fails, the app stays out and the message says so.
func TestUndo(t *testing.T) {
	t.Parallel()
	needClient(t)
	i := install(t)
	pool := dbtest.Pool(t, i.OwnerDatabaseURL)
	app, err := db.ParseAppRole(i.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	pg, err := newClient(i.OwnerDatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	dump := filepath.Join(t.TempDir(), dumpName)
	if err := pg.dumpToPutBack(t.Context(), pool, dump); err != nil {
		t.Fatal(err)
	}
	before := i.state(t)
	undo := func(dump string) error {
		return i.undo(t.Context(), pool, pg, app, dump, "/backups/this.tar.gz", nil, errors.New("the cause"))
	}
	conn, err := pgx.Connect(t.Context(), i.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	mustFail(t, undo("/no/dump"), "the cause", "could not be put back", "stays disconnected", "restore -replace", "/backups/this.tar.gz")
	if err := conn.Ping(t.Context()); err == nil {
		t.Error("the app is still connected")
	}
	if err := writeOnce(t.Context(), i.DatabaseURL, "SELECT 1"); err == nil {
		t.Error("the app can connect after a failed undo")
	}

	// It cannot be locked out because of another program. The database goes back all the same.
	execute(t, i.OwnerDatabaseURL, "DELETE FROM workspaces")
	other := install(t)
	otherApp, err := db.ParseAppRole(other.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	execute(t, i.OwnerDatabaseURL, "GRANT INSERT ON users TO "+otherApp.Name)
	writer, err := pgx.Connect(t.Context(), i.database.URLFor(otherApp.Name, otherApp.Password))
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close(context.Background())
	mustFail(t, undo(dump), "the cause", "could not be disconnected again", otherApp.Name, "as it was before the upgrade")
	if after := i.state(t); after != before {
		t.Errorf("not undone:\n%s\nbefore\n%s", after, before)
	}
}

// The clock was wrong before: the new backup has the oldest name, but only it is of use.
func TestNewBackupStaysWhenTheClockWentBack(t *testing.T) {
	t.Parallel()
	needClient(t)
	i := install(t, addTable)
	for n := range upgradesToKeep {
		write(t, filepath.Join(i.BackupDir, fileName(upgradePrefix, time.Date(2099, 1, n+1, 0, 0, 0, 0, time.UTC))), "x")
	}
	if err := Upgrade(t.Context(), i.Installation); err != nil {
		t.Fatal(err)
	}
	if got := i.backups(t); len(got) != upgradesToKeep+1 || !strings.Contains(i.log.String(), got[0]) {
		t.Errorf("kept %v", got)
	}
}

// Running `restore -replace` again after it was killed works, also when the kill was during
// the undo: then the database has the backup, but the local files are still the old ones.
func TestRestoreReplaceAfterAKill(t *testing.T) {
	t.Parallel()
	needClient(t)
	other := install(t) // first, because its role gets rights in the database of i
	i := install(t)
	full, err := Create(t.Context(), Source{OwnerDatabaseURL: other.OwnerDatabaseURL, SecretKey: testKey, DataDir: other.dataDir, BackupDir: i.BackupDir})
	if err != nil {
		t.Fatal(err)
	}
	// Putting this table back takes long.
	execute(t, i.OwnerDatabaseURL, `CREATE FUNCTION slow(int) RETURNS boolean LANGUAGE plpgsql AS 'BEGIN RETURN true; END';
		CREATE TABLE slow_rows (id int CHECK (public.slow(id))); INSERT INTO slow_rows VALUES (1);
		CREATE OR REPLACE FUNCTION slow(int) RETURNS boolean LANGUAGE plpgsql AS 'BEGIN PERFORM pg_sleep(100); RETURN true; END'`)
	write(t, filepath.Join(i.dataDir, "files/zz/old"), "x")
	files := filepath.Join(i.dataDir, filesDir)
	if err := os.Chmod(files, 0o555); err != nil { // it cannot be moved, which is the last step
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(files, 0o755) })
	i.killHelper(t, helperConfig{File: full.Path}, "application_name = 'psql' AND wait_event = 'PgSleep'")
	if err := os.Chmod(files, 0o755); err != nil {
		t.Fatal(err)
	}
	// The server notices that psql is gone when the function returns.
	execute(t, i.OwnerDatabaseURL, "SELECT pg_terminate_backend(pid, 5000) FROM pg_stat_activity WHERE datname = current_database() AND application_name = 'psql'")
	if _, err := os.Stat(filepath.Join(files, "zz/old")); err != nil {
		t.Error(err)
	}
	if err := i.goBack(t, filepath.Base(full.Path)); err != nil {
		t.Fatal(err)
	}
	if got, want := names(t, files), names(t, filepath.Join(other.dataDir, filesDir)); !slices.Equal(got, want) {
		t.Errorf("files = %v, want %v", got, want)
	}
	eventually(t, i.database, "(SELECT count(*) = 20 FROM workspaces) AND to_regclass('slow_rows') IS NULL")
	if err := writeOnce(t.Context(), i.DatabaseURL, "SELECT 1"); err != nil {
		t.Errorf("the app cannot connect: %v", err)
	}
}

// E05-REQ-12: what `restore -replace` refuses, and that it changes nothing then.
func TestRestoreReplace(t *testing.T) {
	t.Parallel()
	needClient(t)
	other := install(t) // first, because its role gets rights in the database of i
	i := install(t, addTable)
	if err := Upgrade(t.Context(), i.Installation); err != nil {
		t.Fatal(err)
	}
	backup := i.backups(t)[0]
	elsewhere := func(tgt *Target) {
		tgt.OwnerDatabaseURL, tgt.DatabaseURL = other.OwnerDatabaseURL, other.DatabaseURL
	}
	empty := dbtest.NewEmpty(t)
	refuse := func(want string, name string, change ...func(*Target)) {
		t.Helper()
		before, otherBefore := i.state(t), other.state(t)
		mustFail(t, i.goBack(t, name, change...), want)
		if i.state(t) != before || other.state(t) != otherBefore {
			t.Errorf("%s: the refused restore changed something", want)
		}
	}
	refuse("already contains data", backup, func(tgt *Target) { tgt.Replace = false })
	refuse("another installation", backup, elsewhere)
	refuse("only the database", backup, func(tgt *Target) {
		tgt.OwnerDatabaseURL, tgt.DatabaseURL, tgt.DataDir, tgt.Replace = empty.OwnerURL(), empty.URLFor("nobody_yet", "x"), t.TempDir(), false
	})
	refuse("PACETION_SECRET_KEY", backup, func(tgt *Target) { tgt.SecretKey = "another-key-another-key-another-key" })

	conn, err := pgx.Connect(t.Context(), i.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	refuse("stop it first", backup)
	conn.Close(t.Context())
	eventually(t, i.database, "NOT EXISTS (SELECT FROM pg_stat_activity WHERE datname = current_database() AND usename LIKE 'restored%')")

	write(t, filepath.Join(i.BackupDir, "damaged"), "x")
	refuse("damaged", "damaged")
	m := testManifest(t)
	m.DatabaseOnly = true
	if m.DatabaseID, err = databaseID(t.Context(), dbtest.Pool(t, i.OwnerDatabaseURL)); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(i.BackupDir, "garbage"), string(handmade(t, m, entry{name: dumpName, content: "garbage"})))
	refuse("pg_restore", "garbage")

	// The data arrives, and then a migration of River fails.
	stale := install(t)
	execute(t, stale.OwnerDatabaseURL, "DELETE FROM river_migration WHERE version > 1")
	full, err := Create(t.Context(), Source{OwnerDatabaseURL: stale.OwnerDatabaseURL, SecretKey: testKey, DataDir: stale.dataDir, BackupDir: i.BackupDir})
	if err != nil {
		t.Fatal(err)
	}
	refuse("migrate River", filepath.Base(full.Path))
	// A role that was locked out before is locked out again.
	app, err := db.ParseAppRole(i.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	execute(t, i.OwnerDatabaseURL, app.LockOut())
	refuse("migrate River", filepath.Base(full.Path))

	// A complete backup replaces the local files as well.
	full, err = Create(t.Context(), Source{OwnerDatabaseURL: other.OwnerDatabaseURL, SecretKey: testKey, DataDir: other.dataDir, BackupDir: other.BackupDir})
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(i.dataDir, "files/zz/gone"), "x")
	if err := other.goBack(t, filepath.Base(full.Path), func(tgt *Target) {
		tgt.OwnerDatabaseURL, tgt.DatabaseURL, tgt.DataDir = i.OwnerDatabaseURL, i.DatabaseURL, i.dataDir
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(i.dataDir, "files/zz/gone")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a file that the backup does not have: %v", err)
	}

	// Also when it has no files.
	if err := os.RemoveAll(filepath.Join(other.dataDir, filesDir)); err != nil {
		t.Fatal(err)
	}
	other.BackupDir = t.TempDir()
	full, err = Create(t.Context(), Source{OwnerDatabaseURL: other.OwnerDatabaseURL, SecretKey: testKey, DataDir: other.dataDir, BackupDir: other.BackupDir})
	if err != nil {
		t.Fatal(err)
	}
	if err := other.goBack(t, filepath.Base(full.Path), func(tgt *Target) {
		tgt.OwnerDatabaseURL, tgt.DatabaseURL, tgt.DataDir = i.OwnerDatabaseURL, i.DatabaseURL, i.dataDir
	}); err != nil {
		t.Fatal(err)
	}
	if left := names(t, i.dataDir); len(left) > 0 {
		t.Errorf("the data folder still has %v", left)
	}
	var pool *pgxpool.Pool
	if pool, err = db.Open(t.Context(), i.DatabaseURL); err != nil {
		t.Fatal(err)
	}
	pool.Close()
}

func TestPruneSparesTheUnfinishedUpgrade(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	at := func(n int) string { return fileName(upgradePrefix, time.Date(2026, 1, n, 0, 0, 0, 0, time.UTC)) }
	for n := range 6 {
		write(t, filepath.Join(dir, at(n+1)), "x")
	}
	write(t, filepath.Join(dir, scheduledAt(time.Now())), "x")
	if err := prune(dir, upgradeName, 3, at(2)); err != nil {
		t.Fatal(err)
	}
	if got, want := names(t, dir), []string{at(2), at(4), at(5), at(6), scheduledAt(time.Now())}; !slices.Equal(got[:4], want[:4]) || len(got) != 5 {
		t.Errorf("kept %v", got)
	}
}
