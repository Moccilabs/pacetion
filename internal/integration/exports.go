package integration

import (
	"bufio"
	"context"
	"crypto/rand"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/riverqueue/river"

	"github.com/Moccilabs/pacetion/internal/integration/store"
	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/event"
	"github.com/Moccilabs/pacetion/internal/platform/export"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/platform/storage"
)

// Files keeps the files with exports.
type Files interface {
	Create(ctx context.Context, name string, write func(w io.Writer) error) (size int64, err error)
	Open(name string) (io.ReadSeekCloser, error)
	Delete(name string) error
	List(folder, prefix string) ([]string, error)
	Temporary(folder string) (storage.TemporaryFile, error)
}

// ProjectItems writes the work items of one project as CSV.
type ProjectItems interface {
	WriteItems(ctx context.Context, tx pgx.Tx, workspaceID, projectID uuid.UUID, withEmails bool, w *export.CSV) error
}

const (
	// ExportQueue is where exports wait. One at a time keeps the server free for people.
	ExportQueue = "exports"
	// exportAttempts is how often an export is begun, also after its process was killed.
	exportAttempts = 5
	// exportTimeout is far more than the largest workspace needs.
	exportTimeout = 2 * time.Hour
	// exportWait is when an export looks again whether another process still holds the files.
	exportWait = 5 * time.Second
	// exportFolder is next to the folder of the files that a backup has: a copy of the
	// database needs no copies of its parts.
	exportFolder = "exports"

	stateExpired   = "expired" // a completed export without a file
	failedDiskFull = "disk_full"
)

var (
	errExportRunning  = httpapi.NewProblem(http.StatusConflict, "export_running", "An export of this workspace is being made already.")
	errExportNotReady = httpapi.NewProblem(http.StatusConflict, "export_not_ready", "This export has no file.")
	errDiskFull       = httpapi.NewProblem(http.StatusInsufficientStorage, failedDiskFull, "The server has no space left. Ask whoever runs it to free some, then try again.")
	errExportExpired  = httpapi.NewProblem(http.StatusGone, "export_expired", "The file of this export is gone, because files are deleted after 7 days. Make a new export.")
)

// Export is a copy of a workspace.
type Export struct {
	store.Export
	RequesterName string
}

func exportExpired(e store.Export) bool {
	return e.State == stateCompleted && (e.File == nil || time.Since(*e.FinishedAt) >= retention)
}

// mayExport returns a 403 for everyone but the owners of the workspace.
func mayExport(actor authz.Actor) error {
	if !authz.Can(actor, authz.WorkspaceExport, authz.Resource{WorkspaceID: actor.WorkspaceID}) {
		return httpapi.Forbidden()
	}
	return nil
}

// requestExport queues an export of the whole workspace.
func (s *Service) requestExport(ctx context.Context, actor authz.Actor) (e Export, err error) {
	id, err := uuid.NewV7()
	if err != nil {
		return e, err
	}
	err = s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		roles, err := s.Workspaces.HoldRoles(ctx, tx, actor.WorkspaceID, actor.UserID)
		if err != nil {
			return err
		}
		role, ok := roles[actor.UserID]
		if !ok {
			return httpapi.NotFound()
		}
		actor.Role = role
		if err := mayExport(actor); err != nil {
			return err
		}
		e.Export, err = store.New(tx).CreateExport(ctx, store.CreateExportParams{ID: id, WorkspaceID: actor.WorkspaceID, RequestedBy: actor.UserID})
		if errors.Is(err, pgx.ErrNoRows) {
			return errExportRunning
		}
		if err != nil {
			return err
		}
		names, err := s.Users.Names(ctx, tx, []uuid.UUID{actor.UserID})
		if err != nil {
			return err
		}
		e.RequesterName = names[actor.UserID]
		if err := s.publishExport(ctx, tx, e.Export, event.ExportStarted); err != nil {
			return err
		}
		_, err = s.jobs.InsertTx(ctx, tx, exportArgs{WorkspaceID: actor.WorkspaceID, ExportID: id}, nil)
		return err
	})
	return e, err
}

