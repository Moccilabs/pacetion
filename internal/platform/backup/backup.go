// Package backup copies an installation into one file and puts it back.
//
// A backup is a .tar.gz with a dump of the database, the local files and a manifest. It
// contains everything but PACETION_SECRET_KEY and files in an S3 bucket.
//
// Local files live in the folder "files" of PACETION_DATA_DIR. They never change after
// they are written there, and the server deletes none while a backup is made. So a copy made
// after the dump has every file the dump mentions.
package backup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Moccilabs/pacetion/internal/platform/db"
	"github.com/Moccilabs/pacetion/internal/platform/version"
)

const (
	timeLayout = "20060102-150405Z"
	tempPrefix = ".pacetion-backup-"
	// retryDelay is how long Schedule waits after a failed backup.
	retryDelay = 5 * time.Minute
)

// Source is the installation to back up.
type Source struct {
	OwnerDatabaseURL string
	SecretKey        string
	DataDir          string
	// BackupDir receives the backup. It must exist: a missing folder means that the admin
	// forgot to mount it, and the backup would disappear with the container.
	BackupDir string
}

// Result is a finished backup.
type Result struct {
	Path     string
	Size     int64
	Manifest Manifest
}

// Create writes one backup. The file gets its name only when it is complete and verified.
func Create(ctx context.Context, s Source) (Result, error) {
	return create(ctx, s, "pacetion-")
}

func create(ctx context.Context, s Source, prefix string) (_ Result, err error) {
	defer func() {
		if ctx.Err() != nil && err != nil {
			err = errors.New("the backup was interrupted")
		}
	}()
	if err := errors.Join(checkDir("PACETION_DATA_DIR", s.DataDir), checkDir("PACETION_BACKUP_DIR", s.BackupDir)); err != nil {
		return Result{}, err
	}
	pg, err := newClient(s.OwnerDatabaseURL)
	if err != nil {
		return Result{}, err
	}
	pool, err := db.OpenOwner(ctx, s.OwnerDatabaseURL)
	if err != nil {
		return Result{}, err
	}
	defer pool.Close()
	if err := checkOwner(ctx, pool); err != nil {
		return Result{}, err
	}
	unlock, err := db.ShareSchema(ctx, pool)
	if err != nil {
		return Result{}, err
	}
	defer unlock()
	schema, err := db.SchemaVersion(ctx, pool)
	if err != nil {
		return Result{}, err
	}
	if schema == 0 {
		return Result{}, errors.New("the database has no Pacetion schema: run `pacetion migrate` first")
	}

	keep, err := db.ShareFiles(ctx, pool)
	if err != nil {
		return Result{}, err
	}
	defer keep()
	inS3, err := countS3(ctx, pool)
	if err != nil {
		return Result{}, err
	}

	temp, err := makeTemp(s.BackupDir)
	if err != nil {
		return Result{}, err
	}
	defer os.RemoveAll(temp)
	return writeBackup(ctx, pg.dump, temp, s.DataDir, s.BackupDir, prefix, Manifest{
		Format: archiveFormat, AppVersion: version.Version, SchemaVersion: schema,
		CreatedAt: time.Now().UTC().Truncate(time.Second), KeyFingerprint: keyFingerprint(s.SecretKey), S3Files: inS3,
	})
}

// countS3 returns how many files the backup only mentions. A schema from before files has none.
func countS3(ctx context.Context, pool *pgxpool.Pool) (count int64, err error) {
	var known bool
	if err := pool.QueryRow(ctx, "SELECT to_regclass('public.files') IS NOT NULL").Scan(&known); err != nil || !known {
		return 0, err
	}
	err = pool.QueryRow(ctx, "SELECT (SELECT count(*) FROM files WHERE location = 's3') + (SELECT count(*) FROM user_files WHERE location = 's3')").Scan(&count)
	return count, err
}

// makeTemp creates the folder for unfinished files.
func makeTemp(backupDir string) (string, error) {
	removeAbandoned(backupDir)
	temp, err := os.MkdirTemp(backupDir, tempPrefix) // only readable for this user
	if err != nil {
		return "", err
	}
	keepOwner(temp, backupDir) // so that the admin can delete what a killed backup leaves
	return temp, nil
}

