package backup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"path/filepath"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Moccilabs/pacetion/internal/platform/db"
	"github.com/Moccilabs/pacetion/migrations"
)

// Target is the installation that receives a backup. It has to be empty unless Replace is set.
type Target struct {
	OwnerDatabaseURL string
	// DatabaseURL names the limited role, which Restore creates like `migrate` does.
	DatabaseURL string
	SecretKey   string
	DataDir     string
	// AcceptOtherKey continues although SecretKey is not the key from the time of the backup.
	AcceptOtherKey bool
	// Replace gives up everything that is in the installation now.
	Replace bool
	Log     *slog.Logger
}

// ErrOtherKey says that PACETION_SECRET_KEY is not the key from the time of the backup.
var ErrOtherKey = errors.New("PACETION_SECRET_KEY is not the key that this installation had at the time of the backup")

// ErrNotUndone says that a restore failed and the database is not as it was before.
var ErrNotUndone = errors.New("the database could not be put back either")

// WithoutKey says what a restore with another key costs.
const WithoutKey = "credentials that Pacetion stored encrypted, such as integration tokens, API keys and two-factor secrets, " +
	"cannot be read and have to be entered again, and open invites, join links and reset links stop working. Everything else works, and people can sign in with their passwords"

const stagingPrefix = ".restore-"

// ErrDatabaseOnly says that a backup from before an upgrade does not fit the target.
var ErrDatabaseOnly = errors.New("this backup was made before an upgrade and has only the database, without the local files")

// Restore puts a backup into an installation and updates its schema. If it returns
// an error other than ErrNotUndone, the installation is as it was before, with one possible
// exception: a limited role that already existed can have the password from t.DatabaseURL,
// which the configured app needs anyway.
func Restore(ctx context.Context, file string, t Target) (_ Manifest, err error) {
	defer func() {
		if ctx.Err() != nil && err != nil {
			err = fmt.Errorf("the restore was interrupted: %w", err)
		}
	}()
	archive, err := os.Open(file)
	if err != nil {
		return Manifest{}, err
	}
	defer archive.Close()
	if err := checkDir("PACETION_DATA_DIR", t.DataDir); err != nil {
		return Manifest{}, err
	}
	app, err := db.ParseAppRole(t.DatabaseURL)
	if err != nil {
		return Manifest{}, err
	}
	pg, err := newClient(t.OwnerDatabaseURL)
	if err != nil {
		return Manifest{}, err
	}
	pg.secrets = append(pg.secrets, app.Password)
	pool, err := db.OpenOwner(ctx, t.OwnerDatabaseURL)
	if err != nil {
		return Manifest{}, err
	}
	defer pool.Close()
	unlock, err := db.TryLockSchema(ctx, pool)
	if err != nil {
		return Manifest{}, err
	}
	defer unlock()
	state, err := inspectTarget(ctx, pool, app, t)
	if err != nil {
		return Manifest{}, err
	}

	if err := removeStaging(t.DataDir); err != nil {
		return Manifest{}, err
	}
	staging, err := os.MkdirTemp(t.DataDir, stagingPrefix)
	if err != nil {
		return Manifest{}, err
	}
	defer os.RemoveAll(staging)

	m, err := unpack(ctx, archive, staging)
	if err != nil {
		return Manifest{}, err
	}
	if err := checkVersion(m); err != nil {
		return Manifest{}, err
	}
	if m.DatabaseOnly {
		if err := checkSameDatabase(ctx, pool, m, t.Replace); err != nil {
			return Manifest{}, err
		}
	}
	if !m.MadeWith(t.SecretKey) {
		if !t.AcceptOtherKey {
			return Manifest{}, ErrOtherKey
		}
		t.Log.WarnContext(ctx, "restoring with another PACETION_SECRET_KEY: "+WithoutKey)
	}
	if err := giveToOwner(filepath.Join(staging, filesDir), t.DataDir); err != nil {
		return Manifest{}, err
	}

	// The migrations have their own transactions. If one fails after the data arrived, this
	// copy of the installation puts the database back.
	previous := filepath.Join(staging, "previous.dump")
	if err := pg.dumpToPutBack(ctx, pool, previous); err != nil {
		return Manifest{}, fmt.Errorf("save the state before the restore: %w", err)
	}
	before := "SET LOCAL lock_timeout = '30s';\n"
	if !t.Replace {
		before += refuseData
	}
	before += state.createRole + ";\n"
	if state.hasSchema {
		before += emptySchema
	}
	if t.Replace {
		before += state.refuseApp // when the locks on the tables keep it from adding data
	}
	t.Log.InfoContext(ctx, "restoring", "created_at", m.CreatedAt, "app_version", m.AppVersion,
		"schema", m.SchemaVersion, "files", m.Files())
	// The app stays out until finish has run the migrations.
	if err := pg.load(ctx, before, filepath.Join(staging, dumpName), app.LockOut()); err != nil {
		return Manifest{}, err
	}

	if err := finish(ctx, pool, app, m, staging, t); err != nil {
		if undoErr := pg.load(context.WithoutCancel(ctx), emptySchema, previous, state.undoRole); undoErr != nil {
			next := "Start again with empty volumes"
			if t.Replace {
				next = "Run the same command again. Do not delete the volumes: they have the local files"
			}
			err = fmt.Errorf("%w; %w: %w. %s", err, ErrNotUndone, undoErr, next)
		}
		return Manifest{}, err
	}
	return m, nil
}