func (s *Service) publishExport(ctx context.Context, tx pgx.Tx, e store.Export, t event.Type) error {
	changes := map[string]event.Change{}
	switch t {
	case event.ExportCompleted:
		changes["project_count"], changes["work_item_count"] = event.Change{New: e.ProjectCount}, event.Change{New: e.ItemCount}
	case event.ExportFailed:
		changes["failure"] = event.Change{New: e.Failure}
	}
	published := event.Event{WorkspaceID: e.WorkspaceID, Type: t, SubjectType: "export", SubjectID: e.ID, Changes: changes}
	if e.RequestedBy != nil {
		published.ActorID = *e.RequestedBy
	}
	return s.events.Publish(ctx, tx, published)
}

// listExports returns the newest exports first.
func (s *Service) listExports(ctx context.Context, actor authz.Actor, before uuid.UUID, limit int) (list []Export, more bool, err error) {
	if err := mayExport(actor); err != nil {
		return nil, false, err
	}
	err = s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		rows, err := store.New(tx).ListExports(ctx, store.ListExportsParams{WorkspaceID: actor.WorkspaceID, Before: before, MaxRows: int32(limit + 1)})
		if err != nil {
			return err
		}
		if more = len(rows) > limit; more {
			rows = rows[:limit]
		}
		var people []uuid.UUID
		for _, row := range rows {
			if row.RequestedBy != nil {
				people = append(people, *row.RequestedBy)
			}
		}
		names, err := s.Users.Names(ctx, tx, people)
		if err != nil {
			return err
		}
		for _, row := range rows {
			e := Export{Export: row}
			if row.RequestedBy != nil {
				e.RequesterName = names[*row.RequestedBy]
			}
			list = append(list, e)
		}
		return nil
	})
	return list, more, err
}

// openExport returns the file of an export. The role counts at the moment of the download,
// not at the one of the request.
func (s *Service) openExport(ctx context.Context, actor authz.Actor, id uuid.UUID) (e store.Export, file io.ReadSeekCloser, err error) {
	if err := mayExport(actor); err != nil {
		return e, nil, err
	}
	err = s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		e, err = store.New(tx).GetExport(ctx, store.GetExportParams{WorkspaceID: actor.WorkspaceID, ID: id})
		return orNotFound(err)
	})
	switch {
	case err != nil:
		return e, nil, err
	case e.State != stateCompleted:
		return e, nil, errExportNotReady
	case exportExpired(e):
		return e, nil, errExportExpired
	}
	file, err = s.Files.Open(*e.File)
	if errors.Is(err, fs.ErrNotExist) {
		// After a restore on another server, where the backup did not bring it along.
		return e, nil, errExportExpired
	}
	return e, file, err
}

// exportProject returns a temporary file with the work items of a project. Nothing but the
// returned file knows it, so closing it deletes it. A slow download holds no transaction.
func (s *Service) exportProject(ctx context.Context, actor authz.Actor, project string) (identifier string, file storage.TemporaryFile, err error) {
	defer func() {
		if err != nil && file != nil {
			_ = file.Close()
		}
		if isFull(err) {
			slog.ErrorContext(ctx, "cannot export a project", "error", err)
			err = errDiskFull
		}
	}()
	// A leftover of a crash is a file that no export has, which tendExports deletes.
	if file, err = s.Files.Temporary(exportFolder); err != nil {
		return "", nil, err
	}
	err = s.db.InSnapshot(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		id, err := s.Projects.Find(ctx, tx, actor.WorkspaceID, project)
		if err != nil {
			return err
		}
		if !authz.Can(actor, authz.ProjectView, resource(actor.WorkspaceID, id)) {
			return httpapi.NotFound()
		}
		// This is a 404 for an archived project.
		if _, identifier, err = s.Projects.Names(ctx, tx, actor.WorkspaceID, id); err != nil {
			return err
		}
		buffer := bufio.NewWriter(file)
		w := export.NewCSV(buffer, ',')
		// Guests do not see the email addresses of others.
		withEmails := authz.Can(actor, authz.MemberView, authz.Resource{WorkspaceID: actor.WorkspaceID})
		if err := s.ProjectItems.WriteItems(ctx, tx, actor.WorkspaceID, id, withEmails, w); err != nil {
			return err
		}
		if err := w.Flush(); err != nil {
			return err
		}
		return buffer.Flush()
	})
	return identifier, file, err
}