func keepOwner(path, backupDir string) {
	if uid, gid, ok := ownerToKeep(backupDir); ok {
		_ = os.Chown(path, uid, gid) // Some file systems have no owners. The backup is fine without.
	}
}

func fileName(prefix string, at time.Time) string { return prefix + at.Format(timeLayout) + ".tar.gz" }

// writeBackup makes the backup that m describes. The dump stays in temp.
func writeBackup(ctx context.Context, dumpTo func(ctx context.Context, file string) error, temp, dataDir, backupDir, prefix string, m Manifest) (_ Result, err error) {
	dump, archive := filepath.Join(temp, dumpName), filepath.Join(temp, "archive")
	if err := dumpTo(ctx, dump); err != nil {
		return Result{}, err
	}
	if err := writeFile(archive, func(w io.Writer) error { return writeArchive(ctx, w, m, dump, dataDir) }); err != nil {
		return Result{}, err
	}
	res := Result{Path: filepath.Join(backupDir, fileName(prefix, m.CreatedAt))}
	if res.Manifest, res.Size, err = verify(ctx, archive); err != nil {
		return Result{}, fmt.Errorf("check the new backup: %w", err)
	}

	keepOwner(archive, backupDir)
	if _, err := os.Lstat(res.Path); err == nil {
		return Result{}, fmt.Errorf("%s already exists", res.Path)
	}
	if err := publish(archive, res.Path, syncDir); err != nil {
		return Result{}, err
	}
	return res, nil
}

// publish gives a finished backup its name. After an error, no file has that name.
func publish(archive, path string, sync func(dir string) error) error {
	if err := os.Rename(archive, path); err != nil {
		return err
	}
	if err := sync(filepath.Dir(path)); err != nil {
		return errors.Join(err, os.Remove(path))
	}
	return nil
}

func verify(ctx context.Context, path string) (Manifest, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return Manifest{}, 0, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return Manifest{}, 0, err
	}
	m, err := readArchive(ctx, f, func(string) (io.WriteCloser, error) { return discard{io.Discard}, nil })
	return m, info.Size(), err
}

type discard struct{ io.Writer }

func (discard) Close() error { return nil }

// checkOwner refuses a role that would only see part of the data.
func checkOwner(ctx context.Context, pool *pgxpool.Pool) error {
	var role string
	var seesAll bool
	err := pool.QueryRow(ctx, "SELECT rolname, rolsuper OR rolbypassrls FROM pg_roles WHERE rolname = current_user").Scan(&role, &seesAll)
	if err != nil {
		return fmt.Errorf("inspect database role: %w", err)
	}
	if !seesAll {
		return fmt.Errorf("the role %q in PACETION_OWNER_DATABASE_URL cannot read all workspaces: "+
			"run `ALTER ROLE %q BYPASSRLS` as a PostgreSQL superuser", role, role)
	}
	return nil
}

func checkDir(variable, dir string) error {
	info, err := os.Stat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("the folder %s does not exist: mount it or set %s", dir, variable)
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s in %s is not a folder", dir, variable)
	}
	return nil
}

// removeAbandoned deletes what killed backups left behind. A folder that changed within a
// day can belong to a backup that is still running.
func removeAbandoned(dir string) {
	folders, _ := filepath.Glob(filepath.Join(dir, tempPrefix+"*"))
	for _, folder := range folders {
		newest := time.Time{}
		for _, path := range []string{folder, filepath.Join(folder, dumpName), filepath.Join(folder, "archive")} {
			if info, err := os.Lstat(path); err == nil && info.ModTime().After(newest) {
				newest = info.ModTime()
			}
		}
		if time.Since(newest) > 24*time.Hour {
			_ = os.RemoveAll(folder)
		}
	}
}

// ownerToKeep returns the owner of a folder, if this process may give files to others.
// The backup container runs as root, but its files belong to the app or the admin.
func ownerToKeep(dir string) (uid, gid int, ok bool) {
	info, err := os.Stat(dir)
	if err != nil || os.Geteuid() != 0 {
		return 0, 0, false
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, 0, false
	}
	return int(stat.Uid), int(stat.Gid), true
}

