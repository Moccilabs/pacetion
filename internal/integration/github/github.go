// Package github shows pull requests on work items, and moves work items when their pull requests are
// opened, merged or closed. Every workspace connects a GitHub App of its own (E12).
//
// A webhook is only checked and stored. A job then does what it says, with the same commands that
// people use. It goes by the newest state of the pull request, so webhooks can come twice, late or in
// the wrong order.
package github

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/Moccilabs/pacetion/internal/integration/connection"
	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/event"
	"github.com/Moccilabs/pacetion/internal/platform/export"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/platform/signedid"
	"github.com/Moccilabs/pacetion/internal/platform/tenancy"
)

// provider is what connections, events and webhooks call GitHub. It is stored, so it never changes.
const provider = "github"

// The names of the secrets. Their values never leave this package but to GitHub.
const (
	secretKey     = "private_key"
	secretWebhook = "webhook_secret"
)

// Why a connection has to be connected again.
const (
	// problemSecrets is never stored: it means that this server cannot read them.
	problemSecrets      = "secrets_unreadable"
	problemCredentials  = "credentials_refused"
	problemInstallation = "installation_gone"
)

// Workspaces is what this package needs to know about workspaces and their members.
type Workspaces interface {
	// HoldRoles returns the roles of the users, without those who are not in the workspace.
	// The roles stay as they are until the transaction ends. The error is a 404 when the
	// workspace is gone.
	HoldRoles(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, userIDs ...uuid.UUID) (map[uuid.UUID]authz.Role, error)
	// Lasting returns all workspaces that are not about to be deleted for good.
	Lasting(ctx context.Context, tx pgx.Tx) ([]uuid.UUID, error)
}

// Users is what this package needs to know about accounts.
type Users interface {
	Names(ctx context.Context, tx pgx.Tx, ids []uuid.UUID) (map[uuid.UUID]string, error)
}

// Projects is what this package needs to know about projects. project.Directory explains the methods.
type Projects interface {
	Hold(ctx context.Context, tx pgx.Tx, workspaceID, projectID uuid.UUID) (identifier string, err error)
	Identifiers(ctx context.Context, tx pgx.Tx, workspaceID, projectID uuid.UUID) ([]string, error)
	NamesOf(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, ids []uuid.UUID) (map[uuid.UUID]string, error)
	Statuses(ctx context.Context, tx pgx.Tx, workspaceID, projectID uuid.UUID) (ids []uuid.UUID, first uuid.UUID, err error)
	StatusCategories(ctx context.Context, tx pgx.Tx, workspaceID, projectID uuid.UUID) (map[uuid.UUID]string, error)
	StatusNames(ctx context.Context, tx pgx.Tx, workspaceID, projectID uuid.UUID) (map[uuid.UUID]string, error)
}

// Items is what this package needs to know about work items, and what it does with them.
// workitem.Directory and workitem.Service explain the methods.
type Items interface {
	Numbered(ctx context.Context, tx pgx.Tx, workspaceID, projectID uuid.UUID, numbers []int32) (map[int32]uuid.UUID, error)
	ProjectsOf(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, ids []uuid.UUID) (map[uuid.UUID]uuid.UUID, error)
	MoveByIntegration(ctx context.Context, tx pgx.Tx, id, statusID uuid.UUID, cause event.Event) (moved bool, err error)
}

// Parts are what the service works with.
type Parts struct {
	Connections *connection.Connections
	Signer      *signedid.Signer
	Workspaces  Workspaces
	Users       Users
	Projects    Projects
	Items       Items
	// BaseURL is the address of this installation.
	BaseURL *url.URL
	// TestServer acts as GitHub in tests. It is nil otherwise.
	TestServer *url.URL
}

// Service connects workspaces with GitHub.
type Service struct {
	Parts
	db     *tenancy.DB
	jobs   *river.Client[pgx.Tx]
	events *event.Publisher
	github *client
}

// New returns the service.
func New(db *tenancy.DB, jobs *river.Client[pgx.Tx], parts Parts) *Service {
	return &Service{Parts: parts, db: db, jobs: jobs, events: event.NewPublisher(jobs), github: newClient(parts.TestServer)}
}

