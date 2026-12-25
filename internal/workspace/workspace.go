// Package workspace owns workspaces and who belongs to them.
package workspace

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/riverqueue/river"

	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/event"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/platform/tenancy"
	"github.com/Moccilabs/pacetion/internal/workspace/store"
)

// Users is what this module needs to know about accounts. Every method runs inside
// the transaction of the caller.
type Users interface {
	// Email returns the normalized address of one account.
	Email(ctx context.Context, tx pgx.Tx, id uuid.UUID) (string, error)
	// IDsByEmail finds accounts by normalized address and leaves out unknown ones.
	IDsByEmail(ctx context.Context, tx pgx.Tx, emails []string) (map[string]uuid.UUID, error)
	Names(ctx context.Context, tx pgx.Tx, ids []uuid.UUID) (map[uuid.UUID]string, error)
}

// Service manages workspaces.
type Service struct {
	db     *tenancy.DB
	jobs   *river.Client[pgx.Tx]
	events *event.Publisher
	users  Users
	links  *Links
	// sendsEmail tells whether new invites go out by email. Without it, people copy the links.
	sendsEmail bool
}

// New returns the service. jobs must know the jobs from AddJobs.
func New(db *tenancy.DB, jobs *river.Client[pgx.Tx], users Users, links *Links, sendsEmail bool) *Service {
	return &Service{db: db, jobs: jobs, events: event.NewPublisher(jobs), users: users, links: links, sendsEmail: sendsEmail}
}

// Workspace is a workspace as one of its members sees it.
type Workspace struct {
	ID        uuid.UUID
	Name      string
	Slug      string
	CreatedAt time.Time
	Role      authz.Role // of the member who asked
}

var (
	errSlugTaken = httpapi.NewProblem(http.StatusConflict, "slug_taken", "This URL is already taken.")
	errEmptyName = &huma.ErrorDetail{Location: "body.name", Message: "enter a name"}

	slugMessages = map[slugReason]string{
		slugInvalid:  "use 2 to 48 lowercase letters, numbers and single hyphens",
		slugReserved: "this URL is reserved",
	}
)

// CreateInput describes a new workspace.
type CreateInput struct {
	Name     string
	Slug     string
	TeamSize string // optional
	UseCases []string
}

// Create makes a workspace with the user as its owner.
func (s *Service) Create(ctx context.Context, userID uuid.UUID, in CreateInput) (Workspace, error) {
	w := Workspace{Name: strings.TrimSpace(in.Name), Slug: in.Slug, Role: authz.Owner}
	var problems []error
	if w.Name == "" {
		problems = append(problems, errEmptyName)
	}
	if reason, ok := checkSlug(w.Slug); !ok {
		problems = append(problems, &huma.ErrorDetail{Location: "body.slug", Message: slugMessages[reason]})
	}
	if len(problems) > 0 {
		return Workspace{}, huma.Error422UnprocessableEntity("Check the highlighted fields.", problems...)
	}

	membershipID, err := uuid.NewV7()
	if err != nil {
		return Workspace{}, err
	}
	if w.ID, err = uuid.NewV7(); err != nil {
		return Workspace{}, err
	}
	var teamSize *string
	if in.TeamSize != "" {
		teamSize = &in.TeamSize
	}
	useCases := in.UseCases
	if useCases == nil {
		useCases = []string{}
	}

	err = s.db.InWorkspace(ctx, w.ID, func(tx pgx.Tx) error {
		q := store.New(tx)
		w.CreatedAt, err = q.CreateWorkspace(ctx, store.CreateWorkspaceParams{
			ID: w.ID, Name: w.Name, Slug: w.Slug, TeamSize: teamSize, UseCases: useCases,
		})
		if err != nil {
			return err
		}
		if err := q.CreateMembership(ctx, store.CreateMembershipParams{
			ID: membershipID, WorkspaceID: w.ID, UserID: userID, Role: string(authz.Owner),
		}); err != nil {
			return err
		}
		if err := event.RecordFirst(ctx, tx, event.FirstWorkspaceCreated, userID); err != nil {
			return err
		}
		return s.events.Publish(ctx, tx, event.Event{
			WorkspaceID: w.ID, Type: event.WorkspaceCreated, ActorID: userID,
			SubjectType: "workspace", SubjectID: w.ID,
			Changes: map[string]event.Change{"name": {New: w.Name}, "slug": {New: w.Slug}},
		})
	})
	// The availability check can be outdated by now; the unique index decides.
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.ConstraintName == "workspaces_slug_key" {
		return Workspace{}, errSlugTaken
	}
	return w, err
}

// slugAvailability reports whether a slug can be used, and why not.
func (s *Service) slugAvailability(ctx context.Context, slug string) (reason slugReason, available bool, err error) {
	if reason, ok := checkSlug(slug); !ok {
		return reason, false, nil
	}
	var taken bool
	err = s.db.InGlobal(ctx, func(tx pgx.Tx) (err error) {
		taken, err = store.New(tx).SlugTaken(ctx, slug)
		return err
	})
	if taken {
		return slugTaken, false, err
	}
	return "", err == nil, err
}

// forMember returns the workspace if the user belongs to it. A workspace that does
// not exist and one the user is not in give the same answer (INV-1).
func (s *Service) forMember(ctx context.Context, userID uuid.UUID, slug string) (w Workspace, ok bool, err error) {
	if _, ok := checkSlug(slug); !ok {
		return Workspace{}, false, nil
	}
	var row store.GetMemberWorkspaceRow
	err = s.db.InGlobal(ctx, func(tx pgx.Tx) (err error) {
		row, err = store.New(tx).GetMemberWorkspace(ctx, store.GetMemberWorkspaceParams{Slug: slug, UserID: userID})
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return Workspace{}, false, nil
	}
	return Workspace{
		ID: row.ID, Name: row.Name, Slug: row.Slug, CreatedAt: row.CreatedAt, Role: authz.Role(row.Role),
	}, err == nil, err
}

// list returns the user's workspaces, oldest membership first.
func (s *Service) list(ctx context.Context, userID uuid.UUID, cursor string, limit int) (items []Workspace, next string, err error) {
	after, err := httpapi.DecodeCursor(cursor)
	if err != nil {
		return nil, "", err
	}
	var rows []store.ListMemberWorkspacesRow
	err = s.db.InGlobal(ctx, func(tx pgx.Tx) (err error) {
		rows, err = store.New(tx).ListMemberWorkspaces(ctx, store.ListMemberWorkspacesParams{
			UserID: userID, After: after, MaxRows: int32(limit + 1), // one more tells whether there is a next page
		})
		return err
	})
	if err != nil {
		return nil, "", err
	}
	if len(rows) > limit {
		rows = rows[:limit]
		next = httpapi.EncodeCursor(rows[limit-1].MembershipID)
	}
	items = make([]Workspace, len(rows))
	for i, row := range rows {
		items[i] = Workspace{ID: row.ID, Name: row.Name, Slug: row.Slug, CreatedAt: row.CreatedAt, Role: authz.Role(row.Role)}
	}
	return items, next, nil
}
