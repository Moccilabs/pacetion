// Package clerktest is a server that acts as Clerk: it signs tokens and reports, knows people, and
// brings a small page in place of the form that Clerk shows in the browser. The tests have no other
// Clerk. Nothing here says how the real form looks or works.
package clerktest

import (
	"crypto/rand"
	"crypto/rsa"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"

	"github.com/Moccilabs/pacetion/internal/platform/config"
	"github.com/Moccilabs/pacetion/internal/platform/webhook"
)

// The secrets of the application. They protect nothing.
const (
	SecretKey     = "sk_test_fake"
	WebhookSecret = "whsec_ZmFrZSBjbGVyayB3ZWJob29rIHNlY3JldA=="
)

// PublishableKey returns the key for the browser of an application at an address such as
// https://clerk.example.com.
func PublishableKey(issuer string) string {
	return "pk_test_" + base64.StdEncoding.EncodeToString([]byte(strings.TrimPrefix(issuer, "https://")+"$"))
}

// Person is somebody at Clerk.
type Person struct {
	ID, FirstName, LastName, Email string
	Unverified                     bool // the address is not confirmed
	Banned                         bool
}

// Clerk is one application. The zero value is not usable: call New.
type Clerk struct {
	// Issuer is its address. The API for servers has the same one here.
	Issuer string

	mu       sync.Mutex
	key      *rsa.PrivateKey
	keyID    string
	otherAPI bool // the secret key belongs to another application
	down     bool
	people   map[string]*Person
	sessions map[string]string // the person of each one that has not ended
	ended    []string
	asked    []string // method and path of all requests
	numbers  int
}

// New returns an application without people.
func New(issuer string) *Clerk {
	c := &Clerk{Issuer: issuer, people: map[string]*Person{}, sessions: map[string]string{}}
	c.ChangeKey()
	return c
}

// Config is what an installation needs to use it.
func (c *Clerk) Config() config.Cloud {
	return config.Cloud{PublishableKey: PublishableKey(c.Issuer), SecretKey: SecretKey, WebhookSecret: WebhookSecret, Issuer: c.Issuer, APIURL: c.Issuer}
}

// ChangeKey replaces the key that signs tokens.
func (c *Clerk) ChangeKey() {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		panic(err) // only when there is no randomness
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.key, c.keyID = key, c.id("ins")
}

// SetDown makes every request fail, or work again.
func (c *Clerk) SetDown(down bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.down = down
}

// SetOtherAPI makes the API for servers answer for another application, which knows nobody here.
func (c *Clerk) SetOtherAPI(other bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.otherAPI = other
}

// id returns a new ID. The caller holds the lock.
func (c *Clerk) id(kind string) string {
	c.numbers++
	return fmt.Sprintf("%s_%s%d", kind, strings.ToLower(rand.Text()[:12]), c.numbers)
}

// Save adds a person, or changes the one with the ID. It returns the ID.
func (c *Clerk) Save(p Person) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if p.ID == "" {
		p.ID = c.id("user")
	}
	c.people[p.ID] = &p
	if p.Banned {
		c.endSessionsOf(p.ID)
	}
	return p.ID
}

// Delete removes a person. Their sessions end.
func (c *Clerk) Delete(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.people, id)
	c.endSessionsOf(id)
}

func (c *Clerk) endSessionsOf(person string) {
	for id, of := range c.sessions {
		if of == person {
			delete(c.sessions, id)
		}
	}
}

// StartSession signs a person in, and returns the ID of the session.
func (c *Clerk) StartSession(person string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	id := c.id("sess")
	c.sessions[id] = person
	return id
}

// Ended returns the sessions that somebody has ended with the API, in this order.
func (c *Clerk) Ended() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.ended)
}

// Asked returns how many requests there have been to paths that start like this, such as "GET /v1/users".
func (c *Clerk) Asked(prefix string) (n int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, request := range c.asked {
		if strings.HasPrefix(request, prefix) {
			n++
		}
	}
	return n
}

// Claims is what a token says.
type Claims map[string]any

// Claims returns what a token of the session says to a website, for a minute.
func (c *Clerk) Claims(website, person, session string) Claims {
	now := time.Now()
	return Claims{
		"iss": c.Issuer, "azp": website, "sub": person, "sid": session, "sts": "active", "v": 2,
		"iat": now.Unix(), "nbf": now.Add(-10 * time.Second).Unix(), "exp": now.Add(time.Minute).Unix(),
	}
}

// With returns a copy with another value. nil takes the claim out.
func (c Claims) With(name string, value any) Claims {
	changed := Claims{}
	for n, v := range c {
		changed[n] = v
	}
	if changed[name] = value; value == nil {
		delete(changed, name)
	}
	return changed
}

