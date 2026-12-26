// Package planning owns cycles, the fixed periods of work in a project, and saved views of its work
// items. Which work items belong to a cycle is written by the module workitem.
package planning

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/riverqueue/river"

	"github.com/Moccilabs/pacetion/internal/planning/store"
	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/event"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/platform/tenancy"
)

// Workspaces is what this module needs to know about the workspace.
type Workspaces interface {
	// HoldRoles returns the roles of the users, without those who are not in the workspace.
	// The roles stay as they are until the transaction ends. The error is a 404 when the
	// workspace is gone.
	HoldRoles(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, userIDs ...uuid.UUID) (map[uuid.UUID]authz.Role, error)
	// Today returns the day that it is in the timezone of the workspace, as the start of that
	// day in UTC.
	Today(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID) (time.Time, error)
}

// Users is what this module needs to know about accounts.
type Users interface {
	Names(ctx context.Context, tx pgx.Tx, ids []uuid.UUID) (map[uuid.UUID]string, error)
}

// Projects is what this module needs to know about projects. project.Directory explains the
// methods. The errors are 404s when there is no such project.
type Projects interface {
	Find(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, ref string) (uuid.UUID, error)
	Identifier(ctx context.Context, tx pgx.Tx, workspaceID, projectID uuid.UUID) (string, error)
	Hold(ctx context.Context, tx pgx.Tx, workspaceID, projectID uuid.UUID) (identifier string, err error)
	HoldAlone(ctx context.Context, tx pgx.Tx, workspaceID, projectID uuid.UUID) (identifier string, err error)
	WithAccess(ctx context.Context, tx pgx.Tx, actor authz.Actor) (authz.Actor, error)
}

// Items is what this module needs to know about work items.
type Items interface {
	// ClearCycle takes all work items out of a cycle, also archived ones. It runs inside the
	// transaction of the caller, which holds the project alone.
	ClearCycle(ctx context.Context, tx pgx.Tx, actor authz.Actor, projectID, cycleID uuid.UUID, name string) error
	// MoveUnfinished puts everything that is not completed into another cycle, or out of any if to is
	// nil, and says how many work items these were. It runs in the same way.
	MoveUnfinished(ctx context.Context, tx pgx.Tx, actor authz.Actor, projectID, from uuid.UUID, fromName string, to *uuid.UUID, toName string, cause event.Event) (moved int, err error)
}

// Results knows how far cycles are, which is in the tables of several modules.
type Results interface {
	// CycleResult returns the numbers, people and chart of a cycle at this moment, as JSON to keep
	// with it. to is the cycle that takes what is not completed, or nil.
	CycleResult(ctx context.Context, tx pgx.Tx, workspaceID, projectID, cycleID uuid.UUID, to *uuid.UUID, toName string) ([]byte, error)
	// ResultLead returns who led a completed cycle, from what CycleResult returned then. The ID is nil
	// when nobody did.
	ResultLead(cycleID uuid.UUID, result []byte) (id *uuid.UUID, name string, err error)
}

// Service manages cycles and saved views.
type Service struct {
	db         *tenancy.DB
	events     *event.Publisher
	workspaces Workspaces
	users      Users
	projects   Projects
	items      Items
	results    Results
}

// New returns the service.
func New(db *tenancy.DB, jobs *river.Client[pgx.Tx], workspaces Workspaces, users Users, projects Projects, items Items, results Results) *Service {
	return &Service{db: db, events: event.NewPublisher(jobs), workspaces: workspaces, users: users, projects: projects, items: items, results: results}
}

const (
	// subject is what events call a cycle.
	subject = "cycle"
	// maxDays is how long a cycle can be, with its first and its last day.
	maxDays = 366

	checkFields = "Check the highlighted fields."
)

var (
	errName  = &huma.ErrorDetail{Location: "body.name", Message: "enter a name"}
	errOrder = &huma.ErrorDetail{Location: "body.ends_on", Message: "choose the first day or a later one"}
	errLong  = &huma.ErrorDetail{Location: "body.ends_on", Message: fmt.Sprintf("a cycle can have up to %d days", maxDays)}
	errLead  = &huma.ErrorDetail{Location: "body.lead_id", Message: "choose someone who can see this project"}

	errChanged = httpapi.NewProblem(http.StatusConflict, "version_conflict",
		"Someone else changed this cycle in the meantime. Load the latest version and try again.")
	errCompleted = httpapi.NewProblem(http.StatusConflict, "cycle_completed", "This cycle is completed, so it stays as it is.")
)

