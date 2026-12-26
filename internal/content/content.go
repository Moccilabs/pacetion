// Package content owns the pages of projects. Their texts are documents, which people edit together
// (AD-6); a page has the title and the place.
package content

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/Moccilabs/pacetion/internal/content/store"
	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/event"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/platform/rank"
	"github.com/Moccilabs/pacetion/internal/platform/storage"
	"github.com/Moccilabs/pacetion/internal/platform/tenancy"
)

// Workspaces is what this module needs to know about the workspace.
type Workspaces interface {
	// HoldRoles returns the roles of the users, without those who are not in the workspace.
	// The roles stay as they are until the transaction ends. The error is a 404 when the
	// workspace is gone.
	HoldRoles(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, userIDs ...uuid.UUID) (map[uuid.UUID]authz.Role, error)
	// Roles does the same, but they can change at any time.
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
	EvenArchived(ctx context.Context, tx pgx.Tx, workspaceID, projectID uuid.UUID) (name, identifier string, archivedAt *time.Time, err error)
	Hold(ctx context.Context, tx pgx.Tx, workspaceID, projectID uuid.UUID) (identifier string, err error)
	HoldAlone(ctx context.Context, tx pgx.Tx, workspaceID, projectID uuid.UUID) (identifier string, err error)
	WithAccess(ctx context.Context, tx pgx.Tx, actor authz.Actor) (authz.Actor, error)
	WithArchivedAccess(ctx context.Context, tx pgx.Tx, actor authz.Actor) (authz.Actor, error)
}

// Texts keeps the texts of pages.
type Texts interface {
	CreateEmpty(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, ownerType string, ownerID uuid.UUID) (uuid.UUID, error)
	// LastEdit says when a text was changed, and by whom. by is nil until somebody has.
	LastEdit(ctx context.Context, tx pgx.Tx, workspaceID, id uuid.UUID) (at time.Time, by *uuid.UUID, err error)
	Delete(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, ownerType string, ownerIDs []uuid.UUID) error
}

// Service manages pages.
type Service struct {
	db         *tenancy.DB
	events     *event.Publisher
	workspaces Workspaces
	users      Users
	projects   Projects
	texts      Texts
	files      *storage.Store
}

// New returns the service.
func New(db *tenancy.DB, jobs *river.Client[pgx.Tx], workspaces Workspaces, users Users, projects Projects, texts Texts, files *storage.Store) *Service {
	return &Service{db: db, events: event.NewPublisher(jobs), workspaces: workspaces, users: users, projects: projects, texts: texts, files: files}
}

// Subject is what events, documents and files call a page.
const Subject = "page"

const (
	// maxLevels is how many pages can be below each other, with the one at the top.
	maxLevels = 8
	// maxRank is how long a rank may get before the pages next to it get new ones.
	maxRank = 50
	// retention is how long an archived page can be restored.
	retention = 90 * 24 * time.Hour
)

var errArchived = httpapi.NewProblem(http.StatusConflict, "project_archived", "This project is archived. You can read its pages, but not change them.")

// place is the project of a page as the actor sees it.
type place struct {
	id               uuid.UUID
	name, identifier string
	archivedAt       *time.Time
	canCreate        bool
	canEdit          bool
}

// Page is a page as someone who may see it sees it.
type Page struct {
	store.Page
	place      place
	authorName string
	// Of the title or the text, whatever was later.
	editedAt   time.Time
	editedBy   *uuid.UUID
	editorName string
	isFavorite bool
}

// orNotFound turns the error for a missing row into a 404.
func orNotFound(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return httpapi.NotFound()
	}
	return err
}

// see returns a project that the actor may see, also an archived one as long as it can come back. Nobody
// changes anything in that. A project that does not exist gives the same answer as one that is hidden (INV-1).
func (s *Service) see(ctx context.Context, tx pgx.Tx, actor authz.Actor, projectID uuid.UUID) (p place, err error) {
	if actor, err = s.projects.WithArchivedAccess(ctx, tx, actor); err != nil {
		return p, err
	}
	where := authz.Resource{WorkspaceID: actor.WorkspaceID, ProjectID: projectID}
	if !authz.Can(actor, authz.ProjectView, where) {
		return p, httpapi.NotFound()
	}
	p.id = projectID
	if p.name, p.identifier, p.archivedAt, err = s.projects.EvenArchived(ctx, tx, actor.WorkspaceID, projectID); err != nil {
		return p, err
	}
	p.canCreate = p.archivedAt == nil && authz.Can(actor, authz.PageCreate, where)
	p.canEdit = p.archivedAt == nil && authz.Can(actor, authz.PageEdit, where)
	return p, nil
}

