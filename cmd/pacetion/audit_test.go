//go:build ee && devkeys

package main

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/platform/event"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
)

const (
	auditLog = acme + "/audit-log"
	beta     = "/api/v1/workspaces/beta"
)

// record starts the audit log with a license, and forgets what that itself has recorded.
func (i *instance) record(t *testing.T, admin *client) {
	t.Helper()
	admin.saveLicense(makeKey(t, "Acme", inDays(400))).want(t, http.StatusOK, "")
	i.exec(t, "DELETE FROM audit_entries")
}

// entry is one line of the audit log as the API returns it.
type entry struct {
	ID        string    `json:"id"`
	CreatedAt time.Time `json:"created_at"`
	Event     string    `json:"event"`
	Actor     *struct{ ID, Name string }
	Subject   struct{ Type, ID, Name, Email string }
	Project   *struct{ ID, Name string }
	Changes   []struct {
		Field    string
		Old, New any
		OldName  string `json:"old_name"`
		NewName  string `json:"new_name"`
		Secret   bool
	}
}

// who returns the name of the person, or that of the system.
func (e entry) who() string {
	if e.Actor == nil {
		return "Pacetion"
	}
	return e.Actor.Name
}

// changes returns "role: member > admin; ..." with the names of people and without what is secret.
func (e entry) changes() string {
	var parts []string
	for _, c := range e.Changes {
		show := func(value any, name string) string {
			if name != "" {
				return name
			}
			// How long after the entry a time is, because every run has others.
			if text, ok := value.(string); ok {
				if at, err := time.Parse(time.RFC3339, text); err == nil {
					return at.Sub(e.CreatedAt).Round(10*time.Minute).String() + " later"
				}
			}
			return fmt.Sprint(value)
		}
		if c.Secret {
			if c.Old != nil || c.New != nil {
				return "A SECRET: " + c.Field
			}
			parts = append(parts, c.Field+" changed")
			continue
		}
		parts = append(parts, c.Field+": "+show(c.Old, c.OldName)+" > "+show(c.New, c.NewName))
	}
	return strings.Join(parts, "; ")
}

func (r response) entries(t *testing.T) (entries []entry) {
	t.Helper()
	var body struct{ Items []entry }
	if err := json.Unmarshal([]byte(r.want(t, http.StatusOK, "").raw), &body); err != nil {
		t.Fatal(err)
	}
	return body.Items
}

func (c *client) audit(path string) []entry { c.t.Helper(); return c.get(path).entries(c.t) }

// latest returns the newest entry about one type of event.
func latest(t *testing.T, entries []entry, eventType event.Type) entry {
	t.Helper()
	for _, e := range entries {
		if e.Event == string(eventType) {
			return e
		}
	}
	t.Fatalf("no entry about %s", eventType)
	return entry{}
}

func events(entries []entry) string {
	names := make([]string, len(entries))
	for n, e := range entries {
		names[n] = e.Event
	}
	return strings.Join(names, " ")
}

