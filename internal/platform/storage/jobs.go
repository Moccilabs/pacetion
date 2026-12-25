package storage

import (
	"context"
	"errors"
	"log/slog"
	"path"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/Moccilabs/pacetion/internal/platform/db"
)

const (
	// Queue is where deletions wait. One at a time is enough: nobody waits for them.
	Queue = "files"
	// uploadLimit is the longest time that one upload may take.
	uploadLimit = 12 * time.Hour
	// unfinishedAfter is when an upload has surely broken off, or the server was killed before the
	// owner took the file. The job that looks for those runs every hour, so that nothing is left
	// after a day.
	unfinishedAfter = 23 * time.Hour
	// waitingAfter is how long a file waits for the comment that it was uploaded for.
	waitingAfter = 7 * 24 * time.Hour
	// lockWait is when a deletion looks again whether a backup is still running.
	lockWait = time.Minute
	// folderTimeout is enough for the largest workspace.
	folderTimeout = time.Hour
)

// Every kind of job has the workspace in its arguments. It is missing for the pictures of people.

type removeArgs struct {
	WorkspaceID *uuid.UUID `json:"workspace_id,omitempty"`
	Location    string     `json:"location"`
	Names       []string   `json:"names"`
}

func (removeArgs) Kind() string { return "storage.remove" }

// InsertOpts implements river.JobArgsWithInsertOpts.
func (removeArgs) InsertOpts() river.InsertOpts { return river.InsertOpts{Queue: Queue} }

type removeAllArgs struct {
	WorkspaceID uuid.UUID `json:"workspace_id"`
	Location    string    `json:"location"`
}

func (removeAllArgs) Kind() string { return "storage.remove_all" }

// InsertOpts implements river.JobArgsWithInsertOpts.
func (removeAllArgs) InsertOpts() river.InsertOpts { return river.InsertOpts{Queue: Queue} }

type tendAllArgs struct{}

func (tendAllArgs) Kind() string { return "storage.tend_all" }

type tendArgs struct {
	WorkspaceID *uuid.UUID `json:"workspace_id,omitempty"`
}

func (tendArgs) Kind() string { return "storage.tend" }

type sweepAllArgs struct{}

func (sweepAllArgs) Kind() string { return "storage.sweep_all" }

// InsertOpts implements river.JobArgsWithInsertOpts.
func (sweepAllArgs) InsertOpts() river.InsertOpts { return river.InsertOpts{Queue: Queue} }

type sweepArgs struct {
	WorkspaceID *uuid.UUID `json:"workspace_id,omitempty"`
	Location    string     `json:"location"`
}

func (sweepArgs) Kind() string { return "storage.sweep" }

// InsertOpts implements river.JobArgsWithInsertOpts.
func (sweepArgs) InsertOpts() river.InsertOpts { return river.InsertOpts{Queue: Queue} }

type worker[T river.JobArgs] struct {
	river.WorkerDefaults[T]
	timeout time.Duration
	work    func(ctx context.Context, args T) error
}

func (w *worker[T]) Work(ctx context.Context, job *river.Job[T]) error { return w.work(ctx, job.Args) }

func (w *worker[T]) Timeout(*river.Job[T]) time.Duration { return w.timeout }

// AddJobs registers the deletion of contents, and what looks for files that nobody needs: every
// hour in the database, and once a day in the storage.
func (s *Store) AddJobs(cfg *river.Config) error {
	for _, periodic := range []struct {
		every time.Duration
		args  river.JobArgs
	}{{time.Hour, tendAllArgs{}}, {24 * time.Hour, sweepAllArgs{}}} {
		cfg.PeriodicJobs = append(cfg.PeriodicJobs, river.NewPeriodicJob(river.PeriodicInterval(periodic.every),
			func() (river.JobArgs, *river.InsertOpts) { return periodic.args, nil },
			// Otherwise an installation that restarts every day would never look.
			&river.PeriodicJobOpts{RunOnStart: true}))
	}
	return errors.Join(
		river.AddWorkerSafely(cfg.Workers, &worker[removeArgs]{timeout: folderTimeout, work: func(ctx context.Context, args removeArgs) error {
			return s.removeContents(ctx, args.Location, args.Names)
		}}),
		river.AddWorkerSafely(cfg.Workers, &worker[removeAllArgs]{timeout: folderTimeout, work: s.removeAll}),
		river.AddWorkerSafely(cfg.Workers, &worker[tendAllArgs]{work: func(ctx context.Context, _ tendAllArgs) error { return s.tendAll(ctx) }}),
		river.AddWorkerSafely(cfg.Workers, &worker[tendArgs]{timeout: folderTimeout, work: func(ctx context.Context, args tendArgs) error {
			return s.tend(ctx, orNil(args.WorkspaceID))
		}}),
		river.AddWorkerSafely(cfg.Workers, &worker[sweepAllArgs]{timeout: folderTimeout, work: func(ctx context.Context, _ sweepAllArgs) error { return s.sweepAll(ctx) }}),
		river.AddWorkerSafely(cfg.Workers, &worker[sweepArgs]{timeout: folderTimeout, work: func(ctx context.Context, args sweepArgs) error {
			return s.sweep(ctx, orNil(args.WorkspaceID), args.Location)
		}}),
	)
}

