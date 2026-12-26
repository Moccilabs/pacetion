package httpapi

import (
	"context"
	"net/http"
	"net/url"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"

	"github.com/Moccilabs/pacetion/internal/platform/authz"
)

// User is the signed-in user of a request.
type User struct {
	ID              uuid.UUID
	SessionID       uuid.UUID
	IsInstanceAdmin bool
}

type userKey struct{}

// CurrentUser returns the signed-in user. It may only be called by operations
// registered on the group from RequireUser.
func CurrentUser(ctx context.Context) User {
	user, ok := ctx.Value(userKey{}).(User)
	if !ok {
		panic("httpapi: CurrentUser called by an operation without RequireUser")
	}
	return user
}

type actorKey struct{}

// WithActor attaches the user's role in the workspace of the request.
func WithActor(ctx huma.Context, actor authz.Actor) huma.Context {
	return huma.WithValue(ctx, actorKey{}, actor)
}

// CurrentActor returns the user acting inside the workspace of the request. It
// may only be called by operations registered on workspace.Service.MemberGroup.
func CurrentActor(ctx context.Context) authz.Actor {
	actor, ok := ctx.Value(actorKey{}).(authz.Actor)
	if !ok {
		panic("httpapi: CurrentActor called outside a workspace route")
	}
	return actor
}

// SessionCookie describes the cookie that carries the session token.
type SessionCookie struct{ secure bool }

// NewSessionCookie returns the cookie settings for an installation. Browsers drop
// Secure cookies on plain http, so only an http:// address goes without it.
func NewSessionCookie(baseURL *url.URL) SessionCookie {
	return SessionCookie{secure: baseURL.Scheme == "https"}
}

// Name returns the cookie name. The __Host- prefix stops other subdomains from setting it.
func (c SessionCookie) Name() string {
	if c.secure {
		return "__Host-pacetion_session"
	}
	return "pacetion_session"
}

// Set returns a cookie with the token. With maxAge 0 the browser forgets it when it closes.
func (c SessionCookie) Set(token string, maxAge int) http.Cookie {
	return http.Cookie{
		Name: c.Name(), Value: token, Path: "/", MaxAge: maxAge,
		HttpOnly: true, Secure: c.secure, SameSite: http.SameSiteLaxMode,
	}
}

// Clear returns a cookie that removes the session cookie.
func (c SessionCookie) Clear() http.Cookie { return c.Set("", -1) }

const securityScheme = "session"

// Authenticate finds the user of a session token. It returns ok=false when the
// token is unknown or expired.
type Authenticate func(ctx context.Context, token string) (user User, ok bool, err error)

// RequireUser returns a group whose operations answer 401 without a valid session.
func RequireUser(api huma.API, cookie SessionCookie, authenticate Authenticate) huma.API {
	group := huma.NewGroup(api)
	group.UseSimpleModifier(func(op *huma.Operation) {
		op.Security = []map[string][]string{{securityScheme: {}}}
		op.Errors = append(op.Errors, http.StatusUnauthorized)
	})
	group.UseMiddleware(func(ctx huma.Context, next func(huma.Context)) {
		var token string
		if c, err := huma.ReadCookie(ctx, cookie.Name()); err == nil {
			token = c.Value
		}
		var user User
		var ok bool
		if token != "" {
			var err error
			if user, ok, err = authenticate(ctx.Context(), token); err != nil {
				_ = huma.WriteErr(api, ctx, http.StatusInternalServerError, "", err)
				return
			}
		}
		if !ok {
			_ = huma.WriteErr(api, ctx, http.StatusUnauthorized, "Sign in to continue.")
			return
		}
		next(huma.WithValue(ctx, userKey{}, user))
	})
	return group
}

// RequireSession is RequireUser for a handler that is no operation of the API.
func RequireSession(cookie SessionCookie, authenticate Authenticate, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if c, err := r.Cookie(cookie.Name()); err == nil && c.Value != "" {
			_, ok, err := authenticate(r.Context(), c.Value)
			if err != nil {
				panic(err) // the middleware logs it and answers 500
			}
			if ok {
				next.ServeHTTP(w, r)
				return
			}
		}
		NewProblem(http.StatusUnauthorized, CodeUnauthenticated, "Sign in to continue.").Write(w, r)
	})
}

// RequireInstanceAdmin returns a group for managing the installation. authed is a group from
// RequireUser. Everyone else gets 404, because they may not know that there is something (INV-1).
func RequireInstanceAdmin(authed huma.API) huma.API {
	group := huma.NewGroup(authed)
	group.UseSimpleModifier(func(op *huma.Operation) { DescribeError(group, op, http.StatusNotFound) })
	group.UseMiddleware(func(ctx huma.Context, next func(huma.Context)) {
		if !CurrentUser(ctx.Context()).IsInstanceAdmin {
			NotFound().Answer(ctx)
			return
		}
		next(ctx)
	})
	return group
}

// Restrict returns a group for a mode in which some operations are turned off. Those that are not true in
// allowed answer with refusal, before anything else looks at the request.
func Restrict(api huma.API, allowed map[string]bool, refusal *Problem) huma.API {
	group := huma.NewGroup(api)
	group.UseMiddleware(func(ctx huma.Context, next func(huma.Context)) {
		if !allowed[ctx.Operation().OperationID] {
			refusal.Answer(ctx)
			return
		}
		next(ctx)
	})
	return group
}
