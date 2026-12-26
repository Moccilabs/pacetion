package main

import (
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/google/uuid"
)

const newPassword = "a brand new password"

func (c *client) changeMe(change object) response {
	c.t.Helper()
	return c.do(http.MethodPatch, "/api/v1/me", change)
}

func (c *client) changePassword(current, changed string) response {
	c.t.Helper()
	return c.post("/api/v1/me/password", object{"current_password": current, "new_password": changed})
}

func (c *client) wantSignedIn(signedIn bool) {
	c.t.Helper()
	if r := c.get("/api/v1/me"); (r.status == http.StatusOK) != signedIn {
		c.t.Errorf("GET /me = %d, want signed in = %v", r.status, signedIn)
	}
}

// E01-REQ-26
func TestProfile(t *testing.T) {
	t.Parallel()
	i, rafi := startWithWorkspace(t)
	maya := i.addMember(t, rafi, "maya@company.com", "member")
	if me := maya.get("/api/v1/me").body; me["title"] != "" || me["timezone"] != "" || me["theme"] != "system" {
		t.Errorf("a new account starts with %v", me)
	}
	maya.changeMe(object{"name": " Maya Chen ", "title": " Product Lead ", "timezone": "Asia/Jakarta"}).want(t, http.StatusOK, "")
	if m := rafi.member("maya@company.com"); m["name"] != "Maya Chen" || m["title"] != "Product Lead" || m["timezone"] != "Asia/Jakarta" {
		t.Errorf("the member list shows %v", m)
	}

	for name, change := range map[string]object{
		"timezone": {"timezone": "Asia/Atlantis"}, "empty name": {"name": " "}, "line break": {"title": "a\nb"}, "theme": {"theme": "pink"},
	} {
		if r := maya.changeMe(change); r.status != http.StatusUnprocessableEntity {
			t.Errorf("%s = %d %s", name, r.status, r.raw)
		}
	}
	// Nobody changes the address, not even by sending it along.
	maya.changeMe(object{"email": "other@company.com"}).want(t, http.StatusUnprocessableEntity, "validation_failed")

	// The theme follows the account to another browser, and leaves the rest alone.
	maya.changeMe(object{"theme": "dark"}).want(t, http.StatusOK, "")
	other := login(i.client(t), "maya@company.com", password).want(t, http.StatusOK, "")
	if other.body["theme"] != "dark" || other.body["title"] != "Product Lead" || other.body["email"] != "maya@company.com" {
		t.Errorf("signed in as %s", other.raw)
	}
	if r := maya.changeMe(object{"title": "", "timezone": ""}).want(t, http.StatusOK, ""); r.body["title"] != "" || r.body["timezone"] != "" {
		t.Errorf("cleared: %s", r.raw)
	}
}

// E01-REQ-27
func TestChangePassword(t *testing.T) {
	t.Parallel()
	i, rafi := startWithAdmin(t, withSMTP)
	other, maya := i.client(t), i.addUser(t, "maya@company.com")
	login(other, "rafi@company.com", password).want(t, http.StatusOK, "")
	i.client(t).post("/api/v1/auth/forgot-password", object{"email": "rafi@company.com"}).want(t, http.StatusNoContent, "")

	rafi.changePassword("wrong", newPassword).want(t, http.StatusForbidden, "wrong_password")
	rafi.changePassword(password, "short").want(t, http.StatusUnprocessableEntity, "validation_failed")
	other.wantSignedIn(true)

	before := rafi.get("/api/v1/me").body["password_changed_at"]
	rafi.changePassword(password, newPassword).want(t, http.StatusNoContent, "")
	if rafi.get("/api/v1/me").body["password_changed_at"] == before {
		t.Error("the date of the last change stays")
	}
	rafi.wantSignedIn(true)
	other.wantSignedIn(false)
	maya.wantSignedIn(true)
	login(i.client(t), "rafi@company.com", password).want(t, http.StatusUnauthorized, "invalid_credentials")
	login(i.client(t), "rafi@company.com", newPassword).want(t, http.StatusOK, "")
	if n := i.count(t, "SELECT count(*) FROM password_resets WHERE closed_at IS NULL"); n != 0 {
		t.Error("a reset link from before the change still works")
	}
	i.wantStoredNowhere(t, password, newPassword)
}

