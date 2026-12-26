package slack

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"

	"github.com/Moccilabs/pacetion/internal/integration/connection"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
)

type slackBody struct {
	State        string     `json:"state" enum:"draft,connected,reconnect" doc:"draft: not connected. reconnect: it no longer works, and problem says why."`
	Problem      string     `json:"problem,omitempty" enum:"secrets_unreadable,token_refused,permission_missing" doc:"secrets_unreadable: this server has another PACETION_SECRET_KEY than when the token was saved. token_refused: Slack no longer accepts the token. permission_missing: the app has lost a permission."`
	ProblemSince *time.Time `json:"problem_since,omitempty" doc:"Since when nobody gets a message. Missing when nobody knows."`
	Version      int32      `json:"version" doc:"Send it along when you save a token. 0 until the first one."`
	ConnectionID *uuid.UUID `json:"connection_id,omitempty" doc:"Another one after somebody has disconnected and connected again. Send it along when you save a token. Missing until the first one."`
	Account      string     `json:"account" example:"acme.slack.com" doc:"Empty until it is connected."`
	ConnectedBy  string     `json:"connected_by" doc:"A name. Empty until it is connected, and when the account is gone."`
	ConnectedAt  *time.Time `json:"connected_at,omitempty"`
	IsMatched    bool       `json:"is_matched" doc:"False while the members are looked up at Slack."`
}

type slackOutput struct {
	Body slackBody
}

type workspaceInput struct {
	Slug string `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
}

type saveTokenInput struct {
	Slug string `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Body struct {
		BotToken     string     `json:"bot_token" minLength:"1" maxLength:"1000" example:"xoxb-…" doc:"The Bot User OAuth Token of the app."`
		Version      int32      `json:"version" doc:"The version of the connection that you have seen."`
		ConnectionID *uuid.UUID `json:"connection_id,omitempty" doc:"The connection that you have seen. With it, one that somebody has made since then is not changed."`
	}
}