// view adds what is stored elsewhere.
func (s *Service) view(ctx context.Context, tx pgx.Tx, actor authz.Actor, row store.Page, where place) (Page, error) {
	page := Page{Page: row, place: where, editedAt: row.UpdatedAt, editedBy: row.UpdatedBy}
	at, by, err := s.texts.LastEdit(ctx, tx, row.WorkspaceID, row.DocumentID)
	if err != nil {
		return page, err
	}
	if by != nil && at.After(page.editedAt) {
		page.editedAt, page.editedBy = at, by
	}
	var people []uuid.UUID
	for _, id := range []*uuid.UUID{row.CreatedBy, page.editedBy} {
		if id != nil {
			people = append(people, *id)
		}
	}
	if page.isFavorite, err = store.New(tx).IsFavorite(ctx, store.IsFavoriteParams{WorkspaceID: row.WorkspaceID, PageID: row.ID, UserID: actor.UserID}); err != nil {
		return page, err
	}
	names, err := s.users.Names(ctx, tx, people)
	if row.CreatedBy != nil {
		page.authorName = names[*row.CreatedBy]
	}
	if page.editedBy != nil {
		page.editorName = names[*page.editedBy]
	}
	return page, err
}

func (s *Service) get(ctx context.Context, actor authz.Actor, id uuid.UUID) (found Page, err error) {
	err = s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		row, err := store.New(tx).GetPage(ctx, store.GetPageParams{WorkspaceID: actor.WorkspaceID, ID: id})
		if err != nil {
			return orNotFound(err)
		}
		where, err := s.see(ctx, tx, actor, row.ProjectID)
		if err != nil {
			return err
		}
		found, err = s.view(ctx, tx, actor, row, where)
		return err
	})
	return found, err
}

// listed is some of the pages of a project, with what is true for all of them.
type listed struct {
	place    place
	rows     []store.ListPagesRow
	tree     int64 // see treeVersion
	archived int64 // how many can be restored
}

// list returns the pages of a project after one of them, and one more than limit if there are more.
func (s *Service) list(ctx context.Context, actor authz.Actor, project string, after uuid.UUID, limit int) (found listed, err error) {
	err = s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		projectID, err := s.projects.Find(ctx, tx, actor.WorkspaceID, project)
		if err != nil {
			return err
		}
		if found.place, err = s.see(ctx, tx, actor, projectID); err != nil {
			return err
		}
		q := store.New(tx)
		// First, so that it is never newer than the pages.
		tree, err := q.GetTree(ctx, store.GetTreeParams{WorkspaceID: actor.WorkspaceID, ProjectID: projectID, Retention: retention})
		if err != nil {
			return err
		}
		found.tree, found.archived = treeVersion(tree.MovedAt), tree.Archived
		found.rows, err = q.ListPages(ctx, store.ListPagesParams{WorkspaceID: actor.WorkspaceID, ProjectID: projectID, UserID: actor.UserID, After: after, MaxRows: int32(limit + 1)})
		return err
	})
	return found, err
}

// command is what a change of the pages of a project works with. The actor has their role of this moment.
type command struct {
	tx    pgx.Tx
	q     *store.Queries
	actor authz.Actor
	where place
}

// holder is Projects.Hold or Projects.HoldAlone.
type holder func(ctx context.Context, tx pgx.Tx, workspaceID, projectID uuid.UUID) (identifier string, err error)

func mayCreate(p place) bool { return p.canCreate }
func mayEdit(p place) bool   { return p.canEdit }

// change runs fn in the transaction of a command about the pages of a project. find returns the project.
func (s *Service) change(ctx context.Context, actor authz.Actor, hold holder, may func(place) bool, find func(tx pgx.Tx) (uuid.UUID, error), fn func(c command) error) error {
	return s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		roles, err := s.workspaces.HoldRoles(ctx, tx, actor.WorkspaceID, actor.UserID)
		if err != nil {
			return err
		}
		role, ok := roles[actor.UserID]
		if !ok {
			return httpapi.NotFound()
		}
		actor.Role = role
		projectID, err := find(tx)
		if err != nil {
			return err
		}
		// It fails for an archived project, and see tells whether the actor may know that.
		_, held := hold(ctx, tx, actor.WorkspaceID, projectID)
		where, err := s.see(ctx, tx, actor, projectID)
		switch {
		case err != nil:
			return err
		case where.archivedAt != nil:
			return errArchived
		case held != nil:
			return held
		case !may(where):
			return httpapi.Forbidden()
		}
		return fn(command{tx, store.New(tx), actor, where})
	})
}

