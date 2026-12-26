package slack

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/integration/connection"
	"github.com/Moccilabs/pacetion/internal/integration/slack/store"
	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/event"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
)

var (
	errNoBotToken   = &huma.ErrorDetail{Location: "body.bot_token", Message: "Paste the Bot User OAuth Token. It starts with xoxb-"}
	errTokenRefused = &huma.ErrorDetail{Location: "body.bot_token", Message: "Slack doesn't accept this token. Copy it again from the page of the app"}

	errUnreachable = httpapi.NewProblem(http.StatusServiceUnavailable, "slack_unreachable",
		"Slack doesn't answer. Try again in a minute.")
	errBusy = httpapi.NewProblem(http.StatusServiceUnavailable, "slack_busy",
		"Slack wants a pause. Try again in a minute.")
	errReconnect = httpapi.NewProblem(http.StatusConflict, "slack_reconnect",
		"Slack no longer accepts the token. Paste a new one to connect again.")
	errNotInSlack = httpapi.NewProblem(http.StatusConflict, "slack_not_matched",
		"Slack knows nobody with your email address, so there is nobody to send the message to.")
	errNotDelivered = httpapi.NewProblem(http.StatusServiceUnavailable, "slack_not_delivered",
		"Slack did not take the message. Try again in a minute.")
	errMaybeSent = httpapi.NewProblem(http.StatusServiceUnavailable, "slack_unclear",
		"Slack didn't say whether the message has arrived. Look there before you try again.")
)

// View is a connection as those see it who manage the workspace. It never has the token in it.
type View struct {
	connection.Connection
	settings    settings
	Problem     string // a code, or empty
	ConnectedBy string // a name, or empty when the account is gone
}

func (s *Service) view(ctx context.Context, tx pgx.Tx, row connection.Connection) (v View, err error) {
	v.Connection = row
	if v.settings, err = settingsOf(row); err != nil {
		return v, err
	}
	_, err = s.Connections.Secrets(ctx, tx, row)
	if v.Problem, err = connection.Problem(ctx, row, err); err != nil {
		return v, err
	}
	if row.ConnectedBy != nil {
		names, err := s.Users.Names(ctx, tx, []uuid.UUID{*row.ConnectedBy})
		if err != nil {
			return v, err
		}
		v.ConnectedBy = names[*row.ConnectedBy]
	}
	return v, nil
}

// get returns the connection. Without one it is a draft of version 0.
func (s *Service) get(ctx context.Context, actor authz.Actor) (v View, err error) {
	if err := connection.MayManage(actor); err != nil {
		return v, err
	}
	err = s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		row, err := s.Connections.Get(ctx, tx, actor.WorkspaceID, provider)
		if connection.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		v, err = s.view(ctx, tx, row)
		return err
	})
	return v, err
}

// saveToken checks a token at Slack and stores it. It connects Slack, connects it again, or replaces
// the token of a connection that works.
func (s *Service) saveToken(ctx context.Context, actor authz.Actor, token string, seen connection.Seen) (v View, err error) {
	before, err := s.get(ctx, actor)
	if err != nil {
		return v, err
	}
	if !seen.IsLatest(before.Connection) {
		return v, connection.ErrConflict
	}
	if token = strings.TrimSpace(token); !strings.HasPrefix(token, "xoxb-") || strings.ContainsAny(token, " \t\r\n") {
		return v, connection.Invalid(errNoBotToken)
	}
	// Nothing waits for Slack inside a transaction.
	who, err := s.slack.whoIs(ctx, token)
	if err := s.cannotCheck(ctx, err); err != nil {
		return v, err
	}
	if who.BotID == "" {
		return v, connection.Invalid(errNoBotToken)
	}
	if len(who.Missing) > 0 {
		return v, connection.Invalid(&huma.ErrorDetail{Location: "body.bot_token", Message: "This token lacks " + strings.Join(who.Missing, ", ") + ". Add it to the app, and install the app again"})
	}
	err = connection.Change(ctx, s.db, s.Workspaces, actor, func(tx pgx.Tx) error {
		row, err := s.Connections.Lock(ctx, tx, actor.WorkspaceID, provider)
		if connection.IsNotFound(err) && before.Version == 0 {
			// Whoever else does the same at this moment comes first, or waits here.
			if row, err = s.Connections.Prepare(ctx, tx, actor.WorkspaceID, provider); err == nil && row.ConnectedAt != nil {
				return connection.ErrConflict
			}
		} else if err == nil && (row.ID != before.ID || row.Version != before.Version) {
			return connection.ErrConflict
		}
		if err != nil {
			return err
		}
		old, err := settingsOf(row)
		if err != nil {
			return err
		}
		if err := s.Connections.SaveSecrets(ctx, tx, row, map[string]string{secretToken: token}); err != nil {
			return err
		}
		q := store.New(tx)
		isNew := old.TeamID != who.TeamID // also another Slack workspace, where the people are others
		var oldAccount any
		if row.Account != nil {
			oldAccount = *row.Account
		}
		if isNew {
			err = q.ForgetPeople(ctx, row.WorkspaceID)
		} else {
			err = q.ForgetConversations(ctx, row.WorkspaceID)
		}
		if err != nil {
			return err
		}
		if isNew || before.Problem != "" || row.Problem != nil {
			// Only what happens from now on goes out.
			if err := s.Drop(ctx, tx, row.WorkspaceID); err != nil {
				return err
			}
		}
		now := time.Now()
		row.Account, row.ConnectedBy, row.ConnectedAt, row.Problem = &who.Account, &actor.UserID, &now, nil
		row.Version++
		if err := (settings{TeamID: who.TeamID}).saveIn(&row); err != nil {
			return err
		}
		if row, err = s.Connections.Save(ctx, tx, row); err != nil {
			return err
		}
		e := about(actor, row.ID, event.IntegrationUpdated, map[string]event.Change{secretToken: {}})
		if isNew {
			e = about(actor, row.ID, event.IntegrationConnected, map[string]event.Change{"provider": {New: provider}, "account": {Old: oldAccount, New: who.Account}})
		}
		if err := s.events.Publish(ctx, tx, e); err != nil {
			return err
		}
		if err := s.matchLater(ctx, tx, row); err != nil {
			return err
		}
		v, err = s.view(ctx, tx, row)
		return err
	})
	return v, err
}

// cannotCheck returns what somebody is told whose token could not be checked.
func (s *Service) cannotCheck(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}
	if problem, ok := problemOf(err); ok && problem == problemToken {
		return connection.Invalid(errTokenRefused)
	}
	if isRefusal(err, "not_allowed_token_type") {
		return connection.Invalid(errNoBotToken)
	}
	slog.WarnContext(ctx, "cannot check a token at Slack", "error", err)
	if _, ok := after(err); ok {
		return errBusy
	}
	return errUnreachable
}

// disconnect deletes the token and who the members are in Slack. What waits is never sent.
func (s *Service) disconnect(ctx context.Context, actor authz.Actor) error {
	return connection.Change(ctx, s.db, s.Workspaces, actor, func(tx pgx.Tx) error {
		row, err := s.Connections.Lock(ctx, tx, actor.WorkspaceID, provider)
		if err != nil {
			return err
		}
		if err := s.Connections.Delete(ctx, tx, row); err != nil {
			return err
		}
		if err := s.Drop(ctx, tx, row.WorkspaceID); err != nil {
			return err
		}
		var account any
		if row.Account != nil {
			account = *row.Account
		}
		return s.events.Publish(ctx, tx, about(actor, row.ID, event.IntegrationDisconnected, map[string]event.Change{"provider": {Old: provider}, "account": {Old: account}}))
	})
}
