package main

import (
	"bytes"
	"context"
	"crypto/rsa"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/integration/github/githubtest"
	"github.com/Moccilabs/pacetion/internal/platform/config"
	"github.com/Moccilabs/pacetion/internal/platform/event"
	"github.com/Moccilabs/pacetion/internal/platform/webhook"
)

const (
	gitHub       = acme + "/integrations/github"
	appID        = "123456"
	installation = 7001
	gitHubSecret = "a webhook secret that nobody may see"
)

var webRepository = githubtest.Repository{ID: 1, FullName: "acme-labs/web", DefaultBranch: "main"}

// octo is a team with the project WEB, and a GitHub that has an app for it.
type octo struct {
	team
	fake *githubtest.Server
	app  *githubtest.App
	key  string
	// hook is the address for webhooks, once there is a connection.
	hook string
}

// The keys take long to make, so all tests share one.
var gitHubKey = sync.OnceValues(func() (string, *rsa.PublicKey) { return githubtest.NewKey() })

func startOcto(t *testing.T, options ...func(*config.App)) octo {
	t.Helper()
	o, withGitHub := newOcto(t)
	o.team = startTeam(t, append(options, withGitHub)...)
	o.rafi.createProject("WEB")
	return o
}

// newOcto starts only the GitHub, and returns what makes an app use it.
func newOcto(t *testing.T) (octo, func(*config.App)) {
	t.Helper()
	fake := &githubtest.Server{}
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)
	address, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	key, public := gitHubKey()
	app := &githubtest.App{Slug: "pacetion-acme", Key: public, Installations: map[int64]*githubtest.Installation{
		installation: {Account: "acme-labs", Repositories: []githubtest.Repository{webRepository}},
	}}
	fake.Add(appID, app)
	return octo{fake: fake, app: app, key: key}, func(cfg *config.App) { cfg.GitHubAPI = address }
}

func (o *octo) credentials(version any) object {
	return object{"app_id": appID, "private_key": o.key, "webhook_secret": gitHubSecret, "version": version}
}

// save stores the app and returns the state that GitHub gets.
func (o *octo) save(t *testing.T, c *client) string {
	t.Helper()
	draft := c.put(gitHub, nil).want(t, http.StatusOK, "").body
	o.hook = strings.TrimPrefix(draft["webhook_url"].(string), o.url)
	saved := c.put(gitHub+"/app", o.credentials(draft["version"])).want(t, http.StatusOK, "").body
	install, err := url.Parse(saved["install_url"].(string))
	if err != nil || install.Host != "github.com" || install.Path != "/apps/pacetion-acme/installations/new" {
		t.Fatalf("the page for installing is %v (%v)", saved["install_url"], err)
	}
	return install.Query().Get("state")
}

// connect connects Acme and gives acme-labs/web the project WEB. It needs a worker afterwards.
func (o *octo) connect(t *testing.T) {
	t.Helper()
	state := o.save(t, o.rafi)
	o.rafi.post(gitHub+"/installation", object{"installation_id": installation, "state": state}).want(t, http.StatusOK, "")
	o.synced(t)
	o.give(t, "acme-labs/web", o.projectID(t, "WEB"))
}

// startConnected returns a team whose project follows a repository, and runs background jobs.
func startConnected(t *testing.T) octo {
	t.Helper()
	o := startOcto(t)
	o.startWorker(t, nil)
	o.connect(t)
	return o
}

// synced waits until the repositories are loaded.
func (o *octo) synced(t *testing.T) {
	t.Helper()
	o.waitFor(t, "SELECT count(*) FROM river_job WHERE kind = 'github.sync' AND state NOT IN ('completed', 'cancelled', 'discarded')")
}

func (o *octo) projectID(t *testing.T, identifier string) string {
	t.Helper()
	return o.rafi.get(projects+"/"+identifier).want(t, http.StatusOK, "").body["id"].(string)
}

func (o *octo) repository(t *testing.T, name string) map[string]any {
	t.Helper()
	for cursor := ""; ; {
		page := o.rafi.get(gitHub+"/repositories?limit=100&cursor="+cursor).want(t, http.StatusOK, "")
		for _, r := range page.items(t) {
			if r["full_name"] == name {
				return r
			}
		}
		next, more := page.body["next_cursor"].(string)
		if !more {
			t.Fatalf("no repository %s", name)
		}
		cursor = next
	}
}

func (o *octo) give(t *testing.T, repository string, projectID any) {
	t.Helper()
	r := o.repository(t, repository)
	o.rafi.patch(gitHub+"/repositories/"+r["id"].(string), object{"project_id": projectID, "version": r["version"]}).want(t, http.StatusOK, "")
}

// post sends a webhook the way GitHub does.
func (i *instance) post(t *testing.T, path, event, id, signature string, body []byte) response {
	t.Helper()
	c := i.client(t)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, i.url+path, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-GitHub-Event", event)
	req.Header.Set("X-GitHub-Delivery", id)
	if signature != "" {
		req.Header.Set("X-Hub-Signature-256", signature)
	}
	return c.send(req)
}

// start is when the pull requests of the tests begin.
var start0 = time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)

func pull(number int, action string, minute int) githubtest.PullRequest {
	p := githubtest.PullRequest{
		Installation: installation, Repository: webRepository, Action: action, Number: number, Title: "A change", Branch: "maya/a-change", Author: "priya",
		UpdatedAt: start0.Add(time.Duration(minute) * time.Minute),
	}
	if action == "closed" {
		p.State = "closed"
	}
	return p
}

func merged(p githubtest.PullRequest) githubtest.PullRequest {
	p.Action, p.State, p.Merged = "closed", "closed", true
	return p
}

// deliver sends a webhook and waits until it is processed.
func (o *octo) deliver(t *testing.T, p githubtest.PullRequest) {
	t.Helper()
	o.send(t, uuid.NewString(), p)
	o.processed(t)
}

func (o *octo) send(t *testing.T, id string, p githubtest.PullRequest) {
	t.Helper()
	body := p.JSON()
	o.post(t, o.hook, "pull_request", id, webhook.SignBody(gitHubSecret, body), body).want(t, http.StatusNoContent, "")
}

func (o *octo) processed(t *testing.T) {
	t.Helper()
	o.waitFor(t, "SELECT count(*) FROM river_job WHERE kind = 'github.process' AND state NOT IN ('completed', 'cancelled', 'discarded')")
}

// pulls returns the pull requests on a work item, such as "#1 open A change (priya)".
func (c *client) pulls(ref string) string {
	c.t.Helper()
	var lines []string
	for _, p := range c.get(workItems+"/"+ref+"/pull-requests").want(c.t, http.StatusOK, "").items(c.t) {
		lines = append(lines, fmt.Sprintf("#%v %v %v (%v)", p["number"], p["state"], p["title"], p["author"]))
	}
	return strings.Join(lines, ", ")
}

func (c *client) statusName(ref string) string {
	c.t.Helper()
	item := c.get(workItems+"/"+ref).want(c.t, http.StatusOK, "").body
	for _, status := range c.statuses(webProject) {
		if status["id"] == item["status_id"] {
			return status["name"].(string)
		}
	}
	return "?"
}

