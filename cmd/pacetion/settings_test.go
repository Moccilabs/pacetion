package main

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

func (c *client) save(version int, change object) response {
	c.t.Helper()
	change["version"] = version
	return c.do(http.MethodPatch, acme, change)
}

// changesOf returns the changes in the only event of the type.
func (i *instance) changesOf(t *testing.T, eventType string) (changes map[string]map[string]any) {
	t.Helper()
	if err := json.Unmarshal([]byte(i.text(t, "SELECT changes::text FROM events WHERE type = '"+eventType+"'")), &changes); err != nil {
		t.Fatal(err)
	}
	return changes
}

// E01-REQ-24
func TestWorkspaceSettings(t *testing.T) {
	t.Parallel()
	i, rafi := startWithWorkspace(t)
	priya := i.addMember(t, rafi, "priya@company.com", "admin")
	maya := i.addMember(t, rafi, "maya@company.com", "member")
	ben := i.addMember(t, rafi, "ben@agency.co", "guest")
	fresh := maya.get(acme).want(t, http.StatusOK, "").body
	if fresh["timezone"] != "UTC" || fresh["week_start"] != "monday" || fresh["description"] != "" || fresh["version"] != 1.0 {
		t.Errorf("a new workspace starts with %v", fresh)
	}

	change := object{"name": " Acme Corp ", "description": "We build\nthings. ", "timezone": "Asia/Jakarta", "week_start": "sunday"}
	saved := priya.save(1, change).want(t, http.StatusOK, "")
	for _, c := range []*client{rafi, maya, ben} {
		got := c.get(acme).want(t, http.StatusOK, "").body
		if got["name"] != "Acme Corp" || got["description"] != "We build\nthings." || got["timezone"] != "Asia/Jakarta" || got["week_start"] != "sunday" ||
			got["version"] != saved.body["version"] {
			t.Errorf("a member sees %v", got)
		}
	}
	changes := i.changesOf(t, "workspace.updated")
	if len(changes) != 4 || changes["name"]["old"] != "Acme" || changes["name"]["new"] != "Acme Corp" {
		t.Errorf("the event says %v", changes)
	}
	// Someone who holds an invite sees the description too.
	if found := i.client(t).lookUp(rafi.joinToken()).want(t, http.StatusOK, ""); found.body["workspace_description"] != "We build\nthings." {
		t.Errorf("the invite shows %s", found.raw)
	}

	for _, c := range []*client{maya, ben} {
		c.save(2, object{"name": "Mine"}).want(t, http.StatusForbidden, "forbidden")
	}
	for name, change := range map[string]object{
		"empty name": {"name": "  "}, "long name": {"name": strings.Repeat("a", 81)}, "long description": {"description": strings.Repeat("a", 161)},
		"control character": {"description": "a\x00b"}, "unknown timezone": {"timezone": "Asia/Atlantis"}, "no timezone": {"timezone": ""},
		"week start": {"week_start": "friday"}, "malformed URL": {"slug": "Acme Corp"}, "reserved URL": {"slug": "settings"},
	} {
		if r := rafi.save(2, change); r.status != http.StatusUnprocessableEntity {
			t.Errorf("%s = %d %s", name, r.status, r.raw)
		}
	}
	rafi.do(http.MethodPatch, acme, object{"name": "No version"}).want(t, http.StatusUnprocessableEntity, "validation_failed")
	// Saving what is there already changes nothing.
	if r := rafi.save(2, object{"name": "Acme Corp"}).want(t, http.StatusOK, ""); r.body["version"] != 2.0 {
		t.Errorf("version = %v", r.body["version"])
	}
	i.wantEvent(t, "workspace.updated", fresh["id"])
}