// E16-REQ-01, E16-REQ-02: one change of every audited kind, made with the API, has its entry with
// the person, what it is about, and the old and the new value.
func TestAuditLogHasEveryKind(t *testing.T) {
	octo, withGitHub := newOcto(t)
	co := startCompany(t, withSMTP, withGitHub)
	rafi := co.rafi
	tm := team{instance: co.instance, rafi: rafi}
	octo.team = tm
	rafi.post("/api/v1/workspaces", object{"name": "Beta", "slug": "beta"}).want(t, http.StatusCreated, "")
	seen := map[string]bool{}
	since := 0 // entries that an earlier step has looked at
	// check compares the entries that a step has added, the oldest first.
	check := func(step, path string, want ...string) {
		t.Helper()
		all := rafi.audit(path + "/audit-log?limit=100")
		if path == acme {
			all, since = all[:len(all)-since], len(all)
		}
		slices.Reverse(all)
		var got []string
		for _, e := range all {
			seen[e.Event] = true
			about := e.Subject.Name
			if e.Project != nil && e.Project.Name != about {
				about += " in " + e.Project.Name
			}
			got = append(got, strings.Join([]string{e.who(), e.Event, about, e.changes()}, " | "))
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: got\n%s\nwant\n%s", step, strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
	}
	const rafiDid = "Rafi Pratama | "

	check("workspace", beta, rafiDid+"workspace.created | Beta | name: <nil> > Beta; slug: <nil> > beta")
	until := inDays(400).UTC().Format(time.DateOnly)
	check("license", acme, rafiDid+"instance.license_installed |  | key changed; valid_until: <nil> > "+until+"; features: <nil> > [saml audit_log]")

	rafi.save(1, object{"name": "Acme Inc.", "week_start": "sunday"}).want(t, http.StatusOK, "")
	check("settings", acme, rafiDid+"workspace.updated | Acme Inc. | name: Acme > Acme Inc.; week_start: monday > sunday")

	maya := co.addMember(t, rafi, "maya@company.com", "member")
	check("invite and join", acme, rafiDid+"invite.created | maya@company.com | email: <nil> > maya@company.com; role: <nil> > member",
		"Maya | member.joined | Maya | role: <nil> > member; via: <nil> > invite",
		"Maya | account.signed_in | Maya | method: <nil> > password")
	rafi.setRole(rafi.member("maya@company.com"), "admin").want(t, http.StatusNoContent, "")
	check("role", acme, rafiDid+"member.role_changed | Maya | role: member > admin")

	pending := rafi.invite("ben@agency.co", "guest")
	rafi.delete(acme+"/invites/"+pending["id"].(string)).want(t, http.StatusNoContent, "")
	maya.invite("jon@company.com", "admin")
	rafi.joinToken()
	check("invites", acme,
		rafiDid+"invite.created | ben@agency.co | email: <nil> > ben@agency.co; role: <nil> > guest",
		rafiDid+"invite.revoked | ben@agency.co | email: ben@agency.co > <nil>; role: guest > <nil>",
		"Maya | invite.created | jon@company.com | email: <nil> > jon@company.com; role: <nil> > admin",
		rafiDid+"join_link.created |  | expires_at: <nil> > 168h0m0s later")
	// Whoever is no admin any more could use what they have seen.
	rafi.setRole(rafi.member("maya@company.com"), "member").want(t, http.StatusNoContent, "")
	list := rafi.audit(auditLog)
	expired, revoked := latest(t, list, event.InviteExpired), latest(t, list, event.JoinLinkRevoked)
	if expired.Subject.Name != "jon@company.com" || expired.who() != "Rafi Pratama" || expired.changes() != "expires_at: 168h0m0s later > 0s later" ||
		revoked.who() != "Rafi Pratama" || revoked.changes() != "" {
		t.Errorf("a demotion has the entries %+v and %+v", expired, revoked)
	}
	seen[string(event.InviteExpired)], seen[string(event.JoinLinkRevoked)] = true, true
	since = len(list)

	mayaID, benID := tm.id(t, "maya@company.com"), ""
	co.addMember(t, rafi, "ben@agency.co", "guest")
	benID = tm.id(t, "ben@agency.co")
	since += 3
	rafi.createProject("WEB", object{"name": "Website", "lead_id": mayaID})
	rafi.patch(webProject, object{"version": 1, "visibility": "private", "lead_id": rafi.member("rafi@company.com")["user_id"]}).want(t, http.StatusOK, "")
	rafi.put(webProject+"/members/"+benID, nil).want(t, http.StatusNoContent, "")
	rafi.delete(webProject+"/members/"+benID).want(t, http.StatusNoContent, "")
	check("projects", acme,
		rafiDid+"project.created | Website | name: <nil> > Website; identifier: <nil> > WEB; description: <nil> > ; lead_id: <nil> > Maya; visibility: <nil> > workspace",
		rafiDid+"project.updated | Website | lead_id: Maya > Rafi Pratama; visibility: workspace > private",
		rafiDid+"project_member.added | Ben in Website | ", rafiDid+"project_member.removed | Ben in Website | ")

	rafi.remove(rafi.member("ben@agency.co")).want(t, http.StatusNoContent, "")
	if e := rafi.audit(auditLog + "?limit=1")[0]; e.Subject.Email != "ben@agency.co" {
		t.Errorf("the address of who was removed is %q", e.Subject.Email)
	}
	check("removal", acme, rafiDid+"member.removed | Ben | role: guest > <nil>")

	// Archive. What happens by itself has no person.
	rafi.post(webProject+"/archive", nil).want(t, http.StatusNoContent, "")
	rafi.post(webProject+"/restore", nil).want(t, http.StatusOK, "")
	rafi.post(webProject+"/archive", nil).want(t, http.StatusNoContent, "")
	co.exec(t, "UPDATE projects SET archived_at = now() - interval '91 days'")
	co.work(t, nil, "project.cleanup")
	rafi.post(beta+"/archive", object{"name": "Beta"}).want(t, http.StatusNoContent, "")
	check("archive", acme, rafiDid+"project.archived | Website | archived_at: <nil> > 0s later",
		rafiDid+"project.restored | Website | archived_at: 0s later > <nil>", rafiDid+"project.archived | Website | archived_at: <nil> > 0s later",
		"Pacetion | project.deleted | Website | identifier: WEB > <nil>")
	if _, _, err := co.command(t, "restore-workspace", "beta"); err != nil {
		t.Fatal(err)
	}
	check("workspace", beta, rafiDid+"workspace.created | Beta | name: <nil> > Beta; slug: <nil> > beta",
		rafiDid+"workspace.archived | Beta | archived_at: <nil> > 0s later", "Pacetion | workspace.restored | Beta | archived_at: 0s later > <nil>")

	working := co.app.imports.Files
	tm.export(t, "completed")
	co.app.imports.Files = brokenFiles{working, errors.New("broken")}
	rafi.post(exports, nil).want(t, http.StatusAccepted, "")
	co.exec(t, "UPDATE exports SET attempts = 4 WHERE state = 'running'")
	co.work(t, nil, "integration.export")
	check("exports", acme, rafiDid+"export.started |  | ", rafiDid+"export.completed |  | project_count: <nil> > 0; work_item_count: <nil> > 0",
		rafiDid+"export.started |  | ", rafiDid+"export.failed |  | failure: <nil> > internal")

	state := octo.save(t, rafi)
	rafi.post(gitHub+"/installation", object{"installation_id": installation, "state": state}).want(t, http.StatusOK, "")
	rafi.put(gitHub+"/app", octo.credentials(rafi.get(gitHub).body["version"])).want(t, http.StatusOK, "")
	rafi.delete(gitHub).want(t, http.StatusNoContent, "")
	check("GitHub", acme,
		rafiDid+"integration.connected | GitHub | provider: <nil> > github; account: <nil> > acme-labs; app_id: <nil> > 123456",
		rafiDid+"integration.updated | GitHub | app_id: 123456 > 123456; private_key changed; webhook_secret changed",
		rafiDid+"integration.disconnected | GitHub | provider: github > <nil>; account: acme-labs > <nil>")

	co.connect(t)
	co.rafi.switchSAML(true, false).want(t, http.StatusOK, "")
	co.rafi.saveSAML(object{"metadata_xml": co.idp.Metadata(), "session_hours": 8}).want(t, http.StatusOK, "")
	check("SAML", acme, rafiDid+"instance.saml_settings_changed |  | metadata changed; session_hours: <nil> > 12",
		rafiDid+"instance.saml_settings_changed |  | enabled: false > true", rafiDid+"instance.saml_settings_changed |  | session_hours: 12 > 8")

	// The account, which belongs to every workspace of the person.
	browser := co.client(t)
	login(browser, "maya@company.com", "wrong").want(t, http.StatusUnauthorized, "invalid_credentials")
	co.work(t, nil, "identity.refused")
	login(browser, "maya@company.com", password).want(t, http.StatusOK, "")
	maya.changePassword("wrong", newPassword).want(t, http.StatusForbidden, "wrong_password")
	co.work(t, nil, "identity.refused")
	maya.changePassword(password, newPassword).want(t, http.StatusNoContent, "")
	co.sso(t, browser, "u-maya", "maya@company.com")
	browser.post("/api/v1/auth/saml/connect", object{"password": newPassword}).want(t, http.StatusOK, "")
	browser.post("/api/v1/auth/logout", nil).want(t, http.StatusNoContent, "")
	check("account", acme,
		"Maya | account.sign_in_failed | Maya | method: <nil> > password; reason: <nil> > wrong_password",
		"Maya | account.signed_in | Maya | method: <nil> > password",
		"Maya | account.password_refused | Maya | method: <nil> > password; reason: <nil> > wrong_password",
		"Maya | account.password_changed | Maya | password changed; method: <nil> > password",
		"Maya | account.session_ended | Maya | reason: <nil> > new_password; count: <nil> > 1",
		"Maya | account.identity_connected | Maya | method: <nil> > saml",
		"Maya | account.signed_in | Maya | method: <nil> > saml",
		"Maya | account.session_ended | Maya | reason: <nil> > signed_out; count: <nil> > 1")

	for name, kind := range event.Kinds() {
		// TestPaidFeaturesOfPlans causes billing.changed, which needs plans.
		if kind.Audited && !seen[name] && !slices.Contains(onlyInCloud, name) && name != string(event.BillingChanged) {
			t.Errorf("this test does not cause %s", name)
		}
		if !kind.Audited && seen[name] {
			t.Errorf("%s is in the log", name)
		}
	}
	// E16-REQ-08
	co.wantStoredNowhere(t, password, newPassword)
	if n := co.count(t, "SELECT count(*) FROM audit_entries WHERE strpos(changes::text, $1) > 0 OR changes::text ILIKE '%MIIC%' OR changes::text ILIKE '%idp.acme.com%'", rafi.licenseKey(t, co.instance)); n != 0 {
		t.Error("the log has a license key or the metadata of the identity provider")
	}
}

func (c *client) licenseKey(t *testing.T, i *instance) string {
	t.Helper()
	return i.text(t, "SELECT key FROM instance_license")
}

// E16-REQ-01: what is undone leaves no entry, and what cannot be recorded does not happen.
func TestAuditEntriesBelongToTheChange(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.record(t, tm.rafi)
	tm.rafi.createProject("WEB")
	tm.rafi.patch(webProject, object{"version": 9, "name": "Late"}).want(t, http.StatusConflict, "version_conflict")
	tm.rafi.setRole(tm.rafi.member("rafi@company.com"), "member").want(t, http.StatusConflict, "last_owner")
	if got := events(tm.rafi.audit(auditLog)); got != "project.created" {
		t.Errorf("entries after two refused changes: %s", got)
	}
	workspaceID := uuid.MustParse(tm.text(t, "SELECT id::text FROM workspaces"))
	undone := errors.New("undone")
	err := tm.app.db.InWorkspace(t.Context(), workspaceID, func(tx pgx.Tx) error {
		if err := event.NewPublisher(tm.app.jobs).Publish(t.Context(), tx, event.Event{
			WorkspaceID: workspaceID, Type: event.MemberRemoved, SubjectType: "member", SubjectID: uuid.New(),
		}); err != nil {
			return err
		}
		var n int
		if err := tx.QueryRow(t.Context(), "SELECT count(*) FROM audit_entries").Scan(&n); err != nil || n != 2 {
			t.Errorf("%d entries inside the transaction (%v), want 2", n, err)
		}
		return undone
	})
	if !errors.Is(err, undone) || tm.count(t, "SELECT count(*) FROM audit_entries") != 1 {
		t.Errorf("an entry is left of a change that was undone (%v)", err)
	}

	tm.exec(t, "ALTER TABLE audit_entries ADD CONSTRAINT refuse CHECK (event <> 'member.role_changed')")
	tm.rafi.setRole(tm.rafi.member("maya@company.com"), "admin").want(t, http.StatusInternalServerError, "internal_error")
	if role := tm.roleOf(t, "maya@company.com"); role != "member" {
		t.Errorf("Maya became %s without an entry", role)
	}
}

// E16-REQ-01: the log keeps the names from that time, whatever happens to the people and projects.
func TestAuditLogKeepsNames(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.record(t, tm.rafi)
	jon := tm.id(t, "jon@company.com")
	project := tm.jon.createProject("WEB", object{"name": "Website", "lead_id": jon})
	item := tm.jon.createItem("WEB", "First")
	tm.jon.patch("/api/v1/me", object{"name": "Jonathan"})
	tm.exec(t, "UPDATE users SET name = 'Jonathan' WHERE email = 'jon@company.com'")
	tm.jon.patch(webProject, object{"version": 1, "name": "Site"}).want(t, http.StatusOK, "")
	tm.rafi.remove(tm.rafi.member("jon@company.com")).want(t, http.StatusNoContent, "")

	// Deleting work and projects for good forgets their events, but not these entries.
	tm.rafi.post(webProject+"/archive", nil).want(t, http.StatusNoContent, "")
	tm.exec(t, "UPDATE projects SET archived_at = now() - interval '91 days'")
	tm.work(t, nil, "project.cleanup")
	if n := tm.count(t, "SELECT count(*) FROM projects") + tm.count(t, "SELECT count(*) FROM events WHERE subject_id::text = $1", item["id"]) +
		tm.count(t, "SELECT count(*) FROM events WHERE type = 'project.created'"); n != 0 {
		t.Fatalf("%d traces of the project are left", n)
	}
	// Nothing in Pacetion deletes an account yet. This is what a later version would leave.
	tm.exec(t, "UPDATE events SET actor_id = NULL WHERE actor_id::text = $1", jon)
	tm.exec(t, "ALTER TABLE users DISABLE TRIGGER ALL")
	tm.exec(t, "DELETE FROM users WHERE id::text = $1", jon)

	entries := tm.rafi.audit(auditLog)
	if got := events(entries); got != "project.deleted project.archived member.removed project.updated project.updated project.created" {
		t.Fatalf("entries: %s", got)
	}
	created, updated, removed := entries[5], entries[4], entries[2]
	if created.who() != "Jon" || created.Project.Name != "Website" || created.Project.ID != project["id"] || !strings.Contains(created.changes(), "lead_id: <nil> > Jon;") {
		t.Errorf("created: %+v", created)
	}
	if updated.who() != "Jonathan" || updated.Project.Name != "Site" {
		t.Errorf("updated: %+v", updated)
	}
	if removed.Subject.Name != "Jonathan" || removed.Subject.Email != "jon@company.com" || removed.Subject.ID != jon {
		t.Errorf("removed: %+v", removed)
	}

	// The filter finds him by both names, under the latest one.
	for search, want := range map[string]string{"": "Jonathan Rafi Pratama Pacetion", "JON": "Jonathan", "jonathan": "Jonathan", "%": "", "pace": "Pacetion"} {
		people := tm.rafi.get(auditLog+"/people?search="+url.QueryEscape(search)).want(t, http.StatusOK, "").items(t)
		if got := fields(people, "name"); got != want {
			t.Errorf("the search for %q finds %q, want %q", search, got, want)
		}
	}
	if got := fields(tm.rafi.get(auditLog+"/people?id=pacetion,"+jon).want(t, http.StatusOK, "").items(t), "ref"); got != jon+" pacetion" {
		t.Errorf("two of them: %q", got)
	}
}

// E16-REQ-02: what happens to an account is in every workspace of the person, and nowhere else.
func TestAuditSignIns(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.post("/api/v1/workspaces", object{"name": "Beta", "slug": "beta"}).want(t, http.StatusCreated, "")
	tm.rafi.post("/api/v1/workspaces", object{"name": "Other", "slug": "other"}).want(t, http.StatusCreated, "")
	beta := tm.text(t, "SELECT id::text FROM workspaces WHERE slug = 'beta'")
	tm.exec(t, "INSERT INTO memberships (id, workspace_id, user_id, role) SELECT gen_random_uuid(), $1::uuid, id, 'member' FROM users WHERE email = 'maya@company.com'", beta)
	tm.record(t, tm.rafi)
	inWorkspaces := func() string {
		t.Helper()
		return tm.text(t, `SELECT coalesce(string_agg(w.slug || ' ' || e.event || ' ' || e.actor_name, ', ' ORDER BY e.id, w.slug), '')
			FROM audit_entries e JOIN workspaces w ON w.id = e.workspace_id`)
	}
	sorted := func(text string) string {
		parts := strings.Split(text, ", ")
		slices.Sort(parts)
		return strings.Join(parts, ", ")
	}

	login(tm.client(t), "nobody@company.com", "wrong").want(t, http.StatusUnauthorized, "invalid_credentials")
	tm.work(t, nil, "identity.refused")
	if got := inWorkspaces(); got != "" {
		t.Errorf("an unknown address leaves %q", got)
	}
	// Whoever measures the time or the load must not learn more either: both do the same.
	if n := tm.count(t, "SELECT count(*) FROM river_job WHERE kind = 'identity.refused'"); n != 1 {
		t.Errorf("%d jobs for an unknown address, want 1", n)
	}

	login(tm.client(t), "maya@company.com", "wrong").want(t, http.StatusUnauthorized, "invalid_credentials")
	tm.work(t, nil, "identity.refused")
	if got, want := sorted(inWorkspaces()), "acme account.sign_in_failed Maya, beta account.sign_in_failed Maya"; got != want {
		t.Errorf("a failed sign-in is in %q, want %q", got, want)
	}
	tm.exec(t, "DELETE FROM audit_entries")
	login(tm.client(t), "maya@company.com", password).want(t, http.StatusOK, "")
	tm.maya.post("/api/v1/me/sessions/end-others", nil).want(t, http.StatusNoContent, "")
	if got, want := sorted(inWorkspaces()), "acme account.session_ended Maya, acme account.signed_in Maya, beta account.session_ended Maya, beta account.signed_in Maya"; got != want {
		t.Errorf("signing in and out is in %q, want %q", got, want)
	}

	// A new password from a link.
	tm.exec(t, "DELETE FROM audit_entries")
	tm.reset(t, tm.resetToken(t, "maya@company.com"), newPassword).want(t, http.StatusOK, "")
	entries := tm.rafi.audit(auditLog)
	if got := events(entries); got != "account.session_ended account.password_changed" || entries[1].changes() != "password changed; method: <nil> > reset_link" {
		t.Errorf("a reset leaves %s: %s", got, entries[1].changes())
	}
	tm.wantStoredNowhere(t, password, newPassword)
}

// Whoever guesses passwords must not be able to fill the log.
func TestAuditManyFailedSignIns(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.record(t, tm.rafi)
	maya := uuid.MustParse(tm.id(t, "maya@company.com"))
	failAs := func(eventType event.AccountType, at time.Time, times int) {
		t.Helper()
		if err := tm.app.db.InGlobal(t.Context(), func(tx pgx.Tx) error {
			for range times {
				if err := event.RecordAccount(t.Context(), tx, event.AccountEvent{
					Type: eventType, UserID: maya, ActorID: maya, At: at, Changes: map[string]event.Change{"reason": {New: "wrong_password"}},
				}); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	fail := func(at time.Time, times int) { t.Helper(); failAs(event.SignInFailed, at, times) }
	summariesOf := func(eventType event.AccountType) string {
		t.Helper()
		return tm.text(t, "SELECT coalesce(string_agg(changes->'count'->>'new', ' ' ORDER BY created_at), '') FROM audit_entries WHERE changes ? 'count' AND event = '"+string(eventType)+"'")
	}
	summaries := func() string { t.Helper(); return summariesOf(event.SignInFailed) }
	start := time.Now().Add(-3 * time.Hour)
	fail(start, 15)
	fail(start.Add(59*time.Minute), 22)
	if n := tm.count(t, "SELECT count(*) FROM audit_entries"); n != 20 {
		t.Errorf("%d entries for 37 attempts within an hour, want 20", n)
	}
	// The next one after an hour begins a new count, and adds up the hour before.
	fail(start.Add(time.Hour), 25)
	if n, got := tm.count(t, "SELECT count(*) FROM audit_entries"), summaries(); n != 41 || got != "17" {
		t.Errorf("%d entries and the summaries %q, want 41 and 17", n, got)
	}
	tm.work(t, nil, "audit.tidy")
	if got := summaries(); got != "17 5" {
		t.Errorf("summaries = %q after the job, want 17 5", got)
	}
	if n := tm.count(t, "SELECT count(*) FROM audit_failures"); n != 0 {
		t.Errorf("%d counts are left", n)
	}
	last := tm.rafi.audit(auditLog + "?limit=1")[0]
	if want := start.Add(2 * time.Hour); last.CreatedAt.Sub(want).Abs() > time.Second || last.who() != "Maya" {
		t.Errorf("the summary is %+v, want it at %v", last, want)
	}

	// Refused changes of the password have their own count and their own summary.
	tm.exec(t, "DELETE FROM audit_entries")
	fail(start, 15)
	failAs(event.PasswordRefused, start, 23)
	if n := tm.count(t, "SELECT count(*) FROM audit_entries"); n != 15+20 {
		t.Errorf("%d entries for two types of failures, want 35", n)
	}
	tm.exec(t, "DELETE FROM river_job")
	tm.work(t, nil, "audit.tidy")
	if signIn, refused := summaries(), summariesOf(event.PasswordRefused); signIn != "" || refused != "3" {
		t.Errorf("summaries = %q for sign-ins and %q for refused changes, want none and 3", signIn, refused)
	}
}

// E16-REQ-03
func TestReadTheAuditLog(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.saveLicense(makeKey(t, "Acme", inDays(400))).want(t, http.StatusOK, "")
	tm.exec(t, "DELETE FROM audit_entries")
	if body := tm.rafi.get(auditLog).want(t, http.StatusOK, "").body; body["empty"] != true || len(body["items"].([]any)) != 0 || body["next_cursor"] != nil {
		t.Errorf("an empty log is %v", body)
	}
	for _, path := range []string{auditLog, auditLog + "/people", auditLog + "/export"} {
		for _, c := range []*client{tm.rafi, tm.priya} {
			c.get(path).want(t, http.StatusOK, "")
		}
		for _, c := range []*client{tm.maya, tm.ben} {
			c.get(path).want(t, http.StatusForbidden, "forbidden")
		}
		stranger := tm.addUser(t, "stranger-"+uuid.NewString()+"@company.com")
		stranger.get(path).want(t, http.StatusNotFound, "not_found")
		tm.client(t).get(path).want(t, http.StatusUnauthorized, "unauthenticated")
	}

	// 130 entries of two people and the system, one a day, and some at the same moment.
	rafi, priya := tm.id(t, "rafi@company.com"), tm.id(t, "priya@company.com")
	tm.exec(t, `INSERT INTO audit_entries (id, workspace_id, created_at, event, actor_id, actor_name, subject_type, subject_name)
		SELECT gen_random_uuid(), w.id, now() - make_interval(days => n / 2, mins => 1),
			(ARRAY['member.joined', 'invite.created', 'project.archived'])[1 + n % 3],
			(ARRAY[$1::uuid, $2::uuid, NULL])[1 + n % 3], (ARRAY['Rafi', 'Priya', ''])[1 + n % 3], 'person', n::text
		FROM workspaces w, generate_series(0, 129) n`, rafi, priya)
	// What another workspace has is not there, whatever is asked for.
	tm.rafi.post("/api/v1/workspaces", object{"name": "Beta", "slug": "beta"}).want(t, http.StatusCreated, "")
	foreign := tm.rafi.audit(beta + "/audit-log")[0]

	pages := func(query string) (all []entry) {
		t.Helper()
		for path := auditLog + "?limit=50" + query; ; {
			r := tm.priya.get(path)
			all = append(all, r.entries(t)...)
			next, more := r.body["next_cursor"].(string)
			if !more {
				return all
			}
			if r.body["empty"] != false || r.body["recording_since"] == nil {
				t.Errorf("page: %v", r.body)
			}
			path = auditLog + "?limit=50" + query + "&cursor=" + next
		}
	}
	all := pages("")
	seen := map[string]bool{}
	for n, e := range all {
		seen[e.ID] = true
		if n > 0 && e.CreatedAt.After(all[n-1].CreatedAt) {
			t.Fatal("the newest is not first")
		}
	}
	if len(all) != 130 || len(seen) != 130 || seen[foreign.ID] {
		t.Errorf("%d entries, %d different ones, want 130", len(all), len(seen))
	}
	for query, want := range map[string]int{
		"&days=7": 14, "&days=30": 60, "&days=0": 130,
		"&person=" + rafi: 44, "&person=pacetion": 43, "&person=" + rafi + "," + priya: 87, "&person=pacetion," + priya: 86,
		"&person=" + uuid.NewString(): 0, "&group=members": 44, "&group=members,archive": 87, "&group=integrations": 0,
		"&group=invites&person=" + rafi: 0, "&group=invites&person=" + priya + "&days=30": 20,
	} {
		if got := len(pages(query)); got != want {
			t.Errorf("%s finds %d entries, want %d", query, got, want)
		}
	}
	if body := tm.rafi.get(auditLog + "?group=integrations").body; body["empty"] != false {
		t.Error("without a match, the log counts as empty")
	}
	for query, code := range map[string]string{"cursor=x": "invalid_cursor", "cursor=" + httpapi.EncodeCursor(uuid.New()): "invalid_cursor", "cursor=" + httpapi.EncodeCursor(uuid.MustParse(foreign.ID)): "invalid_cursor"} {
		tm.rafi.get(auditLog+"?"+query).want(t, http.StatusBadRequest, code)
	}
	for _, query := range []string{"person=x", "group=x", "days=-1", "limit=0", "limit=101"} {
		tm.rafi.get(auditLog+"?"+query).want(t, http.StatusUnprocessableEntity, "validation_failed")
	}
}

// table returns the lines of a CSV file by the names of its columns.
func table(t *testing.T, raw string) (lines []map[string]string) {
	t.Helper()
	rows, err := csv.NewReader(strings.NewReader(strings.TrimPrefix(raw, "\uFEFF"))).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows[1:] {
		line := map[string]string{}
		for n, name := range rows[0] {
			line[name] = row[n]
		}
		lines = append(lines, line)
	}
	return lines
}

// E16-REQ-04
func TestExportAuditLog(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.record(t, tm.rafi)
	const formula = `=HYPERLINK("http://evil","x")`
	tm.priya.createProject("WEB", object{"name": formula, "description": "one, \"two\"\nthree"})
	tm.rafi.setRole(tm.rafi.member("maya@company.com"), "admin").want(t, http.StatusNoContent, "")

	r := tm.rafi.get(auditLog+"/export").want(t, http.StatusOK, "")
	today := time.Now().UTC().Format("20060102")
	if got := r.header.Get("Content-Disposition"); got != "attachment; filename=acme-audit-log-"+today+".csv" || r.header.Get("Content-Type") != "text/csv; charset=utf-8" {
		t.Errorf("the file is %q, %q", got, r.header.Get("Content-Type"))
	}
	lines := table(t, r.raw)
	if len(lines) != 2 || lines[0]["Details"] != "Maya: Member → Admin" || lines[0]["Person"] != "Rafi Pratama" || lines[0]["Event"] != "Role changed" ||
		lines[1]["Project"] != "'"+formula || lines[1]["Details"] != "'"+formula || lines[1]["Event type"] != "project.created" {
		t.Errorf("lines = %v", lines)
	}
	if at, err := time.Parse(time.RFC3339, lines[0]["Time"]); err != nil || !strings.HasSuffix(lines[0]["Time"], "Z") || time.Since(at) > time.Hour {
		t.Errorf("time = %q", lines[0]["Time"])
	}
	var changes []struct{ Field, Old, New string }
	if err := json.Unmarshal([]byte(lines[0]["Changes"]), &changes); err != nil || changes[0].Field != "role" || changes[0].Old != "member" || changes[0].New != "admin" {
		t.Errorf("the raw changes are %q", lines[0]["Changes"])
	}

	// All entries that match, however many, and not only those of one page.
	tm.exec(t, `INSERT INTO audit_entries (id, workspace_id, created_at, event, actor_name, subject_type, subject_name)
		SELECT gen_random_uuid(), w.id, now() - make_interval(secs => n / 7), 'member.joined', '', 'person', 'No. ' || n FROM workspaces w, generate_series(1, 20000) n`)
	for query, want := range map[string]int{"": 20002, "?group=members": 20001, "?person=pacetion": 20000, "?group=project_access": 1, "?group=saml": 0} {
		lines := table(t, tm.rafi.get(auditLog+"/export"+query).want(t, http.StatusOK, "").raw)
		different := map[string]bool{}
		for _, line := range lines {
			different[line["Subject"]+line["Event"]] = true
		}
		if len(lines) != want || len(different) != want {
			t.Errorf("%q: %d lines, %d different ones, want %d", query, len(lines), len(different), want)
		}
	}
	tm.rafi.get(auditLog+"/export?person=x").want(t, http.StatusUnprocessableEntity, "validation_failed")
}

// A file that breaks off must not look complete.
func TestInterruptedAuditExport(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.record(t, tm.rafi)
	tm.exec(t, `INSERT INTO audit_entries (id, workspace_id, created_at, event, subject_type, changes)
		SELECT gen_random_uuid(), w.id, now() - make_interval(secs => n), 'member.joined', 'person', CASE n WHEN 1500 THEN '[1]' ELSE '{}' END::jsonb
		FROM workspaces w, generate_series(1, 2000) n`)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, tm.url+auditLog+"/export", nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := tm.rafi.http.Do(req)
	if err != nil {
		return // it broke off before the first byte
	}
	defer res.Body.Close()
	var buffer [1 << 16]byte
	for err == nil {
		_, err = res.Body.Read(buffer[:])
	}
	if err.Error() == "EOF" {
		t.Error("the download ends as if it were complete")
	}
}

// E16-REQ-06
func TestAuditLogAfterTheLicense(t *testing.T) {
	t.Parallel()
	for name, end := range map[string]func(t *testing.T, tm team) (ended bool){
		"ended": func(t *testing.T, tm team) bool { tm.pass(t, 402); return true },
		"key is unusable": func(t *testing.T, tm team) bool {
			tm.exec(t, "UPDATE instance_license SET key = 'x'")
			tm.app.paid.Forget()
			return false
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			tm := startTeam(t)
			tm.record(t, tm.rafi)
			hasDate := end(t, tm)
			tm.rafi.setRole(tm.rafi.member("maya@company.com"), "admin").want(t, http.StatusNoContent, "")
			r := tm.priya.get(auditLog)
			if got := events(r.entries(t)); got != "member.role_changed" {
				t.Errorf("entries after the end: %s", got)
			}
			if license := r.body["license"].(map[string]any); license["state"] != "ended" || (license["ended_at"] != nil) != hasDate {
				t.Errorf("license = %v", license)
			}
			if lines := table(t, tm.priya.get(auditLog+"/export").want(t, http.StatusOK, "").raw); len(lines) != 1 {
				t.Errorf("%d lines in the file", len(lines))
			}
			tm.priya.get(auditLog+"/people").want(t, http.StatusOK, "")
			if f := tm.features(t); !slices.Contains(f, any("audit_log")) {
				t.Errorf("features = %v", f)
			}
			if _, there := unzip(t, tm.rafi.get(filePath(tm.export(t, "completed"))).raw)["csv/audit-log.csv"]; !there {
				t.Error("the export of the workspace has no log")
			}
		})
	}
}

// E16-REQ-07
func TestAuditLogWithoutALicense(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	tm.rafi.setRole(tm.rafi.member("maya@company.com"), "admin").want(t, http.StatusNoContent, "")
	login(tm.client(t), "maya@company.com", "wrong").want(t, http.StatusUnauthorized, "invalid_credentials")
	tm.work(t, nil, "identity.refused")
	tm.work(t, nil, "audit.tidy")
	for _, path := range []string{auditLog, auditLog + "/people", auditLog + "/export"} {
		if detail := tm.rafi.get(path).want(t, http.StatusForbidden, "license_required").body["detail"].(string); !strings.Contains(detail, "no license") {
			t.Errorf("the explanation is %q", detail)
		}
		tm.jon.get(path).want(t, http.StatusForbidden, "forbidden")
	}
	if n := tm.count(t, "SELECT (SELECT count(*) FROM audit_entries) + (SELECT count(*) FROM audit_recording) + (SELECT count(*) FROM audit_failures)"); n != 0 {
		t.Errorf("%d rows were recorded", n)
	}
	if f := tm.features(t); slices.Contains(f, any("audit_log")) {
		t.Errorf("features = %v", f)
	}
	// E16-REQ-09
	files := unzip(t, tm.rafi.get(filePath(tm.export(t, "completed"))).raw)
	for name, content := range files {
		if strings.Contains(name, "audit") || strings.Contains(content, "audit") {
			t.Errorf("%s of the export mentions an audit log", name)
		}
	}

	// A license without it changes nothing, and the first one with it starts the log for good.
	tm.saveFeatures(t, "saml")
	tm.rafi.get(auditLog).want(t, http.StatusForbidden, "license_required")
	before := time.Now().Add(-time.Second)
	tm.saveFeatures(t, "saml,audit_log")
	r := tm.rafi.get(auditLog)
	if got := events(r.entries(t)); got != "instance.license_installed" {
		t.Errorf("entries: %s", got)
	}
	since, err := time.Parse(time.RFC3339, r.body["recording_since"].(string))
	if err != nil || since.Before(before) || since.After(time.Now().Add(time.Second)) {
		t.Errorf("recording since %v (%v)", since, err)
	}
	tm.saveFeatures(t, "saml")
	again := tm.rafi.get(auditLog).want(t, http.StatusOK, "").body
	if again["recording_since"] != r.body["recording_since"] || !reflect.DeepEqual(again["license"], map[string]any{"state": "ended"}) || len(again["items"].([]any)) != 2 {
		t.Errorf("after a license without the log: %v", again)
	}
}

// saveFeatures installs a key with some paid features. Each one ends later than the one before.
func (tm team) saveFeatures(t *testing.T, features string) {
	t.Helper()
	until := inDays(400 + tm.count(t, "SELECT count(*) FROM instance_events WHERE type = 'instance.license_installed'"))
	tm.rafi.saveLicense(makeKeyWith(t, features, until)).want(t, http.StatusOK, "")
}

// An installation that had a license before the version with the audit log starts after the update.
func TestAuditLogStartsAfterAnUpdate(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.record(t, tm.rafi)
	tm.exec(t, "DELETE FROM audit_recording")
	tm.rafi.get(auditLog).want(t, http.StatusOK, "")
	tm.work(t, nil, "audit.tidy")
	if n := tm.count(t, "SELECT count(*) FROM audit_recording"); n != 1 {
		t.Fatal("the job does not start recording")
	}
	tm.rafi.createProject("WEB")
	if got := events(tm.rafi.audit(auditLog)); got != "project.created" {
		t.Errorf("entries: %s", got)
	}
}

// E16-REQ-09
func TestExportHasTheAuditLog(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.record(t, tm.rafi)
	tm.rafi.setRole(tm.rafi.member("maya@company.com"), "admin").want(t, http.StatusNoContent, "")
	files := unzip(t, tm.rafi.get(filePath(tm.export(t, "completed"))).raw)
	rows := rowsOf(t, files, "audit_entries")
	if len(rows) != 2 || rows[0]["event"] != "member.role_changed" || rows[0]["actor_name"] != "Rafi Pratama" ||
		rows[0]["changes"].(map[string]any)["role"].(map[string]any)["new"] != "admin" {
		t.Errorf("rows = %v", rows)
	}
	lines := table(t, files["csv/audit-log.csv"])
	if len(lines) != 2 || lines[0]["Event"] != "Export started" || lines[1]["Details"] != "Maya: Member → Admin" {
		t.Errorf("lines = %v", lines)
	}
	if readme := files["README.txt"]; !strings.Contains(readme, "csv/audit-log.csv") || !strings.Contains(readme, "json/audit_entries.json") {
		t.Error("the README does not explain the log")
	}
}

// E16-REQ-05: only the end of the workspace removes entries, and only its own.
func TestPurgeTakesTheAuditLog(t *testing.T) {
	t.Parallel()
	i, rafi := startWithWorkspace(t)
	rafi.post("/api/v1/workspaces", object{"name": "Beta", "slug": "beta"}).want(t, http.StatusCreated, "")
	rafi.saveLicense(makeKey(t, "Acme", inDays(400))).want(t, http.StatusOK, "")
	i.exec(t, "UPDATE workspaces SET archived_at = now() - interval '89 days' WHERE slug = 'acme'")
	entriesOf := func() string {
		return i.text(t, "SELECT coalesce(string_agg(w.slug, ' ' ORDER BY w.slug), '') FROM audit_entries e LEFT JOIN workspaces w ON w.id = e.workspace_id")
	}
	i.work(t, nil, "workspace.find_purgeable")
	if got := entriesOf(); got != "acme beta" {
		t.Errorf("after 89 days, there are entries of %q", got)
	}
	i.exec(t, "UPDATE workspaces SET archived_at = now() - interval '90 days' WHERE slug = 'acme'")
	i.exec(t, "DELETE FROM river_job")
	i.work(t, nil, "workspace.purge")
	if got := entriesOf(); got != "beta" {
		t.Errorf("after 90 days, there are entries of %q", got)
	}
}

// While a workspace is purged, whoever writes to it waits, and fails when it is gone. That must not
// happen to the people in it, who also belong to others.
func TestPurgeStopsNobody(t *testing.T) {
	t.Parallel()
	co := startCompany(t)
	co.addMember(t, co.rafi, "maya@company.com", "member")
	co.rafi.post("/api/v1/workspaces", object{"name": "Beta", "slug": "beta"}).want(t, http.StatusCreated, "")
	co.exec(t, `INSERT INTO memberships (id, workspace_id, user_id, role)
		SELECT gen_random_uuid(), w.id, u.id, 'member' FROM workspaces w, users u WHERE w.slug = 'beta' AND u.email = 'maya@company.com'`)
	saveSAML := object{"metadata_xml": co.idp.Metadata(), "session_hours": 8}

	// One day before, it can still come back, and gets everything.
	co.exec(t, "UPDATE workspaces SET archived_at = now() - interval '89 days' WHERE slug = 'beta'")
	co.exec(t, "DELETE FROM audit_entries")
	login(co.client(t), "maya@company.com", password).want(t, http.StatusOK, "")
	if n := co.count(t, "SELECT count(*) FROM audit_entries"); n != 2 {
		t.Errorf("a sign-in is in %d workspaces, want 2", n)
	}

	co.exec(t, "UPDATE workspaces SET archived_at = now() - interval '90 days' WHERE slug = 'beta'")
	purge, err := co.app.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer purge.Rollback(context.WithoutCancel(t.Context()))
	if tag, err := purge.Exec(t.Context(), "DELETE FROM workspaces WHERE slug = 'beta'"); err != nil || tag.RowsAffected() != 1 {
		t.Fatalf("the purge: %v, %v", tag, err)
	}
	login(co.client(t), "maya@company.com", password).want(t, http.StatusOK, "")
	co.rafi.saveLicense(makeKey(t, "Acme", inDays(500))).want(t, http.StatusOK, "")
	co.rafi.saveSAML(saveSAML).want(t, http.StatusOK, "")
	if err := purge.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := events(co.rafi.audit(auditLog + "?limit=3")); got != "instance.saml_settings_changed instance.license_installed account.signed_in" {
		t.Errorf("Acme has %s", got)
	}
}

// A workspace that is made later does not get what was about the installation before.
func TestInstallationEntriesAreInEveryWorkspace(t *testing.T) {
	t.Parallel()
	co := startCompany(t)
	co.rafi.post("/api/v1/workspaces", object{"name": "Beta", "slug": "beta"}).want(t, http.StatusCreated, "")
	co.rafi.saveSAML(object{"metadata_xml": co.idp.Metadata(), "session_hours": 8}).want(t, http.StatusOK, "")
	got := map[string]string{acme: events(co.rafi.audit(auditLog)), beta: events(co.rafi.audit(beta + "/audit-log"))}
	want := map[string]string{
		acme: "instance.saml_settings_changed instance.license_installed",
		beta: "instance.saml_settings_changed workspace.created",
	}
	if !maps.Equal(got, want) {
		t.Errorf("entries: %v, want %v", got, want)
	}
}

// The end of somebody's sessions by a rule is nobody's doing.
func TestAuditSessionsThatEndByRule(t *testing.T) {
	t.Parallel()
	co := startWithSAML(t)
	co.addMember(t, co.rafi, "maya@company.com", "member")
	co.exec(t, "DELETE FROM audit_entries")
	co.rafi.switchSAML(true, true).want(t, http.StatusOK, "")
	login(co.client(t), "maya@company.com", password).want(t, http.StatusForbidden, "sso_required")
	entries := co.rafi.audit(auditLog)
	ended, refused := latest(t, entries, event.Type(event.SessionsEnded)), latest(t, entries, event.Type(event.SignInFailed))
	if ended.who() != "Pacetion" || ended.Subject.Name != "Maya" || ended.changes() != "reason: <nil> > sso_required; count: <nil> > 1" {
		t.Errorf("ended: %+v", ended)
	}
	if refused.who() != "Maya" || refused.changes() != "method: <nil> > password; reason: <nil> > sso_required" {
		t.Errorf("refused: %+v", refused)
	}
}

// Parallel sign-ins, changes of settings and installation-wide changes do not block each other.
func TestParallelAudit(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.post("/api/v1/workspaces", object{"name": "Beta", "slug": "beta"}).want(t, http.StatusCreated, "")
	tm.record(t, tm.rafi)
	var calls []func() response
	for n := range 4 {
		c := tm.client(t)
		key := makeKey(t, "Acme", inDays(500+n))
		version := tm.rafi.license()["version"]
		calls = append(calls,
			func() response { return login(c, "rafi@company.com", password) },
			func() response {
				return tm.priya.post(acme+"/invites", invitesBody(fmt.Sprintf("p%d@company.com", n), "member"))
			},
			func() response {
				return tm.rafi.put(licensePath, object{"key": key, "version": version, "accept_older": true})
			},
		)
	}
	got := parallel(calls...)
	if got[http.StatusOK] != 5 || got[http.StatusCreated] != 4 || got[http.StatusConflict] != 3 {
		t.Errorf("answers: %v", got)
	}
	// Three failures at once are counted one after the other.
	maya := uuid.MustParse(tm.id(t, "maya@company.com"))
	errs := make(chan error)
	for range 3 {
		go func() {
			errs <- tm.app.db.InGlobal(context.Background(), func(tx pgx.Tx) error {
				return event.RecordAccount(context.Background(), tx, event.AccountEvent{Type: event.SignInFailed, UserID: maya, ActorID: maya})
			})
		}()
	}
	for range 3 {
		if err := <-errs; err != nil {
			t.Error(err)
		}
	}
	if n := tm.count(t, "SELECT count FROM audit_failures"); n != 3 {
		t.Errorf("counted %d failures, want 3", n)
	}
}

// onlyInCloud are the events that TestAuditLogInTheCloud causes.
var onlyInCloud = []string{string(event.AccountClosed), string(event.AccountReopened), string(event.EmailChanged)}

// E17-REQ-04: an installation in the cloud takes no license, so the test itself starts the recording.
func TestAuditLogInTheCloud(t *testing.T) {
	t.Parallel()
	i := startCloud(t)
	maya, id := i.signUp(t, "maya@acme.com")
	maya.post("/api/v1/workspaces", object{"name": "Acme", "slug": "acme"}).want(t, http.StatusCreated, "")
	i.workChecked(t)
	i.exec(t, "INSERT INTO audit_recording DEFAULT VALUES")

	person := i.clerk.Get(id)
	change := func(kind string) {
		t.Helper()
		i.clerk.Save(person)
		i.report(t, kind, id).want(t, http.StatusNoContent, "")
		i.waitUntil(t, waiting, 0)
	}
	person.Email = "new@acme.com"
	change("user.updated")
	person.Banned = true
	change("user.updated")
	person.Banned = false
	change("user.updated")
	i.exchange(maya, i.token(id)).want(t, http.StatusOK, "")

	got := i.text(t, `SELECT string_agg(concat_ws(' ', event, coalesce(nullif(actor_name, ''), 'Pacetion'), subject_name, changes::text), E'\n' ORDER BY id) FROM audit_entries`)
	for _, name := range append([]string{"account.session_ended", "account.signed_in"}, onlyInCloud...) {
		if !strings.Contains(got, name+" ") {
			t.Errorf("no %s in\n%s", name, got)
		}
	}
}