// finish does what has to happen after the data is in the database.
func finish(ctx context.Context, pool *pgxpool.Pool, app db.AppRole, m Manifest, staging string, t Target) error {
	pool.Reset() // the connections know tables that no longer exist
	if version, err := db.SchemaVersion(ctx, pool); err != nil {
		return err
	} else if version != m.SchemaVersion {
		return damaged("the manifest says schema %d but the database has schema %d", m.SchemaVersion, version)
	}
	if err := db.MigrateLocked(ctx, pool, migrations.FS, app, t.Log); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if m.DatabaseOnly {
		return nil // the local files stay
	}
	return moveFiles(staging, t.DataDir)
}

// targetState is what Restore has to know about the installation it replaces.
type targetState struct {
	hasSchema  bool   // `migrate` ran before
	refuseApp  string // SQL that fails when the app is connected
	createRole string // SQL that prepares the limited role
	undoRole   string // SQL that removes it again, or lets it log in only if it could before
}

// ownTables selects the tables in the schema that no PostgreSQL extension brought along.
const ownTables = `
	SELECT c.oid, c.relname FROM pg_catalog.pg_class c
	WHERE c.relnamespace = 'public'::regnamespace AND c.relkind IN ('r', 'p', 'v', 'm', 'f')
	  AND NOT EXISTS (SELECT FROM pg_catalog.pg_depend d
	                  WHERE d.classid = 'pg_catalog.pg_class'::regclass AND d.objid = c.oid AND d.deptype = 'e')`

// refuseData fails when a table has rows that `migrate`, or an app without users, did not
// write. It runs before the restore and again inside its transaction, where the locks keep
// anyone from adding data.
const refuseData = `
DO $refuse$
DECLARE
	t record;
	has_rows boolean;
BEGIN
	SET LOCAL row_security = off;
	FOR t IN SELECT * FROM (` + ownTables + `) own
		WHERE relname NOT IN ('goose_db_version', 'schema_info', 'instance_setup', 'login_attempts')
		  AND relname NOT LIKE 'river\_%'
	LOOP
		EXECUTE pg_catalog.format('LOCK TABLE public.%I IN ACCESS EXCLUSIVE MODE', t.relname);
		EXECUTE pg_catalog.format('SELECT EXISTS (SELECT FROM public.%I)', t.relname) INTO has_rows;
		IF has_rows THEN
			RAISE EXCEPTION 'this installation already contains data (table %)', t.relname;
		END IF;
	END LOOP;
END
$refuse$;
`

