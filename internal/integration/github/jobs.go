package github

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"

	"github.com/Moccilabs/pacetion/internal/integration/connection"
	"github.com/Moccilabs/pacetion/internal/integration/github/store"
)

const (
	// retention is how long the log of webhooks goes back.
	retention = 30 * 24 * time.Hour
	// processAttempts is how often a webhook is tried. The last one is some minutes after the first.
	processAttempts = 5
	// syncTime is enough for the most repositories that we ask for.
	syncTime = 5 * time.Minute
)

type processArgs struct {
	WorkspaceID uuid.UUID `json:"workspace_id"`
	DeliveryID  uuid.UUID `json:"delivery_id"`
}

func (processArgs) Kind() string { return "github.process" }

// InsertOpts implements river.JobArgsWithInsertOpts.
func (processArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{MaxAttempts: processAttempts}
}

type syncArgs struct {
	WorkspaceID  uuid.UUID `json:"workspace_id"`
	ConnectionID uuid.UUID `json:"connection_id"`
}

func (syncArgs) Kind() string { return "github.sync" }

// InsertOpts implements river.JobArgsWithInsertOpts. The daily job starts another one anyway.
func (syncArgs) InsertOpts() river.InsertOpts { return river.InsertOpts{MaxAttempts: 8} }

// upkeepAllArgs queues one upkeepArgs per workspace.
type upkeepAllArgs struct{}

func (upkeepAllArgs) Kind() string { return "github.upkeep_all" }

type upkeepArgs struct {
	WorkspaceID uuid.UUID `json:"workspace_id"`
}

func (upkeepArgs) Kind() string { return "github.upkeep" }

// AddJobs registers the jobs. The service needs the client that cfg is for, so it only has to exist
// when the client starts.
func AddJobs(cfg *river.Config, service func() *Service) error {
	cfg.PeriodicJobs = append(cfg.PeriodicJobs, river.NewPeriodicJob(river.PeriodicInterval(24*time.Hour),
		func() (river.JobArgs, *river.InsertOpts) { return upkeepAllArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: true}))
	return errors.Join(
		river.AddWorkerSafely(cfg.Workers, &processWorker{service: service}),
		river.AddWorkerSafely(cfg.Workers, &syncWorker{service: service}),
		river.AddWorkerSafely(cfg.Workers, &upkeepAllWorker{service: service}),
		river.AddWorkerSafely(cfg.Workers, &upkeepWorker{service: service}),
	)
}

type processWorker struct {
	river.WorkerDefaults[processArgs]
	service func() *Service
}

func (w *processWorker) Work(ctx context.Context, job *river.Job[processArgs]) error {
	s, args := w.service(), job.Args
	err := s.db.InWorkspace(ctx, args.WorkspaceID, func(tx pgx.Tx) error {
		if err := s.process(ctx, tx, args.WorkspaceID, args.DeliveryID); err != nil {
			return err
		}
		_, err := river.JobCompleteTx[*riverpgxv5.Driver](ctx, tx, job)
		return err
	})
	// The workspace is archived: trying again would not help. Somebody can do it when it is back.
	isLast := job.Attempt >= job.MaxAttempts || connection.IsNotFound(err)
	if err == nil || !isLast {
		return err
	}
	slog.ErrorContext(ctx, "cannot process a webhook from GitHub", "delivery_id", args.DeliveryID, "error", err)
	// ctx may be the reason: it ends with the time for the job.
	stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if failed := s.fail(stopCtx, args.WorkspaceID, args.DeliveryID); failed != nil {
		return errors.Join(err, failed)
	}
	return river.JobCancel(err)
}

type syncWorker struct {
	river.WorkerDefaults[syncArgs]
	service func() *Service
}

func (*syncWorker) Timeout(*river.Job[syncArgs]) time.Duration { return syncTime }

func (w *syncWorker) Work(ctx context.Context, job *river.Job[syncArgs]) error {
	return w.service().sync(ctx, job.Args.WorkspaceID, job.Args.ConnectionID)
}

type upkeepAllWorker struct {
	river.WorkerDefaults[upkeepAllArgs]
	service func() *Service
}

func (w *upkeepAllWorker) Work(ctx context.Context, _ *river.Job[upkeepAllArgs]) error {
	s := w.service()
	return s.db.InGlobal(ctx, func(tx pgx.Tx) error {
		ids, err := s.Workspaces.Lasting(ctx, tx)
		if err != nil || len(ids) == 0 {
			return err
		}
		params := make([]river.InsertManyParams, len(ids))
		for n, id := range ids {
			params[n].Args = upkeepArgs{WorkspaceID: id}
		}
		_, err = s.jobs.InsertManyTx(ctx, tx, params)
		return err
	})
}

// failLost marks the webhooks that wait although their job is gone, so that somebody can process them
// again. One whose job still exists waits as long as that takes. A webhook is stored and done in the
// same transaction as its job, so there is no moment in between.
func failLost(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID) error {
	_, err := tx.Exec(ctx, `UPDATE github_deliveries d SET state = 'failed'
		WHERE d.workspace_id = $1 AND d.state = 'waiting' AND NOT EXISTS (
			SELECT FROM river_job j WHERE j.kind = $2 AND j.finalized_at IS NULL AND j.args->>'delivery_id' = d.id::text)`,
		workspaceID, processArgs{}.Kind())
	return err
}

type upkeepWorker struct {
	river.WorkerDefaults[upkeepArgs]
	service func() *Service
}

// Work forgets old webhooks and looks once a day whether the connection still works. A workspace
// without one sends nothing to GitHub (INV-3).
func (w *upkeepWorker) Work(ctx context.Context, job *river.Job[upkeepArgs]) error {
	s, workspaceID := w.service(), job.Args.WorkspaceID
	return s.db.InWorkspace(ctx, workspaceID, func(tx pgx.Tx) error {
		q := store.New(tx)
		if err := q.DeleteOldDeliveries(ctx, store.DeleteOldDeliveriesParams{WorkspaceID: workspaceID, Retention: retention}); err != nil {
			return err
		}
		if err := failLost(ctx, tx, workspaceID); err != nil {
			return err
		}
		row, err := s.Connections.Get(ctx, tx, workspaceID, provider)
		if connection.IsNotFound(err) {
			return nil
		}
		if err != nil || row.ConnectedAt == nil {
			return err
		}
		return s.syncLater(ctx, tx, row)
	})
}
