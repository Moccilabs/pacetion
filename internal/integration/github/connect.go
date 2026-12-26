package github

import (
	"context"
	"crypto/rsa"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/integration/connection"
	"github.com/Moccilabs/pacetion/internal/integration/github/store"
	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/event"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/platform/secret"
)

const (
	// installPurpose is what the signed state is for that GitHub sends back.
	installPurpose = "github installation"
	// installTime is how long somebody may take to choose the repositories.
	installTime = time.Hour
	// minKeyBits is what Go still signs with. GitHub makes keys of 2048 bits.
	minKeyBits = 1024
)

var (
	errAppID      = &huma.ErrorDetail{Location: "body.app_id", Message: "GitHub knows no app with this ID"}
	errPrivateKey = &huma.ErrorDetail{Location: "body.private_key", Message: "GitHub doesn't accept this key for the app. Generate a new one there"}
	errNoKey      = &huma.ErrorDetail{Location: "body.private_key", Message: "paste the whole file, from BEGIN to END PRIVATE KEY"}
	errNoSecret   = &huma.ErrorDetail{Location: "body.webhook_secret", Message: "enter the secret that you gave GitHub"}
	errPermission = &huma.ErrorDetail{Location: "body.app_id", Message: "this app needs read access to pull requests, and the event Pull request"}

	errUnreachable = httpapi.NewProblem(http.StatusServiceUnavailable, "github_unreachable",
		"GitHub doesn't answer. Nothing was saved. Try again in a minute.")
	errState = httpapi.NewProblem(http.StatusForbidden, "github_state_refused",
		"This installation was not started from here, or it took too long. Start again.")
	errInstallation = httpapi.NewProblem(http.StatusConflict, "github_installation_missing",
		"GitHub knows no such installation of this app. Start again.")
	errConflict = httpapi.NewProblem(http.StatusConflict, "version_conflict",
		"Someone else changed this in the meantime. Look at the latest version and try again.")
)

func invalid(problems ...error) error {
	return huma.Error422UnprocessableEntity("Check the highlighted fields.", problems...)
}

// View is a connection as those see it who manage the workspace. It never has a secret in it.
type View struct {
	connection.Connection
	settings    settings
	HasSecrets  bool
	Problem     string // a code, or empty
	ConnectedBy string // a name, or empty when the account is gone
}

// state says whether the connection works.
func (v View) state() string {
	switch {
	case v.ConnectedAt == nil:
		return "draft"
	case v.Problem != "":
		return "reconnect"
	}
	return "connected"
}

func (s *Service) view(ctx context.Context, tx pgx.Tx, row connection.Connection) (View, error) {
	v := View{Connection: row}
	o, err := s.open(ctx, tx, row)
	if row.Problem != nil {
		v.Problem = *row.Problem
	}
	switch {
	case errors.Is(err, secret.ErrUnreadable):
		slog.WarnContext(ctx, "the connection with GitHub has to be made again: PACETION_SECRET_KEY has changed", "connection_id", row.ID)
		v.Problem = problemSecrets
	case err != nil:
		return v, err
	default:
		v.HasSecrets = o.secrets[secretKey] != "" && o.secrets[secretWebhook] != ""
	}
	v.settings = o.settings
	if row.ConnectedBy != nil {
		names, err := s.Users.Names(ctx, tx, []uuid.UUID{*row.ConnectedBy})
		if err != nil {
			return v, err
		}
		v.ConnectedBy = names[*row.ConnectedBy]
	}
	return v, nil
}

// prepare returns the connection, and makes a draft if there is none. A draft has no event: nothing
// is connected yet, and it only holds the address for webhooks, which GitHub asks for first.
func (s *Service) prepare(ctx context.Context, actor authz.Actor) (v View, err error) {
	err = s.change(ctx, actor, func(tx pgx.Tx) error {
		row, err := s.Connections.Prepare(ctx, tx, actor.WorkspaceID, provider)
		if err != nil {
			return err
		}
		v, err = s.view(ctx, tx, row)
		return err
	})
	return v, err
}

// get returns the connection, or a 404 when nobody has opened the form yet.
func (s *Service) get(ctx context.Context, actor authz.Actor) (v View, err error) {
	if err := mayManage(actor); err != nil {
		return v, err
	}
	err = s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		row, err := s.Connections.Get(ctx, tx, actor.WorkspaceID, provider)
		if err != nil {
			return err
		}
		v, err = s.view(ctx, tx, row)
		return err
	})
	return v, err
}