type pageInput struct {
	Slug   string `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Cursor string `query:"cursor" maxLength:"100" doc:"next_cursor of the previous page."`
	Limit  int    `query:"limit" minimum:"1" maximum:"100" default:"50"`
}

type slackPersonBody struct {
	UserID uuid.UUID `json:"user_id"`
	Name   string    `json:"name"`
	Email  string    `json:"email"`
	State  string    `json:"state" enum:"waiting,matched,missing" doc:"waiting: not looked up yet. missing: Slack knows nobody with this address, so they get nothing there."`
}

type slackPeopleOutput struct {
	Body struct {
		Items      []slackPersonBody `json:"items" nullable:"false"`
		NextCursor string            `json:"next_cursor,omitempty" doc:"Missing on the last page."`
	}
}

func toSlackBody(v View) slackBody {
	body := slackBody{
		State: connection.StateOf(v.Connection, v.Problem), Problem: v.Problem, Version: v.Version, ConnectedBy: v.ConnectedBy, IsMatched: v.settings.MatchedAt != nil,
	}
	if v.ID != uuid.Nil {
		body.ConnectionID = &v.ID
	}
	if v.Account != nil {
		body.Account = *v.Account
	}
	if v.ConnectedAt != nil {
		at := v.ConnectedAt.UTC()
		body.ConnectedAt = &at
	}
	if v.settings.FailedAt != nil {
		at := v.settings.FailedAt.UTC()
		body.ProblemSince = &at
	}
	return body
}

func toPersonBody(p Person) slackPersonBody {
	body := slackPersonBody{UserID: p.ID, Name: p.Name, Email: p.Email, State: "waiting"}
	switch {
	case p.Matched:
		body.State = "matched"
	case p.LookedUp:
		body.State = "missing"
	}
	return body
}

// Register adds the operations. All of them are for those who manage the workspace.
func (s *Service) Register(members huma.API) {
	tags := []string{"Integrations"}
	const base = "/integrations/slack"

	huma.Register(members, huma.Operation{
		OperationID: "get-slack", Method: http.MethodGet, Path: base, Tags: tags,
		Summary: "Get the connection with Slack", Description: "For admins and owners. Without a connection, the state is `draft`. The answer never has the token in it.",
		Errors: []int{http.StatusForbidden},
	}, func(ctx context.Context, _ *workspaceInput) (*slackOutput, error) {
		v, err := s.get(ctx, httpapi.CurrentActor(ctx))
		if err != nil {
			return nil, err
		}
		return &slackOutput{Body: toSlackBody(v)}, nil
	})

	huma.Register(members, huma.Operation{
		OperationID: "save-slack-token", Method: http.MethodPut, Path: base, Tags: tags,
		Summary: "Connect Slack",
		Description: "For admins and owners. The token and its permissions are checked at Slack first. If Slack doesn't answer, nothing is saved, and the answer is 503 " +
			"with the code `slack_unreachable`. The token is stored encrypted. It also replaces the token of a connection. Members are then looked up in the background.",
		Errors: []int{http.StatusForbidden, http.StatusConflict, http.StatusUnprocessableEntity, http.StatusServiceUnavailable},
	}, func(ctx context.Context, in *saveTokenInput) (*slackOutput, error) {
		v, err := s.saveToken(ctx, httpapi.CurrentActor(ctx), in.Body.BotToken, connection.Seen{ID: in.Body.ConnectionID, Version: in.Body.Version})
		if err != nil {
			return nil, err
		}
		return &slackOutput{Body: toSlackBody(v)}, nil
	})

	huma.Register(members, huma.Operation{
		OperationID: "disconnect-slack", Method: http.MethodDelete, Path: base, Tags: tags,
		Summary:       "Disconnect Slack",
		Description:   "For admins and owners. Deletes the token, and who the members are in Slack. Messages that wait are not sent.",
		DefaultStatus: http.StatusNoContent, Errors: []int{http.StatusForbidden},
	}, func(ctx context.Context, _ *workspaceInput) (*struct{}, error) {
		return nil, s.disconnect(ctx, httpapi.CurrentActor(ctx))
	})

	huma.Register(members, huma.Operation{
		OperationID: "list-slack-people", Method: http.MethodGet, Path: base + "/people", Tags: tags,
		Summary: "List who is in Slack", Description: "For admins and owners. All members in the order of their names. People are found by their email address.",
		Errors: []int{http.StatusBadRequest, http.StatusForbidden, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *pageInput) (*slackPeopleOutput, error) {
		after, err := httpapi.DecodeCursor(in.Cursor)
		if err != nil {
			return nil, err
		}
		rows, more, err := s.people(ctx, httpapi.CurrentActor(ctx), after, in.Limit)
		if err != nil {
			return nil, err
		}
		out := &slackPeopleOutput{}
		out.Body.Items = make([]slackPersonBody, len(rows))
		for n, row := range rows {
			out.Body.Items[n] = toPersonBody(row)
		}
		if more {
			out.Body.NextCursor = httpapi.EncodeCursor(rows[len(rows)-1].ID)
		}
		return out, nil
	})

	huma.Register(members, huma.Operation{
		OperationID: "match-slack-people", Method: http.MethodPost, Path: base + "/match", Tags: tags,
		Summary:       "Look all members up at Slack again",
		Description:   "For admins and owners. It happens in the background, once a day by itself, and at once for new members. When Slack accepts a token again that it had refused, this connects it again. `is_matched` is true again when it is done.",
		DefaultStatus: http.StatusAccepted, Errors: []int{http.StatusForbidden, http.StatusConflict, http.StatusServiceUnavailable},
	}, func(ctx context.Context, _ *workspaceInput) (*slackOutput, error) {
		v, err := s.matchAgain(ctx, httpapi.CurrentActor(ctx))
		if err != nil {
			return nil, err
		}
		return &slackOutput{Body: toSlackBody(v)}, nil
	})

	huma.Register(members, huma.Operation{
		OperationID: "send-slack-test", Method: http.MethodPost, Path: base + "/test", Tags: tags,
		Summary:       "Send a test message to yourself",
		Description:   "For admins and owners. When Slack knows nobody with your address, the answer is 409 with the code `slack_not_matched`.",
		DefaultStatus: http.StatusNoContent, Errors: []int{http.StatusForbidden, http.StatusConflict, http.StatusServiceUnavailable},
	}, func(ctx context.Context, _ *workspaceInput) (*struct{}, error) {
		return nil, s.sendTest(ctx, httpapi.CurrentActor(ctx))
	})
}
