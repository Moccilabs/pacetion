package identity

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"

	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
)

type userBody struct {
	ID                uuid.UUID `json:"id"`
	Name              string    `json:"name"`
	Email             string    `json:"email"`
	IsInstanceAdmin   bool      `json:"is_instance_admin" doc:"Whether the user manages this installation."`
	Title             string    `json:"title" doc:"A job title, or empty."`
	Timezone          string    `json:"timezone" example:"Asia/Jakarta" doc:"An IANA name, or empty while the user has not chosen one."`
	Theme             string    `json:"theme" enum:"light,dark,system" doc:"The appearance of the web app. system follows the device."`
	PasswordChangedAt time.Time `json:"password_changed_at"`
	// The picture itself comes from a workspace, because that decides who may see it.
	PictureID   *uuid.UUID `json:"picture_id,omitempty" doc:"Of the picture, for get-picture. Missing when the user has none."`
	HasPassword bool       `json:"has_password" doc:"False for a user who has only signed in with an identity provider."`
}

func toBody(u User) userBody {
	return userBody{
		ID: u.ID, Name: u.Name, Email: u.Email, IsInstanceAdmin: u.IsInstanceAdmin, Title: u.Title, Timezone: u.Timezone, Theme: u.Theme,
		PasswordChangedAt: u.PasswordChangedAt.UTC(), PictureID: u.PictureID, HasPassword: u.HasPassword,
	}
}

type userOutput struct {
	Body userBody
}

type sessionOutput struct {
	SetCookie http.Cookie `header:"Set-Cookie"`
	Body      userBody
}

type setupInput struct {
	UserAgent string `header:"User-Agent" hidden:"true"`
	Body      setupBody
}

type setupBody struct {
	Token    string `json:"token" maxLength:"200" doc:"Printed in the server log when Pacetion starts."`
	Name     string `json:"name" minLength:"1" maxLength:"100" pattern:"^[^\\p{Cc}]*$" patternDescription:"text on one line"`
	Email    string `json:"email" minLength:"3" maxLength:"254"`
	Password string `json:"password" minLength:"10" maxLength:"200"`
}

type loginInput struct {
	UserAgent string `header:"User-Agent" hidden:"true"`
	Body      loginBody
}

type loginBody struct {
	Email    string `json:"email" maxLength:"254" pattern:"^[^\\p{Cc}]*$" patternDescription:"text on one line"`
	Password string `json:"password" maxLength:"200"`
	Remember bool   `json:"remember,omitempty" doc:"Stay signed in for 30 days, also after the browser closes."`
}

type registerInput struct {
	UserAgent string `header:"User-Agent" hidden:"true"`
	Body      registerBody
}

type registerBody struct {
	Token    string `json:"token,omitempty" maxLength:"200" doc:"The last part of an invite or join link. Without it, sign-up is closed."`
	Name     string `json:"name" minLength:"1" maxLength:"100" pattern:"^[^\\p{Cc}]*$" patternDescription:"text on one line"`
	Email    string `json:"email,omitempty" maxLength:"254" doc:"Needed with a join link. An invite already has an address, and no other one is accepted."`
	Password string `json:"password" minLength:"10" maxLength:"200"`
}

type logoutOutput struct {
	SetCookie http.Cookie `header:"Set-Cookie"`
}

// Register adds the operations. authed is a group from httpapi.RequireUser.
func (s *Service) Register(api, authed huma.API, cookie httpapi.SessionCookie) {
	huma.Register(api, huma.Operation{
		OperationID: "setup", Method: http.MethodPost, Path: "/setup", Tags: []string{"Installation"},
		Summary:       "Create the first account",
		Description:   "Works once, with the setup token from the server log. The account becomes admin of the installation and is signed in.",
		DefaultStatus: http.StatusCreated, Errors: []int{http.StatusForbidden, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *setupInput) (*sessionOutput, error) {
		session, err := s.Setup(ctx, SetupInput{
			Token: in.Body.Token, Name: in.Body.Name, Email: in.Body.Email, Password: in.Body.Password, UserAgent: in.UserAgent,
		})
		if err != nil {
			return nil, err
		}
		return &sessionOutput{SetCookie: cookie.Set(session.Token, 0), Body: toBody(session.User)}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "login", Method: http.MethodPost, Path: "/auth/login", Tags: []string{"Account"},
		Summary: "Sign in",
		Description: "Sets the session cookie. After 10 failed attempts for one email within 15 minutes, " +
			"further attempts get 429 with a Retry-After header, even with the right password. If the installation lists the feature " +
			"`saml_required`, only owners of a workspace and admins of the installation may use a password. Others get 403 with the code `sso_required`.",
		Errors: []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusUnprocessableEntity, http.StatusTooManyRequests},
	}, func(ctx context.Context, in *loginInput) (*sessionOutput, error) {
		session, err := s.Login(ctx, LoginInput{
			Email: in.Body.Email, Password: in.Body.Password, Remember: in.Body.Remember, UserAgent: in.UserAgent,
		})
		if err != nil {
			return nil, err
		}
		maxAge := 0
		if in.Body.Remember {
			maxAge = int(session.Lifetime.Seconds())
		}
		return &sessionOutput{SetCookie: cookie.Set(session.Token, maxAge), Body: toBody(session.User)}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "register", Method: http.MethodPost, Path: "/auth/register", Tags: []string{"Account"},
		Summary: "Create an account with an invite",
		Description: "The account joins the workspace of the invite and is signed in. An address that already has an account " +
			"gets 409: sign in and call accept-invite instead. If everyone has to sign in with SSO, the answer is 403 with the code `sso_required`.",
		DefaultStatus: http.StatusCreated,
		Errors:        []int{http.StatusForbidden, http.StatusConflict, http.StatusGone, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *registerInput) (*sessionOutput, error) {
		session, err := s.SignUp(ctx, SignUpInput{
			Token: in.Body.Token, Name: in.Body.Name, Email: in.Body.Email, Password: in.Body.Password, UserAgent: in.UserAgent,
		})
		if err != nil {
			return nil, err
		}
		return &sessionOutput{SetCookie: cookie.Set(session.Token, 0), Body: toBody(session.User)}, nil
	})

	huma.Register(authed, huma.Operation{
		OperationID: "logout", Method: http.MethodPost, Path: "/auth/logout", Tags: []string{"Account"},
		Summary: "Sign out", Description: "Revokes the session on the server.",
		DefaultStatus: http.StatusNoContent,
	}, func(ctx context.Context, _ *struct{}) (*logoutOutput, error) {
		user := httpapi.CurrentUser(ctx)
		if err := s.Logout(ctx, user.ID, user.SessionID); err != nil {
			return nil, err
		}
		return &logoutOutput{SetCookie: cookie.Clear()}, nil
	})

	huma.Register(authed, huma.Operation{
		OperationID: "get-me", Method: http.MethodGet, Path: "/me", Tags: []string{"Account"},
		Summary: "Get the signed-in user",
	}, func(ctx context.Context, _ *struct{}) (*userOutput, error) {
		user, err := s.GetUser(ctx, httpapi.CurrentUser(ctx).ID)
		if err != nil {
			return nil, err
		}
		return &userOutput{Body: toBody(user)}, nil
	})

	s.registerAccount(authed)
	s.registerReset(api)
}
