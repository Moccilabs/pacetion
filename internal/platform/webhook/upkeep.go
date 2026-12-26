package webhook

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/Moccilabs/pacetion/internal/platform/tenancy"
)

// Retention is how long the ID of a report is remembered. No service sends one again after that.
const Retention = 30 * 24 * time.Hour

// upkeepArgs deletes the IDs of reports from long ago.
type upkeepArgs struct{}

func (upkeepArgs) Kind() string { return "webhook.upkeep" }

// AddJobs registers the daily job.
func AddJobs(cfg *river.Config, db *tenancy.DB) error {
	cfg.PeriodicJobs = append(cfg.PeriodicJobs, river.NewPeriodicJob(river.PeriodicInterval(24*time.Hour),
		func() (river.JobArgs, *river.InsertOpts) { return upkeepArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: true}))
	return river.AddWorkerSafely(cfg.Workers, &upkeepWorker{db: db})
}

type upkeepWorker struct {
	river.WorkerDefaults[upkeepArgs]
	db *tenancy.DB
}

func (w *upkeepWorker) Work(ctx context.Context, _ *river.Job[upkeepArgs]) error {
	return w.db.InGlobal(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "DELETE FROM webhook_deliveries WHERE received_at < now() - $1::interval", Retention); err != nil {
			return fmt.Errorf("delete old webhook IDs: %w", err)
		}
		return nil
	})
}