// log returns what the log says, the latest first, such as "pull_request.closed completed [WEB-1]".
func (o *octo) log(t *testing.T) string {
	t.Helper()
	var lines []string
	for _, d := range o.rafi.get(gitHub+"/deliveries").want(t, http.StatusOK, "").items(t) {
		line := fmt.Sprintf("%v %v", d["event"], d["state"])
		if d["state"] == "done" {
			line = fmt.Sprintf("%v %v %v", d["event"], d["outcome"], d["codes"])
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

func wantPath(t *testing.T, address any, path string) {
	t.Helper()
	if u, err := url.Parse(address.(string)); err != nil || u.Path != path {
		t.Errorf("the address is %v, want the path %s", address, path)
	}
}

// E12-REQ-01
func TestConnectGitHub(t *testing.T) {
	t.Parallel()
	o := startOcto(t)
	o.rafi.get(gitHub).want(t, http.StatusNotFound, "not_found")
	if got := o.rafi.get(acme+"/integrations").want(t, http.StatusOK, "").raw; !strings.Contains(got, `{"provider":"github","state":"draft"}`) {
		t.Errorf("before anything is connected: %s", got)
	}
	draft := o.rafi.put(gitHub, nil).want(t, http.StatusOK, "").body
	if draft["state"] != "draft" || draft["secrets"] != "missing" || draft["app_id"] != "" || !strings.HasPrefix(draft["webhook_url"].(string), o.url+"/api/v1/hooks/github/") {
		t.Errorf("the draft is %v", draft)
	}
	wantPath(t, draft["setup_url"], "/acme/settings/integrations/github")
	if again := o.priya.put(gitHub, nil).want(t, http.StatusOK, "").body; again["webhook_url"] != draft["webhook_url"] {
		t.Errorf("the address for webhooks changed from %v to %v", draft["webhook_url"], again["webhook_url"])
	}
	if n := o.count(t, "SELECT count(*) FROM events WHERE type LIKE 'integration.%'"); n != 0 {
		t.Errorf("a draft has published %d events", n)
	}

	other, _ := githubtest.NewKey()
	wrong := func(field string, value any) response {
		body := o.credentials(draft["version"])
		body[field] = value
		return o.rafi.put(gitHub+"/app", body)
	}
	wrong("private_key", other).wantProblem(t, "body.private_key")
	wrong("private_key", "-----BEGIN RSA PRIVATE KEY-----\nAAAA\n-----END RSA PRIVATE KEY-----").wantProblem(t, "body.private_key")
	wrong("private_key", "no key").wantProblem(t, "body.private_key")
	wrong("private_key", "").wantProblem(t, "body.private_key")
	wrong("webhook_secret", "").wantProblem(t, "body.webhook_secret")
	wrong("webhook_secret", " \n\t ").wantProblem(t, "body.webhook_secret")
	wrong("private_key", " \n ").wantProblem(t, "body.private_key")
	wrong("app_id", "999").wantProblem(t, "body.app_id")
	wrong("app_id", "abc").wantProblem(t, "body.app_id")
	wrong("version", 99).want(t, http.StatusConflict, "version_conflict")
	o.fake.Change(func() { o.app.NoPermission = true })
	wrong("app_id", appID).wantProblem(t, "body.app_id")
	o.fake.Change(func() { o.app.NoPermission = false })
	o.fake.SetDown(true)
	wrong("app_id", appID).want(t, http.StatusServiceUnavailable, "github_unreachable")
	o.fake.SetDown(false)
	if n := o.count(t, "SELECT count(*) FROM integration_secrets"); n != 0 {
		t.Fatalf("%d secrets are stored after refused attempts", n)
	}

	// A webhook that comes too early does nothing, but GitHub can send it again later.
	state := o.save(t, o.rafi)
	o.send(t, "early", pull(1, "opened", 0))
	finish := func(c *client, installationID int, state string) response {
		return c.post(gitHub+"/installation", object{"installation_id": installationID, "state": state})
	}
	finish(o.priya, installation, state).want(t, http.StatusForbidden, "github_state_refused") // another session
	finish(o.rafi, installation, "").want(t, http.StatusForbidden, "github_state_refused")
	finish(o.rafi, installation, state[1:]).want(t, http.StatusForbidden, "github_state_refused")
	finish(o.rafi, 9999, state).want(t, http.StatusConflict, "github_installation_missing")
	o.fake.SetDown(true)
	finish(o.rafi, installation, state).want(t, http.StatusServiceUnavailable, "github_unreachable")
	o.fake.SetDown(false)
	if got := o.rafi.get(gitHub).body["state"]; got != "draft" {
		t.Fatalf("connected after refused attempts: %v", got)
	}
	connected := finish(o.rafi, installation, state).want(t, http.StatusOK, "").body
	if connected["state"] != "connected" || connected["account"] != "acme-labs" || connected["connected_by"] != "Rafi Pratama" || connected["secrets"] != "saved" || connected["app_id"] != appID {
		t.Errorf("connected: %v", connected)
	}
	if n := o.count(t, "SELECT (SELECT count(*) FROM webhook_deliveries) + (SELECT count(*) FROM github_deliveries)"); n != 0 {
		t.Errorf("%d rows are stored of a webhook that came too early", n)
	}
	o.send(t, "early", pull(1, "opened", 0)) // the button "Redeliver" keeps the ID
	if n := o.count(t, "SELECT count(*) FROM github_deliveries"); n != 1 {
		t.Errorf("sent again, it is stored %d times", n)
	}
	if n := o.count(t, "SELECT count(*) FROM events e JOIN users u ON u.id = e.actor_id WHERE e.type = 'integration.connected' AND u.email = 'rafi@company.com'"); n != 1 {
		t.Errorf("%d events say that it is connected, want 1", n)
	}
	if got := o.rafi.get(acme + "/integrations").raw; !strings.Contains(got, `"state":"connected"`) {
		t.Errorf("the list says %s", got)
	}

	// Another workspace: its connection is another one, so the state does not fit.
	o.rafi.post("/api/v1/workspaces", object{"name": "Beta", "slug": "beta"}).want(t, http.StatusCreated, "")
	const beta = "/api/v1/workspaces/beta/integrations/github"
	b := o.rafi.put(beta, nil).want(t, http.StatusOK, "").body
	o.rafi.put(beta+"/app", o.credentials(b["version"])).want(t, http.StatusOK, "")
	o.rafi.post(beta+"/installation", object{"installation_id": installation, "state": state}).want(t, http.StatusForbidden, "github_state_refused")
}

func TestGitHubInstallationTakesAnHour(t *testing.T) {
	t.Parallel()
	o := startOcto(t)
	o.save(t, o.rafi)
	var connection, session uuid.UUID
	if err := o.owner.QueryRow(t.Context(), "SELECT c.id, s.id FROM integration_connections c, sessions s JOIN users u ON u.id = s.user_id WHERE u.email = 'rafi@company.com'").Scan(&connection, &session); err != nil {
		t.Fatal(err)
	}
	at := func(ago time.Duration) uuid.UUID {
		id, ms := uuid.Must(uuid.NewV7()), time.Now().Add(-ago).UnixMilli()
		for n := range 6 {
			id[n] = byte(ms >> (8 * (5 - n)))
		}
		return id
	}
	signer := o.team.app.github.Signer
	late := signer.Token("github installation", connection, session, at(61*time.Minute))
	o.rafi.post(gitHub+"/installation", object{"installation_id": installation, "state": late}).want(t, http.StatusForbidden, "github_state_refused")
	early := signer.Token("github installation", connection, session, at(59*time.Minute))
	o.rafi.post(gitHub+"/installation", object{"installation_id": installation, "state": early}).want(t, http.StatusOK, "")
}

// Only admins and owners may do anything here (AD-9).
func TestGitHubIsForAdmins(t *testing.T) {
	t.Parallel()
	o := startConnected(t)
	some := uuid.NewString()
	for _, c := range []*client{o.maya, o.ben} {
		for _, call := range []struct {
			method, path string
			body         any
		}{
			{http.MethodGet, acme + "/integrations", nil}, {http.MethodGet, gitHub, nil}, {http.MethodPut, gitHub, nil}, {http.MethodDelete, gitHub, nil},
			{http.MethodPut, gitHub + "/app", o.credentials(1)}, {http.MethodPost, gitHub + "/installation", object{"installation_id": installation}},
			{http.MethodGet, gitHub + "/repositories", nil}, {http.MethodPatch, gitHub + "/repositories/" + some, object{"project_id": nil, "version": 1}},
			{http.MethodGet, gitHub + "/status-changes", nil},
			{http.MethodPatch, gitHub + "/status-changes/" + some, object{"opened_status_id": nil, "merged_status_id": nil, "closed_status_id": nil, "version": 1}},
			{http.MethodGet, gitHub + "/deliveries", nil}, {http.MethodPost, gitHub + "/deliveries/" + some + "/process", nil},
		} {
			if r := c.do(call.method, call.path, call.body); r.status != http.StatusForbidden {
				t.Errorf("%s %s: %d", call.method, call.path, r.status)
			}
		}
	}
	stranger := o.addUser(t, "eve@example.com")
	stranger.get(gitHub).want(t, http.StatusNotFound, "not_found")
	stranger.delete(gitHub).want(t, http.StatusNotFound, "not_found")
	o.priya.get(gitHub).want(t, http.StatusOK, "")
}

// E12-REQ-03
func TestGitHubRepositories(t *testing.T) {
	t.Parallel()
	o := startOcto(t)
	many := []githubtest.Repository{webRepository}
	for n := range 230 {
		many = append(many, githubtest.Repository{ID: int64(n + 100), FullName: fmt.Sprintf("acme-labs/r%03d", n), DefaultBranch: "main"})
	}
	o.app.Installations[installation].Repositories = many
	o.startWorker(t, nil)
	o.connect(t)
	if n := o.count(t, "SELECT count(*) FROM github_repositories WHERE shared"); n != len(many) {
		t.Errorf("%d repositories, want %d", n, len(many))
	}
	var names []string
	for cursor, pages := "", 0; ; pages++ {
		page := o.rafi.get(gitHub+"/repositories?limit=100&cursor="+cursor).want(t, http.StatusOK, "")
		names = append(names, strings.Fields(fields(page.items(t), "full_name"))...)
		next, more := page.body["next_cursor"].(string)
		if !more {
			if pages != 2 {
				t.Errorf("%d more pages, want 2", pages)
			}
			break
		}
		cursor = next
	}
	if len(names) != len(many) || !slices.IsSorted(names) {
		t.Errorf("the list has %d repositories: %v", len(names), names)
	}

	// One project per repository, or none.
	web := o.repository(t, "acme-labs/web")
	path := gitHub + "/repositories/" + web["id"].(string)
	if web["project_id"] != o.projectID(t, "WEB") {
		t.Fatalf("the repository is %v", web)
	}
	o.rafi.createProject("API")
	o.rafi.patch(path, object{"project_id": o.projectID(t, "API"), "version": 1}).want(t, http.StatusConflict, "version_conflict")
	if got := o.repository(t, "acme-labs/web")["project_id"]; got != web["project_id"] {
		t.Errorf("an old version has changed the project to %v", got)
	}
	o.rafi.patch(path, object{"project_id": uuid.NewString(), "version": web["version"]}).wantProblem(t, "body.project_id")
	o.rafi.post("/api/v1/workspaces", object{"name": "Beta", "slug": "beta"}).want(t, http.StatusCreated, "")
	foreign := o.rafi.post("/api/v1/workspaces/beta/projects", object{"name": "Other", "identifier": "OTH"}).want(t, http.StatusCreated, "").body
	o.rafi.patch(path, object{"project_id": foreign["id"], "version": web["version"]}).wantProblem(t, "body.project_id")
	if r := o.rafi.patch(path, object{"project_id": nil, "version": web["version"]}).want(t, http.StatusOK, ""); r.body["project_id"] != nil {
		t.Errorf("without a project: %v", r.body)
	}
	o.give(t, "acme-labs/web", o.projectID(t, "WEB"))
	o.rafi.patch(gitHub+"/repositories/"+uuid.NewString(), object{"project_id": nil, "version": 1}).want(t, http.StatusNotFound, "not_found")

	// It is no longer shared: marked, and its links stay.
	o.maya.createItem("WEB", "Add a button")
	p := pull(1, "opened", 0)
	p.Title = "WEB-1"
	o.deliver(t, p)
	o.fake.Change(func() { o.app.Installations[installation].Repositories = many[1:] })
	body := []byte(fmt.Sprintf(`{"action":"removed","installation":{"id":%d}}`, installation))
	o.post(t, o.hook, "installation_repositories", "removed", webhook.SignBody(gitHubSecret, body), body).want(t, http.StatusNoContent, "")
	o.processed(t)
	o.synced(t)
	if web := o.repository(t, "acme-labs/web"); web["shared"] != false || web["project_id"] == nil || web["linked_item_count"] != 1.0 {
		t.Errorf("no longer shared: %v", web)
	}
	if got := o.maya.pulls("WEB-1"); got != "#1 open WEB-1 (priya)" {
		t.Errorf("links after that: %q", got)
	}
	if got, _, _ := strings.Cut(o.log(t), "\n"); got != "installation_repositories.removed repositories []" {
		t.Errorf("the log says %q", got)
	}
}

// E12-REQ-04
func TestPullRequestsOnWorkItems(t *testing.T) {
	t.Parallel()
	o := startConnected(t)
	o.rafi.createProject("API")
	for range 4 {
		o.maya.createItem("WEB", "Work")
	}
	o.maya.createItem("API", "Other work")
	p := pull(1, "opened", 0)
	p.Title, p.Body, p.Branch = "Rework the header for WEB-1", "Also see web-2 and API-1, WEB-99, UTF-8.", "maya/WEB-3-header"
	o.deliver(t, p)
	for ref, want := range map[string]string{
		"WEB-1": "#1 open Rework the header for WEB-1 (priya)", "WEB-2": "#1 open Rework the header for WEB-1 (priya)", "WEB-3": "#1 open Rework the header for WEB-1 (priya)",
		"WEB-4": "", "API-1": "", // its project has another repository, or none
	} {
		if got := o.maya.pulls(ref); got != want {
			t.Errorf("%s has %q, want %q", ref, got, want)
		}
	}
	if got := o.log(t); got != "pull_request.opened linked [WEB-1 WEB-2 WEB-3]" {
		t.Errorf("the log says %q", got)
	}
	if first := o.maya.get(workItems + "/WEB-1/pull-requests").items(t)[0]; first["repository"] != "acme-labs/web" || first["url"] != "https://github.com/acme-labs/web/pull/1" || first["completes"] != false {
		t.Errorf("the pull request is %v", first)
	}

	// A former identifier still works, and what is no longer named goes away.
	project := o.rafi.get(webProject).body
	o.rafi.patch(webProject, object{"identifier": "SITE", "version": project["version"]}).want(t, http.StatusOK, "")
	p.Action, p.Title, p.Body, p.Branch, p.UpdatedAt = "edited", "Rework", "WEB-1 and SITE-4", "x", p.UpdatedAt.Add(time.Minute)
	o.deliver(t, p)
	for ref, want := range map[string]string{"SITE-1": "#1 open Rework (priya)", "SITE-2": "", "SITE-3": "", "SITE-4": "#1 open Rework (priya)"} {
		if got := o.maya.pulls(ref); got != want {
			t.Errorf("then %s has %q, want %q", ref, got, want)
		}
	}
	for eventType, want := range map[string]int{"pull_request.linked": 4, "pull_request.updated": 1, "pull_request.unlinked": 2, "work_item.updated": 0} {
		if n := o.count(t, "SELECT count(*) FROM events WHERE type = $1 AND actor_id IS NULL AND integration = 'github' AND project_id IS NOT NULL", eventType); n != want {
			t.Errorf("%d events %s, want %d", n, eventType, want)
		}
	}
	// Another project from now on: the links to the first one stay, and new ones lead to the second one.
	o.give(t, "acme-labs/web", o.projectID(t, "API"))
	p.Body, p.UpdatedAt = "WEB-2, API-1", p.UpdatedAt.Add(time.Minute)
	o.deliver(t, p)
	for ref, want := range map[string]string{"SITE-1": "#1 open Rework (priya)", "SITE-2": "", "API-1": "#1 open Rework (priya)"} {
		if got := o.maya.pulls(ref); got != want {
			t.Errorf("with another project %s has %q, want %q", ref, got, want)
		}
	}

	// Whoever does not see the work item does not see its pull requests.
	o.ben.get(workItems+"/SITE-1/pull-requests").want(t, http.StatusNotFound, "not_found")
	o.maya.get(workItems+"/SITE-99/pull-requests").want(t, http.StatusNotFound, "not_found")
	var all []string
	for n := range 3 {
		q := pull(10+n, "opened", 10+n)
		q.Title = "API-1"
		o.deliver(t, q)
	}
	for cursor := ""; ; {
		page := o.maya.get(workItems+"/API-1/pull-requests?limit=2&cursor="+cursor).want(t, http.StatusOK, "")
		for _, item := range page.items(t) {
			all = append(all, fmt.Sprint(item["number"]))
		}
		next, more := page.body["next_cursor"].(string)
		if !more {
			break
		}
		cursor = next
	}
	if got := strings.Join(all, " "); got != "12 11 10 1" {
		t.Errorf("the pages have %s", got)
	}
}

// E12-REQ-05: INV-5 does not apply, because GitHub has seen no version; the item gets a new one.
func TestMergeCompletesWorkItems(t *testing.T) {
	t.Parallel()
	o := startConnected(t)
	for range 4 {
		o.maya.createItem("WEB", "Work")
	}
	p := pull(1, "opened", 0)
	p.Body = "Fixes WEB-1, WEB-2\n\nResolves: WEB-3"
	o.deliver(t, p)
	if got := o.maya.statusName("WEB-1"); got != "Backlog" {
		t.Errorf("an opened pull request moves the work item to %s without anybody asking for it", got)
	}
	other := pull(2, "opened", 0)
	other.Title, other.Base = "Closes WEB-4", "develop"
	other.UpdatedAt = other.UpdatedAt.Add(time.Minute)
	o.deliver(t, merged(other))
	if got := o.maya.statusName("WEB-4"); got != "Backlog" || o.maya.pulls("WEB-4") != "#2 merged Closes WEB-4 (priya)" {
		t.Errorf("merged into another branch: WEB-4 is in %s and has %s", got, o.maya.pulls("WEB-4"))
	}

	o.maya.setStatus(o.maya.item("WEB-3"), "Completed")
	before := o.maya.item("WEB-3")["version"]
	p.UpdatedAt = p.UpdatedAt.Add(10 * time.Minute)
	o.deliver(t, merged(p))
	for ref, want := range map[string]string{"WEB-1": "Completed", "WEB-2": "Backlog", "WEB-3": "Completed"} {
		if got := o.maya.statusName(ref); got != want {
			t.Errorf("%s is in %s, want %s", ref, got, want)
		}
	}
	if got := o.maya.item("WEB-3")["version"]; got != before {
		t.Errorf("a work item that is done already got version %v after %v", got, before)
	}
	if got, _, _ := strings.Cut(o.log(t), "\n"); got != "pull_request.closed completed [WEB-1]" {
		t.Errorf("the log says %q", got)
	}
	// The history says who it was.
	latest := o.maya.get(workItems + "/WEB-1/activity").items(t)[0]
	change := latest["changes"].([]any)[0].(map[string]any)
	if latest["type"] != "work_item.updated" || latest["integration"] != "github" || latest["actor"] != nil || fmt.Sprint(change["field"], change["from"], change["to"]) != "status[Backlog] [Completed]" {
		t.Errorf("the history says %v", latest)
	}
	o.settle(t)
	// Maya created it, so she hears about it.
	if got := o.maya.told(""); got != "status WEB-1 *" {
		t.Errorf("the inbox has %q", got)
	}
	if n := o.maya.notifications("")[0]; n["integration"] != "github" {
		t.Errorf("the notification is %v", n)
	}
	// Whoever moves it back has the last word: more news about the same pull request change nothing.
	o.maya.setStatus(o.maya.item("WEB-1"), "Not started")
	p.UpdatedAt = p.UpdatedAt.Add(time.Minute)
	edited := merged(p)
	edited.Action, edited.Title = "edited", "Another title"
	o.deliver(t, edited)
	if got := o.maya.statusName("WEB-1"); got != "Not started" || o.maya.pulls("WEB-1") != "#1 merged Another title (priya)" {
		t.Errorf("WEB-1 is in %s and has %s", got, o.maya.pulls("WEB-1"))
	}
	// Also when the pull request does not name it for a while.
	edited.Body, edited.UpdatedAt = "", edited.UpdatedAt.Add(time.Minute)
	o.deliver(t, edited)
	if got := o.maya.pulls("WEB-1"); got != "" {
		t.Errorf("WEB-1 still has %s", got)
	}
	edited.Body, edited.UpdatedAt = "Fixes WEB-1", edited.UpdatedAt.Add(time.Minute)
	o.deliver(t, edited)
	if got := o.maya.statusName("WEB-1"); got != "Not started" || o.maya.pulls("WEB-1") != "#1 merged Another title (priya)" {
		t.Errorf("named again, WEB-1 is in %s and has %s", got, o.maya.pulls("WEB-1"))
	}
}

func (o *octo) mapStatuses(t *testing.T, opened, merged, closed string) response {
	t.Helper()
	id := func(name string) any {
		if name == "" {
			return nil
		}
		return o.rafi.status(webProject, name)["id"]
	}
	var version any
	for _, c := range o.rafi.get(gitHub+"/status-changes").want(t, http.StatusOK, "").items(t) {
		if c["project_id"] == o.projectID(t, "WEB") {
			version = c["version"]
		}
	}
	return o.rafi.patch(gitHub+"/status-changes/"+o.projectID(t, "WEB"), object{
		"opened_status_id": id(opened), "merged_status_id": id(merged), "closed_status_id": id(closed), "version": version,
	})
}

// E12-REQ-06
func TestPullRequestsMoveWorkItems(t *testing.T) {
	t.Parallel()
	o := startConnected(t)
	all := o.rafi.get(gitHub+"/status-changes").want(t, http.StatusOK, "").items(t)
	if len(all) != 1 || all[0]["merged_status_id"] != o.rafi.status(webProject, "Completed")["id"] || all[0]["opened_status_id"] != nil || all[0]["closed_status_id"] != nil || all[0]["version"] != 0.0 {
		t.Fatalf("by default: %v", all)
	}
	// The default stays one, whatever else is changed. What changes nothing leaves no trace.
	o.mapStatuses(t, "", "", "").want(t, http.StatusOK, "")
	if n := o.count(t, "SELECT (SELECT count(*) FROM github_status_changes) + (SELECT count(*) FROM events WHERE type = 'integration.updated' AND changes ? 'merged_status_id')"); n != 0 {
		t.Errorf("a change that changes nothing has left %d rows", n)
	}
	path := gitHub + "/status-changes/" + o.projectID(t, "WEB")
	first := o.rafi.patch(path, object{"closed_status_id": o.rafi.status(webProject, "Not started")["id"], "version": 0}).want(t, http.StatusOK, "").body
	if first["merged_status_id"] != all[0]["merged_status_id"] || first["version"] != 1.0 || o.count(t, "SELECT count(*) FROM github_status_changes WHERE merged_id IS NULL AND closed_id IS NOT NULL") != 1 {
		t.Errorf("after another field was changed: %v", first)
	}
	if same := o.rafi.patch(path, object{"merged_status_id": nil, "version": 1}).want(t, http.StatusOK, "").body; same["version"] != 1.0 || same["closed_status_id"] != first["closed_status_id"] {
		t.Errorf("after the default was chosen again: %v", same)
	}
	if n := o.count(t, "SELECT count(*) FROM events WHERE type = 'integration.updated' AND changes ? 'closed_status_id' AND NOT changes ? 'merged_status_id'"); n != 1 {
		t.Errorf("%d events about one change", n)
	}
	o.mapStatuses(t, "Working on", "Not started", "").wantProblem(t, "body.merged_status_id")
	o.mapStatuses(t, "Working on", "Completed", "Not started").want(t, http.StatusOK, "")
	o.rafi.patch(path, object{"opened_status_id": nil, "version": 1}).
		want(t, http.StatusConflict, "version_conflict")
	o.rafi.createProject("API")
	o.rafi.patch(path, object{"opened_status_id": o.rafi.status(projects+"/API", "Not started")["id"], "version": 2}).wantProblem(t, "body.opened_status_id")

	for range 3 {
		o.maya.createItem("WEB", "Work")
	}
	p := pull(1, "opened", 0)
	p.Body = "Fixes WEB-1, WEB-2, fixes WEB-3"
	o.maya.setStatus(o.maya.item("WEB-3"), "Completed")
	want := func(when string, statuses ...string) {
		t.Helper()
		for n, status := range statuses {
			if got := o.maya.statusName(fmt.Sprintf("WEB-%d", n+1)); got != status {
				t.Errorf("%s: WEB-%d is in %s, want %s", when, n+1, got, status)
			}
		}
	}
	o.deliver(t, p)
	want("opened", "Working on", "Backlog", "Completed") // only named, and never out of Done
	if got := o.log(t); got != "pull_request.opened moved [WEB-1]" {
		t.Errorf("the log says %q", got)
	}
	p.Action, p.State, p.UpdatedAt = "closed", "closed", p.UpdatedAt.Add(time.Minute)
	o.deliver(t, p)
	want("closed", "Not started", "Backlog", "Completed")
	p.Action, p.State, p.UpdatedAt = "reopened", "open", p.UpdatedAt.Add(time.Minute)
	o.deliver(t, p)
	want("reopened", "Working on", "Backlog", "Completed")
	p.UpdatedAt = p.UpdatedAt.Add(time.Minute)
	o.deliver(t, merged(p))
	want("merged", "Completed", "Backlog", "Completed")

	// Without a mapping, nothing happens. An archived work item is left alone.
	o.mapStatuses(t, "", "Completed", "").want(t, http.StatusOK, "")
	q := pull(2, "opened", 60)
	q.Title = "Closes WEB-2"
	o.deliver(t, q)
	want("not mapped", "Completed", "Backlog", "Completed")
	o.rafi.archive(o.maya.item("WEB-2")["id"].(string))
	q.UpdatedAt = q.UpdatedAt.Add(time.Minute)
	o.deliver(t, merged(q))
	if got := o.text(t, "SELECT s.name FROM work_items w JOIN project_statuses s ON s.id = w.status_id WHERE w.number = 2 AND w.archived_at IS NOT NULL"); got != "Backlog" {
		t.Errorf("an archived work item went to %s", got)
	}
	// A status that is deleted counts as not chosen.
	extra := o.rafi.post(webProject+"/statuses", object{"name": "Shipped", "category": "done", "color": "chart-2"}).want(t, http.StatusCreated, "").body
	o.mapStatuses(t, "", "Shipped", "").want(t, http.StatusOK, "")
	o.rafi.delete(webProject+"/statuses/"+extra["id"].(string)).want(t, http.StatusNoContent, "")
	if got := o.rafi.get(gitHub + "/status-changes").items(t)[0]["merged_status_id"]; got != o.rafi.status(webProject, "Completed")["id"] {
		t.Errorf("after the status is gone: %v", got)
	}
}

// E12-REQ-07
func TestGitHubWebhooksAreChecked(t *testing.T) {
	t.Parallel()
	o := startConnected(t)
	body := pull(1, "opened", 0).JSON()
	good := webhook.SignBody(gitHubSecret, body)
	stored := func() int {
		return o.count(t, "SELECT (SELECT count(*) FROM webhook_deliveries) + (SELECT count(*) FROM github_deliveries) + (SELECT count(*) FROM github_pull_requests)")
	}
	for name, tc := range map[string]struct{ path, signature string }{
		"no signature":       {o.hook, ""},
		"another secret":     {o.hook, webhook.SignBody("guess", body)},
		"another body":       {o.hook, webhook.SignBody(gitHubSecret, body[1:])},
		"empty secret":       {o.hook, webhook.SignBody("", body)},
		"the old kind":       {o.hook, strings.Replace(good, "sha256", "sha1", 1)},
		"unknown connection": {"/api/v1/hooks/github/" + uuid.NewString(), good},
		"no ID":              {"/api/v1/hooks/github/x", good},
	} {
		if r := o.post(t, tc.path, "pull_request", "1", tc.signature, body); r.status != http.StatusUnauthorized || r.code() != "webhook_refused" {
			t.Errorf("%s: %d %s", name, r.status, r.raw)
		}
	}
	large := bytes.Repeat([]byte("x"), 1<<20+1)
	o.post(t, o.hook, "pull_request", "2", webhook.SignBody(gitHubSecret, large), large).want(t, http.StatusRequestEntityTooLarge, "request_too_large")
	if n := stored(); n != 0 {
		t.Errorf("%d rows are stored of refused webhooks", n)
	}

	// Genuine, and nothing to do: another installation of the app, and what is about something else.
	foreign := pull(1, "opened", 0)
	foreign.Installation = 1
	for event, body := range map[string][]byte{"pull_request": foreign.JSON(), "ping": []byte(`{"zen":"Design for failure."}`), "push": []byte(`{}`)} {
		o.post(t, o.hook, event, "3-"+event, webhook.SignBody(gitHubSecret, body), body).want(t, http.StatusNoContent, "")
	}
	strange := []byte(fmt.Sprintf(`{"installation":{"id":%d},"action":"opened"}`, installation))
	o.post(t, o.hook, "pull_request", "4", webhook.SignBody(gitHubSecret, strange), strange).want(t, http.StatusUnprocessableEntity, "webhook_unreadable")
	if n := o.count(t, "SELECT count(*) FROM github_deliveries"); n != 0 {
		t.Errorf("the log has %d of them", n)
	}
	// Only the installation can change until the same webhook comes again.
	if n := o.count(t, "SELECT count(*) FROM webhook_deliveries WHERE id LIKE '%/3-pull_request'"); n != 0 {
		t.Error("a webhook of an installation that is not connected has used up its ID")
	}
	// Characters that PostgreSQL does not store, and a large one.
	p := pull(1, "opened", 0)
	p.Title, p.Body = "A \x00 title", strings.Repeat("Ä", 300_000)
	o.deliver(t, p)
	if got := o.log(t); got != "pull_request.opened none []" {
		t.Errorf("the log says %q", got)
	}
}

// E12-REQ-08
func TestGitHubWebhooksTwiceAndInAnyOrder(t *testing.T) {
	t.Parallel()
	o := startConnected(t)
	o.maya.createItem("WEB", "Work")
	o.maya.createItem("WEB", "Work")
	o.mapStatuses(t, "Working on", "Completed", "Not started").want(t, http.StatusOK, "")
	opened := pull(1, "opened", 0)
	opened.Body = "Fixes WEB-1"
	done := opened
	done.UpdatedAt = done.UpdatedAt.Add(time.Hour)
	done = merged(done)

	// The merge first, twice with the same ID and at the same time, and then the older ones.
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() { o.send(t, "same", done) })
	}
	wg.Wait()
	o.processed(t)
	if n := o.count(t, "SELECT count(*) FROM github_deliveries"); n != 1 {
		t.Errorf("the same webhook is stored %d times", n)
	}
	o.deliver(t, done) // GitHub's button "Redeliver" keeps the ID, but another one changes nothing either
	o.deliver(t, opened)
	closed := opened
	closed.Action, closed.State, closed.UpdatedAt = "closed", "closed", done.UpdatedAt // in the same second
	o.deliver(t, closed)
	if got := o.maya.statusName("WEB-1"); got != "Completed" || o.maya.pulls("WEB-1") != "#1 merged A change (priya)" {
		t.Errorf("WEB-1 is in %s and has %s", got, o.maya.pulls("WEB-1"))
	}
	if n := o.count(t, "SELECT count(*) FROM events WHERE type = 'work_item.updated'"); n != 1 {
		t.Errorf("%d changes, want 1", n)
	}
	wantText(t, "the log", o.log(t), "pull_request.closed outdated []\npull_request.opened outdated []\npull_request.closed linked [WEB-1]\npull_request.closed completed [WEB-1]")

	// Many at once about one pull request.
	for n := range 12 {
		p := pull(2, "edited", 100+n)
		p.Title = fmt.Sprintf("Closes WEB-2 (%d)", n)
		wg.Go(func() { o.send(t, uuid.NewString(), p) })
	}
	wg.Wait()
	o.processed(t)
	if got := o.maya.pulls("WEB-2"); got != "#2 open Closes WEB-2 (11) (priya)" {
		t.Errorf("after many at once, WEB-2 has %q", got)
	}
}

// E12-REQ-09, INV-1
func TestGitHubStaysInItsWorkspace(t *testing.T) {
	t.Parallel()
	o := startConnected(t)
	o.maya.createItem("WEB", "Work in Acme")

	// The same app, repository, identifier and code in another workspace.
	const beta = "/api/v1/workspaces/beta"
	o.rafi.post("/api/v1/workspaces", object{"name": "Beta", "slug": "beta"}).want(t, http.StatusCreated, "")
	project := o.rafi.post(beta+"/projects", object{"name": "Web", "identifier": "WEB"}).want(t, http.StatusCreated, "").body
	o.rafi.post(beta+"/projects/WEB/work-items", object{"title": "Work in Beta"}).want(t, http.StatusCreated, "")
	draft := o.rafi.put(beta+"/integrations/github", nil).want(t, http.StatusOK, "").body
	const secret = "the secret of Beta"
	saved := o.rafi.put(beta+"/integrations/github/app", object{"app_id": appID, "private_key": o.key, "webhook_secret": secret, "version": draft["version"]}).want(t, http.StatusOK, "").body
	install, _ := url.Parse(saved["install_url"].(string))
	o.rafi.post(beta+"/integrations/github/installation", object{"installation_id": installation, "state": install.Query().Get("state")}).want(t, http.StatusOK, "")
	o.synced(t)
	r := o.rafi.get(beta + "/integrations/github/repositories").items(t)[0]
	o.rafi.patch(beta+"/integrations/github/repositories/"+r["id"].(string), object{"project_id": project["id"], "version": r["version"]}).want(t, http.StatusOK, "")
	o.rafi.patch(gitHub+"/repositories/"+r["id"].(string), object{"project_id": nil, "version": r["version"]}).want(t, http.StatusNotFound, "not_found")
	hook := strings.TrimPrefix(draft["webhook_url"].(string), o.url)

	p := pull(1, "opened", 0)
	p.Title = "Fixes WEB-1"
	body := merged(p).JSON()
	o.post(t, hook, "pull_request", "1", webhook.SignBody(gitHubSecret, body), body).want(t, http.StatusUnauthorized, "webhook_refused") // Acme's secret
	o.post(t, hook, "pull_request", "1", webhook.SignBody(secret, body), body).want(t, http.StatusNoContent, "")
	o.processed(t)
	if got := o.maya.statusName("WEB-1"); got != "Backlog" || o.maya.pulls("WEB-1") != "" {
		t.Errorf("a webhook for Beta has changed Acme: %s, %s", got, o.maya.pulls("WEB-1"))
	}
	if got := o.rafi.get(beta + "/work-items/WEB-1/pull-requests").raw; !strings.Contains(got, `"merged"`) {
		t.Errorf("Beta has %s", got)
	}
	// The same ID again, for Acme: no workspace takes it away from another one.
	o.send(t, "1", merged(p))
	o.processed(t)
	if got := o.maya.statusName("WEB-1"); got != "Completed" {
		t.Errorf("WEB-1 of Acme is in %s", got)
	}
}

// E12-REQ-10
func TestGitHubLog(t *testing.T) {
	t.Parallel()
	o := startOcto(t)
	worker := o.startWorker(t, nil)
	o.connect(t)
	o.maya.createItem("WEB", "Work")
	p := pull(1, "opened", 0)
	p.Title = "Fixes WEB-1"
	o.deliver(t, p)
	first := o.rafi.get(gitHub + "/deliveries").items(t)[0]
	if first["repository"] != "acme-labs/web" || first["number"] != 1.0 || first["received_at"] == nil {
		t.Errorf("the log has %v", first)
	}
	again := func(d map[string]any) response {
		return o.rafi.post(gitHub+"/deliveries/"+d["id"].(string)+"/process", nil)
	}
	again(first).want(t, http.StatusConflict, "delivery_not_failed")
	again(object{"id": uuid.NewString()}).want(t, http.StatusNotFound, "not_found")

	// It fails until the last attempt: the database refuses the change.
	o.exec(t, "ALTER TABLE github_pull_requests ADD CONSTRAINT no_merge CHECK (state <> 'merged')")
	p.UpdatedAt = p.UpdatedAt.Add(time.Minute)
	o.send(t, "fails", merged(p))
	for deadline := time.Now().Add(time.Minute); !strings.HasPrefix(o.log(t), "pull_request.closed failed"); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the log says %s", o.log(t))
		}
		o.exec(t, "UPDATE river_job SET state = 'available', scheduled_at = now() - interval '1 second' WHERE kind = 'github.process' AND state = 'retryable'")
	}
	failed := o.rafi.get(gitHub + "/deliveries").items(t)[0]
	if got := o.maya.statusName("WEB-1"); got != "Backlog" {
		t.Errorf("a webhook that failed has moved WEB-1 to %s", got)
	}
	o.maya.post(gitHub+"/deliveries/"+failed["id"].(string)+"/process", nil).want(t, http.StatusForbidden, "forbidden")
	o.exec(t, "ALTER TABLE github_pull_requests DROP CONSTRAINT no_merge")
	statuses := parallel(func() response { return again(failed) }, func() response { return again(failed) })
	if statuses[http.StatusAccepted] != 1 || statuses[http.StatusConflict] != 1 {
		t.Errorf("two clicks at once give %v", statuses)
	}
	o.processed(t)
	if got := o.maya.statusName("WEB-1"); got != "Completed" {
		t.Errorf("processed again, WEB-1 is in %s", got)
	}
	// Once more, as if the job had been handed to another worker.
	o.exec(t, "UPDATE github_deliveries SET state = 'waiting'")
	o.exec(t, "UPDATE river_job SET state = 'available', finalized_at = NULL, attempt = 0, scheduled_at = now() WHERE kind = 'github.process'")
	o.processed(t)
	if n := o.count(t, "SELECT count(*) FROM events WHERE type = 'work_item.updated'"); n != 1 {
		t.Errorf("%d changes, want 1", n)
	}

	// After 30 days, the log and the IDs are gone. A webhook whose job is lost can be processed again.
	if err := worker.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	o.exec(t, "UPDATE github_deliveries SET received_at = now() - interval '31 days' WHERE event = 'pull_request.opened'")
	o.exec(t, "UPDATE github_deliveries SET received_at = now() - interval '1 day', state = 'waiting' WHERE event = 'pull_request.closed'")
	o.exec(t, "UPDATE webhook_deliveries SET received_at = now() - interval '31 days' WHERE id LIKE '%/fails'")
	// Another one is as old, but its job is still there: the server was off. It comes up after the daily jobs.
	late := pull(2, "edited", 120)
	late.Title = "About WEB-1"
	o.send(t, "late", late)
	o.exec(t, "UPDATE github_deliveries SET received_at = now() - interval '1 day' WHERE event = 'pull_request.edited'")
	o.exec(t, "UPDATE river_job SET state = 'scheduled', scheduled_at = now() + interval '1 hour' WHERE kind = 'github.process' AND finalized_at IS NULL")
	o.exec(t, "DELETE FROM river_job WHERE kind IN ('github.upkeep', 'github.upkeep_all', 'webhook.upkeep')")
	next := o.startWorker(t, nil)
	for deadline := time.Now().Add(time.Minute); o.count(t, "SELECT count(*) FROM river_job WHERE kind IN ('github.upkeep', 'webhook.upkeep') AND state = 'completed'") < 2; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the daily jobs do not run")
		}
	}
	if got := o.log(t); got != "pull_request.edited waiting\npull_request.closed failed" {
		t.Errorf("after the daily jobs the log says %q", got)
	}
	o.exec(t, "UPDATE river_job SET state = 'available', scheduled_at = now() WHERE kind = 'github.process' AND state = 'scheduled'")
	o.processed(t)
	_ = next.Stop(context.Background())
	if got := o.log(t); got != "pull_request.edited linked [WEB-1]\npull_request.closed failed" {
		t.Errorf("after 30 days the log says %q", got)
	}
	if n := o.count(t, "SELECT count(*) FROM webhook_deliveries"); n != 2 {
		t.Errorf("%d IDs are left, want 2", n)
	}
}

