package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/go-chi/chi/v5"

	"github.com/Moccilabs/pacetion/internal/demo"
	"github.com/Moccilabs/pacetion/internal/platform/config"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/platform/version"
)

const demoPath = "/api/v1/demo"

// demoMode turns the mode on with these limits. The tests themselves are the proxy.
func demoMode(perAddress, maxActive int) func(*config.App) {
	return func(cfg *config.App) {
		cfg.Demo = &config.Demo{PerAddress: perAddress, MaxActive: maxActive, TrustedProxies: []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")}}
	}
}

// visitor is somebody in a demo of their own.
type visitor struct {
	*client
	slug, base string
}

func (i *instance) openDemo(t *testing.T) visitor {
	t.Helper()
	c := i.client(t)
	slug := c.post(demoPath, object{"timezone": "Asia/Jakarta"}).want(t, http.StatusCreated, "").body["workspace_slug"].(string)
	return visitor{c, slug, "/api/v1/workspaces/" + slug}
}

func (v visitor) list(path string) []map[string]any {
	v.t.Helper()
	return v.get(v.base+path).want(v.t, http.StatusOK, "").items(v.t)
}

// later moves everything about demos into the past.
func (i *instance) later(t *testing.T, interval string) {
	t.Helper()
	for _, statement := range []string{
		"UPDATE demos SET expires_at = expires_at - $1::text::interval, created_at = created_at - $1::text::interval",
		"UPDATE sessions SET expires_at = expires_at - $1::text::interval",
	} {
		i.exec(t, statement, interval)
	}
}

// E18-REQ-01: nothing of the demo is there unless somebody turns it on.
func TestDemoModeIsOff(t *testing.T) {
	t.Parallel()
	i, rafi := startWithWorkspace(t)
	stranger := i.client(t)
	stranger.post(demoPath, object{}).want(t, http.StatusNotFound, "not_found")
	rafi.post(demoPath, object{}).want(t, http.StatusNotFound, "not_found")
	rafi.get(demoPath).want(t, http.StatusNotFound, "not_found")
	if features := stranger.get("/api/v1/instance").body["features"].([]any); slices.Contains(features, any(featureDemo)) {
		t.Errorf("features = %v", features)
	}
	if i.app.demo != nil {
		t.Error("the demo is loaded")
	}
	if n := i.count(t, "SELECT count(*) FROM demos"); n != 0 {
		t.Errorf("%d demos", n)
	}
}

// E18-REQ-01
func TestDemoModeHasNoAccounts(t *testing.T) {
	t.Parallel()
	i := start(t, demoMode(10, 300))
	c := i.client(t)
	r := c.get("/api/v1/instance").want(t, http.StatusOK, "")
	if r.body["setup_required"] != false || !slices.Contains(r.body["features"].([]any), any(featureDemo)) {
		t.Errorf("instance = %s", r.raw)
	}
	for path, body := range map[string]object{
		"setup":                     setupBody("x"),
		"auth/register":             {"name": "Maya", "password": password},
		"auth/login":                {"email": "maya@company.com", "password": password},
		"auth/forgot-password":      {"email": "maya@company.com"},
		"auth/reset-password":       {"token": "x", "password": password},
		"auth/reset-password/check": {"token": "x"},
		"invites/lookup":            {"token": "x"},
	} {
		c.post("/api/v1/"+path, body).want(t, http.StatusForbidden, "demo_disabled")
	}
	if n := i.count(t, "SELECT count(*) FROM users") + i.count(t, "SELECT count(*) FROM instance_setup"); n != 0 {
		t.Errorf("%d accounts and setup tokens", n)
	}
}

// E18-REQ-01: a demo never starts where people work, and starts again where only demos are.
func TestDemoRefusesInstallationsWithAccounts(t *testing.T) {
	t.Parallel()
	again := func(i *instance) error {
		cfg := i.app.cfg
		demoMode(10, 300)(&cfg)
		a, err := newApp(t.Context(), cfg, slog.New(slog.DiscardHandler), false)
		if err == nil {
			a.close()
		}
		return err
	}
	used, _ := startWithAdmin(t)
	if err := again(used); err == nil || !strings.Contains(err.Error(), "already has real accounts") {
		t.Errorf("starting a demo with real accounts: %v", err)
	}
	demos := start(t, demoMode(10, 300))
	demos.openDemo(t)
	if err := again(demos); err != nil {
		t.Errorf("starting again: %v", err)
	}
}

// E18-REQ-02, E18-REQ-08
func TestOpenDemo(t *testing.T) {
	t.Parallel()
	i := start(t, demoMode(10, 300))
	c := i.client(t)
	c.get(demoPath).want(t, http.StatusUnauthorized, "unauthenticated")
	r := c.post(demoPath, object{"timezone": "Asia/Jakarta"}).want(t, http.StatusCreated, "")
	base := "/api/v1/workspaces/" + r.body["workspace_slug"].(string)
	c.get(base+"/projects/"+r.body["project"].(string)+"/work-items").want(t, http.StatusOK, "")
	// How fast it is, e2e/demo.spec.ts measures: this test shares the machine with all others.
	expires, err := time.Parse(time.RFC3339, r.body["expires_at"].(string))
	if left := time.Until(expires); err != nil || left > 24*time.Hour || left < 24*time.Hour-time.Minute {
		t.Errorf("the demo ends in %s (%v)", left, err)
	}
	if cookie := r.header.Get("Set-Cookie"); !strings.Contains(cookie, "Max-Age=86400") || !strings.Contains(cookie, "HttpOnly") {
		t.Errorf("cookie = %q", cookie)
	}
	// The same browser finds the same demo again, and learns how long it still has.
	if got := c.get(demoPath).want(t, http.StatusOK, "").body["expires_at"]; got != r.body["expires_at"] {
		t.Errorf("the demo ends at %v, and before that at %v", got, r.body["expires_at"])
	}
	mine := c.get("/api/v1/workspaces").want(t, http.StatusOK, "").items(t)
	if len(mine) != 1 || mine[0]["slug"] != r.body["workspace_slug"] || mine[0]["role"] != "member" || mine[0]["timezone"] != "Asia/Jakarta" {
		t.Errorf("workspaces = %v", mine)
	}
	me := c.get("/api/v1/me").want(t, http.StatusOK, "").body
	if !strings.HasSuffix(me["email"].(string), ".demo.invalid") || me["is_instance_admin"] != false || me["has_password"] != false {
		t.Errorf("the visitor = %v", me)
	}
	// The button in a tab from before the demo leads to the same one, and takes no other place.
	again := c.post(demoPath, object{}).want(t, http.StatusCreated, "")
	for _, field := range []string{"workspace_slug", "project", "expires_at"} {
		if again.body[field] != r.body[field] {
			t.Errorf("%s = %v, and before that %v", field, again.body[field], r.body[field])
		}
	}
	if cookie := again.header.Values("Set-Cookie"); len(cookie) != 0 {
		t.Errorf("the session changes: %q", cookie)
	}
	for _, table := range []string{"demos", "workspaces", "sessions"} {
		if n := i.count(t, "SELECT count(*) FROM "+table); n != 1 {
			t.Errorf("%d %s, want 1", n, table)
		}
	}
	// Once it has ended, the same button opens a new one.
	i.later(t, "24 hours")
	if later := c.post(demoPath, object{}).want(t, http.StatusCreated, ""); later.body["workspace_slug"] == r.body["workspace_slug"] || later.header.Get("Set-Cookie") == "" {
		t.Errorf("after a day: %s", later.raw)
	}
	// Whoever sends nonsense gets a demo in UTC.
	i.client(t).post(demoPath, object{"timezone": "../etc/passwd"}).want(t, http.StatusCreated, "")
}

// blockDemos lets nobody finish a demo until the returned function is called.
func (i *instance) blockDemos(t *testing.T) (release func()) {
	t.Helper()
	tx, err := i.owner.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(t.Context(), "LOCK TABLE work_items"); err != nil {
		t.Fatal(err)
	}
	release = sync.OnceFunc(func() { _ = tx.Rollback(context.Background()) })
	t.Cleanup(release)
	return release
}

// waitUntil fails the test when a query does not return the number in time.
func (i *instance) waitUntil(t *testing.T, query string, want int) {
	t.Helper()
	for deadline := time.Now().Add(time.Minute); ; time.Sleep(10 * time.Millisecond) {
		n := i.count(t, query)
		if n == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s = %d, want %d. Jobs: %s", query, n, want,
				i.text(t, "SELECT coalesce(string_agg(kind || ' ' || state || ' ' || coalesce(errors::text, ''), ', '), 'none') FROM river_job WHERE state <> 'completed'"))
		}
	}
}

