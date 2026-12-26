package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Moccilabs/pacetion/internal/platform/config"
	"github.com/Moccilabs/pacetion/internal/platform/dbtest"
	"github.com/Moccilabs/pacetion/internal/platform/event"
)

func TestMain(m *testing.M) { dbtest.Main(m) }

const (
	password  = "correct horse battery"
	secretKey = "test-secret-key-test-secret-key-test"
	// maxFileBytes is the limit in tests that do not choose another one.
	maxFileBytes = 1 << 20
)

// instance is a running Pacetion with its own database.
type instance struct {
	app   *app
	url   string
	owner *pgxpool.Pool // sees everything, for checking results

	transport http.RoundTripper // trusts the certificate of an https instance
}

func start(t *testing.T, options ...func(*config.App)) *instance {
	t.Helper()
	d := dbtest.New(t)
	server := httptest.NewUnstartedServer(nil)
	base := &url.URL{Scheme: "http", Host: server.Listener.Addr().String()}
	cfg := config.App{BaseURL: base, DatabaseURL: d.AppURL(), SecretKey: secretKey, DataDir: t.TempDir(), MaxFileBytes: maxFileBytes}
	for _, option := range options {
		option(&cfg)
	}
	a, err := newApp(t.Context(), cfg, slog.New(slog.DiscardHandler), false)
	if err != nil {
		t.Fatal(err)
	}
	a.live.Start()
	server.Config.Handler = a.handler()
	if cfg.BaseURL.Scheme == "https" {
		server.StartTLS()
	} else {
		server.Start()
	}
	t.Cleanup(server.Close)
	t.Cleanup(a.close) // first, because it ends the open streams
	i := &instance{app: a, url: server.URL, owner: dbtest.Pool(t, d.OwnerURL()), transport: server.Client().Transport}
	t.Cleanup(func() { i.checkFields(t) })
	return i
}

// checkFields compares everything that a test has published with the registry of the package event.
// A field that is missing there would only be recorded as changed, like a secret.
func (i *instance) checkFields(t *testing.T) {
	t.Helper()
	rows, err := i.owner.Query(context.Background(), `
		SELECT type, field FROM events, jsonb_object_keys(changes) field UNION SELECT type, field FROM instance_events, jsonb_object_keys(changes) field`)
	if err != nil {
		t.Error(err)
		return
	}
	kinds := event.Kinds()
	var name, field string
	if _, err := pgx.ForEachRow(rows, []any{&name, &field}, func() error {
		if !slices.Contains(strings.Fields(kinds[name].Fields), field) {
			t.Errorf("%s has the field %s, which is not in registry.go of the package event", name, field)
		}
		return nil
	}); err != nil {
		t.Error(err)
	}
}

