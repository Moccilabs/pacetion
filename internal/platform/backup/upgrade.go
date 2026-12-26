package backup

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Moccilabs/pacetion/internal/platform/db"
	"github.com/Moccilabs/pacetion/migrations"
)

// upgradesToKeep is the number of backups from before an upgrade that stay.
const upgradesToKeep = 3

// Installation is what Upgrade brings up to date.
type Installation struct {
	OwnerDatabaseURL string
	// DatabaseURL names the limited role of the app.
	DatabaseURL string
	SecretKey   string
	BackupDir   string
	Log         *slog.Logger
	// RestorePoint is for a PostgreSQL that archives its write-ahead log, as in the cloud. Then
	// Upgrade makes no backup and puts nothing back: it marks the moment before the first migration
	// in the log, and whoever runs it goes back there.
	RestorePoint bool
	// TrialCopy is for a restored copy of the database that somebody only tries out. Upgrade then
	// changes it without any way back, because the backup that it came from is the way back.
	TrialCopy bool

	migrations fs.FS                                  // other migrations, in tests
	freeSpace  func(dir string) (free int64, ok bool) // another disk, in tests
	archive    archive                                // another archive, in tests
}

// Upgrade is the command `migrate`: it updates the schema and prepares the limited role.
// If a database with a schema has pending migrations, Upgrade first disconnects the app and
// makes a backup of the database. When a migration fails, it puts the database back.
func Upgrade(ctx context.Context, in Installation) error {
	if in.migrations == nil {
		in.migrations = migrations.FS
	}
	if in.freeSpace == nil {
		in.freeSpace = freeSpace
	}
	app, err := db.ParseAppRole(in.DatabaseURL)
	if err != nil {
		return err
	}
	pool, err := db.OpenOwner(ctx, in.OwnerDatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	unlock, err := db.LockSchema(ctx, pool)
	if err != nil {
		return err
	}
	defer unlock()
	schema, err := db.SchemaVersion(ctx, pool)
	if err != nil {
		return err
	}
	if schema == 0 { // nothing to lose
		return db.MigrateLocked(ctx, pool, in.migrations, app, in.Log)
	}
	unfinished, err := db.UnfinishedUpgrade(ctx, pool)
	if err != nil {
		return err
	}
	if len(unfinished) > 0 {
		if latest, err := db.LatestIn(in.migrations); err != nil {
			return err
		} else if schema > latest {
			return fmt.Errorf("the upgrade to a newer version was interrupted, so the database is between two versions (schema %d, this Pacetion knows %d). "+
				"Nothing was changed. Run `pacetion migrate` of the newer version again, or go back with this version and %s", schema, latest, wayBack(unfinished[0]))
		}
	}
	return in.upgrade(ctx, pool, app, schema, unfinished)
}

func (in Installation) upgrade(ctx context.Context, pool *pgxpool.Pool, app db.AppRole, schema int64, unfinished []string) error {
	wasLocked, err := app.LockedOut(ctx, pool)
	if err != nil {
		return err
	}
	pending, err := db.Pending(ctx, pool, in.migrations)
	if err != nil {
		return in.notStarted(ctx, pool, app, wasLocked, unfinished, err)
	}
	if !pending || in.TrialCopy {
		return db.MigrateLocked(ctx, pool, in.migrations, app, in.Log)
	}
	if len(unfinished) > 0 {
		in.Log.WarnContext(ctx, "an earlier upgrade was interrupted, continuing from where it stopped", "backups_from_before_it", unfinished)
	}
	if in.RestorePoint {
		return in.upgradeWithRestorePoint(ctx, pool, app, wasLocked, unfinished)
	}
	pg, err := newClient(in.OwnerDatabaseURL)
	if err != nil {
		return in.notStarted(ctx, pool, app, wasLocked, unfinished, err)
	}
	temp, backup, err := in.backUp(ctx, pool, pg, app, schema, unfinished)
	if temp != "" {
		defer os.RemoveAll(temp)
	}
	if err != nil {
		return in.notStarted(ctx, pool, app, wasLocked, unfinished, err)
	}
	if err := db.MigrateLocked(ctx, pool, in.migrations, app, in.Log); err != nil {
		if ctx.Err() != nil {
			err = fmt.Errorf("the upgrade was interrupted: %w", err)
		}
		in.Log.WarnContext(ctx, "the upgrade failed, putting the database back", "error", err)
		return in.undo(ctx, pool, pg, app, filepath.Join(temp, dumpName), backup, unfinished, err)
	}
	return nil
}

// backUp does everything that comes before the first migration. The folder temp has the
// dump for undo; the caller deletes it.
func (in Installation) backUp(ctx context.Context, pool *pgxpool.Pool, pg client, app db.AppRole, schema int64, unfinished []string) (temp, backup string, err error) {
	if err := checkDir("PACETION_BACKUP_DIR", in.BackupDir); err != nil {
		return "", "", fmt.Errorf("an upgrade needs a folder for the backup: %w", err)
	}
	if err := checkOwner(ctx, pool); err != nil {
		return "", "", err
	}
	m := Manifest{Format: archiveFormat, SchemaVersion: schema, KeyFingerprint: keyFingerprint(in.SecretKey), DatabaseOnly: true}
	if m.DatabaseID, err = databaseID(ctx, pool); err != nil {
		return "", "", err
	}
	if err := pool.QueryRow(ctx, "SELECT min_app_version FROM schema_info").Scan(&m.AppVersion); err != nil {
		return "", "", fmt.Errorf("read the minimum app version: %w", err)
	}
	removeAbandoned(in.BackupDir)
	needed, err := in.checkSpace(ctx, pool)
	if err != nil {
		return "", "", err
	}
	if temp, err = makeTemp(in.BackupDir); err != nil {
		return "", "", fmt.Errorf("prepare the backup: %w", err)
	}

	in.Log.InfoContext(ctx, "the database needs an upgrade: disconnecting the app and making a backup", "schema", schema)
	if err := db.ShutOut(ctx, pool, app); err != nil {
		return temp, "", err
	}
	m.CreatedAt = in.nextBackup()
	dump := func(ctx context.Context, file string) error { return pg.dumpToPutBack(ctx, pool, file) }
	res, err := writeBackup(ctx, dump, temp, "", in.BackupDir, upgradePrefix, m)
	if err != nil {
		_ = os.RemoveAll(temp) // before explainFullDisk measures the free space
		return "", "", fmt.Errorf("make a backup before the upgrade: %w", in.explainFullDisk(err, needed))
	}
	in.Log.InfoContext(ctx, "backup written and verified", "file", res.Path, "bytes", res.Size)
	noted := append(slices.Clone(unfinished), filepath.Base(res.Path))
	if err := db.MarkUpgrade(ctx, pool, noted); err != nil {
		return temp, "", err
	}
	// The new backup is not always the newest name: the clock may have been wrong before.
	if err := prune(in.BackupDir, upgradeName, upgradesToKeep, noted...); err != nil {
		in.Log.ErrorContext(ctx, "cannot delete old backups", "error", err)
	}
	return temp, res.Path, nil
}

// notStarted explains why no migration ran, and lets the app in again. Only when the app was
// locked out by an upgrade that was killed after its first migration, it has to stay out. A
// kill before that leaves no note, so unfinished is empty.
func (in Installation) notStarted(ctx context.Context, pool *pgxpool.Pool, app db.AppRole, wasLocked bool, unfinished []string, cause error) error {
	if ctx.Err() != nil {
		cause = errors.New("the upgrade was interrupted")
	}
	if wasLocked && len(unfinished) > 0 {
		return fmt.Errorf("%w. The app stays disconnected, because an earlier upgrade was interrupted and the database may be between two versions. "+
			"Solve this and run `pacetion migrate` again, or go back with the old version and %s", cause, wayBack(unfinished[0]))
	}
	if _, err := pool.Exec(context.WithoutCancel(ctx), app.LetIn()); err != nil {
		return fmt.Errorf("%w. No migration ran, but the app cannot connect until `pacetion migrate` runs again: %w", cause, err)
	}
	return fmt.Errorf("%w. The upgrade did not start and the database is as it was", cause)
}

// undo puts the database back and lets the app in again, both in one transaction. Then it
// explains cause.
func (in Installation) undo(ctx context.Context, pool *pgxpool.Pool, pg client, app db.AppRole, dump, backup string, unfinished []string, cause error) error {
	beforeAll := backup
	if len(unfinished) > 0 {
		beforeAll = unfinished[0]
	}
	// An interrupted upgrade has to be undone as well, so ctx may not stop this.
	ctx = context.WithoutCancel(ctx)
	// The last step of the upgrade lets the app in. It can have worked although it returned
	// an error, for example when the connection broke.
	if err := db.ShutOut(ctx, pool, app); err != nil {
		cause = fmt.Errorf("%w (and the app could not be disconnected again: %w)", cause, err)
	}
	if err := pg.load(ctx, emptySchema, dump, app.LetIn()); err != nil {
		return fmt.Errorf("%w. %w: %w. The app stays disconnected. Run `pacetion migrate` again to continue the upgrade, "+
			"or go back with `pacetion restore -replace` and the old version. The backup from before the upgrade is %s",
			cause, errUpgradeNotUndone, err, beforeAll)
	}
	if len(unfinished) > 0 {
		return fmt.Errorf("%w. The database is as it was before this attempt (backup: %s), but an earlier upgrade was interrupted, so it may be between two versions. "+
			"To go back to the old version, use `pacetion restore -replace` with the backup from before that upgrade: %s", cause, backup, beforeAll)
	}
	return fmt.Errorf("%w. The database is as it was before the upgrade, and the old version can use it. The backup from before the upgrade is %s", cause, backup)
}

var errUpgradeNotUndone = errors.New("the database could not be put back")

// nextBackup returns the time for the name of the next backup. Names have no fractions of
// a second, and a second attempt can follow that fast.
func (in Installation) nextBackup() time.Time {
	for {
		at := time.Now().UTC().Truncate(time.Second)
		if _, err := os.Lstat(filepath.Join(in.BackupDir, fileName(upgradePrefix, at))); err != nil {
			return at
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// checkSpace compares the free space with twice the size of the tables: the dump and the
// archive with its copy exist side by side until the backup is verified. Indexes are not in
// a backup, and the data is compressed there, so this also leaves room for PostgreSQL.
func (in Installation) checkSpace(ctx context.Context, pool *pgxpool.Pool) (needed int64, err error) {
	err = pool.QueryRow(ctx, `SELECT 2 * coalesce(sum(pg_table_size(oid)), 0)::bigint FROM pg_class
		WHERE relnamespace = 'public'::regnamespace AND relkind IN ('r', 'm')`).Scan(&needed)
	if err != nil {
		return 0, fmt.Errorf("measure the database: %w", err)
	}
	if free, ok := in.freeSpace(in.BackupDir); ok && free < needed {
		return 0, fmt.Errorf("not enough disk space for the backup before the upgrade: %s", in.spaceNeeded(needed))
	}
	return needed, nil
}

// explainFullDisk adds the numbers when the disk filled up although checkSpace passed.
func (in Installation) explainFullDisk(err error, needed int64) error {
	if !errors.Is(err, syscall.ENOSPC) && !strings.Contains(err.Error(), "No space left on device") {
		return err
	}
	return fmt.Errorf("the disk is full: %s (%w)", in.spaceNeeded(needed), err)
}

func (in Installation) spaceNeeded(needed int64) string {
	now := "an unknown amount"
	if free, ok := in.freeSpace(in.BackupDir); ok {
		now = megabytes(free)
	}
	text := fmt.Sprintf("%s needs up to %s and has %s free. Free some space, or set PACETION_BACKUP_DIR to a folder on another disk",
		in.BackupDir, megabytes(needed), now)
	// removeAbandoned spares new folders, because another installation may still use them.
	if left, _ := filepath.Glob(filepath.Join(in.BackupDir, tempPrefix+"*")); len(left) > 0 {
		text += ". You can delete what a killed backup left there, unless another backup is running: " + strings.Join(left, ", ")
	}
	return text
}

func megabytes(bytes int64) string { return fmt.Sprintf("%.1f MB", float64(bytes)/1e6) }

// freeSpace returns ok = false for file systems that do not know.
func freeSpace(dir string) (free int64, ok bool) {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(dir, &stat); err != nil || stat.Blocks == 0 {
		return 0, false
	}
	return int64(stat.Bavail) * int64(stat.Bsize), true
}

// databaseID names the database on its server. It is different in another installation,
// also when that was restored from a backup of this one.
func databaseID(ctx context.Context, pool *pgxpool.Pool) (id string, err error) {
	err = pool.QueryRow(ctx, `SELECT system_identifier || '/' || oid FROM pg_control_system(), pg_database
		WHERE datname = current_database()`).Scan(&id)
	if err != nil {
		return "", fmt.Errorf("identify the database: %w", err)
	}
	return id, nil
}
