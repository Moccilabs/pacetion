// Package integration brings work in from elsewhere, and out again. An import turns the rows
// of a CSV file into work items: the file is uploaded once, its columns are mapped, and
// nothing is created before somebody has seen a preview and confirmed it. An export is a ZIP
// file with everything in a workspace, or a CSV file with the work items of one project.
package integration

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/Moccilabs/pacetion/internal/integration/csvfile"
	"github.com/Moccilabs/pacetion/internal/integration/store"
	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/event"
	"github.com/Moccilabs/pacetion/internal/platform/export"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/platform/tenancy"
)

// Workspaces is what this module needs to know about workspaces and their members.
type Workspaces interface {
	// HoldRoles returns the roles of the users, without those who are not in the workspace.
	// The roles stay as they are until the transaction ends. The error is a 404 when the
	// workspace is gone.
	HoldRoles(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, userIDs ...uuid.UUID) (map[uuid.UUID]authz.Role, error)
	// IDs returns all workspaces of the installation.
	IDs(ctx context.Context, tx pgx.Tx) ([]uuid.UUID, error)
}

// Users is what this module needs to know about accounts.
type Users interface {
	Names(ctx context.Context, tx pgx.Tx, ids []uuid.UUID) (map[uuid.UUID]string, error)
}

// Projects is what this module needs to know about projects. project.Directory explains the
// methods. The errors are 404s when there is no such project.
type Projects interface {
	Find(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, ref string) (uuid.UUID, error)
	Names(ctx context.Context, tx pgx.Tx, workspaceID, projectID uuid.UUID) (name, identifier string, err error)
	Hold(ctx context.Context, tx pgx.Tx, workspaceID, projectID uuid.UUID) (identifier string, err error)
	HoldAlone(ctx context.Context, tx pgx.Tx, workspaceID, projectID uuid.UUID) (identifier string, err error)
	WithAccess(ctx context.Context, tx pgx.Tx, actor authz.Actor) (authz.Actor, error)
	Statuses(ctx context.Context, tx pgx.Tx, workspaceID, projectID uuid.UUID) (ids []uuid.UUID, first uuid.UUID, err error)
	StatusNames(ctx context.Context, tx pgx.Tx, workspaceID, projectID uuid.UUID) (map[uuid.UUID]string, error)
	LabelsByName(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, names []string) (ids map[string][]uuid.UUID, groups map[uuid.UUID]string, err error)
	Everything(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID) ([]export.Project, error)
}

// Cycles is what this module needs to know about cycles.
type Cycles interface {
	// OpenCycles returns the cycles that work items can come into, the first one first.
	OpenCycles(ctx context.Context, tx pgx.Tx, workspaceID, projectID uuid.UUID) (ids []uuid.UUID, names []string, err error)
}

// Labels creates the labels that a file brings along.
type Labels interface {
	AddLabels(ctx context.Context, tx pgx.Tx, actor authz.Actor, importID uuid.UUID, names []string) (created int, err error)
}

// People finds everyone who sees a project.
type People interface {
	PeopleOf(ctx context.Context, tx pgx.Tx, workspaceID, projectID uuid.UUID) (names, emails map[uuid.UUID]string, err error)
}

// Items creates work items at the end of a project, inside the transaction of the caller.
type Items interface {
	Import(ctx context.Context, tx pgx.Tx, actor authz.Actor, projectID, importID uuid.UUID, items []Item) error
}

// Modules are the other parts of Pacetion that imports and exports work with.
type Modules struct {
	Workspaces   Workspaces
	Users        Users
	Projects     Projects
	Cycles       Cycles
	Labels       Labels
	People       People
	Items        Items
	ProjectItems ProjectItems
	Files        Files
	// Data is everything that an export of a workspace has.
	Data *export.Registry
}

// Service imports and exports files.
type Service struct {
	db     *tenancy.DB
	jobs   *river.Client[pgx.Tx]
	events *event.Publisher
	Modules
}

