//go:build ee && devkeys

package main

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/go-chi/chi/v5"

	"github.com/Moccilabs/pacetion/internal/entitlement"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
)

const (
	licensePath = "/api/v1/instance/license"
	probe       = acme + "/paid-feature-probe" // stands for the settings of a paid feature
)

// makeKey runs the command of the product owner, with the key that only test builds accept.
func makeKey(t *testing.T, holder string, until time.Time) string {
	t.Helper()
	return createLicense(t, "-holder", holder, "-until", until.UTC().Format(time.DateOnly))
}

// makeKeyWith returns a key with only some of the paid features.
func makeKeyWith(t *testing.T, features string, until time.Time) string {
	t.Helper()
	return createLicense(t, "-holder", "Acme", "-features", features, "-until", until.UTC().Format(time.DateOnly))
}

func createLicense(t *testing.T, args ...string) string {
	t.Helper()
	private, err := os.ReadFile("../../ee/license/testdata/test-private-key.pem")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "private.pem")
	if err := os.WriteFile(path, private, 0o600); err != nil {
		t.Fatal(err)
	}
	var key bytes.Buffer
	if err := run(t.Context(), append([]string{"license", "create", "-private-key", path}, args...), &key, io.Discard); err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(key.String())
}

func inDays(n int) time.Time { return time.Now().AddDate(0, 0, n) }

func (c *client) license() map[string]any {
	c.t.Helper()
	return c.get(licensePath).want(c.t, http.StatusOK, "").body
}

func (c *client) saveLicense(key string, more ...object) response {
	c.t.Helper()
	body := object{"key": key, "version": c.license()["version"]}
	for _, fields := range more {
		for name, value := range fields {
			body[name] = value
		}
	}
	return c.put(licensePath, body)
}

// pass lets time go by for the license. Every process then reads it again.
func (i *instance) pass(t *testing.T, days int) {
	t.Helper()
	i.exec(t, "UPDATE instance_clock SET latest_at = now() + make_interval(days => $1)", days)
	i.app.paid.Forget()
}

func wantFeatures(t *testing.T, license map[string]any, state string) {
	t.Helper()
	features := license["features"].([]any)
	if len(features) != 2 {
		t.Fatalf("features = %v", features)
	}
	for _, f := range features {
		if f.(map[string]any)["state"] != state {
			t.Errorf("features = %v, want all %s", features, state)
		}
	}
}

// E14-REQ-01, E14-REQ-03, E14-REQ-04, E14-REQ-06
func TestInstallALicense(t *testing.T) {
	t.Parallel()
	i, rafi := startWithWorkspace(t)
	none := rafi.license()
	if none["state"] != "none" || none["version"] != 0.0 || none["holder"] != nil || none["valid_until"] != nil {
		t.Errorf("without a license: %v", none)
	}
	wantFeatures(t, none, "none")
	for _, r := range []response{rafi.put(probe, nil), rafi.get(probe)} {
		if detail := r.want(t, http.StatusForbidden, "license_required").body["detail"].(string); !strings.Contains(detail, "no license") {
			t.Errorf("the explanation is %q", detail)
		}
	}

	saved := rafi.saveLicense("\n "+makeKey(t, "Acme Inc.", inDays(400))+"\n").want(t, http.StatusOK, "").body
	if saved["state"] != "active" || saved["version"] != 1.0 || saved["holder"] != "Acme Inc." || saved["ends_soon"] != false ||
		!strings.HasPrefix(saved["valid_until"].(string), inDays(400).UTC().Format(time.DateOnly)+"T23:59:59") {
		t.Errorf("saved %v", saved)
	}
	wantFeatures(t, saved, "active")
	rafi.put(probe, nil).want(t, http.StatusNoContent, "")
	rafi.get(probe).want(t, http.StatusNoContent, "")

	raw := rafi.get(licensePath).raw
	for _, word := range []string{"user", "seat", "member", "PACETION-1"} {
		if strings.Contains(raw, word) {
			t.Errorf("the license mentions %q: %s", word, raw)
		}
	}
	if n := i.count(t, "SELECT count(*) FROM instance_events WHERE type = 'instance.license_installed' AND actor_id = (SELECT id FROM users WHERE is_instance_admin)"); n != 1 {
		t.Errorf("%d records of the license, want 1", n)
	}
}

