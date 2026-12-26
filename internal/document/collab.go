package document

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
)

const (
	// answerTimeout is how long the collab service has to say that it works. People wait for it.
	answerTimeout = 2 * time.Second
	// replaceTimeout is how long it has to load, change and store a text. It gives up earlier by
	// itself (replaceWithin in collab/src/service.ts, and the time that storing may take), so nothing
	// changes after this server has said that it did not work.
	replaceTimeout = 30 * time.Second
)

// collab reaches the collab service, which only listens to whoever knows the secret.
type collab struct {
	url    *url.URL
	secret string
	client *http.Client
	tokens tokens
	// again holds at most one wish to check who may still see what.
	again chan struct{}
}

func newCollab(address *url.URL, secret string) (*collab, error) {
	signer, err := newTokens(secret)
	if err != nil {
		return nil, err
	}
	// It is on the same host or network, so no proxy from the environment is between them.
	transport := &http.Transport{MaxIdleConnsPerHost: 8, IdleConnTimeout: time.Minute, ResponseHeaderTimeout: replaceTimeout}
	return &collab{url: address, secret: secret, client: &http.Client{Transport: transport}, tokens: signer, again: make(chan struct{}, 1)}, nil
}

// works reports whether the service answers.
func (c *collab) works(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, answerTimeout)
	defer cancel()
	status, _, err := c.send(ctx, http.MethodGet, "/healthz", nil)
	return err == nil && status == http.StatusOK
}

// CollabCheck returns what reports whether the collab service answers, or nil when there is no such
// service.
func (s *Service) CollabCheck() func(context.Context) bool {
	if s.collab == nil {
		return nil
	}
	return s.collab.works
}

type replacement struct {
	Version int32     `json:"version"`
	Content []any     `json:"content"`
	UserID  uuid.UUID `json:"user_id"`
}

// replace puts a new content into a text. refused is true when the version is not the stored one.
func (c *collab) replace(ctx context.Context, workspaceID, id uuid.UUID, with replacement) (refused bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, replaceTimeout)
	defer cancel()
	status, _, err := c.send(ctx, http.MethodPut, fmt.Sprintf("/workspaces/%s/documents/%s", workspaceID, id), with)
	switch {
	case err != nil:
		return false, errUnavailable
	case status == http.StatusNoContent:
		return false, nil
	case status == http.StatusConflict:
		return true, nil
	case status == http.StatusRequestEntityTooLarge:
		return false, invalid(errHistory)
	case status == http.StatusBadRequest:
		return false, invalid(errShown)
	case status == http.StatusUnprocessableEntity:
		return false, errUnreadable
	}
	return false, errUnavailable
}

func (c *collab) send(ctx context.Context, method, path string, body any) (status int, answer []byte, err error) {
	var content io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return 0, nil, err
		}
		content = bytes.NewReader(encoded)
	}
	request, err := http.NewRequestWithContext(ctx, method, c.url.JoinPath(path).String(), content)
	if err != nil {
		return 0, nil, err
	}
	request.Header.Set("Authorization", "Bearer "+c.secret)
	response, err := c.client.Do(request)
	if err != nil {
		return 0, nil, err
	}
	defer func() { _ = response.Body.Close() }()
	answer, err = io.ReadAll(io.LimitReader(response.Body, 1<<16))
	return response.StatusCode, answer, err
}

// Recheck tells the collab service that somebody may have lost access, so that it looks at once. It
// never waits. If the service cannot be reached, its regular check finds out in time.
func (s *Service) Recheck() {
	if s.collab == nil {
		return
	}
	select {
	case s.collab.again <- struct{}{}:
	default:
	}
}

// Start passes the wishes of Recheck on until ctx ends.
func (s *Service) Start(ctx context.Context) {
	if s.collab == nil {
		return
	}
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-s.collab.again:
			}
			asking, cancel := context.WithTimeout(ctx, answerTimeout)
			_, _, err := s.collab.send(asking, http.MethodPost, "/recheck", nil)
			cancel()
			if err != nil && ctx.Err() == nil {
				s.log.WarnContext(ctx, "the collab service does not answer: open texts lose access with its next regular check", "error", err)
			}
		}
	}()
}

// ConnectPath is where browsers open a WebSocket to the collab service, on the address of the app.
const ConnectPath = httpapi.Prefix + "/collaboration"

// Connect passes the WebSockets of browsers on to the collab service. Every text that is opened
// through one needs a token, which the service has this server check. It is only for requests with a
// session, because every connection takes memory of the service before it shows a token.
func (s *Service) Connect(baseURL *url.URL) http.Handler {
	if s.collab == nil {
		return http.HandlerFunc(errMissing.Write)
	}
	proxy := &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.Out.URL.Scheme, r.Out.URL.Host, r.Out.URL.Path, r.Out.URL.RawQuery = s.collab.url.Scheme, s.collab.url.Host, "/", ""
			r.Out.Host = ""
			r.Out.Header.Del("Cookie") // the service has no use for the session
			r.Out.Header.Set("Authorization", "Bearer "+s.collab.secret)
		},
		Transport: s.collab.client.Transport,
		ErrorLog:  slog.NewLogLogger(s.log.Handler(), slog.LevelDebug), // a browser that goes away is no news
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			s.log.WarnContext(r.Context(), "the collab service does not answer", "error", err)
			errUnavailable.Write(w, r)
		},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
			httpapi.NewProblem(http.StatusUpgradeRequired, "websocket_only", "This address only takes WebSockets.").Write(w, r)
			return
		}
		if origin, err := url.Parse(r.Header.Get("Origin")); err != nil || origin.Host != "" && origin.Host != r.Host && origin.Host != baseURL.Host {
			httpapi.NewProblem(http.StatusForbidden, httpapi.CodeCrossOrigin, "This request came from another site.").Write(w, r)
			return
		}
		proxy.ServeHTTP(w, r)
	})
}
