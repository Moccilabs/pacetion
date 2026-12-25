package identity

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"

	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
)

type accountChangeBody struct {
	Name     *string `json:"name,omitempty" minLength:"1" maxLength:"100" pattern:"^[^\\p{Cc}]*$" patternDescription:"text on one line"`
	Title    *string `json:"title,omitempty" maxLength:"100" pattern:"^[^\\p{Cc}]*$" patternDescription:"text on one line" doc:"A job title. Empty removes it."`
	Timezone *string `json:"timezone,omitempty" maxLength:"64" example:"Asia/Jakarta" doc:"An IANA name. Empty removes it."`
	Theme    *string `json:"theme,omitempty" enum:"light,dark,system"`
}

type accountChangeInput struct {
	Body accountChangeBody
}

type passwordChangeBody struct {
	CurrentPassword string `json:"current_password" maxLength:"200"`
	NewPassword     string `json:"new_password" minLength:"10" maxLength:"200"`
}

type passwordChangeInput struct {
	Body passwordChangeBody
}

type listSessionsInput struct {
	Cursor string `query:"cursor" maxLength:"100" doc:"next_cursor of the previous page."`
	Limit  int    `query:"limit" minimum:"1" maximum:"100" default:"50"`
}

type sessionBody struct {
	ID         uuid.UUID `json:"id"`
	UserAgent  string    `json:"user_agent" doc:"What the browser said about itself when the user signed in. Can be empty."`
	CreatedAt  time.Time `json:"created_at"`
	LastUsedAt time.Time `json:"last_used_at" doc:"Accurate to 5 minutes."`
	Provider   string    `json:"provider" example:"saml" doc:"What proved who the user is. Empty for a password."`
	Current    bool      `json:"current" doc:"Whether this request used the session."`
}

type sessionListBody struct {
	Items      []sessionBody `json:"items" nullable:"false"`
	NextCursor string        `json:"next_cursor,omitempty" doc:"Missing on the last page."`
}

type sessionListOutput struct {
	Body sessionListBody
}

type oneSessionInput struct {
	SessionID uuid.UUID `path:"session_id"`
}