// E01-REQ-27: guesses here and on the sign-in page count together.
func TestPasswordChangeStopsGuessing(t *testing.T) {
	t.Parallel()
	i, rafi := startWithAdmin(t)
	for range 5 {
		rafi.changePassword("wrong", newPassword).want(t, http.StatusForbidden, "wrong_password")
		login(i.client(t), "rafi@company.com", "wrong").want(t, http.StatusUnauthorized, "invalid_credentials")
	}
	if r := rafi.changePassword(password, newPassword).want(t, http.StatusTooManyRequests, "too_many_attempts"); r.header.Get("Retry-After") == "" {
		t.Error("no Retry-After header")
	}
	login(i.client(t), "rafi@company.com", password).want(t, http.StatusTooManyRequests, "too_many_attempts")
	rafi.wantSignedIn(true)
}

// E01-REQ-27: whoever signs in with the old password at the moment of the change does not
// stay signed in.
func TestSignInDuringAPasswordChange(t *testing.T) {
	t.Parallel()
	i, rafi := startWithAdmin(t)
	clients := []*client{i.client(t), i.client(t), i.client(t)}
	calls := []func() response{func() response { return rafi.changePassword(password, newPassword) }}
	for _, c := range clients {
		calls = append(calls, func() response { return login(c, "rafi@company.com", password) })
	}
	if got := parallel(calls...); got[http.StatusNoContent] != 1 {
		t.Fatalf("answers: %v", got)
	}
	for _, c := range clients {
		c.wantSignedIn(false)
	}
	rafi.wantSignedIn(true)
}

// E01-REQ-28
func TestSessions(t *testing.T) {
	t.Parallel()
	i, rafi := startWithAdmin(t)
	maya := i.addUser(t, "maya@company.com")
	const firefox = "Mozilla/5.0 (X11; Linux x86_64; rv:140.0) Gecko/20100101 Firefox/140.0"
	phone, tablet := i.client(t), i.client(t)
	for _, c := range []*client{phone, tablet} {
		c.do(http.MethodPost, "/api/v1/auth/login", object{"email": "rafi@company.com", "password": password}, "User-Agent", firefox).want(t, http.StatusOK, "")
	}
	i.exec(t, "INSERT INTO sessions (id, user_id, token_hash, user_agent, expires_at) SELECT gen_random_uuid(), id, 'x', 'expired', now() FROM users WHERE name LIKE 'Rafi%'")

	sessions := rafi.get("/api/v1/me/sessions").want(t, http.StatusOK, "").items(t)
	if len(sessions) != 3 {
		t.Fatalf("%d sessions, want 3", len(sessions))
	}
	if sessions[0]["current"] != true || sessions[1]["user_agent"] != firefox || sessions[1]["current"] != false || sessions[1]["last_used_at"] == nil {
		t.Errorf("sessions = %v", sessions)
	}
	if r := rafi.get("/api/v1/me/sessions").raw; strings.Contains(r, "token") {
		t.Errorf("the list contains tokens: %s", r)
	}
	// The oldest, the middle and the newest session: the current one comes first, and every one once.
	for _, c := range []*client{rafi, phone, tablet} {
		for _, limit := range []string{"1", "2", "3"} {
			paged := map[any]bool{}
			total := 0
			for path := "/api/v1/me/sessions?limit=" + limit; ; {
				page := c.get(path).want(t, http.StatusOK, "")
				for _, s := range page.items(t) {
					if s["current"] != (total == 0) {
						t.Errorf("limit %s: session %d has current = %v", limit, total, s["current"])
					}
					paged[s["id"]] = true
					total++
				}
				next, more := page.body["next_cursor"].(string)
				if !more {
					break
				}
				path = "/api/v1/me/sessions?limit=" + limit + "&cursor=" + next
			}
			if total != 3 || len(paged) != 3 {
				t.Errorf("limit %s: %d sessions, %d different ones, want 3", limit, total, len(paged))
			}
		}
	}

	end := func(c *client, id any) response {
		return c.do(http.MethodDelete, "/api/v1/me/sessions/"+id.(string), nil)
	}
	theirs := maya.get("/api/v1/me/sessions").items(t)
	if len(theirs) != 1 {
		t.Fatalf("maya sees %d sessions, want 1", len(theirs))
	}
	end(rafi, theirs[0]["id"]).want(t, http.StatusNotFound, "not_found")
	end(rafi, uuid.NewString()).want(t, http.StatusNotFound, "not_found")
	end(rafi, sessions[1]["id"]).want(t, http.StatusNoContent, "")
	tablet.wantSignedIn(false)
	phone.wantSignedIn(true)

	rafi.post("/api/v1/me/sessions/end-others", nil).want(t, http.StatusNoContent, "")
	phone.wantSignedIn(false)
	rafi.wantSignedIn(true)
	maya.wantSignedIn(true)
}

func (i *instance) forgot(t *testing.T, email string) response {
	t.Helper()
	return i.client(t).post("/api/v1/auth/forgot-password", object{"email": email})
}

