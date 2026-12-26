// Package clerk lets people sign up and sign in with Clerk, which only the cloud does (E17, AD-10).
//
// Clerk proves who somebody is, and nothing more. Its token is checked once, and becomes a session of
// Pacetion like every other one. Workspaces, memberships and roles are never stored at Clerk, and an
// installation that is not the cloud never sends a request there.
package clerk

import (
	"context"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/Moccilabs/pacetion/internal/identity"
	"github.com/Moccilabs/pacetion/internal/platform/config"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/platform/outbound"
	"github.com/Moccilabs/pacetion/internal/platform/tenancy"
	"github.com/Moccilabs/pacetion/internal/platform/webhook"
)

const (
	// lifetime of a session of Pacetion, used or not. It is as long as one of Clerk is by default: with
	// that, the browser gets a new one without asking anybody.
	lifetime = 7 * 24 * time.Hour
	// retryAfter is what people are told to wait while Clerk does not answer.
	retryAfter = 30 * time.Second
)

var (
	errToken = httpapi.NewProblem(http.StatusUnauthorized, "clerk_token_invalid",
		"This sign-in is not valid any more. Sign in again.")
	errUnavailable = httpapi.NewProblem(http.StatusServiceUnavailable, "clerk_unavailable",
		"Signing in does not work at the moment. Try again in a minute.")
	errUnverified = httpapi.NewProblem(http.StatusForbidden, "email_not_verified",
		"Confirm your email address first, then sign in again.")
	errBanned = httpapi.NewProblem(http.StatusForbidden, "account_closed",
		"This account is closed. Contact support if you think that this is a mistake.")
)

// Options has what the service needs.
type Options struct {
	DB     *tenancy.DB
	Config config.Cloud
	// BaseURL is where people open Pacetion. Tokens for another website are refused.
	BaseURL *url.URL
	// Jobs is nil until the app is complete.
	Jobs func() *river.Client[pgx.Tx]
	Log  *slog.Logger
}

// Service is the identity.OpenProvider of the cloud.
type Service struct {
	Options
	keys *keys
	api  *api
}

// New returns the service. It sends no request yet: people who are signed in never need Clerk.
func New(o Options) *Service {
	web := outbound.NewTrusted()
	return &Service{Options: o, keys: newKeys(o.Config.Issuer+"/.well-known/jwks.json", web, time.Now), api: &api{web, o.Config.APIURL, o.Config.SecretKey}}
}

// Name implements identity.Provider.
func (*Service) Name() string { return "clerk" }

// Offered implements identity.Provider. In the cloud there is no other way in.
func (*Service) Offered(context.Context) (bool, error) { return true, nil }

// ContentPolicy is the Content-Security-Policy of the cloud. It lets the browser load the sign-in form
// from the application at Clerk, and the check against robots that Clerk uses.
func ContentPolicy(c config.Cloud) string {
	const robots = "https://challenges.cloudflare.com"
	return strings.Join([]string{
		"default-src 'self'",
		"script-src 'self' " + c.Issuer + " " + robots,
		"connect-src 'self' " + c.Issuer,
		"img-src 'self' data: https://img.clerk.com",
		"worker-src 'self' blob:",
		"style-src 'self' 'unsafe-inline'", // the form brings its own
		"frame-src 'self' " + robots,
		"object-src 'none'", "base-uri 'none'", "form-action 'self'", "frame-ancestors 'none'",
	}, "; ")
}

type signInInput struct {
	UserAgent string `header:"User-Agent" hidden:"true"`
	Body      clerkSignInBody
}

type clerkSignInBody struct {
	Token string `json:"token" minLength:"1" maxLength:"16384" doc:"The session token of Clerk, which is valid for a minute."`
}

type signInOutput struct {
	SetCookie http.Cookie `header:"Set-Cookie"`
	Body      clerkSignedInBody
}

type clerkSignedInBody struct {
	Created bool `json:"created" doc:"Whether the account is new."`
}

// Register adds the operations. s and accounts are nil when only the description of the API is made.
func (s *Service) Register(api huma.API, cookie httpapi.SessionCookie, accounts *identity.Service) {
	huma.Register(api, huma.Operation{
		OperationID: "sign-in-with-clerk", Method: http.MethodPost, Path: "/auth/clerk", Tags: []string{"Account"},
		Summary: "Sign up or sign in with Clerk",
		Description: "Only in the cloud: other installations answer 404. Sets the session cookie, and creates the account when there is none for this " +
			"person yet. A token that is not valid gets 401 with the code `clerk_token_invalid`, and one of a session that was ended here `session_ended`. " +
			"403 means `email_not_verified` or `account_closed`. An address that belongs to another account gets 409 with the code `email_in_use`: accounts " +
			"are never connected by address. While Clerk does not answer, this is 503 with the code `clerk_unavailable`.",
		Errors: []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusConflict, http.StatusUnprocessableEntity, http.StatusServiceUnavailable},
	}, func(ctx context.Context, in *signInInput) (*signInOutput, error) {
		session, created, err := s.signIn(ctx, accounts, in.Body.Token, in.UserAgent)
		if err != nil {
			return nil, err
		}
		return &signInOutput{SetCookie: cookie.Set(session.Token, int(session.Lifetime.Seconds())), Body: clerkSignedInBody{Created: created}}, nil
	})
	var db *tenancy.DB
	if s != nil {
		db = s.DB
	}
	webhook.Register(api, db, huma.Operation{OperationID: "receive-clerk-report", Path: "/auth/clerk/reports"},
		webhook.Receiver[report]{Source: "clerk", Open: s.openReport, Store: s.storeReport})
}

// signIn checks the token, and turns it into a session of Pacetion. Clerk is only asked about somebody
// new, and without a transaction that would wait for the answer.
func (s *Service) signIn(ctx context.Context, accounts *identity.Service, token, userAgent string) (identity.NewSession, bool, error) {
	who, err := s.verify(ctx, token)
	if err != nil {
		return identity.NewSession{}, false, s.explain(ctx, err)
	}
	proof := identity.OpenProof{Issuer: s.Config.Issuer, Subject: who.subject, Session: who.session, UserAgent: userAgent, Lifetime: lifetime}
	session, found, err := accounts.SignInOpen(ctx, proof)
	if err != nil || found {
		return session, false, err
	}
	person, err := s.api.person(ctx, who.subject)
	switch {
	case err != nil:
		return identity.NewSession{}, false, s.explain(ctx, err)
	case person == nil: // deleted a moment ago
		return identity.NewSession{}, false, errToken
	case person.Banned:
		return identity.NewSession{}, false, errBanned
	case person.email() == "":
		return identity.NewSession{}, false, errUnverified
	}
	return accounts.SignUpOpen(ctx, proof, identity.Profile{Email: person.email(), Name: person.name()})
}

// explain says in the log why somebody could not sign in, and gives them only what they can do about it.
func (s *Service) explain(ctx context.Context, err error) error {
	if refusal, ok := invalid(err); ok {
		s.Log.WarnContext(ctx, "refused a token of Clerk", "reason", refusal)
		return errToken
	}
	s.Log.ErrorContext(ctx, "Clerk does not answer, so nobody can sign in", "error", err)
	return huma.ErrorWithHeaders(errUnavailable, http.Header{"Retry-After": {strconv.Itoa(int(retryAfter.Seconds()))}})
}
