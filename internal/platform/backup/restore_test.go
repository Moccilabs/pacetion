package backup

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivermigrate"

	"github.com/Moccilabs/pacetion/internal/platform/db"
	"github.com/Moccilabs/pacetion/internal/platform/dbtest"
)

// syncBuffer is a log that a test reads while it is written.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func execute(t *testing.T, url, sql string) {
	t.Helper()
	conn, err := pgx.Connect(t.Context(), url)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	if _, err := conn.Exec(t.Context(), sql); err != nil {
		t.Fatal(err)
	}
}

const sampleData = `
	INSERT INTO users (id, name, email, password_hash) VALUES
		('00000000-0000-7000-8000-000000000001', 'Rafi', 'rafi@company.com', 'hash');
	INSERT INTO workspaces (id, name, slug)
		SELECT gen_random_uuid(), 'Workspace ' || n, 'w' || n FROM generate_series(1, 20) n;
	INSERT INTO events (id, workspace_id, type, subject_type, subject_id, changes)
		SELECT gen_random_uuid(), w.id, 'workspace.created', 'workspace', w.id, '{"name": ["\\.", "ü\n:x"]}'
		FROM workspaces w, generate_series(1, 50);`

// fill adds rows and files.
func fill(t *testing.T, d dbtest.Database) Source {
	t.Helper()
	s := source(t, d)
	execute(t, d.OwnerURL(), sampleData)
	write(t, filepath.Join(s.DataDir, "files/ab/0001"), "\x00binary\xff")
	write(t, filepath.Join(s.DataDir, "files/cd/0002"), strings.Repeat("large", 100_000))
	return s
}

// filledBackup returns a backup of an installation with data.
func filledBackup(t *testing.T) string {
	t.Helper()
	res, err := Create(t.Context(), fill(t, dbtest.New(t)))
	if err != nil {
		t.Fatal(err)
	}
	return res.Path
}

// newRole names an app role that does not exist yet. Roles belong to the whole server and
// the tests run in parallel, so they cannot share one. Call it before creating databases:
// the role can only be dropped after them.
func newRole(t *testing.T) string {
	t.Helper()
	role := "restored_" + strings.ToLower(rand.Text()[:10])
	t.Cleanup(func() {
		conn, err := pgx.Connect(context.Background(), os.Getenv("PACETION_TEST_DATABASE_URL"))
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close(context.Background())
		if _, err := conn.Exec(context.Background(), "DROP ROLE IF EXISTS "+role); err != nil {
			t.Error(err)
		}
	})
	return role
}

func target(t *testing.T, d dbtest.Database, role string) Target {
	return Target{OwnerDatabaseURL: d.OwnerURL(), DatabaseURL: d.URLFor(role, "new password"), SecretKey: testKey, DataDir: t.TempDir(),
		Log: slog.New(slog.NewTextHandler(t.Output(), nil))}
}

