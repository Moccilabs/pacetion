//go:build ee && devkeys

package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/ee/saml/samltest"
	"github.com/Moccilabs/pacetion/internal/platform/config"
)

const (
	samlPath   = "/api/v1/instance/saml"
	samlTarget = "/acme/settings/saml"
	idpName    = "https://idp.acme.com/metadata"
)

func withHTTPS(cfg *config.App) { cfg.BaseURL.Scheme = "https" }

// company is an instance with a license, a workspace and an identity provider.
type company struct {
	*instance
	rafi *client // owner, and admin of the installation
	idp  *samltest.IdP
}

func startCompany(t *testing.T, options ...func(*config.App)) company {
	t.Helper()
	i, rafi := startWithWorkspace(t, append(options, withHTTPS)...)
	rafi.saveLicense(makeKey(t, "Acme", inDays(400))).want(t, http.StatusOK, "")
	return company{i, rafi, samltest.New(idpName)}
}

// startWithSAML returns one where the sign-in page offers SSO.
func startWithSAML(t *testing.T, options ...func(*config.App)) company {
	t.Helper()
	co := startCompany(t, options...)
	co.connect(t)
	co.rafi.switchSAML(true, false).want(t, http.StatusOK, "")
	return co
}

// connect saves the metadata and passes the test.
func (co company) connect(t *testing.T) {
	t.Helper()
	co.rafi.saveSAML(object{"metadata_xml": co.idp.Metadata()}).want(t, http.StatusOK, "")
	r := co.test(t, func(a *samltest.Answer) {})
	if r["test"].(map[string]any)["state"] != "passed" {
		t.Fatalf("the test did not pass: %v", r)
	}
}

func (c *client) saml() map[string]any {
	c.t.Helper()
	return c.get(samlPath).want(c.t, http.StatusOK, "").body
}

func (c *client) saveSAML(change object) response {
	c.t.Helper()
	body := object{"version": c.saml()["version"], "session_hours": 12}
	for name, value := range change {
		body[name] = value
	}
	return c.put(samlPath, body)
}

func (c *client) switchSAML(enabled, required bool) response {
	c.t.Helper()
	return c.put(samlPath+"/switches", object{"version": c.saml()["version"], "enabled": enabled, "required": required})
}

// test makes a test sign-in, with a change of the answer, and returns the settings after it.
func (co company) test(t *testing.T, change func(*samltest.Answer)) map[string]any {
	t.Helper()
	r := co.rafi.post(samlPath+"/test", object{"version": co.rafi.saml()["version"], "target": samlTarget}).want(t, http.StatusOK, "")
	request := readRequest(t, r)
	answer := co.idp.Answer(request, "u-test", "rafi@company.com", "Rafi Pratama")
	change(&answer)
	if to := co.rafi.bring(request, samltest.Response(co.idp.Sign(answer))); to.path != samlTarget {
		t.Errorf("a test leads to %+v", to)
	}
	return co.rafi.saml()
}

func readRequest(t *testing.T, r response) samltest.Request {
	t.Helper()
	address, _ := r.body["url"].(string)
	request, err := samltest.ReadRequest(address)
	if err != nil {
		t.Fatalf("%s: %v", address, err)
	}
	return request
}

// place is where a browser ends up after an answer.
type place struct {
	path          string
	reason, email string
}