// E01-REQ-24
func TestChangeTheWorkspaceURL(t *testing.T) {
	t.Parallel()
	i, rafi := startWithWorkspace(t)
	maya := i.addMember(t, rafi, "maya@company.com", "member")
	eve := i.addUser(t, "eve@example.com")
	eve.post("/api/v1/workspaces", object{"name": "Beta", "slug": "beta"}).want(t, http.StatusCreated, "")
	rafi.save(1, object{"slug": "beta", "name": "Beta"}).want(t, http.StatusConflict, "slug_taken")

	if r := rafi.save(1, object{"slug": "acme-corp"}).want(t, http.StatusOK, ""); r.body["slug"] != "acme-corp" || r.body["name"] != "Acme" {
		t.Errorf("saved %s", r.raw)
	}
	maya.get("/api/v1/workspaces/acme-corp").want(t, http.StatusOK, "")
	maya.get(acme).want(t, http.StatusNotFound, "not_found")
	// A later release may reserve the name of a workspace. It stays there, but nobody can choose the name.
	i.exec(t, "UPDATE workspaces SET slug = 'billing' WHERE slug = 'acme-corp'")
	maya.get("/api/v1/workspaces/billing").want(t, http.StatusOK, "")
	rafi.do(http.MethodPatch, "/api/v1/workspaces/billing", object{"name": "Acme Inc", "slug": "billing", "version": 2}).want(t, http.StatusOK, "")
	rafi.do(http.MethodPatch, "/api/v1/workspaces/billing", object{"slug": "docs", "version": 3}).want(t, http.StatusUnprocessableEntity, "validation_failed")
	eve.get("/api/v1/workspaces/billing").want(t, http.StatusNotFound, "not_found")
	// Nobody waits for an old URL.
	eve.post("/api/v1/workspaces", object{"name": "Acme", "slug": "acme"}).want(t, http.StatusCreated, "")
}

// E01-REQ-25
func TestSettingsConflict(t *testing.T) {
	t.Parallel()
	i, rafi := startWithWorkspace(t)
	priya := i.addMember(t, rafi, "priya@company.com", "admin")
	rafi.save(1, object{"name": "Acme One"}).want(t, http.StatusOK, "")
	// It does not matter that the two changed different fields.
	priya.save(1, object{"description": "Two"}).want(t, http.StatusConflict, "version_conflict")
	if r := priya.get(acme); r.body["name"] != "Acme One" || r.body["description"] != "" {
		t.Errorf("after the refused change: %s", r.raw)
	}

	got := parallel(
		func() response { return rafi.save(2, object{"name": "Rafi's"}) },
		func() response { return priya.save(2, object{"name": "Priya's"}) },
	)
	if got[http.StatusOK] != 1 || got[http.StatusConflict] != 1 {
		t.Errorf("two changes at once: %v", got)
	}
	if r := rafi.get(acme); r.body["version"] != 3.0 {
		t.Errorf("version = %v", r.body["version"])
	}
}

func TestCreateWorkspaceWithATimezone(t *testing.T) {
	t.Parallel()
	_, rafi := startWithAdmin(t)
	r := rafi.post("/api/v1/workspaces", object{"name": "Acme", "slug": "acme", "timezone": "Asia/Jakarta"}).want(t, http.StatusCreated, "")
	if r.body["timezone"] != "Asia/Jakarta" || r.body["week_start"] != "monday" {
		t.Errorf("created %s", r.raw)
	}
	// The browser sends it, so the user could do nothing about an error.
	if r := rafi.post("/api/v1/workspaces", object{"name": "Two", "slug": "two", "timezone": "Mars/Base"}).want(t, http.StatusCreated, ""); r.body["timezone"] != "UTC" {
		t.Errorf("created %s", r.raw)
	}
}

