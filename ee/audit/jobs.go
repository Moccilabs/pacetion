package audit

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/Moccilabs/pacetion/ee/audit/store"
	"github.com/Moccilabs/pacetion/internal/platform/event"
)

const tidyInterval = 10 * time.Minute

type tidyArgs struct{}

func (tidyArgs) Kind() string { return "audit.tidy" }

type tidyWorker struct {
	river.WorkerDefaults[tidyArgs]
	service *Service
}

// AddJobs registers the job that adds up failed sign-ins when their hour is over. It also starts
// recording after an update of an installation that had a license before.
func (s *Service) AddJobs(cfg *river.Config) error {
	cfg.PeriodicJobs = append(cfg.PeriodicJobs, river.NewPeriodicJob(river.PeriodicInterval(tidyInterval),
		func() (river.JobArgs, *river.InsertOpts) { return tidyArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: true}))
	return river.AddWorkerSafely(cfg.Workers, &tidyWorker{service: s})
}

func (w *tidyWorker) Work(ctx context.Context, _ *river.Job[tidyArgs]) error {
	s := w.service
	if err := s.startIfLicensed(ctx); err != nil {
		return err
	}
	return s.db.InGlobal(ctx, func(tx pgx.Tx) error {
		over, err := store.New(tx).TakeFailures(ctx, failureWindow)
		if err != nil {
			return err
		}
		for _, failures := range over {
			if err := s.recorder.summarize(ctx, tx, failures.UserID, event.AccountType(failures.Event), failures.Since, failures.Count); err != nil {
				return err
			}
		}
		return nil
	})
}