func errOverlap(other store.Cycle) error {
	return httpapi.NewProblem(http.StatusConflict, "cycle_overlap", fmt.Sprintf("These days overlap with %s, which goes from %s to %s.",
		other.Name, other.StartsOn.Time.Format(dayFormat), other.EndsOn.Time.Format(dayFormat)))
}

// dayFormat is how messages to people write a day.
const dayFormat = "2 Jan 2006"

// Cycle is a cycle as someone who may see it sees it.
type Cycle struct {
	store.Cycle
	State         string
	LeadName      string
	CompleterName string
}

// stateOf returns what a cycle is on a day: it starts by itself, and ends when someone completes it.
func stateOf(row store.Cycle, today time.Time) string {
	switch {
	case row.CompletedAt != nil:
		return "completed"
	case row.StartsOn.Time.After(today):
		return "upcoming"
	}
	return "active"
}

// view adds what is stored elsewhere.
func (s *Service) view(ctx context.Context, tx pgx.Tx, row store.Cycle) (Cycle, error) {
	today, err := s.workspaces.Today(ctx, tx, row.WorkspaceID)
	if err != nil {
		return Cycle{}, err
	}
	c := Cycle{Cycle: row, State: stateOf(row, today)}
	if row.CompletedAt != nil {
		// Whoever led it may have left since then, which empties the column.
		if c.LeadID, c.LeadName, err = s.results.ResultLead(row.ID, row.Result); err != nil {
			return Cycle{}, err
		}
		row.LeadID = nil
	}
	var people []uuid.UUID
	for _, id := range []*uuid.UUID{row.LeadID, row.CompletedBy} {
		if id != nil {
			people = append(people, *id)
		}
	}
	if len(people) == 0 {
		return c, nil
	}
	names, err := s.users.Names(ctx, tx, people)
	if err != nil {
		return Cycle{}, err
	}
	if row.LeadID != nil {
		c.LeadName = names[*row.LeadID]
	}
	if row.CompletedBy != nil {
		c.CompleterName = names[*row.CompletedBy]
	}
	return c, nil
}

// orNotFound turns the error for a missing row into a 404.
func orNotFound(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return httpapi.NotFound()
	}
	return err
}

// get returns one cycle. One that does not exist and one of a project that is hidden from the
// actor give the same answer (INV-1).
func (s *Service) get(ctx context.Context, actor authz.Actor, project string, id uuid.UUID) (found Cycle, err error) {
	err = s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		projectID, err := s.projects.Find(ctx, tx, actor.WorkspaceID, project)
		if err != nil {
			return err
		}
		if !authz.Can(actor, authz.ProjectView, authz.Resource{WorkspaceID: actor.WorkspaceID, ProjectID: projectID}) {
			return httpapi.NotFound()
		}
		// Nobody finds anything in an archived project.
		if _, err := s.projects.Identifier(ctx, tx, actor.WorkspaceID, projectID); err != nil {
			return err
		}
		row, err := store.New(tx).GetCycle(ctx, store.GetCycleParams{WorkspaceID: actor.WorkspaceID, ProjectID: projectID, ID: id})
		if err != nil {
			return orNotFound(err)
		}
		found, err = s.view(ctx, tx, row)
		return err
	})
	return found, err
}

// change is what a command works with.
type change struct {
	tx pgx.Tx
	q  *store.Queries
	// actor has the role that holds until the transaction ends.
	actor     authz.Actor
	projectID uuid.UUID
	// roles of the other people the command is about, without those who are not in the workspace.
	roles map[uuid.UUID]authz.Role
	// body is where the request has the fields of a cycle, for messages about them.
	body string
}

