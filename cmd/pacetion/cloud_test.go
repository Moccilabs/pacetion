package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"

	"github.com/Moccilabs/pacetion/internal/identity/clerk"
	"github.com/Moccilabs/pacetion/internal/identity/clerk/clerktest"
	"github.com/Moccilabs/pacetion/internal/platform/config"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/platform/webhook"
)

const (
	clerkSignIn = "/api/v1/auth/clerk"
	clerkReport = "/api/v1/auth/clerk/reports"
	// checked is 1 once the check that runs at the start has nothing left to do.
	checked = "SELECT count(*) FROM river_job WHERE kind = 'clerk.check' AND state = 'completed'"
	// waiting counts the jobs that wait for Clerk.
	waiting = "SELECT count(*) FROM river_job WHERE queue = 'clerk' AND state <> 'completed'"
)

// cloud is an instance in cloud mode with the Clerk that it belongs to.
type cloud struct {
	*instance
	clerk *clerktest.Clerk
}

func newClerk(t *testing.T) *clerktest.Clerk {
	t.Helper()
	server := httptest.NewUnstartedServer(nil)
	fake := clerktest.New("http://" + server.Listener.Addr().String())
	server.Config.Handler = fake.Handler()
	server.Start()
	t.Cleanup(server.Close)
	return fake
}

func cloudMode(fake *clerktest.Clerk) func(*config.App) {
	return func(cfg *config.App) {
		c := fake.Config()
		cfg.Cloud = &c
	}
}

func startCloud(t *testing.T) cloud {
	t.Helper()
	fake := newClerk(t)
	return cloud{start(t, cloudMode(fake)), fake}
}

func (i cloud) exchange(c *client, token string) response {
	c.t.Helper()
	return c.post(clerkSignIn, object{"token": token})
}

// token signs a person in at Clerk.
func (i cloud) token(person string) string { return i.clerk.SignIn(i.url, person) }

// signUp creates somebody at Clerk and then here. It returns their browser and their ID at Clerk.
func (i cloud) signUp(t *testing.T, email string) (*client, string) {
	t.Helper()
	name, _, _ := strings.Cut(email, "@")
	id := i.clerk.Save(clerktest.Person{FirstName: strings.ToUpper(name[:1]) + name[1:], Email: email})
	c := i.client(t)
	i.exchange(c, i.token(id)).want(t, http.StatusOK, "")
	return c, id
}

// workChecked starts the worker and waits for the check that runs at the start.
func (i cloud) workChecked(t *testing.T) {
	t.Helper()
	i.startWorker(t, nil)
	i.waitUntil(t, checked, 1)
	i.waitUntil(t, waiting, 0)
}

// report sends a report of Clerk.
func (i cloud) report(t *testing.T, kind, person string) response {
	t.Helper()
	body, header := i.clerk.Report(kind, person)
	return i.sendReport(t, body, header)
}