// settings is what a connection remembers about GitHub.
type settings struct {
	AppID           string     `json:"app_id,omitempty"`
	AppURL          string     `json:"app_url,omitempty"`
	InstallationID  int64      `json:"installation_id,omitempty"`
	InstallationURL string     `json:"installation_url,omitempty"`
	SyncedAt        *time.Time `json:"synced_at,omitempty"` // when we last asked for the repositories
}

func settingsOf(row connection.Connection) (s settings, err error) {
	return s, json.Unmarshal(row.Settings, &s)
}

func (s settings) saveIn(row *connection.Connection) (err error) {
	row.Settings, err = json.Marshal(s)
	return err
}

// opened is a connection with its secrets.
type opened struct {
	connection.Connection
	settings settings
	secrets  map[string]string
}

// open reads the secrets of a connection. The error wraps secret.ErrUnreadable if this server cannot.
func (s *Service) open(ctx context.Context, tx pgx.Tx, row connection.Connection) (o opened, err error) {
	o.Connection = row
	if o.settings, err = settingsOf(row); err != nil {
		return o, err
	}
	o.secrets, err = s.Connections.Secrets(ctx, tx, row)
	return o, err
}

// mayManage returns a 403 for those who may not change the settings of the workspace.
func mayManage(actor authz.Actor) error {
	if !authz.Can(actor, authz.WorkspaceManage, authz.Resource{WorkspaceID: actor.WorkspaceID}) {
		return httpapi.Forbidden()
	}
	return nil
}

// change runs a command of someone who may manage the workspace. The role may have changed since the
// request started, so it is read again, and stays as it is until the transaction ends. Locks are taken
// in this order: the workspace, projects, the connection, repositories, work items.
func (s *Service) change(ctx context.Context, actor authz.Actor, fn func(tx pgx.Tx) error) error {
	return s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		roles, err := s.Workspaces.HoldRoles(ctx, tx, actor.WorkspaceID, actor.UserID)
		if err != nil {
			return err
		}
		role, ok := roles[actor.UserID]
		if !ok {
			return httpapi.NotFound()
		}
		actor.Role = role
		if err := mayManage(actor); err != nil {
			return err
		}
		return fn(tx)
	})
}

// about returns an event about a connection.
func about(actor authz.Actor, id uuid.UUID, t event.Type, changes map[string]event.Change) event.Event {
	return event.Event{
		WorkspaceID: actor.WorkspaceID, ActorID: actor.UserID, Type: t, SubjectType: "integration", SubjectID: id, SubjectName: "GitHub", Changes: changes,
	}
}

func isNotFound(err error) bool {
	var problem *httpapi.Problem
	return errors.As(err, &problem) && problem.Status == http.StatusNotFound
}

func pointer[T comparable](value T) *T {
	var zero T
	if value == zero {
		return nil
	}
	return &value
}

// RegisterExport adds the tables of this package to the export of a workspace.
func RegisterExport(r *export.Registry) {
	r.Add(
		export.Table{
			Name: "github_repositories", About: "The repositories that the GitHub App of the workspace may read, with the project that each one belongs to.",
			Columns: "id github_id full_name default_branch project_id shared version",
		},
		export.Table{
			Name: "github_status_changes", About: "The status that work items get when a pull request that completes them is opened, merged or closed. Empty ones stand for the default.",
			Columns: "project_id opened_id merged_id closed_id version", Order: "project_id",
		},
		export.Table{
			Name: "github_pull_requests", About: "The pull requests of these repositories, as they were last known. author is a login at GitHub.",
			Columns: "id repository_id number title state author url github_updated_at",
		},
		export.Table{
			Name: "github_pull_request_links", About: "Which pull request names which work item, and whether it completes it.",
			Columns: "pull_request_id work_item_id completes", Order: "pull_request_id, work_item_id",
		},
	)
	r.LeaveOut("github_applied_states", "Only keeps a pull request from moving a work item twice. The history of the work item has the move.")
	r.LeaveOut("github_deliveries", "A log of the webhooks of the last 30 days. What they changed is in the other files.")
}
