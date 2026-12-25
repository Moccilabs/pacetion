package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"net/url"
	"runtime/debug"
	"strings"
	"time"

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

// logRequests writes one line per request and turns panics into a 500 response.
func logRequests(log *slog.Logger) func(http.Handler) http.Handler {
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
				level := slog.LevelInfo
				if r.URL.Path == HealthPath {
					level = slog.LevelDebug
				}
				log.Log(r.Context(), level, "request", "method", r.Method, "path", HideToken(r.URL.Path),
					"status", ww.Status(), "duration_ms", time.Since(start).Milliseconds())
			}()
			next.ServeHTTP(ww, r)
		})
	}
}

// HideToken hides the token in the address of an invite, a join link or a reset link:
// whoever has it can join the workspace or take over the account.
func HideToken(path string) string {
	for _, prefix := range []string{"/invite/", "/join/", "/reset-password/"} {
		if strings.HasPrefix(path, prefix) {
			return prefix + "[hidden]"
		}
	}
	return path
}

// securityHeaders also enforces that the web app loads nothing from other servers:
// a self-hosted installation works without internet (INV-3).
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; object-src 'none'; "+
			"base-uri 'none'; form-action 'self'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		// Addresses of invites and reset links contain a token, and proxies like to log the Referer.
		h.Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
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

func limitBody(maxBytes int64) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
			next.ServeHTTP(w, r)
		})
	}
}