// E14-REQ-02: whatever is wrong with a key, the former one stays.
func TestRefusedLicenseKeys(t *testing.T) {
	t.Parallel()
	i, rafi := startWithWorkspace(t)
	good := makeKey(t, "Acme Inc.", inDays(400))
	rafi.saveLicense(good).want(t, http.StatusOK, "")
	stored := i.text(t, "SELECT key || version FROM instance_license")
	middle := len(good) / 2
	other := "A"
	if good[middle] == 'A' {
		other = "B"
	}
	changed := good[:middle] + other + good[middle+1:]
	for name, tc := range map[string]struct{ key, code string }{
		"one character": {changed, "license_key_signature"},
		"version":       {"PACETION-9" + good[len("PACETION-1"):], "license_key_version"},
		"text around":   {"Here is your key: " + good + " Thank you!", "license_key_unreadable"},
		"1 MB":          {strings.Repeat("x", 1<<20), "license_key_unreadable"},
		"nothing":       {"", "license_key_unreadable"},
	} {
		r := rafi.saveLicense(tc.key)
		if r.status != http.StatusUnprocessableEntity || r.body["detail"] == "" {
			t.Errorf("%s: %d %s", name, r.status, r.raw)
		}
		// A changed character in the payload may also hit the ID of the public key.
		if code := r.code(); code != tc.code && !(name == "one character" && code == "license_key_unknown_signer") {
			t.Errorf("%s: %s, want %s", name, code, tc.code)
		}
	}
	if now := i.text(t, "SELECT key || version FROM instance_license"); now != stored {
		t.Error("a refused key changed the stored one")
	}
	rafi.put(probe, nil).want(t, http.StatusNoContent, "")
}

// E14-REQ-02, INV-5
func TestReplaceALicense(t *testing.T) {
	t.Parallel()
	_, rafi := startWithWorkspace(t)
	long, short := makeKey(t, "Long", inDays(400)), makeKey(t, "Short", inDays(100))
	rafi.saveLicense(long).want(t, http.StatusOK, "")
	r := rafi.saveLicense(short).want(t, http.StatusConflict, "license_key_older")
	for _, day := range []time.Time{inDays(400), inDays(100)} {
		if !strings.Contains(r.body["detail"].(string), day.UTC().Format("2 Jan 2006")) {
			t.Errorf("the question does not mention %v: %v", day, r.body["detail"])
		}
	}
	if l := rafi.license(); l["holder"] != "Long" {
		t.Fatalf("the license is %v before anyone agreed", l)
	}
	rafi.saveLicense(short, object{"accept_older": true}).want(t, http.StatusOK, "")

	// Somebody else was faster.
	r = rafi.put(licensePath, object{"key": long, "version": 1, "accept_older": true}).want(t, http.StatusConflict, "version_conflict")
	if current := r.body["current"].(map[string]any); current["holder"] != "Short" || current["version"] != 2.0 {
		t.Errorf("current = %v", current)
	}
	// The same key again changes nothing.
	if l := rafi.saveLicense(short).want(t, http.StatusOK, "").body; l["version"] != 2.0 {
		t.Errorf("version = %v after the same key", l["version"])
	}
	if l := rafi.saveLicense(long).want(t, http.StatusOK, "").body; l["holder"] != "Long" {
		t.Errorf("a key that ends later was not taken: %v", l)
	}
}

// INV-5
func TestParallelLicenses(t *testing.T) {
	t.Parallel()
	i, rafi := startWithWorkspace(t)
	a, b := makeKey(t, "A", inDays(400)), makeKey(t, "B", inDays(401))
	save := func(key string) func() response {
		return func() response { return rafi.put(licensePath, object{"key": key, "version": 0}) }
	}
	if got := parallel(save(a), save(b), save(a), save(b)); got[http.StatusOK] < 1 || got[http.StatusOK]+got[http.StatusConflict] != 4 {
		t.Errorf("statuses = %v", got)
	}
	if n := i.count(t, "SELECT version FROM instance_license"); n != 1 {
		t.Errorf("version = %d after several first keys", n)
	}
}