// list returns the state of every service that can be connected.
func (s *Service) list(ctx context.Context, actor authz.Actor) (state string, err error) {
	v, err := s.get(ctx, actor)
	if isNotFound(err) {
		return "draft", nil
	}
	return v.state(), err
}

type credentials struct {
	AppID, PrivateKey, WebhookSecret string
	Version                          int32
}

// saveApp checks the app at GitHub and stores its secrets. installURL is where the person chooses the
// repositories next; it is empty when the app is installed already.
func (s *Service) saveApp(ctx context.Context, user httpapi.User, actor authz.Actor, in credentials) (v View, installURL string, err error) {
	before, err := s.get(ctx, actor)
	if err != nil {
		return v, "", err
	}
	if before.Version != in.Version {
		return v, "", errConflict
	}
	in.AppID, in.PrivateKey, in.WebhookSecret = strings.TrimSpace(in.AppID), strings.TrimSpace(in.PrivateKey), strings.TrimSpace(in.WebhookSecret)
	if in.WebhookSecret == "" {
		return v, "", invalid(errNoSecret)
	}
	a, err := openApp(in.AppID, in.PrivateKey)
	if err != nil || !signs(a.key) {
		return v, "", invalid(errNoKey)
	}
	// Nothing waits for GitHub inside a transaction.
	info, err := s.github.app(ctx, a)
	switch {
	case errors.Is(err, errGone):
		return v, "", invalid(errAppID)
	case errors.Is(err, errCredentials):
		return v, "", invalid(errPrivateKey)
	case err != nil:
		slog.WarnContext(ctx, "cannot check a GitHub App", "error", err)
		return v, "", errUnreachable
	}
	if info.Permissions["pull_requests"] == "" || !slices.Contains(info.Events, "pull_request") {
		return v, "", invalid(errPermission)
	}
	next := settings{AppID: in.AppID, AppURL: info.URL}
	installed := installation{}
	if before.settings.AppID == in.AppID && before.settings.InstallationID != 0 {
		installed, err = s.github.installation(ctx, a, before.settings.InstallationID)
		if err != nil && !errors.Is(err, errGone) {
			return v, "", errUnreachable
		}
		if err == nil && installed.SuspendedAt == nil {
			next.InstallationID, next.InstallationURL, next.SyncedAt = installed.ID, installed.URL, before.settings.SyncedAt
		}
	}
	err = s.change(ctx, actor, func(tx pgx.Tx) error {
		row, err := s.Connections.Lock(ctx, tx, actor.WorkspaceID, provider)
		if err != nil {
			return err
		}
		if row.ID != before.ID || row.Version != in.Version {
			return errConflict
		}
		if err := s.Connections.SaveSecrets(ctx, tx, row, map[string]string{secretKey: in.PrivateKey, secretWebhook: in.WebhookSecret}); err != nil {
			return err
		}
		wasConnected := row.ConnectedAt != nil
		if next.InstallationID == 0 {
			row.Account, row.ConnectedAt, row.ConnectedBy = nil, nil, nil
		}
		row.Problem = nil
		row.Version++
		if err := next.saveIn(&row); err != nil {
			return err
		}
		if row, err = s.Connections.Save(ctx, tx, row); err != nil {
			return err
		}
		if wasConnected {
			// What somebody types in before that is no change of anything that works.
			if err := s.events.Publish(ctx, tx, about(actor, row.ID, event.IntegrationUpdated, map[string]event.Change{
				"app_id": {Old: before.settings.AppID, New: in.AppID}, secretKey: {}, secretWebhook: {},
			})); err != nil {
				return err
			}
		}
		if row.ConnectedAt != nil {
			if err := s.syncLater(ctx, tx, row); err != nil {
				return err
			}
		}
		v, err = s.view(ctx, tx, row)
		return err
	})
	if err != nil {
		return v, "", err
	}
	if v.ConnectedAt == nil {
		started, err := uuid.NewV7() // it has the time in it
		if err != nil {
			return v, "", err
		}
		state := s.Signer.Token(installPurpose, v.ID, user.SessionID, started)
		installURL = strings.TrimSuffix(v.settings.AppURL, "/") + "/installations/new?" + url.Values{"state": {state}}.Encode()
	}
	return v, installURL, nil
}