// E18-REQ-07: whoever does not wait for the answer has had their demo, and nothing of it stays.
func TestVisitorsWhoDoNotWait(t *testing.T) {
	t.Parallel()
	i := start(t, demoMode(2, 300))
	release := i.blockDemos(t)
	for n := range 2 {
		ctx, hangUp := context.WithCancel(t.Context())
		answered := make(chan error, 1)
		go func() {
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, i.url+demoPath, strings.NewReader("{}"))
			if err == nil {
				req.Header.Set("Content-Type", "application/json")
				_, err = i.transport.RoundTrip(req)
			}
			answered <- err
		}()
		i.waitUntil(t, "SELECT count(*) FROM workspaces", n+1) // the preparation has begun
		hangUp()
		if err := <-answered; err == nil {
			t.Fatal("the visitor got an answer")
		}
		i.waitUntil(t, "SELECT count(*) FROM demos WHERE expires_at <= now()", n+1) // and has ended
	}
	c := i.client(t)
	c.post(demoPath, object{}).want(t, http.StatusTooManyRequests, "too_many_demos")
	release()
	c.do(http.MethodPost, demoPath, object{}, "X-Forwarded-For", "203.0.113.9").want(t, http.StatusCreated, "")

	// The job deletes everything, but does not forget that the address had its demos.
	worker := i.startWorker(t, nil)
	cleanup := func() {
		if _, err := worker.Insert(t.Context(), cleanupDemos{}, nil); err != nil {
			t.Fatal(err)
		}
	}
	cleanup()
	i.waitUntil(t, "SELECT count(*) FROM demos WHERE people = '{}'", 2)
	for table, want := range map[string]int{"workspaces": 1, "users": 7} {
		if n := i.count(t, "SELECT count(*) FROM "+table); n != want {
			t.Errorf("%d %s, want %d", n, table, want)
		}
	}
	i.client(t).post(demoPath, object{}).want(t, http.StatusTooManyRequests, "too_many_demos")
	i.exec(t, "UPDATE demos SET created_at = created_at - interval '1 hour'")
	cleanup()
	i.waitUntil(t, "SELECT count(*) FROM demos", 1)
	i.client(t).post(demoPath, object{}).want(t, http.StatusCreated, "")
}