func (i cloud) sendReport(t *testing.T, body []byte, header http.Header) response {
	t.Helper()
	request, err := http.NewRequestWithContext(t.Context(), http.MethodPost, i.url+clerkReport, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	request.Header = header.Clone()
	return i.client(t).send(request)
}

// E17-REQ-01, E17-REQ-02, INV-1: Clerk proves who somebody is, and Pacetion makes its own session.
func TestCloudSignUp(t *testing.T) {
	t.Parallel()
	i := startCloud(t)
	c := i.client(t)
	r := c.get("/api/v1/instance").want(t, http.StatusOK, "")
	key, _ := r.body["clerk"].(map[string]any)
	if r.body["setup_required"] != false || key["publishable_key"] != clerktest.PublishableKey(i.clerk.Issuer) || strings.Contains(r.raw, clerktest.SecretKey) {
		t.Errorf("the web app gets %s", r.raw)
	}
	policy := r.header.Get("Content-Security-Policy")
	if !strings.Contains(policy, "script-src 'self' "+i.clerk.Issuer+" ") || !strings.Contains(policy, "frame-ancestors 'none'") || strings.Contains(policy, "unsafe-eval") {
		t.Errorf("Content-Security-Policy = %q", policy)
	}

	maya := i.clerk.Save(clerktest.Person{FirstName: "Maya", LastName: "Arif", Email: "Maya@Acme.com"})
	r = i.exchange(c, i.token(maya)).want(t, http.StatusOK, "")
	if r.body["created"] != true {
		t.Errorf("signing up answers %s", r.raw)
	}
	cookie := r.header.Get("Set-Cookie")
	if !strings.Contains(cookie, "HttpOnly") || !strings.Contains(cookie, "SameSite=Lax") || !strings.Contains(cookie, "Max-Age=604800") {
		t.Errorf("session cookie = %q", cookie)
	}
	me := c.get("/api/v1/me").want(t, http.StatusOK, "").body
	if me["name"] != "Maya Arif" || me["email"] != "maya@acme.com" || me["has_password"] != false || me["is_instance_admin"] != false {
		t.Errorf("me = %v", me)
	}
	if n := len(c.get("/api/v1/workspaces").want(t, http.StatusOK, "").items(t)); n != 0 {
		t.Errorf("somebody new is in %d workspaces", n)
	}
	c.post("/api/v1/workspaces", object{"name": "Acme", "slug": "acme"}).want(t, http.StatusCreated, "")
	c.get(acme).want(t, http.StatusOK, "")

	// The second time, Clerk only signs the token. What somebody calls themselves here stays.
	c.do(http.MethodPatch, "/api/v1/me", object{"name": "Maya A."}).want(t, http.StatusOK, "")
	asked := i.clerk.Asked("GET /v1/users")
	again := i.client(t)
	if r := i.exchange(again, i.token(maya)).want(t, http.StatusOK, ""); r.body["created"] != false {
		t.Errorf("signing in answers %s", r.raw)
	}
	if now := again.get("/api/v1/me").want(t, http.StatusOK, "").body; now["id"] != me["id"] || now["name"] != "Maya A." {
		t.Errorf("me = %v", now)
	}
	if n := i.clerk.Asked("GET /v1/users"); n != asked {
		t.Errorf("a sign-in asked Clerk %d times", n-asked)
	}
	if n := i.clerk.Asked("GET /.well-known"); n != 1 {
		t.Errorf("the keys were fetched %d times, want once", n)
	}
	sessions := c.get("/api/v1/me/sessions").want(t, http.StatusOK, "").items(t)
	if len(sessions) != 2 || sessions[0]["provider"] != "clerk" {
		t.Errorf("sessions = %v", sessions)
	}
	// Somebody else has a workspace of their own, and knows nothing of this one.
	budi, _ := i.signUp(t, "budi@beta.com")
	budi.get(acme).want(t, http.StatusNotFound, "not_found")
	i.wantStoredNowhere(t, clerktest.SecretKey, clerktest.WebhookSecret)
}

// E17-REQ-02: the same person twice at once is one account.
func TestCloudParallelSignUps(t *testing.T) {
	t.Parallel()
	i := startCloud(t)
	maya := i.clerk.Save(clerktest.Person{FirstName: "Maya", Email: "maya@acme.com"})
	twin := i.clerk.Save(clerktest.Person{FirstName: "Maya", Email: "maya@acme.com"})
	const parallel = 6
	answers := make(chan response, 2*parallel)
	var wg sync.WaitGroup
	for range parallel {
		for _, person := range []string{maya, twin} {
			c, token := i.client(t), i.token(person)
			wg.Go(func() { answers <- i.exchange(c, token) })
		}
	}
	wg.Wait()
	close(answers)
	created, got := 0, map[string]int{}
	for r := range answers {
		got[r.code()]++
		if r.body["created"] == true {
			created++
		}
	}
	// One of the two wins, and all of its browsers are signed in.
	if created != 1 || got[""] != parallel || got["email_in_use"] != parallel {
		t.Errorf("%d created, answers %v", created, got)
	}
	if n := i.count(t, "SELECT count(*) FROM users"); n != 1 {
		t.Errorf("%d users, want 1", n)
	}
	if n := i.count(t, "SELECT count(*) FROM sessions"); n != parallel {
		t.Errorf("%d sessions, want %d", n, parallel)
	}
}

// E17-REQ-02: an address alone never leads to an account.
func TestCloudEmailInUse(t *testing.T) {
	t.Parallel()
	i := startCloud(t)
	maya, _ := i.signUp(t, "maya@acme.com")
	google := i.clerk.Save(clerktest.Person{FirstName: "Maya", Email: "MAYA@acme.com"})
	stranger := i.client(t)
	for range 2 {
		r := i.exchange(stranger, i.token(google)).want(t, http.StatusConflict, "email_in_use")
		if !strings.Contains(r.raw, "maya@acme.com belongs to another way of signing in") {
			t.Errorf("the answer is %s", r.raw)
		}
	}
	stranger.get("/api/v1/me").want(t, http.StatusUnauthorized, "unauthenticated")
	maya.get("/api/v1/me").want(t, http.StatusOK, "")
	if n := i.count(t, "SELECT count(*) FROM external_identities"); n != 1 {
		t.Errorf("%d identities, want 1", n)
	}
}

// E17-REQ-02
func TestCloudInvite(t *testing.T) {
	t.Parallel()
	i := startCloud(t)
	rafi, _ := i.signUp(t, "rafi@acme.com")
	rafi.post("/api/v1/workspaces", object{"name": "Acme", "slug": "acme"}).want(t, http.StatusCreated, "")
	token := tokenOf(t, rafi.invite("maya@acme.com", "admin")["url"])

	// Whoever only claims to have the address gets neither an account nor the workspace.
	liar := i.client(t)
	id := i.clerk.Save(clerktest.Person{FirstName: "Maya", Email: "maya@acme.com", Unverified: true})
	i.exchange(liar, i.token(id)).want(t, http.StatusForbidden, "email_not_verified")
	liar.accept(token).want(t, http.StatusUnauthorized, "unauthenticated")
	if n := i.count(t, "SELECT count(*) FROM users"); n != 1 {
		t.Errorf("%d users, want 1", n)
	}
	other, _ := i.signUp(t, "other@acme.com")
	other.accept(token).want(t, http.StatusForbidden, "invite_for_other_address")

	if r := i.client(t).lookUp(token).want(t, http.StatusOK, ""); r.body["email"] != "maya@acme.com" {
		t.Errorf("the invite says %s", r.raw)
	}
	maya, _ := i.signUp(t, "maya@acme.com")
	maya.accept(token).want(t, http.StatusOK, "")
	if role := i.roleOf(t, "maya@acme.com"); role != "admin" {
		t.Errorf("the role is %s", role)
	}
	maya.get(acme).want(t, http.StatusOK, "")
}

// E17-REQ-03: only a token that Clerk has signed a moment ago, for this website.
func TestCloudBadTokens(t *testing.T) {
	t.Parallel()
	i := startCloud(t)
	maya := i.clerk.Save(clerktest.Person{FirstName: "Maya", Email: "maya@acme.com"})
	good := i.clerk.Claims(i.url, maya, i.clerk.StartSession(maya))
	stranger, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-time.Minute).Unix()
	signed := i.clerk.Sign(good)
	none := "eyJhbGciOiJub25lIiwidHlwIjoiSldUIn0." + strings.Split(signed, ".")[1] + "."
	for name, token := range map[string]string{
		"no token":                "maya",
		"another key":             clerktest.SignWith(jose.RS256, stranger, i.clerk.KeyID(), good),
		"an unknown key":          clerktest.SignWith(jose.RS256, stranger, "ins_unknown", good),
		"no name of a key":        clerktest.SignWith(jose.RS256, stranger, "", good),
		"another algorithm":       clerktest.SignWith(jose.PS256, stranger, i.clerk.KeyID(), good),
		"the public key as a sum": clerktest.SignWith(jose.HS256, i.clerk.Modulus(), i.clerk.KeyID(), good),
		"no signature":            none,
		"a changed payload":       strings.Split(signed, ".")[0] + "." + strings.Split(i.clerk.Sign(good.With("sub", "user_x")), ".")[1] + "." + strings.Split(signed, ".")[2],
		"another issuer":          i.clerk.Sign(good.With("iss", "https://clerk.example.com")),
		"no issuer":               i.clerk.Sign(good.With("iss", nil)),
		"another website":         i.clerk.Sign(good.With("azp", "https://evil.example.com")),
		"a website like this":     i.clerk.Sign(good.With("azp", i.url+".example.com")),
		"no website":              i.clerk.Sign(good.With("azp", nil)),
		"expired":                 i.clerk.Sign(good.With("exp", past)),
		"no end":                  i.clerk.Sign(good.With("exp", nil)),
		"not yet":                 i.clerk.Sign(good.With("nbf", time.Now().Add(time.Minute).Unix())),
		"nobody":                  i.clerk.Sign(good.With("sub", nil)),
		"no session":              i.clerk.Sign(good.With("sid", nil)),
		"not finished":            i.clerk.Sign(good.With("sts", "pending")),
		"somebody deleted":        i.clerk.Sign(good.With("sub", "user_gone")),
	} {
		r := i.exchange(i.client(t), token)
		if r.status != http.StatusUnauthorized || r.code() != "clerk_token_invalid" || r.header.Get("Set-Cookie") != "" {
			t.Errorf("%s: %d %s", name, r.status, r.raw)
		}
	}
	if n := i.count(t, "SELECT count(*) FROM users"); n != 0 {
		t.Errorf("%d users, want none", n)
	}
	// Whoever makes up names of keys does not make this server ask Clerk each time.
	if n := i.clerk.Asked("GET /.well-known"); n != 1 {
		t.Errorf("the keys were fetched %d times, want once", n)
	}
	i.exchange(i.client(t), signed).want(t, http.StatusOK, "")
}