func (i *instance) reset(t *testing.T, token, password string) response {
	t.Helper()
	return i.client(t).post("/api/v1/auth/reset-password", object{"token": token, "password": password})
}

func (i *instance) checkReset(t *testing.T, token string) response {
	t.Helper()
	return i.client(t).post("/api/v1/auth/reset-password/check", object{"token": token})
}

// resetToken returns the token of a new link, the way the command makes it.
func (i *instance) resetToken(t *testing.T, email string) string {
	t.Helper()
	link, err := i.app.identity.IssueResetLink(t.Context(), email)
	if err != nil {
		t.Fatal(err)
	}
	return tokenOf(t, link)
}

// E01-REQ-29
func TestForgotPassword(t *testing.T) {
	t.Parallel()
	i, _ := startWithAdmin(t, withSMTP)
	known := i.forgot(t, " Rafi@Company.com ").want(t, http.StatusNoContent, "")
	unknown := i.forgot(t, "nobody@company.com").want(t, http.StatusNoContent, "")
	if known.raw != unknown.raw || len(known.header) != len(unknown.header) {
		t.Errorf("known: %v, unknown: %v", known.header, unknown.header)
	}
	// Both wrote the same rows, so the time says nothing either.
	for _, email := range []string{"rafi@company.com", "nobody@company.com"} {
		if n := i.count(t, "SELECT count(*) FROM password_resets p JOIN river_job j ON j.args->>'reset_id' = p.id::text WHERE p.email = $1", email); n != 1 {
			t.Errorf("%d jobs for %s, want 1", n, email)
		}
	}
	i.forgot(t, "not an address").want(t, http.StatusUnprocessableEntity, "validation_failed")

	mailer := &fakeMailer{failures: 1}
	i.work(t, mailer, "identity.reset_email")
	if len(mailer.sent) != 1 || mailer.sent[0].To != "rafi@company.com" {
		t.Fatalf("sent %+v", mailer.sent)
	}
	link := regexp.MustCompile(regexp.QuoteMeta(i.url) + `/reset-password/\S+`).FindString(mailer.sent[0].Text)
	token := tokenOf(t, link)
	i.wantStoredNowhere(t, token)

	i.checkReset(t, token).want(t, http.StatusNoContent, "")
	i.reset(t, token, newPassword).want(t, http.StatusOK, "")
	login(i.client(t), "rafi@company.com", newPassword).want(t, http.StatusOK, "")
	i.wantStoredNowhere(t, token, newPassword)
}

// E01-REQ-29: at most 3 emails to one address in 15 minutes, with the same answer.
func TestForgotPasswordLimit(t *testing.T) {
	t.Parallel()
	i, _ := startWithAdmin(t, withSMTP)
	jobs := func() int { return i.count(t, "SELECT count(*) FROM river_job WHERE kind = 'identity.reset_email'") }
	ask := func() response { return i.forgot(t, "rafi@company.com") }
	if got := parallel(ask, ask, ask, ask, ask, ask); got[http.StatusNoContent] != 6 {
		t.Errorf("answers: %v", got)
	}
	if n := jobs(); n != 3 {
		t.Fatalf("%d emails queued, want 3", n)
	}
	// The link in the last email still works.
	if n := i.count(t, "SELECT count(*) FROM password_resets WHERE closed_at IS NULL"); n != 1 {
		t.Errorf("%d open links, want 1", n)
	}
	// The limit is per address, and the command does not have one.
	i.forgot(t, "maya@company.com").want(t, http.StatusNoContent, "")
	if n := jobs(); n != 4 {
		t.Errorf("%d emails queued, want 4", n)
	}
	i.resetToken(t, "rafi@company.com")

	i.exec(t, "UPDATE password_resets SET created_at = created_at - interval '15 minutes'")
	i.forgot(t, "rafi@company.com").want(t, http.StatusNoContent, "")
	if n := jobs(); n != 5 {
		t.Errorf("%d emails queued after 15 minutes, want 5", n)
	}

	// Only the newest one is sent, because it replaced the others.
	mailer := &fakeMailer{}
	i.work(t, mailer, "identity.reset_email")
	if len(mailer.sent) != 1 {
		t.Errorf("sent %d emails, want 1", len(mailer.sent))
	}
}

