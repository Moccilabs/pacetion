package integration

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"

	"github.com/Moccilabs/pacetion/internal/integration/store"
	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/event"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
)

const (
	// batchRows is how many rows one transaction turns into work items. It holds the project
	// for that long, so others who create work items there hardly have to wait.
	batchRows = 100
	// batchAttempts is how often a batch is tried. The last one is some minutes after the first.
	batchAttempts = 5
	// silence is how long an import may do nothing before it gets another batch, in case its
	// job is gone. It is much longer than all attempts together.
	silence = time.Hour
	// Queue is where batches wait. Their own queue keeps them from standing behind the events
	// of thousands of work items, and other jobs from standing behind them.
	Queue = "imports"
	// upkeepInterval is how often old rows and silent imports are looked for.
	upkeepInterval = time.Hour
)

// Why an import failed.
const (
	failedAccess  = "access_lost"
	failedProblem = "internal"
)

// batchArgs is one batch of an import. Every batch queues the next one, so that a restart
// never has to wait for a long job.
type batchArgs struct {
	WorkspaceID uuid.UUID `json:"workspace_id"`
	ImportID    uuid.UUID `json:"import_id"`
}

func (batchArgs) Kind() string { return "integration.import_batch" }

// InsertOpts implements river.JobArgsWithInsertOpts.
func (batchArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{MaxAttempts: batchAttempts, Queue: Queue}
}

// upkeepAllArgs queues one upkeepArgs per workspace.
type upkeepAllArgs struct{}

func (upkeepAllArgs) Kind() string { return "integration.import_upkeep_all" }

type upkeepArgs struct {
	WorkspaceID uuid.UUID `json:"workspace_id"`
}

func (upkeepArgs) Kind() string { return "integration.import_upkeep" }

// AddJobs registers the jobs of imports and exports. The service needs the client that cfg is for, so it
// only has to exist when the client starts.
func AddJobs(cfg *river.Config, service func() *Service) error {
	cfg.PeriodicJobs = append(cfg.PeriodicJobs, river.NewPeriodicJob(river.PeriodicInterval(upkeepInterval),
		func() (river.JobArgs, *river.InsertOpts) { return upkeepAllArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: true}))
	return errors.Join(
		river.AddWorkerSafely(cfg.Workers, &batchWorker{service: service}),
		river.AddWorkerSafely(cfg.Workers, &exportWorker{service: service}),
		river.AddWorkerSafely(cfg.Workers, &upkeepAllWorker{service: service}),
		river.AddWorkerSafely(cfg.Workers, &upkeepWorker{service: service}),
	)
}

type batchWorker struct {
	river.WorkerDefaults[batchArgs]
	service func() *Service
}

func (w *batchWorker) Work(ctx context.Context, job *river.Job[batchArgs]) error {
	s, args := w.service(), job.Args
	err := s.db.InWorkspace(ctx, args.WorkspaceID, func(tx pgx.Tx) error {
		more, err := s.runBatch(ctx, tx, args.WorkspaceID, args.ImportID)
		if err != nil {
			return err
		}
		if more {
			if _, err := s.jobs.InsertTx(ctx, tx, args, nil); err != nil {
				return err
			}
		}
		// Together with the rows: a batch that is done is never done again.
		_, err = river.JobCompleteTx[*riverpgxv5.Driver](ctx, tx, job)
		return err
	})
	if err == nil || job.Attempt < job.MaxAttempts {
		return err
	}
	slog.ErrorContext(ctx, "import failed", "import_id", args.ImportID, "error", err)
	// ctx may be the reason: it ends with the time for the job.
	stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	return errors.Join(err, s.giveUp(stopCtx, args.WorkspaceID, args.ImportID))
}