// E17-REQ-03: while Clerk is out of order nobody can sign in, and everyone who is signed in goes on.
func TestCloudWithoutClerk(t *testing.T) {
	t.Parallel()
	i := startCloud(t)
	maya, id := i.signUp(t, "maya@acme.com")
	// Another process, which has no keys yet.
	restarted, err := newApp(t.Context(), i.app.cfg, slog.New(slog.DiscardHandler), false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(restarted.close)
	second := httptest.NewServer(restarted.handler())
	t.Cleanup(second.Close)

	i.clerk.SetDown(true)
	c := i.client(t)
	c.url = second.URL
	r := i.exchange(c, i.token(id)).want(t, http.StatusServiceUnavailable, "clerk_unavailable")
	if r.header.Get("Retry-After") == "" || strings.Contains(r.raw, i.clerk.Issuer) {
		t.Errorf("the answer is %v %s", r.header, r.raw)
	}
	maya.get("/api/v1/me").want(t, http.StatusOK, "")
	maya.post("/api/v1/workspaces", object{"name": "Acme", "slug": "acme"}).want(t, http.StatusCreated, "")
	// The keys of the first process are still good, but it has to ask about somebody new.
	i.exchange(i.client(t), i.token(id)).want(t, http.StatusOK, "")
	budi := i.clerk.Save(clerktest.Person{FirstName: "Budi", Email: "budi@acme.com"})
	i.exchange(i.client(t), i.token(budi)).want(t, http.StatusServiceUnavailable, "clerk_unavailable")

	i.clerk.SetDown(false)
	i.exchange(i.client(t), i.token(budi)).want(t, http.StatusOK, "")
}

// E17-REQ-04: whoever deletes their account at Clerk is signed out everywhere. Their work stays.
func TestCloudAccountDeleted(t *testing.T) {
	t.Parallel()
	i := startCloud(t)
	rafi, _ := i.signUp(t, "rafi@acme.com")
	rafi.post("/api/v1/workspaces", object{"name": "Acme", "slug": "acme"}).want(t, http.StatusCreated, "")
	token := tokenOf(t, rafi.invite("maya@acme.com", "member")["url"])
	maya, id := i.signUp(t, "maya@acme.com")
	maya.accept(token).want(t, http.StatusOK, "")
	phone := i.client(t)
	i.exchange(phone, i.token(id)).want(t, http.StatusOK, "")
	late := i.token(id) // signed before, and valid for a minute
	i.workChecked(t)

	i.clerk.Delete(id)
	body, header := i.clerk.Report("user.deleted", id)
	wrong := header.Clone()
	wrong.Set("Svix-Signature", "v1,b2ggbm8=")
	i.sendReport(t, body, wrong).want(t, http.StatusUnauthorized, "webhook_refused")
	old, err := webhook.SignSvix(clerktest.WebhookSecret, "msg_old", time.Now().Add(-10*time.Minute), body)
	if err != nil {
		t.Fatal(err)
	}
	i.sendReport(t, body, old).want(t, http.StatusUnauthorized, "webhook_refused")
	i.sendReport(t, bytes.Replace(body, []byte(id), []byte("user_other"), 1), header).want(t, http.StatusUnauthorized, "webhook_refused")
	i.waitUntil(t, waiting, 0)
	maya.get("/api/v1/me").want(t, http.StatusOK, "")

	for range 2 { // Clerk sends it again when it has not heard the answer
		i.sendReport(t, body, header).want(t, http.StatusNoContent, "")
	}
	i.waitUntil(t, "SELECT count(*) FROM users WHERE closed_at IS NOT NULL", 1)
	i.waitUntil(t, waiting, 0)
	if n := i.count(t, "SELECT count(*) FROM webhook_deliveries"); n != 1 {
		t.Errorf("%d reports are stored, want 1", n)
	}
	for _, c := range []*client{maya, phone} {
		c.get("/api/v1/me").want(t, http.StatusUnauthorized, "unauthenticated")
	}
	i.exchange(phone, late).want(t, http.StatusUnauthorized, "clerk_token_invalid")
	members := rafi.get(acme+"/members").want(t, http.StatusOK, "").items(t)
	if len(members) != 2 || members[1]["name"] != "Maya" || members[1]["email"] != "" || members[1]["role"] != "member" {
		t.Errorf("members = %v", members)
	}

	// The address is free again. Whoever has it now is somebody new, and sees nothing of before.
	again, _ := i.signUp(t, "maya@acme.com")
	again.get(acme).want(t, http.StatusNotFound, "not_found")
	if n := i.count(t, "SELECT count(*) FROM users"); n != 3 {
		t.Errorf("%d users, want 3", n)
	}
}

// E17-REQ-04
func TestCloudAccountBanned(t *testing.T) {
	t.Parallel()
	i := startCloud(t)
	maya, id := i.signUp(t, "maya@acme.com")
	i.workChecked(t)
	person := i.clerk.Get(id)
	late := i.token(id)

	person.Banned = true
	i.clerk.Save(person)
	i.report(t, "user.updated", id).want(t, http.StatusNoContent, "")
	i.waitUntil(t, "SELECT count(*) FROM users WHERE closed_at IS NOT NULL", 1)
	maya.get("/api/v1/me").want(t, http.StatusUnauthorized, "unauthenticated")
	i.exchange(maya, late).want(t, http.StatusForbidden, "account_closed")

	person.Banned = false
	i.clerk.Save(person)
	i.report(t, "user.updated", id).want(t, http.StatusNoContent, "")
	i.waitUntil(t, "SELECT count(*) FROM users WHERE closed_at IS NULL", 1)
	i.exchange(maya, i.token(id)).want(t, http.StatusOK, "")
	if me := maya.get("/api/v1/me").want(t, http.StatusOK, "").body; me["email"] != "maya@acme.com" {
		t.Errorf("me = %v", me)
	}

	person = clerktest.Person{FirstName: "Eve", Email: "eve@acme.com", Banned: true}
	i.exchange(i.client(t), i.token(i.clerk.Save(person))).want(t, http.StatusForbidden, "account_closed")
	// Reports about people without an account, and about other things, are fine.
	i.report(t, "user.updated", "user_unknown").want(t, http.StatusNoContent, "")
	i.report(t, "session.created", id).want(t, http.StatusNoContent, "")
	i.waitUntil(t, waiting, 0)
}

func TestCloudEmailChanged(t *testing.T) {
	t.Parallel()
	i := startCloud(t)
	maya, id := i.signUp(t, "maya@acme.com")
	i.signUp(t, "taken@acme.com")
	i.workChecked(t)
	person := i.clerk.Get(id)
	for _, step := range []struct {
		email      string
		unverified bool
		want       string
	}{
		{"new@acme.com", true, "maya@acme.com"}, // not confirmed yet
		{"New@acme.com", false, "new@acme.com"},
		{"taken@acme.com", false, "new@acme.com"}, // belongs to somebody else
	} {
		person.Email, person.Unverified = step.email, step.unverified
		i.clerk.Save(person)
		i.report(t, "user.updated", id).want(t, http.StatusNoContent, "")
		i.waitUntil(t, waiting, 0)
		if me := maya.get("/api/v1/me").want(t, http.StatusOK, "").body; me["email"] != step.want {
			t.Errorf("after a change to %s, the address is %v", step.email, me["email"])
		}
	}
}

// E17-REQ-04: the check finds what no report has told, and a wrong secret key closes nobody's account.
func TestCloudDailyCheck(t *testing.T) {
	t.Parallel()
	i := startCloud(t)
	rafi, _ := i.signUp(t, "rafi@acme.com")
	maya, gone := i.signUp(t, "maya@acme.com")
	budi, banned := i.signUp(t, "budi@acme.com")
	i.exec(t, "DELETE FROM river_job") // those of the new accounts would find the same
	i.clerk.Delete(gone)
	person := i.clerk.Get(banned)
	person.Banned = true
	i.clerk.Save(person)

	i.clerk.SetOtherAPI(true)
	i.startWorker(t, nil)
	i.waitUntil(t, checked, 1)
	i.waitUntil(t, "SELECT count(*) FROM river_job WHERE kind = 'clerk.sync' AND state = 'retryable' AND errors::text LIKE '%different applications%'", 3)
	for _, c := range []*client{rafi, maya, budi} {
		c.get("/api/v1/me").want(t, http.StatusOK, "")
	}

	i.clerk.SetOtherAPI(false)
	i.exec(t, "UPDATE river_job SET scheduled_at = now(), state = 'available' WHERE state = 'retryable'")
	i.waitUntil(t, "SELECT count(*) FROM users WHERE closed_at IS NOT NULL", 2)
	i.waitUntil(t, waiting, 0)
	rafi.get("/api/v1/me").want(t, http.StatusOK, "")
	for _, c := range []*client{maya, budi} {
		c.get("/api/v1/me").want(t, http.StatusUnauthorized, "unauthenticated")
	}
}

// E17-REQ-02: the next person who uses this browser must not be signed in.
func TestCloudSignOut(t *testing.T) {
	t.Parallel()
	i := startCloud(t)
	id := i.clerk.Save(clerktest.Person{FirstName: "Maya", Email: "maya@acme.com"})
	sessions, tokens, browsers := make([]string, 3), make([]string, 3), make([]*client, 3)
	for n := range browsers {
		sessions[n], browsers[n] = i.clerk.StartSession(id), i.client(t)
		tokens[n] = i.clerk.Sign(i.clerk.Claims(i.url, id, sessions[n]))
		i.exchange(browsers[n], tokens[n]).want(t, http.StatusOK, "")
	}
	// A browser that has lost its cookie gets a new session in place of the old one.
	browsers[0] = i.client(t)
	i.exchange(browsers[0], tokens[0]).want(t, http.StatusOK, "")
	if n := i.count(t, "SELECT count(*) FROM sessions"); n != 3 {
		t.Errorf("%d sessions, want 3", n)
	}

	browsers[0].post("/api/v1/auth/logout", nil).want(t, http.StatusNoContent, "")
	i.exchange(browsers[0], tokens[0]).want(t, http.StatusUnauthorized, "session_ended")
	browsers[1].get("/api/v1/me").want(t, http.StatusOK, "")
	i.work(t, nil, "clerk.end_session")
	if got := i.clerk.Ended(); !slices.Equal(got, sessions[:1]) {
		t.Errorf("ended %v at Clerk, want %v", got, sessions[:1])
	}

	browsers[1].post("/api/v1/me/sessions/end-others", nil).want(t, http.StatusNoContent, "")
	i.exchange(browsers[2], tokens[2]).want(t, http.StatusUnauthorized, "session_ended")
	i.exchange(browsers[1], tokens[1]).want(t, http.StatusOK, "")
	i.work(t, nil, "clerk.end_session")
	if got := i.clerk.Ended(); !slices.Equal(got, []string{sessions[0], sessions[2]}) {
		t.Errorf("ended %v at Clerk, want the first and the last of %v", got, sessions)
	}
	i.exec(t, "UPDATE ended_provider_sessions SET ended_at = now() - interval '31 days'")
	i.startWorker(t, nil) // it cleans up at the start
	i.waitUntil(t, "SELECT count(*) FROM ended_provider_sessions", 0)
}

// Every operation is there in the cloud or not, and somebody has decided which.
func TestEveryOperationIsDecidedForTheCloud(t *testing.T) {
	t.Parallel()
	a := &app{}
	if newPaidParts != nil {
		var err error
		if a.paid, err = newPaidParts(paidDeps{log: slog.New(slog.DiscardHandler)}); err != nil {
			t.Fatal(err)
		}
	}
	all := a.operations()
	for _, name := range slices.Sorted(maps.Keys(all)) {
		if _, decided := clerk.Operations[name]; !decided {
			t.Errorf("nobody has decided whether the operation %q (%s %s) exists in the cloud.\n"+
				"\tAdd it to Operations in internal/identity/clerk/operations.go. The comment there says what to turn off.\n"+
				"\tIf it is false, also hide its controls in the web app: useCloud in web/src/cloud.ts tells them about the mode.",
				name, all[name].Method, all[name].Path)
		}
	}
	for name := range clerk.Operations {
		if _, exists := all[name]; !exists && newPaidParts != nil && !strings.HasPrefix(name, "probe-paid-") && name != "receive-payment-report" {
			t.Errorf("internal/identity/clerk/operations.go decides about the operation %q, which does not exist (any more)", name)
		}
	}
}

// E17-REQ-01: what needs a password or an admin of the installation answers like an address that has
// never been there.
func TestCloudHasNoPasswords(t *testing.T) {
	t.Parallel()
	i := startCloud(t)
	maya, _ := i.signUp(t, "maya@acme.com")
	maya.post("/api/v1/workspaces", object{"name": "Acme", "slug": "acme"}).want(t, http.StatusCreated, "")
	i.exec(t, "UPDATE users SET is_instance_admin = true") // it would not help
	parameter := regexp.MustCompile(`\{[^}]*\}`)
	off := 0
	for name, op := range i.app.operations() {
		if clerk.Operations[name] {
			continue
		}
		off++
		path := httpapi.Prefix + strings.TrimPrefix(parameter.ReplaceAllString(op.Path, "acme"), httpapi.Prefix)
		for _, c := range []*client{maya, i.client(t)} {
			if r := c.do(op.Method, path, object{}); r.status != http.StatusNotFound || r.code() != "not_found" {
				t.Errorf("%s: %s %s answers %d %s", name, op.Method, path, r.status, r.raw)
			}
		}
	}
	if off < 7 {
		t.Errorf("only %d operations are turned off", off)
	}
}

// E17-REQ-01, INV-3: an installation of one's own has nothing of this.
func TestSelfHostHasNoClerk(t *testing.T) {
	t.Parallel()
	i, rafi := startWithAdmin(t)
	r := rafi.get("/api/v1/instance").want(t, http.StatusOK, "")
	if strings.Contains(r.raw, "clerk") {
		t.Errorf("the web app gets %s", r.raw)
	}
	if got := r.header.Get("Content-Security-Policy"); got != "default-src 'self'; img-src 'self' data:; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'" {
		t.Errorf("Content-Security-Policy = %q", got)
	}
	fake := newClerk(t)
	id := fake.Save(clerktest.Person{FirstName: "Maya", Email: "maya@acme.com"})
	rafi.post(clerkSignIn, object{"token": fake.SignIn(i.url, id)}).want(t, http.StatusNotFound, "not_found")
	body, header := fake.Report("user.deleted", id)
	cloud{i, fake}.sendReport(t, body, header).want(t, http.StatusNotFound, "not_found")
}

// E17-REQ-04: a workspace never depends on an owner who cannot sign in.
func TestCloudClosedOwner(t *testing.T) {
	t.Parallel()
	i := startCloud(t)
	rafi, _ := i.signUp(t, "rafi@acme.com")
	rafi.post("/api/v1/workspaces", object{"name": "Acme", "slug": "acme"}).want(t, http.StatusCreated, "")
	token := tokenOf(t, rafi.invite("maya@acme.com", "admin")["url"])
	maya, id := i.signUp(t, "maya@acme.com")
	maya.accept(token).want(t, http.StatusOK, "")
	memberID := maya.get("/api/v1/me").want(t, http.StatusOK, "").body["id"].(string)
	i.workChecked(t)
	setBanned := func(banned bool) {
		t.Helper()
		person := i.clerk.Get(id)
		person.Banned = banned
		i.clerk.Save(person)
		i.report(t, "user.updated", id).want(t, http.StatusNoContent, "")
		i.waitUntil(t, waiting, 0)
	}
	setRole := func(userID, role string) response {
		t.Helper()
		version := i.count(t, "SELECT version FROM memberships WHERE user_id = $1", userID)
		return rafi.do(http.MethodPatch, acme+"/members/"+userID, object{"role": role, "version": version})
	}

	setBanned(true)
	rafi.post(acme+"/transfer", object{"user_id": memberID}).want(t, http.StatusUnprocessableEntity, "account_closed")
	setRole(memberID, "owner").want(t, http.StatusUnprocessableEntity, "account_closed")
	setRole(memberID, "member").want(t, http.StatusNoContent, "")

	// Nor can the last owner who can sign in give that up.
	setBanned(false)
	setRole(memberID, "owner").want(t, http.StatusNoContent, "")
	setBanned(true)
	rafiID := rafi.get("/api/v1/me").want(t, http.StatusOK, "").body["id"].(string)
	setRole(rafiID, "admin").want(t, http.StatusConflict, "last_owner")
	rafi.do(http.MethodDelete, acme+"/members/"+rafiID, nil).want(t, http.StatusConflict, "last_owner")
	rafi.do(http.MethodDelete, acme+"/members/"+memberID, nil).want(t, http.StatusNoContent, "")
}

// The two modes never share a database.
func TestCloudNeedsItsOwnDatabase(t *testing.T) {
	t.Parallel()
	refuses := func(cfg config.App, want string) {
		t.Helper()
		a, err := newApp(t.Context(), cfg, slog.New(slog.DiscardHandler), false)
		if err == nil {
			a.close()
		}
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("the start says %v, want %q", err, want)
		}
	}
	fake := newClerk(t)
	i, _ := startWithAdmin(t)
	cfg := i.app.cfg
	cloudMode(fake)(&cfg)
	refuses(cfg, "a database of its own")

	// Visitors of a public demo have neither a password nor an identity.
	demo := start(t, demoMode(10, 300))
	demo.client(t).post("/api/v1/demo", object{"timezone": "UTC"}).want(t, http.StatusCreated, "")
	cfg = demo.app.cfg
	cfg.Demo = nil
	cloudMode(fake)(&cfg)
	refuses(cfg, "a database of its own")

	in := startCloud(t)
	in.signUp(t, "maya@acme.com")
	_, gone := in.signUp(t, "budi@acme.com") // the cloud has closed this account itself, and forgotten its identity
	in.workChecked(t)
	in.clerk.Delete(gone)
	in.report(t, "user.deleted", gone).want(t, http.StatusNoContent, "")
	in.waitUntil(t, "SELECT count(*) FROM users WHERE closed_at IS NOT NULL", 1)
	cfg = in.app.cfg
	again, err := newApp(t.Context(), cfg, slog.New(slog.DiscardHandler), false) // as after a restart
	if err != nil {
		t.Fatal(err)
	}
	again.close()
	cloudMode(fake)(&cfg)
	refuses(cfg, "a database of its own")
}