type exportArgs struct {
	WorkspaceID uuid.UUID `json:"workspace_id"`
	ExportID    uuid.UUID `json:"export_id"`
}

func (exportArgs) Kind() string { return "integration.export" }

// InsertOpts implements river.JobArgsWithInsertOpts.
func (exportArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{MaxAttempts: exportAttempts, Queue: ExportQueue}
}

type exportWorker struct {
	river.WorkerDefaults[exportArgs]
	service func() *Service
}

func (w *exportWorker) Timeout(*river.Job[exportArgs]) time.Duration { return exportTimeout }

func (w *exportWorker) Work(ctx context.Context, job *river.Job[exportArgs]) error {
	s, args := w.service(), job.Args
	attempt, err := s.makeExport(ctx, args)
	why := failedProblem
	switch {
	case err == nil || errors.Is(err, &river.JobSnoozeError{}):
		return err
	case isFull(err):
		why = failedDiskFull // trying again would not help
	case errors.Is(ctx.Err(), context.Canceled): // not the end of its time: the server stops
		return s.pauseExport(ctx, args, attempt)
	case attempt < exportAttempts:
		return err
	}
	slog.ErrorContext(ctx, "export failed", "export_id", args.ExportID, "error", err)
	// ctx may be the reason: it ends with the time for the job.
	stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	return s.failExport(stopCtx, args, why)
}

// pauseExport puts an export back that an orderly shutdown has interrupted. It costs no
// attempt, and goes on after the next start or in another process.
func (s *Service) pauseExport(ctx context.Context, args exportArgs, attempt int32) error {
	if attempt > 0 {
		stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if err := s.db.InWorkspace(stopCtx, args.WorkspaceID, func(tx pgx.Tx) error {
			return store.New(tx).ReturnExportAttempt(stopCtx, store.ReturnExportAttemptParams{WorkspaceID: args.WorkspaceID, ID: args.ExportID})
		}); err != nil {
			slog.ErrorContext(ctx, "cannot return the attempt of an export", "export_id", args.ExportID, "error", err)
		}
	}
	return river.JobSnooze(0)
}

// isFull reports whether there was no space left, for the file or for the database.
func isFull(err error) bool {
	var pgErr *pgconn.PgError
	return storage.IsFull(err) || errors.As(err, &pgErr) && pgErr.Code == "53100"
}

var errTooManyAttempts = errors.New("the export was interrupted too often")