// writeFile creates a file that only its owner can read, and waits until it is on disk.
func writeFile(path string, write func(io.Writer) error) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if err := write(f); err != nil {
		f.Close()
		return err
	}
	return errors.Join(f.Sync(), f.Close())
}

// syncDir makes a rename in dir survive a power failure, if the file system can do that.
func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	err = d.Sync()
	if errors.Is(err, syscall.EINVAL) || errors.Is(err, errors.ErrUnsupported) {
		err = nil // some network and FUSE file systems
	}
	return errors.Join(err, d.Close())
}

// Scheduled backups and those before an upgrade have their own names, so that retention
// never deletes a backup that an admin made by hand.
const (
	scheduledPrefix = "pacetion-daily-"
	upgradePrefix   = "pacetion-before-upgrade-"
)

var (
	scheduledName = regexp.MustCompile(`^` + scheduledPrefix + `(\d{8}-\d{6}Z)\.tar\.gz$`)
	upgradeName   = regexp.MustCompile(`^` + upgradePrefix + `(\d{8}-\d{6}Z)\.tar\.gz$`)
)

// Schedule makes a backup every interval and keeps the newest ones, until ctx ends. A
// restart does not cause an extra backup.
func Schedule(ctx context.Context, s Source, every time.Duration, keep int, log *slog.Logger) error {
	log.InfoContext(ctx, "scheduled backups are on", "every", every.String(), "keep", keep, "folder", s.BackupDir)
	wait := untilNext(s.BackupDir, every, time.Now())
	for {
		log.InfoContext(ctx, "next backup", "at", time.Now().Add(wait).UTC().Format(time.RFC3339))
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(wait):
		}
		res, err := create(ctx, s, scheduledPrefix)
		if ctx.Err() != nil {
			return err
		}
		if err != nil {
			wait = min(every, retryDelay)
			log.ErrorContext(ctx, "backup failed, older backups are kept", "error", err)
			continue
		}
		log.InfoContext(ctx, "backup written", "file", res.Path, "bytes", res.Size)
		log.WarnContext(ctx, KeyReminder)
		if reminder := res.Manifest.S3Reminder(); reminder != "" {
			log.WarnContext(ctx, reminder)
		}
		if err := prune(s.BackupDir, scheduledName, keep); err != nil {
			log.ErrorContext(ctx, "cannot delete old backups", "error", err)
		}
		wait = untilNext(s.BackupDir, every, time.Now())
	}
}

// KeyReminder follows every backup.
const KeyReminder = "The backup does not contain PACETION_SECRET_KEY. Keep a copy of the key in another safe place: " +
	"without it, stored credentials in the backup cannot be read."

// S3Reminder returns what to do about files that are in S3, or nothing if there are none.
func (m Manifest) S3Reminder() string {
	if m.S3Files == 0 {
		return ""
	}
	return fmt.Sprintf("The backup does not contain the %d files that are in S3, only their names. Back up the bucket itself, for example with its versioning.", m.S3Files)
}

// backupsNamed returns the names of the backups in dir that match pattern, oldest first.
func backupsNamed(dir string, pattern *regexp.Regexp) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if e.Type().IsRegular() && pattern.MatchString(e.Name()) {
			names = append(names, e.Name())
		}
	}
	slices.Sort(names) // the names contain the time
	return names, nil
}

func untilNext(dir string, every time.Duration, now time.Time) time.Duration {
	names, err := backupsNamed(dir, scheduledName)
	if err != nil || len(names) == 0 {
		return 0
	}
	last, err := time.Parse(timeLayout, scheduledName.FindStringSubmatch(names[len(names)-1])[1])
	if err != nil {
		return 0
	}
	return min(max(last.Add(every).Sub(now), 0), every)
}

// prune deletes all but the newest backups that match pattern. It never deletes those in spare.
func prune(dir string, pattern *regexp.Regexp, keep int, spare ...string) error {
	names, err := backupsNamed(dir, pattern)
	if err != nil {
		return err
	}
	for _, name := range names[:max(len(names)-keep, 0)] {
		if !slices.Contains(spare, name) {
			err = errors.Join(err, os.Remove(filepath.Join(dir, name)))
		}
	}
	return err
}