func signs(key *rsa.PrivateKey) bool { return key.N.BitLen() >= minKeyBits }

// install finishes the connection when GitHub sends the person back. The state proves that the same
// session started it in the same workspace, a short time ago. Without a state, somebody has changed an
// installation that is connected already.
func (s *Service) install(ctx context.Context, user httpapi.User, actor authz.Actor, installationID int64, state string) (v View, err error) {
	if err := mayManage(actor); err != nil {
		return v, err
	}
	var o opened
	err = s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		row, err := s.Connections.Get(ctx, tx, actor.WorkspaceID, provider)
		if err != nil {
			return err
		}
		o, err = s.open(ctx, tx, row)
		return err
	})
	switch {
	case isNotFound(err), errors.Is(err, secret.ErrUnreadable):
		return v, errState
	case err != nil:
		return v, err
	}
	known := o.ConnectedAt != nil && o.settings.InstallationID == installationID
	if state != "" || !known {
		ids, ok := s.Signer.Parse(installPurpose, state, 3)
		if !ok || ids[0] != o.ID || ids[1] != user.SessionID || time.Since(time.Unix(ids[2].Time().UnixTime())) > installTime {
			return v, errState
		}
	}
	a, err := openApp(o.settings.AppID, o.secrets[secretKey])
	if err != nil {
		return v, errState
	}
	i, err := s.github.installation(ctx, a, installationID)
	switch {
	case errors.Is(err, errGone), errors.Is(err, errCredentials):
		return v, errInstallation
	case err != nil:
		slog.WarnContext(ctx, "cannot look up an installation at GitHub", "error", err)
		return v, errUnreachable
	}
	err = s.change(ctx, actor, func(tx pgx.Tx) error {
		row, err := s.Connections.Lock(ctx, tx, actor.WorkspaceID, provider)
		if err != nil {
			return err
		}
		if row.ID != o.ID || row.Version != o.Version {
			return errConflict
		}
		if !known {
			now := time.Now()
			row.Account, row.ConnectedBy, row.ConnectedAt, row.Problem = pointer(i.Account.Login), &actor.UserID, &now, nil
			row.Version++
			next := settings{AppID: o.settings.AppID, AppURL: o.settings.AppURL, InstallationID: i.ID, InstallationURL: i.URL}
			if err := next.saveIn(&row); err != nil {
				return err
			}
			if row, err = s.Connections.Save(ctx, tx, row); err != nil {
				return err
			}
			if err := s.events.Publish(ctx, tx, about(actor, row.ID, event.IntegrationConnected, map[string]event.Change{
				"provider": {New: provider}, "account": {New: i.Account.Login}, "app_id": {New: next.AppID},
			})); err != nil {
				return err
			}
		}
		if err := s.syncLater(ctx, tx, row); err != nil {
			return err
		}
		v, err = s.view(ctx, tx, row)
		return err
	})
	return v, err
}

// disconnect deletes the secrets, the address for webhooks, their log and what was decided about the
// projects. Links stay, and with them the repositories that they come from.
func (s *Service) disconnect(ctx context.Context, actor authz.Actor) error {
	return s.change(ctx, actor, func(tx pgx.Tx) error {
		row, err := s.Connections.Lock(ctx, tx, actor.WorkspaceID, provider)
		if err != nil {
			return err
		}
		if err := s.Connections.Delete(ctx, tx, row); err != nil {
			return err
		}
		q := store.New(tx)
		if err := errors.Join(
			q.DeleteUnusedRepositories(ctx, actor.WorkspaceID), q.ReleaseRepositories(ctx, actor.WorkspaceID), q.DeleteStatusChanges(ctx, actor.WorkspaceID),
		); err != nil {
			return err
		}
		if row.ConnectedAt == nil {
			return nil // a draft: nothing was connected
		}
		var account any
		if row.Account != nil {
			account = *row.Account
		}
		return s.events.Publish(ctx, tx, about(actor, row.ID, event.IntegrationDisconnected, map[string]event.Change{"provider": {Old: provider}, "account": {Old: account}}))
	})
}