// E12-REQ-11
func TestDisconnectGitHub(t *testing.T) {
	t.Parallel()
	o := startConnected(t)
	o.maya.createItem("WEB", "Work")
	p := pull(1, "opened", 0)
	p.Title = "Fixes WEB-1"
	o.deliver(t, p)
	o.rafi.delete(gitHub).want(t, http.StatusNoContent, "")
	if n := o.count(t, "SELECT (SELECT count(*) FROM integration_secrets) + (SELECT count(*) FROM integration_connections) + (SELECT count(*) FROM integration_addresses) + (SELECT count(*) FROM github_deliveries) + (SELECT count(*) FROM github_status_changes)"); n != 0 {
		t.Errorf("%d rows of the connection are left", n)
	}
	body := merged(p).JSON()
	o.post(t, o.hook, "pull_request", "late", webhook.SignBody(gitHubSecret, body), body).want(t, http.StatusUnauthorized, "webhook_refused")
	if got := o.maya.pulls("WEB-1"); got != "#1 open Fixes WEB-1 (priya)" {
		t.Errorf("the links after that: %q", got)
	}
	o.rafi.get(gitHub).want(t, http.StatusNotFound, "not_found")
	o.rafi.get(gitHub+"/repositories").want(t, http.StatusNotFound, "not_found")
	o.rafi.delete(gitHub).want(t, http.StatusNotFound, "not_found")

	// Connected again: another address, and no project until somebody chooses one.
	old := o.hook
	state := o.save(t, o.rafi)
	if o.hook == old {
		t.Error("the address for webhooks is the same as before")
	}
	o.rafi.post(gitHub+"/installation", object{"installation_id": installation, "state": state}).want(t, http.StatusOK, "")
	o.synced(t)
	if web := o.repository(t, "acme-labs/web"); web["shared"] != true || web["project_id"] != nil || web["linked_item_count"] != 1.0 {
		t.Errorf("the repository is %v", web)
	}
}