// E18-REQ-02: the time that the server has for reading a request does not end the wait for a demo.
func TestSlowDemosAreNotCutOff(t *testing.T) {
	t.Parallel()
	i := start(t, demoMode(10, 300))
	server := httptest.NewUnstartedServer(i.app.handler())
	server.Config.ReadTimeout = 200 * time.Millisecond
	server.Start()
	defer server.Close()
	release := i.blockDemos(t)
	time.AfterFunc(time.Second, release)
	c := i.client(t)
	c.url = server.URL
	began := time.Now()
	c.post(demoPath, object{}).want(t, http.StatusCreated, "")
	if took := time.Since(began); took < time.Second {
		t.Errorf("the demo was there after %s, so this tests nothing", took)
	}
}

// E18-REQ-05: many demos that end together are deleted in small steps, while others go on working.
func TestManyDemosEndTogether(t *testing.T) {
	t.Parallel()
	const many, slowest = 20, 5 * time.Second
	i := start(t, demoMode(1000, 1000))
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for range many / 4 {
				i.client(t).post(demoPath, object{}).want(t, http.StatusCreated, "")
			}
		})
	}
	wg.Wait()
	i.later(t, "25 hours")
	v := i.openDemo(t)
	i.exec(t, "CREATE TABLE deletions (transaction xid8)")
	i.exec(t, `CREATE FUNCTION note_deletion() RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER AS
		$$ BEGIN INSERT INTO deletions VALUES (pg_current_xact_id()); RETURN NULL; END $$`)
	i.exec(t, "CREATE TRIGGER note_deletion AFTER DELETE ON workspaces FOR EACH ROW EXECUTE FUNCTION note_deletion()")

	worker := i.startWorker(t, nil)
	if _, err := worker.Insert(t.Context(), cleanupDemos{}, nil); err != nil {
		t.Fatal(err)
	}
	requests, longest := 0, time.Duration(0)
	timed := func(request func()) {
		began := time.Now()
		request()
		requests, longest = requests+1, max(longest, time.Since(began))
	}
	for deadline := time.Now().Add(2 * time.Minute); i.count(t, "SELECT count(*) FROM demos") > 1; {
		if time.Now().After(deadline) {
			t.Fatal("the demos stay")
		}
		timed(func() { v.list("/projects/WEB/work-items") })
		timed(func() {
			v.post(v.base+"/projects/WEB/work-items", object{"title": "Meanwhile"}).want(t, http.StatusCreated, "")
		})
	}
	if requests == 0 || longest > slowest {
		t.Errorf("the slowest of %d requests took %s", requests, longest)
	}
	if n := i.count(t, "SELECT count(DISTINCT transaction) FROM deletions"); n != many {
		t.Errorf("%d transactions deleted %d demos", n, many)
	}
}

