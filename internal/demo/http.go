package demo

import (
	"context"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
)

type demoBody struct {
	ExpiresAt time.Time `json:"expires_at" doc:"When the workspace is deleted, with everything in it."`
}

type demoOutput struct {
	Body demoBody
}

type openedBody struct {
	ExpiresAt     time.Time `json:"expires_at" doc:"When the workspace is deleted, with everything in it."`
	WorkspaceSlug string    `json:"workspace_slug" example:"acme-k3v7q2mzp4xw6tya"`
	Project       string    `json:"project" example:"WEB" doc:"The identifier of the project to look at first."`
}

type openedOutput struct {
	SetCookie []http.Cookie `header:"Set-Cookie"`
	Body      openedBody
}

type openInput struct {
	UserAgent string `header:"User-Agent" hidden:"true"`
	Body      openBody
	// Set by Resolve.
	peer      string
	forwarded []string
	cookies   []*http.Cookie
}

type openBody struct {
	Timezone string `json:"timezone,omitempty" maxLength:"64" example:"Asia/Jakarta" doc:"Where the visitor is, as an IANA name. The examples are dated for it."`
}

// Resolve implements huma.Resolver.
func (in *openInput) Resolve(ctx huma.Context) []error {
	in.peer, in.cookies = ctx.RemoteAddr(), huma.ReadCookies(ctx)
	ctx.EachHeader(func(name, value string) {
		if strings.EqualFold(name, forwardedHeader) {
			in.forwarded = append(in.forwarded, value)
		}
	})
	return nil
}

// ofSession returns the demo that the browser is signed in to already.
func (s *Service) ofSession(ctx context.Context, cookies []*http.Cookie, name string, authenticate httpapi.Authenticate) (d Demo, ok bool, err error) {
	for _, c := range cookies {
		if c.Name != name || c.Value == "" {
			continue
		}
		user, ok, err := authenticate(ctx, c.Value)
		if err != nil || !ok {
			return Demo{}, false, err
		}
		return s.OfVisitor(ctx, user.ID)
	}
	return Demo{}, false, nil
}

// Register adds the operations of the demo itself. authed is a group from httpapi.RequireUser, and
// authenticate is what it asks.
func (s *Service) Register(api, authed huma.API, cookie httpapi.SessionCookie, authenticate httpapi.Authenticate) {
	tags := []string{"Demo"}
	huma.Register(api, huma.Operation{
		OperationID: "open-demo", Method: http.MethodPost, Path: "/demo", Tags: tags,
		Summary: "Open a demo",
		Description: "Creates a workspace with examples, and signs in its visitor. Both are gone after 24 hours. With the session of a demo that is still valid, the answer is that demo, and nothing changes. Only an installation that lists the feature `demo` has this operation; " +
			"others answer 404. After too many demos from one address within an hour the answer is 429, and 503 while all demos are in use. Both have a Retry-After header. " +
			"In a demo, operations that need a real account answer 403 with the code `demo_disabled`.",
		DefaultStatus: http.StatusCreated,
		Errors:        []int{http.StatusNotFound, http.StatusUnprocessableEntity, http.StatusTooManyRequests, http.StatusServiceUnavailable},
	}, func(ctx context.Context, in *openInput) (*openedOutput, error) {
		// Such as from a tab that still shows the page from before the demo.
		d, ok, err := s.ofSession(ctx, in.cookies, cookie.Name(), authenticate)
		if err != nil {
			return nil, err
		}
		if !ok {
			if d, err = s.Open(ctx, Visitor{Address: s.visitorAddress(ctx, in.peer, in.forwarded), UserAgent: in.UserAgent, Timezone: in.Body.Timezone}); err != nil {
				return nil, err
			}
		}
		out := &openedOutput{Body: openedBody{ExpiresAt: d.ExpiresAt.UTC(), WorkspaceSlug: d.Slug, Project: d.Project}}
		if d.Token != "" {
			out.SetCookie = []http.Cookie{cookie.Set(d.Token, int(lifetime.Seconds()))}
		}
		return out, nil
	})

	huma.Register(authed, huma.Operation{
		OperationID: "get-demo", Method: http.MethodGet, Path: "/demo", Tags: tags,
		Summary: "Get the demo of the signed-in visitor", Errors: []int{http.StatusNotFound},
	}, func(ctx context.Context, _ *struct{}) (*demoOutput, error) {
		d, ok, err := s.OfVisitor(ctx, httpapi.CurrentUser(ctx).ID)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, httpapi.NotFound()
		}
		return &demoOutput{Body: demoBody{ExpiresAt: d.ExpiresAt.UTC()}}, nil
	})
}

// forwardedHeader is where proxies write for whom they ask. Anyone can send it.
const forwardedHeader = "X-Forwarded-For"

// visitorAddress returns the address that a request came from. Only the proxies in the configuration
// are believed when they say that it was somebody else.
func (s *Service) visitorAddress(ctx context.Context, peer string, forwarded []string) netip.Addr {
	address := parseAddress(peer)
	if !s.isProxy(address) {
		if len(forwarded) > 0 && !s.warned.Swap(true) {
			s.log.WarnContext(ctx, "a proxy forwards requests, but PACETION_TRUSTED_PROXIES does not list it: all its visitors share the limit for one address",
				"address", address.String())
		}
		return address
	}
	// Every proxy adds the address that asked it to the end.
	list := strings.Split(strings.Join(forwarded, ","), ",")
	for _, entry := range slices.Backward(list) {
		next := parseAddress(strings.TrimSpace(entry))
		if !next.IsValid() {
			break
		}
		if address = next; !s.isProxy(address) {
			break
		}
	}
	return address
}

func (s *Service) isProxy(address netip.Addr) bool {
	return slices.ContainsFunc(s.cfg.TrustedProxies, func(p netip.Prefix) bool { return p.Contains(address) })
}

// parseAddress reads an address with or without a port. The result is not valid for anything else.
func parseAddress(text string) netip.Addr {
	if withPort, err := netip.ParseAddrPort(text); err == nil {
		return withPort.Addr().Unmap().WithZone("")
	}
	address, _ := netip.ParseAddr(strings.Trim(text, "[]"))
	return address.Unmap().WithZone("")
}