// A connection that no longer works says so, and is repaired with the form.
func TestReconnectGitHub(t *testing.T) {
	t.Parallel()
	o := startConnected(t)
	resync := func() {
		t.Helper()
		body := []byte(fmt.Sprintf(`{"action":"suspend","installation":{"id":%d}}`, installation))
		o.post(t, o.hook, "installation", uuid.NewString(), webhook.SignBody(gitHubSecret, body), body).want(t, http.StatusNoContent, "")
		o.processed(t)
		o.synced(t)
	}
	want := func(state string, problem any) map[string]any {
		t.Helper()
		body := o.rafi.get(gitHub).want(t, http.StatusOK, "").body
		if body["state"] != state || body["problem"] != problem {
			t.Fatalf("the connection is %v %v, want %s %v", body["state"], body["problem"], state, problem)
		}
		return body
	}
	o.fake.Change(func() { o.app.Installations[installation].Suspended = true })
	resync()
	want("reconnect", "installation_gone")
	o.fake.Change(func() { o.app.Installations[installation].Suspended = false })
	resync()
	before := want("connected", nil)

	// Somebody makes a new private key at GitHub and deletes the old one.
	key, public := githubtest.NewKey()
	o.fake.Change(func() { o.app.Key = public })
	resync()
	broken := want("reconnect", "credentials_refused")
	body := o.credentials(broken["version"])
	body["private_key"] = key
	saved := o.rafi.put(gitHub+"/app", body).want(t, http.StatusOK, "").body
	if saved["install_url"] != nil {
		t.Errorf("the app is installed already, and still leads to %v", saved["install_url"])
	}
	if after := want("connected", nil); after["webhook_url"] != before["webhook_url"] {
		t.Errorf("the address for webhooks is %v", after["webhook_url"])
	}
	o.synced(t)
	want("connected", nil)
	if web := o.repository(t, "acme-labs/web"); web["project_id"] == nil {
		t.Error("the project of the repository is gone")
	}
	// More repositories: GitHub sends the person back without a state.
	o.fake.Change(func() {
		o.app.Installations[installation].Repositories = append(o.app.Installations[installation].Repositories, githubtest.Repository{ID: 9, FullName: "acme-labs/new", DefaultBranch: "main"})
	})
	o.rafi.post(gitHub+"/installation", object{"installation_id": installation}).want(t, http.StatusOK, "")
	o.synced(t)
	o.repository(t, "acme-labs/new")

	// Another app has to be installed first.
	o.fake.Add("777", &githubtest.App{Slug: "pacetion-acme", Key: public, Installations: map[int64]*githubtest.Installation{}})
	body = o.credentials(want("connected", nil)["version"])
	body["app_id"], body["private_key"] = "777", key
	if saved := o.rafi.put(gitHub+"/app", body).want(t, http.StatusOK, "").body; saved["install_url"] == nil || saved["connection"].(map[string]any)["state"] != "draft" {
		t.Errorf("another app: %v", saved)
	}
}

