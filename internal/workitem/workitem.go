// Package workitem owns work items: what people do in a project, one after the other.
package workitem

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/event"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/platform/storage"
	"github.com/Moccilabs/pacetion/internal/platform/tenancy"
	"github.com/Moccilabs/pacetion/internal/workitem/store"
)

// Members is what this module needs to know about the workspace.
type Members interface {
	// HoldRoles returns the roles of the users, without those who are not in the workspace.
	// The roles stay as they are until the transaction ends. The error is a 404 when the
	// workspace is gone.
	HoldRoles(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, userIDs ...uuid.UUID) (map[uuid.UUID]authz.Role, error)
	// Roles does the same without keeping anything as it is.
	Roles(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, userIDs ...uuid.UUID) (map[uuid.UUID]authz.Role, error)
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
	TakeNumbers(ctx context.Context, tx pgx.Tx, workspaceID, projectID uuid.UUID, count int) (first int32, identifier string, err error)
	HoldArchived(ctx context.Context, tx pgx.Tx, workspaceID, projectID uuid.UUID) (identifier string, archived bool, err error)
	WithAccess(ctx context.Context, tx pgx.Tx, actor authz.Actor) (authz.Actor, error)
	WithArchivedAccess(ctx context.Context, tx pgx.Tx, actor authz.Actor) (authz.Actor, error)
	Statuses(ctx context.Context, tx pgx.Tx, workspaceID, projectID uuid.UUID) (ids []uuid.UUID, first uuid.UUID, err error)
	LabelGroups(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, ids []uuid.UUID) (map[uuid.UUID]string, error)
	StatusCategories(ctx context.Context, tx pgx.Tx, workspaceID, projectID uuid.UUID) (map[uuid.UUID]string, error)
	StatusNames(ctx context.Context, tx pgx.Tx, workspaceID, projectID uuid.UUID) (map[uuid.UUID]string, error)
	LabelNames(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, ids []uuid.UUID) (map[uuid.UUID]string, error)
}

// Cycles is what this module needs to know about cycles. planning.Directory explains the methods.
type Cycles interface {
	TakesItems(ctx context.Context, tx pgx.Tx, workspaceID, projectID, cycleID uuid.UUID) (bool, error)
	CycleNames(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, ids []uuid.UUID) (map[uuid.UUID]string, error)
}

// Texts stores the descriptions.
type Texts interface {
	CreatePlain(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, ownerType string, ownerID uuid.UUID, text string) (uuid.UUID, error)
}

// Service manages work items.
type Service struct {
	db       *tenancy.DB
	events   *event.Publisher
	members  Members
	users    Users
	projects Projects
	cycles   Cycles
	texts    Texts
	files    *storage.Store
}

// New returns the service.
func New(db *tenancy.DB, jobs *river.Client[pgx.Tx], members Members, users Users, projects Projects, cycles Cycles, texts Texts, files *storage.Store) *Service {
	return &Service{db: db, events: event.NewPublisher(jobs), members: members, users: users, projects: projects, cycles: cycles, texts: texts, files: files}
}

const (
	// subject is what events and documents call a work item.
	subject = "work_item"
	// oneOnly is the group of labels of which a work item has at most one.
	oneOnly = "type"
	// retention is how long an archived work item can be restored.
	retention = 90 * 24 * time.Hour
)

