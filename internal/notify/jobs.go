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

// What the periodic jobs do in each workspace.
const (
	wake    = "wake" // tells open pages about snoozed notifications whose time has come
	remind  = "remind"
	cleanup = "cleanup" // deletes old notifications
)

// allArgs queues one upkeepArgs per workspace (AD-2).
type allArgs struct {
	Task string `json:"task"`
}

func (allArgs) Kind() string { return "notify.upkeep_all" }

type upkeepArgs struct {
	WorkspaceID uuid.UUID `json:"workspace_id"`
	Task        string    `json:"task"`
}

func (upkeepArgs) Kind() string { return "notify.upkeep" }

// InsertOpts implements river.JobArgsWithInsertOpts. One that has not finished yet is enough.
func (upkeepArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{UniqueOpts: river.UniqueOpts{ByArgs: true, ByState: unfinished}}
}

// unfinished are the states of a job that will still run, or runs now.
var unfinished = []rivertype.JobState{
	rivertype.JobStateAvailable, rivertype.JobStatePending, rivertype.JobStateRetryable, rivertype.JobStateRunning, rivertype.JobStateScheduled,
}

// quarterHours starts a job when the clock shows :00, :15, :30 or :45. At one of these it is nine
// o'clock, wherever somebody is.
type quarterHours struct{}

func (quarterHours) Next(now time.Time) time.Time {
	return now.Truncate(15 * time.Minute).Add(15 * time.Minute)
}

// Jobs is what the jobs need. Mailer is nil when the installation sends no email. Slack is asked for
// anything only once the jobs run.
type Jobs struct {
	DB       *tenancy.DB
	Members  Members
	Users    Users
	Projects Projects
	Reader   Reader
	Links    *Links
	Mailer   Mailer
	Slack    Slack
}

// AddJobs registers the jobs that tell open pages about notifications whose time has come, remind
// people of what is due, send emails and direct messages, and delete old notifications.
func AddJobs(cfg *river.Config, j Jobs) error {
	for task, schedule := range map[string]river.PeriodicSchedule{
		wake: river.PeriodicInterval(wakeInterval), remind: quarterHours{}, cleanup: river.PeriodicInterval(24 * time.Hour),
	} {
		cfg.PeriodicJobs = append(cfg.PeriodicJobs, river.NewPeriodicJob(schedule,
			func() (river.JobArgs, *river.InsertOpts) { return allArgs{Task: task}, nil },
			&river.PeriodicJobOpts{RunOnStart: true}))
	}
	return errors.Join(
		river.AddWorkerSafely(cfg.Workers, &allWorker{db: j.DB, members: j.Members}),
		river.AddWorkerSafely(cfg.Workers, &upkeepWorker{db: j.DB, reminders: reminders{
			db: j.DB, teller: teller{j.Members, j.Projects, byEmail{j.Mailer != nil}, bySlack{j.Slack}}, reader: j.Reader,
		}}),
		river.AddWorkerSafely(cfg.Workers, &emailWorker{Jobs: j}),
		river.AddWorkerSafely(cfg.Workers, &slackWorker{Jobs: j}),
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
			params[n].Args = upkeepArgs{WorkspaceID: id, Task: job.Args.Task}
		}
		_, err = river.ClientFromContext[pgx.Tx](ctx).InsertManyTx(ctx, tx, params)
		return err
	})
}

type upkeepWorker struct {
	river.WorkerDefaults[upkeepArgs]
	db        *tenancy.DB
	reminders reminders
}

func (w *upkeepWorker) Work(ctx context.Context, job *river.Job[upkeepArgs]) error {
	workspaceID := job.Args.WorkspaceID
	switch job.Args.Task {
	case remind:
		return w.reminders.send(ctx, workspaceID, time.Now())
	case cleanup:
		return w.db.InWorkspace(ctx, workspaceID, func(tx pgx.Tx) error {
			return store.New(tx).DeleteOldNotifications(ctx, store.DeleteOldNotificationsParams{WorkspaceID: workspaceID, Retention: retention})
		})
	default: // also for jobs of versions that had other names
		return w.db.InWorkspace(ctx, workspaceID, func(tx pgx.Tx) error {
			people, err := store.New(tx).WakeSnoozed(ctx, workspaceID)
			if err != nil {
				return err
			}
			return event.AnnounceInboxChanged(ctx, tx, workspaceID, people...)
		})
	}
}