// After a restore with another PACETION_SECRET_KEY, only the connection has to be made again.
func TestGitHubWithAnotherKey(t *testing.T) {
	t.Parallel()
	o := startConnected(t)
	cfg := o.team.app.cfg
	cfg.SecretKey = strings.Repeat("another key ", 4)
	a, err := newApp(t.Context(), cfg, slog.New(slog.DiscardHandler), false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.close)
	server := httptest.NewServer(a.handler())
	t.Cleanup(server.Close)
	old := o.rafi.url
	o.rafi.url = server.URL
	defer func() { o.rafi.url = old }()
	if body := o.rafi.get(gitHub).want(t, http.StatusOK, "").body; body["state"] != "reconnect" || body["problem"] != "secrets_unreadable" || body["secrets"] != "missing" {
		t.Errorf("the connection is %v", body)
	}
	if got := o.rafi.get(acme + "/integrations").raw; !strings.Contains(got, `"reconnect"`) {
		t.Errorf("the list says %s", got)
	}
	o.rafi.get(gitHub+"/repositories").want(t, http.StatusOK, "")
	o.rafi.get(webProject).want(t, http.StatusOK, "")
	o.url = server.URL
	body := pull(1, "opened", 0).JSON()
	o.post(t, o.hook, "pull_request", "1", webhook.SignBody(gitHubSecret, body), body).want(t, http.StatusUnauthorized, "webhook_refused")
	version := o.rafi.get(gitHub).body["version"]
	o.rafi.put(gitHub+"/app", o.credentials(version)).want(t, http.StatusOK, "")
	if body := o.rafi.get(gitHub).body; body["state"] != "connected" {
		t.Errorf("connected again: %v", body)
	}
}