func orNil(id *uuid.UUID) uuid.UUID {
	if id == nil {
		return uuid.Nil
	}
	return *id
}

// removeContents deletes contents, unless a backup is running: the backup may have a row that
// mentions one of them, and has to find it. Then the job comes back later.
func (s *Store) removeContents(ctx context.Context, location string, names []string) error {
	if len(names) == 0 {
		return nil
	}
	d, err := s.driver(location)
	if err != nil {
		return err
	}
	return s.unlessBackup(ctx, func() error {
		for _, name := range names {
			if err := d.remove(ctx, name); err != nil {
				return err
			}
		}
		return nil
	})
}

// unlessBackup runs remove while no backup can start.
func (s *Store) unlessBackup(ctx context.Context, remove func() error) error {
	return s.DB.InGlobal(ctx, func(tx pgx.Tx) error {
		free, err := db.TryLockFiles(ctx, tx)
		if err != nil {
			return err
		}
		if !free {
			return river.JobSnooze(lockWait)
		}
		return remove()
	})
}

// RemoveWorkspace deletes the contents of all files of a workspace soon after tx, in which the
// workspace itself is deleted for good. Whoever deletes a workspace has to call it, because
// contents of a workspace that is not in the database are left alone: see sweepAll.
func (s *Store) RemoveWorkspace(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID) error {
	for location := range s.drivers {
		if _, err := s.Jobs().InsertTx(ctx, tx, removeAllArgs{WorkspaceID: workspaceID, Location: location}, nil); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) removeAll(ctx context.Context, args removeAllArgs) error {
	d, err := s.driver(args.Location)
	if err != nil {
		return err
	}
	folder := folderOf(args.WorkspaceID)
	if err := d.each(ctx, folder, func(names []string) error { return s.removeContents(ctx, args.Location, names) }); err != nil {
		return err
	}
	return s.unlessBackup(ctx, func() error { return d.removeFolder(folder) })
}

func (s *Store) tendAll(ctx context.Context) error {
	return s.DB.InGlobal(ctx, func(tx pgx.Tx) error {
		ids, err := s.Workspaces(ctx, tx)
		if err != nil {
			return err
		}
		jobs := []river.InsertManyParams{{Args: tendArgs{}}}
		for _, id := range ids {
			jobs = append(jobs, river.InsertManyParams{Args: tendArgs{WorkspaceID: &id}})
		}
		_, err = s.Jobs().InsertManyTx(ctx, tx, jobs)
		return err
	})
}

// tend deletes files whose upload broke off, and those whose owner is gone. It does not matter who
// deleted the owner, and how.
func (s *Store) tend(ctx context.Context, workspaceID uuid.UUID) error {
	sc := scopeOf(workspaceID)
	for more := true; more; {
		if err := s.in(ctx, workspaceID, func(tx pgx.Tx) error {
			rows, err := tx.Query(ctx, "SELECT id FROM "+sc.table+` WHERE state <> 'ready' AND created_at < now() -
				CASE WHEN state = 'stored' AND `+sc.waits+` THEN $2::interval ELSE $1::interval END LIMIT $3`, unfinishedAfter, waitingAfter, batchSize)
			if err != nil {
				return err
			}
			ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
			if err != nil {
				return err
			}
			more = len(ids) == batchSize
			return s.Remove(ctx, tx, workspaceID, ids...)
		}); err != nil {
			return err
		}
	}
	for after, more := uuid.Nil, true; more; {
		if err := s.in(ctx, workspaceID, func(tx pgx.Tx) error {
			files, err := s.find(ctx, tx, workspaceID, "state = 'ready' AND id > $1 ORDER BY id LIMIT $2", after, batchSize)
			if err != nil || len(files) == 0 {
				more = false
				return err
			}
			after, more = files[len(files)-1].ID, len(files) == batchSize
			unneeded, err := s.unneeded(ctx, tx, workspaceID, files)
			if err != nil {
				return err
			}
			return s.Remove(ctx, tx, workspaceID, unneeded...)
		}); err != nil {
			return err
		}
	}
	return nil
}

// unneeded asks the owners of files, which are all of one workspace, which ones they do not have
// any more.
func (s *Store) unneeded(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, files []File) (ids []uuid.UUID, err error) {
	byOwner := map[string][]uuid.UUID{}
	for _, f := range files {
		byOwner[f.OwnerType] = append(byOwner[f.OwnerType], f.ID)
	}
	for kind, owned := range byOwner {
		ask, known := s.Owners[kind]
		if !known {
			slog.WarnContext(ctx, "keeping files of an unknown owner", "owner_type", kind, "files", len(owned))
			continue
		}
		needed, err := ask(ctx, tx, workspaceID, owned)
		if err != nil {
			return nil, err
		}
		has := set(needed)
		for _, id := range owned {
			if !has[id] {
				ids = append(ids, id)
			}
		}
	}
	return ids, nil
}

func set(ids []uuid.UUID) map[uuid.UUID]bool {
	has := make(map[uuid.UUID]bool, len(ids))
	for _, id := range ids {
		has[id] = true
	}
	return has
}

// sweepAll looks for contents without a file in the database, one job for each folder. It leaves the
// folder of a workspace alone that is not in the database: more likely than a leftover is that
// this installation got an empty database by mistake, or shares the bucket with another one.
func (s *Store) sweepAll(ctx context.Context) error {
	var jobs []river.InsertManyParams
	var problems error
	for location, d := range s.drivers {
		folders, err := d.folders(ctx, contentFolder)
		if err != nil {
			problems = errors.Join(problems, err) // the other one can still be looked through
			continue
		}
		var workspaces []uuid.UUID
		if err := s.DB.InGlobal(ctx, func(tx pgx.Tx) (err error) {
			workspaces, err = s.Workspaces(ctx, tx)
			return err
		}); err != nil {
			return err
		}
		exists, unknown := set(workspaces), 0
		for _, folder := range folders {
			if folder == peopleFolder {
				jobs = append(jobs, river.InsertManyParams{Args: sweepArgs{Location: location}})
				continue
			}
			id, err := uuid.Parse(folder)
			if err != nil || !exists[id] {
				unknown++
				continue
			}
			jobs = append(jobs, river.InsertManyParams{Args: sweepArgs{WorkspaceID: &id, Location: location}})
		}
		if unknown > 0 {
			slog.InfoContext(ctx, "the storage has folders of workspaces that are not in the database", "location", location, "folders", unknown)
		}
	}
	if len(jobs) == 0 {
		return problems
	}
	return errors.Join(problems, s.DB.InGlobal(ctx, func(tx pgx.Tx) error {
		_, err := s.Jobs().InsertManyTx(ctx, tx, jobs)
		return err
	}))
}

// sweep deletes the contents in one folder that no file in the database has. Every upload has its
// row before its content, so none of those can be one that is just arriving.
func (s *Store) sweep(ctx context.Context, workspaceID uuid.UUID, location string) error {
	d, err := s.driver(location)
	if err != nil {
		return err
	}
	return d.each(ctx, folderOf(workspaceID), func(names []string) error {
		byID := make(map[uuid.UUID]string, len(names))
		ids := make([]uuid.UUID, 0, len(names))
		for _, name := range names {
			// Whatever else somebody has put there is not ours to delete.
			if id, err := uuid.Parse(path.Base(name)); err == nil && name == (File{ID: id, WorkspaceID: workspaceID}).content() {
				byID[id] = name
				ids = append(ids, id)
			}
		}
		if err := s.in(ctx, workspaceID, func(tx pgx.Tx) error {
			rows, err := tx.Query(ctx, "SELECT id FROM "+scopeOf(workspaceID).table+" WHERE id = ANY ($1)", ids)
			if err != nil {
				return err
			}
			known, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
			for _, id := range known {
				delete(byID, id)
			}
			return err
		}); err != nil {
			return err
		}
		stray := make([]string, 0, len(byID))
		for _, name := range byID {
			stray = append(stray, name)
		}
		return s.removeContents(ctx, location, stray)
	})
}
