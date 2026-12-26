// Package githubtest has a server that acts as GitHub in tests: it knows apps, their installations and
// the repositories that these share. It also makes webhooks like those of GitHub.
package githubtest

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Repository is one that an installation shares.
type Repository struct {
	ID            int64  `json:"id"`
	FullName      string `json:"full_name"`
	DefaultBranch string `json:"default_branch"`
}

// Installation is where an app was installed.
type Installation struct {
	Account      string
	Suspended    bool
	Repositories []Repository
}

// App is one GitHub App.
type App struct {
	Slug string
	// Key checks the signature of the app. Without one, every signature is good.
	Key *rsa.PublicKey
	// NoPermission leaves out the access to pull requests.
	NoPermission  bool
	Installations map[int64]*Installation
}

// Server is a GitHub with some apps. The zero value has none.
type Server struct {
	mu       sync.Mutex
	apps     map[string]*App
	down     bool
	requests []string
}

// Add adds an app or replaces it.
func (s *Server) Add(id string, app *App) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.apps == nil {
		s.apps = map[string]*App{}
	}
	s.apps[id] = app
}

// Change runs fn while no request is answered, to change what is in an app.
func (s *Server) Change(fn func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn()
}

// SetDown makes every answer an error, or no longer.
func (s *Server) SetDown(down bool) { s.Change(func() { s.down = down }) }

// Requests returns the paths that were asked for so far.
func (s *Server) Requests() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.requests...)
}

// ServeHTTP implements http.Handler.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.requests = append(s.requests, r.Method+" "+r.URL.Path)
	if s.down {
		http.Error(w, "<html>Unicorn!</html>", http.StatusBadGateway)
		return
	}
	token, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if r.URL.Path == "/installation/repositories" {
		s.repositories(w, r, token)
		return
	}
	id, app, status := s.appOf(token)
	if app == nil {
		answer(w, status, map[string]any{"message": "A JSON web token could not be decoded"})
		return
	}
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) == 1 && parts[0] == "app" {
		permissions, events := map[string]string{"metadata": "read", "pull_requests": "read"}, []string{"pull_request"}
		if app.NoPermission {
			permissions, events = map[string]string{"metadata": "read"}, []string{}
		}
		answer(w, http.StatusOK, map[string]any{"slug": app.Slug, "html_url": "https://github.com/apps/" + app.Slug, "permissions": permissions, "events": events})
		return
	}
	if len(parts) < 3 || parts[0] != "app" || parts[1] != "installations" {
		answer(w, http.StatusNotFound, map[string]any{"message": "Not Found"})
		return
	}
	number, _ := strconv.ParseInt(parts[2], 10, 64)
	installation := app.Installations[number]
	switch {
	case installation == nil:
		answer(w, http.StatusNotFound, map[string]any{"message": "Not Found"})
	case len(parts) == 4 && parts[3] == "access_tokens" && r.Method == http.MethodPost:
		answer(w, http.StatusCreated, map[string]any{"token": fmt.Sprintf("ghs_%s_%d", id, number)})
	default:
		body := map[string]any{
			"id": number, "account": map[string]any{"login": installation.Account}, "suspended_at": nil,
			"html_url": fmt.Sprintf("https://github.com/organizations/%s/settings/installations/%d", installation.Account, number),
		}
		if installation.Suspended {
			body["suspended_at"] = time.Now().UTC()
		}
		answer(w, http.StatusOK, body)
	}
}

// repositories answers in pages, as GitHub does.
func (s *Server) repositories(w http.ResponseWriter, r *http.Request, token string) {
	parts := strings.Split(token, "_")
	if len(parts) != 3 || s.apps[parts[1]] == nil {
		answer(w, http.StatusUnauthorized, map[string]any{"message": "Bad credentials"})
		return
	}
	number, _ := strconv.ParseInt(parts[2], 10, 64)
	installation := s.apps[parts[1]].Installations[number]
	if installation == nil {
		answer(w, http.StatusUnauthorized, map[string]any{"message": "Bad credentials"})
		return
	}
	size, _ := strconv.Atoi(r.URL.Query().Get("per_page"))
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	size, page = min(max(size, 1), 100), max(page, 1)
	all := installation.Repositories
	from := min((page-1)*size, len(all))
	shown := append([]Repository{}, all[from:min(from+size, len(all))]...)
	answer(w, http.StatusOK, map[string]any{"total_count": len(all), "repositories": shown})
}

// appOf returns the app that has signed a token. The status is for when there is none.
func (s *Server) appOf(token string) (id string, app *App, status int) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return "", nil, http.StatusUnauthorized
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return "", nil, http.StatusUnauthorized
	}
	var claims struct {
		Iss      string
		Iat, Exp int64
	}
	if json.Unmarshal(raw, &claims) != nil {
		return "", nil, http.StatusUnauthorized
	}
	now := time.Now().Unix()
	if claims.Iat > now || claims.Exp <= now || claims.Exp-claims.Iat > 600 {
		return "", nil, http.StatusUnauthorized
	}
	app = s.apps[claims.Iss]
	if app == nil {
		return "", nil, http.StatusNotFound
	}
	if app.Key != nil {
		signature, err := base64.RawURLEncoding.DecodeString(parts[2])
		sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
		if err != nil || rsa.VerifyPKCS1v15(app.Key, crypto.SHA256, sum[:], signature) != nil {
			return "", nil, http.StatusUnauthorized
		}
	}
	return claims.Iss, app, 0
}

func answer(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body) // the client is gone; nothing left to tell it
}

// NewKey returns a private key in the form that GitHub gives to people, and its public half.
func NewKey() (string, *rsa.PublicKey) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		panic(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})), &key.PublicKey
}

// PullRequest describes a webhook about one.
type PullRequest struct {
	Installation int64
	Repository   Repository
	Action       string
	Number       int
	Title, Body  string
	Branch, Base string // Base is the main branch without one
	State        string // open without one
	Merged       bool
	Author       string
	UpdatedAt    time.Time
}

// JSON returns the body of the webhook.
func (p PullRequest) JSON() []byte {
	if p.Base == "" {
		p.Base = p.Repository.DefaultBranch
	}
	if p.State == "" {
		p.State = "open"
	}
	var body any
	if p.Body != "" {
		body = p.Body // GitHub sends null for none
	}
	encoded, err := json.Marshal(map[string]any{
		"action": p.Action, "number": p.Number, "installation": map[string]any{"id": p.Installation}, "repository": p.Repository,
		"sender": map[string]any{"login": p.Author},
		"pull_request": map[string]any{
			"number": p.Number, "title": p.Title, "body": body, "state": p.State, "merged": p.Merged, "updated_at": p.UpdatedAt.UTC().Format(time.RFC3339),
			"html_url": fmt.Sprintf("https://github.com/%s/pull/%d", p.Repository.FullName, p.Number), "user": map[string]any{"login": p.Author},
			"head": map[string]any{"ref": p.Branch}, "base": map[string]any{"ref": p.Base},
		},
	})
	if err != nil {
		panic(err)
	}
	return encoded
}