// INV-5: every draft starts with the same version. A page from before somebody disconnected does not
// overwrite the next one.
func TestOldPageOfAnotherGitHubConnection(t *testing.T) {
	t.Parallel()
	o := startOcto(t)
	seen := o.rafi.put(gitHub, nil).want(t, http.StatusOK, "").body
	o.priya.delete(gitHub).want(t, http.StatusNoContent, "")
	next := o.priya.put(gitHub, nil).want(t, http.StatusOK, "").body
	save := func(id any) response {
		body := o.credentials(next["version"])
		body["connection_id"] = id
		return o.rafi.put(gitHub+"/app", body)
	}
	save(seen["connection_id"]).want(t, http.StatusConflict, "version_conflict")
	save(next["connection_id"]).want(t, http.StatusOK, "")
}

// lockedBuffer collects the log of an app.
type lockedBuffer struct {
	mu sync.Mutex
	bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.Buffer.Write(p)
}

// E12-REQ-02, E12-REQ-12: the secrets are in no answer, log, event or export, and in no table in
// clear. It is not parallel, because it reads the log of the process.
func TestGitHubSecretsStaySecret(t *testing.T) {
	var log lockedBuffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(previous) })
	o := startOcto(t)
	o.startWorker(t, nil)
	key := strings.Split(o.key, "\n")[3] // one line of it is enough to find it, however it is written
	const mark = "zebra-webhook-secret"
	var seen strings.Builder
	keep := func(r response) response {
		fmt.Fprintln(&seen, r.header, r.raw)
		return r
	}
	version := keep(o.rafi.put(gitHub, nil)).want(t, http.StatusOK, "").body["version"]
	body := object{"app_id": appID, "private_key": o.key, "webhook_secret": mark, "version": version}
	with := func(field string, value any) object {
		changed := object{}
		for name, v := range body {
			changed[name] = v
		}
		changed[field] = value
		return changed
	}
	for _, wrong := range []object{
		with("app_id", "999"), with("app_id", mark), with("version", 99), with("private_key", mark), with("private_key", o.key+strings.Repeat(mark, 2000)),
		with("webhook_secret", strings.Repeat(mark, 100)), with("version", mark), with("more", mark), with("private_key", strings.Replace(o.key, "RSA ", "", 1)),
	} {
		if r := keep(o.rafi.put(gitHub+"/app", wrong)); r.status < 400 {
			t.Errorf("%v is accepted", wrong["app_id"])
		}
	}
	o.fake.SetDown(true)
	keep(o.rafi.put(gitHub+"/app", body)).want(t, http.StatusServiceUnavailable, "github_unreachable")
	o.fake.SetDown(false)
	saved := keep(o.rafi.put(gitHub+"/app", body)).want(t, http.StatusOK, "").body
	install, _ := url.Parse(saved["install_url"].(string))
	keep(o.rafi.post(gitHub+"/installation", object{"installation_id": installation, "state": install.Query().Get("state")})).want(t, http.StatusOK, "")
	o.synced(t)
	o.give(t, "acme-labs/web", o.projectID(t, "WEB"))
	o.maya.createItem("WEB", "Work")
	hook := strings.TrimPrefix(saved["connection"].(map[string]any)["webhook_url"].(string), o.url)
	p := pull(1, "opened", 0)
	p.Title = "Fixes WEB-1"
	good := merged(p).JSON()
	keep(o.post(t, hook, "pull_request", "0", "sha256="+mark, good))
	keep(o.post(t, hook, "pull_request", "1", webhook.SignBody(mark, good), good)).want(t, http.StatusNoContent, "")
	o.processed(t)
	latest := keep(o.rafi.get(gitHub)).body
	keep(o.rafi.put(gitHub+"/app", with("version", latest["version"]))).want(t, http.StatusOK, "") // replaced while it works
	for _, path := range []string{"", "/repositories", "/status-changes", "/deliveries"} {
		keep(o.rafi.get(gitHub+path)).want(t, http.StatusOK, "")
	}
	keep(o.rafi.get(acme + "/integrations"))
	keep(o.maya.get(workItems + "/WEB-1/activity"))
	keep(o.maya.get(workItems + "/WEB-1/pull-requests"))
	export := o.rafi.post(exports, nil).want(t, http.StatusAccepted, "").body
	o.waitFor(t, "SELECT count(*) FROM exports WHERE state = 'running'")
	files := unzip(t, o.rafi.get(filePath(export)).want(t, http.StatusOK, "").raw)

	leaks := func(where, text string) {
		t.Helper()
		for _, secret := range []string{key, mark, strings.ReplaceAll(key, "/", `\/`)} {
			if strings.Contains(text, secret) {
				t.Errorf("a secret is in %s", where)
			}
		}
	}
	leaks("an answer", seen.String())
	log.mu.Lock()
	leaks("the log", log.String())
	log.mu.Unlock()
	for name, content := range files {
		leaks("the export: "+name, content)
	}
	o.wantStoredNowhere(t, key, mark)

	// The export has the links, and what the repository belongs to.
	links, pulls, repositories := rowsOf(t, files, "github_pull_request_links"), rowsOf(t, files, "github_pull_requests"), rowsOf(t, files, "github_repositories")
	if len(links) != 1 || links[0]["completes"] != true || len(pulls) != 1 || pulls[0]["state"] != "merged" || len(repositories) != 1 || repositories[0]["project_id"] == nil {
		t.Errorf("the export has %v, %v, %v", links, pulls, repositories)
	}
	if connections := rowsOf(t, files, "integration_connections"); len(connections) != 1 || connections[0]["account"] != "acme-labs" {
		t.Errorf("the export has the connections %v", connections)
	}
	for name := range files {
		if strings.Contains(name, "integration_secrets") || strings.Contains(name, "github_deliveries") {
			t.Errorf("the export has %s", name)
		}
	}
	// What the audit log would get says that they changed, and no more.
	var changes []byte
	if err := o.owner.QueryRow(t.Context(), "SELECT changes FROM events WHERE type = 'integration.updated' AND changes ? 'private_key'").Scan(&changes); err != nil {
		t.Fatal(err)
	}
	var stored map[string]event.Change
	if err := json.Unmarshal(changes, &stored); err != nil || stored["private_key"] != (event.Change{}) || stored["webhook_secret"] != (event.Change{}) {
		t.Errorf("the event has %s (%v)", changes, err)
	}
}

