package backup

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Moccilabs/pacetion/internal/platform/db"
	"github.com/Moccilabs/pacetion/internal/platform/dbtest"
)

// fakeArchive notes the names of the restore points, and looks at the database at that moment.
type fakeArchive struct {
	names  []string
	broken error
	look   func()
}

func (f *fakeArchive) check(context.Context, *pgxpool.Pool) error { return nil }

func (f *fakeArchive) mark(_ context.Context, _ *pgxpool.Pool, name string) error {
	if f.broken != nil {
		return f.broken
	}
	f.names = append(f.names, name)
	if f.look != nil {
		f.look()
	}
	return nil
}

func (i *installed) archives(t *testing.T) *fakeArchive {
	t.Helper()
	f := &fakeArchive{}
	i.RestorePoint, i.archive = true, f
	i.BackupDir = "/there/is/none"
	return f
}

func (i installed) noted(t *testing.T) []string {
	t.Helper()
	names, err := db.UnfinishedUpgrade(t.Context(), dbtest.Pool(t, i.OwnerDatabaseURL))
	if err != nil {
		t.Fatal(err)
	}
	return names
}

// E17-REQ-12: the moment is marked while nobody can write, before the first migration.
func TestUpgradeWithRestorePoint(t *testing.T) {
	t.Parallel()
	i := install(t, addTable, works)
	f := i.archives(t)
	app := dbtest.Pool(t, i.DatabaseURL)
	if err := app.Ping(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.look = func() {
		if err := writeOnce(t.Context(), i.DatabaseURL, "SELECT 1"); err == nil {
			t.Error("the app can write after the restore point")
		}
		if i.noted(t) != nil {
			t.Error("a database that goes back has the note of an upgrade")
		}
		eventually(t, i.database, "to_regclass('next_things') IS NULL")
	}
	if err := Upgrade(t.Context(), i.Installation); err != nil {
		t.Fatal(err)
	}
	eventually(t, i.database, "(SELECT count(*) = 10 FROM next_things)")
	if len(f.names) != 1 || !strings.Contains(i.log.String(), f.names[0]) {
		t.Errorf("restore points %q, and the log\n%s", f.names, i.log.String())
	}
	if i.noted(t) != nil {
		t.Error("the upgrade looks unfinished")
	}
	if err := writeOnce(t.Context(), i.DatabaseURL, "SELECT 1"); err != nil {
		t.Errorf("the app cannot connect: %v", err)
	}
	// Nothing is pending any more.
	if err := Upgrade(t.Context(), i.Installation); err != nil || len(f.names) != 1 {
		t.Errorf("a start without pending migrations: %v, %q", err, f.names)
	}
}

// E17-REQ-12: after a failure the app stays out, and the error has the way back. A second attempt does
// not forget the first moment, because only that one is from before all migrations.
func TestFailedUpgradeWithRestorePoint(t *testing.T) {
	t.Parallel()
	i := install(t)
	f := i.archives(t)
	next := nextVersion(t, addTable, breaks)
	i.migrations = os.DirFS(next)
	mustFail(t, Upgrade(t.Context(), i.Installation), "90002_next.sql", "stays disconnected", "./restore.sh --replace --to-name "+upgradePrefix)
	first := i.noted(t)
	if len(first) != 1 || first[0] != f.names[0] {
		t.Fatalf("noted %q, marked %q", first, f.names)
	}
	if err := writeOnce(t.Context(), i.DatabaseURL, "SELECT 1"); err == nil {
		t.Error("the app can connect to a database between two versions")
	}
	mustFail(t, Upgrade(t.Context(), i.Installation), "90002_next.sql", first[0])
	if noted := i.noted(t); noted[0] != first[0] {
		t.Errorf("noted %q, want %s first", noted, first[0])
	}
	// The old version does not start on it, and says the same.
	old := i.Installation
	old.migrations = nil
	mustFail(t, Upgrade(t.Context(), old), "between two versions", "--to-name "+first[0])

	setMigration(t, next, 1, works)
	if err := Upgrade(t.Context(), i.Installation); err != nil {
		t.Fatal(err)
	}
	if err := writeOnce(t.Context(), i.DatabaseURL, "SELECT 1"); err != nil {
		t.Errorf("the app cannot connect: %v", err)
	}
}

// E17-REQ-12: without an archive there is no way back, so nothing begins.
func TestRestorePointNeedsTheArchive(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		archive archive
		want    string
	}{
		"PostgreSQL has none":     {nil, "archive_mode"},
		"it does not take it any": {&fakeArchive{broken: errors.New("the bucket is away")}, "the bucket is away"},
	} {
		t.Run(name, func(t *testing.T) {
			i := install(t, addTable)
			if tc.archive == nil && hasArchive(t, i) {
				t.Skip("this PostgreSQL has an archive")
			}
			before := i.state(t)
			i.RestorePoint, i.archive = true, tc.archive
			mustFail(t, Upgrade(t.Context(), i.Installation), tc.want, "did not start and the database is as it was")
			if after := i.state(t); after != before {
				t.Errorf("changed:\n%s\nbefore\n%s", after, before)
			}
			if err := writeOnce(t.Context(), i.DatabaseURL, "SELECT 1"); err != nil {
				t.Errorf("the app cannot connect: %v", err)
			}
		})
	}
}

// E17-REQ-11: whoever tries out a backup from before an upgrade has no archive and no folder for
// backups, and needs none.
func TestUpgradeOfATrialCopy(t *testing.T) {
	t.Parallel()
	i := install(t, addTable, works)
	i.TrialCopy, i.BackupDir = true, "/there/is/none"
	if err := Upgrade(t.Context(), i.Installation); err != nil {
		t.Fatal(err)
	}
	eventually(t, i.database, "(SELECT count(*) = 10 FROM next_things)")
	if err := writeOnce(t.Context(), i.DatabaseURL, "SELECT 1"); err != nil {
		t.Errorf("the app cannot connect: %v", err)
	}
}

func hasArchive(t *testing.T, i installed) (on bool) {
	t.Helper()
	if err := dbtest.Pool(t, i.OwnerDatabaseURL).QueryRow(t.Context(), "SELECT current_setting('archive_mode') <> 'off'").Scan(&on); err != nil {
		t.Fatal(err)
	}
	return on
}

// With a real archive. `make e2e-recovery` starts a PostgreSQL that has one.
func TestRestorePointInARealArchive(t *testing.T) {
	i := install(t, works)
	if !hasArchive(t, i) {
		t.Skip("this PostgreSQL has no archive: `make e2e-recovery` runs this test")
	}
	i.RestorePoint = true
	if err := Upgrade(t.Context(), i.Installation); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(i.log.String(), "the archive has everything") {
		t.Errorf("the log:\n%s", i.log.String())
	}
}