// E14-REQ-01, INV-1: nobody else may know that there is such a page.
func TestLicenseIsForInstanceAdmins(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	key := makeKey(t, "Acme", inDays(400))
	// Priya is an admin of the workspace, but not of the installation.
	for _, c := range []*client{tm.priya, tm.maya, tm.ben} {
		want := c.get("/api/v1/instance/nothing").want(t, http.StatusNotFound, "not_found").body["detail"]
		for _, r := range []response{c.get(licensePath), c.put(licensePath, object{"key": key, "version": 0}), c.put(licensePath, object{"nonsense": 1})} {
			if r.want(t, http.StatusNotFound, "not_found").body["detail"] != want {
				t.Errorf("the answer differs from that for a path that does not exist: %s", r.raw)
			}
		}
	}
	tm.client(t).get(licensePath).want(t, http.StatusUnauthorized, "unauthenticated")
	if n := tm.count(t, "SELECT count(*) FROM instance_license"); n != 0 {
		t.Error("somebody else saved a license")
	}
	// Outside a workspace, a license opens nothing either.
	tm.rafi.saveLicense(key).want(t, http.StatusOK, "")
	tm.addUser(t, "eve@example.com").put(probe, nil).want(t, http.StatusNotFound, "not_found")
}

// E14-REQ-05, INV-4
func TestEndedLicense(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	tm.rafi.createItem("WEB", "Still here")
	tm.rafi.saveLicense(makeKey(t, "Acme", inDays(400))).want(t, http.StatusOK, "")
	tm.pass(t, 402)

	ended := tm.rafi.license()
	if ended["state"] != "ended" || ended["holder"] != "Acme" || ended["valid_until"] == nil || ended["days_left"] != 0.0 {
		t.Errorf("after the end: %v", ended)
	}
	wantFeatures(t, ended, "ended")
	if detail := tm.rafi.put(probe, nil).want(t, http.StatusForbidden, "license_expired").body["detail"].(string); !strings.Contains(detail, "locked") {
		t.Errorf("the explanation is %q", detail)
	}
	tm.rafi.get(probe).want(t, http.StatusNoContent, "") // what runs goes on

	files := unzip(t, tm.rafi.get(filePath(tm.export(t, "completed"))).want(t, http.StatusOK, "").raw)
	if items := rowsOf(t, files, "work_items"); len(items) != 1 || items[0]["title"] != "Still here" {
		t.Errorf("the export has %v", items)
	}
	tm.rafi.createItem("WEB", "Free features go on")

	// A key that is already over is no help, and the next one opens everything again.
	tm.rafi.saveLicense(makeKey(t, "Acme", inDays(200))).want(t, http.StatusUnprocessableEntity, "license_key_ended")
	tm.rafi.saveLicense(makeKey(t, "Acme", inDays(800))).want(t, http.StatusOK, "")
	tm.rafi.put(probe, nil).want(t, http.StatusNoContent, "")
}

// E14-REQ-01: the stored time decides when the clock of the server is behind it. TestLaterTimeCounts
// and TestTheClockRisesNoFasterThanTimePasses in ee/license have the rest.
func TestClockSetBack(t *testing.T) {
	t.Parallel()
	i, rafi := startWithWorkspace(t)
	rafi.saveLicense(makeKey(t, "Acme", inDays(10))).want(t, http.StatusOK, "")
	i.pass(t, 11) // and now the real clock is 11 days behind
	i.work(t, nil, "license.check")
	i.app.paid.Forget()
	if l := rafi.license(); l["state"] != "ended" {
		t.Errorf("with the clock set back, the license is %v", l["state"])
	}
	rafi.put(probe, nil).want(t, http.StatusForbidden, "license_expired")
}

// A new installation stores no time, or a restore would refuse to replace it, and a clock that is
// wrong during the first migration would count for good. The first license starts the clock.
func TestTheFirstLicenseStartsTheClock(t *testing.T) {
	t.Parallel()
	i, rafi := startWithWorkspace(t)
	i.work(t, nil, "license.check")
	if l := rafi.license(); l["state"] != "none" {
		t.Errorf("without a clock, the license is %v", l["state"])
	}
	if n := i.count(t, "SELECT count(*) FROM instance_clock"); n != 0 {
		t.Fatalf("a new installation has %d stored times", n)
	}
	rafi.saveLicense(makeKey(t, "Acme", inDays(400))).want(t, http.StatusOK, "")
	running := "SELECT count(*) FROM instance_clock WHERE latest_at BETWEEN now() - interval '1 minute' AND now()"
	if n := i.count(t, running); n != 1 {
		t.Error("the first license did not start the clock")
	}
	// The next one leaves it alone.
	i.pass(t, 5)
	rafi.saveLicense(makeKey(t, "Acme", inDays(500))).want(t, http.StatusOK, "")
	if n := i.count(t, running); n != 0 {
		t.Error("the second license set the clock back")
	}
}