// E01-REQ-31
func TestTransferOwnership(t *testing.T) {
	t.Parallel()
	i, rafi := startWithWorkspace(t)
	priya := i.addMember(t, rafi, "priya@company.com", "admin")
	i.addMember(t, rafi, "maya@company.com", "member")
	to := func(m map[string]any) object { return object{"user_id": m["user_id"]} }
	ownerInvite := tokenOf(t, rafi.invite("new@company.com", "owner")["url"])

	priya.post(acme+"/transfer", to(rafi.member("maya@company.com"))).want(t, http.StatusForbidden, "forbidden")
	rafi.post(acme+"/transfer", to(rafi.member("rafi@company.com"))).want(t, http.StatusUnprocessableEntity, "validation_failed")
	rafi.post(acme+"/transfer", object{"user_id": "0197a0a0-0000-7000-8000-000000000000"}).want(t, http.StatusNotFound, "not_found")

	rafi.post(acme+"/transfer", to(rafi.member("priya@company.com"))).want(t, http.StatusNoContent, "")
	if was, is := i.roleOf(t, "rafi@company.com"), i.roleOf(t, "priya@company.com"); was != "admin" || is != "owner" {
		t.Errorf("rafi is %s and priya is %s", was, is)
	}
	for _, email := range []string{"rafi@company.com", "priya@company.com"} {
		i.wantEvent(t, "member.role_changed", priya.member(email)["user_id"])
	}
	// The former owner could see the links of invites for owners.
	i.client(t).lookUp(ownerInvite).want(t, http.StatusGone, "invite_invalid")
	rafi.post(acme+"/transfer", to(rafi.member("maya@company.com"))).want(t, http.StatusForbidden, "forbidden")

	// Two owners who hand over at once leave the workspace with an owner.
	priya.setRole(priya.member("rafi@company.com"), "owner").want(t, http.StatusNoContent, "")
	rafiAsMember, priyaAsMember := rafi.member("rafi@company.com"), rafi.member("priya@company.com")
	got := parallel(
		func() response { return rafi.post(acme+"/transfer", to(priyaAsMember)) },
		func() response { return priya.post(acme+"/transfer", to(rafiAsMember)) },
	)
	if got[http.StatusNoContent] != 2 { // the second one gives the role straight back
		t.Errorf("two transfers at once: %v", got)
	}
	if n := i.count(t, "SELECT count(*) FROM memberships WHERE role = 'owner'"); n != 1 {
		t.Errorf("%d owners", n)
	}
}

// E01-REQ-31
func TestDeleteWorkspace(t *testing.T) {
	t.Parallel()
	i, rafi := startWithWorkspace(t)
	id := rafi.get(acme).body["id"]
	priya := i.addMember(t, rafi, "priya@company.com", "admin")
	maya := i.addMember(t, rafi, "maya@company.com", "member")
	maya.post("/api/v1/workspaces", object{"name": "Beta", "slug": "beta"}).want(t, http.StatusCreated, "")
	invite, join := tokenOf(t, rafi.invite("new@company.com", "member")["url"]), rafi.joinToken()

	for _, c := range []*client{priya, maya} {
		c.post(acme+"/archive", object{"name": "Acme"}).want(t, http.StatusForbidden, "forbidden")
	}
	for _, name := range []string{"", "acme", "Acm", "Beta"} {
		rafi.post(acme+"/archive", object{"name": name}).want(t, http.StatusUnprocessableEntity, "validation_failed")
	}
	rafi.get(acme).want(t, http.StatusOK, "")
	rafi.post(acme+"/archive", object{"name": "Acme"}).want(t, http.StatusNoContent, "")
	i.wantEvent(t, "workspace.archived", id)

	for _, c := range []*client{rafi, priya, maya} {
		for _, path := range []string{"", "/members", "/invites"} {
			c.get(acme+path).want(t, http.StatusNotFound, "not_found")
		}
		if c.get("/api/v1/workspaces").want(t, http.StatusOK, ""); strings.Contains(c.get("/api/v1/workspaces").raw, `"acme"`) {
			t.Error("the workspace is still listed")
		}
	}
	rafi.post(acme+"/archive", object{"name": "Acme"}).want(t, http.StatusNotFound, "not_found")
	maya.get("/api/v1/workspaces/beta").want(t, http.StatusOK, "")

	for name, token := range map[string]string{"invite": invite, "join": join} {
		i.client(t).lookUp(token).want(t, http.StatusGone, "invite_invalid")
		i.addUser(t, name+"@example.com").accept(token).want(t, http.StatusGone, "invite_invalid")
	}
	if n := i.count(t, "SELECT count(*) FROM memberships"); n != 4 {
		t.Errorf("%d memberships, want 4", n)
	}
	// The workspace may come back, so its URL is not free.
	rafi.post("/api/v1/workspaces", object{"name": "Acme", "slug": "acme"}).want(t, http.StatusConflict, "slug_taken")
}

