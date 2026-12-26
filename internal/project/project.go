// Package project owns projects with their people and statuses, and the labels that all
// projects of a workspace share.
package project

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/riverqueue/river"

	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/event"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/platform/quota"
	"github.com/Moccilabs/pacetion/internal/platform/tenancy"
	"github.com/Moccilabs/pacetion/internal/project/store"
)

// Members is what this module needs to know about the workspace.
type Members interface {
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

// Items is what this module needs to know about work items. All methods run inside the
// transaction of the caller, which holds the lock on the project, or on the whole workspace.
// They cover archived items too, because those come back as they are.
type Items interface {
	CountInStatus(ctx context.Context, tx pgx.Tx, workspaceID, projectID, statusID uuid.UUID) (int, error)
	// ChangeStatus gives all items with one status another one of the same project.
	ChangeStatus(ctx context.Context, tx pgx.Tx, actor authz.Actor, projectID, from, to uuid.UUID) error
	// Assignees returns everyone who has an item of the project.
	Assignees(ctx context.Context, tx pgx.Tx, workspaceID, projectID uuid.UUID) ([]uuid.UUID, error)
	// Unassign takes the items away from someone, except in the projects that they still see.
	Unassign(ctx context.Context, tx pgx.Tx, actor authz.Actor, userID uuid.UUID, except authz.ProjectScope) error
	// DeleteExpired deletes some of the items for good that were archived on their own long enough
	// ago, and says whether there may be more.
	DeleteExpired(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID) (more bool, err error)
	// DeleteSome deletes some of the items of a project for good, and says whether there are more.
	DeleteSome(ctx context.Context, tx pgx.Tx, workspaceID, projectID uuid.UUID) (more bool, err error)
}

// Cycles is what this module needs to know about cycles. The methods run inside the transaction of
// the caller, which holds the lock on the project, or on the whole workspace.
type Cycles interface {
	// CycleLeads returns everyone who leads a cycle of the project.
	CycleLeads(ctx context.Context, tx pgx.Tx, workspaceID, projectID uuid.UUID) ([]uuid.UUID, error)
	// ClearCycleLead leaves the cycles that someone leads without a lead, except in the projects
	// that they still see.
	ClearCycleLead(ctx context.Context, tx pgx.Tx, actor authz.Actor, userID uuid.UUID, except authz.ProjectScope) error
}

// Imports is what this module needs to know about imports.
type Imports interface {
	DeleteImports(ctx context.Context, tx pgx.Tx, workspaceID, projectID uuid.UUID) error
}

// Pages is what this module needs to know about pages.
type Pages interface {
	// DeletePages deletes some of the pages of a project for good, and says whether there may be more.
	DeletePages(ctx context.Context, tx pgx.Tx, workspaceID, projectID uuid.UUID) (more bool, err error)
	// DeleteExpired does the same for pages of any project that were archived long enough ago.
	DeleteExpired(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID) (more bool, err error)
}

// Service manages projects and labels.
type Service struct {
	db      *tenancy.DB
	events  *event.Publisher
	members Members
	users   Users
	items   Items
	cycles  Cycles
	imports Imports
	pages   Pages
	limits  *quota.Limits
}

// New returns the service.
func New(db *tenancy.DB, jobs *river.Client[pgx.Tx], members Members, users Users, items Items, cycles Cycles, imports Imports, pages Pages, limits *quota.Limits) *Service {
	limits.Count(quota.Projects, func(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID) (int64, error) {
		return store.New(tx).CountProjects(ctx, workspaceID)
	})
	return &Service{db: db, events: event.NewPublisher(jobs), members: members, users: users, items: items, cycles: cycles, imports: imports, pages: pages, limits: limits}
}

// Visibility says who sees a project besides the people in it, owners and admins.
type Visibility string

const (
	// Open shows the project to everyone in the workspace except guests.
	Open Visibility = "workspace"
	// Private shows it to nobody else.
	Private Visibility = "private"
)

// retention is how long an archived project can be restored.
const retention = 90 * 24 * time.Hour

// identifierPattern accepts both cases; identifiers are stored in capitals.
var identifierPattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]{1,5}$`)

// Project is a project as someone who may see it sees it.
type Project struct {
	store.Project
	LeadName    string
	Permissions []authz.Permission // of the user who asked
}

// view adds what the user who asked sees next to the project itself.
func (s *Service) view(ctx context.Context, tx pgx.Tx, actor authz.Actor, row store.Project) (Project, error) {
	p := Project{Project: row, Permissions: authz.GrantsIn(actor, resource(row))}
	if row.LeadID == nil {
		return p, nil
	}
	names, err := s.users.Names(ctx, tx, []uuid.UUID{*row.LeadID})
	p.LeadName = names[*row.LeadID]
	return p, err
}

func resource(p store.Project) authz.Resource {
	return authz.Resource{WorkspaceID: p.WorkspaceID, ProjectID: p.ID}
}

// require returns a 403 unless the actor has the permission in the whole workspace.
func require(actor authz.Actor, permission authz.Permission) error {
	if !authz.Can(actor, permission, authz.Resource{WorkspaceID: actor.WorkspaceID}) {
		return httpapi.Forbidden()
	}
	return nil
}

// WithAccess returns the actor with the projects they may see and lead. tx must be inside
// their workspace.
func (s *Service) WithAccess(ctx context.Context, tx pgx.Tx, actor authz.Actor) (authz.Actor, error) {
	return withAccess(ctx, store.New(tx), actor, false)
}

// withAccess can also cover archived projects, for bringing one back.
func withAccess(ctx context.Context, q *store.Queries, actor authz.Actor, archived bool) (authz.Actor, error) {
	actor.Projects, actor.Leads = nil, nil
	if authz.Scope(actor, authz.ProjectView).All && authz.Scope(actor, authz.ProjectManage).All {
		return actor, nil
	}
	rows, err := q.ListAccess(ctx, store.ListAccessParams{
		WorkspaceID: actor.WorkspaceID, UserID: actor.UserID, WithArchived: archived,
		OpenProjects: require(actor, authz.ProjectViewOpen) == nil,
	})
	for _, row := range rows {
		actor.Projects = append(actor.Projects, row.ID)
		if row.Leads {
			actor.Leads = append(actor.Leads, row.ID)
		}
	}
	return actor, err
}

// find returns the ID that ref stands for: an ID, or any identifier the project has or had.
// It does not say whether there is such a project, or whether the actor may see it.
func find(ctx context.Context, q *store.Queries, workspaceID uuid.UUID, ref string) (uuid.UUID, error) {
	if identifierPattern.MatchString(ref) {
		id, err := q.GetProjectIDByIdentifier(ctx, store.GetProjectIDByIdentifierParams{WorkspaceID: workspaceID, Identifier: strings.ToUpper(ref)})
		return id, orNotFound(err)
	}
	id, err := uuid.Parse(ref)
	if err != nil {
		return uuid.Nil, httpapi.NotFound()
	}
	return id, nil
}

// orNotFound turns the error for a missing row into a 404.
func orNotFound(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return httpapi.NotFound()
	}
	return err
}

// read runs fn with a project that the actor may see. A project that does not exist, one
// that is archived and one that is hidden from the actor give the same answer (INV-1).
func (s *Service) read(ctx context.Context, actor authz.Actor, ref string, fn func(tx pgx.Tx, q *store.Queries, p store.Project) error) error {
	return s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		q := store.New(tx)
		id, err := find(ctx, q, actor.WorkspaceID, ref)
		if err != nil {
			return err
		}
		scope := authz.Scope(actor, authz.ProjectView)
		p, err := q.GetProject(ctx, store.GetProjectParams{WorkspaceID: actor.WorkspaceID, ID: id, AllProjects: scope.All, Projects: scope.Projects})
		if err != nil {
			return orNotFound(err)
		}
		return fn(tx, q, p)
	})
}

// change is what a command works with.
type change struct {
	tx pgx.Tx
	q  *store.Queries
	// actor has the role that holds until the transaction ends.
	actor authz.Actor
	// roles of the other people the command is about, without those who are not in the workspace.
	roles map[uuid.UUID]authz.Role
}

// change runs fn in the transaction of a command. The role of the actor is read again,
// because it may have changed since the request started.
func (s *Service) change(ctx context.Context, actor authz.Actor, people []uuid.UUID, fn func(c change) error) error {
	return s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		roles, err := s.members.HoldRoles(ctx, tx, actor.WorkspaceID, append(slices.Clone(people), actor.UserID)...)
		if err != nil {
			return err
		}
		role, ok := roles[actor.UserID]
		if !ok {
			return httpapi.NotFound()
		}
		actor.Role = role
		return fn(change{tx: tx, q: store.New(tx), actor: actor, roles: roles})
	})
}

// changeProject does the same for a command about one project that the actor must be allowed
// to manage. Such commands take turns. Only restoring works on an archived project.
func (s *Service) changeProject(ctx context.Context, actor authz.Actor, ref string, people []uuid.UUID, archived bool, fn func(c change, p store.Project) error) error {
	return s.change(ctx, actor, people, func(c change) error {
		id, err := find(ctx, c.q, actor.WorkspaceID, ref)
		if err != nil {
			return err
		}
		p, err := c.q.LockProject(ctx, store.LockProjectParams{WorkspaceID: actor.WorkspaceID, ID: id})
		if err != nil {
			return orNotFound(err)
		}
		// Only now, because the change before may have been about who sees or leads the project.
		if c.actor, err = withAccess(ctx, c.q, c.actor, archived); err != nil {
			return err
		}
		if p.ArchivedAt != nil && !archived || !authz.Can(c.actor, authz.ProjectView, resource(p)) {
			return httpapi.NotFound()
		}
		if !authz.Can(c.actor, authz.ProjectManage, resource(p)) {
			return httpapi.Forbidden()
		}
		return fn(c, p)
	})
}

// publish records an event about a project or something in it.
func (s *Service) publish(ctx context.Context, tx pgx.Tx, actor authz.Actor, projectID uuid.UUID, t event.Type, subjectType string, subjectID uuid.UUID, changes map[string]event.Change) error {
	return s.events.Publish(ctx, tx, event.Event{
		WorkspaceID: actor.WorkspaceID, ProjectID: projectID, Type: t, ActorID: actor.UserID,
		SubjectType: subjectType, SubjectID: subjectID, Changes: changes,
	})
}

// changes collects the fields that a command changes.
type changes map[string]event.Change

// set gives a field its new value and notes the old one. A nil value leaves the field alone.
func set[T comparable](c changes, name string, field, value *T) {
	if value != nil && *value != *field {
		c[name] = event.Change{Old: *field, New: *value}
		*field = *value
	}
}

// explainTaken replaces the error of a unique index. Only the index can decide, because two
// people may choose the same name at the same moment.
func explainTaken(err error, constraint string, problem *httpapi.Problem) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.ConstraintName == constraint {
		return problem
	}
	return err
}

func versionConflict(what string) *httpapi.Problem {
	return httpapi.NewProblem(http.StatusConflict, "version_conflict",
		"Someone else changed "+what+" in the meantime. Load the latest version and try again.")
}
