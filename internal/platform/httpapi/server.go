package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"net/url"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/Moccilabs/pacetion/internal/platform/version"
)

const (
	// Prefix is the path of the one API that every client uses (AD-8).
	Prefix = "/api/v1"
	// HealthPath answers 200 while the app can serve requests.
	HealthPath = "/healthz"

	// MaxUploadBytes is the most that any request may send. Operations accept 1 MB unless
	// their MaxBodyBytes says otherwise.
	MaxUploadBytes = 32 << 20
)

// Options configures NewHandler.
type Options struct {
	BaseURL *url.URL
	Log     *slog.Logger
	// Healthy returns an error when the app cannot serve requests.
	Healthy func(context.Context) error
	// Web serves every path outside the API.
	Web http.Handler
	// CrossOrigin is the path of the one operation that other sites may send people to with a form,
	// or empty. It must not trust the session cookie.
	CrossOrigin string
	// Policy is the Content-Security-Policy, or empty for the one that allows no other server.
	Policy string
	// Observe hears of every request when it is over, if it is set. See Observer.
	Observe Observer
	// Raw has what answers GET but is no operation of the API, such as a WebSocket, by its path.
	Raw map[string]http.Handler
	// Register adds the operations of all modules. Paths are relative to Prefix.
	Register func(api huma.API)
}

// NewAPI registers all operations on the router.
func NewAPI(router chi.Router, register func(api huma.API)) huma.API {
	cfg := huma.DefaultConfig("Pacetion API", version.Version)
	cfg.Info.Description = "The API that every Pacetion client uses. Changes to v1 only add to it."
	// The built-in documentation page loads scripts from a CDN, and schema links
	// add noise to every response.
	cfg.DocsPath, cfg.SchemasPath, cfg.CreateHooks = "", "", nil
	cfg.OpenAPIPath = Prefix + "/openapi"
	cfg.Transformers = append(cfg.Transformers, addRequestID)
	cfg.Components.SecuritySchemes = map[string]*huma.SecurityScheme{
		securityScheme: {Type: "apiKey", In: "cookie", Name: SessionCookie{secure: true}.Name(),
			Description: "Set by POST /api/v1/auth/login. The name has no __Host- prefix on http:// installations."},
	}
	api := humachi.New(router, cfg)
	register(huma.NewGroup(api, Prefix))
	return api
}

// NewHandler builds the whole HTTP surface: API, health check and web app on one port.
func NewHandler(opts Options) http.Handler {
	r := chi.NewRouter()
	r.Use(withRequestID, logRequests(opts.Log, opts.Observe), securityHeaders(opts.Policy), middleware.Compress(5),
		rejectCrossOrigin(opts.BaseURL, opts.CrossOrigin), limitBody(MaxUploadBytes))

	r.Get(HealthPath, func(w http.ResponseWriter, r *http.Request) {
		if err := opts.Healthy(r.Context()); err != nil {
			opts.Log.ErrorContext(r.Context(), "health check failed", "error", err)
			NewProblem(http.StatusServiceUnavailable, "unhealthy", "The database does not answer.").Write(w, r)
			return
		}
		w.WriteHeader(http.StatusOK)
	})

	for path, handler := range opts.Raw {
		r.Method(http.MethodGet, path, handler)
	}

	r.Group(func(r chi.Router) {
		r.Use(middleware.SetHeader("Cache-Control", "no-store"))
		NewAPI(r, opts.Register)
	})

	r.NotFound(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api" || strings.HasPrefix(r.URL.Path, "/api/") {
			NotFound().Write(w, r)
			return
		}
		opts.Web.ServeHTTP(w, r)
	})
	r.MethodNotAllowed(func(w http.ResponseWriter, r *http.Request) {
		NewProblem(http.StatusMethodNotAllowed, "method_not_allowed", "This method is not supported here.").Write(w, r)
	})
	return r
}