// changePage does the same for a command about one page, which is locked.
func (s *Service) changePage(ctx context.Context, actor authz.Actor, id uuid.UUID, hold holder, fn func(c command, row store.Page) error) error {
	return s.change(ctx, actor, hold, mayEdit,
		func(tx pgx.Tx) (uuid.UUID, error) {
			row, err := store.New(tx).GetPage(ctx, store.GetPageParams{WorkspaceID: actor.WorkspaceID, ID: id})
			return row.ProjectID, orNotFound(err)
		},
		func(c command) error {
			row, err := c.q.LockPage(ctx, store.LockPageParams{WorkspaceID: actor.WorkspaceID, ID: id})
			if err != nil {
				return orNotFound(err)
			}
			return fn(c, row)
		})
}

// create adds a page at the end of those below parent, or at the end of the top.
func (s *Service) create(ctx context.Context, actor authz.Actor, project, title string, parent *uuid.UUID) (created Page, err error) {
	id, err := uuid.NewV7()
	if err != nil {
		return created, err
	}
	// Moves and new pages of one project take turns, so every rank is computed from an order that
	// nobody else is changing.
	err = s.change(ctx, actor, s.projects.HoldAlone, mayCreate,
		func(tx pgx.Tx) (uuid.UUID, error) { return s.projects.Find(ctx, tx, actor.WorkspaceID, project) },
		func(c command) error {
			if parent != nil {
				above, err := s.above(ctx, c, *parent)
				if err != nil {
					return err
				}
				if len(above) >= maxLevels {
					return invalid(errDeep)
				}
			}
			documentID, err := s.texts.CreateEmpty(ctx, c.tx, actor.WorkspaceID, Subject, id)
			if err != nil {
				return err
			}
			last, err := c.q.LastRank(ctx, store.LastRankParams{WorkspaceID: actor.WorkspaceID, ProjectID: c.where.id, ParentID: parent, Moved: id})
			if err != nil {
				return err
			}
			place, err := rank.Between(last, "")
			if err != nil {
				return err
			}
			row, err := c.q.CreatePage(ctx, store.CreatePageParams{
				ID: id, WorkspaceID: actor.WorkspaceID, ProjectID: c.where.id, Title: strings.TrimSpace(title), DocumentID: documentID, CreatedBy: actor.UserID, ParentID: parent, Rank: place,
			})
			if err != nil {
				return err
			}
			if err := s.events.Publish(ctx, c.tx, about(actor, row, event.PageCreated, map[string]event.Change{"title": {New: row.Title}})); err != nil {
				return err
			}
			created, err = s.view(ctx, c.tx, actor, row, c.where)
			return err
		})
	return created, err
}

// rename changes the title. version is the one that the actor has seen (INV-5).
func (s *Service) rename(ctx context.Context, actor authz.Actor, id uuid.UUID, title string, version int32) (renamed Page, err error) {
	title = strings.TrimSpace(title)
	err = s.changePage(ctx, actor, id, s.projects.Hold, func(c command, row store.Page) error {
		if row.Title != title && row.Version != version {
			return s.conflict(ctx, c, row, errRenamed)
		}
		if row.Title != title {
			before := row.Title
			if row, err = c.q.SetTitle(ctx, store.SetTitleParams{WorkspaceID: actor.WorkspaceID, ID: id, Title: title, UpdatedBy: actor.UserID}); err != nil {
				return err
			}
			if err := s.events.Publish(ctx, c.tx, about(actor, row, event.PageUpdated, map[string]event.Change{"title": {Old: before, New: title}})); err != nil {
				return err
			}
		}
		renamed, err = s.view(ctx, c.tx, actor, row, c.where)
		return err
	})
	return renamed, err
}

var errRenamed = httpapi.NewProblem(http.StatusConflict, "version_conflict", "Someone else changed the title in the meantime. Look at the latest one and try again.")