// makeExport writes the file and completes the export. Nobody can download it before that.
// attempt says how often it was begun, or is 0 when it was not.
func (s *Service) makeExport(ctx context.Context, args exportArgs) (attempt int32, err error) {
	err = s.db.InSnapshot(ctx, args.WorkspaceID, func(tx pgx.Tx) error {
		// This transaction holds the files for as long as it lives. When the process is killed,
		// PostgreSQL ends it, and tendExports sees that nobody works on the export any more.
		held, err := store.New(tx).TryHoldExports(ctx, args.WorkspaceID)
		if err != nil {
			return err
		}
		if !held {
			return river.JobSnooze(exportWait)
		}
		// In its own transaction, so that it counts whatever happens next.
		var requester uuid.UUID // empty when their account is gone
		err = s.db.InWorkspace(ctx, args.WorkspaceID, func(tx pgx.Tx) error {
			begun, err := store.New(tx).BeginExport(ctx, store.BeginExportParams{WorkspaceID: args.WorkspaceID, ID: args.ExportID})
			if attempt = begun.Attempts; begun.RequestedBy != nil {
				requester = *begun.RequestedBy
			}
			return err
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil // another job has finished it, or it is gone together with its workspace
		}
		if err != nil {
			return err
		}
		if attempt > exportAttempts {
			return errTooManyAttempts
		}
		projects, err := s.Projects.Everything(ctx, tx, args.WorkspaceID)
		if err != nil {
			return err
		}
		var counts map[string]int
		name := exportFolder + "/" + exportPrefix(args.WorkspaceID) + strings.ToLower(rand.Text()) + ".zip"
		size, err := s.Files.Create(ctx, name, func(w io.Writer) (err error) {
			counts, err = s.Data.Write(ctx, tx, w, args.WorkspaceID, requester, projects, time.Now())
			return err
		})
		if err != nil {
			return err
		}
		return s.completeExport(ctx, store.CompleteExportParams{
			WorkspaceID: args.WorkspaceID, ID: args.ExportID, File: name, Size: size,
			ProjectCount: int32(counts["projects"]), ItemCount: int32(counts["work_items"]),
		})
	})
	return attempt, err
}

// exportPrefix starts the names of all files of a workspace.
func exportPrefix(workspaceID uuid.UUID) string { return workspaceID.String() + "-" }

func (s *Service) completeExport(ctx context.Context, params store.CompleteExportParams) error {
	err := s.db.InWorkspace(ctx, params.WorkspaceID, func(tx pgx.Tx) error {
		e, err := store.New(tx).CompleteExport(ctx, params)
		if err != nil {
			return err
		}
		return s.publishExport(ctx, tx, e, event.ExportCompleted)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return s.Files.Delete(params.File) // the workspace is gone
	}
	return err // tendExports deletes a file that no export has
}

func (s *Service) failExport(ctx context.Context, args exportArgs, why string) error {
	return s.db.InWorkspace(ctx, args.WorkspaceID, func(tx pgx.Tx) error {
		e, err := store.New(tx).FailExport(ctx, store.FailExportParams{WorkspaceID: args.WorkspaceID, ID: args.ExportID, Failure: why})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		return s.publishExport(ctx, tx, e, event.ExportFailed)
	})
}

// tendExports deletes files that are 7 days old or that nobody knows, and lets an export go
// on whose process was killed. It runs at every start of the server, and then every hour.
func (s *Service) tendExports(ctx context.Context, workspaceID uuid.UUID) error {
	return s.db.InWorkspace(ctx, workspaceID, func(tx pgx.Tx) error {
		q := store.New(tx)
		if held, err := q.TryHoldExports(ctx, workspaceID); err != nil || !held {
			return err // somebody is writing a file right now
		}
		stored, err := s.Files.List(exportFolder, exportPrefix(workspaceID))
		if err != nil {
			return err
		}
		there := make(map[string]bool, len(stored))
		for _, name := range stored {
			there[name] = true
		}
		known, err := q.ListExportFiles(ctx, store.ListExportFilesParams{WorkspaceID: workspaceID, Retention: retention})
		if err != nil {
			return err
		}
		for _, e := range known {
			if there[e.File] && !e.Expired {
				delete(there, e.File)
				continue
			}
			if err := q.ForgetExportFile(ctx, store.ForgetExportFileParams{WorkspaceID: workspaceID, ID: e.ID}); err != nil {
				return err
			}
		}
		for name := range there {
			if err := s.Files.Delete(name); err != nil {
				return err
			}
		}
		running, err := q.ListRunningExports(ctx, workspaceID)
		if err != nil {
			return err
		}
		for _, id := range running {
			// Its first job may still wait. Two do no harm: they take turns.
			if _, err := s.jobs.InsertTx(ctx, tx, exportArgs{WorkspaceID: workspaceID, ExportID: id}, nil); err != nil {
				return err
			}
		}
		return nil
	})
}

// deleteStrayExports deletes the files of workspaces that no longer exist. stored is from
// before the workspaces were read, so that a new one does not lose its first export.
func (s *Service) deleteStrayExports(stored []string, workspaces []uuid.UUID) error {
	prefixes := make(map[string]bool, len(workspaces))
	for _, id := range workspaces {
		prefixes[exportFolder+"/"+exportPrefix(id)] = true
	}
	length := len(exportFolder + "/" + exportPrefix(uuid.Nil))
	for _, name := range stored {
		if len(name) >= length && prefixes[name[:length]] {
			continue
		}
		if err := s.Files.Delete(name); err != nil {
			return err
		}
	}
	return nil
}