// E18-REQ-02: every visitor of a crowd gets a demo or hears that there is no place, and nobody gets
// past the limits.
func TestManyVisitorsAtOnce(t *testing.T) {
	t.Parallel()
	const visitors, places = 50, 40
	i := start(t, demoMode(1000, places))
	var wg sync.WaitGroup
	statuses, slugs := make(chan int, visitors), make(chan any, visitors)
	for range visitors {
		c := i.client(t)
		wg.Go(func() {
			r := c.post(demoPath, object{})
			statuses <- r.status
			if r.status == http.StatusCreated {
				slugs <- r.body["workspace_slug"]
			}
		})
	}
	wg.Wait()
	close(statuses)
	close(slugs)
	got, different := map[int]int{}, map[any]bool{}
	for status := range statuses {
		got[status]++
	}
	for slug := range slugs {
		different[slug] = true
	}
	if got[http.StatusCreated] != places || got[http.StatusServiceUnavailable] != visitors-places || len(different) != places {
		t.Errorf("statuses = %v, with %d workspaces", got, len(different))
	}
	if n := i.count(t, "SELECT count(*) FROM workspaces"); n != places {
		t.Errorf("%d workspaces, want %d", n, places)
	}
}

// E18-REQ-03
func TestDemoExamples(t *testing.T) {
	t.Parallel()
	i := start(t, demoMode(10, 300))
	i.startWorker(t, nil)
	v := i.openDemo(t)
	place, err := time.LoadLocation("Asia/Jakarta")
	if err != nil {
		t.Fatal(err)
	}
	today := time.Now().In(place).Format(time.DateOnly)

	if projects := v.list("/projects"); len(projects) != 3 || projects[0]["identifier"] != "WEB" {
		t.Errorf("projects = %v", projects)
	}
	if people := v.list("/members"); len(people) != 7 {
		t.Errorf("%d people, want 7", len(people))
	}
	if labels := v.list("/labels?limit=100"); len(labels) < 5 {
		t.Errorf("%d labels", len(labels))
	}
	cycles := v.list("/projects/WEB/cycles?state=active")
	if len(cycles) != 1 || cycles[0]["starts_on"].(string) >= today || cycles[0]["ends_on"].(string) <= today {
		t.Fatalf("active cycles on %s: %v", today, cycles)
	}
	items := v.list("/projects/WEB/work-items?limit=100")
	statuses, late, soon := map[any]int{}, 0, 0
	for _, item := range items {
		statuses[item["status_id"]]++
		if due, _ := item["due_date"].(string); due < today {
			late++
		} else {
			soon++
		}
	}
	if len(items) < 10 || len(statuses) != 4 || late == 0 || soon == 0 {
		t.Errorf("%d work items in %d statuses, %d of them due before %s and %d after", len(items), len(statuses), late, today, soon)
	}
	if n := i.count(t, "SELECT count(*) FROM work_item_comments"); n < 5 {
		t.Errorf("%d comments", n)
	}

	// Everything that the examples need has been handled, and only the visitor heard of a little.
	team{instance: i}.settle(t)
	told := []string{}
	for _, n := range v.list("/inbox") {
		told = append(told, fmt.Sprint(n["reason"]))
	}
	if strings.Join(told, " ") != "mention comment" {
		t.Errorf("the visitor is told of %v", told)
	}
	if n := i.count(t, "SELECT count(*) FROM notifications"); n > 8 {
		t.Errorf("%d notifications in one demo", n)
	}
	if n := i.count(t, "SELECT count(*) FROM events WHERE import_id IS NOT NULL"); n != 0 {
		t.Errorf("%d examples say that they are from an import", n)
	}

	// The visitor can work with it like any member.
	item := items[0]
	v.do(http.MethodPatch, v.base+"/work-items/"+item["id"].(string), object{"version": item["version"], "title": "Changed"}).want(t, http.StatusOK, "")
	v.post(v.base+"/projects", object{"name": "Mine", "identifier": "MINE"}).want(t, http.StatusCreated, "")
	v.do(http.MethodPatch, v.base, object{"version": 1, "name": "Mine"}).want(t, http.StatusForbidden, "forbidden")
}