// Sign returns the token with these claims.
func (c *Clerk) Sign(claims Claims) string {
	c.mu.Lock()
	key, id := c.key, c.keyID
	c.mu.Unlock()
	return SignWith(jose.RS256, key, id, claims)
}

// SignWith returns a token with any key and any algorithm.
func SignWith(algorithm jose.SignatureAlgorithm, key any, keyID string, claims Claims) string {
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: algorithm, Key: jose.JSONWebKey{Key: key, KeyID: keyID}}, nil)
	if err != nil {
		panic(err)
	}
	token, err := jwt.Signed(signer).Claims(map[string]any(claims)).Serialize()
	if err != nil {
		panic(err)
	}
	return token
}

// KeyID returns the ID of the key that signs tokens.
func (c *Clerk) KeyID() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.keyID
}

// Modulus returns what everybody knows of that key.
func (c *Clerk) Modulus() []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.key.N.Bytes()
}

// SignIn starts a session and returns a token for a website.
func (c *Clerk) SignIn(website, person string) string {
	return c.Sign(c.Claims(website, person, c.StartSession(person)))
}

// Report returns the body of a report about a person, such as user.deleted, and its headers.
func (c *Clerk) Report(kind, person string) (body []byte, header http.Header) {
	c.mu.Lock()
	data := map[string]any{"id": person, "object": "user", "deleted": true}
	if p := c.people[person]; p != nil {
		data = toJSON(p)
	}
	id := c.id("msg")
	c.mu.Unlock()
	body, err := json.Marshal(map[string]any{"object": "event", "type": kind, "timestamp": time.Now().UnixMilli(), "data": data})
	if err != nil {
		panic(err)
	}
	if header, err = webhook.SignSvix(WebhookSecret, id, time.Now(), body); err != nil {
		panic(err)
	}
	header.Set("Content-Type", "application/json")
	return body, header
}

func toJSON(p *Person) map[string]any {
	status := "verified"
	if p.Unverified {
		status = "unverified"
	}
	return map[string]any{
		"id": p.ID, "object": "user", "first_name": p.FirstName, "last_name": p.LastName, "banned": p.Banned,
		"primary_email_address_id": "idn_" + p.ID,
		"email_addresses": []any{
			map[string]any{"id": "idn_other", "email_address": "other." + p.Email, "verification": nil},
			map[string]any{"id": "idn_" + p.ID, "email_address": p.Email, "verification": map[string]any{"status": status}},
		},
	}
}

//go:embed clerk.browser.js
var browserScript []byte

// Handler answers the browser and the servers.
func (c *Clerk) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/jwks.json", func(w http.ResponseWriter, _ *http.Request) { c.writeKeys(w, false) })
	mux.HandleFunc("GET /v1/jwks", c.server(func(w http.ResponseWriter, _ *http.Request) { c.writeKeys(w, true) }))
	mux.HandleFunc("GET /v1/users/{id}", c.server(func(w http.ResponseWriter, r *http.Request) {
		c.mu.Lock()
		defer c.mu.Unlock()
		p := c.people[r.PathValue("id")]
		if p == nil || c.otherAPI {
			write(w, http.StatusNotFound, map[string]any{"errors": []any{map[string]any{"code": "resource_not_found"}}})
			return
		}
		write(w, http.StatusOK, toJSON(p))
	}))
	mux.HandleFunc("GET /v1/users", c.server(func(w http.ResponseWriter, r *http.Request) {
		c.mu.Lock()
		defer c.mu.Unlock()
		found := []any{}
		for _, id := range r.URL.Query()["user_id"] {
			if p := c.people[id]; p != nil && !c.otherAPI {
				found = append(found, toJSON(p))
			}
		}
		write(w, http.StatusOK, found)
	}))
	mux.HandleFunc("POST /v1/sessions/{id}/revoke", c.server(func(w http.ResponseWriter, r *http.Request) {
		c.mu.Lock()
		defer c.mu.Unlock()
		id := r.PathValue("id")
		c.ended = append(c.ended, id)
		if _, open := c.sessions[id]; !open {
			write(w, http.StatusNotFound, map[string]any{"errors": []any{map[string]any{"code": "resource_not_found"}}})
			return
		}
		delete(c.sessions, id)
		write(w, http.StatusOK, map[string]any{"id": id, "status": "revoked"})
	}))
	c.addBrowser(mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c.mu.Lock()
		c.asked = append(c.asked, r.Method+" "+r.URL.Path)
		down := c.down
		c.mu.Unlock()
		if down {
			http.Error(w, "out of order", http.StatusServiceUnavailable)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

// server is for requests that need the secret key.
func (c *Clerk) server(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+SecretKey {
			write(w, http.StatusUnauthorized, map[string]any{"errors": []any{map[string]any{"code": "authentication_invalid"}}})
			return
		}
		next(w, r)
	}
}

func (c *Clerk) writeKeys(w http.ResponseWriter, forServers bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	id := c.keyID
	if forServers && c.otherAPI {
		id = "ins_another"
	}
	write(w, http.StatusOK, jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &c.key.PublicKey, KeyID: id, Algorithm: string(jose.RS256), Use: "sig"}}})
}