// emptySchema recreates the schema the way PostgreSQL creates it in a new database.
const emptySchema = `
DROP SCHEMA public CASCADE;
CREATE SCHEMA public;
ALTER SCHEMA public OWNER TO pg_database_owner;
GRANT USAGE ON SCHEMA public TO PUBLIC;
COMMENT ON SCHEMA public IS 'standard public schema';
`

const (
	onlyEmpty = "a backup can only be restored into an empty installation"
	stopFirst = "Pacetion is running and connected to this database: stop it first"
)

// checkSameDatabase refuses a backup without local files, unless it goes back to the
// database that it came from: elsewhere, the files would be missing.
func checkSameDatabase(ctx context.Context, pool *pgxpool.Pool, m Manifest, replace bool) error {
	if !replace {
		return fmt.Errorf("%w: it can only replace the database it was made of, with -replace", ErrDatabaseOnly)
	}
	id, err := databaseID(ctx, pool)
	if err != nil {
		return err
	}
	if id != m.DatabaseID {
		return fmt.Errorf("%w: it belongs to another installation. Use a backup made by `pacetion backup`", ErrDatabaseOnly)
	}
	return nil
}

// inspectTarget refuses an installation that is in use or, unless t.Replace is set, not
// empty. It changes nothing.
func inspectTarget(ctx context.Context, pool *pgxpool.Pool, app db.AppRole, t Target) (state targetState, err error) {
	if err := checkOwner(ctx, pool); err != nil {
		return state, err
	}
	var isPacetion bool
	err = pool.QueryRow(ctx, `
		SELECT EXISTS (`+ownTables+`),
		       to_regclass('public.goose_db_version') IS NOT NULL AND to_regclass('public.schema_info') IS NOT NULL`).
		Scan(&state.hasSchema, &isPacetion)
	if err != nil {
		return state, fmt.Errorf("inspect the database: %w", err)
	}
	if state.hasSchema && !isPacetion {
		return state, fmt.Errorf("the database contains tables that do not belong to Pacetion: %s", onlyEmpty)
	}

	tx, err := pool.Begin(ctx)
	if err != nil {
		return state, err
	}
	defer tx.Rollback(context.WithoutCancel(ctx))
	// An app that is running holds no locks for long. Ask for its connections first, to
	// give the more helpful answer when it does.
	var connections int
	err = tx.QueryRow(ctx, "SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND usename = $1", app.Name).Scan(&connections)
	if err != nil {
		return state, fmt.Errorf("look for a running app: %w", err)
	}
	if connections > 0 {
		return state, errors.New(stopFirst)
	}
	if !t.Replace {
		if err := checkEmpty(ctx, tx, t.DataDir); err != nil {
			return state, err
		}
	}
	err = tx.QueryRow(ctx, `SELECT format('
		DO $refuse$ BEGIN
			IF EXISTS (SELECT FROM pg_catalog.pg_stat_activity WHERE datname = current_database() AND usename = %L) THEN
				RAISE EXCEPTION %L;
			END IF;
		END $refuse$;', $1::text, $2::text)`, app.Name, stopFirst).Scan(&state.refuseApp)
	if err != nil {
		return state, fmt.Errorf("quote role: %w", err)
	}
	var exists bool
	if state.createRole, exists, err = app.Statement(ctx, tx); err != nil {
		return state, err
	}
	locked, err := app.LockedOut(ctx, pool)
	switch {
	case err != nil:
		return state, err
	case !exists:
		state.undoRole = "DROP ROLE " + pgx.Identifier{app.Name}.Sanitize() + ";"
	case locked:
		state.undoRole = app.LockOut()
	default:
		state.undoRole = app.LetIn()
	}
	return state, nil
}

