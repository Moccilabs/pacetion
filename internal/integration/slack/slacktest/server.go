// Package slacktest has a server that acts as Slack in tests: it knows apps with their tokens and the
// people of their workspaces, and it keeps the messages that it got. Nothing here talks to Slack.
package slacktest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Permissions are the scopes that the app needs.
const Permissions = "chat:write,im:write,users:read,users:read.email"

// User is somebody in a Slack workspace.
type User struct {
	ID, Email    string
	Deleted, Bot bool
}

// App is one app in one Slack workspace.
type App struct {
	Team   string // such as acme, for acme.slack.com
	Scopes string // Permissions, unless some are missing
	Users  []User
	// Refuses is the error that every request gets, such as token_revoked.
	Refuses string
}

// Message is one that has arrived.
type Message struct {
	Team string    `json:"team"`
	To   string    `json:"to"` // the email address
	At   time.Time `json:"at"`
	// Shown is what people read, and URL where its link leads.
	Shown string `json:"shown"`
	URL   string `json:"url"`
	// Form is everything that was sent.
	Form url.Values `json:"form"`
}

// Server is a Slack with some apps. The zero value has none.
type Server struct {
	mu       sync.Mutex
	apps     map[string]*App
	pageSize int
	down     bool
	broken   bool
	lost     int
	limited  int
	pause    int
	hold     func()
	during   map[string]func()
	last     map[string]time.Time
	requests []string
	messages []Message
}

// Add adds an app, or replaces the one with this token.
func (s *Server) Add(token string, app *App) {
	s.Change(func() {
		if s.apps == nil {
			s.apps, s.last = map[string]*App{}, map[string]time.Time{}
		}
		if app.Scopes == "" {
			app.Scopes = Permissions
		}
		s.apps[token] = app
	})
}

// Change runs fn while no request is answered, to change what is in an app.
func (s *Server) Change(fn func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn()
}

// SetPageSize makes pages of people shorter than the caller asks for.
func (s *Server) SetPageSize(size int) { s.Change(func() { s.pageSize = size }) }

// SetDown makes every answer an error, or no longer.
func (s *Server) SetDown(down bool) { s.Change(func() { s.down = down }) }

// SetBroken makes every answer say that something went wrong inside Slack, or no longer.
func (s *Server) SetBroken(broken bool) { s.Change(func() { s.broken = broken }) }

// During runs fn once, after the next request of a method was decided and before its answer.
func (s *Server) During(method string, fn func()) {
	s.Change(func() { s.during = map[string]func(){method: fn} })
}

// Lose takes the next messages without ever answering.
func (s *Server) Lose(count int) { s.Change(func() { s.lost = count }) }

// Limit refuses the next messages and pages of people, and asks for a pause.
func (s *Server) Limit(count, seconds int) { s.Change(func() { s.limited, s.pause = count, seconds }) }

// Hold runs fn when a message arrives, before the answer. nil stops that.
func (s *Server) Hold(fn func()) { s.Change(func() { s.hold = fn }) }

// Messages returns what has arrived so far.
func (s *Server) Messages() []Message {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.messages)
}

// Requests returns the methods that were called so far.
func (s *Server) Requests() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.requests)
}

// ServeHTTP implements http.Handler.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	method, ok := strings.CutPrefix(r.URL.Path, "/api/")
	if !ok || r.Method != http.MethodPost || r.ParseForm() != nil {
		http.NotFound(w, r)
		return
	}
	token, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	s.mu.Lock()
	hold, status, body := s.answer(method, token, r.PostForm, w.Header())
	during := s.during[method]
	delete(s.during, method)
	s.mu.Unlock()
	if hold != nil {
		hold()
	}
	if during != nil {
		during()
	}
	if status == 0 {
		panic(http.ErrAbortHandler) // closes the connection without an answer
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body) // the client is gone; nothing left to tell it
}

type object = map[string]any

func no(code string) object { return object{"ok": false, "error": code} }

