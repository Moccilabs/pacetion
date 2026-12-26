package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	netmail "net/mail"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"

	"github.com/Moccilabs/pacetion/internal/demo"
	"github.com/Moccilabs/pacetion/internal/identity"
	"github.com/Moccilabs/pacetion/internal/identity/clerk"
	"github.com/Moccilabs/pacetion/internal/integration"
	"github.com/Moccilabs/pacetion/internal/integration/github"
	"github.com/Moccilabs/pacetion/internal/integration/slack"
	"github.com/Moccilabs/pacetion/internal/notify"
	"github.com/Moccilabs/pacetion/internal/platform/config"
	"github.com/Moccilabs/pacetion/internal/platform/event"
	"github.com/Moccilabs/pacetion/internal/platform/mail"
	"github.com/Moccilabs/pacetion/internal/platform/signedid"
	"github.com/Moccilabs/pacetion/internal/platform/storage"
	"github.com/Moccilabs/pacetion/internal/platform/webhook"
	"github.com/Moccilabs/pacetion/internal/project"
	"github.com/Moccilabs/pacetion/internal/workspace"
)

const acme = "/api/v1/workspaces/acme"

// startWithWorkspace returns an instance with the workspace Acme and its owner Rafi.
func startWithWorkspace(t *testing.T, options ...func(*config.App)) (*instance, *client) {
	t.Helper()
	i, rafi := startWithAdmin(t, options...)
	rafi.post("/api/v1/workspaces", object{"name": "Acme", "slug": "acme"}).want(t, http.StatusCreated, "")
	return i, rafi
}

func withSMTP(cfg *config.App) {
	cfg.SMTP = &config.SMTP{URL: &url.URL{Scheme: "smtp", Host: "127.0.0.1:1"}, From: netmail.Address{Address: "pacetion@company.com"}}
}

func invitesBody(rows ...string) object {
	list := []object{}
	for n := 0; n < len(rows); n += 2 {
		list = append(list, object{"email": rows[n], "role": rows[n+1]})
	}
	return object{"invites": list}
}

func (r response) items(t *testing.T) []map[string]any {
	t.Helper()
	list, ok := r.body["items"].([]any)
	if !ok {
		t.Fatalf("no items in %s", r.raw)
	}
	items := make([]map[string]any, len(list))
	for n, item := range list {
		items[n] = item.(map[string]any)
	}
	return items
}

// invite invites one person and returns the invite.
func (c *client) invite(email, role string) map[string]any {
	c.t.Helper()
	return c.post(acme+"/invites", invitesBody(email, role)).want(c.t, http.StatusCreated, "").items(c.t)[0]
}

func tokenOf(t *testing.T, link any) string {
	t.Helper()
	s, _ := link.(string)
	_, address, _ := strings.Cut(s, "://")
	_, token, ok := strings.Cut(address, "/")
	if _, token, ok = strings.Cut(token, "/"); !ok {
		t.Fatalf("%v is not a link", link)
	}
	return token
}

func registerBody(token, email string) object {
	body := object{"token": token, "name": "Someone", "password": password}
	if name, _, ok := strings.Cut(email, "@"); ok {
		body["email"], body["name"] = email, strings.ToUpper(name[:1])+name[1:]
	}
	return body
}

// addMember invites someone, who then creates an account and stays signed in.
func (i *instance) addMember(t *testing.T, admin *client, email, role string) *client {
	t.Helper()
	c := i.client(t)
	c.post("/api/v1/auth/register", registerBody(tokenOf(t, admin.invite(email, role)["url"]), email)).want(t, http.StatusCreated, "")
	return c
}

// member returns someone as the client sees them in the member list.
func (c *client) member(email string) map[string]any {
	c.t.Helper()
	for _, m := range c.get(acme+"/members?limit=100").want(c.t, http.StatusOK, "").items(c.t) {
		if m["email"] == email {
			return m
		}
	}
	c.t.Fatalf("%s is not in the member list", email)
	return nil
}

func memberPath(m map[string]any) string { return acme + "/members/" + m["user_id"].(string) }

func (c *client) setRole(m map[string]any, role string) response {
	c.t.Helper()
	return c.do(http.MethodPatch, memberPath(m), object{"role": role, "version": m["version"]})
}

func (c *client) remove(m map[string]any) response {
	c.t.Helper()
	return c.do(http.MethodDelete, memberPath(m), nil)
}

func (c *client) joinToken() string {
	c.t.Helper()
	return tokenOf(c.t, c.do(http.MethodPut, acme+"/join-link", nil).want(c.t, http.StatusOK, "").body["url"])
}

func (c *client) accept(token string) response {
	c.t.Helper()
	return c.post("/api/v1/invites/accept", object{"token": token})
}

func (c *client) lookUp(token string) response {
	c.t.Helper()
	return c.post("/api/v1/invites/lookup", object{"token": token})
}