func (i *instance) count(t *testing.T, query string, args ...any) (n int) {
	t.Helper()
	if err := i.owner.QueryRow(t.Context(), query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// client is one browser.
type client struct {
	t     *testing.T
	url   string
	http  *http.Client
	owner *pgxpool.Pool // of the database
}

func (i *instance) client(t *testing.T) *client {
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return &client{t: t, url: i.url, http: &http.Client{Jar: jar, Transport: i.transport}, owner: i.owner}
}

type response struct {
	status int
	header http.Header
	raw    string
	body   map[string]any
}

func (r response) code() string {
	if r.status < http.StatusBadRequest {
		return "" // the code of a work item is something else
	}
	code, _ := r.body["code"].(string)
	return code
}

type object map[string]any

func (c *client) do(method, path string, body any, headers ...string) response {
	c.t.Helper()
	var payload io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			c.t.Fatal(err)
		}
		payload = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(c.t.Context(), method, c.url+path, payload)
	if err != nil {
		c.t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	return c.send(req)
}

func (c *client) send(req *http.Request) response {
	c.t.Helper()
	res, err := c.http.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		c.t.Fatal(err)
	}
	out := response{status: res.StatusCode, header: res.Header, raw: string(raw)}
	_ = json.Unmarshal(raw, &out.body) // not every response is a JSON object
	return out
}

func (c *client) get(path string) response { c.t.Helper(); return c.do(http.MethodGet, path, nil) }
func (c *client) post(path string, body any) response {
	c.t.Helper()
	return c.do(http.MethodPost, path, body)
}

func (r response) want(t *testing.T, status int, code string) response {
	t.Helper()
	if r.status != status || r.code() != code {
		t.Fatalf("got %d %q, want %d %q\n%s", r.status, r.code(), status, code, r.raw)
	}
	return r
}

func setupBody(token string) object {
	return object{"token": token, "name": "Rafi Pratama", "email": "Rafi@Company.com", "password": password}
}

// startWithAdmin returns an instance whose first account is signed in.
func startWithAdmin(t *testing.T, options ...func(*config.App)) (*instance, *client) {
	t.Helper()
	i := start(t, options...)
	token, err := i.app.identity.IssueSetupToken(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	c := i.client(t)
	c.post("/api/v1/setup", setupBody(token)).want(t, http.StatusCreated, "")
	return i, c
}

// addUser creates an account outside every workspace and signs it in. It copies the
// first account's password.
func (i *instance) addUser(t *testing.T, email string) *client {
	t.Helper()
	_, err := i.owner.Exec(t.Context(), `INSERT INTO users (id, name, email, password_hash)
		SELECT $1, 'Maya', $2, password_hash FROM users LIMIT 1`, uuid.New(), email)
	if err != nil {
		t.Fatal(err)
	}
	c := i.client(t)
	c.post("/api/v1/auth/login", object{"email": email, "password": password}).want(t, http.StatusOK, "")
	return c
}

func login(c *client, email, password string) response {
	return c.post("/api/v1/auth/login", object{"email": email, "password": password})
}

// E01-REQ-04, E01-REQ-32
func TestSetupCreatesTheInstanceAdminAndSignsIn(t *testing.T) {
	t.Parallel()
	i := start(t)
	c := i.client(t)
	if r := c.get("/api/v1/instance"); r.body["setup_required"] != true {
		t.Fatalf("setup_required = %v before setup", r.body["setup_required"])
	}
	token, err := i.app.identity.IssueSetupToken(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if n := i.count(t, "SELECT count(*) FROM instance_setup WHERE position($1::bytea IN token_hash) > 0", []byte(token)); n != 0 {
		t.Error("the database stores the setup token itself")
	}

	r := c.post("/api/v1/setup", setupBody(token)).want(t, http.StatusCreated, "")
	if r.body["email"] != "rafi@company.com" || r.body["is_instance_admin"] != true {
		t.Errorf("created %v", r.body)
	}
	cookie := r.header.Get("Set-Cookie")
	if !strings.Contains(cookie, "HttpOnly") || !strings.Contains(cookie, "SameSite=Lax") {
		t.Errorf("session cookie = %q", cookie)
	}
	if r := c.get("/api/v1/me").want(t, http.StatusOK, ""); r.body["name"] != "Rafi Pratama" {
		t.Errorf("me = %v", r.body)
	}
	if r := c.get("/api/v1/instance"); r.body["setup_required"] != false {
		t.Error("setup is still required")
	}
	if n := i.count(t, "SELECT count(*) FROM instance_events WHERE type = 'instance.first_account_created' AND created_at > now() - interval '1 minute'"); n != 1 {
		t.Errorf("%d records of the first account, want 1", n)
	}
	if again, err := i.app.identity.IssueSetupToken(t.Context()); err != nil || again != "" {
		t.Errorf("a restart after setup issued token %q (err %v)", again, err)
	}
}

// E01-REQ-05
func TestSetupRefusesBadAndUsedTokens(t *testing.T) {
	t.Parallel()
	i := start(t)
	c := i.client(t)
	c.post("/api/v1/setup", setupBody("anything")).want(t, http.StatusForbidden, "setup_token_invalid")

	old, err := i.app.identity.IssueSetupToken(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	token, err := i.app.identity.IssueSetupToken(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "wrong", old} {
		c.post("/api/v1/setup", setupBody(bad)).want(t, http.StatusForbidden, "setup_token_invalid")
	}
	if n := i.count(t, "SELECT count(*) FROM users"); n != 0 {
		t.Fatalf("%d users after refused setups", n)
	}

	body := setupBody(token)
	body["email"], body["name"] = "Rafi <rafi@company.com>", " "
	if r := c.post("/api/v1/setup", body).want(t, http.StatusUnprocessableEntity, "validation_failed"); len(r.body["errors"].([]any)) != 2 {
		t.Errorf("errors = %v", r.body["errors"])
	}
	c.post("/api/v1/setup", setupBody(token)).want(t, http.StatusCreated, "")
	c.post("/api/v1/setup", setupBody(token)).want(t, http.StatusForbidden, "setup_completed")
	if n := i.count(t, "SELECT count(*) FROM users"); n != 1 {
		t.Errorf("%d users, want 1", n)
	}
}

// E01-REQ-05
func TestParallelSetupsCreateOneUser(t *testing.T) {
	t.Parallel()
	i := start(t)
	token, err := i.app.identity.IssueSetupToken(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	const parallel = 6
	statuses := make(chan int, parallel)
	var wg sync.WaitGroup
	for n := range parallel {
		c := i.client(t)
		wg.Go(func() {
			body := setupBody(token)
			body["email"] = "user" + strconv.Itoa(n) + "@company.com"
			statuses <- c.post("/api/v1/setup", body).status
		})
	}
	wg.Wait()
	close(statuses)
	got := map[int]int{}
	for s := range statuses {
		got[s]++
	}
	if got[http.StatusCreated] != 1 || got[http.StatusForbidden] != parallel-1 {
		t.Errorf("statuses = %v", got)
	}
	if n := i.count(t, "SELECT count(*) FROM users"); n != 1 {
		t.Errorf("%d users, want 1", n)
	}
}

// E01-REQ-06
func TestRegistrationIsClosed(t *testing.T) {
	t.Parallel()
	i, _ := startWithAdmin(t)
	for _, body := range []object{
		{"name": "Eve", "email": "eve@example.com", "password": password},
		{"name": "Eve", "email": "eve@example.com", "password": password, "token": ""},
	} {
		i.client(t).post("/api/v1/auth/register", body).want(t, http.StatusForbidden, "registration_closed")
	}
	if n := i.count(t, "SELECT count(*) FROM users"); n != 1 {
		t.Errorf("%d users, want 1", n)
	}
}

// E01-REQ-07
func TestLogin(t *testing.T) {
	t.Parallel()
	i, _ := startWithAdmin(t)
	c := i.client(t)
	r := login(c, " RAFI@company.com ", password).want(t, http.StatusOK, "")
	if strings.Contains(r.header.Get("Set-Cookie"), "Max-Age") {
		t.Error("the session survives closing the browser without being asked to")
	}
	c.get("/api/v1/me").want(t, http.StatusOK, "")

	r = c.post("/api/v1/auth/login", object{"email": "rafi@company.com", "password": password, "remember": true}).want(t, http.StatusOK, "")
	if !strings.Contains(r.header.Get("Set-Cookie"), "Max-Age=2592000") {
		t.Errorf("remembered session cookie = %q", r.header.Get("Set-Cookie"))
	}
	if n := i.count(t, "SELECT count(*) FROM login_attempts"); n != 0 {
		t.Errorf("%d attempts counted for successful sign-ins", n)
	}

	if _, err := i.owner.Exec(t.Context(), "UPDATE sessions SET expires_at = now()"); err != nil {
		t.Fatal(err)
	}
	c.get("/api/v1/me").want(t, http.StatusUnauthorized, "unauthenticated")
}

// E01-REQ-08
func TestLoginDoesNotRevealWhichEmailsExist(t *testing.T) {
	t.Parallel()
	i, _ := startWithAdmin(t)
	c := i.client(t)
	attempt := func(email string) (response, time.Duration) {
		begin := time.Now()
		r := login(c, email, "wrong password").want(t, http.StatusUnauthorized, "invalid_credentials")
		delete(r.body, "request_id")
		return r, time.Since(begin)
	}
	// The fastest of several tries is the least disturbed by other tests. On a busy machine it takes
	// more of them, and no number of tries hides an answer that skips the slow hash.
	fastestKnown, fastestUnknown := time.Hour, time.Hour
	differ := func() bool { return fastestUnknown < fastestKnown/2 || fastestKnown < fastestUnknown/2 }
	for n := 0; n < 5 || n < 30 && differ(); n++ {
		if _, err := i.owner.Exec(t.Context(), "DELETE FROM login_attempts"); err != nil {
			t.Fatal(err)
		}
		known, d1 := attempt("rafi@company.com")
		unknown, d2 := attempt("nobody@company.com")
		fastestKnown, fastestUnknown = min(fastestKnown, d1), min(fastestUnknown, d2)
		a, _ := json.Marshal(known.body)
		b, _ := json.Marshal(unknown.body)
		if !bytes.Equal(a, b) {
			t.Fatalf("different answers:\n%s\n%s", a, b)
		}
	}
	if differ() {
		t.Errorf("a known email takes %v, an unknown one %v", fastestKnown, fastestUnknown)
	}
}

// E01-REQ-09
func TestLoginStopsGuessing(t *testing.T) {
	t.Parallel()
	i, _ := startWithAdmin(t)
	other := i.addUser(t, "maya@company.com")
	c := i.client(t)
	for range 10 {
		login(c, "rafi@company.com", "wrong password").want(t, http.StatusUnauthorized, "invalid_credentials")
	}
	r := login(c, "Rafi@company.com", password).want(t, http.StatusTooManyRequests, "too_many_attempts")
	seconds, err := strconv.Atoi(r.header.Get("Retry-After"))
	if err != nil || seconds < 14*60 || seconds > 15*60 {
		t.Errorf("Retry-After = %q", r.header.Get("Retry-After"))
	}
	login(other, "maya@company.com", password).want(t, http.StatusOK, "")

	// Refused attempts do not extend the wait: it ends 15 minutes after the failures.
	if _, err := i.owner.Exec(t.Context(), "UPDATE login_attempts SET attempted_at = attempted_at - interval '15 minutes'"); err != nil {
		t.Fatal(err)
	}
	login(c, "rafi@company.com", password).want(t, http.StatusOK, "")
}

// E01-REQ-09
func TestParallelGuessesCannotPassTheLimit(t *testing.T) {
	t.Parallel()
	i, _ := startWithAdmin(t)
	const parallel = 25
	statuses := make(chan int, parallel)
	var wg sync.WaitGroup
	for range parallel {
		c := i.client(t)
		wg.Go(func() { statuses <- login(c, "rafi@company.com", "wrong password").status })
	}
	wg.Wait()
	close(statuses)
	checked := 0
	for s := range statuses {
		if s == http.StatusUnauthorized {
			checked++
		}
	}
	if checked != 10 {
		t.Errorf("%d parallel guesses were checked, want 10", checked)
	}
}

// E01-REQ-10
func TestLogoutRevokesTheSessionOnTheServer(t *testing.T) {
	t.Parallel()
	i, c := startWithAdmin(t)
	base, _ := url.Parse(i.url)
	stolen := c.http.Jar.Cookies(base)
	if len(stolen) != 1 {
		t.Fatalf("cookies = %v", stolen)
	}
	r := c.do(http.MethodPost, "/api/v1/auth/logout", nil).want(t, http.StatusNoContent, "")
	if !strings.Contains(r.header.Get("Set-Cookie"), "Max-Age=0") {
		t.Errorf("logout keeps the cookie: %q", r.header.Get("Set-Cookie"))
	}
	replay := i.client(t)
	replay.http.Jar.SetCookies(base, stolen)
	replay.get("/api/v1/me").want(t, http.StatusUnauthorized, "unauthenticated")
	replay.do(http.MethodPost, "/api/v1/auth/logout", nil).want(t, http.StatusUnauthorized, "unauthenticated")
}

// E01-REQ-11, E01-REQ-32
func TestCreateWorkspace(t *testing.T) {
	t.Parallel()
	i, c := startWithAdmin(t)
	r := c.post("/api/v1/workspaces", object{"name": " Acme ", "slug": "acme", "team_size": "6-20", "use_cases": []string{"product", "design"}}).
		want(t, http.StatusCreated, "")
	if r.body["name"] != "Acme" || r.body["slug"] != "acme" || r.body["role"] != "owner" {
		t.Errorf("created %v", r.body)
	}
	c.post("/api/v1/workspaces", object{"name": "Second", "slug": "second"}).want(t, http.StatusCreated, "")
	if got := c.get("/api/v1/workspaces/acme").want(t, http.StatusOK, ""); got.raw != r.raw {
		t.Errorf("get returned %s, create returned %s", got.raw, r.raw)
	}

	for query, want := range map[string]int{
		"SELECT count(*) FROM memberships WHERE role = 'owner'":                                                             2,
		"SELECT count(*) FROM workspaces WHERE team_size = '6-20' AND use_cases = '{product,design}'":                       1,
		"SELECT count(*) FROM events WHERE type = 'workspace.created' AND actor_id IS NOT NULL":                             2,
		"SELECT count(*) FROM river_job WHERE kind = 'event.dispatch'":                                                      2,
		"SELECT count(*) FROM instance_events WHERE type = 'instance.first_workspace_created'":                              1,
		"SELECT count(*) FROM instance_events WHERE created_at BETWEEN now() - interval '1 minute' AND now()":               2,
		"SELECT count(*) FROM events e JOIN workspaces w ON w.id = e.workspace_id WHERE e.changes->'slug'->>'new' = w.slug": 2,
	} {
		if n := i.count(t, query); n != want {
			t.Errorf("%s = %d, want %d", query, n, want)
		}
	}
}

func TestListWorkspacesPages(t *testing.T) {
	t.Parallel()
	_, c := startWithAdmin(t)
	for _, slug := range []string{"one", "two", "three"} {
		c.post("/api/v1/workspaces", object{"name": slug, "slug": slug}).want(t, http.StatusCreated, "")
	}
	var got []string
	cursor := ""
	for page := 0; page == 0 || cursor != ""; page++ {
		if page > 3 {
			t.Fatal("the list never ends")
		}
		r := c.get("/api/v1/workspaces?limit=2&cursor="+cursor).want(t, http.StatusOK, "")
		for _, item := range r.body["items"].([]any) {
			got = append(got, item.(map[string]any)["slug"].(string))
		}
		cursor, _ = r.body["next_cursor"].(string)
	}
	if strings.Join(got, " ") != "one two three" {
		t.Errorf("listed %v", got)
	}
	c.get("/api/v1/workspaces?cursor=nonsense").want(t, http.StatusBadRequest, "invalid_cursor")
	c.get("/api/v1/workspaces?limit=101").want(t, http.StatusUnprocessableEntity, "validation_failed")
}

// E01-REQ-12
func TestWorkspaceSlugs(t *testing.T) {
	t.Parallel()
	i, c := startWithAdmin(t)
	c.post("/api/v1/workspaces", object{"name": "Acme", "slug": "acme"}).want(t, http.StatusCreated, "")
	for slug, reason := range map[string]any{
		"free-name": nil, "a1": nil,
		"acme": "taken", "settings": "reserved", "sign-in": "reserved", "api": "reserved",
		"a": "invalid", "Acme": "invalid", "-acme": "invalid", "acme-": "invalid", "a--b": "invalid",
		"a b": "invalid", "a/b": "invalid", "café": "invalid", "nul\x00": "invalid", strings.Repeat("a", 49): "invalid",
	} {
		r := c.get("/api/v1/workspace-slug-availability?slug="+url.QueryEscape(slug)).want(t, http.StatusOK, "")
		if r.body["available"] != (reason == nil) || r.body["reason"] != reason {
			t.Errorf("%q: %s, want reason %v", slug, r.raw, reason)
		}
	}
	c.post("/api/v1/workspaces", object{"name": "Acme", "slug": "acme"}).want(t, http.StatusConflict, "slug_taken")
	for _, slug := range []string{"settings", "Acme", ""} {
		c.post("/api/v1/workspaces", object{"name": "Acme", "slug": slug}).want(t, http.StatusUnprocessableEntity, "validation_failed")
	}
	i.client(t).get("/api/v1/workspace-slug-availability?slug=free").want(t, http.StatusUnauthorized, "unauthenticated")
}

// E01-REQ-12: when two people pick the same free URL, the unique index decides.
func TestParallelWorkspacesWithOneSlug(t *testing.T) {
	t.Parallel()
	i, c := startWithAdmin(t)
	const parallel = 6
	statuses := make(chan int, parallel)
	var wg sync.WaitGroup
	for range parallel {
		wg.Go(func() { statuses <- c.post("/api/v1/workspaces", object{"name": "Acme", "slug": "acme"}).status })
	}
	wg.Wait()
	close(statuses)
	got := map[int]int{}
	for s := range statuses {
		got[s]++
	}
	if got[http.StatusCreated] != 1 || got[http.StatusConflict] != parallel-1 {
		t.Errorf("statuses = %v", got)
	}
	if n := i.count(t, "SELECT count(*) FROM memberships"); n != 1 {
		t.Errorf("%d memberships, want 1", n)
	}
}

// INV-1, E01-REQ-13
func TestForeignWorkspaceLooksLikeAMissingOne(t *testing.T) {
	t.Parallel()
	i, rafi := startWithAdmin(t)
	maya := i.addUser(t, "maya@company.com")
	rafi.post("/api/v1/workspaces", object{"name": "Alpha", "slug": "alpha"}).want(t, http.StatusCreated, "")
	maya.post("/api/v1/workspaces", object{"name": "Beta", "slug": "beta"}).want(t, http.StatusCreated, "")

	foreign := maya.get("/api/v1/workspaces/alpha").want(t, http.StatusNotFound, "not_found")
	missing := maya.get("/api/v1/workspaces/no-such-workspace").want(t, http.StatusNotFound, "not_found")
	for _, r := range []response{foreign, missing} {
		delete(r.body, "request_id")
	}
	a, _ := json.Marshal(foreign.body)
	b, _ := json.Marshal(missing.body)
	if !bytes.Equal(a, b) {
		t.Errorf("different answers:\n%s\n%s", a, b)
	}
	maya.get("/api/v1/workspaces/%00").want(t, http.StatusNotFound, "not_found")

	// Being admin of the installation opens no workspace either.
	rafi.get("/api/v1/workspaces/beta").want(t, http.StatusNotFound, "not_found")
	r := maya.get("/api/v1/workspaces").want(t, http.StatusOK, "")
	if strings.Contains(r.raw, "alpha") || !strings.Contains(r.raw, "beta") {
		t.Errorf("maya's workspaces: %s", r.raw)
	}
	i.client(t).get("/api/v1/workspaces/alpha").want(t, http.StatusUnauthorized, "unauthenticated")
}

// INV-1: the database role of the app reads no events without a workspace.
func TestAppRoleReadsNothingWithoutAWorkspace(t *testing.T) {
	t.Parallel()
	i, c := startWithAdmin(t)
	c.post("/api/v1/workspaces", object{"name": "Alpha", "slug": "alpha"}).want(t, http.StatusCreated, "")
	if n := i.count(t, "SELECT count(*) FROM events"); n != 1 {
		t.Fatalf("%d events, want 1", n)
	}
	if err := i.app.db.InGlobal(t.Context(), func(tx pgx.Tx) error {
		var n int
		err := tx.QueryRow(t.Context(), "SELECT count(*) FROM events").Scan(&n)
		if n != 0 {
			t.Errorf("the app role sees %d events without a workspace", n)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

// AD-10
func TestCrossOriginWritesAreRefused(t *testing.T) {
	t.Parallel()
	i, c := startWithAdmin(t)
	body := object{"name": "Evil", "slug": "evil"}
	c.do(http.MethodPost, "/api/v1/workspaces", body, "Origin", "https://evil.example").want(t, http.StatusForbidden, "cross_origin_request")
	c.do(http.MethodPost, "/api/v1/workspaces", body, "Sec-Fetch-Site", "cross-site").want(t, http.StatusForbidden, "cross_origin_request")
	c.do(http.MethodPost, "/api/v1/auth/logout", nil, "Origin", "null").want(t, http.StatusForbidden, "cross_origin_request")
	if n := i.count(t, "SELECT count(*) FROM workspaces"); n != 0 {
		t.Errorf("%d workspaces after refused requests", n)
	}
	c.do(http.MethodPost, "/api/v1/workspaces", body, "Origin", i.url).want(t, http.StatusCreated, "")
	// The public address stays trusted when a proxy changes the Host header.
	c.http.Transport = hostRewriter("internal:8080")
	c.do(http.MethodPost, "/api/v1/workspaces", object{"name": "Proxy", "slug": "proxy"}, "Origin", i.url).want(t, http.StatusCreated, "")
}

type hostRewriter string

func (h hostRewriter) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Host = string(h)
	return http.DefaultTransport.RoundTrip(r)
}

func TestErrorsAreProblems(t *testing.T) {
	t.Parallel()
	i := start(t)
	c := i.client(t)
	for _, r := range []response{
		c.get("/api/v1/nothing-here").want(t, http.StatusNotFound, "not_found"),
		c.get("/api/v1/me").want(t, http.StatusUnauthorized, "unauthenticated"),
		c.do(http.MethodDelete, "/api/v1/me", nil).want(t, http.StatusMethodNotAllowed, "method_not_allowed"),
		c.post("/api/v1/auth/login", object{"password": "hunter2hunter2"}).want(t, http.StatusUnprocessableEntity, "validation_failed"),
	} {
		if ct := r.header.Get("Content-Type"); ct != "application/problem+json" {
			t.Errorf("Content-Type = %q for %s", ct, r.raw)
		}
		if id := r.header.Get("X-Request-Id"); id == "" || r.body["request_id"] != id {
			t.Errorf("request ID %q is not in %s", id, r.raw)
		}
	}
	if r := c.post("/api/v1/setup", object{"password": "short"}); strings.Contains(r.raw, "short\"") {
		t.Errorf("the error repeats the password: %s", r.raw)
	}

	// Internal errors keep their cause to the log.
	i.app.pool.Close()
	r := c.get("/api/v1/instance").want(t, http.StatusInternalServerError, "internal_error")
	if strings.Contains(r.raw, "pool") {
		t.Errorf("the error shows internals: %s", r.raw)
	}
	c.get("/healthz").want(t, http.StatusServiceUnavailable, "unhealthy")
}

// E01-REQ-01, INV-3
func TestOnePortServesAppAndAPI(t *testing.T) {
	t.Parallel()
	c := start(t).client(t)
	c.get("/healthz").want(t, http.StatusOK, "")
	c.get("/api/v1/openapi.json").want(t, http.StatusOK, "")
	c.get("/assets/missing.js").want(t, http.StatusNotFound, "not_found")
	r := c.get("/acme")
	if policy := r.header.Get("Content-Security-Policy"); !strings.Contains(policy, "default-src 'self'") || strings.Contains(policy, "http") {
		t.Errorf("Content-Security-Policy = %q", policy)
	}
}

// AD-8
func TestOpenAPIFileIsCurrent(t *testing.T) {
	t.Parallel()
	want, err := os.ReadFile("../../openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var got bytes.Buffer
	if err := printOpenAPI(&got); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got.Bytes(), want) {
		t.Error("openapi.yaml is out of date: run `make generate`")
	}
}

// E01-REQ-02
func TestCommands(t *testing.T) {
	t.Parallel()
	var stderr bytes.Buffer
	for _, args := range [][]string{nil, {"dance"}, {"serve", "extra"}, {"serve", "-nope"},
		{"reset-password"}, {"reset-password", "a@b.co", "extra"}, {"restore-workspace"},
		{"active-members", "extra"}, {"unread-notifications", "extra"}, {"active-members", "-week", "soon"}, {"active-members", "-week", "2999-01-01"}} {
		stderr.Reset()
		if err := run(t.Context(), args, io.Discard, &stderr); err != errUsage {
			t.Errorf("run(%q) = %v, want a usage error", args, err)
		}
		for _, command := range []string{"serve", "worker", "migrate", "reset-password", "restore-workspace", "active-members", "unread-notifications"} {
			if !strings.Contains(stderr.String(), command) {
				t.Errorf("run(%q) does not mention %s", args, command)
			}
		}
	}
}

// E01-REQ-02: `serve` runs jobs by default and stops cleanly; `worker` runs them too.
// E01-REQ-03: every command names all missing variables at once.
func TestCommandsNameEveryMissingVariable(t *testing.T) {
	app := []string{"PACETION_BASE_URL", "PACETION_SECRET_KEY", "PACETION_INTERNAL_SECRET", "PACETION_DATABASE_URL"}
	for command, names := range map[string][]string{
		"serve":                              app,
		"worker":                             app,
		"reset-password someone@company.com": app,
		"restore-workspace acme":             app,
		"active-members":                     app,
		"unread-notifications":               app,
		"migrate":                            {"PACETION_OWNER_DATABASE_URL", "PACETION_DATABASE_URL"},
	} {
		t.Run(command, func(t *testing.T) {
			for _, name := range names {
				t.Setenv(name, "")
			}
			err := run(t.Context(), strings.Fields(command), io.Discard, io.Discard)
			if err == nil {
				t.Fatal("the command started without its configuration")
			}
			for _, name := range names {
				if !strings.Contains(err.Error(), name) {
					t.Errorf("error does not name %s: %v", name, err)
				}
			}
		})
	}
}

func TestServeAndWorkerRunJobs(t *testing.T) {
	t.Parallel()
	for name, command := range map[string]func(*app, context.Context) error{"serve": (*app).serve, "worker": (*app).work} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			d := dbtest.New(t)
			cfg := config.App{BaseURL: &url.URL{Scheme: "http", Host: "localhost"}, DatabaseURL: d.AppURL(), ListenAddr: "127.0.0.1:0"}
			a, err := newApp(t.Context(), cfg, slog.New(slog.DiscardHandler), true)
			if err != nil {
				t.Fatal(err)
			}
			defer a.close()
			owner := dbtest.Pool(t, d.OwnerURL())
			if _, err := owner.Exec(t.Context(), "INSERT INTO login_attempts (id, email, attempted_at) VALUES (gen_random_uuid(), 'old@x', now() - interval '1 day')"); err != nil {
				t.Fatal(err)
			}
			ctx, stop := context.WithCancel(t.Context())
			defer stop()
			result := make(chan error, 1)
			go func() { result <- command(a, ctx) }()

			// The cleanup job runs once at start and removes the old attempt.
			for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(50 * time.Millisecond) {
				var n int
				if err := owner.QueryRow(t.Context(), "SELECT count(*) FROM login_attempts").Scan(&n); err != nil {
					t.Fatal(err)
				}
				if n == 0 {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("no job ran")
				}
			}
			stop()
			select {
			case err := <-result:
				if err != nil {
					t.Errorf("stopped with %v", err)
				}
			case <-time.After(20 * time.Second):
				t.Fatal("does not stop")
			}
		})
	}
}