// bring posts an answer like the page of an identity provider does, and does not follow.
func (c *client) bring(request samltest.Request, answer string) place {
	c.t.Helper()
	form := url.Values{"SAMLResponse": {samltest.Encode(answer)}, "RelayState": {request.RelayState}}
	req, err := http.NewRequestWithContext(c.t.Context(), http.MethodPost, c.url+"/api/v1/auth/saml/acs", strings.NewReader(form.Encode()))
	if err != nil {
		c.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", "https://idp.acme.com")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	browser := *c.http
	browser.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err := browser.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	if res.StatusCode != http.StatusSeeOther {
		c.t.Fatalf("the answer got %d: %s", res.StatusCode, raw)
	}
	to, err := url.Parse(res.Header.Get("Location"))
	if err != nil {
		c.t.Fatal(err)
	}
	values, err := url.ParseQuery(to.Fragment)
	if err != nil {
		c.t.Fatal(err)
	}
	if to.RawQuery != "" && strings.Contains(to.RawQuery, "@") {
		c.t.Errorf("an email address gets into logs: %s", to)
	}
	return place{to.Path, values.Get("reason"), values.Get("email")}
}

func (c *client) startSAML(t *testing.T) samltest.Request {
	t.Helper()
	return readRequest(t, c.post("/api/v1/auth/saml/start", object{"target": "/acme/work"}).want(t, http.StatusOK, ""))
}

// sso signs somebody in through the identity provider.
func (co company) sso(t *testing.T, c *client, subject, email string) place {
	t.Helper()
	request := c.startSAML(t)
	return c.bring(request, samltest.Response(co.idp.Sign(co.idp.Answer(request, subject, email, "Dina Sari"))))
}

func refusedWith(reason, email string) place { return place{"/sign-in/sso/refused", reason, email} }

func (i *instance) features(t *testing.T) []any {
	t.Helper()
	return i.client(t).get("/api/v1/instance").want(t, http.StatusOK, "").body["features"].([]any)
}

// samlEvents returns the changes of every event about the settings, the oldest first.
func (i *instance) samlEvents(t *testing.T) (all []map[string]map[string]any) {
	t.Helper()
	list := i.text(t, "SELECT coalesce(json_agg(changes ORDER BY id), '[]')::text FROM instance_events WHERE type = 'instance.saml_settings_changed' AND actor_id IS NOT NULL")
	if err := json.Unmarshal([]byte(list), &all); err != nil {
		t.Fatal(err)
	}
	return all
}

// E15-REQ-01
func TestSAMLSettings(t *testing.T) {
	t.Parallel()
	co := startCompany(t)
	first := co.rafi.saml()
	base := co.app.cfg.BaseURL.String()
	if first["entity_id"] != base+"/saml" || first["acs_url"] != base+"/api/v1/auth/saml/acs" || first["session_hours"] != 12.0 ||
		first["version"] != 0.0 || first["enabled"] != false || first["https"] != true || first["test"].(map[string]any)["state"] != "none" {
		t.Errorf("before anything is saved: %v", first)
	}
	fields := func(r response) string {
		var where []string
		for _, e := range r.want(t, http.StatusUnprocessableEntity, "validation_failed").body["errors"].([]any) {
			problem := e.(map[string]any)
			where = append(where, problem["location"].(string)+" "+problem["message"].(string))
		}
		return strings.Join(where, ", ")
	}
	private := "https://" + co.app.cfg.BaseURL.Host + "/metadata.xml" // this server itself
	for name, tc := range map[string]struct {
		change object
		want   string
	}{
		"nothing":                {object{}, "body.metadata_url Enter"},
		"both":                   {object{"metadata_url": private, "metadata_xml": co.idp.Metadata()}, "body.metadata_url Use the URL or"},
		"private address":        {object{"metadata_url": private}, "body.metadata_url This address is in a private network"},
		"cloud metadata service": {object{"metadata_url": "https://169.254.169.254/latest"}, "body.metadata_url This address is in a private network"},
		"no https":               {object{"metadata_url": "http://idp.acme.com/metadata.xml"}, "body.metadata_url Enter an address that starts with https://"},
		"no certificate":         {object{"metadata_xml": strings.Replace(co.idp.Metadata(), `use="signing"`, `use="encryption"`, 1)}, "body.metadata_xml This has no certificate"},
		"expired certificate":    {object{"metadata_xml": samltest.New(idpName).Until(inDays(-1)).Metadata()}, "body.metadata_xml The certificate in this expired"},
		"other text":             {object{"metadata_xml": "hello"}, "body.metadata_xml This is not the metadata"},
	} {
		if got := fields(co.rafi.saveSAML(tc.change)); !strings.HasPrefix(got, tc.want) {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
	if now := co.rafi.saml(); now["version"] != 0.0 {
		t.Errorf("a refused change was saved: %v", now)
	}

	saved := co.rafi.saveSAML(object{"metadata_xml": co.idp.Metadata(), "session_hours": 8}).want(t, http.StatusOK, "").body
	if saved["version"] != 1.0 || saved["session_hours"] != 8.0 || saved["metadata_xml"] != co.idp.Metadata() || saved["tested"] != false {
		t.Errorf("saved %v", saved)
	}
	// INV-5: an old version overwrites nothing, and the answer has what is there now.
	conflict := co.rafi.put(samlPath, object{"version": 0, "session_hours": 1, "metadata_xml": co.idp.Metadata()}).want(t, http.StatusConflict, "version_conflict")
	if current := conflict.body["current"].(map[string]any); current["session_hours"] != 8.0 || current["version"] != 1.0 {
		t.Errorf("current = %v", current)
	}
	co.rafi.put(samlPath+"/switches", object{"version": 0, "enabled": false, "required": false}).want(t, http.StatusConflict, "version_conflict")

	// The same again changes nothing.
	co.rafi.saveSAML(object{"metadata_xml": co.idp.Metadata(), "session_hours": 8}).want(t, http.StatusOK, "")
	co.rafi.saveSAML(object{"metadata_xml": co.idp.Metadata(), "session_hours": 4}).want(t, http.StatusOK, "")
	events := co.samlEvents(t)
	if len(events) != 2 || events[0]["metadata"] == nil || events[1]["session_hours"]["old"] != 8.0 || events[1]["session_hours"]["new"] != 4.0 || len(events[1]) != 1 {
		t.Errorf("events = %v", events)
	}
	if n := co.count(t, "SELECT count(*) FROM instance_events WHERE changes::text LIKE '%idp.acme.com%' OR changes::text LIKE '%Certificate%'"); n != 0 {
		t.Error("an event repeats the metadata")
	}
}

// E15-REQ-01, INV-1
func TestSAMLIsForInstanceAdmins(t *testing.T) {
	t.Parallel()
	co := startCompany(t)
	priya := co.addMember(t, co.rafi, "priya@company.com", "admin")
	for _, r := range []response{
		priya.get(samlPath), priya.put(samlPath, object{"nonsense": 1}), priya.post(samlPath+"/test", object{}), priya.put(samlPath+"/switches", object{}),
	} {
		r.want(t, http.StatusNotFound, "not_found")
	}
	co.client(t).get(samlPath).want(t, http.StatusUnauthorized, "unauthenticated")
}

// E15-REQ-02
func TestSAMLTest(t *testing.T) {
	t.Parallel()
	co := startCompany(t)
	co.rafi.post(samlPath+"/test", object{"version": 0, "target": samlTarget}).want(t, http.StatusConflict, "saml_test_required")
	co.rafi.switchSAML(true, false).want(t, http.StatusConflict, "saml_test_required")
	co.rafi.saveSAML(object{"metadata_xml": co.idp.Metadata()}).want(t, http.StatusOK, "")
	co.rafi.switchSAML(true, false).want(t, http.StatusConflict, "saml_test_required")

	failed := co.test(t, func(a *samltest.Answer) { a.Audience = "https://old.acme.com/saml" })
	result := failed["test"].(map[string]any)
	if result["state"] != "failed" || result["problem"] != "wrong_audience" || !strings.Contains(result["text"].(string), "https://old.acme.com/saml") || result["at"] == nil {
		t.Errorf("a failed test: %v", result)
	}
	co.rafi.switchSAML(true, false).want(t, http.StatusConflict, "saml_test_required")
	if noEmail := co.test(t, func(a *samltest.Answer) { a.Attributes = nil })["test"].(map[string]any); noEmail["problem"] != "no_email" || noEmail["id"] != "u-test" {
		t.Errorf("a test without an address: %v", noEmail)
	}

	sessions := co.count(t, "SELECT count(*) FROM sessions")
	passed := co.test(t, func(a *samltest.Answer) {})
	if result := passed["test"].(map[string]any); result["state"] != "passed" || result["id"] != "u-test" || result["email"] != "rafi@company.com" || result["name"] != "Rafi Pratama" || passed["tested"] != true {
		t.Errorf("a test that passed: %v", passed)
	}
	if co.count(t, "SELECT count(*) FROM sessions") != sessions || co.count(t, "SELECT count(*) FROM external_identities") != 0 {
		t.Error("a test signed somebody in")
	}
	// A test alone offers nothing yet.
	co.client(t).post("/api/v1/auth/saml/start", object{}).want(t, http.StatusConflict, "saml_off")
	if f := co.features(t); slices.Contains(f, any("saml")) {
		t.Errorf("features = %v before it is turned on", f)
	}
	co.rafi.switchSAML(true, false).want(t, http.StatusOK, "")
	if f := co.features(t); !slices.Contains(f, any("saml")) || slices.Contains(f, any("saml_required")) {
		t.Errorf("features = %v", f)
	}

	// Another identity provider has to pass a test of its own. Until then, people use this one.
	old, next := co.idp, samltest.NewOtherKey("https://new.acme.com/metadata")
	co.rafi.invite("dina@company.com", "member")
	if to := co.sso(t, co.client(t), "u-dina", "dina@company.com"); to.path != "/" {
		t.Fatalf("Dina ends up at %+v", to)
	}
	if now := co.rafi.saveSAML(object{"metadata_xml": next.Metadata()}).want(t, http.StatusOK, "").body; now["tested"] != false || now["enabled"] != true {
		t.Errorf("after a change: %v", now)
	}
	if to := co.sso(t, co.client(t), "u-dina", "dina@company.com"); to.path != "/acme/work" {
		t.Errorf("Dina ends up at %+v before the test", to)
	}
	co.rafi.switchSAML(true, true).want(t, http.StatusConflict, "saml_test_required")
	co.idp = next
	co.test(t, func(a *samltest.Answer) {})
	co.idp = old
	if to := co.sso(t, co.client(t), "u-dina", "dina@company.com"); to != refusedWith("refused", "") {
		t.Errorf("the former identity provider leads to %+v", to)
	}
	if n := co.count(t, "SELECT count(*) FROM saml_connections"); n != 1 {
		t.Errorf("%d connections are left", n)
	}
	// A session gets longer or shorter without a test.
	if now := co.rafi.saveSAML(object{"metadata_xml": next.Metadata(), "session_hours": 1}).want(t, http.StatusOK, "").body; now["tested"] != true {
		t.Errorf("after a change of the hours: %v", now)
	}
}

func TestSAMLNeedsHTTPS(t *testing.T) {
	t.Parallel()
	i, rafi := startWithWorkspace(t)
	rafi.saveLicense(makeKey(t, "Acme", inDays(400))).want(t, http.StatusOK, "")
	if now := rafi.saveSAML(object{"metadata_xml": samltest.New(idpName).Metadata()}).want(t, http.StatusOK, "").body; now["https"] != false {
		t.Errorf("settings = %v", now)
	}
	rafi.post(samlPath+"/test", object{"version": 1, "target": samlTarget}).want(t, http.StatusConflict, "saml_needs_https")
	i.exec(t, "UPDATE saml_connections SET tested_at = now(), test_passed = true")
	i.exec(t, "UPDATE saml_settings SET live_id = saved_id")
	rafi.switchSAML(true, false).want(t, http.StatusConflict, "saml_needs_https")
	// The address of the installation has changed from https to http.
	i.exec(t, "UPDATE saml_settings SET enabled = true")
	i.client(t).post("/api/v1/auth/saml/start", object{}).want(t, http.StatusConflict, "saml_off")
	if f := i.features(t); slices.Contains(f, any("saml")) {
		t.Errorf("features = %v without https", f)
	}
}

// E15-REQ-03, E15-REQ-04
func TestSSOWithAnInvite(t *testing.T) {
	t.Parallel()
	co := startWithSAML(t)
	co.rafi.invite("dina@company.com", "admin")
	dina := co.client(t)
	if to := co.sso(t, dina, "u-dina", "Dina@Company.com"); to != (place{path: "/"}) {
		t.Fatalf("Dina ends up at %+v", to)
	}
	me := dina.get("/api/v1/me").want(t, http.StatusOK, "").body
	if me["email"] != "dina@company.com" || me["name"] != "Dina Sari" || me["has_password"] != false || me["is_instance_admin"] != false {
		t.Errorf("Dina is %v", me)
	}
	if role := co.roleOf(t, "dina@company.com"); role != "admin" {
		t.Errorf("Dina is %s", role)
	}
	co.wantEvent(t, "member.joined", me["id"])
	if s := dina.get("/api/v1/me/sessions").items(t); len(s) != 1 || s[0]["provider"] != "saml" {
		t.Errorf("sessions = %v", s)
	}
	if s := co.rafi.get("/api/v1/me/sessions").items(t); s[0]["provider"] != "" {
		t.Errorf("Rafi's session = %v", s)
	}
	if now := co.rafi.saml(); now["people"] != 1.0 {
		t.Errorf("people = %v", now["people"])
	}

	// The ID counts from now on, whatever address comes with it.
	again := co.client(t)
	if to := co.sso(t, again, "u-dina", "dina.sari@company.com"); to != (place{path: "/acme/work"}) {
		t.Errorf("Dina ends up at %+v", to)
	}
	if now := again.get("/api/v1/me").want(t, http.StatusOK, "").body; now["id"] != me["id"] || now["email"] != "dina@company.com" {
		t.Errorf("with another address, Dina is %v", now)
	}
	// Somebody else who got the address gets nothing: Dina's account has no password to prove it.
	if to := co.sso(t, co.client(t), "u-other", "dina@company.com"); to != refusedWith("taken", "dina@company.com") {
		t.Errorf("another person ends up at %+v", to)
	}
	// An account without a password cannot be opened with an empty one.
	for _, guess := range []string{"", password} {
		login(co.client(t), "dina@company.com", guess).want(t, http.StatusUnauthorized, "invalid_credentials")
	}
	dina.changePassword("", newPassword).want(t, http.StatusForbidden, "wrong_password")

	// Whoever is not invited stays out, also with an invite that has expired or a link for anyone.
	co.rafi.invite("late@company.com", "member")
	co.exec(t, "UPDATE invites SET expires_at = now() WHERE email = 'late@company.com'")
	co.rafi.joinToken()
	for _, email := range []string{"late@company.com", "nobody@company.com"} {
		if to := co.sso(t, co.client(t), "u-"+email, email); to != refusedWith("no_invite", email) {
			t.Errorf("%s ends up at %+v", email, to)
		}
	}
	if to := co.sso(t, co.client(t), "u-nameless", ""); to != refusedWith("no_email", "") {
		t.Errorf("without an address: %+v", to)
	}
	if n := co.count(t, "SELECT count(*) FROM users"); n != 2 {
		t.Errorf("%d accounts, want 2", n)
	}
}

// E15-REQ-03: "deactivated" is decided at the identity provider, which then says no.
func TestDeactivatedAtTheIdentityProvider(t *testing.T) {
	t.Parallel()
	co := startWithSAML(t)
	co.rafi.invite("dina@company.com", "member")
	co.sso(t, co.client(t), "u-dina", "dina@company.com")
	dina := co.client(t)
	request := dina.startSAML(t)
	if to := dina.bring(request, samltest.Denied()); to != refusedWith("denied", "") {
		t.Errorf("Dina ends up at %+v", to)
	}
	dina.wantSignedIn(false)
}

// E15-REQ-04
func TestSSOWithAnExistingAccount(t *testing.T) {
	t.Parallel()
	co := startWithSAML(t)
	co.addMember(t, co.rafi, "maya@company.com", "member")
	connect := func(c *client, password string) response {
		return c.post("/api/v1/auth/saml/connect", object{"password": password})
	}
	// Whoever controls the identity provider can claim any address, such as that of the admin.
	for _, email := range []string{"rafi@company.com", "maya@company.com"} {
		thief := co.client(t)
		if to := co.sso(t, thief, "u-thief", email); to != (place{path: "/sign-in/sso/connect", email: email}) {
			t.Fatalf("%s: %+v", email, to)
		}
		thief.wantSignedIn(false)
		connect(thief, "a wrong guess").want(t, http.StatusForbidden, "wrong_password")
		thief.wantSignedIn(false)
	}
	if n := co.count(t, "SELECT count(*) FROM external_identities"); n != 0 {
		t.Fatal("an identity was connected without the password")
	}

	maya := co.client(t)
	co.sso(t, maya, "u-maya", "maya@company.com")
	connect(co.client(t), password).want(t, http.StatusGone, "connect_expired") // another browser
	if r := connect(maya, password).want(t, http.StatusOK, ""); r.body["target"] != "/acme/work" {
		t.Errorf("connected: %v", r.body)
	}
	if me := maya.get("/api/v1/me").want(t, http.StatusOK, "").body; me["email"] != "maya@company.com" || me["has_password"] != true {
		t.Errorf("Maya is %v", me)
	}
	connect(maya, password).want(t, http.StatusGone, "connect_expired")
	again := co.client(t)
	if to := co.sso(t, again, "u-maya", "maya@company.com"); to != (place{path: "/acme/work"}) {
		t.Errorf("the second time, Maya ends up at %+v", to)
	}

	// Guesses count like those on the sign-in page.
	guesser := co.client(t)
	co.sso(t, guesser, "u-thief", "rafi@company.com")
	for range 9 {
		connect(guesser, "a wrong guess").want(t, http.StatusForbidden, "wrong_password")
	}
	connect(guesser, password).want(t, http.StatusTooManyRequests, "too_many_attempts")

	late := co.client(t)
	co.sso(t, late, "u-late", "maya@company.com")
	co.exec(t, "UPDATE pending_identities SET expires_at = now()")
	connect(late, password).want(t, http.StatusGone, "connect_expired")
}

// E15-REQ-05: these need a server. The forged answers themselves are in ee/saml/answer_test.go.
func TestSSOAnswersCountOnce(t *testing.T) {
	t.Parallel()
	co := startWithSAML(t)
	co.rafi.invite("dina@company.com", "member")
	co.sso(t, co.client(t), "u-dina", "dina@company.com")
	valid := func(r samltest.Request) string {
		return samltest.Response(co.idp.Sign(co.idp.Answer(r, "u-dina", "dina@company.com", "Dina Sari")))
	}
	for name, attack := range map[string]func(t *testing.T, c *client) place{
		"used twice": func(t *testing.T, c *client) place {
			request := c.startSAML(t)
			answer := valid(request)
			if to := c.bring(request, answer); to.path != "/acme/work" {
				t.Fatalf("the first time: %+v", to)
			}
			c.post("/api/v1/auth/logout", nil).want(t, http.StatusNoContent, "")
			return c.bring(request, answer)
		},
		"same assertion for a second request": func(t *testing.T, c *client) place {
			request := c.startSAML(t)
			answer := valid(request)
			c.bring(request, answer)
			c.post("/api/v1/auth/logout", nil).want(t, http.StatusNoContent, "")
			second := c.startSAML(t)
			second.ID = request.ID
			return c.bring(second, answer)
		},
		"unknown request": func(t *testing.T, c *client) place {
			request := c.startSAML(t)
			request.ID, request.RelayState = "id-unknown", "id-unknown"
			return c.bring(request, valid(request))
		},
		"nobody asked": func(_ *testing.T, c *client) place {
			base := co.app.cfg.BaseURL.String()
			return c.bring(samltest.Request{}, valid(samltest.Request{Issuer: base + "/saml", ACS: base + "/api/v1/auth/saml/acs"}))
		},
		"asked by another browser": func(t *testing.T, c *client) place {
			request := co.client(t).startSAML(t)
			c.startSAML(t) // it has a cookie of its own
			return c.bring(request, valid(request))
		},
		"asked too long ago": func(t *testing.T, c *client) place {
			request := c.startSAML(t)
			co.exec(t, "UPDATE saml_requests SET expires_at = now() WHERE id = '"+request.ID+"'")
			return c.bring(request, valid(request))
		},
		"another signer": func(t *testing.T, c *client) place {
			request := c.startSAML(t)
			evil := samltest.NewOtherKey(idpName)
			return c.bring(request, samltest.Response(evil.Sign(evil.Answer(request, "u-dina", "dina@company.com", "Dina Sari"))))
		},
	} {
		t.Run(name, func(t *testing.T) {
			c := co.client(t)
			if to := attack(t, c); to.path != "/sign-in/sso/refused" {
				t.Errorf("accepted, and leads to %+v", to)
			}
			c.wantSignedIn(false)
		})
	}
	// Even with a request that is made up in the database, an assertion works once.
	c := co.client(t)
	request := c.startSAML(t)
	answer := valid(request)
	c.bring(request, answer)
	co.exec(t, `INSERT INTO saml_requests (id, browser_hash, connection_id, target, expires_at)
		SELECT $1, sha256($2::bytea), live_id, '/', now() + interval '1 minute' FROM saml_settings`, request.ID, []byte(c.cookie("__Host-pacetion_saml")))
	if to := c.bring(request, answer); to != refusedWith("refused", "") {
		t.Errorf("the same assertion again leads to %+v", to)
	}
	// Only this address takes posts from other sites.
	c.do(http.MethodPost, "/api/v1/auth/saml/start", object{}, "Origin", "https://idp.acme.com").want(t, http.StatusForbidden, "cross_origin_request")
}

func (c *client) cookie(name string) string {
	c.t.Helper()
	address, err := url.Parse(c.url)
	if err != nil {
		c.t.Fatal(err)
	}
	for _, cookie := range c.http.Jar.Cookies(address) {
		if cookie.Name == name {
			return cookie.Value
		}
	}
	c.t.Fatalf("no cookie %s", name)
	return ""
}

// E15-REQ-06
func TestSSOSessionsEnd(t *testing.T) {
	t.Parallel()
	co := startWithSAML(t)
	co.rafi.saveSAML(object{"metadata_xml": co.idp.Metadata(), "session_hours": 24}).want(t, http.StatusUnprocessableEntity, "validation_failed")
	co.rafi.invite("dina@company.com", "member")
	co.sso(t, co.client(t), "u-dina", "dina@company.com")
	for _, hours := range []int{1, 4, 8, 12} {
		co.rafi.saveSAML(object{"metadata_xml": co.idp.Metadata(), "session_hours": hours}).want(t, http.StatusOK, "")
		co.exec(t, "DELETE FROM sessions WHERE provider = 'saml'")
		dina := co.client(t)
		co.sso(t, dina, "u-dina", "dina@company.com")
		if n := co.count(t, "SELECT extract(epoch FROM expires_at - created_at)::int FROM sessions WHERE provider = 'saml'"); n != hours*3600 {
			t.Errorf("a session of %d hours lasts %d s", hours, n)
		}
		// Using it does not make it longer.
		co.exec(t, "UPDATE sessions SET last_used_at = now() - interval '10 minutes', expires_at = now() + interval '1 second' WHERE provider = 'saml'")
		dina.wantSignedIn(true)
		time.Sleep(1100 * time.Millisecond)
		dina.wantSignedIn(false)
	}
	co.rafi.wantSignedIn(true)
	if n := co.count(t, "SELECT count(*) FROM sessions WHERE provider = '' AND expires_at < now() + interval '23 hours'"); n != 0 {
		t.Error("a session with a password got shorter")
	}
}

// E15-REQ-07, E15-REQ-08
func TestRequireSSO(t *testing.T) {
	t.Parallel()
	co := startWithSAML(t, withSMTP)
	maya := co.addMember(t, co.rafi, "maya@company.com", "member")
	priya := co.addMember(t, co.rafi, "priya@company.com", "admin")
	olga := co.addMember(t, co.rafi, "olga@company.com", "owner")
	co.rafi.invite("dina@company.com", "member")
	dina := co.client(t)
	co.sso(t, dina, "u-dina", "dina@company.com")
	pending := co.rafi.invite("new@company.com", "member")
	co.forgot(t, "maya@company.com").want(t, http.StatusNoContent, "")
	co.exec(t, "UPDATE password_resets SET closed_at = now()")
	co.exec(t, "DELETE FROM river_job")

	co.rafi.switchSAML(false, true).want(t, http.StatusUnprocessableEntity, "validation_failed")
	if now := co.rafi.switchSAML(true, true).want(t, http.StatusOK, "").body; now["required"] != true {
		t.Errorf("settings = %v", now)
	}
	if f := co.features(t); !slices.Contains(f, any("saml_required")) {
		t.Errorf("features = %v", f)
	}
	for c, signedIn := range map[*client]bool{maya: false, priya: false, olga: true, dina: true, co.rafi: true} {
		c.wantSignedIn(signedIn)
	}
	for email, allowed := range map[string]bool{"maya@company.com": false, "priya@company.com": false, "olga@company.com": true, "rafi@company.com": true} {
		r := login(co.client(t), email, password)
		if allowed {
			r.want(t, http.StatusOK, "")
		} else if detail := r.want(t, http.StatusForbidden, "sso_required").body["detail"].(string); !strings.Contains(detail, "Continue with SSO") {
			t.Errorf("the explanation is %q", detail)
		}
		// Only the right password tells that the account exists.
		login(co.client(t), email, "wrong").want(t, http.StatusUnauthorized, "invalid_credentials")
	}
	for range 12 { // a right password is no failed attempt
		login(co.client(t), "priya@company.com", password).want(t, http.StatusForbidden, "sso_required")
	}
	co.client(t).post("/api/v1/auth/register", registerBody(tokenOf(t, pending["url"]), "new@company.com")).want(t, http.StatusForbidden, "sso_required")

	// Reset links: the answer tells nothing, and the email leads to SSO.
	for _, email := range []string{"maya@company.com", "olga@company.com"} {
		co.forgot(t, email).want(t, http.StatusNoContent, "")
	}
	mailer := &fakeMailer{}
	co.work(t, mailer, "identity.reset_email")
	if len(mailer.sent) != 2 {
		t.Fatalf("sent %d emails", len(mailer.sent))
	}
	for _, sent := range mailer.sent {
		if hasLink := strings.Contains(sent.Text, "/reset-password/"); hasLink != (sent.To == "olga@company.com") || !hasLink && !strings.Contains(sent.Text, "SSO") {
			t.Errorf("sent %+v", sent)
		}
	}

	// Maya connects her account with her password, which is only good for that.
	co.sso(t, maya, "u-maya", "maya@company.com")
	maya.post("/api/v1/auth/saml/connect", object{"password": password}).want(t, http.StatusOK, "")
	maya.wantSignedIn(true)

	// An owner who becomes a member is signed out within the hour.
	co.rafi.setRole(co.rafi.member("olga@company.com"), "member").want(t, http.StatusNoContent, "")
	co.exec(t, "DELETE FROM river_job")
	co.work(t, nil, "identity.cleanup")
	olga.wantSignedIn(false)
	maya.wantSignedIn(true)
	co.rafi.wantSignedIn(true)

	co.rafi.switchSAML(false, false).want(t, http.StatusOK, "")
	login(co.client(t), "priya@company.com", password).want(t, http.StatusOK, "")
	co.client(t).post("/api/v1/auth/saml/start", object{}).want(t, http.StatusConflict, "saml_off")
	events := co.samlEvents(t)
	if last := events[len(events)-1]; last["enabled"]["new"] != false || last["required"]["old"] != true {
		t.Errorf("the last event is %v", last)
	}
}

// E15-REQ-07: a link that was sent before counts no more, but one from the command on the server
// still does. It helps to connect an account that has no password yet.
func TestResetLinksWhileSSOIsRequired(t *testing.T) {
	t.Parallel()
	co := startWithSAML(t, withSMTP)
	co.addMember(t, co.rafi, "maya@company.com", "member")
	co.forgot(t, "maya@company.com").want(t, http.StatusNoContent, "")
	mailer := &fakeMailer{}
	co.work(t, mailer, "identity.reset_email")
	_, link, _ := strings.Cut(mailer.sent[0].Text, "/reset-password/")
	sent, _, _ := strings.Cut(link, "\n")
	co.checkReset(t, sent).want(t, http.StatusNoContent, "")
	co.rafi.switchSAML(true, true).want(t, http.StatusOK, "")
	co.checkReset(t, sent).want(t, http.StatusForbidden, "sso_required")
	co.reset(t, sent, newPassword).want(t, http.StatusForbidden, "sso_required")

	if r := co.reset(t, co.resetToken(t, "maya@company.com"), newPassword).want(t, http.StatusOK, ""); r.body["sso_required"] != true {
		t.Errorf("reset: %v", r.body)
	}
	login(co.client(t), "maya@company.com", newPassword).want(t, http.StatusForbidden, "sso_required")
}

// E15-REQ-07: everyone can create a workspace, but owning it is no way around the rule.
func TestNewWorkspacesDoNotExemptFromSSO(t *testing.T) {
	t.Parallel()
	co := startWithSAML(t, withSMTP)
	co.addMember(t, co.rafi, "maya@company.com", "member")
	olga := co.addMember(t, co.rafi, "olga@company.com", "owner")
	co.rafi.switchSAML(true, true).want(t, http.StatusOK, "")

	maya := co.client(t)
	co.sso(t, maya, "u-maya", "maya@company.com")
	maya.post("/api/v1/auth/saml/connect", object{"password": password}).want(t, http.StatusOK, "")
	maya.post("/api/v1/workspaces", object{"name": "Mine", "slug": "mine"}).want(t, http.StatusCreated, "")
	login(co.client(t), "maya@company.com", password).want(t, http.StatusForbidden, "sso_required")
	co.reset(t, co.resetToken(t, "maya@company.com"), newPassword).want(t, http.StatusOK, "")
	login(co.client(t), "maya@company.com", newPassword).want(t, http.StatusForbidden, "sso_required")
	co.forgot(t, "maya@company.com").want(t, http.StatusNoContent, "")
	mailer := &fakeMailer{}
	co.work(t, mailer, "identity.reset_email")
	if len(mailer.sent) != 1 || strings.Contains(mailer.sent[0].Text, "/reset-password/") {
		t.Errorf("sent %+v", mailer.sent)
	}

	// A session that is there anyway ends with the next cleanup.
	co.exec(t, `INSERT INTO sessions (id, user_id, token_hash, expires_at)
		SELECT gen_random_uuid(), id, 'old', now() + interval '1 day' FROM users WHERE email = 'maya@company.com'`)
	// Setting the rule again keeps its time, so that Maya's workspace does not become an old one.
	if err := co.app.db.InGlobal(t.Context(), func(tx pgx.Tx) error { return co.app.passwordRule().Set(t.Context(), tx, true) }); err != nil {
		t.Fatal(err)
	}
	if n := co.count(t, "SELECT count(*) FROM sessions WHERE token_hash = 'old'"); n != 0 {
		t.Error("setting the rule again made an exemption")
	}
	co.exec(t, `INSERT INTO sessions (id, user_id, token_hash, expires_at)
		SELECT gen_random_uuid(), id, 'old', now() + interval '1 day' FROM users WHERE email = 'maya@company.com'`)
	co.exec(t, "DELETE FROM river_job")
	co.work(t, nil, "identity.cleanup")
	if n := co.count(t, "SELECT count(*) FROM sessions WHERE token_hash = 'old'"); n != 0 {
		t.Error("the cleanup kept the session")
	}
	olga.wantSignedIn(true)
	login(co.client(t), "olga@company.com", password).want(t, http.StatusOK, "")
}

// The cleanup waits for a change of the rule before it locks a session. Otherwise each could hold
// what the other one needs.
func TestCleanupLocksTheRuleFirst(t *testing.T) {
	t.Parallel()
	co := startWithSAML(t)
	co.exec(t, `INSERT INTO sessions (id, user_id, token_hash, expires_at) SELECT gen_random_uuid(), id, 'expired', now() FROM users`)
	co.exec(t, "DELETE FROM river_job")
	tx, err := co.owner.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(context.Background())
	if _, err := tx.Exec(t.Context(), "SELECT pg_advisory_xact_lock(hashtext('pacetion.sign_in_rule'))"); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		co.work(t, nil, "identity.cleanup")
	}()
	const waiting = "SELECT count(*) FROM pg_locks l JOIN pg_database d ON d.oid = l.database WHERE d.datname = current_database() AND l.locktype = 'advisory' AND NOT l.granted"
	for deadline := time.Now().Add(time.Minute); co.count(t, waiting) == 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the cleanup does not wait for the rule")
		}
	}
	if _, err := tx.Exec(t.Context(), "SELECT FROM sessions WHERE token_hash = 'expired' FOR UPDATE NOWAIT"); err != nil {
		t.Errorf("the cleanup holds a session while it waits: %v", err)
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	<-done
	if n := co.count(t, "SELECT count(*) FROM sessions WHERE token_hash = 'expired'"); n != 0 {
		t.Error("the expired session is still there")
	}
}

// use saves the settings, and passes the test with them.
func (co company) use(t *testing.T, change object) {
	t.Helper()
	co.rafi.saveSAML(change).want(t, http.StatusOK, "")
	if r := co.test(t, func(a *samltest.Answer) {
		a.Attributes = append(a.Attributes, samltest.Attribute{Name: "employee", Value: "0"})
	}); r["tested"] != true {
		t.Fatalf("the test did not pass: %v", r["test"])
	}
}

// The same ID can belong to different people in two attributes.
func TestSSOAfterAnotherIDAttribute(t *testing.T) {
	t.Parallel()
	co := startWithSAML(t)
	byName, byNumber := object{"metadata_xml": co.idp.Metadata()}, object{"metadata_xml": co.idp.Metadata(), "id_attribute": "employee"}
	arrive := func(nameID, employee, email string) (place, any) {
		c := co.client(t)
		request := c.startSAML(t)
		answer := co.idp.Answer(request, nameID, email, "")
		answer.Attributes = append(answer.Attributes, samltest.Attribute{Name: "employee", Value: employee})
		to := c.bring(request, samltest.Response(co.idp.Sign(answer)))
		return to, c.get("/api/v1/me").body["email"]
	}
	want := func(when string, to place, email any, path, wantEmail string) {
		t.Helper()
		if to.path != path || wantEmail != "" && email != wantEmail || wantEmail == "" && email != nil {
			t.Errorf("%s: %+v as %v", when, to, email)
		}
	}
	for _, email := range []string{"dina@company.com", "budi@company.com"} {
		co.rafi.invite(email, "member")
	}
	to, email := arrive("7", "8", "dina@company.com")
	want("Dina's first time", to, email, "/", "dina@company.com")

	// Budi's number is the name ID of Dina.
	co.use(t, byNumber)
	to, email = arrive("9", "7", "budi@company.com")
	want("Budi's first time", to, email, "/", "budi@company.com")
	to, email = arrive("7", "8", "dina@company.com")
	want("Dina with her number", to, email, "/sign-in/sso/refused", "")

	// And back: whoever has the name ID 7 is Dina, and never Budi.
	co.use(t, byName)
	to, email = arrive("7", "8", "dina@company.com")
	want("Dina again", to, email, "/acme/work", "dina@company.com")
	to, email = arrive("9", "7", "budi@company.com")
	want("Budi with his name ID", to, email, "/sign-in/sso/refused", "")

	// Whoever is connected in both ways is one person.
	co.reset(t, co.resetToken(t, "dina@company.com"), newPassword).want(t, http.StatusOK, "")
	co.use(t, byNumber)
	dina := co.client(t)
	request := dina.startSAML(t)
	answer := co.idp.Answer(request, "7", "dina@company.com", "")
	answer.Attributes = append(answer.Attributes, samltest.Attribute{Name: "employee", Value: "8"})
	dina.bring(request, samltest.Response(co.idp.Sign(answer)))
	dina.post("/api/v1/auth/saml/connect", object{"password": newPassword}).want(t, http.StatusOK, "")
	if now := co.rafi.saml(); now["people"] != 2.0 {
		t.Errorf("people = %v, want 2", now["people"])
	}
}

// Somebody who joined with SSO has no password to connect the account to another identity provider
// with. A reset link gives them one, which is good for nothing else.
func TestAnotherIdentityProviderForAccountsWithoutPassword(t *testing.T) {
	t.Parallel()
	co := startWithSAML(t, withSMTP)
	co.rafi.invite("dina@company.com", "member")
	co.sso(t, co.client(t), "u-dina", "dina@company.com")
	co.rafi.switchSAML(true, true).want(t, http.StatusOK, "")
	co.idp = samltest.NewOtherKey("https://new.acme.com/metadata")
	co.connect(t)
	dina := co.client(t)
	if to := co.sso(t, dina, "u-dina", "dina@company.com"); to != refusedWith("taken", "dina@company.com") {
		t.Fatalf("Dina ends up at %+v", to)
	}

	co.forgot(t, "dina@company.com").want(t, http.StatusNoContent, "")
	mailer := &fakeMailer{}
	co.work(t, mailer, "identity.reset_email")
	if len(mailer.sent) != 1 {
		t.Fatalf("sent %+v", mailer.sent)
	}
	_, link, found := strings.Cut(mailer.sent[0].Text, "/reset-password/")
	if !found {
		t.Fatalf("the email has no link: %s", mailer.sent[0].Text)
	}
	token, _, _ := strings.Cut(link, "\n")
	co.checkReset(t, token).want(t, http.StatusNoContent, "")
	if r := co.reset(t, token, newPassword).want(t, http.StatusOK, ""); r.body["sso_required"] != true || r.header.Get("Set-Cookie") != "" {
		t.Errorf("reset: %v, %v", r.body, r.header)
	}
	login(co.client(t), "dina@company.com", newPassword).want(t, http.StatusForbidden, "sso_required")
	if n := co.count(t, "SELECT count(*) FROM sessions s JOIN users u ON u.id = s.user_id WHERE u.email = 'dina@company.com'"); n != 0 {
		t.Errorf("%d sessions", n)
	}

	if to := co.sso(t, dina, "u-dina", "dina@company.com"); to != (place{path: "/sign-in/sso/connect", email: "dina@company.com"}) {
		t.Fatalf("Dina ends up at %+v", to)
	}
	dina.post("/api/v1/auth/saml/connect", object{"password": newPassword}).want(t, http.StatusOK, "")
	dina.wantSignedIn(true)
}

// E15-REQ-07: nobody slips in with a password while the rule is being turned on.
func TestSignInWhileSSOBecomesRequired(t *testing.T) {
	t.Parallel()
	co := startWithSAML(t)
	co.addMember(t, co.rafi, "maya@company.com", "member")
	version := co.rafi.saml()["version"]
	signIn := func() response { return login(co.client(t), "maya@company.com", password) }
	got := parallel(signIn, signIn, func() response {
		return co.rafi.put(samlPath+"/switches", object{"version": version, "enabled": true, "required": true})
	}, signIn, signIn)
	if got[http.StatusOK]+got[http.StatusForbidden] != 5 {
		t.Errorf("answers: %v", got)
	}
	if n := co.count(t, "SELECT count(*) FROM sessions s JOIN users u ON u.id = s.user_id WHERE u.email = 'maya@company.com'"); n != 0 {
		t.Errorf("%d sessions with a password are left", n)
	}
}

// E15-REQ-09
func TestSSOAfterTheLicense(t *testing.T) {
	t.Parallel()
	for name, end := range map[string]func(t *testing.T, co company){
		"ended": func(t *testing.T, co company) { co.pass(t, 402) },
		"key is unusable": func(t *testing.T, co company) {
			co.exec(t, "UPDATE instance_license SET key = 'x'")
			co.app.paid.Forget()
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			co := startWithSAML(t)
			co.rafi.invite("dina@company.com", "member")
			co.rafi.switchSAML(true, true).want(t, http.StatusOK, "")
			end(t, co)

			if to := co.sso(t, co.client(t), "u-dina", "dina@company.com"); to.path != "/" {
				t.Errorf("Dina ends up at %+v", to)
			}
			if now := co.rafi.saml(); now["license"] != "ended" || now["enabled"] != true {
				t.Errorf("settings = %v", now)
			}
			co.rafi.saveSAML(object{"metadata_xml": co.idp.Metadata(), "session_hours": 1}).want(t, http.StatusForbidden, "license_expired")
			co.rafi.post(samlPath+"/test", object{"version": 1, "target": samlTarget}).want(t, http.StatusForbidden, "license_expired")
			co.rafi.switchSAML(true, false).want(t, http.StatusOK, "")
			co.rafi.switchSAML(true, true).want(t, http.StatusForbidden, "license_expired")
			co.rafi.switchSAML(false, false).want(t, http.StatusOK, "")
			co.rafi.switchSAML(true, false).want(t, http.StatusForbidden, "license_expired")
		})
	}
}