// E01-REQ-29
func TestResetPassword(t *testing.T) {
	t.Parallel()
	i, rafi := startWithAdmin(t)
	maya := i.addUser(t, "maya@company.com")
	for range 10 {
		login(i.client(t), "rafi@company.com", "wrong").want(t, http.StatusUnauthorized, "invalid_credentials")
	}
	login(i.client(t), "rafi@company.com", password).want(t, http.StatusTooManyRequests, "too_many_attempts")

	token := i.resetToken(t, "rafi@company.com")
	i.reset(t, token, "short").want(t, http.StatusUnprocessableEntity, "validation_failed")
	if r := i.reset(t, token, newPassword).want(t, http.StatusOK, ""); r.header.Get("Set-Cookie") != "" {
		t.Error("the reset signs in")
	}
	rafi.wantSignedIn(false)
	maya.wantSignedIn(true)
	login(i.client(t), "rafi@company.com", password).want(t, http.StatusUnauthorized, "invalid_credentials")
	login(i.client(t), "rafi@company.com", newPassword).want(t, http.StatusOK, "")

	replaced, expired := i.resetToken(t, "rafi@company.com"), i.resetToken(t, "maya@company.com")
	open := i.resetToken(t, "rafi@company.com")
	i.exec(t, "UPDATE password_resets SET expires_at = now() WHERE email = 'maya@company.com'")
	tampered := []byte(open)
	tampered[3] ^= 1
	for name, dead := range map[string]string{
		"used": token, "replaced": replaced, "expired": expired, "tampered": string(tampered), "empty": "", "nonsense": "abc",
	} {
		for _, r := range []response{i.checkReset(t, dead), i.reset(t, dead, "yet another password")} {
			if r.status != http.StatusGone || r.code() != "reset_invalid" {
				t.Errorf("%s = %d %s", name, r.status, r.raw)
			}
		}
	}
	// A link that lets someone into a workspace is no reset link.
	rafi = i.client(t)
	login(rafi, "rafi@company.com", newPassword).want(t, http.StatusOK, "")
	rafi.post("/api/v1/workspaces", object{"name": "Acme", "slug": "acme"}).want(t, http.StatusCreated, "")
	i.checkReset(t, rafi.joinToken()).want(t, http.StatusGone, "reset_invalid")

	use := func(p string) func() response { return func() response { return i.reset(t, open, p) } }
	if got := parallel(use("password one"), use("password two"), use("password three")); got[http.StatusOK] != 1 || got[http.StatusGone] != 2 {
		t.Errorf("one link used three times at once: %v", got)
	}
}

// A reset and a password change at the same time both get an answer. The first one wins: a new
// password ends the open links, and a reset ends the sessions and the old password.
func TestResetDuringAPasswordChange(t *testing.T) {
	t.Parallel()
	i, rafi := startWithAdmin(t)
	token := i.resetToken(t, "rafi@company.com")
	var change, reset response
	got := parallel(
		func() response { change = rafi.changePassword(password, newPassword); return change },
		func() response { reset = i.reset(t, token, "password from the link"); return reset },
		func() response { return login(i.client(t), "rafi@company.com", password) },
	)
	changed := change.status == http.StatusNoContent && reset.status == http.StatusGone
	// Either the session or the old password is gone when the change arrives.
	refused := change.status == http.StatusUnauthorized || change.status == http.StatusForbidden
	wasReset := refused && reset.status == http.StatusOK
	if got[http.StatusInternalServerError] != 0 || !changed && !wasReset {
		t.Fatalf("the change answers %d, the reset %d, all: %v", change.status, reset.status, got)
	}
	valid := newPassword
	if wasReset {
		valid = "password from the link"
	}
	login(i.client(t), "rafi@company.com", valid).want(t, http.StatusOK, "")
}

// E01-REQ-30
func TestResetWithoutEmail(t *testing.T) {
	i, rafi := startWithAdmin(t)
	i.forgot(t, "rafi@company.com").want(t, http.StatusConflict, "email_disabled")

	out, problems, err := i.command(t, "reset-password", " Rafi@company.com ")
	if err != nil {
		t.Fatal(err)
	}
	link := strings.TrimSuffix(out, "\n")
	if !strings.HasPrefix(link, i.url+"/reset-password/") || strings.ContainsAny(link, " \n") {
		t.Fatalf("the command prints %q", out)
	}
	token := tokenOf(t, link)
	if strings.Contains(problems, token) {
		t.Error("the link is in the log")
	}
	i.wantStoredNowhere(t, token)
	i.reset(t, token, newPassword).want(t, http.StatusOK, "")
	rafi.wantSignedIn(false)
	login(i.client(t), "rafi@company.com", newPassword).want(t, http.StatusOK, "")

	if out, _, err := i.command(t, "reset-password", "nobody@company.com"); err == nil || err == errUsage || out != "" {
		t.Errorf("for an unknown address: %q, %v", out, err)
	}
}