// runBatch turns the next rows into work items and says whether there are more. Rows,
// work items, labels and events change together or not at all.
func (s *Service) runBatch(ctx context.Context, tx pgx.Tx, workspaceID, id uuid.UUID) (more bool, err error) {
	q := store.New(tx)
	i, err := q.GetImport(ctx, store.GetImportParams{WorkspaceID: workspaceID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil // gone together with its project
	}
	if err != nil {
		return false, err
	}
	// The import acts for whoever started it, and stops when that person may no longer do it.
	actor, err := s.holdStarter(ctx, tx, i)
	if err != nil && !isNotFound(err) {
		return false, err
	}
	lost := err != nil
	if i, err = q.LockImport(ctx, store.LockImportParams{WorkspaceID: workspaceID, ID: id}); err != nil {
		return false, err
	}
	if i.State != stateRunning {
		return false, nil // another worker has finished it
	}
	if lost {
		return false, s.fail(ctx, tx, i, failedAccess)
	}
	var m mapping
	if err := json.Unmarshal(i.Mapping, &m); err != nil {
		return false, err
	}
	waiting, err := q.ListWaitingRows(ctx, store.ListWaitingRowsParams{WorkspaceID: workspaceID, ImportID: id, MaxRows: batchRows})
	if err != nil {
		return false, err
	}
	rows := make([]row, len(waiting))
	for n, r := range waiting {
		if rows[n], err = decode(r.Number, r.Cells); err != nil {
			return false, err
		}
	}
	if i, err = s.importRows(ctx, tx, actor, i, &m, rows); err != nil {
		return false, err
	}
	if i.CreatedCount+i.LeftOutCount < i.RowCount {
		return true, nil
	}
	return false, s.finish(ctx, tx, i, stateCompleted, nil)
}

// holdStarter returns whoever started the import with the permissions that they have now, and
// keeps the project for this transaction. The error is a 404 when they may no longer import.
func (s *Service) holdStarter(ctx context.Context, tx pgx.Tx, i store.Import) (authz.Actor, error) {
	actor := authz.Actor{WorkspaceID: i.WorkspaceID}
	if i.StartedBy == nil {
		return actor, httpapi.NotFound()
	}
	actor.UserID = *i.StartedBy
	roles, err := s.Workspaces.HoldRoles(ctx, tx, i.WorkspaceID, actor.UserID)
	if err != nil {
		return actor, err
	}
	actor.Role = roles[actor.UserID] // someone who has left has the zero role, which may do nothing
	if _, err := s.Projects.HoldAlone(ctx, tx, i.WorkspaceID, i.ProjectID); err != nil {
		return actor, err
	}
	if actor, err = s.Projects.WithAccess(ctx, tx, actor); err != nil {
		return actor, err
	}
	if !authz.Can(actor, authz.ProjectManage, resource(i.WorkspaceID, i.ProjectID)) {
		return actor, httpapi.NotFound()
	}
	return actor, nil
}

func (s *Service) importRows(ctx context.Context, tx pgx.Tx, actor authz.Actor, i store.Import, m *mapping, rows []row) (store.Import, error) {
	names := m.labelNames(rows)
	around, err := s.look(ctx, tx, i.WorkspaceID, i.ProjectID, names)
	if err != nil {
		return i, err
	}
	var items []Item
	created := store.MarkCreatedParams{WorkspaceID: i.WorkspaceID, ImportID: i.ID}
	leftOut := store.MarkLeftOutParams{WorkspaceID: i.WorkspaceID, ImportID: i.ID}
	missing := map[string]string{}
	for _, r := range rows {
		item, problems := m.read(around, r.Cells)
		if len(problems) > 0 {
			encoded, err := json.Marshal(problems)
			if err != nil {
				return i, err
			}
			leftOut.Numbers, leftOut.Problems = append(leftOut.Numbers, r.Number), append(leftOut.Problems, encoded)
			continue
		}
		for _, name := range item.labels {
			if _, exists := around.labels[strings.ToLower(name)]; !exists && missing[strings.ToLower(name)] == "" {
				missing[strings.ToLower(name)] = name
			}
		}
		items = append(items, item)
		created.Numbers, created.KeptNames = append(created.Numbers, r.Number), append(created.KeptNames, item.AssigneeText)
	}
	progress := store.AddProgressParams{WorkspaceID: i.WorkspaceID, ID: i.ID, Created: int32(len(items)), LeftOut: int32(len(leftOut.Numbers))}
	if len(missing) > 0 {
		add := make([]string, 0, len(missing))
		for _, name := range missing {
			add = append(add, name)
		}
		count, err := s.Labels.AddLabels(ctx, tx, actor, i.ID, add)
		if err != nil {
			return i, err
		}
		progress.Labels = int32(count)
		if err := s.lookAtLabels(ctx, tx, i.WorkspaceID, around, names); err != nil {
			return i, err
		}
	}
	for n, item := range items {
		items[n].LabelIDs = around.labelIDs(item.labels)
	}
	if err := s.Items.Import(ctx, tx, actor, i.ProjectID, i.ID, items); err != nil {
		return i, err
	}
	q := store.New(tx)
	if len(items) > 0 {
		if err := q.MarkCreated(ctx, created); err != nil {
			return i, err
		}
	}
	if len(leftOut.Numbers) > 0 {
		if err := q.MarkLeftOut(ctx, leftOut); err != nil {
			return i, err
		}
	}
	return q.AddProgress(ctx, progress)
}

// finish ends an import. All its rows are accounted for.
func (s *Service) finish(ctx context.Context, tx pgx.Tx, i store.Import, state string, failure *string) error {
	i, err := store.New(tx).FinishImport(ctx, store.FinishImportParams{WorkspaceID: i.WorkspaceID, ID: i.ID, State: state, Failure: failure})
	if err != nil {
		return err
	}
	t := event.ImportCompleted
	if state == stateFailed {
		t = event.ImportFailed
	}
	return s.publish(ctx, tx, i, t)
}

// fail ends an import early. What it has created stays, and the other rows are left out, so
// that they can be downloaded and imported again.
func (s *Service) fail(ctx context.Context, tx pgx.Tx, i store.Import, why string) error {
	problems, err := json.Marshal([]problem{{Message: "The import stopped before this row"}})
	if err != nil {
		return err
	}
	q := store.New(tx)
	rest, err := q.LeaveOutTheRest(ctx, store.LeaveOutTheRestParams{WorkspaceID: i.WorkspaceID, ImportID: i.ID, Problems: problems})
	if err != nil {
		return err
	}
	if i, err = q.AddProgress(ctx, store.AddProgressParams{WorkspaceID: i.WorkspaceID, ID: i.ID, LeftOut: int32(rest)}); err != nil {
		return err
	}
	return s.finish(ctx, tx, i, stateFailed, &why)
}

// giveUp ends an import that cannot go on.
func (s *Service) giveUp(ctx context.Context, workspaceID, id uuid.UUID) error {
	return s.db.InWorkspace(ctx, workspaceID, func(tx pgx.Tx) error {
		i, err := store.New(tx).LockImport(ctx, store.LockImportParams{WorkspaceID: workspaceID, ID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil || i.State != stateRunning {
			return err
		}
		return s.fail(ctx, tx, i, failedProblem)
	})
}

type upkeepAllWorker struct {
	river.WorkerDefaults[upkeepAllArgs]
	service func() *Service
}

func (w *upkeepAllWorker) Work(ctx context.Context, _ *river.Job[upkeepAllArgs]) error {
	s := w.service()
	stored, err := s.Files.List(exportFolder, "")
	if err != nil {
		slog.ErrorContext(ctx, "cannot look for old exports", "error", err)
	}
	return s.db.InGlobal(ctx, func(tx pgx.Tx) error {
		ids, err := s.Workspaces.IDs(ctx, tx)
		if err != nil {
			return err
		}
		if err := s.deleteStrayExports(stored, ids); err != nil {
			slog.ErrorContext(ctx, "cannot delete old exports", "error", err)
		}
		if len(ids) == 0 {
			return nil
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

// Work deletes what is no longer needed, and lets silent imports and exports go on.
func (w *upkeepWorker) Work(ctx context.Context, job *river.Job[upkeepArgs]) error {
	s, workspaceID := w.service(), job.Args.WorkspaceID
	return errors.Join(s.tendImports(ctx, workspaceID), s.tendExports(ctx, workspaceID))
}

func (s *Service) tendImports(ctx context.Context, workspaceID uuid.UUID) error {
	return s.db.InWorkspace(ctx, workspaceID, func(tx pgx.Tx) error {
		q := store.New(tx)
		if err := q.DeleteOldDrafts(ctx, store.DeleteOldDraftsParams{WorkspaceID: workspaceID, Retention: retention}); err != nil {
			return err
		}
		if err := q.DeleteOldRows(ctx, store.DeleteOldRowsParams{WorkspaceID: workspaceID, Retention: retention}); err != nil {
			return err
		}
		stalled, err := q.ListStalledImports(ctx, store.ListStalledImportsParams{WorkspaceID: workspaceID, Silence: silence})
		if err != nil {
			return err
		}
		for _, id := range stalled {
			// After a long stop of the server, its job may still be there. Two do no harm: they
			// take turns, and only take rows that wait.
			if _, err := s.jobs.InsertTx(ctx, tx, batchArgs{WorkspaceID: workspaceID, ImportID: id}, nil); err != nil {
				return err
			}
		}
		return nil
	})
}
