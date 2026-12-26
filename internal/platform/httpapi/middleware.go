package httpapi

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"runtime/debug"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/google/uuid"
)

const requestIDHeader = "X-Request-Id"

type requestIDKey struct{}

// RequestID returns the ID of the current request, or "" outside a request.
func RequestID(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey{}).(string)
	return id
}

func withRequestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := "req_" + uuid.NewString()
		w.Header().Set(requestIDHeader, id)
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), requestIDKey{}, id)))
	})
}

// LogHandler adds the request ID to every log line written with a request context.
type LogHandler struct{ slog.Handler }

// Handle implements slog.Handler.
func (h LogHandler) Handle(ctx context.Context, record slog.Record) error {
	if id := RequestID(ctx); id != "" {
		record.AddAttrs(slog.String("request_id", id))
	}
	return h.Handler.Handle(ctx, record)
}

// WithAttrs implements slog.Handler.
func (h LogHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return LogHandler{h.Handler.WithAttrs(attrs)}
}

// WithGroup implements slog.Handler.
func (h LogHandler) WithGroup(name string) slog.Handler { return LogHandler{h.Handler.WithGroup(name)} }

// Observer takes how long a request took, for metrics. It hears nothing of downloads. route is the pattern of the operation, such as
// /api/v1/workspaces/{slug}, and never what somebody sent. It is empty for the web app and for
// addresses that do not exist. Then method is empty, too, because anybody can invent one.
type Observer func(method, route string, status int, took time.Duration)

func (o Observer) observe(ww middleware.WrapResponseWriter, r *http.Request, took time.Duration) {
	// A connection that stays open says nothing about how fast answers are, and neither does the
	// health check, which asks every few seconds. How long a file takes depends on the connection of
	// whoever loads it. Every answer with a file says its name in this header.
	if o == nil || ww.Header().Get("Content-Disposition") != "" || r.URL.Path == HealthPath || ww.Status() == 0 || ww.Status() == http.StatusSwitchingProtocols || strings.HasPrefix(ww.Header().Get("Content-Type"), "text/event-stream") {
		return
	}
	method, route := r.Method, ""
	if c := chi.RouteContext(r.Context()); c != nil && ww.Status() != http.StatusMethodNotAllowed {
		route = c.RoutePattern()
	}
	if route == "" {
		method = ""
	}
	o(method, route, ww.Status(), took)
}

// logRequests writes one line per request, passes it on to observe, and turns panics into a 500
// response.
func logRequests(log *slog.Logger, observe Observer) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
			defer func() {
				if v := recover(); v != nil {
					if v == http.ErrAbortHandler {
						panic(v)
					}
					log.ErrorContext(r.Context(), "panic", "value", v, "stack", string(debug.Stack()))
					if ww.Status() == 0 {
						NewProblem(http.StatusInternalServerError, CodeInternal, "Something went wrong on the server.").Write(ww, r)
					}
				}
				took := time.Since(start)
				level := slog.LevelInfo
				if r.URL.Path == HealthPath {
					level = slog.LevelDebug
				}
				log.Log(r.Context(), level, "request", "method", r.Method, "path", HideToken(r.URL.Path),
					"status", ww.Status(), "duration_ms", took.Milliseconds())
				observe.observe(ww, r, took)
			}()
			next.ServeHTTP(ww, r)
		})
	}
}

// HideToken hides the token in the address of an invite, a join link, a reset link or a link to stop
// emails: whoever has it can join the workspace, take over the account or change its settings.
func HideToken(path string) string {
	for _, prefix := range []string{"/invite/", "/join/", "/reset-password/", "/unsubscribe/"} {
		if strings.HasPrefix(path, prefix) {
			return prefix + "[hidden]"
		}
	}
	return path
}

// defaultPolicy makes sure that the web app loads nothing from other servers: a self-hosted
// installation works without internet (INV-3).
const defaultPolicy = "default-src 'self'; img-src 'self' data:; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

// securityHeaders sends policy as the Content-Security-Policy, and defaultPolicy if it is empty.
func securityHeaders(policy string) func(http.Handler) http.Handler {
	if policy == "" {
		policy = defaultPolicy
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			h := w.Header()
			h.Set("Content-Security-Policy", policy)
			h.Set("X-Content-Type-Options", "nosniff")
			h.Set("X-Frame-Options", "DENY")
			// Addresses of invites and reset links contain a token, and proxies like to log the Referer.
			h.Set("Referrer-Policy", "no-referrer")
			next.ServeHTTP(w, r)
		})
	}
}

// rejectCrossOrigin refuses writes that another site triggers in a user's browser (AD-10), except
// for one path below Prefix if there is one.
func rejectCrossOrigin(baseURL *url.URL, except string) func(http.Handler) http.Handler {
	protection := http.NewCrossOriginProtection()
	// A proxy may change the Host header, so the public address is always accepted.
	if err := protection.AddTrustedOrigin(baseURL.String()); err != nil {
		panic(err) // config accepts only scheme://host
	}
	if except != "" {
		protection.AddInsecureBypassPattern(http.MethodPost + " " + Prefix + except)
	}
	protection.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		NewProblem(http.StatusForbidden, CodeCrossOrigin,
			"This request came from another site. Open Pacetion at "+baseURL.String()+".").Write(w, r)
	}))
	return protection.Handler
}

// bodyKey finds the body of a request without the limit that most operations have.
type bodyKey struct{}

func limitBody(maxBytes int64) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			r = r.WithContext(context.WithValue(r.Context(), bodyKey{}, r.Body))
			r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
			next.ServeHTTP(w, r)
		})
	}
}

// patience is how long an upload may stand still.
const patience = time.Minute

// OpenBody returns the body of a request that may have up to maxBytes, whatever the limit of other
// requests is. It may take up to maxTime, as long as something arrives. Reading more gives an
// *http.MaxBytesError.
func OpenBody(w http.ResponseWriter, r *http.Request, maxBytes int64, maxTime time.Duration) io.Reader {
	body, ok := r.Context().Value(bodyKey{}).(io.ReadCloser)
	if !ok {
		body = r.Body
	}
	return &patientReader{r: http.MaxBytesReader(w, body, maxBytes), connection: http.NewResponseController(w), end: time.Now().Add(maxTime)}
}

type patientReader struct {
	r          io.Reader
	connection *http.ResponseController
	end        time.Time
}

func (p *patientReader) Read(b []byte) (int, error) {
	deadline := time.Now().Add(patience)
	if deadline.After(p.end) {
		deadline = p.end
	}
	if err := p.connection.SetReadDeadline(deadline); err != nil {
		return 0, err
	}
	n, err := p.r.Read(b)
	if errors.Is(err, io.EOF) {
		// What the server does with the body now may take longer than that. The end of a deadline
		// would also end the request.
		if err := p.connection.SetReadDeadline(time.Time{}); err != nil {
			return n, err
		}
	}
	return n, err
}