// New returns the service. jobs must know the jobs from AddJobs.
func New(db *tenancy.DB, jobs *river.Client[pgx.Tx], modules Modules) *Service {
	return &Service{db: db, jobs: jobs, events: event.NewPublisher(jobs), Modules: modules}
}

// The states of an import.
const (
	stateDraft     = "draft"
	stateRunning   = "running"
	stateCompleted = "completed"
	stateFailed    = "failed"
)

// retention is how long the rows of a file are kept after the import, or in a draft that
// nobody touches.
const retention = 7 * 24 * time.Hour

const (
	// insertedRows is how many rows one statement stores.
	insertedRows = 1000
	// previewRows is how many work items the preview shows.
	previewRows = 5
	// shownNames limits lists of names that only inform.
	shownNames = 100
)

var (
	errVersion = httpapi.NewProblem(http.StatusConflict, "version_conflict",
		"Someone else changed this import in the meantime. Load the latest version and try again.")
	errStarted = httpapi.NewProblem(http.StatusConflict, "import_started", "This import has started already. It can no longer change.")
	errChanged = httpapi.NewProblem(http.StatusConflict, "import_project_changed",
		"The project has changed since the preview. Check the mapping again.")
	errIncomplete = httpapi.NewProblem(http.StatusConflict, "import_mapping_incomplete", "Some columns or values still need a decision.")
	errNothing    = httpapi.NewProblem(http.StatusConflict, "import_nothing_to_create", "No row of this file can become a work item.")
	errRowsGone   = httpapi.NewProblem(http.StatusGone, "import_rows_deleted", "The rows of this import were deleted 7 days after it ended.")
	errNotDone    = httpapi.NewProblem(http.StatusConflict, "import_not_finished", "This import has not finished yet.")
)

// Import is an import as someone who may manage its project sees it.
type Import struct {
	store.Import
	mapping                        mapping
	ProjectName, ProjectIdentifier string
	StarterName                    string
	// These are only set for a draft.
	rows   []row
	around *surroundings
	review *review
}

func resource(workspaceID, projectID uuid.UUID) authz.Resource {
	return authz.Resource{WorkspaceID: workspaceID, ProjectID: projectID}
}

// orNotFound turns the error for a missing row into a 404.
func orNotFound(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return httpapi.NotFound()
	}
	return err
}

func isNotFound(err error) bool {
	var problem *httpapi.Problem
	return errors.As(err, &problem) && problem.Status == http.StatusNotFound
}

// hold reads the role and the projects of the actor again, because they may have changed. They
// and the project stay as they are until the transaction ends. The error is a 404 when the
// actor does not see the project.
func (s *Service) hold(ctx context.Context, tx pgx.Tx, actor authz.Actor, projectID uuid.UUID) (authz.Actor, error) {
	roles, err := s.Workspaces.HoldRoles(ctx, tx, actor.WorkspaceID, actor.UserID)
	if err != nil {
		return actor, err
	}
	role, ok := roles[actor.UserID]
	if !ok {
		return actor, httpapi.NotFound()
	}
	actor.Role = role
	if _, err := s.Projects.Hold(ctx, tx, actor.WorkspaceID, projectID); err != nil {
		return actor, err
	}
	if actor, err = s.Projects.WithAccess(ctx, tx, actor); err != nil {
		return actor, err
	}
	if !authz.Can(actor, authz.ProjectView, resource(actor.WorkspaceID, projectID)) {
		return actor, httpapi.NotFound()
	}
	return actor, nil
}