// checkEmpty fails when there is data or a file.
func checkEmpty(ctx context.Context, tx pgx.Tx, dataDir string) error {
	if _, err := tx.Exec(ctx, "SET LOCAL lock_timeout = '30s'"); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, refuseData); err != nil {
		if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && pgErr.Code == "P0001" { // RAISE EXCEPTION
			return fmt.Errorf("%s: %s", pgErr.Message, onlyEmpty)
		}
		return fmt.Errorf("look for data: %w", err)
	}
	files := filepath.Join(dataDir, filesDir)
	hasFiles, err := containsFiles(files)
	if err != nil {
		return err
	}
	if hasFiles {
		return fmt.Errorf("the folder %s already contains files: %s", files, onlyEmpty)
	}
	return nil
}

func containsFiles(dir string) (bool, error) {
	found := false
	err := filepath.WalkDir(dir, func(name string, d fs.DirEntry, err error) error {
		if name == dir && errors.Is(err, fs.ErrNotExist) {
			return fs.SkipAll
		}
		if err != nil {
			return err
		}
		if !d.IsDir() {
			found = true
			return fs.SkipAll
		}
		return nil
	})
	return found, err
}

// unpack writes the entries to dir and verifies them.
func unpack(ctx context.Context, archive io.Reader, dir string) (Manifest, error) {
	root, err := os.OpenRoot(dir) // no entry can get out of here, whatever its name is
	if err != nil {
		return Manifest{}, err
	}
	defer root.Close()
	return readArchive(ctx, archive, func(name string) (io.WriteCloser, error) {
		if err := root.MkdirAll(path.Dir(name), 0o700); err != nil {
			return nil, err
		}
		f, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return nil, err
		}
		return syncedFile{f}, nil
	})
}

// syncedFile is on disk once it is closed.
type syncedFile struct{ *os.File }

func (f syncedFile) Close() error { return errors.Join(f.Sync(), f.File.Close()) }

// giveToOwner gives restored files to the owner of the data folder: the app, which has to
// read them, while the restore itself runs as root.
func giveToOwner(files, dataDir string) error {
	uid, gid, ok := ownerToKeep(dataDir)
	if !ok {
		return nil
	}
	return filepath.WalkDir(files, func(name string, _ fs.DirEntry, err error) error {
		if name == files && errors.Is(err, fs.ErrNotExist) {
			return fs.SkipAll
		}
		if err != nil {
			return err
		}
		return os.Lchown(name, uid, gid)
	})
}

// removeStaging deletes what killed restores left behind. The caller holds the lock, so no
// restore is running. If the kill was between the two renames of moveFiles, the old files
// go back first: this restore can fail, or be one that keeps them.
func removeStaging(dataDir string) error {
	leftovers, _ := filepath.Glob(filepath.Join(dataDir, stagingPrefix+"*"))
	for _, dir := range leftovers {
		to := filepath.Join(dataDir, filesDir)
		if _, err := os.Lstat(to); errors.Is(err, fs.ErrNotExist) {
			if err := os.Rename(filepath.Join(dir, previousFiles), to); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
		}
		_ = os.RemoveAll(dir)
	}
	return nil
}

// previousFiles is the name of the replaced files in the staging folder.
const previousFiles = "previous-files"

// moveFiles replaces the local files by the unpacked ones, or changes nothing. A backup
// without files leaves none.
func moveFiles(staging, dataDir string) error {
	from, to, previous := filepath.Join(staging, filesDir), filepath.Join(dataDir, filesDir), filepath.Join(staging, previousFiles)
	// move tells whether there was something to move.
	move := func(from, to string) (bool, error) {
		err := os.Rename(from, to)
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		return err == nil, err
	}
	hadOld, err := move(to, previous)
	if err != nil {
		return err
	}
	hasNew, err := move(from, to)
	if err == nil {
		if err = syncDir(dataDir); err == nil {
			return nil
		}
	}
	if hasNew {
		err = errors.Join(err, os.Rename(to, from))
	}
	if hadOld {
		err = errors.Join(err, os.Rename(previous, to))
	}
	return err
}
