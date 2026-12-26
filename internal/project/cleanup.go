package project

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/Moccilabs/pacetion/internal/platform/event"
	"github.com/Moccilabs/pacetion/internal/project/store"
)

// cleanupTimeout is longer than that of other jobs. Every step is a short transaction of its
// own, so a job that is stopped loses nothing, and the next one goes on from there.
const cleanupTimeout = 15 * time.Minute

// cleanupAllArgs queues one cleanupArgs per workspace, so that one failure does not stop the others.
type cleanupAllArgs struct{}

func (cleanupAllArgs) Kind() string { return "project.cleanup_all" }

type cleanupArgs struct {
	WorkspaceID uuid.UUID `json:"workspace_id"`
}

func (cleanupArgs) Kind() string { return "project.cleanup" }

// InsertOpts implements river.JobArgsWithInsertOpts. A job that is still waiting, running or
// retrying is enough. One that is done does not count.
func (cleanupArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{UniqueOpts: river.UniqueOpts{ByArgs: true, ByState: []rivertype.JobState{
		rivertype.JobStateAvailable, rivertype.JobStatePending, rivertype.JobStateRetryable, rivertype.JobStateRunning, rivertype.JobStateScheduled,
	}}}
}

// AddJobs registers the daily job that deletes projects and work items for good which were
// archived long enough ago. The service needs the client that cfg is for, so it only has to
// exist when the client starts.
func AddJobs(cfg *river.Config, service func() *Service) error {
	// Without the check at the start, an installation that restarts every day would never delete anything.
	cfg.PeriodicJobs = append(cfg.PeriodicJobs, river.NewPeriodicJob(river.PeriodicInterval(24*time.Hour),
		func() (river.JobArgs, *river.InsertOpts) { return cleanupAllArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: true}))
	return errors.Join(
		river.AddWorkerSafely(cfg.Workers, &cleanupAllWorker{service: service}),
		river.AddWorkerSafely(cfg.Workers, &cleanupWorker{service: service}),
	)
}

type cleanupAllWorker struct {
	river.WorkerDefaults[cleanupAllArgs]
	service func() *Service
}

func (w *cleanupAllWorker) Work(ctx context.Context, _ *river.Job[cleanupAllArgs]) error {
	s := w.service()
	return s.db.InGlobal(ctx, func(tx pgx.Tx) error {
		ids, err := s.members.IDs(ctx, tx)
		if err != nil || len(ids) == 0 {
			return err
		}
		params := make([]river.InsertManyParams, len(ids))
		for n, id := range ids {
			params[n].Args = cleanupArgs{WorkspaceID: id}
		}
		_, err = river.ClientFromContext[pgx.Tx](ctx).InsertManyTx(ctx, tx, params)
		return err
	})
}

type cleanupWorker struct {
	river.WorkerDefaults[cleanupArgs]
	service func() *Service
}

func (w *cleanupWorker) Timeout(*river.Job[cleanupArgs]) time.Duration { return cleanupTimeout }

func (w *cleanupWorker) Work(ctx context.Context, job *river.Job[cleanupArgs]) error {
	s, id := w.service(), job.Args.WorkspaceID
	return errors.Join(
		s.repeat(ctx, id, s.items.DeleteExpired),
		s.repeat(ctx, id, s.pages.DeleteExpired),
		s.repeat(ctx, id, s.deleteExpired),
	)
}

// repeat calls step, each time in a new transaction, until there is nothing more to do.
func (s *Service) repeat(ctx context.Context, workspaceID uuid.UUID, step func(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID) (more bool, err error)) error {
	for more := true; more; {
		if err := s.db.InWorkspace(ctx, workspaceID, func(tx pgx.Tx) (err error) {
			more, err = step(ctx, tx, workspaceID)
			return err
		}); err != nil {
			return fmt.Errorf("delete what was archived: %w", err)
		}
	}
	return nil
}

// deleteExpired deletes a part of the oldest project that was archived longer than the retention
// ago, and the project itself once nothing else is left. Nobody can restore it meanwhile.
func (s *Service) deleteExpired(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID) (more bool, err error) {
	q := store.New(tx)
	p, err := q.LockExpiredProject(ctx, store.LockExpiredProjectParams{WorkspaceID: workspaceID, Retention: retention})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if left, err := s.items.DeleteSome(ctx, tx, workspaceID, p.ID); left || err != nil {
		return true, err
	}
	if left, err := s.pages.DeletePages(ctx, tx, workspaceID, p.ID); left || err != nil {
		return true, err
	}
	if left, err := event.ForgetProject(ctx, tx, p.ID); left || err != nil {
		return true, err
	}
	if err := s.imports.DeleteImports(ctx, tx, workspaceID, p.ID); err != nil {
		return false, err
	}
	if err := q.DeleteProject(ctx, store.DeleteProjectParams{WorkspaceID: workspaceID, ID: p.ID}); err != nil {
		return false, err
	}
	slog.InfoContext(ctx, "deleted an archived project", "workspace_id", workspaceID, "project_id", p.ID)
	return true, s.events.Publish(ctx, tx, event.Event{
		WorkspaceID: workspaceID, ProjectID: p.ID, Type: event.ProjectDeleted, SubjectType: "project", SubjectID: p.ID, SubjectName: p.Name,
		Changes: map[string]event.Change{"identifier": {Old: p.Identifier}},
	})
}
