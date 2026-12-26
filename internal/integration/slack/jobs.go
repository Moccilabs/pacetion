package slack

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
)

const (
	// Queue has the jobs that look people up. They can wait for Slack for minutes, and must not take
	// the place of others meanwhile, such as those that fill the inboxes.
	Queue = "slack_people"
	// matchTime is enough for a large Slack, which allows about 20 pages of people in a minute.
	matchTime = 15 * time.Minute
	// matchAge is when everyone is looked up again: people join Slack later, or leave it.
	matchAge = 20 * time.Hour
)

type matchArgs struct {
	WorkspaceID  uuid.UUID `json:"workspace_id"`
	ConnectionID uuid.UUID `json:"connection_id"`
}

func (matchArgs) Kind() string { return "slack.match" }

// InsertOpts implements river.JobArgsWithInsertOpts. The daily job starts another one anyway.
func (matchArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: Queue, MaxAttempts: 8}
}

type findArgs struct {
	WorkspaceID uuid.UUID `json:"workspace_id"`
	UserID      uuid.UUID `json:"user_id"`
}

func (findArgs) Kind() string { return "slack.find" }

// InsertOpts implements river.JobArgsWithInsertOpts. The first message looks them up as well.
func (findArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: Queue, MaxAttempts: 8}
}

// upkeepAllArgs queues one upkeepArgs per workspace.
type upkeepAllArgs struct{}

func (upkeepAllArgs) Kind() string { return "slack.upkeep_all" }

type upkeepArgs struct {
	WorkspaceID uuid.UUID `json:"workspace_id"`
}

func (upkeepArgs) Kind() string { return "slack.upkeep" }

// AddJobs registers the jobs. The service needs the client that cfg is for, so it only has to exist
// when the client starts.
func AddJobs(cfg *river.Config, service func() *Service) error {
	cfg.PeriodicJobs = append(cfg.PeriodicJobs, river.NewPeriodicJob(river.PeriodicInterval(24*time.Hour),
		func() (river.JobArgs, *river.InsertOpts) { return upkeepAllArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: true}))
	return errors.Join(
		river.AddWorkerSafely(cfg.Workers, &matchWorker{service: service}),
		river.AddWorkerSafely(cfg.Workers, &findWorker{service: service}),
		river.AddWorkerSafely(cfg.Workers, &upkeepAllWorker{service: service}),
		river.AddWorkerSafely(cfg.Workers, &upkeepWorker{service: service}),
	)
}

type matchWorker struct {
	river.WorkerDefaults[matchArgs]
	service func() *Service
}

func (*matchWorker) Timeout(*river.Job[matchArgs]) time.Duration { return matchTime }

func (w *matchWorker) Work(ctx context.Context, job *river.Job[matchArgs]) error {
	return w.service().match(ctx, job.Args.WorkspaceID, job.Args.ConnectionID)
}

type findWorker struct {
	river.WorkerDefaults[findArgs]
	service func() *Service
}

func (w *findWorker) Work(ctx context.Context, job *river.Job[findArgs]) error {
	err := w.service().findNew(ctx, job.Args.WorkspaceID, job.Args.UserID)
	if pause, ok := after(err); ok {
		return river.JobSnooze(pause)
	}
	return err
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

type upkeepWorker struct {
	river.WorkerDefaults[upkeepArgs]
	service func() *Service
}

// Work looks everyone up again once a day, which also shows whether the token still works. A
// workspace without a connection sends nothing to Slack (INV-3).
func (w *upkeepWorker) Work(ctx context.Context, job *river.Job[upkeepArgs]) error {
	s, workspaceID := w.service(), job.Args.WorkspaceID
	return s.db.InWorkspace(ctx, workspaceID, func(tx pgx.Tx) error {
		o, works, err := s.open(ctx, tx, workspaceID)
		if err != nil || !works {
			return err
		}
		known, err := settingsOf(o.Connection)
		if err != nil || known.MatchedAt != nil && time.Since(*known.MatchedAt) < matchAge {
			return err
		}
		return s.matchLater(ctx, tx, o.Connection)
	})
}