// conflict returns the problem with the page as it is now.
func (s *Service) conflict(ctx context.Context, c command, row store.Page, problem *httpapi.Problem) error {
	current, err := s.view(ctx, c.tx, c.actor, row, c.where)
	if err != nil {
		return err
	}
	answer := *problem
	answer.Current = toBody(current)
	return &answer
}

func about(actor authz.Actor, row store.Page, t event.Type, changes map[string]event.Change) event.Event {
	return event.Event{
		WorkspaceID: row.WorkspaceID, ProjectID: row.ProjectID, Type: t, ActorID: actor.UserID, SubjectType: Subject, SubjectID: row.ID, Changes: changes,
	}
}

// TextAccess lets everyone who sees a page read its text, and everyone who may edit pages there write it.
// An archived page is out of reach until it is restored, also for people who have it open.
func (s *Service) TextAccess(ctx context.Context, tx pgx.Tx, actor authz.Actor, id uuid.UUID) (projectID uuid.UUID, write bool, err error) {
	row, err := store.New(tx).GetPage(ctx, store.GetPageParams{WorkspaceID: actor.WorkspaceID, ID: id})
	if err != nil {
		return uuid.Nil, false, orNotFound(err)
	}
	where, err := s.see(ctx, tx, actor, row.ProjectID)
	return row.ProjectID, where.canEdit, err
}

// TextProject returns the project of a page. The last words may arrive after somebody has archived it.
func (s *Service) TextProject(ctx context.Context, tx pgx.Tx, workspaceID, id uuid.UUID) (uuid.UUID, error) {
	row, err := store.New(tx).GetEvenArchived(ctx, store.GetEvenArchivedParams{WorkspaceID: workspaceID, ID: id})
	return row.ProjectID, orNotFound(err)
}

// Upkeep deletes what is left of projects. It works inside the transactions of the project module.
type Upkeep struct {
	events *event.Publisher
	texts  Texts
}

// NewUpkeep returns it.
func NewUpkeep(jobs *river.Client[pgx.Tx], texts Texts) Upkeep {
	return Upkeep{events: event.NewPublisher(jobs), texts: texts}
}

// batch is how many pages one transaction deletes.
const batch = 200

// DeletePages deletes some of the pages of a project, and says whether there may be more. The event
// about the project stands for them.
func (u Upkeep) DeletePages(ctx context.Context, tx pgx.Tx, workspaceID, projectID uuid.UUID) (more bool, err error) {
	ids, err := store.New(tx).ListSomePages(ctx, store.ListSomePagesParams{WorkspaceID: workspaceID, ProjectID: projectID, MaxRows: batch})
	if err != nil {
		return false, err
	}
	return len(ids) == batch, u.delete(ctx, tx, workspaceID, ids)
}

// DeleteExpired deletes some of the pages for good that were archived longer than the retention ago,
// and says whether there may be more. All that remains is that it happened. What is below a page was archived with it
// or before, so nothing that can still come back loses its place.
func (u Upkeep) DeleteExpired(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID) (more bool, err error) {
	rows, err := store.New(tx).LockExpired(ctx, store.LockExpiredParams{WorkspaceID: workspaceID, Retention: retention, MaxRows: batch})
	if err != nil {
		return false, err
	}
	ids := make([]uuid.UUID, len(rows))
	for n, row := range rows {
		ids[n] = row.ID
	}
	if err := u.delete(ctx, tx, workspaceID, ids); err != nil {
		return false, err
	}
	for _, row := range rows {
		if err := u.events.Publish(ctx, tx, about(authz.Actor{}, store.Page{ID: row.ID, WorkspaceID: workspaceID, ProjectID: row.ProjectID}, event.PageDeleted, nil)); err != nil {
			return false, err
		}
	}
	return len(rows) == batch, nil
}

// delete removes pages with everything that belongs to them. Favorites and the like go with the row, and
// the daily job of the files deletes the images that nothing needs any more.
func (u Upkeep) delete(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, ids []uuid.UUID) error {
	if len(ids) == 0 {
		return nil
	}
	if err := store.New(tx).DeletePages(ctx, store.DeletePagesParams{WorkspaceID: workspaceID, Ids: ids}); err != nil {
		return err
	}
	if err := u.texts.Delete(ctx, tx, workspaceID, Subject, ids); err != nil {
		return err
	}
	return event.Forget(ctx, tx, ids...)
}