// change runs fn in the transaction of a command about the cycles of a project. Such commands
// take turns, and no work item of the project changes meanwhile.
func (s *Service) change(ctx context.Context, actor authz.Actor, project string, people []uuid.UUID, fn func(c change) error) error {
	return s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		roles, err := s.workspaces.HoldRoles(ctx, tx, actor.WorkspaceID, append(people, actor.UserID)...)
		if err != nil {
			return err
		}
		role, ok := roles[actor.UserID]
		if !ok {
			return httpapi.NotFound()
		}
		actor.Role = role
		projectID, err := s.projects.Find(ctx, tx, actor.WorkspaceID, project)
		if err != nil {
			return err
		}
		if _, err := s.projects.HoldAlone(ctx, tx, actor.WorkspaceID, projectID); err != nil {
			return err
		}
		// Only now, because who sees the project may just have changed.
		if actor, err = s.projects.WithAccess(ctx, tx, actor); err != nil {
			return err
		}
		where := authz.Resource{WorkspaceID: actor.WorkspaceID, ProjectID: projectID}
		if !authz.Can(actor, authz.ProjectView, where) {
			return httpapi.NotFound()
		}
		if !authz.Can(actor, authz.CycleManage, where) {
			return httpapi.Forbidden()
		}
		return fn(change{tx: tx, q: store.New(tx), actor: actor, projectID: projectID, roles: roles, body: "body"})
	})
}

// changeCycle does the same for a command about one cycle. A completed one stays as it is.
func (s *Service) changeCycle(ctx context.Context, actor authz.Actor, project string, id uuid.UUID, people []uuid.UUID, fn func(c change, row store.Cycle) error) error {
	return s.change(ctx, actor, project, people, func(c change) error {
		row, err := c.q.GetCycle(ctx, store.GetCycleParams{WorkspaceID: actor.WorkspaceID, ProjectID: c.projectID, ID: id})
		if err != nil {
			return orNotFound(err)
		}
		if row.CompletedAt != nil {
			return errCompleted
		}
		return fn(c, row)
	})
}

// fields holds the fields of a new cycle, or the ones that change. The others are nil.
type fields struct {
	Name, Description *string
	StartsOn, EndsOn  *httpapi.Date
	Lead              httpapi.Optional[uuid.UUID]
}

// people returns the new lead, if there is one.
func (in *fields) people() []uuid.UUID {
	if in.Lead.Value == nil {
		return nil
	}
	return []uuid.UUID{*in.Lead.Value}
}

// apply gives the row its new values and returns what changed.
func (in *fields) apply(row *store.Cycle) map[string]event.Change {
	changes := map[string]event.Change{}
	text := func(name string, field, value *string) {
		if value == nil {
			return
		}
		if trimmed := strings.TrimSpace(*value); trimmed != *field {
			changes[name] = event.Change{Old: *field, New: trimmed}
			*field = trimmed
		}
	}
	day := func(name string, field *pgtype.Date, value *httpapi.Date) {
		if value != nil && (!field.Valid || !value.Equal(field.Time)) {
			changes[name] = event.Change{Old: httpapi.Date{Time: field.Time}, New: *value}
			*field = pgtype.Date{Time: value.Time, Valid: true}
		}
	}
	text("name", &row.Name, in.Name)
	text("description", &row.Description, in.Description)
	day("starts_on", &row.StartsOn, in.StartsOn)
	day("ends_on", &row.EndsOn, in.EndsOn)
	if in.Lead.Sent && !equal(row.LeadID, in.Lead.Value) {
		changes["lead_id"] = event.Change{Old: row.LeadID, New: in.Lead.Value}
		row.LeadID = in.Lead.Value
	}
	return changes
}

func equal[T comparable](a, b *T) bool {
	return a == b || a != nil && b != nil && *a == *b
}