// E18-REQ-04, INV-1
func TestDemosAreApart(t *testing.T) {
	t.Parallel()
	i := start(t, demoMode(10, 300))
	i.startWorker(t, nil)
	a, b := i.openDemo(t), i.openDemo(t)
	team{instance: i}.settle(t)

	project := a.list("/projects")[0]["id"].(string)
	item := a.list("/projects/WEB/work-items")[0]
	id := item["id"].(string)
	cycle := a.list("/projects/WEB/cycles")[0]["id"].(string)
	notification := a.list("/inbox")[0]["id"].(string)
	comment := i.text(t, "SELECT c.id::text FROM work_item_comments c JOIN workspaces w ON w.id = c.workspace_id WHERE w.slug = '"+a.slug+"' LIMIT 1")

	b.get(a.base).want(t, http.StatusNotFound, "not_found")
	b.get(a.base+"/projects/WEB/work-items").want(t, http.StatusNotFound, "not_found")
	b.get(a.base+"/events").want(t, http.StatusNotFound, "not_found")
	for _, path := range []string{
		"/projects/" + project, "/projects/" + project + "/work-items", "/projects/" + project + "/overview", "/projects/WEB/cycles/" + cycle, "/projects/WEB/cycles/" + cycle + "/progress",
		"/work-items/" + id, "/work-items/" + id + "/details", "/work-items/" + id + "/activity", "/work-items/" + id + "/subscription", "/documents/work_item/" + id, "/inbox/" + notification,
	} {
		a.get(a.base+path).want(t, http.StatusOK, "")
		b.get(b.base+path).want(t, http.StatusNotFound, "not_found")
	}
	b.do(http.MethodPatch, b.base+"/work-items/"+id, object{"version": item["version"], "title": "Taken"}).want(t, http.StatusNotFound, "not_found")
	b.post(b.base+"/work-items/"+id+"/comments", object{"body": "Hello"}).want(t, http.StatusNotFound, "not_found")
	b.do(http.MethodDelete, b.base+"/comments/"+comment, nil).want(t, http.StatusNotFound, "not_found")
	for _, person := range b.list("/members") {
		if email := person["email"].(string); !strings.HasSuffix(email, "@"+b.slug+".demo.invalid") {
			t.Errorf("%s belongs to another demo", email)
		}
	}
}

// E18-REQ-05: after 24 hours a visitor is out at once, and as soon as a worker runs, everything is gone,
// however long that takes.
func TestDemosEnd(t *testing.T) {
	t.Parallel()
	i := start(t, demoMode(10, 300))
	old := i.openDemo(t)
	i.later(t, "23 hours 59 minutes")
	old.get("/api/v1/me").want(t, http.StatusOK, "")
	i.later(t, "1 minute")
	for _, path := range []string{"/api/v1/me", demoPath, old.base, old.base + "/projects/WEB/work-items"} {
		old.get(path).want(t, http.StatusUnauthorized, "unauthenticated")
	}

	// Nobody can upload a file in a demo, but an operation of a later version may store one.
	oldID := i.text(t, "SELECT id::text FROM demos")
	folder := filepath.Join(i.app.cfg.DataDir, "files", oldID)
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "00000000-0000-0000-0000-000000000001"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	i.later(t, "72 hours") // while no worker was running
	young := i.openDemo(t)
	before := i.count(t, "SELECT count(*) FROM events WHERE workspace_id::text <> $1", oldID)

	worker := i.startWorker(t, nil)
	if _, err := worker.Insert(t.Context(), cleanupDemos{}, nil); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(time.Minute); i.count(t, "SELECT count(*) FROM demos") > 1 || len(i.onDisk(t)) > 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the demo stays: %s", i.text(t, "SELECT string_agg(kind || ' ' || state || ' ' || coalesce(errors::text, ''), ', ') FROM river_job WHERE state <> 'completed'"))
		}
	}
	for table, want := range map[string]int{"workspaces": 1, "users": 7, "sessions": 1, "memberships": 7, "projects": 3} {
		if n := i.count(t, "SELECT count(*) FROM "+table); n != want {
			t.Errorf("%d %s, want %d", n, table, want)
		}
	}
	if n := i.count(t, "SELECT count(*) FROM events WHERE workspace_id::text = $1", oldID); n != 0 {
		t.Errorf("%d events of the old demo", n)
	}
	if n := i.count(t, "SELECT count(*) FROM events"); n != before {
		t.Errorf("%d events of the other demo, want %d", n, before)
	}
	young.get(young.base).want(t, http.StatusOK, "")
}

