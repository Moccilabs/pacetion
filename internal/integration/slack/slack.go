// Package slack takes notifications to people as direct messages. Every workspace connects a Slack
// app of its own with a bot token, and people are found by their email address (E13).
//
// Who is notified of what is not decided here but in internal/notify. This package only sends, keeps
// to the limits of Slack, and notices when the token no longer works.
package slack

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/url"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/Moccilabs/pacetion/internal/integration/connection"
	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/event"
	"github.com/Moccilabs/pacetion/internal/platform/export"
	"github.com/Moccilabs/pacetion/internal/platform/tenancy"
)

// provider is what connections and events call Slack. It is stored, so it never changes.
const provider = "slack"

// secretToken is the name of the only secret. It leaves this package only to Slack.
const secretToken = "bot_token"

// Why a connection has to be connected again. See also connection.ProblemSecrets.
const (
	problemToken      = "token_refused"
	problemPermission = "permission_missing"
)

// Workspaces is what this package needs to know about workspaces and their members.
type Workspaces interface {
	connection.Roles
	// About returns the name and the part of the URL of a workspace. ok is false when it is archived.
	About(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID) (name, slug, timezone string, ok bool, err error)
	// Lasting returns all workspaces that are not about to be deleted for good.
	Lasting(ctx context.Context, tx pgx.Tx) ([]uuid.UUID, error)
}

// Users is what this package needs to know about accounts.
type Users interface {
	Names(ctx context.Context, tx pgx.Tx, ids []uuid.UUID) (map[uuid.UUID]string, error)
	// Contact returns the address of an account, or nothing without the account.
	Contact(ctx context.Context, tx pgx.Tx, id uuid.UUID) (email, timezone string, err error)
}

// Person is a member of the workspace, and whether Slack knows them.
type Person struct {
	ID          uuid.UUID
	Name, Email string
	// LookedUp is false until Slack was asked about this address.
	LookedUp, Matched bool
}

// People finds members together with what Slack knows of them.
type People interface {
	// Everyone returns the addresses of all members.
	Everyone(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID) (map[uuid.UUID]string, error)
	// SlackPeople returns the next members by name. after is the last one of the page before, or nil.
	SlackPeople(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, after *uuid.UUID, limit int) ([]Person, error)
}

// Parts are what the service works with.
type Parts struct {
	Connections *connection.Connections
	Workspaces  Workspaces
	Users       Users
	People      People
	// Drop gives up on the messages of a workspace that wait. The connection that they were meant
	// for has ended.
	Drop func(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID) error
	// BaseURL is the address of this installation.
	BaseURL *url.URL
	// TestServer acts as Slack in tests. It is nil otherwise.
	TestServer *url.URL
}

// Service connects workspaces with Slack.
type Service struct {
	Parts
	db     *tenancy.DB
	jobs   *river.Client[pgx.Tx]
	events *event.Publisher
	slack  *client
	pace   *pace
}

// New returns the service.
func New(db *tenancy.DB, jobs *river.Client[pgx.Tx], parts Parts) *Service {
	return &Service{Parts: parts, db: db, jobs: jobs, events: event.NewPublisher(jobs), slack: newClient(parts.TestServer), pace: newPace()}
}

// settings is what a connection remembers about Slack.
type settings struct {
	TeamID    string     `json:"team_id,omitempty"`
	MatchedAt *time.Time `json:"matched_at,omitempty"` // when we last asked for everyone; empty while a job does
	FailedAt  *time.Time `json:"failed_at,omitempty"`  // since when Slack refuses the token
}

func settingsOf(row connection.Connection) (s settings, err error) {
	return s, json.Unmarshal(row.Settings, &s)
}

func (s settings) saveIn(row *connection.Connection) (err error) {
	row.Settings, err = json.Marshal(s)
	return err
}

// opened is a connection with its token.
type opened struct {
	connection.Connection
	token string
}

// open returns the connection of a workspace. ok is false when it does not work: there is none, or
// somebody has to connect it again.
func (s *Service) open(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID) (o opened, ok bool, err error) {
	o.Connection, err = s.Connections.Get(ctx, tx, workspaceID, provider)
	if connection.IsNotFound(err) {
		return o, false, nil
	}
	if err != nil {
		return o, false, err
	}
	secrets, err := s.Connections.Secrets(ctx, tx, o.Connection)
	problem, err := connection.Problem(ctx, o.Connection, err)
	o.token = secrets[secretToken] // empty if somebody disconnects at this moment
	return o, err == nil && o.token != "" && connection.StateOf(o.Connection, problem) == connection.StateConnected, err
}