// check returns a 422 if a cycle cannot be stored like this, and a 409 if another one has the
// same days. Nobody else plans cycles of the project until the transaction ends.
func (s *Service) check(ctx context.Context, c change, row store.Cycle, changes map[string]event.Change) error {
	var problems []*huma.ErrorDetail
	if row.Name == "" {
		problems = append(problems, errName)
	}
	switch days := int(row.EndsOn.Time.Sub(row.StartsOn.Time).Hours()/24) + 1; {
	case days < 1:
		problems = append(problems, errOrder)
	case days > maxDays:
		problems = append(problems, errLong)
	}
	if _, ok := changes["lead_id"]; ok && row.LeadID != nil {
		// The zero role of someone who is not in the workspace sees nothing.
		lead, err := s.projects.WithAccess(ctx, c.tx, authz.Actor{UserID: *row.LeadID, WorkspaceID: row.WorkspaceID, Role: c.roles[*row.LeadID]})
		if err != nil {
			return err
		}
		if !authz.Scope(lead, authz.ProjectView).Includes(c.projectID) {
			problems = append(problems, errLead)
		}
	}
	if len(problems) > 0 {
		found := make([]error, len(problems))
		for n, p := range problems {
			found[n] = &huma.ErrorDetail{Location: c.body + strings.TrimPrefix(p.Location, "body"), Message: p.Message}
		}
		return huma.Error422UnprocessableEntity(checkFields, found...)
	}
	other, err := c.q.FindOverlap(ctx, store.FindOverlapParams{
		WorkspaceID: row.WorkspaceID, ProjectID: c.projectID, Except: row.ID, FirstDay: row.StartsOn, LastDay: row.EndsOn,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return errOverlap(other)
}

// create plans a new cycle. The name and the days have to be set.
func (s *Service) create(ctx context.Context, actor authz.Actor, project string, in fields) (created Cycle, err error) {
	err = s.change(ctx, actor, project, in.people(), func(c change) error {
		row, err := s.add(ctx, c, in)
		if err != nil {
			return err
		}
		created, err = s.view(ctx, c.tx, row)
		return err
	})
	return created, err
}

// add does so in the transaction of a command.
func (s *Service) add(ctx context.Context, c change, in fields) (store.Cycle, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return store.Cycle{}, err
	}
	row := store.Cycle{ID: id, WorkspaceID: c.actor.WorkspaceID, ProjectID: c.projectID}
	changes := in.apply(&row)
	if err := s.check(ctx, c, row, changes); err != nil {
		return row, err
	}
	if row, err = c.q.CreateCycle(ctx, store.CreateCycleParams{
		ID: row.ID, WorkspaceID: row.WorkspaceID, ProjectID: row.ProjectID, Name: row.Name, Description: row.Description,
		StartsOn: row.StartsOn, EndsOn: row.EndsOn, LeadID: row.LeadID,
	}); err != nil {
		return row, err
	}
	return row, s.events.Publish(ctx, c.tx, about(c.actor, row, event.CycleCreated, map[string]event.Change{
		"name": {New: row.Name}, "description": {New: row.Description}, "starts_on": {New: in.StartsOn}, "ends_on": {New: in.EndsOn}, "lead_id": {New: row.LeadID},
	}))
}

// update changes a cycle and returns it. version is the one the actor has seen (INV-5).
func (s *Service) update(ctx context.Context, actor authz.Actor, project string, id uuid.UUID, in fields, version int32) (updated Cycle, err error) {
	err = s.changeCycle(ctx, actor, project, id, in.people(), func(c change, row store.Cycle) error {
		if row.Version != version {
			return errChanged
		}
		if changes := in.apply(&row); len(changes) > 0 {
			if err := s.check(ctx, c, row, changes); err != nil {
				return err
			}
			var err error
			if row, err = c.q.UpdateCycle(ctx, store.UpdateCycleParams{
				WorkspaceID: row.WorkspaceID, ID: row.ID, Name: row.Name, Description: row.Description,
				StartsOn: row.StartsOn, EndsOn: row.EndsOn, LeadID: row.LeadID,
			}); err != nil {
				return err
			}
			if err := s.events.Publish(ctx, c.tx, about(c.actor, row, event.CycleUpdated, changes)); err != nil {
				return err
			}
		}
		updated, err = s.view(ctx, c.tx, row)
		return err
	})
	return updated, err
}

// delete removes a cycle. Its work items stay, without a cycle.
func (s *Service) delete(ctx context.Context, actor authz.Actor, project string, id uuid.UUID) error {
	return s.changeCycle(ctx, actor, project, id, nil, func(c change, row store.Cycle) error {
		if err := s.items.ClearCycle(ctx, c.tx, c.actor, c.projectID, row.ID, row.Name); err != nil {
			return err
		}
		if err := c.q.DeleteCycle(ctx, store.DeleteCycleParams{WorkspaceID: row.WorkspaceID, ID: row.ID}); err != nil {
			return err
		}
		return s.events.Publish(ctx, c.tx, about(c.actor, row, event.CycleDeleted, map[string]event.Change{
			"name": {Old: row.Name}, "starts_on": {Old: httpapi.Date{Time: row.StartsOn.Time}}, "ends_on": {Old: httpapi.Date{Time: row.EndsOn.Time}},
		}))
	})
}

// about returns an event about a cycle.
func about(actor authz.Actor, row store.Cycle, t event.Type, changes map[string]event.Change) event.Event {
	return event.Event{
		WorkspaceID: row.WorkspaceID, ProjectID: row.ProjectID, Type: t, ActorID: actor.UserID,
		SubjectType: subject, SubjectID: row.ID, Changes: changes,
	}
}