func (i *instance) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := i.owner.Exec(t.Context(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

func (i *instance) text(t *testing.T, sql string) (s string) {
	t.Helper()
	if err := i.owner.QueryRow(t.Context(), sql).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

func (i *instance) roleOf(t *testing.T, email string) (role string) {
	t.Helper()
	err := i.owner.QueryRow(t.Context(), `SELECT coalesce((SELECT m.role FROM memberships m JOIN users u ON u.id = m.user_id
		WHERE u.email = $1), 'nobody')`, email).Scan(&role)
	if err != nil {
		t.Fatal(err)
	}
	return role
}

// leftoverInvite adds an admin invite for someone who is a member already. Only an invite
// and a join at the same moment can lead to this.
func (i *instance) leftoverInvite(t *testing.T, email string) (id string) {
	t.Helper()
	err := i.owner.QueryRow(t.Context(), `INSERT INTO invites (id, workspace_id, email, role, expires_at)
		SELECT gen_random_uuid(), id, $1, 'admin', now() + interval '1 day' FROM workspaces RETURNING id::text`, email).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// wantEvent checks that exactly one event of the type is about the subject.
func (i *instance) wantEvent(t *testing.T, eventType string, subject any) {
	t.Helper()
	if n := i.count(t, "SELECT count(*) FROM events WHERE type = $1 AND subject_id::text = $2", eventType, subject); n != 1 {
		t.Errorf("%d events %s about %v, want 1", n, eventType, subject)
	}
}

// E01-REQ-14, E01-REQ-15
func TestInvite(t *testing.T) {
	t.Parallel()
	i, rafi := startWithWorkspace(t)
	priya := i.addMember(t, rafi, "priya@company.com", "admin")

	created := priya.post(acme+"/invites", invitesBody(" Maya@Company.com ", "member", "ben@agency.co", "guest")).
		want(t, http.StatusCreated, "").items(t)
	if len(created) != 2 || created[0]["email"] != "maya@company.com" || created[1]["role"] != "guest" || created[0]["invited_by"] != "Priya" {
		t.Errorf("created %v", created)
	}
	if !strings.HasPrefix(created[0]["url"].(string), i.url+"/invite/") {
		t.Errorf("url = %v", created[0]["url"])
	}
	expires, err := time.Parse(time.RFC3339, created[0]["expires_at"].(string))
	if left := time.Until(expires); err != nil || left > 7*24*time.Hour || left < 7*24*time.Hour-time.Minute {
		t.Errorf("valid for %v (%v), want 7 days", left, err)
	}
	if n := i.count(t, "SELECT count(*) FROM events WHERE type = 'invite.created'"); n != 3 {
		t.Errorf("%d events, want 3", n)
	}
	if n := i.count(t, "SELECT count(*) FROM river_job WHERE kind = 'workspace.invite_email'"); n != 0 {
		t.Errorf("%d emails queued without SMTP", n)
	}
	if features := rafi.get("/api/v1/instance").body["features"].([]any); len(features) != 0 {
		t.Errorf("features = %v without SMTP", features)
	}

	// The list gives the same links again.
	list := rafi.get(acme+"/invites").want(t, http.StatusOK, "")
	if items := list.items(t); len(items) != 2 || list.body["total"] != 2.0 || items[1]["url"] != created[0]["url"] {
		t.Errorf("listed %s", list.raw)
	}

	for _, role := range []string{"member", "guest"} {
		c := i.addMember(t, rafi, role+"@company.com", role)
		c.post(acme+"/invites", invitesBody("x@company.com", "guest")).want(t, http.StatusForbidden, "forbidden")
		c.get(acme+"/invites").want(t, http.StatusForbidden, "forbidden")
		c.do(http.MethodPut, acme+"/join-link", nil).want(t, http.StatusForbidden, "forbidden")
		c.post(acme+"/join-link/reset", nil).want(t, http.StatusForbidden, "forbidden")
		c.do(http.MethodDelete, acme+"/invites/"+created[0]["id"].(string), nil).want(t, http.StatusForbidden, "forbidden")
		c.post(acme+"/invites/"+created[0]["id"].(string)+"/renew", nil).want(t, http.StatusForbidden, "forbidden")
	}
}

// E01-REQ-14: one bad row means that nobody is invited.
func TestInviteNamesBadRows(t *testing.T) {
	t.Parallel()
	i, rafi := startWithWorkspace(t)
	for name, tc := range map[string]struct {
		body object
		bad  []string
	}{
		"address":        {invitesBody("ok@company.com", "member", "nonsense", "member", "", "guest"), []string{"body.invites[1].email", "body.invites[2].email"}},
		"listed twice":   {invitesBody("a@company.com", "member", "A@company.com", "guest"), []string{"body.invites[1].email"}},
		"already member": {invitesBody("ok@company.com", "member", "Rafi@company.com", "member"), []string{"body.invites[1].email"}},
		"unknown role":   {invitesBody("ok@company.com", "root"), []string{"body.invites[0].role"}},
		"no rows":        {invitesBody(), []string{"body.invites"}},
	} {
		r := rafi.post(acme+"/invites", tc.body).want(t, http.StatusUnprocessableEntity, "validation_failed")
		var locations []string
		for _, e := range r.body["errors"].([]any) {
			locations = append(locations, e.(map[string]any)["location"].(string))
		}
		if !slices.Equal(locations, tc.bad) {
			t.Errorf("%s: errors at %v, want %v", name, locations, tc.bad)
		}
	}
	rows := make([]string, 0, 42)
	for n := range 21 {
		rows = append(rows, fmt.Sprintf("p%d@company.com", n), "member")
	}
	rafi.post(acme+"/invites", invitesBody(rows...)).want(t, http.StatusUnprocessableEntity, "validation_failed")
	if n := i.count(t, "SELECT count(*) FROM invites"); n != 0 {
		t.Errorf("%d invites after refused requests", n)
	}
	rafi.post(acme+"/invites", invitesBody(rows[:40]...)).want(t, http.StatusCreated, "")
}

// E01-REQ-14: a new invite for the same address replaces the old one.
func TestInviteAgain(t *testing.T) {
	t.Parallel()
	i, rafi := startWithWorkspace(t)
	first := rafi.invite("maya@company.com", "member")
	second := rafi.invite("maya@company.com", "admin")
	renewed := rafi.post(acme+"/invites/"+second["id"].(string)+"/renew", nil).want(t, http.StatusCreated, "")
	if renewed.body["role"] != "admin" || renewed.body["id"] == second["id"] {
		t.Errorf("renewed as %s", renewed.raw)
	}
	anyone := i.client(t)
	for _, old := range []any{first["url"], second["url"]} {
		anyone.lookUp(tokenOf(t, old)).want(t, http.StatusGone, "invite_invalid")
	}
	anyone.lookUp(tokenOf(t, renewed.body["url"])).want(t, http.StatusOK, "")
	if n := i.count(t, "SELECT count(*) FROM invites"); n != 1 {
		t.Errorf("%d invites for one address", n)
	}
	if n := i.count(t, "SELECT count(*) FROM events WHERE type = 'invite.revoked'"); n != 2 {
		t.Errorf("%d revoked events, want 2", n)
	}

	// Expired invites stay in the list without a link until they are renewed.
	i.exec(t, "UPDATE invites SET expires_at = now()")
	expired := rafi.get(acme + "/invites").items(t)[0]
	if expired["url"] != nil {
		t.Errorf("an expired invite still has the link %v", expired["url"])
	}
	again := rafi.post(acme+"/invites/"+expired["id"].(string)+"/renew", nil).want(t, http.StatusCreated, "")
	anyone.lookUp(tokenOf(t, again.body["url"])).want(t, http.StatusOK, "")

	// Joining with the shared link uses the invite up too: a member can do nothing with it.
	i.addUser(t, "maya@company.com").accept(rafi.joinToken()).want(t, http.StatusOK, "")
	i.wantEvent(t, "invite.revoked", again.body["id"])
	rafi.post(acme+"/invites/"+again.body["id"].(string)+"/renew", nil).want(t, http.StatusNotFound, "not_found")
	leftover := i.leftoverInvite(t, "maya@company.com")
	rafi.post(acme+"/invites/"+leftover+"/renew", nil).want(t, http.StatusConflict, "already_member")
	if n := i.count(t, "SELECT count(*) FROM invites"); n != 1 {
		t.Errorf("the refused renewal left %d invites", n)
	}
}

// Tokens are kept out of the database.
func TestInviteTokensAreNotStored(t *testing.T) {
	t.Parallel()
	i, rafi := startWithWorkspace(t, withSMTP)
	invite, join := tokenOf(t, rafi.invite("maya@company.com", "member")["url"]), rafi.joinToken()
	i.wantStoredNowhere(t, invite, join)
}

// wantStoredNowhere looks for the texts in every row of every table.
func (i *instance) wantStoredNowhere(t *testing.T, secrets ...string) {
	t.Helper()
	rows, err := i.owner.Query(t.Context(), "SELECT table_name FROM information_schema.tables WHERE table_schema = 'public' AND table_type = 'BASE TABLE'")
	if err != nil {
		t.Fatal(err)
	}
	tables, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || len(tables) < 10 {
		t.Fatalf("tables = %v (%v)", tables, err)
	}
	for _, table := range tables {
		name := pgx.Identifier{table}.Sanitize()
		if n := i.count(t, "SELECT count(*) FROM "+name+" x, unnest($1::text[]) secret WHERE strpos(x::text, secret) > 0", secrets); n != 0 {
			t.Errorf("table %s contains a token or password", table)
		}
	}
}

type fakeMailer struct {
	mu       sync.Mutex
	failures int
	sent     []mail.Message
	during   func() // runs while an email is on its way
}

func (f *fakeMailer) Send(_ context.Context, m mail.Message) error {
	if f.during != nil {
		f.during()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failures > 0 {
		f.failures--
		return errors.New("mail server is down")
	}
	f.sent = append(f.sent, m)
	return nil
}

// startWorker runs background jobs like another process, until the test ends or stops it.
func (i *instance) startWorker(t *testing.T, mailer *fakeMailer) *river.Client[pgx.Tx] {
	t.Helper()
	signer, err := signedid.NewSigner(secretKey)
	if err != nil {
		t.Fatal(err)
	}
	var inboxMailer notify.Mailer
	if mailer != nil {
		inboxMailer = mailer
	}
	cfg := &river.Config{
		Workers: river.NewWorkers(), Logger: slog.New(slog.DiscardHandler), TestOnly: true,
		Queues: map[string]river.QueueConfig{river.QueueDefault: {MaxWorkers: 1}, integration.Queue: {MaxWorkers: 1}, integration.ExportQueue: {MaxWorkers: 1}, storage.Queue: {MaxWorkers: 1}, notify.SlackQueue: {MaxWorkers: 4}, slack.Queue: {MaxWorkers: 1}},
	}
	if err := errors.Join(
		identity.AddJobs(cfg, i.app.db, i.app.passwordRule(), identity.NewLinks(signer, i.app.cfg.BaseURL), mailer),
		workspace.AddJobs(cfg, i.app.db, identity.Directory{}, workspace.NewLinks(signer, i.app.cfg.BaseURL), mailer, i.app.files),
		i.app.files.AddJobs(cfg),
		project.AddJobs(cfg, func() *project.Service { return i.app.projects }),
		integration.AddJobs(cfg, func() *integration.Service { return i.app.imports }),
		webhook.AddJobs(cfg, i.app.db),
		github.AddJobs(cfg, func() *github.Service { return i.app.github }),
		notify.AddJobs(cfg, notifyJobs(i.app.db, notify.NewLinks(signer, i.app.cfg.BaseURL), inboxMailer, slackMessages{slackConnections{i.app.connected}, func() *slack.Service { return i.app.slack }})),
		slack.AddJobs(cfg, func() *slack.Service { return i.app.slack }),
		event.AddWorkers(cfg.Workers, i.app.db, consumers(mailer != nil, i.app.connected)),
	); err != nil {
		t.Fatal(err)
	}
	if i.app.demo != nil {
		cfg.Queues[demo.Queue] = river.QueueConfig{MaxWorkers: 1}
		if err := demo.AddJobs(cfg, func() *demo.Service { return i.app.demo }); err != nil {
			t.Fatal(err)
		}
	}
	if i.app.cloud != nil {
		cfg.Queues[clerk.Queue] = river.QueueConfig{MaxWorkers: clerk.QueueWorkers}
		if err := i.app.cloud.AddJobs(cfg, func() *identity.Service { return i.app.identity }); err != nil {
			t.Fatal(err)
		}
	}
	if i.app.paid != nil {
		maps.Copy(cfg.Queues, i.app.paid.Queues())
		var paidMailer emailSender
		if mailer != nil {
			paidMailer = mailer
		}
		if err := i.app.paid.AddJobs(cfg, i.app.cfg.BaseURL, paidMailer); err != nil {
			t.Fatal(err)
		}
	}
	worker, err := river.NewClient(riverpgxv5.New(i.app.pool), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := worker.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = worker.StopAndCancel(context.Background()) })
	return worker
}

// work runs background jobs until none of the kind is waiting.
func (i *instance) work(t *testing.T, mailer *fakeMailer, kind string) {
	t.Helper()
	worker := i.startWorker(t, mailer)
	defer worker.Stop(context.Background())
	const waiting = "SELECT count(*) FROM river_job WHERE kind = $1 AND state <> 'completed'"
	const done = "SELECT count(*) FROM river_job WHERE kind = $1 AND state = 'completed'"
	// Long, because the race detector makes the largest jobs many times slower.
	for deadline := time.Now().Add(3 * time.Minute); i.count(t, done, kind) == 0 || i.count(t, waiting, kind) > 0; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the jobs of kind %s do not finish", kind)
		}
	}
}

// E01-REQ-14: with SMTP, each invite is one email. A failed delivery is tried again.
func TestInviteEmail(t *testing.T) {
	t.Parallel()
	i, rafi := startWithWorkspace(t, withSMTP)
	if features := rafi.get("/api/v1/instance").body["features"].([]any); !slices.Contains(features, any("email")) {
		t.Errorf("features = %v with SMTP", features)
	}
	revoked := rafi.invite("gone@company.com", "member")
	rafi.do(http.MethodDelete, acme+"/invites/"+revoked["id"].(string), nil).want(t, http.StatusNoContent, "")
	invite := rafi.invite("maya@company.com", "admin")
	if n := i.count(t, "SELECT count(*) FROM river_job WHERE kind = 'workspace.invite_email' AND args ? 'workspace_id'"); n != 2 {
		t.Fatalf("%d emails queued, want 2", n)
	}
	// A refused request queues nothing.
	rafi.post(acme+"/invites", invitesBody("x@company.com", "member", "rafi@company.com", "member")).want(t, http.StatusUnprocessableEntity, "validation_failed")

	mailer := &fakeMailer{failures: 1}
	i.work(t, mailer, "workspace.invite_email")
	mailer.mu.Lock()
	defer mailer.mu.Unlock()
	if len(mailer.sent) != 1 || mailer.failures != 0 {
		t.Fatalf("sent %d emails, want 1: %+v", len(mailer.sent), mailer.sent)
	}
	m := mailer.sent[0]
	if m.To != "maya@company.com" || m.Subject != "Rafi Pratama invited you to join Acme on Pacetion" ||
		!strings.Contains(m.Text, invite["url"].(string)) || !strings.Contains(m.Text, "as an Admin") {
		t.Errorf("sent %+v", m)
	}
	rafi.lookUp(tokenOf(t, invite["url"])).want(t, http.StatusOK, "")
}

// E01-REQ-16
func TestJoinLink(t *testing.T) {
	t.Parallel()
	i, rafi := startWithWorkspace(t)
	token := rafi.joinToken()
	if again := rafi.joinToken(); again != token {
		t.Error("asking for the link again replaced it")
	}

	found := i.client(t).lookUp(token).want(t, http.StatusOK, "")
	if found.body["kind"] != "join" || found.body["workspace_name"] != "Acme" || found.body["role"] != "member" || found.body["email"] != nil {
		t.Errorf("found %s", found.raw)
	}
	maya := i.client(t)
	maya.post("/api/v1/auth/register", registerBody(token, "")).want(t, http.StatusUnprocessableEntity, "validation_failed")
	maya.post("/api/v1/auth/register", registerBody(token, "Maya@company.com")).want(t, http.StatusCreated, "")
	if r := maya.get(acme).want(t, http.StatusOK, ""); r.body["role"] != "member" {
		t.Errorf("joined as %v", r.body["role"])
	}
	// The link works for more than one person, also with an existing account.
	if r := i.addUser(t, "jon@company.com").accept(token).want(t, http.StatusOK, ""); r.body["role"] != "member" || r.body["slug"] != "acme" {
		t.Errorf("accepted: %s", r.raw)
	}
	if n := i.count(t, "SELECT count(*) FROM events WHERE type = 'member.joined' AND changes->'via'->>'new' = 'join'"); n != 2 {
		t.Errorf("%d joined events, want 2", n)
	}

	reset := rafi.post(acme+"/join-link/reset", nil).want(t, http.StatusOK, "")
	i.client(t).lookUp(token).want(t, http.StatusGone, "invite_invalid")
	alex := i.addUser(t, "alex@company.com")
	alex.accept(token).want(t, http.StatusGone, "invite_invalid")
	i.exec(t, "UPDATE join_links SET expires_at = now()")
	alex.accept(tokenOf(t, reset.body["url"])).want(t, http.StatusGone, "invite_invalid")
	if fresh := rafi.joinToken(); fresh == tokenOf(t, reset.body["url"]) {
		t.Error("an expired link came back")
	}
	if n := i.count(t, "SELECT count(*) FROM events WHERE type = 'join_link.created'"); n != 3 {
		t.Errorf("%d link events, want 3", n)
	}
}

// E01-REQ-17
func TestRegisterWithAnInvite(t *testing.T) {
	t.Parallel()
	i, rafi := startWithWorkspace(t)
	token := tokenOf(t, rafi.invite("maya@company.com", "guest")["url"])
	maya := i.client(t)
	found := maya.lookUp(token).want(t, http.StatusOK, "")
	if found.body["email"] != "maya@company.com" || found.body["invited_by"] != "Rafi Pratama" || found.body["role"] != "guest" {
		t.Errorf("found %s", found.raw)
	}

	other := registerBody(token, "eve@company.com")
	maya.post("/api/v1/auth/register", other).want(t, http.StatusUnprocessableEntity, "validation_failed")
	body := registerBody(token, "maya@company.com")
	delete(body, "email") // the invite knows it
	r := maya.post("/api/v1/auth/register", body).want(t, http.StatusCreated, "")
	if r.body["email"] != "maya@company.com" || r.body["is_instance_admin"] != false {
		t.Errorf("created %s", r.raw)
	}
	if r := maya.get(acme).want(t, http.StatusOK, ""); r.body["role"] != "guest" {
		t.Errorf("role = %v", r.body["role"])
	}
	if n := i.count(t, `SELECT count(*) FROM events e JOIN users u ON u.id = e.actor_id AND u.id = e.subject_id
		WHERE e.type = 'member.joined' AND u.email = 'maya@company.com' AND e.changes->'role'->>'new' = 'guest'`); n != 1 {
		t.Errorf("%d joined events, want 1", n)
	}
	i.client(t).post("/api/v1/auth/register", body).want(t, http.StatusGone, "invite_invalid")
}

// E01-REQ-17
func TestAcceptWithAnAccount(t *testing.T) {
	t.Parallel()
	i, rafi := startWithWorkspace(t)
	jon := i.addUser(t, "jon@company.com")
	token := tokenOf(t, rafi.invite("jon@company.com", "admin")["url"])
	i.client(t).accept(token).want(t, http.StatusUnauthorized, "unauthenticated")

	// The address has an account: sign in instead. The invite stays usable.
	i.client(t).post("/api/v1/auth/register", registerBody(token, "jon@company.com")).want(t, http.StatusConflict, "email_taken")

	ben := i.addUser(t, "ben@agency.co")
	if r := ben.accept(token).want(t, http.StatusForbidden, "invite_for_other_address"); !strings.Contains(r.raw, "jon@company.com") {
		t.Errorf("the answer does not say who was invited: %s", r.raw)
	}
	ben.get(acme).want(t, http.StatusNotFound, "not_found")

	if r := jon.accept(token).want(t, http.StatusOK, ""); r.body["role"] != "admin" || r.body["slug"] != "acme" {
		t.Errorf("accepted: %s", r.raw)
	}

	// Members keep their role, whatever the link says.
	if r := jon.accept(rafi.joinToken()).want(t, http.StatusOK, ""); r.body["role"] != "admin" {
		t.Errorf("the join link changed the role to %v", r.body["role"])
	}
	// Using an invite as a member ends it, which is recorded.
	leftover := i.leftoverInvite(t, "jon@company.com")
	url := rafi.get(acme + "/invites").items(t)[0]["url"]
	rafi.setRole(rafi.member("jon@company.com"), "guest").want(t, http.StatusNoContent, "")
	i.exec(t, "UPDATE invites SET expires_at = now() + interval '1 day'")
	if r := jon.accept(tokenOf(t, url)).want(t, http.StatusOK, ""); r.body["role"] != "guest" {
		t.Errorf("the invite changed the role to %v", r.body["role"])
	}
	i.wantEvent(t, "invite.revoked", leftover)
	if n := i.count(t, "SELECT count(*) FROM events WHERE type = 'member.joined'"); n != 1 {
		t.Errorf("%d joined events, want 1", n)
	}
}

// E01-REQ-18
func TestDeadInvitesAllLookTheSame(t *testing.T) {
	t.Parallel()
	i, rafi := startWithWorkspace(t)
	used := tokenOf(t, rafi.invite("used@company.com", "member")["url"])
	i.client(t).post("/api/v1/auth/register", registerBody(used, "used@company.com")).want(t, http.StatusCreated, "")
	revoked := rafi.invite("revoked@company.com", "member")
	rafi.do(http.MethodDelete, acme+"/invites/"+revoked["id"].(string), nil).want(t, http.StatusNoContent, "")
	rafi.do(http.MethodDelete, acme+"/invites/"+revoked["id"].(string), nil).want(t, http.StatusNotFound, "not_found")
	expired := tokenOf(t, rafi.invite("expired@company.com", "member")["url"])
	i.exec(t, "UPDATE invites SET expires_at = now()")
	valid := tokenOf(t, rafi.invite("valid@company.com", "member")["url"])
	tampered := "A" + valid[1:]
	if tampered == valid {
		tampered = "B" + valid[1:]
	}

	want := ""
	maya := i.addUser(t, "maya@company.com")
	for name, token := range map[string]string{
		"used": used, "revoked": tokenOf(t, revoked["url"]), "expired": expired, "tampered": tampered, "made up": "nonsense",
	} {
		email := name + "@company.com"
		if strings.Contains(name, " ") {
			email = "x@company.com"
		}
		for _, r := range []response{
			maya.lookUp(token), maya.accept(token), i.client(t).post("/api/v1/auth/register", registerBody(token, email)),
		} {
			r.want(t, http.StatusGone, "invite_invalid")
			delete(r.body, "request_id")
			got, _ := json.Marshal(r.body)
			if want == "" {
				want = string(got)
			}
			if string(got) != want {
				t.Errorf("%s: %s differs from %s", name, got, want)
			}
		}
	}
	if n := i.count(t, "SELECT count(*) FROM users"); n != 3 {
		t.Errorf("%d users, want 3", n)
	}
	i.client(t).lookUp(valid).want(t, http.StatusOK, "")
}

// parallel runs the calls at the same moment and counts the statuses.
func parallel(calls ...func() response) map[int]int {
	statuses := make(chan int, len(calls))
	var wg sync.WaitGroup
	for _, call := range calls {
		wg.Go(func() { statuses <- call().status })
	}
	wg.Wait()
	close(statuses)
	got := map[int]int{}
	for s := range statuses {
		got[s]++
	}
	return got
}

// E01-REQ-18: one invite lets one person in, however fast the second one is.
func TestParallelUseOfOneInvite(t *testing.T) {
	t.Parallel()
	i, rafi := startWithWorkspace(t)
	jon := i.addUser(t, "jon@company.com")
	token := tokenOf(t, rafi.invite("jon@company.com", "member")["url"])
	accept := func() response { return jon.accept(token) }
	if got := parallel(accept, accept, accept, accept, accept, accept); got[http.StatusOK] != 1 || got[http.StatusGone] != 5 {
		t.Errorf("accepted: %v", got)
	}

	token = tokenOf(t, rafi.invite("maya@company.com", "member")["url"])
	register := func() response { return i.client(t).post("/api/v1/auth/register", registerBody(token, "")) }
	got := parallel(register, register, register, register)
	// The losers find the address taken or the invite used, depending on the moment.
	if got[http.StatusCreated] != 1 || got[http.StatusGone]+got[http.StatusConflict] != 3 {
		t.Errorf("registered: %v", got)
	}
	if n := i.count(t, "SELECT count(*) FROM memberships"); n != 3 {
		t.Errorf("%d members, want 3", n)
	}
}

// E01-REQ-19
func TestRoleChangeCountsFromTheNextRequest(t *testing.T) {
	t.Parallel()
	i, rafi := startWithWorkspace(t)
	priya := i.addMember(t, rafi, "priya@company.com", "admin")
	priya.get(acme+"/invites").want(t, http.StatusOK, "")

	before := rafi.member("priya@company.com")
	rafi.setRole(before, "guest").want(t, http.StatusNoContent, "")
	r := priya.get(acme).want(t, http.StatusOK, "")
	if r.body["role"] != "guest" || slices.Contains(r.body["permissions"].([]any), any("member.view")) {
		t.Errorf("priya sees %s", r.raw)
	}
	for _, path := range []string{"/invites", "/members", "/roles"} {
		priya.get(acme+path).want(t, http.StatusForbidden, "forbidden")
	}
	if n := i.count(t, `SELECT count(*) FROM events WHERE type = 'member.role_changed'
		AND changes->'role' = '{"old": "admin", "new": "guest"}'`); n != 1 {
		t.Errorf("%d role events, want 1", n)
	}

	// Someone who has not seen the change cannot overwrite it.
	rafi.setRole(before, "admin").want(t, http.StatusConflict, "version_conflict")
	rafi.setRole(rafi.member("priya@company.com"), "member").want(t, http.StatusNoContent, "")
	priya.get(acme+"/members").want(t, http.StatusOK, "")
	priya.setRole(priya.member("priya@company.com"), "admin").want(t, http.StatusForbidden, "forbidden")
}

// E01-REQ-20
func TestAdminsCannotTouchOwners(t *testing.T) {
	t.Parallel()
	i, rafi := startWithWorkspace(t)
	priya := i.addMember(t, rafi, "priya@company.com", "admin")
	i.addMember(t, rafi, "maya@company.com", "member")

	owner := priya.member("rafi@company.com")
	priya.setRole(owner, "member").want(t, http.StatusForbidden, "forbidden")
	priya.remove(owner).want(t, http.StatusForbidden, "forbidden")
	priya.setRole(priya.member("maya@company.com"), "owner").want(t, http.StatusForbidden, "forbidden")
	priya.setRole(priya.member("priya@company.com"), "owner").want(t, http.StatusForbidden, "forbidden")
	priya.post(acme+"/invites", invitesBody("x@company.com", "member", "new@company.com", "owner")).want(t, http.StatusForbidden, "forbidden")

	// The invite of an owner is off limits too, and its link would let the admin become one.
	invite := rafi.invite("new@company.com", "owner")
	if listed := priya.get(acme + "/invites").items(t)[0]; listed["url"] != nil {
		t.Errorf("the admin sees the owner's link: %v", listed)
	}
	path := acme + "/invites/" + invite["id"].(string)
	priya.do(http.MethodDelete, path, nil).want(t, http.StatusForbidden, "forbidden")
	priya.post(path+"/renew", nil).want(t, http.StatusForbidden, "forbidden")
	priya.post(acme+"/invites", invitesBody("new@company.com", "guest")).want(t, http.StatusForbidden, "forbidden")
	i.client(t).lookUp(tokenOf(t, invite["url"])).want(t, http.StatusOK, "")

	priya.setRole(priya.member("maya@company.com"), "admin").want(t, http.StatusNoContent, "")
	rafi.setRole(rafi.member("maya@company.com"), "owner").want(t, http.StatusNoContent, "")
	if got := i.roleOf(t, "maya@company.com") + " " + i.roleOf(t, "rafi@company.com") + " " + i.roleOf(t, "priya@company.com"); got != "owner owner admin" {
		t.Errorf("roles = %s", got)
	}
}

// E01-REQ-21
func TestTheLastOwnerStays(t *testing.T) {
	t.Parallel()
	i, rafi := startWithWorkspace(t)
	rafi.remove(rafi.member("rafi@company.com")).want(t, http.StatusConflict, "last_owner")
	rafi.setRole(rafi.member("rafi@company.com"), "admin").want(t, http.StatusConflict, "last_owner")
	if got := i.roleOf(t, "rafi@company.com"); got != "owner" {
		t.Fatalf("rafi is %s", got)
	}

	maya := i.addMember(t, rafi, "maya@company.com", "owner")
	for name, act := range map[string]func(c *client, self, other map[string]any) response{
		"both step down":       func(c *client, self, _ map[string]any) response { return c.setRole(self, "member") },
		"both leave":           func(c *client, self, _ map[string]any) response { return c.remove(self) },
		"demote each other":    func(c *client, _, other map[string]any) response { return c.setRole(other, "admin") },
		"remove each other":    func(c *client, _, other map[string]any) response { return c.remove(other) },
		"leave while demoting": func(c *client, self, other map[string]any) response { c.setRole(other, "guest"); return c.remove(self) },
	} {
		r, m := rafi.member("rafi@company.com"), rafi.member("maya@company.com")
		got := parallel(
			func() response { return act(rafi, r, m) },
			func() response { return act(maya, m, r) },
		)
		if got[http.StatusInternalServerError] != 0 {
			t.Errorf("%s: %v", name, got)
		}
		if n := i.count(t, "SELECT count(*) FROM memberships WHERE role = 'owner'"); n < 1 {
			t.Fatalf("%s: no owner left (%v)", name, got)
		}
		// Back to two owners.
		i.exec(t, `INSERT INTO memberships (id, workspace_id, user_id, role)
			SELECT gen_random_uuid(), w.id, u.id, 'owner' FROM workspaces w, users u
			ON CONFLICT (workspace_id, user_id) DO UPDATE SET role = 'owner'`)
	}
	rafi.remove(rafi.member("rafi@company.com")).want(t, http.StatusNoContent, "")
	rafi.get(acme).want(t, http.StatusNotFound, "not_found")
}

// E01-REQ-22
func TestRemovedMembersStayOut(t *testing.T) {
	t.Parallel()
	i, rafi := startWithWorkspace(t)
	link := rafi.joinToken()
	maya := i.addMember(t, rafi, "maya@company.com", "member")
	guest := i.addMember(t, rafi, "guest@company.com", "guest")
	maya.remove(maya.member("guest@company.com")).want(t, http.StatusForbidden, "forbidden")
	maya.remove(maya.member("rafi@company.com")).want(t, http.StatusForbidden, "forbidden")
	// Left over from before she joined with the shared link.
	i.leftoverInvite(t, "maya@company.com")
	leftover := tokenOf(t, rafi.get(acme + "/invites").items(t)[0]["url"])

	removed := rafi.member("maya@company.com")
	rafi.remove(removed).want(t, http.StatusNoContent, "")
	for _, path := range []string{"", "/members", "/invites", "/roles"} {
		maya.get(acme+path).want(t, http.StatusNotFound, "not_found")
	}
	maya.post(acme+"/invites", invitesBody("x@company.com", "member")).want(t, http.StatusNotFound, "not_found")
	if r := maya.get("/api/v1/workspaces"); len(r.items(t)) != 0 {
		t.Errorf("maya still lists %s", r.raw)
	}
	maya.accept(link).want(t, http.StatusGone, "invite_invalid")
	maya.accept(leftover).want(t, http.StatusGone, "invite_invalid")
	rafi.remove(removed).want(t, http.StatusNotFound, "not_found")
	rafi.setRole(removed, "admin").want(t, http.StatusNotFound, "not_found")
	if n := i.count(t, `SELECT count(*) FROM events e JOIN users u ON u.id = e.subject_id
		WHERE e.type = 'member.removed' AND u.email = 'maya@company.com' AND e.actor_id <> e.subject_id`); n != 1 {
		t.Errorf("%d removed events, want 1", n)
	}

	// Everyone may leave. A new invite lets them back in.
	r := guest.get("/api/v1/me")
	guest.do(http.MethodDelete, acme+"/members/"+r.body["id"].(string), nil).want(t, http.StatusNoContent, "")
	guest.get(acme).want(t, http.StatusNotFound, "not_found")
	maya.accept(tokenOf(t, rafi.invite("maya@company.com", "guest")["url"])).want(t, http.StatusOK, "")
}

// E01-REQ-22: someone who managed members knows links for other addresses. They end with
// the role, and other admins can renew them.
func TestFormerAdminsStayOut(t *testing.T) {
	t.Parallel()
	leave := func(_, priya *client, m map[string]any) response { return priya.remove(m) }
	for name, tc := range map[string]struct {
		role string
		end  func(rafi, priya *client, m map[string]any) response
		// Whether the invite of an owner stops working too.
		endsOwner bool
	}{
		"removed admin": {"admin", func(rafi, _ *client, m map[string]any) response { return rafi.remove(m) }, false},
		"admin leaves":  {"admin", leave, false},
		"demoted admin": {"admin", func(rafi, _ *client, m map[string]any) response { return rafi.setRole(m, "member") }, false},
		"owner leaves":  {"owner", leave, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			i, rafi := startWithWorkspace(t)
			priya := i.addMember(t, rafi, "priya@company.com", tc.role)
			own := priya.invite("priya@home.example", "admin")
			colleague := rafi.invite("maya@company.com", "member")
			owner := rafi.invite("boss@company.com", "owner")
			link := priya.joinToken()
			linkID := i.text(t, "SELECT id::text FROM join_links")

			tc.end(rafi, priya, rafi.member("priya@company.com")).want(t, http.StatusNoContent, "")

			anyone := i.client(t)
			anyone.lookUp(link).want(t, http.StatusGone, "invite_invalid")
			i.wantEvent(t, "join_link.revoked", linkID)
			ended := []map[string]any{own, colleague}
			if tc.endsOwner {
				ended = append(ended, owner)
			} else {
				anyone.lookUp(tokenOf(t, owner["url"])).want(t, http.StatusOK, "")
			}
			for _, invite := range ended {
				email := invite["email"].(string)
				anyone.post("/api/v1/auth/register", registerBody(tokenOf(t, invite["url"]), email)).want(t, http.StatusGone, "invite_invalid")
				i.wantEvent(t, "invite.expired", invite["id"])
			}
			if n := i.count(t, "SELECT count(*) FROM events WHERE type = 'invite.expired'"); n != len(ended) {
				t.Errorf("%d expired events, want %d", n, len(ended))
			}
			if n := len(rafi.get(acme + "/invites").items(t)); n != 3 {
				t.Errorf("%d invites are listed, want 3", n)
			}
			renewed := rafi.post(acme+"/invites/"+colleague["id"].(string)+"/renew", nil).want(t, http.StatusCreated, "")
			anyone.lookUp(tokenOf(t, renewed.body["url"])).want(t, http.StatusOK, "")
		})
	}
}

// E01-REQ-20: a former owner cannot become one again with the invite of an owner. As an
// admin they may still use all other links.
func TestDemotedOwnerLosesOwnerInvites(t *testing.T) {
	t.Parallel()
	i, rafi := startWithWorkspace(t)
	priya := i.addMember(t, rafi, "priya@company.com", "owner")
	owner := priya.invite("priya@home.example", "owner")
	member := rafi.invite("maya@company.com", "member")
	link := priya.joinToken()

	rafi.setRole(rafi.member("priya@company.com"), "admin").want(t, http.StatusNoContent, "")

	anyone := i.client(t)
	anyone.post("/api/v1/auth/register", registerBody(tokenOf(t, owner["url"]), "priya@home.example")).want(t, http.StatusGone, "invite_invalid")
	i.wantEvent(t, "invite.expired", owner["id"])
	anyone.lookUp(tokenOf(t, member["url"])).want(t, http.StatusOK, "")
	anyone.lookUp(link).want(t, http.StatusOK, "")
	if n := i.count(t, "SELECT count(*) FROM events WHERE type IN ('invite.expired', 'join_link.revoked')"); n != 1 {
		t.Errorf("%d events about ended links, want 1", n)
	}
}

// E01-REQ-22: members and guests never saw an invite, so the invites stay.
func TestInvitesSurviveTheRemovalOfAMember(t *testing.T) {
	t.Parallel()
	i, rafi := startWithWorkspace(t)
	i.addMember(t, rafi, "maya@company.com", "member")
	invite := rafi.invite("jon@company.com", "member")
	rafi.setRole(rafi.member("maya@company.com"), "guest").want(t, http.StatusNoContent, "")
	rafi.remove(rafi.member("maya@company.com")).want(t, http.StatusNoContent, "")
	i.client(t).lookUp(tokenOf(t, invite["url"])).want(t, http.StatusOK, "")
	// There was no join link, so none was ended.
	if n := i.count(t, "SELECT count(*) FROM events WHERE type IN ('invite.expired', 'join_link.revoked')"); n != 0 {
		t.Errorf("%d events about links, want none", n)
	}
}

// E01-REQ-22: joining and removing at the same moment never ends in a deadlock.
func TestJoiningWhileBeingRemoved(t *testing.T) {
	t.Parallel()
	i, rafi := startWithWorkspace(t)
	maya := i.addMember(t, rafi, "maya@company.com", "member")
	for range 10 {
		link, m := rafi.joinToken(), rafi.member("maya@company.com")
		got := parallel(func() response { return maya.accept(link) }, func() response { return rafi.remove(m) })
		if got[http.StatusNoContent] != 1 || got[http.StatusOK]+got[http.StatusGone] != 1 {
			t.Fatalf("statuses = %v", got)
		}
		if role := i.roleOf(t, "maya@company.com"); role != "nobody" {
			t.Fatalf("maya is still %s", role)
		}
		maya.accept(rafi.joinToken()).want(t, http.StatusOK, "")
	}
}

// E01-REQ-23
func TestMemberList(t *testing.T) {
	t.Parallel()
	i, rafi := startWithWorkspace(t)
	token := rafi.joinToken()
	for _, email := range []string{"maya_a@company.com", "mayab@company.com", "jon@agency.co"} {
		i.client(t).post("/api/v1/auth/register", registerBody(token, email)).want(t, http.StatusCreated, "")
	}
	i.exec(t, "UPDATE users SET name = '100% Jón' WHERE email = 'jon@agency.co'")
	i.addMember(t, rafi, "ben@agency.co", "guest")
	// People of other workspaces never show up.
	i.addUser(t, "stranger@company.com")

	emails := func(query string) string {
		t.Helper()
		var got []string
		r := rafi.get(acme+"/members?"+query).want(t, http.StatusOK, "")
		for _, m := range r.items(t) {
			got = append(got, strings.Split(m["email"].(string), "@")[0])
		}
		if r.body["total"] != 5.0 {
			t.Errorf("total = %v for %s, want 5", r.body["total"], query)
		}
		return strings.Join(got, " ")
	}
	for query, want := range map[string]string{
		"":                               "rafi maya_a mayab jon ben",
		"search=MAYA":                    "maya_a mayab",
		"search=pratama":                 "rafi",
		"search=maya_":                   "maya_a",
		"search=%25":                     "jon",
		"search=" + url.QueryEscape(`\`): "",
		"search=J%C3%93N":                "jon",
		"search=agency":                  "jon ben",
		"role=guest":                     "ben",
		"role=member&search=agency":      "jon",
		"role=admin":                     "",
	} {
		if got := emails(query); got != want {
			t.Errorf("%q lists %q, want %q", query, got, want)
		}
	}

	var got []string
	cursor := ""
	for page := 0; page == 0 || cursor != ""; page++ {
		if page > 3 {
			t.Fatal("the list never ends")
		}
		r := rafi.get(acme+"/members?limit=2&search=company&cursor="+cursor).want(t, http.StatusOK, "")
		for _, m := range r.items(t) {
			got = append(got, m["email"].(string))
		}
		cursor, _ = r.body["next_cursor"].(string)
	}
	if strings.Join(got, " ") != "rafi@company.com maya_a@company.com mayab@company.com" {
		t.Errorf("pages contain %v", got)
	}
	rafi.get(acme+"/members?cursor=nonsense").want(t, http.StatusBadRequest, "invalid_cursor")
	rafi.get(acme+"/members?role=root").want(t, http.StatusUnprocessableEntity, "validation_failed")
	rafi.get(acme+"/members?search=%00").want(t, http.StatusUnprocessableEntity, "validation_failed")

	for _, email := range []string{"a@x.co", "b@x.co", "c@x.co"} {
		rafi.invite(email, "member")
	}
	first := rafi.get(acme+"/invites?limit=2").want(t, http.StatusOK, "")
	second := rafi.get(acme+"/invites?limit=2&cursor="+first.body["next_cursor"].(string)).want(t, http.StatusOK, "")
	if a, b := first.items(t), second.items(t); a[0]["email"] != "c@x.co" || len(b) != 1 || b[0]["email"] != "a@x.co" || second.body["next_cursor"] != nil {
		t.Errorf("pages: %s\n%s", first.raw, second.raw)
	}
}

// E01-REQ-23
func TestInviteListSearch(t *testing.T) {
	t.Parallel()
	_, rafi := startWithWorkspace(t)
	rafi.post(acme+"/invites", invitesBody("maya_a@company.com", "member", "mayab@company.com", "admin",
		"100%jon@agency.co", "member", "boss@agency.co", "owner")).want(t, http.StatusCreated, "")
	for query, want := range map[string]string{
		"":                          "boss 100%jon mayab maya_a",
		"search=MAYA":               "mayab maya_a",
		"search=maya_":              "maya_a",
		"search=%25":                "100%jon",
		"search=pratama":            "", // not the person who invited
		"role=owner":                "boss",
		"role=member&search=agency": "100%jon",
		"role=guest":                "",
	} {
		r := rafi.get(acme+"/invites?"+query).want(t, http.StatusOK, "")
		var got []string
		for _, invite := range r.items(t) {
			got = append(got, strings.Split(invite["email"].(string), "@")[0])
		}
		if strings.Join(got, " ") != want || r.body["total"] != 4.0 {
			t.Errorf("%q lists %q of %v, want %q of 4", query, got, r.body["total"], want)
		}
	}
	first := rafi.get(acme+"/invites?search=agency&limit=1").want(t, http.StatusOK, "")
	second := rafi.get(acme+"/invites?search=agency&limit=1&cursor="+first.body["next_cursor"].(string)).want(t, http.StatusOK, "")
	if items := second.items(t); len(items) != 1 || items[0]["email"] != "100%jon@agency.co" || second.body["next_cursor"] != nil {
		t.Errorf("second page: %s", second.raw)
	}
	rafi.get(acme+"/invites?role=root").want(t, http.StatusUnprocessableEntity, "validation_failed")
	rafi.get(acme+"/invites?search=%00").want(t, http.StatusUnprocessableEntity, "validation_failed")
}

func TestLastActivityIsWrittenEveryFiveMinutes(t *testing.T) {
	t.Parallel()
	i, rafi := startWithWorkspace(t)
	if rafi.member("rafi@company.com")["last_active_at"] == nil {
		t.Fatal("no activity recorded")
	}
	for table, column := range map[string]string{"users": "last_active_at", "sessions": "last_used_at"} {
		read := func(ago string) (changed bool) {
			t.Helper()
			i.exec(t, "UPDATE "+table+" SET "+column+" = now() - $1::text::interval", ago)
			var before, after time.Time
			query := "SELECT " + column + " FROM " + table
			if err := i.owner.QueryRow(t.Context(), query).Scan(&before); err != nil {
				t.Fatal(err)
			}
			rafi.get("/api/v1/me").want(t, http.StatusOK, "")
			if err := i.owner.QueryRow(t.Context(), query).Scan(&after); err != nil {
				t.Fatal(err)
			}
			return !after.Equal(before)
		}
		if read("4 minutes") {
			t.Errorf("%s is written again after 4 minutes", column)
		}
		if !read("6 minutes") {
			t.Errorf("%s is not written after 6 minutes", column)
		}
	}
}

// INV-1: the admin of Beta finds nothing of Acme, neither through its own address nor
// by using Acme's IDs in Beta.
func TestMembersOfOtherWorkspacesAreInvisible(t *testing.T) {
	t.Parallel()
	i, rafi := startWithWorkspace(t)
	i.addMember(t, rafi, "maya@company.com", "member")
	invite := rafi.invite("ben@agency.co", "member")
	member := rafi.member("maya@company.com")
	rafi.joinToken()
	eve := i.addUser(t, "eve@example.com")
	eve.post("/api/v1/workspaces", object{"name": "Beta", "slug": "beta"}).want(t, http.StatusCreated, "")

	const beta = "/api/v1/workspaces/beta"
	role := object{"role": "guest", "version": 1}
	for _, call := range []struct {
		method, path string
		body         any
	}{
		{http.MethodGet, acme + "/members", nil},
		{http.MethodGet, acme + "/roles", nil},
		{http.MethodGet, acme + "/invites", nil},
		{http.MethodPost, acme + "/invites", invitesBody("eve@example.com", "owner")},
		{http.MethodPut, acme + "/join-link", nil},
		{http.MethodPost, acme + "/join-link/reset", nil},
		{http.MethodPatch, acme, object{"version": 1, "name": "Eve's"}},
		{http.MethodPost, acme + "/transfer", object{"user_id": member["user_id"]}},
		{http.MethodPost, acme + "/archive", object{"name": "Acme"}},
		{http.MethodPatch, memberPath(member), role},
		{http.MethodDelete, memberPath(member), nil},
		{http.MethodDelete, acme + "/invites/" + invite["id"].(string), nil},
		{http.MethodPost, acme + "/invites/" + invite["id"].(string) + "/renew", nil},
		{http.MethodPost, beta + "/transfer", object{"user_id": member["user_id"]}},
		{http.MethodPatch, beta + "/members/" + member["user_id"].(string), role},
		{http.MethodDelete, beta + "/members/" + member["user_id"].(string), nil},
		{http.MethodDelete, beta + "/invites/" + invite["id"].(string), nil},
		{http.MethodPost, beta + "/invites/" + invite["id"].(string) + "/renew", nil},
	} {
		if r := eve.do(call.method, call.path, call.body); r.status != http.StatusNotFound || r.code() != "not_found" {
			t.Errorf("%s %s = %d %s", call.method, call.path, r.status, r.raw)
		}
	}
	if r := eve.get(beta + "/members"); strings.Contains(r.raw, "company.com") {
		t.Errorf("beta lists members of acme: %s", r.raw)
	}
	if got := i.roleOf(t, "maya@company.com"); got != "member" {
		t.Errorf("maya is %s", got)
	}

	// Row-Level Security hides the rows again, also from a query that forgets the workspace.
	if err := i.app.db.InGlobal(t.Context(), func(tx pgx.Tx) error {
		for _, table := range []string{"invites", "join_links"} {
			var n int
			if err := tx.QueryRow(t.Context(), "SELECT count(*) FROM "+table).Scan(&n); err != nil {
				return err
			}
			if n != 0 {
				t.Errorf("the app role sees %d rows of %s without a workspace", n, table)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestRolesListWhatExists(t *testing.T) {
	t.Parallel()
	_, rafi := startWithWorkspace(t)
	roles := rafi.get(acme+"/roles").want(t, http.StatusOK, "").items(t)
	if len(roles) != 4 || roles[0]["role"] != "owner" || !slices.Contains(roles[0]["permissions"].([]any), any("owner.manage")) ||
		slices.Contains(roles[1]["permissions"].([]any), any("owner.manage")) {
		t.Errorf("roles = %v", roles)
	}
}