// upload stores the rows of a file as a draft and suggests a mapping.
func (s *Service) upload(ctx context.Context, actor authz.Actor, project, fileName string, data []byte) (created Import, err error) {
	// Before the file is read, so that nobody else learns what is wrong with it.
	if err := s.mayImport(ctx, actor, project); err != nil {
		return created, err
	}
	file, err := csvfile.Read(data)
	var refused *csvfile.Error
	if errors.As(err, &refused) {
		return created, httpapi.NewProblem(http.StatusUnprocessableEntity, refused.Code, refused.Message)
	}
	if err != nil {
		return created, err
	}
	id, err := uuid.NewV7()
	if err != nil {
		return created, err
	}
	encoded, err := json.Marshal(mapping{Fields: suggest(file.Columns)})
	if err != nil {
		return created, err
	}
	if fileName = oneLine(fileName); fileName == "" {
		fileName = "import.csv"
	}
	err = s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		projectID, err := s.Projects.Find(ctx, tx, actor.WorkspaceID, project)
		if err != nil {
			return err
		}
		if actor, err = s.hold(ctx, tx, actor, projectID); err != nil {
			return err
		}
		if !authz.Can(actor, authz.ProjectManage, resource(actor.WorkspaceID, projectID)) {
			return httpapi.Forbidden()
		}
		q := store.New(tx)
		stored, err := q.CreateImport(ctx, store.CreateImportParams{
			ID: id, WorkspaceID: actor.WorkspaceID, ProjectID: projectID, FileName: fileName, Delimiter: string(file.Delimiter),
			Columns: file.Columns, RowCount: int32(len(file.Rows)), Mapping: encoded, CreatedBy: &actor.UserID,
		})
		if err != nil {
			return err
		}
		for rows := range slices.Chunk(file.Rows, insertedRows) {
			params := store.AddRowsParams{WorkspaceID: actor.WorkspaceID, ImportID: id}
			for _, r := range rows {
				cells, err := json.Marshal(r.Cells)
				if err != nil {
					return err
				}
				params.Numbers, params.Cells = append(params.Numbers, int32(r.Number)), append(params.Cells, cells)
			}
			if err := q.AddRows(ctx, params); err != nil {
				return err
			}
		}
		created, err = s.view(ctx, tx, stored)
		return err
	})
	return created, err
}

func (s *Service) mayImport(ctx context.Context, actor authz.Actor, project string) error {
	return s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		id, err := s.Projects.Find(ctx, tx, actor.WorkspaceID, project)
		if err != nil {
			return err
		}
		if !authz.Can(actor, authz.ProjectView, resource(actor.WorkspaceID, id)) {
			return httpapi.NotFound()
		}
		if !authz.Can(actor, authz.ProjectManage, resource(actor.WorkspaceID, id)) {
			return httpapi.Forbidden()
		}
		return nil
	})
}

// find returns an import that the actor may see. One that does not exist, one of an archived
// project and one that is hidden from the actor give the same answer (INV-1).
func (s *Service) find(ctx context.Context, tx pgx.Tx, actor authz.Actor, id uuid.UUID) (store.Import, error) {
	found, err := store.New(tx).GetImport(ctx, store.GetImportParams{WorkspaceID: actor.WorkspaceID, ID: id})
	if err != nil {
		return found, orNotFound(err)
	}
	if !authz.Can(actor, authz.ProjectManage, resource(actor.WorkspaceID, found.ProjectID)) {
		return found, httpapi.NotFound()
	}
	return found, nil
}

// view adds what is stored elsewhere, and for a draft what the mapping leads to.
func (s *Service) view(ctx context.Context, tx pgx.Tx, stored store.Import) (Import, error) {
	i := Import{Import: stored}
	if err := json.Unmarshal(stored.Mapping, &i.mapping); err != nil {
		return i, err
	}
	var err error
	if i.ProjectName, i.ProjectIdentifier, err = s.Projects.Names(ctx, tx, stored.WorkspaceID, stored.ProjectID); err != nil {
		return i, err
	}
	if stored.StartedBy != nil {
		names, err := s.Users.Names(ctx, tx, []uuid.UUID{*stored.StartedBy})
		if err != nil {
			return i, err
		}
		i.StarterName = names[*stored.StartedBy]
	}
	if stored.State != stateDraft {
		return i, nil
	}
	rows, err := store.New(tx).ListRows(ctx, store.ListRowsParams{WorkspaceID: stored.WorkspaceID, ImportID: stored.ID})
	if err != nil {
		return i, err
	}
	for _, r := range rows {
		decoded, err := decode(r.Number, r.Cells)
		if err != nil {
			return i, err
		}
		i.rows = append(i.rows, decoded)
	}
	if i.around, err = s.look(ctx, tx, stored.WorkspaceID, stored.ProjectID, i.mapping.labelNames(i.rows)); err != nil {
		return i, err
	}
	reviewed := i.mapping.review(i.around, i.rows)
	i.review = &reviewed
	return i, nil
}