// cleanupDemos is what the schedule queues every minute.
type cleanupDemos struct{}

func (cleanupDemos) Kind() string { return "demo.cleanup" }

// E18-REQ-05: a demo that could not be prepared leaves nothing behind for long, and does not count.
func TestFailedDemosLeaveNothing(t *testing.T) {
	t.Parallel()
	i := start(t, demoMode(1, 300))
	i.exec(t, "ALTER TABLE work_item_comments RENAME TO broken")
	c := i.client(t)
	c.post(demoPath, object{}).want(t, http.StatusInternalServerError, "internal_error")
	i.exec(t, "ALTER TABLE broken RENAME TO work_item_comments")
	if n := i.count(t, "SELECT count(*) FROM demos WHERE expires_at <= now() AND address_hash IS NULL"); n != 1 {
		t.Errorf("%d demos have ended without counting, want 1", n)
	}
	worker := i.startWorker(t, nil)
	if _, err := worker.Insert(t.Context(), cleanupDemos{}, nil); err != nil {
		t.Fatal(err)
	}
	i.waitUntil(t, "SELECT count(*) FROM demos", 0)
	for _, table := range []string{"demos", "workspaces", "users", "sessions", "events"} {
		if n := i.count(t, "SELECT count(*) FROM "+table); n != 0 {
			t.Errorf("%d %s are left", n, table)
		}
	}
	c.post(demoPath, object{}).want(t, http.StatusCreated, "")
}

// E18-REQ-07
func TestDemoLimits(t *testing.T) {
	t.Parallel()
	i := start(t, demoMode(3, 5))
	open := func(address string) response {
		return i.client(t).do(http.MethodPost, demoPath, object{}, "X-Forwarded-For", address)
	}
	retryAfter := func(r response, least, most int, text string) {
		t.Helper()
		seconds, err := strconv.Atoi(r.header.Get("Retry-After"))
		if err != nil || seconds < least || seconds > most || !strings.Contains(r.body["detail"].(string), text) {
			t.Errorf("Retry-After %q with the message %q", r.header.Get("Retry-After"), r.body["detail"])
		}
	}
	const office = "203.0.113.9"
	for range 3 {
		open(office).want(t, http.StatusCreated, "")
	}
	i.exec(t, "UPDATE demos SET created_at = created_at - interval '40 minutes'")
	retryAfter(open(office).want(t, http.StatusTooManyRequests, "too_many_demos"), 1141, 1200, "Try again in 20 minutes")
	if n := i.count(t, "SELECT count(*) FROM demos WHERE position($1::bytea IN address_hash) > 0", []byte(office)); n != 0 {
		t.Error("the database stores the address")
	}

	// Others can still come, until all places are taken.
	open("2001:db8:1:2::1").want(t, http.StatusCreated, "")
	i.exec(t, "UPDATE demos SET expires_at = expires_at - interval '21 hours'")
	open("2001:db8:1:2::2").want(t, http.StatusCreated, "")
	retryAfter(open("198.51.100.1").want(t, http.StatusServiceUnavailable, "demos_full"), 3*3600-60, 3*3600, "Try again in 3 hours")

	// An hour later the addresses are forgotten, and demos that have ended make room.
	i.later(t, "4 hours")
	open(office).want(t, http.StatusCreated, "")
	if n := i.count(t, "SELECT count(*) FROM demos WHERE address_hash IS NOT NULL"); n != 1 {
		t.Errorf("%d addresses are kept, want 1", n)
	}
}