// Webhooks are answered within 2 seconds, whatever the job does: here it holds every lock it takes.
func TestGitHubWebhooksDoNotWait(t *testing.T) {
	t.Parallel()
	o := startOcto(t)
	worker := o.startWorker(t, nil)
	o.connect(t)
	o.maya.createItem("WEB", "Work")
	if err := worker.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	p := pull(1, "opened", 0)
	p.Title = "Fixes WEB-1"
	o.send(t, "first", p)
	tx, err := o.owner.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	for _, table := range []string{"workspaces", "projects", "integration_connections", "github_repositories", "github_deliveries", "work_items"} {
		if _, err := tx.Exec(t.Context(), "SELECT 1 FROM "+pgx.Identifier{table}.Sanitize()+" FOR NO KEY UPDATE"); err != nil {
			t.Fatal(err)
		}
	}
	for n := range 5 {
		p.UpdatedAt = p.UpdatedAt.Add(time.Minute)
		begin := time.Now()
		o.send(t, fmt.Sprintf("waits-%d", n), p)
		if took := time.Since(begin); took > 2*time.Second {
			t.Errorf("the answer took %s", took)
		}
	}
	if got := strings.Count(o.log(t), "waiting"); got != 6 {
		t.Errorf("%d webhooks wait, want 6", got)
	}
}