func decode(number int32, cells []byte) (row, error) {
	r := row{Number: number}
	return r, json.Unmarshal(cells, &r.Cells)
}

// look returns what the import needs to know about the project.
func (s *Service) look(ctx context.Context, tx pgx.Tx, workspaceID, projectID uuid.UUID, labels []string) (*surroundings, error) {
	p := &surroundings{types: map[uuid.UUID]bool{}, cycles: map[uuid.UUID]string{}, cycleNamed: map[string]uuid.UUID{}}
	cycles, called, err := s.Cycles.OpenCycles(ctx, tx, workspaceID, projectID)
	if err != nil {
		return nil, err
	}
	for n, id := range cycles {
		p.cycles[id] = called[n]
		if _, taken := p.cycleNamed[key(called[n])]; !taken {
			p.cycleNamed[key(called[n])] = id
		}
	}
	if p.statuses, err = s.Projects.StatusNames(ctx, tx, workspaceID, projectID); err != nil {
		return nil, err
	}
	if _, p.initial, err = s.Projects.Statuses(ctx, tx, workspaceID, projectID); err != nil {
		return nil, err
	}
	if p.names, p.emails, err = s.People.PeopleOf(ctx, tx, workspaceID, projectID); err != nil {
		return nil, err
	}
	p.index()
	return p, s.lookAtLabels(ctx, tx, workspaceID, p, labels)
}

func (s *Service) lookAtLabels(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, p *surroundings, names []string) error {
	p.labels = map[string][]uuid.UUID{}
	if len(names) == 0 {
		return nil
	}
	ids, groups, err := s.Projects.LabelsByName(ctx, tx, workspaceID, names)
	for name, found := range ids {
		p.labels[strings.ToLower(name)] = found
	}
	for id, group := range groups {
		p.types[id] = group == "type"
	}
	return err
}

func (s *Service) get(ctx context.Context, actor authz.Actor, id uuid.UUID) (found Import, err error) {
	err = s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		stored, err := s.find(ctx, tx, actor, id)
		if err != nil {
			return err
		}
		found, err = s.view(ctx, tx, stored)
		return err
	})
	return found, err
}

// change runs fn with an import that the actor may manage. Changes to one import take turns.
// All locks are taken in the same order everywhere: the workspace, the project, the import.
func (s *Service) change(ctx context.Context, actor authz.Actor, id uuid.UUID, fn func(tx pgx.Tx, actor authz.Actor, i store.Import) error) error {
	return s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		found, err := s.find(ctx, tx, actor, id)
		if err != nil {
			return err
		}
		if actor, err = s.hold(ctx, tx, actor, found.ProjectID); err != nil {
			return err
		}
		if _, err := s.find(ctx, tx, actor, id); err != nil {
			return err
		}
		locked, err := store.New(tx).LockImport(ctx, store.LockImportParams{WorkspaceID: actor.WorkspaceID, ID: id})
		if err != nil {
			return orNotFound(err)
		}
		return fn(tx, actor, locked)
	})
}

