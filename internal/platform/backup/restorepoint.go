package backup

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Moccilabs/pacetion/internal/platform/db"
)

// archiveWait is how long the last part of the write-ahead log may take to arrive in the archive.
// Usually it is a second. People cannot work in the meantime.
const archiveWait = 2 * time.Minute

// archive is the part of PostgreSQL that sends the write-ahead log away.
type archive interface {
	// check returns an error when there is no archive.
	check(ctx context.Context, pool *pgxpool.Pool) error
	// mark gives this moment a name and waits until the archive has it.
	mark(ctx context.Context, pool *pgxpool.Pool, name string) error
}

// upgradeWithRestorePoint is upgrade for the cloud (AD-12). When a migration fails, the app stays out,
// and the error says how to go back.
func (in Installation) upgradeWithRestorePoint(ctx context.Context, pool *pgxpool.Pool, app db.AppRole, wasLocked bool, unfinished []string) error {
	wal := in.archive
	if wal == nil {
		wal = walArchive{}
	}
	name := upgradePrefix + time.Now().UTC().Format(timeLayout)
	prepare := func() error {
		if err := wal.check(ctx, pool); err != nil {
			return err
		}
		in.Log.InfoContext(ctx, "the database needs an upgrade: disconnecting the app and marking this moment in the archive")
		if err := db.ShutOut(ctx, pool, app); err != nil {
			return err
		}
		if err := wal.mark(ctx, pool, name); err != nil {
			return err
		}
		// After the restore point, so that a database that went back does not have the note.
		return db.MarkUpgrade(ctx, pool, append(unfinished[:len(unfinished):len(unfinished)], name))
	}
	if err := prepare(); err != nil {
		return in.notStarted(ctx, pool, app, wasLocked, unfinished, err)
	}
	in.Log.InfoContext(ctx, "the archive has everything from before the upgrade", "restore_point", name)
	err := db.MigrateLocked(ctx, pool, in.migrations, app, in.Log)
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		err = fmt.Errorf("the upgrade was interrupted: %w", err)
	}
	// The last step lets the app in, and can have worked although it returned an error.
	if lockErr := db.ShutOut(context.WithoutCancel(ctx), pool, app); lockErr != nil {
		err = fmt.Errorf("%w (and the app could not be disconnected again: %w)", err, lockErr)
	}
	if len(unfinished) > 0 {
		name = unfinished[0] // the later ones are from between two versions
	}
	return fmt.Errorf("%w. The app stays disconnected, because the database may be between two versions. Go back with the old version and %s", err, wayBack(name))
}

// wayBack returns the command that undoes an upgrade, from what MarkUpgrade has noted: the file of a
// backup or a restore point.
func wayBack(noted string) string {
	if strings.HasSuffix(noted, ".tar.gz") {
		return "`pacetion restore -replace " + noted + "`"
	}
	return "`./restore.sh --replace --to-name " + noted + "` in deploy/cloud"
}

type walArchive struct{}

func (walArchive) check(ctx context.Context, pool *pgxpool.Pool) error {
	var on bool
	if err := pool.QueryRow(ctx, "SELECT current_setting('archive_mode') <> 'off'").Scan(&on); err != nil {
		return fmt.Errorf("look for the archive: %w", err)
	}
	if !on {
		return errors.New("-restore-point needs a PostgreSQL that archives its write-ahead log, and this one does not (archive_mode)")
	}
	return nil
}

func (walArchive) mark(ctx context.Context, pool *pgxpool.Pool, name string) error {
	// The restore point is in the segment that ends with the switch.
	var segment string
	if err := pool.QueryRow(ctx, "SELECT pg_walfile_name(pg_create_restore_point($1))", name).Scan(&segment); err != nil {
		return fmt.Errorf("mark the moment before the upgrade: %w", err)
	}
	if _, err := pool.Exec(ctx, "SELECT pg_switch_wal()"); err != nil {
		return fmt.Errorf("end the segment of the write-ahead log: %w", err)
	}
	for deadline := time.Now().Add(archiveWait); ; {
		// The end of the name is the position. The first 8 digits are the timeline. After a restore, the
		// last part of the old one has the same position, but not what was written since.
		var arrived bool
		var failures int64
		if err := pool.QueryRow(ctx, `SELECT coalesce(length(last_archived_wal) >= 24 AND last_archived_wal NOT LIKE '%.partial' AND substr(last_archived_wal, 9, 16) >= substr($1, 9, 16), false), failed_count
			FROM pg_stat_archiver`, segment).Scan(&arrived, &failures); err != nil {
			return fmt.Errorf("look at the archive: %w", err)
		}
		if arrived {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the archive does not have the write-ahead log after %s (%d failures so far): look at the log of PostgreSQL", archiveWait, failures)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}