// E01-REQ-31: requests that started before the deletion change nothing.
func TestDeleteWhileOthersWork(t *testing.T) {
	t.Parallel()
	i, rafi := startWithWorkspace(t)
	priya := i.addMember(t, rafi, "priya@company.com", "admin")
	got := parallel(
		func() response { return rafi.post(acme+"/archive", object{"name": "Acme"}) },
		func() response { return rafi.post(acme+"/archive", object{"name": "Acme"}) },
		func() response { return priya.save(1, object{"description": "Hello"}) },
		func() response { return priya.post(acme+"/invites", invitesBody("new@company.com", "member")) },
	)
	if got[http.StatusNoContent] != 1 || got[http.StatusOK]+got[http.StatusCreated]+got[http.StatusNotFound] != 3 {
		t.Errorf("answers: %v", got)
	}
}

// E01-REQ-31: the deletion lands after the link was checked, and before the workspace is read again.
func TestDeleteWhileSomeoneJoins(t *testing.T) {
	t.Parallel()
	i, rafi := startWithWorkspace(t)
	token := rafi.joinToken()
	jon := i.addUser(t, "jon@company.com")
	tx, err := i.owner.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if _, err := tx.Exec(t.Context(), "SELECT FROM join_links FOR UPDATE"); err != nil {
		t.Fatal(err)
	}
	answer := make(chan response, 1)
	go func() { answer <- jon.accept(token) }()
	for deadline := time.Now().Add(10 * time.Second); i.count(t, "SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND cardinality(pg_blocking_pids(pid)) > 0") == 0; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("nobody waits for the join link")
		}
	}
	if _, err := tx.Exec(t.Context(), "UPDATE workspaces SET archived_at = now()"); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	(<-answer).want(t, http.StatusGone, "invite_invalid")
	if n := i.count(t, "SELECT count(*) FROM memberships"); n != 1 {
		t.Errorf("%d memberships, want 1", n)
	}
}

// command runs a command against the instance, with its configuration.
func (i *instance) command(t *testing.T, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	log := slog.Default()
	defer slog.SetDefault(log)
	for name, value := range map[string]string{
		"PACETION_BASE_URL": i.url, "PACETION_DATABASE_URL": i.app.cfg.DatabaseURL,
		"PACETION_SECRET_KEY": secretKey, "PACETION_INTERNAL_SECRET": secretKey,
		"PACETION_SMTP_URL": "", "PACETION_MAIL_FROM": "", "PACETION_LOG_LEVEL": "",
	} {
		t.Setenv(name, value)
	}
	var out, problems bytes.Buffer
	err = run(t.Context(), args, &out, &problems)
	return out.String(), problems.String(), err
}