// `serve` has no setup token in the cloud.
func TestServeCloud(t *testing.T) {
	t.Parallel()
	i := startCloud(t)
	var log lockedBuffer
	i.app.log = slog.New(slog.NewTextHandler(&log, nil))
	i.app.cfg.ListenAddr = "127.0.0.1:0"
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if err := i.app.serve(ctx); err != nil {
		t.Fatal(err)
	}
	if text := log.String(); !strings.Contains(text, "serving") || strings.Contains(text, "token") {
		t.Errorf("the log says %s", text)
	}
}

// lockedBuffer collects a log that several goroutines write.
type lockedBuffer struct {
	mu   sync.Mutex
	text bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.text.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.text.String()
}

// With the variables of the cloud, the command for the admin of an installation has nothing to do.
func TestCloudResetsNoPasswords(t *testing.T) {
	i := start(t)
	t.Setenv("PACETION_CLERK_PUBLISHABLE_KEY", clerktest.PublishableKey("https://clerk.example.com"))
	t.Setenv("PACETION_CLERK_SECRET_KEY", clerktest.SecretKey)
	if _, _, err := i.command(t, "reset-password", "maya@acme.com"); err == nil || !strings.Contains(err.Error(), "also needs PACETION_CLERK_WEBHOOK_SECRET") {
		t.Errorf("with half a configuration: %v", err)
	}
	t.Setenv("PACETION_CLERK_WEBHOOK_SECRET", clerktest.WebhookSecret)
	if _, _, err := i.command(t, "reset-password", "maya@acme.com"); err == nil || !strings.Contains(err.Error(), "no passwords in the cloud") {
		t.Errorf("in the cloud: %v", err)
	}
}