// problemOf returns why a connection has to be made again, if Slack said so.
func problemOf(err error) (problem string, ok bool) {
	switch {
	case isRefusal(err, "missing_scope", "no_permission", "not_allowed_token_type"):
		return problemPermission, true
	case isRefusal(err, "invalid_auth", "not_authed", "token_revoked", "token_expired", "account_inactive", "ekm_access_denied",
		"team_access_not_granted", "accesslimited", "access_denied"):
		return problemToken, true
	}
	return "", false
}

// verdict is what a refusal by Slack says about a connection.
type verdict int

const (
	unrelated verdict = iota // it is not about the token
	refused                  // somebody has to connect again
	renewed                  // only the old token was refused: the same Slack is connected with a new one
	replaced                 // the connection has ended, or is with another Slack
)

// fail stores that Slack refuses the token, if that is why something went wrong. Nothing is sent from
// then on, and what waits is dropped. The page says so until somebody connects Slack again. If the
// token is no longer the one of the connection, nothing is stored.
func (s *Service) fail(ctx context.Context, o opened, cause error) (v verdict, err error) {
	problem, ok := problemOf(cause)
	if !ok {
		return unrelated, nil
	}
	before, err := settingsOf(o.Connection)
	if err != nil {
		return refused, err
	}
	v = refused
	err = s.db.InWorkspace(ctx, o.WorkspaceID, func(tx pgx.Tx) error {
		row, err := s.Connections.Lock(ctx, tx, o.WorkspaceID, provider)
		if connection.IsNotFound(err) {
			v = replaced
			return nil
		}
		if err != nil {
			return err
		}
		known, err := settingsOf(row)
		if err != nil {
			return err
		}
		switch {
		case row.ID != o.ID || known.TeamID != before.TeamID:
			v = replaced
			return nil
		case row.Version != o.Version:
			v = renewed
			return nil
		case row.Problem != nil:
			return nil // it is known already
		}
		slog.WarnContext(ctx, "Slack has to be connected again", "connection_id", row.ID, "error", cause)
		now := time.Now()
		known.FailedAt, row.Problem = &now, &problem
		if err := known.saveIn(&row); err != nil {
			return err
		}
		if _, err := s.Connections.Save(ctx, tx, row); err != nil {
			return err
		}
		if err := s.Drop(ctx, tx, row.WorkspaceID); err != nil {
			return err
		}
		return s.synced(ctx, tx, row)
	})
	return v, err
}

// synced tells open pages that something is new which nobody did.
func (s *Service) synced(ctx context.Context, tx pgx.Tx, row connection.Connection) error {
	return s.events.Publish(ctx, tx, about(authz.Actor{WorkspaceID: row.WorkspaceID}, row.ID, event.IntegrationSynced, map[string]event.Change{"provider": {New: provider}}))
}

// about returns an event about a connection.
func about(actor authz.Actor, id uuid.UUID, t event.Type, changes map[string]event.Change) event.Event {
	return event.Event{
		WorkspaceID: actor.WorkspaceID, ActorID: actor.UserID, Type: t, SubjectType: "integration", SubjectID: id, SubjectName: "Slack", Changes: changes,
	}
}

// Directory answers questions of other modules about the connection, inside their transactions.
type Directory struct{ Connections *connection.Connections }

// Slack returns the name of the Slack workspace that is connected, or "", and whether messages can go
// there. That is the same that those see who manage the workspace.
func (d Directory) Slack(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID) (account string, works bool, err error) {
	row, err := d.Connections.Get(ctx, tx, workspaceID, provider)
	if connection.IsNotFound(err) {
		return "", false, nil
	}
	if err != nil || row.ConnectedAt == nil || row.Account == nil {
		return "", false, err
	}
	_, err = d.Connections.Secrets(ctx, tx, row)
	problem, err := connection.Problem(ctx, row, err)
	return *row.Account, connection.StateOf(row, problem) == connection.StateConnected, err
}

// Consumer looks up new members at Slack.
func Consumer(connections *connection.Connections) event.Consumer {
	return event.Consumer{
		Name: "slack.people", Wants: func(t event.Type, _ bool) bool { return t == event.MemberJoined },
		Handle: func(ctx context.Context, tx pgx.Tx, e event.Event) error {
			_, works, err := Directory{connections}.Slack(ctx, tx, e.WorkspaceID)
			if err != nil || !works {
				return err
			}
			_, err = river.ClientFromContext[pgx.Tx](ctx).InsertTx(ctx, tx, findArgs{WorkspaceID: e.WorkspaceID, UserID: e.SubjectID}, nil)
			return err
		},
	}
}

// RegisterExport adds the tables of this package to the export of a workspace.
func RegisterExport(r *export.Registry) {
	r.Add(export.Table{
		Name: "slack_people", About: "Who the members are in Slack, by the email address that was looked up. slack_id is empty for those whom Slack does not know.",
		Columns: "user_id connection_id email slack_id conversation", Order: "user_id",
	})
}