// E15-REQ-10
func TestSAMLWithoutALicense(t *testing.T) {
	t.Parallel()
	i, rafi := startWithWorkspace(t, withHTTPS)
	for _, r := range []response{
		rafi.get(samlPath), rafi.put(samlPath, object{"version": 0, "session_hours": 1}),
		rafi.post(samlPath+"/test", object{"version": 0, "target": "/"}), rafi.put(samlPath+"/switches", object{"version": 0, "enabled": true, "required": false}),
	} {
		if detail := r.want(t, http.StatusForbidden, "license_required").body["detail"].(string); !strings.Contains(detail, "no license") {
			t.Errorf("the explanation is %q", detail)
		}
	}
	if f := i.features(t); slices.Contains(f, any("saml")) {
		t.Errorf("features = %v", f)
	}
	rafi.post("/api/v1/auth/saml/start", object{}).want(t, http.StatusConflict, "saml_off")
}

func TestSAMLUpkeep(t *testing.T) {
	t.Parallel()
	co := startWithSAML(t)
	co.rafi.startSAML(t)
	co.exec(t, "UPDATE saml_requests SET expires_at = now()")
	co.exec(t, "INSERT INTO saml_used_assertions (hash, expires_at) VALUES ('old', now()), ('new', now() + interval '1 hour')")
	co.work(t, nil, "saml.upkeep")
	if n := co.count(t, "SELECT (SELECT count(*) FROM saml_requests) + (SELECT count(*) FROM saml_used_assertions WHERE hash = 'old')"); n != 0 {
		t.Errorf("%d expired rows are left", n)
	}
	if n := co.count(t, "SELECT count(*) FROM saml_used_assertions WHERE hash = 'new'"); n != 1 {
		t.Error("an assertion that still counts was forgotten")
	}
}