func TestTheStoredClockRises(t *testing.T) {
	t.Parallel()
	i, _ := startWithWorkspace(t)
	ago := func() int { return i.count(t, "SELECT extract(epoch FROM now() - latest_at)::int FROM instance_clock") }

	// The server has just started, so it cannot tell that 5 hours are over.
	i.exec(t, "INSERT INTO instance_clock (latest_at) VALUES (now() - interval '5 hours')")
	i.work(t, nil, "license.check")
	if got := ago(); got < 4*3600 {
		t.Errorf("a process that just started raised the clock to %d s ago", got)
	}
	// In the future, the stored time stays.
	i.exec(t, "UPDATE instance_clock SET latest_at = now() + interval '5 hours'")
	i.exec(t, "DELETE FROM river_job")
	i.work(t, nil, "license.check")
	if got := ago(); got > -4*3600 {
		t.Errorf("the clock went back to %d s ago", got)
	}
	// The process now knows of a later time than the one that it finds, as if it had been running
	// for those hours: it may follow the clock of the database, but no further.
	i.exec(t, "UPDATE instance_clock SET latest_at = now() - interval '2 hours'")
	i.exec(t, "DELETE FROM river_job")
	i.work(t, nil, "license.check")
	if got := ago(); got < 0 || got > 60 {
		t.Errorf("the clock is %d s behind", got)
	}
	// Not again within the hour.
	i.exec(t, "UPDATE instance_clock SET latest_at = now() - interval '59 minutes'")
	i.exec(t, "DELETE FROM river_job")
	i.work(t, nil, "license.check")
	if got := ago(); got < 58*60 {
		t.Errorf("the clock was raised after less than an hour, to %d s ago", got)
	}
}

// E14-REQ-01: no instance needs a restart.
func TestEveryInstanceLearnsOfALicense(t *testing.T) {
	t.Parallel()
	i, rafi := startWithWorkspace(t)
	second, err := newApp(t.Context(), i.app.cfg, slog.New(slog.DiscardHandler), false)
	if err != nil {
		t.Fatal(err)
	}
	second.live.Start()
	server := httptest.NewServer(second.handler())
	t.Cleanup(server.Close)
	t.Cleanup(second.close)
	other := &client{t: t, url: server.URL, http: rafi.http} // cookies do not depend on the port
	wait := func(status int, code string) {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			r := other.put(probe, nil)
			if r.status == status && r.code() == code {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("the other instance still answers %d %s", r.status, r.code())
			}
		}
	}
	wait(http.StatusForbidden, "license_required")
	rafi.saveLicense(makeKey(t, "Acme", inDays(400))).want(t, http.StatusOK, "")
	wait(http.StatusNoContent, "")
}

// E14-REQ-04
func TestReminder(t *testing.T) {
	t.Parallel()
	i, rafi := startWithWorkspace(t)
	i.addMember(t, rafi, "maya@company.com", "admin") // of the workspace: gets no email
	i.addMember(t, rafi, "dina@company.com", "member")
	i.exec(t, "UPDATE users SET is_instance_admin = true WHERE email = 'dina@company.com'")
	check := func(m *fakeMailer) {
		t.Helper()
		i.exec(t, "DELETE FROM river_job")
		i.work(t, m, "license.check")
	}
	rafi.saveLicense(makeKey(t, "Acme Inc.", inDays(45))).want(t, http.StatusOK, "")
	m := &fakeMailer{}
	check(m)
	if n := i.count(t, "SELECT count(*) FROM river_job WHERE kind = 'license.reminder_email'"); n != 0 {
		t.Fatalf("%d reminders 45 days before the end", n)
	}

	i.pass(t, 16)
	if l := rafi.license(); l["ends_soon"] != true || l["state"] != "active" || l["days_left"].(float64) < 29 || l["days_left"].(float64) > 30 {
		t.Errorf("29 days before the end: %v", l)
	}
	check(nil) // without a mail server, nothing is sent and nothing is noted
	m.failures = 1
	check(m)
	i.work(t, m, "license.reminder_email")
	check(m)
	to := map[string]int{}
	for _, sent := range m.sent {
		to[sent.To]++
		if !strings.Contains(sent.Text, "Acme Inc.") || !strings.Contains(sent.Text, i.url) || !strings.Contains(sent.Subject, inDays(45).UTC().Format("2 Jan 2006")) {
			t.Errorf("sent %+v", sent)
		}
	}
	if len(to) != 2 || to["rafi@company.com"] != 1 || to["dina@company.com"] != 1 {
		t.Errorf("reminded %v, want both admins of the installation once", to)
	}

	// The next license has a reminder of its own, and an ended one has none.
	rafi.saveLicense(makeKey(t, "Acme Inc.", inDays(46))).want(t, http.StatusOK, "")
	if n := i.count(t, "SELECT count(*) FROM instance_license WHERE reminded_at IS NULL"); n != 1 {
		t.Error("the new license counts as reminded")
	}
	i.pass(t, 60)
	check(m)
	if len(m.sent) != 2 {
		t.Errorf("%d emails after the end", len(m.sent)-2)
	}
}

