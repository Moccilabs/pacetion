package notify

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/Moccilabs/pacetion/internal/notify/store"
	"github.com/Moccilabs/pacetion/internal/platform/event"
	"github.com/Moccilabs/pacetion/internal/platform/tenancy"
)

const (
	// wakeInterval is how late open pages may learn that a snoozed notification is back.
	// Whoever loads the inbox sees it on time.
	wakeInterval = time.Minute
	// retention is how long a notification is kept that somebody has read.
	retention = 180 * 24 * time.Hour
)

// allArgs queues one upkeepArgs per workspace (AD-2).
type allArgs struct {
	Cleanup bool `json:"cleanup"`
}

func (allArgs) Kind() string { return "notify.upkeep_all" }

type upkeepArgs struct {
	WorkspaceID uuid.UUID `json:"workspace_id"`
	Cleanup     bool      `json:"cleanup"` // deletes old notifications, instead of waking snoozed ones
}

func (upkeepArgs) Kind() string { return "notify.upkeep" }

// InsertOpts implements river.JobArgsWithInsertOpts. One that has not finished yet is enough.
func (upkeepArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{UniqueOpts: river.UniqueOpts{ByArgs: true, ByState: []rivertype.JobState{
		rivertype.JobStateAvailable, rivertype.JobStatePending, rivertype.JobStateRetryable, rivertype.JobStateRunning, rivertype.JobStateScheduled,
	}}}
}

// AddJobs registers the jobs that tell open pages about notifications whose time has come, and
// that delete old ones.
func AddJobs(cfg *river.Config, db *tenancy.DB, members Members) error {
	for interval, args := range map[time.Duration]allArgs{wakeInterval: {}, 24 * time.Hour: {Cleanup: true}} {
		cfg.PeriodicJobs = append(cfg.PeriodicJobs, river.NewPeriodicJob(river.PeriodicInterval(interval),
			func() (river.JobArgs, *river.InsertOpts) { return args, nil },
			&river.PeriodicJobOpts{RunOnStart: true}))
	}
	return errors.Join(
		river.AddWorkerSafely(cfg.Workers, &allWorker{db: db, members: members}),
		river.AddWorkerSafely(cfg.Workers, &upkeepWorker{db: db}),
	)
}

type allWorker struct {
	river.WorkerDefaults[allArgs]
	db      *tenancy.DB
	members Members
}

func (w *allWorker) Work(ctx context.Context, job *river.Job[allArgs]) error {
	return w.db.InGlobal(ctx, func(tx pgx.Tx) error {
		ids, err := w.members.IDs(ctx, tx)
		if err != nil || len(ids) == 0 {
			return err
		}
		params := make([]river.InsertManyParams, len(ids))
		for n, id := range ids {
			params[n].Args = upkeepArgs{WorkspaceID: id, Cleanup: job.Args.Cleanup}
		}
		_, err = river.ClientFromContext[pgx.Tx](ctx).InsertManyTx(ctx, tx, params)
		return err
	})
}

type upkeepWorker struct {
	river.WorkerDefaults[upkeepArgs]
	db *tenancy.DB
}

func (w *upkeepWorker) Work(ctx context.Context, job *river.Job[upkeepArgs]) error {
	workspaceID := job.Args.WorkspaceID
	return w.db.InWorkspace(ctx, workspaceID, func(tx pgx.Tx) error {
		q := store.New(tx)
		if job.Args.Cleanup {
			return q.DeleteOldNotifications(ctx, store.DeleteOldNotificationsParams{WorkspaceID: workspaceID, Retention: retention})
		}
		people, err := q.WakeSnoozed(ctx, workspaceID)
		if err != nil {
			return err
		}
		return event.AnnounceInboxChanged(ctx, tx, workspaceID, people...)
	})
}