func write(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body) // the client is gone
}

// browserCookie has the session of a browser.
const browserCookie = "__client"

// addBrowser adds what the page in clerk.browser.js needs. A password is asked for, but not checked.
func (c *Clerk) addBrowser(mux *http.ServeMux) {
	allow := func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if origin := r.Header.Get("Origin"); origin != "" {
				w.Header().Set("Access-Control-Allow-Origin", origin)
				w.Header().Set("Access-Control-Allow-Credentials", "true")
				w.Header().Set("Vary", "Origin")
			}
			next(w, r)
		}
	}
	mux.HandleFunc("GET /npm/", allow(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/javascript")
		_, _ = w.Write(browserScript)
	}))
	// Without a type for JSON these are simple requests, so the browser does not ask first.
	session := func(r *http.Request) string {
		cookie, err := r.Cookie(browserCookie)
		if err != nil {
			return ""
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		if _, open := c.sessions[cookie.Value]; !open {
			return ""
		}
		return cookie.Value
	}
	answer := func(w http.ResponseWriter, id string) {
		c.mu.Lock()
		defer c.mu.Unlock()
		p := c.people[c.sessions[id]]
		if p == nil {
			write(w, http.StatusOK, map[string]any{})
			return
		}
		write(w, http.StatusOK, map[string]any{"session_id": id, "user_id": p.ID, "email": p.Email})
	}
	mux.HandleFunc("GET /v1/client", allow(func(w http.ResponseWriter, r *http.Request) { answer(w, session(r)) }))
	mux.HandleFunc("POST /v1/client/sign_ups", allow(func(w http.ResponseWriter, r *http.Request) {
		c.start(w, c.Save(Person{FirstName: r.PostFormValue("first_name"), LastName: r.PostFormValue("last_name"), Email: r.PostFormValue("email")}), answer)
	}))
	mux.HandleFunc("POST /v1/client/sign_ins", allow(func(w http.ResponseWriter, r *http.Request) {
		email, found := r.PostFormValue("email"), ""
		c.mu.Lock()
		for id, p := range c.people {
			if strings.EqualFold(p.Email, email) && !p.Banned {
				found = id
			}
		}
		c.mu.Unlock()
		if found == "" {
			write(w, http.StatusUnprocessableEntity, map[string]any{"message": "Couldn't find your account."})
			return
		}
		c.start(w, found, answer)
	}))
	mux.HandleFunc("POST /v1/client/sign_out", allow(func(w http.ResponseWriter, r *http.Request) {
		c.mu.Lock()
		if cookie, err := r.Cookie(browserCookie); err == nil {
			delete(c.sessions, cookie.Value)
		}
		c.mu.Unlock()
		write(w, http.StatusOK, map[string]any{})
	}))
	mux.HandleFunc("POST /v1/client/token", allow(func(w http.ResponseWriter, r *http.Request) {
		id := session(r)
		if id == "" {
			write(w, http.StatusUnauthorized, map[string]any{})
			return
		}
		c.mu.Lock()
		person := c.sessions[id]
		c.mu.Unlock()
		write(w, http.StatusOK, map[string]any{"jwt": c.Sign(c.Claims(r.Header.Get("Origin"), person, id))})
	}))
}

func (c *Clerk) start(w http.ResponseWriter, person string, answer func(http.ResponseWriter, string)) {
	id := c.StartSession(person)
	http.SetCookie(w, &http.Cookie{Name: browserCookie, Value: id, Path: "/", MaxAge: 7 * 24 * 3600, HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode})
	answer(w, id)
}

// Find returns the ID of the person with an address.
func (c *Clerk) Find(email string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for id, p := range c.people {
		if p.Email == email {
			return id, nil
		}
	}
	return "", errors.New("there is nobody with the address " + email)
}

// Get returns the person with the ID.
func (c *Clerk) Get(id string) Person {
	c.mu.Lock()
	defer c.mu.Unlock()
	if p := c.people[id]; p != nil {
		return *p
	}
	return Person{}
}