// operations returns every operation that an app has, also those that the description of the API
// leaves out.
func (a *app) operations() map[string]huma.Operation {
	found := map[string]huma.Operation{}
	httpapi.NewAPI(chi.NewRouter(), func(api huma.API) {
		group := huma.NewGroup(api)
		group.UseSimpleModifier(func(op *huma.Operation) { found[op.OperationID] = *op })
		a.register(group)
	})
	return found
}

// E18-REQ-06: every operation of the API is either there in a demo or turned off, and somebody has
// decided which.
func TestEveryOperationIsDecidedForTheDemo(t *testing.T) {
	t.Parallel()
	a := &app{}
	if newPaidParts != nil {
		var err error
		if a.paid, err = newPaidParts(paidDeps{log: slog.New(slog.DiscardHandler)}); err != nil {
			t.Fatal(err)
		}
	}
	all := a.operations()
	if len(all) < 100 {
		t.Fatalf("found only %d operations", len(all))
	}
	for _, name := range slices.Sorted(maps.Keys(all)) {
		if _, decided := demo.Operations[name]; !decided {
			t.Errorf("nobody has decided whether visitors of a public demo may use the operation %q (%s %s).\n"+
				"\tAdd it to Operations in internal/demo/operations.go: true if a visitor may use it, false if the demo refuses it. The comment there says what to refuse.\n"+
				"\tIf it is false, also hide its controls in the web app: useDemo in web/src/demo.ts tells them about the mode.",
				name, all[name].Method, all[name].Path)
		}
	}
	for name := range demo.Operations {
		// Only the build with everything knows every name, and this one only where licenses are sold.
		if _, exists := all[name]; !exists && newPaidParts != nil && !strings.HasPrefix(name, "probe-paid-") && name != "receive-payment-report" && name != "receive-billing-report" {
			t.Errorf("internal/demo/operations.go decides about the operation %q, which does not exist (any more)", name)
		}
	}
}

// E18-REQ-06: what is turned off answers the same to everyone, also to the visitor of a demo with a
// role that would allow it.
func TestDemoRefusesWhatIsTurnedOff(t *testing.T) {
	t.Parallel()
	i := start(t, demoMode(10, 300))
	v := i.openDemo(t)
	i.exec(t, "UPDATE memberships SET role = 'owner'")
	parameter := regexp.MustCompile(`\{[^}]*\}`)
	refused := 0
	for name, op := range i.app.operations() {
		if demo.Operations[name] {
			continue
		}
		refused++
		path := strings.Replace(op.Path, "{slug}", v.slug, 1)
		path = httpapi.Prefix + strings.TrimPrefix(parameter.ReplaceAllString(path, "00000000-0000-0000-0000-000000000001"), httpapi.Prefix)
		for _, c := range []*client{v.client, i.client(t)} {
			r := c.do(op.Method, path, nil)
			if r.status != http.StatusForbidden || r.code() != "demo_disabled" || !strings.Contains(r.raw, "Install Pacetion") {
				t.Errorf("%s: %s %s answers %d %s", name, op.Method, path, r.status, r.raw)
			}
		}
	}
	if refused < 30 {
		t.Errorf("only %d operations are turned off", refused)
	}
}

// E18-REQ-01: `serve` needs no setup in demo mode, and says nothing of a token.
func TestServeDemo(t *testing.T) {
	t.Parallel()
	i := start(t, demoMode(10, 300))
	var log strings.Builder
	read, write := io.Pipe()
	done := make(chan struct{})
	go func() { defer close(done); _, _ = io.Copy(&log, read) }()
	i.app.log = slog.New(slog.NewTextHandler(write, nil))
	i.app.cfg.ListenAddr = "127.0.0.1:0"
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if err := i.app.serve(ctx); err != nil {
		t.Fatal(err)
	}
	write.Close()
	<-done
	if text := log.String(); !strings.Contains(text, version.Version) || strings.Contains(text, "token") {
		t.Errorf("the log says %s", text)
	}
}