// E14-REQ-06: whoever adds an operation that needs a license adds it here, so that no free one
// ends up behind a license by accident. The probe is hidden, because it is only in test builds.
func TestOperationsThatNeedALicense(t *testing.T) {
	t.Parallel()
	want := map[string]entitlement.Feature{
		"get-saml": entitlement.SAML, "save-saml": entitlement.SAML, "test-saml": entitlement.SAML, "switch-saml": entitlement.SAML,
		"list-audit-log": entitlement.AuditLog, "list-audit-log-people": entitlement.AuditLog, "export-audit-log": entitlement.AuditLog,
	}
	i := start(t)
	all := httpapi.NewAPI(chi.NewRouter(), i.app.register).OpenAPI()
	for id, feature := range entitlement.PaidOperations(all) {
		if want[id] != feature {
			t.Errorf("%s needs a license for %s, but is not on the list", id, feature)
		}
		delete(want, id)
	}
	for id := range want {
		t.Errorf("%s is on the list, but needs no license", id)
	}

	// The check sees such an operation when there is one.
	withPaid := httpapi.NewAPI(chi.NewRouter(), func(api huma.API) {
		group := entitlement.New(nil).ToChange(api, entitlement.SAML)
		huma.Register(group, huma.Operation{OperationID: "change-saml", Method: http.MethodPut, Path: "/saml"},
			func(context.Context, *struct{}) (*struct{}, error) { return nil, nil })
	}).OpenAPI()
	if found := entitlement.PaidOperations(withPaid); len(found) != 1 || found["change-saml"] != entitlement.SAML {
		t.Errorf("found %v", found)
	}
	if withPaid.Paths["/api/v1/saml"].Put.Responses["403"] == nil {
		t.Error("its description does not mention the 403")
	}
}

func TestPaidOpenAPIFileIsCurrent(t *testing.T) {
	t.Parallel()
	want, err := os.ReadFile("../../ee/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var got bytes.Buffer
	if err := run(t.Context(), []string{"openapi", "-paid"}, &got, io.Discard); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got.Bytes(), want) {
		t.Error("ee/openapi.yaml is out of date: run `make generate`")
	}
}

// A key that is no longer valid for this build closes the paid features, and breaks nothing.
func TestDamagedStoredKey(t *testing.T) {
	t.Parallel()
	i, rafi := startWithWorkspace(t)
	rafi.saveLicense(makeKey(t, "Acme", inDays(400))).want(t, http.StatusOK, "")
	i.exec(t, "UPDATE instance_license SET key = key || 'x'")
	i.app.paid.Forget()
	if l := rafi.license(); l["state"] != "none" || l["version"] != 1.0 {
		t.Errorf("the license is %v", l)
	}
	rafi.put(probe, nil).want(t, http.StatusForbidden, "license_required")
	rafi.get(acme).want(t, http.StatusOK, "")
	rafi.saveLicense(makeKey(t, "Acme", inDays(300))).want(t, http.StatusOK, "")
}

// E17: the cloud never runs on the database of an installation with a license.
func TestCloudAndALicenseExcludeEachOther(t *testing.T) {
	t.Parallel()
	i, rafi := startWithAdmin(t)
	rafi.saveLicense(makeKey(t, "Acme", inDays(400))).want(t, http.StatusOK, "")
	i.exec(t, "DELETE FROM users") // so that only the license is in the way
	cfg := i.app.cfg
	cloudMode(newClerk(t))(&cfg)
	a, err := newApp(t.Context(), cfg, slog.New(slog.DiscardHandler), false)
	if err == nil {
		a.close()
	}
	if err == nil || !strings.Contains(err.Error(), "license") {
		t.Errorf("the start says %v", err)
	}
}