// state describes everything a restore may change: definitions, rows, rights, the app role and
// files. The app role shows up as "app", so that two installations can be compared.
func state(t *testing.T, d dbtest.Database, dataDir, appURL string) string {
	t.Helper()
	app, err := db.ParseAppRole(appURL)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := pgx.Connect(t.Context(), d.OwnerURL())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	var out strings.Builder
	rows, _ := conn.Query(t.Context(), `
		SELECT format('%s %s %s %s %s', relname, relkind, relrowsecurity, relforcerowsecurity, relacl) FROM pg_class
		WHERE relnamespace = 'public'::regnamespace
		UNION ALL SELECT format('schema %s', nspacl) FROM pg_namespace WHERE nspname = 'public'
		UNION ALL SELECT format('column %s.%s %s', table_name, column_name, data_type) FROM information_schema.columns WHERE table_schema = 'public'
		UNION ALL SELECT format('policy %s %s %s', tablename, policyname, qual) FROM pg_policies
		UNION ALL SELECT format('constraint %s %s', conname, pg_get_constraintdef(oid)) FROM pg_constraint WHERE connamespace = 'public'::regnamespace
		UNION ALL SELECT format('function %s %s %s %s %s', oid::regprocedure, proowner::regrole, prosecdef, proconfig, proacl) FROM pg_proc WHERE pronamespace = 'public'::regnamespace
		UNION ALL SELECT format('index %s', indexdef) FROM pg_indexes WHERE schemaname = 'public'
		UNION ALL SELECT format('sequence %s %s', sequencename, last_value) FROM pg_sequences WHERE schemaname = 'public'
		UNION ALL SELECT format('comment %s %s', relname, obj_description(oid, 'pg_class')) FROM pg_class
			WHERE relnamespace = 'public'::regnamespace AND obj_description(oid, 'pg_class') IS NOT NULL
		UNION ALL SELECT format('extension %s', extname) FROM pg_extension
		UNION ALL SELECT format('role %s %s %s', rolname, rolbypassrls, rolcanlogin) FROM pg_roles WHERE rolname = $1
		ORDER BY 1`, app.Name)
	lines, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprintln(&out, strings.Join(lines, "\n"))
	rows, _ = conn.Query(t.Context(), "SELECT relname FROM pg_class WHERE relnamespace = 'public'::regnamespace AND relkind = 'r' ORDER BY 1")
	tables, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	for _, table := range tables {
		var content string
		err := conn.QueryRow(t.Context(), fmt.Sprintf(
			"SELECT count(*) || ' ' || coalesce(md5(string_agg(t::text, E'\\n' ORDER BY t::text)), '') FROM %s t", table)).Scan(&content)
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintln(&out, "rows", table, content)
	}
	err = filepath.WalkDir(dataDir, func(name string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			fmt.Fprintln(&out, "folder", strings.TrimPrefix(name, dataDir))
			return err
		}
		content, err := os.ReadFile(name)
		fmt.Fprintf(&out, "file %s %x\n", strings.TrimPrefix(name, dataDir), sha256.Sum256(content))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return strings.ReplaceAll(out.String(), app.Name, "app")
}

// E05-REQ-03: into a new database, and into one where the app ran but nobody signed up.
func TestRestore(t *testing.T) {
	t.Parallel()
	needClient(t)
	role := newRole(t)
	from := dbtest.NewEmpty(t)
	appURL := from.URLFor(role, "old password")
	if err := db.Migrate(t.Context(), from.OwnerURL(), appURL, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	s := fill(t, from)
	res, err := Create(t.Context(), s)
	if err != nil {
		t.Fatal(err)
	}
	file, want := res.Path, state(t, from, s.DataDir, appURL)
	for name, to := range map[string]dbtest.Database{"new database": dbtest.NewEmpty(t), "migrated database": dbtest.New(t)} {
		t.Run(name, func(t *testing.T) {
			tgt := target(t, to, role)
			if name == "migrated database" {
				execute(t, to.OwnerURL(), "INSERT INTO instance_setup (token_hash) VALUES ('old'); INSERT INTO login_attempts (id, email) VALUES (gen_random_uuid(), 'x')")
				if err := os.MkdirAll(filepath.Join(tgt.DataDir, "files/empty"), 0o755); err != nil {
					t.Fatal(err)
				}
				write(t, filepath.Join(tgt.DataDir, stagingPrefix+"killed", dumpName), "x")
			}
			m, err := Restore(t.Context(), file, tgt)
			if err != nil {
				t.Fatal(err)
			}
			if m.Files() != 2 {
				t.Errorf("manifest = %+v", m)
			}
			if got := state(t, to, tgt.DataDir, tgt.DatabaseURL); got != want {
				t.Errorf("the restored installation differs:\n%s\nwant\n%s", got, want)
			}
			// The app starts, and its role is still limited.
			pool, err := db.Open(t.Context(), tgt.DatabaseURL)
			if err != nil {
				t.Fatal(err)
			}
			defer pool.Close()
			var events int
			if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM events").Scan(&events); err != nil || events != 0 {
				t.Errorf("the app role sees %d events without a workspace, %v", events, err)
			}
			if _, err := Restore(t.Context(), file, tgt); err == nil {
				t.Error("restored a second time over the data")
			}
		})
	}
}

// limitedOwner makes a role that is no superuser the owner of the databases. The app role
// does not exist yet; both disappear when the test ends.
func limitedOwner(t *testing.T, databases ...dbtest.Database) (owner, app string) {
	t.Helper()
	suffix := strings.ToLower(rand.Text()[:10])
	owner, app = "owner_"+suffix, "limited_"+suffix
	execute(t, databases[0].OwnerURL(), "CREATE ROLE "+owner+" LOGIN CREATEROLE PASSWORD 'x'")
	t.Cleanup(func() {
		for _, d := range databases {
			conn, err := pgx.Connect(context.Background(), d.OwnerURL())
			if err != nil {
				t.Error(err)
				return
			}
			_, _ = conn.Exec(context.Background(), "DROP OWNED BY "+app+", "+owner+" CASCADE")
			_, _ = conn.Exec(context.Background(), "DO $$ BEGIN EXECUTE format('ALTER DATABASE %I OWNER TO CURRENT_USER', current_database()); END $$")
			conn.Close(context.Background())
		}
		conn, err := pgx.Connect(context.Background(), databases[0].OwnerURL())
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close(context.Background())
		if _, err := conn.Exec(context.Background(), "DROP ROLE IF EXISTS "+app+"; DROP ROLE "+owner); err != nil {
			t.Error(err)
		}
	})
	for _, d := range databases {
		execute(t, d.OwnerURL(), "DO $$ BEGIN EXECUTE format('ALTER DATABASE %I OWNER TO "+owner+"', current_database()); END $$")
	}
	return owner, app
}

// The owner in a managed database is often no superuser. BYPASSRLS is enough.
func TestOwnerWithoutSuperuser(t *testing.T) {
	t.Parallel()
	needClient(t)
	from, to := dbtest.NewEmpty(t), dbtest.NewEmpty(t)
	owner, app := limitedOwner(t, from, to)
	s := source(t, from)
	s.OwnerDatabaseURL = from.URLFor(owner, "x")
	log := slog.New(slog.DiscardHandler)
	if err := db.Migrate(t.Context(), s.OwnerDatabaseURL, from.URLFor(app, "app"), log); err != nil {
		t.Fatal(err)
	}
	if _, err := Create(t.Context(), s); err == nil || !strings.Contains(err.Error(), "BYPASSRLS") {
		t.Errorf("backup with a role that cannot see all rows: %v", err)
	}
	execute(t, from.OwnerURL(), "ALTER ROLE "+owner+" BYPASSRLS")
	execute(t, s.OwnerDatabaseURL, sampleData)
	res, err := Create(t.Context(), s)
	if err != nil {
		t.Fatal(err)
	}
	tgt := target(t, to, app)
	tgt.OwnerDatabaseURL, tgt.DatabaseURL = to.URLFor(owner, "x"), to.URLFor(app, "app")
	// Twice, because the second time there is a schema to replace.
	if err := db.Migrate(t.Context(), tgt.OwnerDatabaseURL, tgt.DatabaseURL, log); err != nil {
		t.Fatal(err)
	}
	if _, err := Restore(t.Context(), res.Path, tgt); err != nil {
		t.Fatal(err)
	}
	if got, want := state(t, to, tgt.DataDir, tgt.DatabaseURL), state(t, from, s.DataDir, tgt.DatabaseURL); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

// E05-REQ-03: a backup from before an update is brought to the current schema.
func TestRestoreOlderJobQueue(t *testing.T) {
	t.Parallel()
	needClient(t)
	role := newRole(t)
	from := dbtest.New(t)
	pool := dbtest.Pool(t, from.OwnerURL())
	migrator, err := rivermigrate.New(riverpgxv5.New(pool), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := migrator.Migrate(t.Context(), rivermigrate.DirectionDown, &rivermigrate.MigrateOpts{MaxSteps: 1}); err != nil {
		t.Fatal(err)
	}
	s := source(t, from)
	execute(t, from.OwnerURL(), sampleData)
	res, err := Create(t.Context(), s)
	if err != nil {
		t.Fatal(err)
	}
	to := dbtest.NewEmpty(t)
	tgt := target(t, to, role)
	if _, err := Restore(t.Context(), res.Path, tgt); err != nil {
		t.Fatal(err)
	}
	app, err := db.Open(t.Context(), tgt.DatabaseURL)
	if err != nil {
		t.Fatalf("the app does not accept the restored schema: %v", err)
	}
	app.Close()
}

// E05-REQ-04, E05-REQ-05: a refused or failed restore changes nothing.
func TestRefusedRestoreChangesNothing(t *testing.T) {
	t.Parallel()
	needClient(t)
	good := filledBackup(t)
	content, err := os.ReadFile(good)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	file := func(name string, data []byte) string {
		write(t, filepath.Join(dir, name), string(data))
		return filepath.Join(dir, name)
	}
	unpacked := t.TempDir()
	if _, err := unpack(t.Context(), bytes.NewReader(content), unpacked); err != nil {
		t.Fatal(err)
	}
	dump, err := os.ReadFile(filepath.Join(unpacked, dumpName))
	if err != nil {
		t.Fatal(err)
	}
	// Cut in the data, which comes last: by then, part of the backup is already in the database.
	half := dump[:len(dump)-100]
	newer := testManifest(t)
	newer.AppVersion, newer.SchemaVersion = "7.8.9", newer.SchemaVersion+1

	for name, tc := range map[string]struct {
		file    string
		prepare string // SQL for the target
		blank   bool   // start without a schema
		change  func(*testing.T, *Target, dbtest.Database)
		want    string
	}{
		"user exists": {file: good, prepare: sampleData, want: "already contains data"},
		"foreign table": {file: good, blank: true, prepare: "CREATE TABLE invoices (id int)",
			want: "do not belong to Pacetion"},
		"row in an unknown table": {file: good, prepare: "CREATE TABLE extra (id int); INSERT INTO extra VALUES (1)",
			want: "already contains data"},
		"file exists": {file: good, want: "already contains files", change: func(t *testing.T, tgt *Target, _ dbtest.Database) {
			write(t, filepath.Join(tgt.DataDir, "files/ab/0009"), "mine")
		}},
		"app is connected": {file: good, want: "stop it first", change: func(t *testing.T, tgt *Target, d dbtest.Database) {
			tgt.DatabaseURL = d.AppURL()
			if err := dbtest.Pool(t, d.AppURL()).Ping(t.Context()); err != nil {
				t.Fatal(err)
			}
		}},
		"migration is running": {file: good, want: "another migration", change: func(t *testing.T, _ *Target, d dbtest.Database) {
			unlock, err := db.ShareSchema(t.Context(), dbtest.Pool(t, d.OwnerURL()))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(unlock)
		}},
		"other key": {file: good, want: "PACETION_SECRET_KEY", change: func(_ *testing.T, tgt *Target, _ dbtest.Database) {
			tgt.SecretKey = "another-key-another-key-another-key"
		}},
		"no data folder": {file: good, want: "PACETION_DATA_DIR", change: func(_ *testing.T, tgt *Target, _ dbtest.Database) {
			tgt.DataDir = filepath.Join(tgt.DataDir, "missing")
		}},
		"truncated":                    {file: file("truncated", content[:len(content)/2]), want: "damaged"},
		"newer":                        {file: file("newer", handmade(t, newer, entry{name: dumpName, content: string(dump)})), want: "7.8.9"},
		"no such file":                 {file: filepath.Join(dir, "missing"), want: "no such file"},
		"no real dump":                 {file: file("garbage", handmade(t, testManifest(t), entry{name: dumpName, content: "garbage"})), want: "pg_restore"},
		"truncated dump":               {file: file("half", handmade(t, testManifest(t), entry{name: dumpName, content: string(half)})), want: "end of file"},
		"truncated dump, new database": {file: filepath.Join(dir, "half"), blank: true, want: "end of file"},
	} {
		t.Run(name, func(t *testing.T) {
			role := newRole(t)
			d := dbtest.New(t)
			if tc.blank {
				d = dbtest.NewEmpty(t)
			}
			if tc.prepare != "" {
				execute(t, d.OwnerURL(), tc.prepare)
			}
			tgt := target(t, d, role)
			dataDir := tgt.DataDir
			if tc.change != nil {
				tc.change(t, &tgt, d)
			}
			before := state(t, d, dataDir, tgt.DatabaseURL)
			_, err := Restore(t.Context(), tc.file, tgt)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("got %v, want %q", err, tc.want)
			}
			if err != nil && strings.Contains(err.Error(), "new password") {
				t.Errorf("the error shows a password: %v", err)
			}
			if after := state(t, d, dataDir, tgt.DatabaseURL); after != before {
				t.Errorf("the restore changed the target:\n%s\nbefore\n%s", after, before)
			}
		})
	}
}

// The data is already committed when the migrations run, so a failure there has to be undone.
func TestFailureAfterTheDataIsUndone(t *testing.T) {
	t.Parallel()
	needClient(t)
	// This database claims that migrations are missing, but their tables exist already.
	from := dbtest.New(t)
	execute(t, from.OwnerURL(), sampleData+"DELETE FROM river_migration WHERE version > 1;")
	s := source(t, from)
	res, err := Create(t.Context(), s)
	if err != nil {
		t.Fatal(err)
	}
	for name, newDatabase := range map[string]func(testing.TB) dbtest.Database{"new database": dbtest.NewEmpty, "migrated database": dbtest.New} {
		t.Run(name, func(t *testing.T) {
			role := newRole(t)
			d := newDatabase(t)
			if name == "migrated database" {
				execute(t, d.OwnerURL(), "INSERT INTO instance_setup (token_hash) VALUES ('mine')")
			}
			tgt := target(t, d, role)
			before := state(t, d, tgt.DataDir, tgt.DatabaseURL)
			if _, err := Restore(t.Context(), res.Path, tgt); err == nil || !strings.Contains(err.Error(), "migrate River") {
				t.Fatalf("got %v, want a failed migration", err)
			}
			if after := state(t, d, tgt.DataDir, tgt.DatabaseURL); after != before {
				t.Errorf("not undone:\n%s\nbefore\n%s", after, before)
			}
		})
	}
}

func TestInterruptedRestoreChangesNothing(t *testing.T) {
	t.Parallel()
	needClient(t)
	file := filledBackup(t)
	// Stop at different moments. A restore that was faster than that has to be complete.
	for _, after := range []time.Duration{20, 60, 120, 200, 300, 450} {
		role := newRole(t)
		d := dbtest.New(t)
		tgt := target(t, d, role)
		before := state(t, d, tgt.DataDir, tgt.DatabaseURL)
		ctx, cancel := context.WithTimeout(t.Context(), after*time.Millisecond)
		_, err := Restore(ctx, file, tgt)
		cancel()
		if got := state(t, d, tgt.DataDir, tgt.DatabaseURL); err != nil && got != before {
			t.Errorf("stopped after %d ms with %v, but the target changed:\n%s", after, err, got)
		} else if err == nil && got == before {
			t.Error("no error and no data")
		}
		t.Logf("%d ms: %v", after, err)
	}
}

func TestMoveFilesPutsTheOldFolderBack(t *testing.T) {
	t.Parallel()
	data := t.TempDir()
	staging := filepath.Join(data, stagingPrefix+"x")
	write(t, filepath.Join(staging, "files/a"), "new")
	write(t, filepath.Join(staging, "previous-files/blocks"), "the rename")
	if err := os.MkdirAll(filepath.Join(data, "files/empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := moveFiles(staging, data); err == nil {
		t.Fatal("moved")
	}
	if _, err := os.Stat(filepath.Join(data, "files/empty")); err != nil {
		t.Error(err)
	}
}

func TestMoveFilesWithoutNewFiles(t *testing.T) {
	t.Parallel()
	data := t.TempDir()
	staging := filepath.Join(data, stagingPrefix+"x")
	write(t, filepath.Join(staging, "previous-files/blocks"), "the rename")
	write(t, filepath.Join(data, "files/old"), "x")
	if err := moveFiles(staging, data); err == nil {
		t.Fatal("moved")
	}
	if _, err := os.Stat(filepath.Join(data, "files/old")); err != nil {
		t.Error(err)
	}
	if err := os.RemoveAll(filepath.Join(staging, "previous-files")); err != nil {
		t.Fatal(err)
	}
	for range 2 { // the second time, there is nothing to move
		if err := moveFiles(staging, data); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(data, "files")); !os.IsNotExist(err) {
			t.Errorf("the old files are still there: %v", err)
		}
	}
}

// A restore was killed between the two renames, when the old files are only in its folder.
func TestRemoveStagingPutsTheOldFilesBack(t *testing.T) {
	t.Parallel()
	data := t.TempDir()
	write(t, filepath.Join(data, stagingPrefix+"x/files/new"), "x")
	write(t, filepath.Join(data, stagingPrefix+"x/previous-files/old"), "x")
	write(t, filepath.Join(data, stagingPrefix+"y/files/new"), "x")
	if err := removeStaging(data); err != nil {
		t.Fatal(err)
	}
	if got := append(names(t, data), names(t, filepath.Join(data, "files"))...); strings.Join(got, " ") != "files old" {
		t.Errorf("left %v", got)
	}
}
