package backup

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Moccilabs/pacetion/internal/platform/dbtest"
)

func TestMain(m *testing.M) {
	if config := os.Getenv(helperVariable); config != "" {
		os.Exit(helper(config))
	}
	dbtest.Main(m)
}

func scheduledAt(at time.Time) string {
	return scheduledPrefix + at.UTC().Format(timeLayout) + ".tar.gz"
}

func names(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// E05-REQ-06: only the oldest scheduled backups go.
func TestPruneKeepsTheNewestAndEverythingElse(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	start := time.Date(2026, 12, 25, 3, 0, 0, 0, time.UTC)
	others := []string{
		"pacetion-20200101-000000Z.tar.gz", // made by hand
		"pacetion-daily-20200101-000000Z.tar.gz.part",
		"copy-of-pacetion-daily-20200101-000000Z.tar.gz",
		"notes.txt",
	}
	for _, name := range others {
		write(t, filepath.Join(dir, name), "x")
	}
	if err := os.Mkdir(filepath.Join(dir, "pacetion-daily-20200102-000000Z.tar.gz"), 0o755); err != nil {
		t.Fatal(err)
	}
	others = append(others, "pacetion-daily-20200102-000000Z.tar.gz")

	want := slices.Clone(others)
	for day := range 8 {
		name := scheduledAt(start.AddDate(0, 0, day))
		write(t, filepath.Join(dir, name), "x")
		if day > 0 {
			want = append(want, name)
		}
	}
	if err := prune(dir, scheduledName, 7); err != nil {
		t.Fatal(err)
	}
	slices.Sort(want)
	if got := names(t, dir); !slices.Equal(got, want) {
		t.Errorf("got  %v\nwant %v", got, want)
	}
	if err := prune(dir, scheduledName, 100); err != nil || !slices.Equal(names(t, dir), want) {
		t.Errorf("pruned although there are fewer files: %v", err)
	}
}

func TestRestartDoesNotCauseAnExtraBackup(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	check := func(want time.Duration) {
		t.Helper()
		if got := untilNext(dir, 24*time.Hour, now); got != want {
			t.Errorf("next backup in %v, want %v", got, want)
		}
	}
	check(0)
	write(t, filepath.Join(dir, scheduledAt(now.Add(-30*time.Hour))), "x")
	check(0)
	write(t, filepath.Join(dir, scheduledAt(now.Add(-10*time.Hour))), "x")
	check(14 * time.Hour)
	write(t, filepath.Join(dir, scheduledAt(now.Add(1000*time.Hour))), "x") // the clock was wrong
	check(24 * time.Hour)
}

func TestRemoveAbandonedSparesRunningBackups(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	old := time.Now().Add(-48 * time.Hour)
	for _, name := range []string{"dead", "running"} {
		folder := filepath.Join(dir, tempPrefix+name)
		write(t, filepath.Join(folder, dumpName), "x")
		if name == "dead" {
			if err := os.Chtimes(filepath.Join(folder, dumpName), old, old); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Chtimes(folder, old, old); err != nil {
			t.Fatal(err)
		}
	}
	removeAbandoned(dir)
	if got := names(t, dir); !slices.Equal(got, []string{tempPrefix + "running"}) {
		t.Errorf("left %v", got)
	}
}

func TestPublish(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	archive, final := filepath.Join(dir, "archive"), filepath.Join(dir, "backup.tar.gz")
	write(t, archive, "x")
	broken := errors.New("broken disk")
	if err := publish(archive, final, func(string) error { return broken }); !errors.Is(err, broken) {
		t.Errorf("got %v", err)
	}
	if left := names(t, dir); len(left) > 0 {
		t.Errorf("a failed backup left %v", left)
	}
	write(t, archive, "x")
	if err := publish(archive, final, syncDir); err != nil {
		t.Error(err)
	}
	if got := names(t, dir); !slices.Equal(got, []string{"backup.tar.gz"}) {
		t.Errorf("got %v", got)
	}
}

func TestSyncDirAcceptsFileSystemsThatCannotSync(t *testing.T) {
	t.Parallel()
	const dir = "/proc" // answers EINVAL
	d, err := os.Open(dir)
	if err != nil {
		t.Skip(err)
	}
	defer d.Close()
	if err := d.Sync(); !errors.Is(err, syscall.EINVAL) {
		t.Skipf("%s answers %v", dir, err)
	}
	if err := syncDir(dir); err != nil {
		t.Error(err)
	}
}

func TestClientKeepsOptions(t *testing.T) {
	t.Parallel()
	c, err := newClient("postgres://owner@db/pacetion?options=-c%20work_mem%3D8MB&application_name=a%2Bb")
	if err != nil {
		t.Fatal(err)
	}
	if want := "postgres://owner@db/pacetion?application_name=a%2Bb&options=-c%20work_mem%3D8MB"; c.dbname != want {
		t.Errorf("dbname = %q, want %q", c.dbname, want)
	}
}

func TestClientHidesPasswords(t *testing.T) {
	const password = "p@ss word/1"
	t.Setenv("PACETION_SECRET_KEY", testKey)
	for _, url := range []string{
		"postgres://owner:p%40ss%20word%2F1@db:5432/pacetion?sslmode=disable&pool_max_conns=3",
		"postgres://owner@db:5432/pacetion?sslmode=disable&password=p%40ss+word%2F1",
	} {
		c, err := newClient(url)
		if err != nil {
			t.Fatal(err)
		}
		if c.dbname != "postgres://owner@db:5432/pacetion?sslmode=disable" {
			t.Errorf("dbname = %q", c.dbname)
		}
		if !slices.Contains(c.env, "PGPASSWORD="+password) {
			t.Error("the password is not in the environment")
		}
		if slices.ContainsFunc(c.env, func(v string) bool { return strings.Contains(v, testKey) }) {
			t.Error("the client programs receive the secret key")
		}
		if err := c.explain("psql", errors.New("exit status 1"), bytes.NewBufferString("bad "+password)); strings.Contains(err.Error(), password) {
			t.Errorf("the error shows the password: %v", err)
		}
	}
	for _, url := range []string{"postgres://owner:" + password + "@db\x7f/x", "host=db password=" + password, ""} {
		if _, err := newClient(url); err == nil || strings.Contains(err.Error(), password) {
			t.Errorf("%q: %v", url, err)
		}
	}
}

// needClient skips tests outside the image. Another machine may have client programs, but not
// of the version that the server needs. e2e/backup.sh runs these tests in the image.
func needClient(t *testing.T) {
	t.Helper()
	if os.Getenv("PACETION_TEST_IN_IMAGE") == "" {
		t.Skip("needs the PostgreSQL client programs of the image: run `make e2e-backup`")
	}
}

func source(t *testing.T, d dbtest.Database) Source {
	return Source{OwnerDatabaseURL: d.OwnerURL(), SecretKey: testKey, DataDir: t.TempDir(), BackupDir: t.TempDir()}
}

func TestFailedBackupLeavesNothingBehind(t *testing.T) {
	t.Parallel()
	needClient(t)
	s := source(t, dbtest.NewEmpty(t))
	if _, err := Create(t.Context(), s); err == nil || !strings.Contains(err.Error(), "pacetion migrate") {
		t.Errorf("empty database: %v", err)
	}
	s = source(t, dbtest.New(t))
	if err := os.MkdirAll(filepath.Join(s.DataDir, "files"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/etc/passwd", filepath.Join(s.DataDir, "files/link")); err != nil {
		t.Fatal(err)
	}
	if _, err := Create(t.Context(), s); err == nil {
		t.Error("packed a link")
	}
	if left := names(t, s.BackupDir); len(left) > 0 {
		t.Errorf("left %v", left)
	}
	s.BackupDir = filepath.Join(s.BackupDir, "missing")
	if _, err := Create(t.Context(), s); err == nil || !strings.Contains(err.Error(), "PACETION_BACKUP_DIR") {
		t.Errorf("missing folder: %v", err)
	}
}

// E05-REQ-06: the eighth run deletes the first backup, and a failed run deletes nothing.
func TestSchedule(t *testing.T) {
	t.Parallel()
	needClient(t)
	s := source(t, dbtest.New(t))
	oldest := time.Now().Add(-8 * 24 * time.Hour)
	for day := range 7 {
		write(t, filepath.Join(s.BackupDir, scheduledAt(oldest.AddDate(0, 0, day))), "x")
	}
	before := names(t, s.BackupDir)

	run := func(s Source, done func() bool) string {
		t.Helper()
		ctx, cancel := context.WithCancel(t.Context())
		var log syncBuffer
		result := make(chan error, 1)
		go func() { result <- Schedule(ctx, s, 24*time.Hour, 7, slog.New(slog.NewTextHandler(&log, nil))) }()
		for deadline := time.Now().Add(20 * time.Second); !done() && !strings.Contains(log.String(), "backup failed"); {
			if time.Now().After(deadline) {
				t.Fatalf("nothing happened: %s", log.String())
			}
			time.Sleep(20 * time.Millisecond)
		}
		cancel()
		if err := <-result; err != nil {
			t.Error(err)
		}
		return log.String()
	}

	broken := s
	broken.DataDir = filepath.Join(s.DataDir, "missing")
	if log := run(broken, func() bool { return false }); !strings.Contains(log, "PACETION_DATA_DIR") {
		t.Errorf("log = %s", log)
	}
	if got := names(t, s.BackupDir); !slices.Equal(got, before) {
		t.Errorf("the failed run changed the folder: %v", got)
	}

	log := run(s, func() bool { return !slices.Contains(names(t, s.BackupDir), before[0]) })
	got := names(t, s.BackupDir)
	if len(got) != 7 || !slices.Equal(got[:6], before[1:]) {
		t.Errorf("kept %v of %v", got, before)
	}
	if !strings.Contains(log, "PACETION_SECRET_KEY") || strings.Contains(log, testKey) {
		t.Errorf("log = %s", log)
	}
	if info, err := os.Stat(filepath.Join(s.BackupDir, got[6])); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("mode of the backup: %v, %v", info.Mode(), err)
	}
	fmt.Fprint(t.Output(), log)
}
