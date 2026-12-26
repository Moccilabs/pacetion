package demo

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/Moccilabs/pacetion/internal/demo/store"
)

const (
	// Queue deletes demos, one after the other: a crowd that came together also ends together, and
	// the visitors of other demos should not notice.
	Queue = "demo"
	// cleanupInterval is how late a demo may be deleted. Its visitor is out on time, because the
	// session ends by itself.
	cleanupInterval = time.Minute
	// removeTimeout allows for a visitor who has filled their demo with whatever they found.
	removeTimeout = 10 * time.Minute
)

type cleanupArgs struct{}

func (cleanupArgs) Kind() string { return "demo.cleanup" }

type removeArgs struct {
	ID uuid.UUID `json:"id"`
}

func (removeArgs) Kind() string { return "demo.remove" }

// InsertOpts implements river.JobArgsWithInsertOpts. One that has not finished yet is enough.
func (removeArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: Queue, UniqueOpts: river.UniqueOpts{ByArgs: true, ByState: []rivertype.JobState{
		rivertype.JobStateAvailable, rivertype.JobStatePending, rivertype.JobStateRetryable, rivertype.JobStateRunning, rivertype.JobStateScheduled,
	}}}
}

// AddJobs registers the jobs that delete demos whose time is over, also those that ended while no
// worker was running.
func AddJobs(cfg *river.Config, service func() *Service) error {
	cfg.PeriodicJobs = append(cfg.PeriodicJobs, river.NewPeriodicJob(river.PeriodicInterval(cleanupInterval),
		func() (river.JobArgs, *river.InsertOpts) { return cleanupArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: true}))
	return errors.Join(
		river.AddWorkerSafely(cfg.Workers, &cleanupWorker{service: service}),
		river.AddWorkerSafely(cfg.Workers, &removeWorker{service: service}),
	)
}

type cleanupWorker struct {
	river.WorkerDefaults[cleanupArgs]
	service func() *Service
}

func (w *cleanupWorker) Work(ctx context.Context, _ *river.Job[cleanupArgs]) error {
	return w.service().db.InGlobal(ctx, func(tx pgx.Tx) error {
		q := store.New(tx)
		if err := q.ForgetAddresses(ctx, addressWindow); err != nil {
			return err
		}
		ids, err := q.ListExpiredDemos(ctx)
		if err != nil || len(ids) == 0 {
			return err
		}
		jobs := make([]river.InsertManyParams, len(ids))
		for n, id := range ids {
			jobs[n].Args = removeArgs{ID: id}
		}
		_, err = river.ClientFromContext[pgx.Tx](ctx).InsertManyTx(ctx, tx, jobs)
		return err
	})
}

type removeWorker struct {
	river.WorkerDefaults[removeArgs]
	service func() *Service
}

func (*removeWorker) Timeout(*river.Job[removeArgs]) time.Duration { return removeTimeout }

func (w *removeWorker) Work(ctx context.Context, job *river.Job[removeArgs]) error {
	if err := w.service().remove(ctx, job.Args.ID); err != nil {
		return fmt.Errorf("delete a demo: %w", err)
	}
	return nil
}