// codePattern splits a code such as WEB-12. Identifiers from before work too.
var codePattern = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9]{1,5})-([1-9][0-9]{0,8})$`)

var (
	errTitle    = &huma.ErrorDetail{Location: "body.title", Message: "enter a title"}
	errStatus   = &huma.ErrorDetail{Location: "body.status_id", Message: "choose a status of this project"}
	errAssignee = &huma.ErrorDetail{Location: "body.assignee_id", Message: "choose someone who can see this project"}
	errLabel    = &huma.ErrorDetail{Location: "body.label_ids", Message: "choose labels of this workspace"}
	errLabels   = &huma.ErrorDetail{Location: "body.label_ids", Message: "choose only one label of the group type"}
	errParent   = &huma.ErrorDetail{Location: "body.parent_id", Message: "choose a work item of the same project"}
	errCycle    = &huma.ErrorDetail{Location: "body.cycle_id", Message: "choose a cycle of this project that is not completed"}
	errCircle   = &huma.ErrorDetail{Location: "body.parent_id", Message: "a work item cannot be below itself or one of its sub-tasks"}
	// Whoever gets this saw the project before it was archived.
	errProjectArchived = httpapi.NewProblem(http.StatusConflict, "project_archived",
		"The project of this work item is archived. Restore the project first.")
	errConflict = httpapi.NewProblem(http.StatusConflict, "version_conflict",
		"Someone else changed the same field in the meantime. Look at the latest version and try again.")
)

func invalid(problems ...error) error {
	return huma.Error422UnprocessableEntity("Check the highlighted fields.", problems...)
}

// Item is a work item as someone who may see it sees it.
type Item struct {
	store.WorkItem
	Code                      string
	LabelIDs                  []uuid.UUID // in the order of their IDs
	AssigneeName, CreatorName string
	CanArchive                bool
}

func resource(row store.WorkItem) authz.Resource {
	r := authz.Resource{WorkspaceID: row.WorkspaceID, ProjectID: row.ProjectID}
	if row.CreatedBy != nil {
		r.CreatorID = *row.CreatedBy
	}
	return r
}

func code(identifier string, number int32) string { return fmt.Sprintf("%s-%d", identifier, number) }

// view adds what is stored elsewhere to work items of the projects in identifiers.
func (s *Service) view(ctx context.Context, tx pgx.Tx, actor authz.Actor, identifiers map[uuid.UUID]string, rows []store.WorkItem) ([]Item, error) {
	people := make([]uuid.UUID, 0, 2*len(rows))
	for _, row := range rows {
		for _, id := range []*uuid.UUID{row.AssigneeID, row.CreatedBy} {
			if id != nil {
				people = append(people, *id)
			}
		}
	}
	names, err := s.users.Names(ctx, tx, people)
	if err != nil {
		return nil, err
	}
	labels, err := labelsOf(ctx, store.New(tx), actor.WorkspaceID, rows)
	if err != nil {
		return nil, err
	}
	items := make([]Item, len(rows))
	for n, row := range rows {
		items[n] = Item{
			WorkItem: row, Code: code(identifiers[row.ProjectID], row.Number), LabelIDs: labels[row.ID],
			CanArchive: authz.Can(actor, authz.WorkItemArchive, resource(row)),
		}
		if row.AssigneeID != nil {
			items[n].AssigneeName = names[*row.AssigneeID]
		}
		if row.CreatedBy != nil {
			items[n].CreatorName = names[*row.CreatedBy]
		}
	}
	return items, nil
}

func labelsOf(ctx context.Context, q *store.Queries, workspaceID uuid.UUID, rows []store.WorkItem) (map[uuid.UUID][]uuid.UUID, error) {
	ids := make([]uuid.UUID, len(rows))
	for n, row := range rows {
		ids[n] = row.ID
	}
	found, err := q.ListItemLabels(ctx, store.ListItemLabelsParams{WorkspaceID: workspaceID, Ids: ids})
	labels := map[uuid.UUID][]uuid.UUID{}
	for _, row := range found {
		labels[row.WorkItemID] = append(labels[row.WorkItemID], row.LabelID)
	}
	return labels, err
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

// find returns the ID that ref stands for: an ID, or a code such as WEB-12. It does not say
// whether there is such a work item, or whether the actor may see it.
func (s *Service) find(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, ref string) (uuid.UUID, error) {
	parts := codePattern.FindStringSubmatch(ref)
	if parts == nil {
		id, err := uuid.Parse(ref)
		if err != nil {
			return uuid.Nil, httpapi.NotFound()
		}
		return id, nil
	}
	project, err := s.projects.Find(ctx, tx, workspaceID, parts[1])
	if err != nil {
		return uuid.Nil, err
	}
	number, err := strconv.ParseInt(parts[2], 10, 32)
	if err != nil {
		return uuid.Nil, err
	}
	id, err := store.New(tx).GetItemIDByNumber(ctx, store.GetItemIDByNumberParams{WorkspaceID: workspaceID, ProjectID: project, Number: int32(number)})
	return id, orNotFound(err)
}

// get returns one work item. One that does not exist, one that is archived and one that is
// hidden from the actor give the same answer (INV-1).
func (s *Service) get(ctx context.Context, actor authz.Actor, ref string) (item Item, err error) {
	err = s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		id, err := s.find(ctx, tx, actor.WorkspaceID, ref)
		if err != nil {
			return err
		}
		row, identifier, err := s.see(ctx, tx, actor, id)
		if err != nil {
			return err
		}
		if row.ArchivedAt != nil {
			return httpapi.NotFound()
		}
		items, err := s.view(ctx, tx, actor, map[uuid.UUID]string{row.ProjectID: identifier}, []store.WorkItem{row})
		if err != nil {
			return err
		}
		item = items[0]
		return nil
	})
	return item, err
}

// see returns a work item, also an archived one, with the identifier of its project. The error
// is a 404 if the actor may not see it.
func (s *Service) see(ctx context.Context, tx pgx.Tx, actor authz.Actor, id uuid.UUID) (row store.WorkItem, identifier string, err error) {
	rows, err := store.New(tx).ListItems(ctx, store.ListItemsParams{WorkspaceID: actor.WorkspaceID, Ids: []uuid.UUID{id}})
	if err != nil {
		return row, "", err
	}
	if len(rows) == 0 || !authz.Can(actor, authz.ProjectView, resource(rows[0])) {
		return row, "", httpapi.NotFound()
	}
	identifier, err = s.projects.Identifier(ctx, tx, actor.WorkspaceID, rows[0].ProjectID)
	return rows[0], identifier, err
}

// target is a work item that a command is about.
type target struct {
	Ref     string // an ID or a code
	Version int32  // the one that the actor has seen, if it matters
	// Location is where the target stands in a list of the input. It is empty for a command
	// about one work item.
	Location string
}

// explain says which work item of a list a problem is about.
func (t target) explain(problem *httpapi.Problem, message string) error {
	if t.Location == "" {
		return problem
	}
	return problem.About(t.Location, message)
}

// command is what a command about work items works with.
type command struct {
	tx pgx.Tx
	q  *store.Queries
	// actor has the role and the projects that hold until the transaction ends.
	actor authz.Actor
	// roles of the other people the command is about, without those who are not in the workspace.
	roles map[uuid.UUID]authz.Role
	// identifiers of the projects of the work items.
	identifiers map[uuid.UUID]string
	// rows are the work items in the order of the targets. They are locked.
	rows []store.WorkItem
}

// holder keeps a project as it is until the transaction ends: Projects.Hold or Projects.HoldAlone.
type holder func(ctx context.Context, tx pgx.Tx, workspaceID, projectID uuid.UUID) (identifier string, err error)

// change runs fn in the transaction of a command about work items. The actor needs the
// permission for each of them; otherwise nothing changes, and the answer says for which one it
// is missing. All locks are taken in the same order everywhere: the workspace, projects,
// work items.
func (s *Service) change(ctx context.Context, actor authz.Actor, targets []target, permission authz.Permission, people []uuid.UUID, hold holder, fn func(c command) error) error {
	return s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		return s.changeIn(ctx, tx, actor, targets, permission, people, hold, fn)
	})
}

// changeIn does the same in a transaction that is open already and holds no locks yet.
func (s *Service) changeIn(ctx context.Context, tx pgx.Tx, actor authz.Actor, targets []target, permission authz.Permission, people []uuid.UUID, hold holder, fn func(c command) error) error {
	c := command{tx: tx, q: store.New(tx), identifiers: map[uuid.UUID]string{}, rows: make([]store.WorkItem, len(targets))}
	var err error
	if c.actor, c.roles, err = s.hold(ctx, tx, actor, people); err != nil {
		return err
	}
	ids := make([]uuid.UUID, len(targets))
	for n, t := range targets {
		ids[n], err = s.find(ctx, tx, actor.WorkspaceID, t.Ref)
		if isNotFound(err) {
			return t.explain(httpapi.NotFound(), "there is no such work item")
		}
		if err != nil {
			return err
		}
		if slices.Contains(ids[:n], ids[n]) {
			return invalid(&huma.ErrorDetail{Location: t.Location, Message: "list each work item only once"})
		}
	}
	rows, err := byID(c.q.ListItems(ctx, store.ListItemsParams{WorkspaceID: actor.WorkspaceID, Ids: ids}))
	if err != nil {
		return err
	}
	if err := s.holdProjects(ctx, &c, rows, hold); err != nil {
		return err
	}
	for n, t := range targets {
		row, ok := rows[ids[n]]
		if ok {
			_, ok = c.identifiers[row.ProjectID]
		}
		if !ok || !authz.Can(c.actor, authz.ProjectView, resource(row)) {
			return t.explain(httpapi.NotFound(), "there is no such work item")
		}
		if !authz.Can(c.actor, permission, resource(row)) {
			return t.explain(httpapi.Forbidden(), "you may not do this with "+code(c.identifiers[row.ProjectID], row.Number))
		}
	}
	// Neither the project nor the creator changes, so only the rest has to be read again.
	if rows, err = byID(c.q.LockItems(ctx, store.LockItemsParams{WorkspaceID: actor.WorkspaceID, Ids: ids})); err != nil {
		return err
	}
	for n, id := range ids {
		c.rows[n] = rows[id]
	}
	return fn(c)
}

// open returns a 404 for the first target that is archived: nobody changes what is hidden.
func (c command) open(targets ...target) error {
	for n, row := range c.rows {
		if row.ArchivedAt != nil {
			return targets[n].explain(httpapi.NotFound(), "there is no such work item")
		}
	}
	return nil
}

// hold reads the role of the actor again, because it may have changed since the request
// started. It stays as it is until the transaction ends.
func (s *Service) hold(ctx context.Context, tx pgx.Tx, actor authz.Actor, people []uuid.UUID) (authz.Actor, map[uuid.UUID]authz.Role, error) {
	roles, err := s.members.HoldRoles(ctx, tx, actor.WorkspaceID, append(slices.Clone(people), actor.UserID)...)
	if err != nil {
		return actor, nil, err
	}
	role, ok := roles[actor.UserID]
	if !ok {
		return actor, nil, httpapi.NotFound()
	}
	actor.Role = role
	return actor, roles, nil
}

// holdProjects keeps the projects of the work items as they are. What hold does not find is left
// out: archived projects, for every command except restoring.
func (s *Service) holdProjects(ctx context.Context, c *command, rows map[uuid.UUID]store.WorkItem, hold holder) (err error) {
	projects := map[uuid.UUID]bool{}
	for _, row := range rows {
		projects[row.ProjectID] = true
	}
	for _, id := range slices.SortedFunc(maps.Keys(projects), func(a, b uuid.UUID) int { return strings.Compare(a.String(), b.String()) }) {
		identifier, err := hold(ctx, c.tx, c.actor.WorkspaceID, id)
		if isNotFound(err) {
			continue
		}
		if err != nil {
			return err
		}
		c.identifiers[id] = identifier
	}
	// Only now, because who sees them may just have changed.
	c.actor, err = s.projects.WithArchivedAccess(ctx, c.tx, c.actor)
	return err
}

func byID(rows []store.WorkItem, err error) (map[uuid.UUID]store.WorkItem, error) {
	found := make(map[uuid.UUID]store.WorkItem, len(rows))
	for _, row := range rows {
		found[row.ID] = row
	}
	return found, err
}

// changed returns the event for a change of one work item.
func changed(actor authz.Actor, projectID, id uuid.UUID, t event.Type, version int32, changes map[string]event.Change) event.Event {
	e := event.Event{
		WorkspaceID: actor.WorkspaceID, ProjectID: projectID, Type: t, ActorID: actor.UserID,
		SubjectType: subject, SubjectID: id, SubjectVersion: version, Changes: changes,
	}
	if cycle, ok := changes["cycle_id"].New.(*uuid.UUID); ok && cycle != nil {
		e.CycleID = *cycle
	}
	return e
}