func (s *Server) answer(method, token string, form url.Values, header http.Header) (hold func(), status int, body object) {
	s.requests = append(s.requests, method)
	if s.down {
		return nil, http.StatusServiceUnavailable, no("service_unavailable")
	}
	if s.broken {
		return nil, http.StatusOK, no("internal_error")
	}
	app := s.apps[token]
	switch {
	case app == nil:
		return nil, http.StatusOK, no("invalid_auth")
	case app.Refuses != "":
		return nil, http.StatusOK, no(app.Refuses)
	}
	header.Set("X-OAuth-Scopes", app.Scopes)
	needs := map[string]string{"users.list": "users:read", "users.lookupByEmail": "users:read.email", "conversations.open": "im:write", "chat.postMessage": "chat:write"}
	if scope := needs[method]; scope != "" && !slices.Contains(strings.Split(app.Scopes, ","), scope) {
		return nil, http.StatusOK, no("missing_scope")
	}
	if s.limited > 0 && (method == "users.list" || method == "chat.postMessage") {
		s.limited--
		return tooMany(header, s.pause)
	}
	switch method {
	case "auth.test":
		body = object{"ok": true, "url": "https://" + app.Team + ".slack.com/", "team": app.Team, "team_id": "T" + app.Team, "user_id": "UBOT", "bot_id": "B" + app.Team}
		if strings.HasPrefix(token, "xoxp-") {
			delete(body, "bot_id")
		}
		return nil, http.StatusOK, body
	case "users.list":
		return nil, http.StatusOK, s.page(app, form)
	case "users.lookupByEmail":
		for _, u := range app.Users {
			if !u.Deleted && strings.EqualFold(u.Email, form.Get("email")) {
				return nil, http.StatusOK, object{"ok": true, "user": u.body()}
			}
		}
		return nil, http.StatusOK, no("users_not_found")
	case "conversations.open":
		if u := app.user(form.Get("users")); u == nil || u.Deleted {
			return nil, http.StatusOK, no("user_not_found")
		}
		return nil, http.StatusOK, object{"ok": true, "channel": object{"id": "D" + form.Get("users")}}
	case "chat.postMessage":
		return s.post(app, form, header)
	}
	return nil, http.StatusOK, no("unknown_method")
}

func tooMany(header http.Header, seconds int) (hold func(), status int, body object) {
	header.Set("Retry-After", strconv.Itoa(seconds))
	return nil, http.StatusTooManyRequests, no("ratelimited")
}

func (a *App) user(id string) *User {
	for n := range a.Users {
		if a.Users[n].ID == id {
			return &a.Users[n]
		}
	}
	return nil
}

func (u User) body() object {
	return object{"id": u.ID, "deleted": u.Deleted, "is_bot": u.Bot, "profile": object{"email": u.Email}}
}

// page answers with some people, and a cursor when there are more.
func (s *Server) page(app *App, form url.Values) object {
	size, _ := strconv.Atoi(form.Get("limit"))
	if s.pageSize > 0 {
		size = min(size, s.pageSize)
	}
	from, _ := strconv.Atoi(form.Get("cursor"))
	from = min(from, len(app.Users))
	until := min(from+max(size, 1), len(app.Users))
	members := []object{}
	for _, u := range app.Users[from:until] {
		members = append(members, u.body())
	}
	next := ""
	if until < len(app.Users) {
		next = strconv.Itoa(until)
	}
	return object{"ok": true, "members": members, "response_metadata": object{"next_cursor": next}}
}

type element struct {
	Type, Text, URL string
	Elements        []element
}

// post takes one message, at most one in a second for each conversation.
func (s *Server) post(app *App, form url.Values, header http.Header) (hold func(), status int, body object) {
	conversation := app.Team + "/" + form.Get("channel")
	if time.Since(s.last[conversation]) < time.Second {
		return tooMany(header, 1)
	}
	id, _ := strings.CutPrefix(form.Get("channel"), "D")
	u := app.user(id)
	var blocks []element
	if err := json.Unmarshal([]byte(form.Get("blocks")), &blocks); u == nil || err != nil {
		return nil, http.StatusOK, no("channel_not_found")
	}
	m := Message{Team: app.Team, To: u.Email, At: time.Now(), Form: form}
	var read func(all []element)
	read = func(all []element) {
		for _, e := range all {
			m.Shown += e.Text
			if e.Type == "link" {
				m.URL = e.URL
			}
			read(e.Elements)
		}
	}
	read(blocks)
	s.last[conversation] = m.At
	s.messages = append(s.messages, m)
	if s.lost > 0 {
		s.lost--
		return s.hold, 0, nil
	}
	return s.hold, http.StatusOK, object{"ok": true, "channel": form.Get("channel"), "ts": fmt.Sprintf("%d.000100", m.At.Unix())}
}