// setMapping replaces the mapping of a draft, except for decisions about people that m does
// not mention: the actor may not have seen them all. version is the one the actor has seen.
func (s *Service) setMapping(ctx context.Context, actor authz.Actor, id uuid.UUID, version int32, m mapping) (changed Import, err error) {
	err = s.change(ctx, actor, id, func(tx pgx.Tx, _ authz.Actor, i store.Import) error {
		if i.State != stateDraft {
			return errStarted
		}
		if i.Version != version {
			return errVersion
		}
		if err := m.check(len(i.Columns)); err != nil {
			return err
		}
		around, err := s.look(ctx, tx, i.WorkspaceID, i.ProjectID, nil)
		if err != nil {
			return err
		}
		var before mapping
		if err := json.Unmarshal(i.Mapping, &before); err != nil {
			return err
		}
		for name, id := range before.People {
			if _, mentioned := m.People[name]; !mentioned {
				m.People[name] = id
			}
		}
		m.prune(around)
		encoded, err := json.Marshal(m)
		if err != nil {
			return err
		}
		if i, err = store.New(tx).SetMapping(ctx, store.SetMappingParams{WorkspaceID: i.WorkspaceID, ID: id, Mapping: encoded}); err != nil {
			return err
		}
		changed, err = s.view(ctx, tx, i)
		return err
	})
	return changed, err
}

// outcome is what a draft would create.
type outcome struct {
	Import
	basis     string
	items     []Item // the first ones
	itemRows  []row
	created   int
	newLabels []string
	kept      []*counted // names that stay texts
	noCycles  []*counted // names of cycles that the project does not have
	leftOut   []leftOut
}

type leftOut struct {
	number   int32
	problems []problem
}

// foresee reads all rows of a draft with the mapping. It creates nothing.
func (i *Import) foresee() (o outcome, err error) {
	o.Import = *i
	if o.basis, err = i.review.basis(i.around); err != nil {
		return o, err
	}
	labels := map[string]bool{}
	var kept, noCycles []string
	for _, r := range i.rows {
		item, problems := i.review.settled.read(i.around, r.Cells)
		if len(problems) > 0 {
			o.leftOut = append(o.leftOut, leftOut{r.Number, problems})
			continue
		}
		if o.created++; len(o.items) < previewRows {
			o.items, o.itemRows = append(o.items, item), append(o.itemRows, r)
		}
		for _, name := range item.labels {
			if _, exists := i.around.labels[strings.ToLower(name)]; !exists && !labels[strings.ToLower(name)] {
				labels[strings.ToLower(name)] = true
				o.newLabels = append(o.newLabels, name)
			}
		}
		if item.AssigneeText != "" {
			kept = append(kept, item.AssigneeText)
		}
		if item.unknownCycle != "" {
			noCycles = append(noCycles, item.unknownCycle)
		}
	}
	o.kept, o.noCycles = count(kept), count(noCycles)
	return o, nil
}

// preview returns what would happen to a draft.
func (s *Service) preview(ctx context.Context, actor authz.Actor, id uuid.UUID) (outcome, error) {
	found, err := s.get(ctx, actor, id)
	switch {
	case err != nil:
		return outcome{}, err
	case found.State != stateDraft:
		return outcome{}, errStarted
	case len(found.review.missing) > 0:
		return outcome{}, errIncomplete
	}
	return found.foresee()
}

// start confirms a draft. basis is the one of the preview that the actor has seen. Doing it
// twice starts one import.
func (s *Service) start(ctx context.Context, actor authz.Actor, id uuid.UUID, version int32, basis string) (started Import, err error) {
	err = s.change(ctx, actor, id, func(tx pgx.Tx, actor authz.Actor, i store.Import) error {
		if i.State != stateDraft {
			started, err = s.view(ctx, tx, i)
			return err
		}
		if i.Version != version {
			return errVersion
		}
		draft, err := s.view(ctx, tx, i)
		if err != nil {
			return err
		}
		plan, err := draft.foresee()
		switch {
		case err != nil:
			return err
		case plan.basis != basis:
			return errChanged
		case len(draft.review.missing) > 0:
			return errIncomplete
		case plan.created == 0:
			return errNothing
		}
		settled, err := json.Marshal(draft.review.settled)
		if err != nil {
			return err
		}
		if i, err = store.New(tx).StartImport(ctx, store.StartImportParams{WorkspaceID: i.WorkspaceID, ID: id, Mapping: settled, StartedBy: actor.UserID}); err != nil {
			return err
		}
		if err := s.publish(ctx, tx, i, event.ImportStarted); err != nil {
			return err
		}
		if _, err := s.jobs.InsertTx(ctx, tx, batchArgs{WorkspaceID: i.WorkspaceID, ImportID: id}, nil); err != nil {
			return err
		}
		started, err = s.view(ctx, tx, i)
		return err
	})
	return started, err
}