// INV-3: an installation that has connected nothing sends nothing to GitHub.
func TestNothingIsSentWithoutAConnection(t *testing.T) {
	t.Parallel()
	o := startOcto(t)
	o.rafi.put(gitHub, nil).want(t, http.StatusOK, "") // a draft is no connection
	o.work(t, nil, "github.upkeep")
	o.rafi.get(gitHub)
	o.maya.createItem("WEB", "Work")
	if requests := o.fake.Requests(); len(requests) != 0 {
		t.Errorf("GitHub was asked for %v", requests)
	}
	o.connectLater(t)
	if requests := o.fake.Requests(); len(requests) == 0 {
		t.Error("the test does not see requests")
	}
}

func (o *octo) connectLater(t *testing.T) {
	t.Helper()
	o.startWorker(t, nil)
	o.connect(t)
}

// GitHub is no person, and emails say so too.
func TestEmailsNameGitHub(t *testing.T) {
	t.Parallel()
	o := startOcto(t, withSMTP)
	mailer := &fakeMailer{}
	o.startWorker(t, mailer)
	o.connect(t)
	o.maya.choose(choice("status", "email", true))
	o.maya.createItem("WEB", "Work")
	p := pull(1, "opened", 0)
	p.Title = "Fixes WEB-1"
	o.deliver(t, merged(p))
	o.team.deliver(t)
	sent := mailer.take()
	if len(sent) != 1 || sent[0].To != "maya@company.com" || !strings.Contains(sent[0].Text, "GitHub") || strings.Contains(sent[0].Text, "Someone") {
		t.Errorf("the emails are %+v", sent)
	}
}

// Webhooks for an archived workspace are kept, and can be processed when it is back.
func TestGitHubInAnArchivedWorkspace(t *testing.T) {
	t.Parallel()
	o := startConnected(t)
	o.maya.createItem("WEB", "Work")
	p := pull(1, "opened", 0)
	p.Title = "Fixes WEB-1"
	o.rafi.post(acme+"/archive", object{"name": "Acme"}).want(t, http.StatusNoContent, "")
	o.deliver(t, merged(p))
	if got := o.text(t, "SELECT state FROM github_deliveries"); got != "failed" {
		t.Errorf("in an archived workspace the webhook is %s", got)
	}
	if n := o.count(t, "SELECT count(*) FROM events WHERE type LIKE 'pull_request.%' OR type = 'work_item.updated'"); n != 0 {
		t.Errorf("%d changes in an archived workspace", n)
	}
}