// E01-REQ-31
func TestRestoreWorkspace(t *testing.T) {
	i, rafi := startWithWorkspace(t)
	id := rafi.get(acme).body["id"]
	maya := i.addMember(t, rafi, "maya@company.com", "member")
	if _, _, err := i.command(t, "restore-workspace", "acme"); err == nil {
		t.Error("restored a workspace that is not deleted")
	}
	if _, _, err := i.command(t, "restore-workspace", "nobody"); err == nil {
		t.Error("restored a workspace that does not exist")
	}

	rafi.post(acme+"/archive", object{"name": "Acme"}).want(t, http.StatusNoContent, "")
	i.exec(t, "UPDATE workspaces SET archived_at = now() - interval '89 days 23 hours'")
	out, _, err := i.command(t, "restore-workspace", "acme")
	if err != nil || !strings.Contains(out, i.url+"/acme") {
		t.Fatalf("restore-workspace says %q (%v)", out, err)
	}
	if r := maya.get(acme).want(t, http.StatusOK, ""); r.body["role"] != "member" {
		t.Errorf("maya is %v", r.body["role"])
	}
	if i.roleOf(t, "rafi@company.com") != "owner" {
		t.Error("the owner is gone")
	}
	i.wantEvent(t, "workspace.restored", id)

	i.exec(t, "UPDATE workspaces SET archived_at = now() - interval '90 days'")
	if _, _, err := i.command(t, "restore-workspace", "acme"); err == nil || !strings.Contains(err.Error(), "90 days") {
		t.Errorf("restoring after 90 days: %v", err)
	}
	rafi.get(acme).want(t, http.StatusNotFound, "not_found")
}

// E01-REQ-31: the daily job deletes everything that belongs to the workspace.
func TestPurge(t *testing.T) {
	t.Parallel()
	i, rafi := startWithWorkspace(t)
	for _, slug := range []string{"recent", "active"} {
		rafi.post("/api/v1/workspaces", object{"name": slug, "slug": slug}).want(t, http.StatusCreated, "")
	}
	i.addMember(t, rafi, "maya@company.com", "member")
	rafi.invite("new@company.com", "member")
	rafi.joinToken()
	rafi.createProject("WEB", object{"lead_id": rafi.member("maya@company.com")["user_id"], "visibility": "private"})
	rafi.post(labels, object{"group": "type", "name": "Bug", "color": "chart-1"}).want(t, http.StatusCreated, "")
	// One event that another one caused: the foreign key between events must not block.
	i.exec(t, `INSERT INTO events (id, workspace_id, type, subject_type, subject_id, cause_id, depth)
		SELECT gen_random_uuid(), workspace_id, 'test.happened', 'test', id, id, 1 FROM events WHERE type = 'workspace.created'`)
	id := i.text(t, "SELECT id::text FROM workspaces WHERE slug = 'acme'")
	i.exec(t, "UPDATE workspaces SET archived_at = now() - interval '90 days' WHERE slug = 'acme'")
	i.exec(t, "UPDATE workspaces SET archived_at = now() - interval '89 days' WHERE slug = 'recent'")

	i.work(t, nil, "workspace.purge")

	rows, err := i.owner.Query(t.Context(), "SELECT table_name FROM information_schema.columns WHERE table_schema = 'public' AND column_name = 'workspace_id'")
	if err != nil {
		t.Fatal(err)
	}
	var tables []string
	for rows.Next() {
		var table string
		if err := rows.Scan(&table); err != nil {
			t.Fatal(err)
		}
		tables = append(tables, table)
	}
	if !slices.Contains(tables, "memberships") || !slices.Contains(tables, "events") || !slices.Contains(tables, "project_members") {
		t.Fatalf("tables = %v", tables)
	}
	for _, table := range tables {
		if n := i.count(t, "SELECT count(*) FROM "+table+" WHERE workspace_id::text = $1", id); n != 0 {
			t.Errorf("%d rows of the workspace left in %s", n, table)
		}
	}
	if n := i.count(t, "SELECT count(*) FROM workspaces"); n != 2 {
		t.Errorf("%d workspaces left, want 2", n)
	}
	if n := i.count(t, "SELECT count(*) FROM memberships"); n != 2 {
		t.Errorf("%d memberships left in the other workspaces, want 2", n)
	}
	if n := i.count(t, "SELECT count(*) FROM users"); n != 2 {
		t.Errorf("%d accounts left, want 2", n)
	}
	rafi.get("/api/v1/workspaces/active").want(t, http.StatusOK, "")
	// Now the URL is free again.
	rafi.post("/api/v1/workspaces", object{"name": "Acme", "slug": "acme"}).want(t, http.StatusCreated, "")
}