// registerAccount adds what users do with their own account.
func (s *Service) registerAccount(authed huma.API) {
	tags := []string{"Account"}
	huma.Register(authed, huma.Operation{
		OperationID: "update-me", Method: http.MethodPatch, Path: "/me", Tags: tags,
		Summary: "Change the signed-in user", Description: "Fields that are missing stay as they are.",
		Errors: []int{http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *accountChangeInput) (*userOutput, error) {
		user, err := s.UpdateUser(ctx, httpapi.CurrentUser(ctx).ID, AccountChange(in.Body))
		if err != nil {
			return nil, err
		}
		return &userOutput{Body: toBody(user)}, nil
	})

	s.registerPicture(authed)

	huma.Register(authed, huma.Operation{
		OperationID: "change-password", Method: http.MethodPost, Path: "/me/password", Tags: tags,
		Summary: "Change the password",
		Description: "Ends all other sessions of the user. A wrong current password gets 403 with the code `wrong_password` and " +
			"counts as a failed sign-in. After 10 of those within 15 minutes, the answer is 429 with a Retry-After header.",
		DefaultStatus: http.StatusNoContent,
		Errors:        []int{http.StatusForbidden, http.StatusUnprocessableEntity, http.StatusTooManyRequests},
	}, func(ctx context.Context, in *passwordChangeInput) (*struct{}, error) {
		user := httpapi.CurrentUser(ctx)
		return nil, s.ChangePassword(ctx, user.ID, user.SessionID, in.Body.CurrentPassword, in.Body.NewPassword)
	})

	huma.Register(authed, huma.Operation{
		OperationID: "list-sessions", Method: http.MethodGet, Path: "/me/sessions", Tags: tags,
		Summary: "List where the user is signed in", Description: "The current session first, then the newest.",
		Errors: []int{http.StatusBadRequest, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *listSessionsInput) (*sessionListOutput, error) {
		user := httpapi.CurrentUser(ctx)
		items, next, err := s.sessions(ctx, user.ID, user.SessionID, in.Cursor, in.Limit)
		if err != nil {
			return nil, err
		}
		out := &sessionListOutput{Body: sessionListBody{Items: make([]sessionBody, len(items)), NextCursor: next}}
		for i, item := range items {
			out.Body.Items[i] = sessionBody{
				ID: item.ID, UserAgent: item.UserAgent, CreatedAt: item.CreatedAt.UTC(), LastUsedAt: item.LastUsedAt.UTC(), Provider: item.Provider,
				Current: item.ID == user.SessionID,
			}
		}
		return out, nil
	})

	huma.Register(authed, huma.Operation{
		OperationID: "end-session", Method: http.MethodDelete, Path: "/me/sessions/{session_id}", Tags: tags,
		Summary: "Sign out one of the user's sessions", DefaultStatus: http.StatusNoContent,
		Errors: []int{http.StatusNotFound, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *oneSessionInput) (*struct{}, error) {
		return nil, s.EndSession(ctx, httpapi.CurrentUser(ctx).ID, in.SessionID)
	})

	huma.Register(authed, huma.Operation{
		OperationID: "end-other-sessions", Method: http.MethodPost, Path: "/me/sessions/end-others", Tags: tags,
		Summary: "Sign out all sessions but this one", DefaultStatus: http.StatusNoContent,
	}, func(ctx context.Context, _ *struct{}) (*struct{}, error) {
		user := httpapi.CurrentUser(ctx)
		return nil, s.endOtherSessions(ctx, user.ID, user.SessionID)
	})
}

type forgotPasswordInput struct {
	Body forgotPasswordBody
}

type forgotPasswordBody struct {
	Email string `json:"email" maxLength:"254"`
}

type resetTokenInput struct {
	Body resetTokenBody
}

// resetTokenBody carries the token, which must not be part of a path: paths are logged.
type resetTokenBody struct {
	Token string `json:"token" maxLength:"200" doc:"The last part of a reset link."`
}

type resetPasswordInput struct {
	Body resetPasswordBody
}

type resetPasswordBody struct {
	Token    string `json:"token" maxLength:"200" doc:"The last part of a reset link."`
	Password string `json:"password" minLength:"10" maxLength:"200"`
}

type resetPasswordOutput struct {
	Body resetPasswordResult
}

type resetPasswordResult struct {
	SSORequired bool `json:"sso_required" doc:"The person still has to sign in with SSO, and needs the password once to connect the account."`
}

// registerReset adds what people do who cannot sign in.
func (s *Service) registerReset(api huma.API) {
	tags := []string{"Account"}
	huma.Register(api, huma.Operation{
		OperationID: "forgot-password", Method: http.MethodPost, Path: "/auth/forgot-password", Tags: tags,
		Summary: "Email a link for a new password",
		Description: "The answer is the same whether the address has an account or not, and when it already got 3 emails within " +
			"15 minutes. The link works once, for 1 hour, and replaces earlier ones. If the installation does not list the feature " +
			"`email`, the answer is 409 with the code `email_disabled`. Somebody who has to sign in with SSO and has a password already gets an email that says so, without a link.",
		DefaultStatus: http.StatusNoContent, Errors: []int{http.StatusConflict, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *forgotPasswordInput) (*struct{}, error) {
		return nil, s.RequestReset(ctx, in.Body.Email)
	})

	huma.Register(api, huma.Operation{
		OperationID: "check-reset-link", Method: http.MethodPost, Path: "/auth/reset-password/check", Tags: tags,
		Summary: "Check whether a reset link still works",
		Description: "An expired, used, replaced or unknown link gets 410, always with the same code. If the person has to sign in with SSO by now and has a password already, " +
			"the answer to a link from an email is 403 with the code `sso_required`.",
		DefaultStatus: http.StatusNoContent, Errors: []int{http.StatusForbidden, http.StatusGone, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *resetTokenInput) (*struct{}, error) {
		return nil, s.checkReset(ctx, in.Body.Token)
	})

	huma.Register(api, huma.Operation{
		OperationID: "reset-password", Method: http.MethodPost, Path: "/auth/reset-password", Tags: tags,
		Summary:     "Choose a new password with a reset link",
		Description: "Ends all sessions of the account and clears its failed sign-ins. It does not sign in. The errors are those of check-reset-link.",
		Errors:      []int{http.StatusForbidden, http.StatusGone, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *resetPasswordInput) (*resetPasswordOutput, error) {
		ssoRequired, err := s.ResetPassword(ctx, in.Body.Token, in.Body.Password)
		if err != nil {
			return nil, err
		}
		return &resetPasswordOutput{Body: resetPasswordResult{SSORequired: ssoRequired}}, nil
	})
}