func (s *Service) publish(ctx context.Context, tx pgx.Tx, i store.Import, t event.Type) error {
	changes := map[string]event.Change{"file_name": {New: i.FileName}, "row_count": {New: i.RowCount}}
	if t != event.ImportStarted {
		changes["created_count"], changes["left_out_count"] = event.Change{New: i.CreatedCount}, event.Change{New: i.LeftOutCount}
	}
	e := event.Event{WorkspaceID: i.WorkspaceID, ProjectID: i.ProjectID, Type: t, SubjectType: "import", SubjectID: i.ID, Changes: changes}
	if i.StartedBy != nil {
		e.ActorID = *i.StartedBy
	}
	return s.events.Publish(ctx, tx, e)
}

// download returns the rows that were left out, with the reasons in a column after the others.
func (s *Service) download(ctx context.Context, actor authz.Actor, id uuid.UUID) (name string, file []byte, err error) {
	err = s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		i, err := s.find(ctx, tx, actor, id)
		if err != nil {
			return err
		}
		// An archived project hides its imports too.
		if _, _, err := s.Projects.Names(ctx, tx, i.WorkspaceID, i.ProjectID); err != nil {
			return err
		}
		if i.FinishedAt == nil {
			return errNotDone
		}
		if !hasRows(i) {
			return errRowsGone
		}
		rows, err := store.New(tx).ListLeftOutRows(ctx, store.ListLeftOutRowsParams{WorkspaceID: i.WorkspaceID, ImportID: id})
		if err != nil {
			return err
		}
		lines := [][]string{append(slices.Clone(i.Columns), reasonColumn(i.Columns))}
		for _, r := range rows {
			decoded, err := decode(r.Number, r.Cells)
			if err != nil {
				return err
			}
			var problems []problem
			if err := json.Unmarshal(r.Problems, &problems); err != nil {
				return err
			}
			// Values without a column stay after the reason, so that they are not lost.
			line := append(slices.Clone(decoded.Cells[:len(i.Columns)]), reasons(problems))
			lines = append(lines, append(line, decoded.Cells[len(i.Columns):]...))
		}
		name = strings.TrimSuffix(i.FileName, ".csv") + "-left-out.csv"
		file, err = csvfile.Write([]rune(i.Delimiter)[0], lines)
		return err
	})
	return name, file, err
}

// hasRows reports whether the rows are still there. A daily job deletes them some time after this.
func hasRows(i store.Import) bool {
	return i.FinishedAt != nil && time.Since(*i.FinishedAt) < retention
}

// reasonColumn returns a name that no column of the file has.
func reasonColumn(columns []string) string {
	name := "Import problem"
	for slices.ContainsFunc(columns, func(c string) bool { return key(c) == key(name) }) {
		name += " (new)"
	}
	return name
}

func reasons(problems []problem) string {
	texts := make([]string, len(problems))
	for n, p := range problems {
		texts[n] = p.Message
	}
	return strings.Join(texts, "; ")
}

// Directory serves other modules, inside their transactions.
type Directory struct{}

// DeleteImports deletes the imports of a project that is deleted for good.
func (Directory) DeleteImports(ctx context.Context, tx pgx.Tx, workspaceID, projectID uuid.UUID) error {
	return store.New(tx).DeleteImportsOf(ctx, store.DeleteImportsOfParams{WorkspaceID: workspaceID, ProjectID: projectID})
}
