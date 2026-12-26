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
	"github.com/Moccilabs/pacetion/internal/platform/quota"
	"github.com/Moccilabs/pacetion/internal/platform/storage"
	"github.com/Moccilabs/pacetion/internal/platform/tenancy"
	"github.com/Moccilabs/pacetion/internal/platform/timezone"
	"github.com/Moccilabs/pacetion/internal/workspace/store"
)

// Users is what this module needs to know about accounts. Every method runs inside
// the transaction of the caller.
type Users interface {
	// Email returns the normalized address of one account.
	Email(ctx context.Context, tx pgx.Tx, id uuid.UUID) (string, error)
	// IDsByEmail finds accounts by normalized address and leaves out unknown ones.
	IDsByEmail(ctx context.Context, tx pgx.Tx, emails []string) (map[string]uuid.UUID, error)
	// HasOpen tells whether somebody can still use one of the accounts.
	HasOpen(ctx context.Context, tx pgx.Tx, ids []uuid.UUID) (bool, error)
	// CountOpen counts the accounts that somebody can still use.
	CountOpen(ctx context.Context, tx pgx.Tx, ids []uuid.UUID) (int64, error)
	Names(ctx context.Context, tx pgx.Tx, ids []uuid.UUID) (map[uuid.UUID]string, error)
}

// Projects is what this module needs to know about projects. Every method runs inside the
// transaction of the caller.
type Projects interface {
	// WithAccess returns the actor with the projects they may see and lead.
	WithAccess(ctx context.Context, tx pgx.Tx, actor authz.Actor) (authz.Actor, error)
	// RoleChanged is called when a member gets another role.
	RoleChanged(ctx context.Context, tx pgx.Tx, actor authz.Actor, userID uuid.UUID, role authz.Role) error
	// MemberLeaves is called before a membership ends.
	MemberLeaves(ctx context.Context, tx pgx.Tx, actor authz.Actor, userID uuid.UUID) error
}

// Service manages workspaces.
type Service struct {
	db       *tenancy.DB
	jobs     *river.Client[pgx.Tx]
	events   *event.Publisher
	users    Users
	projects Projects
	links    *Links
	// sendsEmail tells whether new invites go out by email. Without it, people copy the links.
	sendsEmail bool
	files      *storage.Store
	limits     *quota.Limits
}

// New returns the service. jobs must know the jobs from AddJobs.
func New(db *tenancy.DB, jobs *river.Client[pgx.Tx], users Users, projects Projects, links *Links, sendsEmail bool, files *storage.Store, limits *quota.Limits) *Service {
	s := &Service{db: db, jobs: jobs, events: event.NewPublisher(jobs), users: users, projects: projects, links: links, sendsEmail: sendsEmail, files: files, limits: limits}
	limits.Count(quota.Seats, s.countSeats)
	return s
}

// Workspace is a workspace as one of its members sees it.
type Workspace struct {
	ID          uuid.UUID
	Name        string
	Slug        string
	Description string
	Timezone    string // an IANA name
	WeekStart   string
	LogoID      *uuid.UUID
	Version     int32 // of the settings
	CreatedAt   time.Time
	Role        authz.Role // of the member who asked
}

func fromRow(row store.Workspace, role authz.Role) Workspace {
	return Workspace{
		ID: row.ID, Name: row.Name, Slug: row.Slug, Description: row.Description, Timezone: row.Timezone,
		WeekStart: row.WeekStart, LogoID: row.LogoID, Version: row.Version, CreatedAt: row.CreatedAt, Role: role,
	}
}

var (
	errSlugTaken = httpapi.NewProblem(http.StatusConflict, "slug_taken", "This URL is already taken.")
	errEmptyName = &huma.ErrorDetail{Location: "body.name", Message: "enter a name"}
	errTimezone  = &huma.ErrorDetail{Location: "body.timezone", Message: "choose a timezone from the list"}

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
	Timezone string // optional
}

// Create makes a workspace with the user as its owner.
func (s *Service) Create(ctx context.Context, userID uuid.UUID, in CreateInput) (Workspace, error) {
	name := strings.TrimSpace(in.Name)
	var problems []error
	if name == "" {
		problems = append(problems, errEmptyName)
	}
	if err := slugProblem(in.Slug); err != nil {
		problems = append(problems, err)
	}
	// The browser chose it, not the user, and may know names that this server does not.
	if !timezone.Valid(in.Timezone) {
		in.Timezone = timezone.UTC
	}
	if len(problems) > 0 {
		return Workspace{}, huma.Error422UnprocessableEntity("Check the highlighted fields.", problems...)
	}

	id, err := uuid.NewV7()
	if err != nil {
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

	var row store.Workspace
	err = s.db.InWorkspace(ctx, id, func(tx pgx.Tx) (err error) {
		if row, err = s.add(ctx, tx, userID, store.CreateWorkspaceParams{
			ID: id, Name: name, Slug: in.Slug, TeamSize: teamSize, UseCases: useCases, Timezone: in.Timezone,
		}); err != nil {
			return err
		}
		return event.RecordFirst(ctx, tx, event.FirstWorkspaceCreated, userID)
	})
	return fromRow(row, authz.Owner), explainSlugTaken(err)
}

// add stores a new workspace with its owner. tx is inside the workspace.
func (s *Service) add(ctx context.Context, tx pgx.Tx, ownerID uuid.UUID, in store.CreateWorkspaceParams) (row store.Workspace, err error) {
	membershipID, err := uuid.NewV7()
	if err != nil {
		return row, err
	}
	q := store.New(tx)
	if row, err = q.CreateWorkspace(ctx, in); err != nil {
		return row, err
	}
	if err := q.CreateMembership(ctx, store.CreateMembershipParams{ID: membershipID, WorkspaceID: in.ID, UserID: ownerID, Role: string(authz.Owner)}); err != nil {
		return row, err
	}
	return row, s.events.Publish(ctx, tx, event.Event{
		WorkspaceID: in.ID, Type: event.WorkspaceCreated, ActorID: ownerID, SubjectType: "workspace", SubjectID: in.ID, SubjectName: in.Name,
		Changes: map[string]event.Change{"name": {New: in.Name}, "slug": {New: in.Slug}},
	})
}

// slugProblem returns what is wrong with a slug, as far as it can be known without the database.
func slugProblem(slug string) error {
	if reason, ok := checkSlug(slug); !ok {
		return &huma.ErrorDetail{Location: "body.slug", Message: slugMessages[reason]}
	}
	return nil
}

// explainSlugTaken recognizes the error of the unique index. Only the index decides,
// because the answer of slugAvailability can be outdated by now.
func explainSlugTaken(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.ConstraintName == "workspaces_slug_key" {
		return errSlugTaken
	}
	return err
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
// not exist, one that is archived and one the user is not in give the same answer (INV-1).
func (s *Service) forMember(ctx context.Context, userID uuid.UUID, slug string) (w Workspace, ok bool, err error) {
	// A workspace may have got its name before a later release reserved it.
	if reason, _ := checkSlug(slug); reason == slugInvalid {
		return Workspace{}, false, nil
	}
	var row store.GetMemberWorkspaceRow
	err = s.db.ReadGlobal(func(q tenancy.Querier) (err error) {
		row, err = store.New(q).GetMemberWorkspace(ctx, store.GetMemberWorkspaceParams{Slug: slug, UserID: userID})
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return Workspace{}, false, nil
	}
	return fromRow(row.Workspace, authz.Role(row.Role)), err == nil, err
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
		items[i] = fromRow(row.Workspace, authz.Role(row.Role))
	}
	return items, next, nil
}
