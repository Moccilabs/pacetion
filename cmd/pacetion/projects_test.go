package main

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/platform/config"
)

const (
	projects   = acme + "/projects"
	webProject = projects + "/WEB"
	labels     = acme + "/labels"
)

// team is the workspace Acme with one person of every role, and Jon as a second member.
type team struct {
	*instance
	rafi, priya, maya, jon, ben *client
}

func startTeam(t *testing.T, options ...func(*config.App)) team {
	t.Helper()
	i, rafi := startWithWorkspace(t, options...)
	return team{
		instance: i, rafi: rafi,
		priya: i.addMember(t, rafi, "priya@company.com", "admin"),
		maya:  i.addMember(t, rafi, "maya@company.com", "member"),
		jon:   i.addMember(t, rafi, "jon@company.com", "member"),
		ben:   i.addMember(t, rafi, "ben@agency.co", "guest"),
	}
}

func (tm team) id(t *testing.T, email string) string {
	t.Helper()
	return tm.rafi.member(email)["user_id"].(string)
}

// createProject creates a project, with more fields if there are any.
func (c *client) createProject(identifier string, more ...object) map[string]any {
	c.t.Helper()
	body := object{"name": "Project " + identifier, "identifier": identifier}
	for _, fields := range more {
		for name, value := range fields {
			body[name] = value
		}
	}
	return c.post(projects, body).want(c.t, http.StatusCreated, "").body
}

func (c *client) patch(path string, body any) response {
	c.t.Helper()
	return c.do(http.MethodPatch, path, body)
}

func (c *client) put(path string, body any) response {
	c.t.Helper()
	return c.do(http.MethodPut, path, body)
}

func (c *client) delete(path string) response {
	c.t.Helper()
	return c.do(http.MethodDelete, path, nil)
}

// identifiers returns the projects that the client's list shows, in their order.
func (c *client) identifiers(query string) string {
	c.t.Helper()
	return fields(c.get(projects+query).want(c.t, http.StatusOK, "").items(c.t), "identifier")
}

func fields(items []map[string]any, name string) string {
	values := make([]string, len(items))
	for n, item := range items {
		values[n], _ = item[name].(string)
	}
	return strings.Join(values, " ")
}

func (c *client) statuses(path string) []map[string]any {
	c.t.Helper()
	return c.get(path+"/statuses").want(c.t, http.StatusOK, "").items(c.t)
}

func (c *client) status(path, name string) map[string]any {
	c.t.Helper()
	for _, status := range c.statuses(path) {
		if status["name"] == name {
			return status
		}
	}
	c.t.Fatalf("no status %q in %s", name, path)
	return nil
}

func (r response) wantProblem(t *testing.T, location string) {
	t.Helper()
	r.want(t, http.StatusUnprocessableEntity, "validation_failed")
	if !strings.Contains(r.raw, `"`+location+`"`) {
		t.Errorf("no problem with %s in %s", location, r.raw)
	}
}

// E02-REQ-01
func TestCreateProject(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	maya := tm.id(t, "maya@company.com")
	created := tm.maya.post(projects, object{
		"name": " Website Revamp ", "identifier": "web", "description": "New site.\nSoon. ", "lead_id": maya, "visibility": "workspace",
	}).want(t, http.StatusCreated, "").body
	if created["name"] != "Website Revamp" || created["identifier"] != "WEB" || created["description"] != "New site.\nSoon." || created["version"] != 1.0 {
		t.Errorf("created %v", created)
	}
	if lead := created["lead"].(map[string]any); lead["user_id"] != maya || lead["name"] != "Maya" {
		t.Errorf("lead = %v", lead)
	}
	if !slices.Contains(created["permissions"].([]any), any("project.manage")) {
		t.Errorf("the lead has the permissions %v", created["permissions"])
	}
	tm.wantEvent(t, "project.created", created["id"])
	if n := tm.count(t, "SELECT count(*) FROM events WHERE project_id::text = $1", created["id"]); n != 1 {
		t.Errorf("%d events in the project, want 1", n)
	}

	statuses := tm.jon.statuses(webProject)
	if got := fields(statuses, "name"); got != "Backlog Not started Working on Completed" {
		t.Errorf("statuses = %s", got)
	}
	if got := fields(statuses, "category"); got != "open open in_progress done" {
		t.Errorf("categories = %s", got)
	}

	tm.rafi.createProject("OPS")
	tm.priya.createProject("APP")
	tm.ben.post(projects, object{"name": "Mine", "identifier": "MINE"}).want(t, http.StatusForbidden, "forbidden")
	tm.ben.post(projects, object{"name": " ", "identifier": "?"}).want(t, http.StatusForbidden, "forbidden")

	for _, lead := range []string{tm.id(t, "ben@agency.co"), uuid.NewString()} {
		tm.maya.post(projects, object{"name": "New", "identifier": "NEW", "lead_id": lead}).wantProblem(t, "body.lead_id")
	}
	tm.maya.post(projects, object{"name": "  ", "identifier": "NEW"}).wantProblem(t, "body.name")
	if n := tm.count(t, "SELECT count(*) FROM project_identifiers"); n != 3 {
		t.Errorf("%d identifiers are reserved, want 3", n)
	}
}

// E02-REQ-02
func TestProjectIdentifiers(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	first := tm.rafi.createProject("WEB")
	for _, identifier := range []string{"", "W", "TOOLONG", "1AB", "A-B", "ÄB", "A B", "WEB\n"} {
		tm.rafi.post(projects, object{"name": "New", "identifier": identifier}).wantProblem(t, "body.identifier")
	}
	tm.rafi.createProject("A1")
	tm.rafi.createProject("ABCDE6")
	r := tm.rafi.post(projects, object{"name": "New", "identifier": "web"}).want(t, http.StatusConflict, "identifier_taken")
	if !strings.Contains(r.raw, "is or was used by another project") {
		t.Errorf("no reason in %s", r.raw)
	}

	renamed := tm.rafi.patch(webProject, object{"version": 1, "identifier": "site"}).want(t, http.StatusOK, "").body
	if renamed["identifier"] != "SITE" || renamed["id"] != first["id"] {
		t.Errorf("renamed to %v", renamed)
	}
	for _, ref := range []string{"WEB", "web", "SITE", first["id"].(string)} {
		if got := tm.jon.get(projects+"/"+ref).want(t, http.StatusOK, "").body; got["id"] != first["id"] || got["identifier"] != "SITE" {
			t.Errorf("%s leads to %v", ref, got)
		}
	}
	tm.rafi.post(projects, object{"name": "New", "identifier": "WEB"}).want(t, http.StatusConflict, "identifier_taken")
	tm.rafi.patch(projects+"/A1", object{"version": 1, "identifier": "WEB"}).want(t, http.StatusConflict, "identifier_taken")
	// The project itself may go back.
	tm.rafi.patch(webProject, object{"version": 2, "identifier": "WEB"}).want(t, http.StatusOK, "")
	tm.rafi.patch(projects+"/A1", object{"version": 1, "identifier": "SITE"}).want(t, http.StatusConflict, "identifier_taken")
	tm.rafi.patch(webProject, object{"version": 3, "identifier": "NOPE!"}).wantProblem(t, "body.identifier")

	// Another workspace has its own.
	tm.rafi.post("/api/v1/workspaces", object{"name": "Beta", "slug": "beta"}).want(t, http.StatusCreated, "")
	tm.rafi.post("/api/v1/workspaces/beta/projects", object{"name": "Web", "identifier": "WEB"}).want(t, http.StatusCreated, "")

	create := func() response { return tm.rafi.post(projects, object{"name": "New", "identifier": "RACE"}) }
	if got := parallel(create, create, create, create); got[http.StatusCreated] != 1 || got[http.StatusConflict] != 3 {
		t.Errorf("created at the same moment: %v", got)
	}
}

// E02-REQ-03, INV-1
func TestProjectList(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	maya := tm.id(t, "maya@company.com")
	tm.rafi.createProject("WEB", object{"name": "Website 100%", "lead_id": maya})
	tm.rafi.createProject("OPS", object{"name": "Oper_ations"})
	tm.rafi.createProject("SEC", object{"name": "Secret", "visibility": "private", "lead_id": tm.id(t, "priya@company.com")})

	all := tm.rafi.get(projects).want(t, http.StatusOK, "")
	first := all.items(t)[0]
	if first["item_count"] != 0.0 || first["percent_done"] != 0.0 || first["lead"].(map[string]any)["name"] != "Maya" || first["updated_at"] == nil {
		t.Errorf("first = %v", first)
	}
	if all.body["total"] != 3.0 || len(all.body["leads"].([]any)) != 2 {
		t.Errorf("total and leads: %s", all.raw)
	}
	for query, want := range map[string]string{
		"": "WEB OPS SEC", "?search=WEBSITE": "WEB", "?search=ops": "OPS", "?search=%25": "WEB", "?search=_": "OPS",
		"?search=nothing": "", "?lead=" + maya: "WEB", "?lead=" + uuid.NewString(): "", "?limit=1": "WEB",
		"?search=se&lead=" + tm.id(t, "priya@company.com"): "SEC",
	} {
		if got := tm.rafi.identifiers(query); got != want {
			t.Errorf("%q lists %q, want %q", query, got, want)
		}
	}
	next := tm.rafi.get(projects+"?limit=2").want(t, http.StatusOK, "").body["next_cursor"].(string)
	if got := tm.rafi.identifiers("?limit=2&cursor=" + next); got != "SEC" {
		t.Errorf("the second page lists %q", got)
	}
	tm.rafi.get(projects+"?cursor=x").want(t, http.StatusBadRequest, "invalid_cursor")

	// A member who is not in the private project learns nothing about it.
	r := tm.jon.get(projects).want(t, http.StatusOK, "")
	if r.body["total"] != 2.0 || strings.Contains(r.raw, "SEC") || strings.Contains(r.raw, "Priya") {
		t.Errorf("jon gets %s", r.raw)
	}
	if got := tm.jon.identifiers("?search=secret"); got != "" {
		t.Errorf("jon finds %q", got)
	}
	r = tm.ben.get(projects).want(t, http.StatusOK, "")
	if r.body["total"] != 0.0 || len(r.items(t)) != 0 || len(r.body["leads"].([]any)) != 0 {
		t.Errorf("ben gets %s", r.raw)
	}

	for query, c := range map[string]*client{"WEB OPS SEC": tm.priya, "WEB": tm.maya, "": tm.jon} {
		if got := c.identifiers("?manage=true"); got != query {
			t.Errorf("manages %q, want %q", got, query)
		}
	}
}

// INV-5
func TestProjectSettings(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	maya, jon := tm.id(t, "maya@company.com"), tm.id(t, "jon@company.com")
	created := tm.rafi.createProject("WEB", object{"lead_id": maya})
	saved := tm.maya.patch(webProject, object{"version": 1, "name": " Site ", "description": "New"}).want(t, http.StatusOK, "").body
	if saved["name"] != "Site" || saved["description"] != "New" || saved["version"] != 2.0 || saved["lead"] == nil {
		t.Errorf("saved %v", saved)
	}
	changes := tm.changesOf(t, "project.updated")
	if len(changes) != 2 || changes["name"]["old"] != "Project WEB" || changes["name"]["new"] != "Site" {
		t.Errorf("changes = %v", changes)
	}
	// An old version overwrites nothing.
	tm.priya.patch(webProject, object{"version": 1, "name": "Late"}).want(t, http.StatusConflict, "version_conflict")
	if got := tm.rafi.get(webProject).body["name"]; got != "Site" {
		t.Errorf("name = %v", got)
	}
	// Without a change there is nothing to record.
	if again := tm.maya.patch(webProject, object{"version": 2, "name": "Site"}).want(t, http.StatusOK, "").body; again["version"] != 2.0 {
		t.Errorf("version = %v after no change", again["version"])
	}
	tm.wantEvent(t, "project.updated", created["id"])

	tm.jon.patch(webProject, object{"version": 2, "name": "Mine"}).want(t, http.StatusForbidden, "forbidden")
	tm.ben.patch(webProject, object{"version": 2, "name": "Mine"}).want(t, http.StatusNotFound, "not_found")
	tm.maya.patch(webProject, object{"version": 2, "name": " "}).wantProblem(t, "body.name")
	tm.maya.patch(webProject, object{"version": 2, "lead_id": tm.id(t, "ben@agency.co")}).wantProblem(t, "body.lead_id")

	// Who hands over the lead stops managing the project.
	handed := tm.maya.patch(webProject, object{"version": 2, "lead_id": jon}).want(t, http.StatusOK, "").body
	if handed["lead"].(map[string]any)["user_id"] != jon || slices.Contains(handed["permissions"].([]any), any("project.manage")) {
		t.Errorf("handed over: %v", handed)
	}
	tm.maya.patch(webProject, object{"version": 3, "name": "Mine"}).want(t, http.StatusForbidden, "forbidden")
	if none := tm.jon.patch(webProject, object{"version": 3, "lead_id": nil}).want(t, http.StatusOK, "").body; none["lead"] != nil {
		t.Errorf("lead = %v", none["lead"])
	}
}

// E02-REQ-04
func TestStatuses(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB", object{"lead_id": tm.id(t, "maya@company.com")})
	tm.rafi.createProject("OPS")
	review := object{"name": " In review ", "category": "in_progress", "color": "chart-5"}

	created := tm.maya.post(webProject+"/statuses", review).want(t, http.StatusCreated, "").body
	if created["name"] != "In review" || created["category"] != "in_progress" || created["color"] != "chart-5" {
		t.Errorf("created %v", created)
	}
	tm.wantEvent(t, "project_status.created", created["id"])
	path := webProject + "/statuses/" + created["id"].(string)

	tm.priya.post(webProject+"/statuses", object{"name": "IN REVIEW", "category": "done", "color": "chart-1"}).want(t, http.StatusConflict, "status_name_taken")
	tm.rafi.post(projects+"/OPS/statuses", review).want(t, http.StatusCreated, "") // another project has its own
	tm.rafi.post(webProject+"/statuses", object{"name": "Red", "category": "open", "color": "#ff0000"}).want(t, http.StatusUnprocessableEntity, "validation_failed")
	tm.rafi.post(webProject+"/statuses", object{"name": " ", "category": "open", "color": "chart-1"}).wantProblem(t, "body.name")

	changed := tm.priya.patch(path, object{"version": 1, "name": "Checking", "category": "done", "color": "chart-1"}).want(t, http.StatusOK, "").body
	if changed["name"] != "Checking" || changed["category"] != "done" || changed["color"] != "chart-1" || changed["version"] != 2.0 {
		t.Errorf("changed to %v", changed)
	}
	tm.wantEvent(t, "project_status.updated", created["id"])
	tm.maya.patch(path, object{"version": 1, "name": "Late"}).want(t, http.StatusConflict, "version_conflict")
	tm.maya.patch(path, object{"version": 2, "name": "backlog"}).want(t, http.StatusConflict, "status_name_taken")
	tm.maya.patch(path, object{"version": 2, "name": "checking"}).want(t, http.StatusOK, "") // its own name in small letters

	// The status of another project is not in this one.
	tm.rafi.patch(projects+"/OPS/statuses/"+created["id"].(string), object{"version": 3, "name": "X"}).want(t, http.StatusNotFound, "not_found")
	tm.rafi.delete(projects+"/OPS/statuses/"+created["id"].(string)).want(t, http.StatusNotFound, "not_found")

	list := tm.jon.get(webProject+"/statuses").want(t, http.StatusOK, "")
	ids := []any{}
	for _, status := range list.items(t) {
		ids = append([]any{status["id"]}, ids...)
	}
	order := func(ids []any, version any) object { return object{"status_ids": ids, "order_version": version} }
	version := list.body["order_version"]
	reordered := tm.maya.put(webProject+"/status-order", order(ids, version)).want(t, http.StatusOK, "")
	if got := fields(reordered.items(t), "name"); got != "checking Completed Working on Not started Backlog" {
		t.Errorf("the new order is %s", got)
	}
	if got := fields(tm.jon.statuses(webProject), "name"); got != "checking Completed Working on Not started Backlog" {
		t.Errorf("the stored order is %s", got)
	}
	if n := tm.count(t, "SELECT count(*) FROM events WHERE type = 'project.statuses_reordered'"); n != 1 {
		t.Errorf("%d events about the order, want 1", n)
	}
	version = reordered.body["order_version"]
	double := slices.Clone(ids)
	double[0] = double[1]
	foreign := slices.Clone(ids)
	foreign[0] = tm.rafi.status(projects+"/OPS", "Backlog")["id"]
	for name, body := range map[string]object{
		"an old version": order(ids, 1), "a missing status": order(ids[1:], version), "none": order([]any{}, version),
		"a status twice": order(double, version), "a foreign status": order(foreign, version),
	} {
		if r := tm.maya.put(webProject+"/status-order", body); r.status != http.StatusConflict || r.code() != "version_conflict" {
			t.Errorf("%s: %d %s", name, r.status, r.raw)
		}
	}

	// Everyone else gets 403, a guest who does not see the project 404.
	for _, call := range []func(c *client) response{
		func(c *client) response { return c.post(webProject+"/statuses", review) },
		func(c *client) response { return c.patch(path, object{"version": 3, "name": "X"}) },
		func(c *client) response { return c.delete(path) },
		func(c *client) response { return c.put(webProject+"/status-order", order(ids, version)) },
	} {
		call(tm.jon).want(t, http.StatusForbidden, "forbidden")
		call(tm.ben).want(t, http.StatusNotFound, "not_found")
	}
}

// E02-REQ-05
func TestDeleteStatus(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	rafi := tm.rafi
	rafi.createProject("WEB")
	rafi.createProject("OPS")
	id := func(name string) string { return rafi.status(webProject, name)["id"].(string) }
	path := func(name string) string { return webProject + "/statuses/" + id(name) }

	backlog, notStarted := id("Backlog"), id("Not started")
	var items []string
	for range 3 {
		items = append(items, rafi.createItem("WEB", "Something")["id"].(string))
	}
	other := rafi.createItem("OPS", "Elsewhere")
	rafi.archive(items[2]) // it still has the status when it comes back
	r := rafi.delete(path("Backlog")).want(t, http.StatusConflict, "status_in_use")
	if !strings.Contains(r.raw, "3 work items have this status") {
		t.Errorf("no number in %s", r.raw)
	}
	for _, replacement := range []string{backlog, uuid.NewString(), rafi.status(projects+"/OPS", "Backlog")["id"].(string)} {
		rafi.delete(path("Backlog")+"?replacement="+replacement).wantProblem(t, "query.replacement")
	}
	if got := rafi.item(items[0]); got["status_id"] != backlog || got["version"] != 1.0 {
		t.Errorf("a refused deletion left %v", got)
	}
	rafi.delete(path("Backlog")+"?replacement="+notStarted).want(t, http.StatusNoContent, "")
	rafi.restore(items[2])
	for _, id := range items {
		if got := rafi.item(id); got["status_id"] != notStarted || got["version"] != 2.0 {
			t.Errorf("after the deletion there is %v", got)
		}
		tm.wantEvent(t, "work_item.updated", id)
	}
	if got := rafi.item(other["id"].(string)); got["version"] != 1.0 {
		t.Errorf("the deletion changed %v in another project", got)
	}
	if changes := tm.changesOf(t, "work_item.updated"); changes["status_id"]["old"] != backlog || changes["status_id"]["new"] != notStarted {
		t.Errorf("changes = %v", changes)
	}
	tm.wantEvent(t, "project_status.deleted", backlog)
	if changes := tm.changesOf(t, "project_status.deleted"); changes["name"]["old"] != "Backlog" || changes["replacement_id"]["new"] != notStarted {
		t.Errorf("changes = %v", changes)
	}

	// Without the last open or done status, the project could not be used.
	for _, name := range []string{"Not started", "Completed"} {
		rafi.delete(path(name)).want(t, http.StatusConflict, "last_status")
		rafi.delete(path(name)+"?replacement="+id("Working on")).want(t, http.StatusConflict, "last_status")
		rafi.patch(path(name), object{"version": 1, "category": "in_progress"}).want(t, http.StatusConflict, "last_status")
	}
	rafi.delete(path("Working on")).want(t, http.StatusNoContent, "") // no items, no replacement
	if got := fields(rafi.statuses(webProject), "name"); got != "Not started Completed" {
		t.Errorf("left: %s", got)
	}
	rafi.delete(webProject+"/statuses/"+backlog).want(t, http.StatusNotFound, "not_found")

	// Two people cannot delete the last two open statuses at the same moment.
	next := rafi.post(webProject+"/statuses", object{"name": "Next", "category": "open", "color": "chart-1"}).want(t, http.StatusCreated, "").body["id"].(string)
	got := parallel(
		func() response { return rafi.delete(webProject + "/statuses/" + next) },
		func() response { return rafi.delete(webProject + "/statuses/" + notStarted) },
	)
	if got[http.StatusNoContent] != 1 || got[http.StatusConflict] != 1 {
		t.Errorf("deleted at the same moment: %v", got)
	}
}

// E02-REQ-06
func TestLabels(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	bug := object{"group": "type", "name": " Bug ", "description": " Something broke ", "color": "destructive"}
	created := tm.priya.post(labels, bug).want(t, http.StatusCreated, "").body
	if created["name"] != "Bug" || created["description"] != "Something broke" || created["group"] != "type" || created["color"] != "destructive" {
		t.Errorf("created %v", created)
	}
	tm.wantEvent(t, "label.created", created["id"])
	path := labels + "/" + created["id"].(string)
	tm.rafi.post(labels, object{"group": "type", "name": "bug", "color": "chart-1"}).want(t, http.StatusConflict, "label_name_taken")
	tm.rafi.post(labels, object{"group": "area", "name": "Bug", "color": "chart-1"}).want(t, http.StatusCreated, "") // a group of its own
	feature := tm.rafi.post(labels, object{"group": "type", "name": "100%", "color": "chart-1"}).want(t, http.StatusCreated, "").body
	tm.rafi.post(labels, object{"group": "type", "name": " ", "color": "chart-1"}).wantProblem(t, "body.name")

	changed := tm.rafi.patch(path, object{"version": 1, "name": "Defect", "color": "chart-2"}).want(t, http.StatusOK, "").body
	if changed["name"] != "Defect" || changed["color"] != "chart-2" || changed["description"] != "Something broke" || changed["version"] != 2.0 {
		t.Errorf("changed to %v", changed)
	}
	tm.wantEvent(t, "label.updated", created["id"])
	tm.priya.patch(path, object{"version": 1, "name": "Late"}).want(t, http.StatusConflict, "version_conflict")
	tm.priya.patch(path, object{"version": 2, "name": "100%"}).want(t, http.StatusConflict, "label_name_taken")

	for query, want := range map[string]string{
		"": "Defect Bug 100%", "?group=type": "Defect 100%", "?group=area": "Bug", "?search=%25": "100%", "?search=BROKE": "Defect", "?limit=1": "Defect",
	} {
		if got := fields(tm.ben.get(labels+query).want(t, http.StatusOK, "").items(t), "name"); got != want {
			t.Errorf("%q lists %q, want %q", query, got, want)
		}
	}

	for _, c := range []*client{tm.maya, tm.ben} {
		c.post(labels, bug).want(t, http.StatusForbidden, "forbidden")
		c.patch(path, object{"version": 2, "name": "Mine"}).want(t, http.StatusForbidden, "forbidden")
		c.delete(path).want(t, http.StatusForbidden, "forbidden")
	}
	tm.rafi.delete(labels+"/"+feature["id"].(string)).want(t, http.StatusNoContent, "")
	tm.wantEvent(t, "label.deleted", feature["id"])
	tm.rafi.delete(labels+"/"+feature["id"].(string)).want(t, http.StatusNotFound, "not_found")
}

// E02-REQ-07, E02-REQ-08
func TestShareWithAGuest(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	ben, maya, jon := tm.id(t, "ben@agency.co"), tm.id(t, "maya@company.com"), tm.id(t, "jon@company.com")
	shared := tm.rafi.createProject("WEB", object{"lead_id": maya})
	tm.rafi.createProject("OPS")

	hidden := func(ref string) {
		t.Helper()
		missing := tm.ben.get(projects + "/NOPE")
		for _, path := range []string{"", "/statuses", "/members"} {
			// Word for word the answer for a project that does not exist.
			if r := tm.ben.get(projects + "/" + ref + path); r.status != http.StatusNotFound || r.body["detail"] != missing.body["detail"] {
				t.Errorf("GET %s%s = %d %s", ref, path, r.status, r.raw)
			}
		}
	}
	hidden("WEB")
	hidden(shared["id"].(string))

	tm.maya.put(webProject+"/members/"+ben, nil).want(t, http.StatusNoContent, "")
	tm.maya.put(webProject+"/members/"+ben, nil).want(t, http.StatusNoContent, "") // twice is fine
	tm.wantEvent(t, "project_member.added", ben)
	got := tm.ben.get(webProject).want(t, http.StatusOK, "").body
	if want := []any{"project.view", "work_item.create", "work_item.edit", "page.create", "page.edit", "comment.create", "attachment.create"}; !slices.Equal(got["permissions"].([]any), want) {
		t.Errorf("ben has the permissions %v", got["permissions"])
	}
	if got := tm.ben.identifiers(""); got != "WEB" {
		t.Errorf("ben sees %q", got)
	}
	tm.ben.get(webProject+"/members").want(t, http.StatusForbidden, "forbidden")
	tm.ben.patch(webProject, object{"version": 1, "name": "Mine"}).want(t, http.StatusForbidden, "forbidden")
	hidden("OPS")
	people := tm.maya.get(webProject+"/members?role=guest").want(t, http.StatusOK, "").items(t)
	if len(people) != 1 || people[0]["email"] != "ben@agency.co" || people[0]["is_lead"] != false {
		t.Errorf("people = %v", people)
	}

	// Members see it anyway, and someone from outside cannot be added.
	stranger := tm.addUser(t, "eve@example.com").get("/api/v1/me").want(t, http.StatusOK, "").body["id"].(string)
	for _, target := range []string{jon, stranger, uuid.NewString()} {
		tm.rafi.put(webProject+"/members/"+target, nil).wantProblem(t, "path.user_id")
	}
	tm.jon.put(webProject+"/members/"+ben, nil).want(t, http.StatusForbidden, "forbidden")
	tm.jon.delete(webProject+"/members/"+ben).want(t, http.StatusForbidden, "forbidden")
	tm.jon.get(webProject+"/members").want(t, http.StatusForbidden, "forbidden")

	tm.priya.delete(webProject+"/members/"+ben).want(t, http.StatusNoContent, "")
	tm.wantEvent(t, "project_member.removed", ben)
	hidden("WEB")
	if got := tm.ben.identifiers(""); got != "" {
		t.Errorf("ben still sees %q", got)
	}
	tm.priya.delete(webProject+"/members/"+ben).want(t, http.StatusNotFound, "not_found")
}

// E02-REQ-09
func TestPrivateProject(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	ben, maya, jon := tm.id(t, "ben@agency.co"), tm.id(t, "maya@company.com"), tm.id(t, "jon@company.com")
	tm.maya.createProject("WEB", object{"lead_id": maya})
	tm.rafi.put(webProject+"/members/"+ben, nil).want(t, http.StatusNoContent, "")
	tm.jon.get(webProject).want(t, http.StatusOK, "")

	tm.maya.patch(webProject, object{"version": 1, "visibility": "private"}).want(t, http.StatusOK, "")
	tm.jon.get(webProject).want(t, http.StatusNotFound, "not_found")
	tm.jon.get(webProject+"/statuses").want(t, http.StatusNotFound, "not_found")
	tm.jon.patch(webProject, object{"version": 2, "name": "Mine"}).want(t, http.StatusNotFound, "not_found")
	if got := tm.jon.identifiers(""); got != "" {
		t.Errorf("jon sees %q", got)
	}
	// The lead and the people in it stay, owners and admins see it anyway.
	for _, c := range []*client{tm.rafi, tm.priya, tm.maya, tm.ben} {
		if got := c.identifiers(""); got != "WEB" {
			t.Errorf("sees %q", got)
		}
	}
	people := tm.maya.get(webProject+"/members").want(t, http.StatusOK, "").items(t)
	if got := fields(people, "name"); got != "Ben Maya" || people[1]["is_lead"] != true {
		t.Errorf("people = %v", people)
	}

	tm.maya.put(webProject+"/members/"+jon, nil).want(t, http.StatusNoContent, "")
	tm.jon.get(webProject).want(t, http.StatusOK, "")
	tm.jon.patch(webProject, object{"version": 2, "name": "Mine"}).want(t, http.StatusForbidden, "forbidden")
	tm.maya.put(webProject+"/members/"+tm.id(t, "priya@company.com"), nil).wantProblem(t, "path.user_id")
	tm.rafi.delete(webProject+"/members/"+maya).want(t, http.StatusConflict, "project_lead")

	tm.maya.patch(webProject, object{"version": 2, "lead_id": jon}).want(t, http.StatusOK, "")
	tm.maya.get(webProject).want(t, http.StatusOK, "") // still in it, but not the lead
	tm.jon.delete(webProject+"/members/"+maya).want(t, http.StatusNoContent, "")
	tm.maya.get(webProject).want(t, http.StatusNotFound, "not_found")

	// The same in a single save: private and another lead at once.
	tm.rafi.createProject("OPS", object{"lead_id": maya})
	tm.maya.patch(projects+"/OPS", object{"version": 1, "visibility": "private", "lead_id": jon}).want(t, http.StatusOK, "")
	for _, c := range []*client{tm.maya, tm.jon} {
		c.get(projects+"/OPS").want(t, http.StatusOK, "")
	}

	// A new lead gets in, and the person who creates a private project stays in.
	tm.jon.patch(webProject, object{"version": 3, "lead_id": maya}).want(t, http.StatusOK, "")
	tm.maya.get(webProject).want(t, http.StatusOK, "")
	tm.maya.createProject("SEC", object{"visibility": "private", "lead_id": jon})
	for _, c := range []*client{tm.maya, tm.jon} {
		c.get(projects+"/SEC").want(t, http.StatusOK, "")
	}
	if n := tm.count(t, "SELECT count(*) FROM project_members m JOIN projects p ON p.id = m.project_id WHERE p.identifier = 'SEC'"); n != 2 {
		t.Errorf("%d people in SEC, want 2", n)
	}
}

// E02-REQ-10
func TestArchiveProject(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	ben := tm.id(t, "ben@agency.co")
	created := tm.rafi.createProject("WEB", object{"lead_id": tm.id(t, "maya@company.com")})
	tm.rafi.put(webProject+"/members/"+ben, nil).want(t, http.StatusNoContent, "")
	before, statuses := tm.maya.get(webProject).raw, tm.maya.get(webProject+"/statuses").raw
	status := webProject + "/statuses/" + tm.rafi.status(webProject, "Backlog")["id"].(string)

	tm.jon.post(webProject+"/archive", nil).want(t, http.StatusForbidden, "forbidden")
	tm.ben.post(webProject+"/archive", nil).want(t, http.StatusForbidden, "forbidden")
	tm.maya.post(webProject+"/archive", nil).want(t, http.StatusNoContent, "")
	tm.wantEvent(t, "project.archived", created["id"])

	for _, c := range []*client{tm.rafi, tm.maya, tm.jon, tm.ben} {
		if r := c.get(projects).want(t, http.StatusOK, ""); len(r.items(t)) != 0 || r.body["total"] != 0.0 || len(r.body["leads"].([]any)) != 0 {
			t.Errorf("listed: %s", r.raw)
		}
		c.get(webProject).want(t, http.StatusNotFound, "not_found")
	}
	for _, call := range []struct {
		method, path string
		body         any
	}{
		{http.MethodGet, webProject + "/statuses", nil},
		{http.MethodGet, webProject + "/members", nil},
		{http.MethodPatch, webProject, object{"version": 1, "name": "X"}},
		{http.MethodPost, webProject + "/archive", nil},
		{http.MethodPost, webProject + "/statuses", object{"name": "X", "category": "open", "color": "chart-1"}},
		{http.MethodPatch, status, object{"version": 1, "name": "X"}},
		{http.MethodDelete, status, nil},
		{http.MethodPut, webProject + "/status-order", object{"status_ids": []string{}, "order_version": 1}},
		{http.MethodPut, webProject + "/members/" + ben, nil},
		{http.MethodDelete, webProject + "/members/" + ben, nil},
	} {
		if r := tm.rafi.do(call.method, call.path, call.body); r.status != http.StatusNotFound || r.code() != "not_found" {
			t.Errorf("%s %s = %d %s", call.method, call.path, r.status, r.raw)
		}
	}
	tm.rafi.post(projects, object{"name": "New", "identifier": "WEB"}).want(t, http.StatusConflict, "identifier_taken")

	tm.jon.post(webProject+"/restore", nil).want(t, http.StatusForbidden, "forbidden")
	tm.ben.post(webProject+"/restore", nil).want(t, http.StatusForbidden, "forbidden")
	restored := tm.maya.post(webProject+"/restore", nil).want(t, http.StatusOK, "")
	if restored.body["id"] != created["id"] || tm.maya.get(webProject).raw != before || tm.maya.get(webProject+"/statuses").raw != statuses {
		t.Errorf("came back as %s, was %s", restored.raw, before)
	}
	tm.wantEvent(t, "project.restored", created["id"])
	tm.maya.post(webProject+"/restore", nil).want(t, http.StatusOK, "") // twice is fine
	tm.wantEvent(t, "project.restored", created["id"])
	tm.ben.get(webProject).want(t, http.StatusOK, "") // still shared

	// Someone who did not see it before does not learn that it is archived.
	tm.rafi.patch(webProject, object{"version": 1, "visibility": "private"}).want(t, http.StatusOK, "")
	tm.rafi.post(webProject+"/archive", nil).want(t, http.StatusNoContent, "")
	tm.jon.post(webProject+"/restore", nil).want(t, http.StatusNotFound, "not_found")
	tm.exec(t, "UPDATE projects SET archived_at = now() - interval '90 days'")
	tm.rafi.post(webProject+"/restore", nil).want(t, http.StatusNotFound, "not_found")
}

// E02-REQ-04
func TestLeadLosesTheProject(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	maya, jon := tm.id(t, "maya@company.com"), tm.id(t, "jon@company.com")
	first := tm.rafi.createProject("WEB", object{"lead_id": maya})
	secret := tm.rafi.createProject("SEC", object{"lead_id": maya, "visibility": "private"})
	tm.rafi.createProject("OPS", object{"lead_id": jon})
	gone := tm.rafi.createProject("OLD", object{"lead_id": jon, "visibility": "private"})
	tm.rafi.post(projects+"/OLD/archive", nil).want(t, http.StatusNoContent, "")

	// Another role that can lead changes nothing.
	tm.rafi.setRole(tm.rafi.member("maya@company.com"), "admin").want(t, http.StatusNoContent, "")
	if tm.rafi.get(webProject).body["lead"] == nil {
		t.Error("an admin lost the lead")
	}
	tm.rafi.setRole(tm.rafi.member("maya@company.com"), "guest").want(t, http.StatusNoContent, "")
	for _, p := range []map[string]any{first, secret} {
		got := tm.rafi.get(projects+"/"+p["id"].(string)).want(t, http.StatusOK, "").body
		if got["lead"] != nil || got["version"] != 2.0 {
			t.Errorf("%v still has the lead %v in version %v", p["identifier"], got["lead"], got["version"])
		}
		tm.wantEvent(t, "project.updated", p["id"])
	}
	// As a guest she keeps the projects that she was added to.
	if got := tm.maya.identifiers(""); got != "SEC" {
		t.Errorf("maya sees %q", got)
	}

	tm.rafi.remove(tm.rafi.member("jon@company.com")).want(t, http.StatusNoContent, "")
	if tm.rafi.get(projects + "/OPS").body["lead"] != nil {
		t.Error("jon still leads OPS")
	}
	tm.wantEvent(t, "project.updated", gone["id"]) // also in archived projects
	if n := tm.count(t, "SELECT count(*) FROM project_members WHERE user_id::text = $1", jon); n != 0 {
		t.Errorf("jon is still in %d projects", n)
	}
	tm.wantEvent(t, "project_member.removed", jon)
	tm.maya.delete(acme+"/members/"+maya).want(t, http.StatusNoContent, "")
	if n := tm.count(t, "SELECT count(*) FROM project_members WHERE user_id::text = $1", maya); n != 0 {
		t.Errorf("maya is still in %d projects", n)
	}
	// Being invited again does not bring the projects back.
	tm.maya.accept(tokenOf(t, tm.rafi.invite("maya@company.com", "guest")["url"])).want(t, http.StatusOK, "")
	if got := tm.maya.identifiers(""); got != "" {
		t.Errorf("maya sees %q after coming back", got)
	}
}

// Changing the lead while that person leaves must neither fail nor leave a lead from outside.
func TestLeadLeavesAtTheSameMoment(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	jon := tm.rafi.member("jon@company.com")
	tm.rafi.createProject("WEB")
	tm.rafi.createProject("OPS", object{"lead_id": jon["user_id"]})
	got := parallel(
		func() response { return tm.priya.patch(webProject, object{"version": 1, "lead_id": jon["user_id"]}) },
		func() response { return tm.rafi.remove(jon) },
		func() response { return tm.priya.patch(projects+"/OPS", object{"version": 1, "name": "Operations"}) },
	)
	if got[http.StatusInternalServerError] != 0 || got[http.StatusNoContent] != 1 {
		t.Errorf("statuses: %v", got)
	}
	if n := tm.count(t, "SELECT count(*) FROM projects WHERE lead_id IS NOT NULL"); n != 0 {
		t.Errorf("%d projects are led by someone who left", n)
	}
}

// INV-1: nothing of a workspace can be reached from another one.
func TestProjectsOfOtherWorkspacesAreInvisible(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	ben := tm.id(t, "ben@agency.co")
	created := tm.rafi.createProject("WEB", object{"lead_id": tm.id(t, "maya@company.com")})
	tm.rafi.put(webProject+"/members/"+ben, nil).want(t, http.StatusNoContent, "")
	status := tm.rafi.status(webProject, "Backlog")["id"].(string)
	label := tm.rafi.post(labels, object{"group": "type", "name": "Bug", "color": "chart-1"}).want(t, http.StatusCreated, "").body["id"].(string)
	item := tm.rafi.createItem("WEB", "Secret", object{"label_ids": []string{label}, "assignee_id": ben, "description": "Hidden"})
	eve := tm.addUser(t, "eve@example.com")
	const beta = "/api/v1/workspaces/beta"
	eve.post("/api/v1/workspaces", object{"name": "Beta", "slug": "beta"}).want(t, http.StatusCreated, "")
	eve.post(beta+"/projects", object{"name": "Own", "identifier": "OWN"}).want(t, http.StatusCreated, "")
	own := eve.post(beta+"/projects/OWN/work-items", object{"title": "Own"}).want(t, http.StatusCreated, "").body["id"].(string)
	itemID := item["id"].(string)

	id := created["id"].(string)
	for _, base := range []string{acme, beta} {
		for _, call := range []struct {
			method, path string
			body         any
		}{
			{http.MethodGet, "/projects/" + id, nil},
			{http.MethodGet, "/projects/WEB", nil},
			{http.MethodPatch, "/projects/" + id, object{"version": 1, "name": "Eve's"}},
			{http.MethodPost, "/projects/" + id + "/archive", nil},
			{http.MethodPost, "/projects/" + id + "/restore", nil},
			{http.MethodGet, "/projects/" + id + "/statuses", nil},
			{http.MethodPost, "/projects/" + id + "/statuses", object{"name": "X", "category": "open", "color": "chart-1"}},
			{http.MethodPut, "/projects/" + id + "/status-order", object{"status_ids": []string{status}, "order_version": 1}},
			{http.MethodPatch, "/projects/" + id + "/statuses/" + status, object{"version": 1, "name": "X"}},
			{http.MethodDelete, "/projects/" + id + "/statuses/" + status, nil},
			{http.MethodPatch, "/projects/OWN/statuses/" + status, object{"version": 1, "name": "X"}},
			{http.MethodDelete, "/projects/OWN/statuses/" + status, nil},
			{http.MethodGet, "/projects/" + id + "/members", nil},
			{http.MethodPut, "/projects/" + id + "/members/" + ben, nil},
			{http.MethodDelete, "/projects/" + id + "/members/" + ben, nil},
			{http.MethodDelete, "/projects/OWN/members/" + ben, nil},
			{http.MethodPatch, "/labels/" + label, object{"version": 1, "name": "X"}},
			{http.MethodDelete, "/labels/" + label, nil},
			{http.MethodGet, "/projects/" + id + "/work-items", nil},
			{http.MethodPost, "/projects/" + id + "/work-items", object{"title": "X"}},
			{http.MethodGet, "/projects/" + id + "/work-item-groups", nil},
			{http.MethodGet, "/projects/" + id + "/people", nil},
			{http.MethodGet, "/projects/" + id + "/overview", nil},
			{http.MethodGet, "/work-items/" + itemID, nil},
			{http.MethodGet, "/work-items/WEB-1", nil},
			{http.MethodPatch, "/work-items/" + itemID, object{"version": 1, "title": "Eve's"}},
			{http.MethodPatch, "/work-items", object{"items": []object{{"id": itemID, "version": 1}}, "priority": "low"}},
			{http.MethodPost, "/work-items/archive", object{"ids": []string{itemID}}},
			{http.MethodPost, "/work-items/restore", object{"ids": []string{itemID}}},
		} {
			if r := eve.do(call.method, base+call.path, call.body); r.status != http.StatusNotFound || r.code() != "not_found" {
				t.Errorf("%s %s%s = %d %s", call.method, base, call.path, r.status, r.raw)
			}
		}
	}
	for _, path := range []string{"/projects", "/labels"} {
		eve.get(acme+path).want(t, http.StatusNotFound, "not_found")
		eve.post(acme+path, object{"name": "X"}).want(t, http.StatusNotFound, "not_found")
	}
	eve.put(beta+"/projects/OWN/members/"+ben, nil).wantProblem(t, "path.user_id")
	eve.patch(beta+"/projects/OWN", object{"version": 1, "lead_id": ben}).wantProblem(t, "body.lead_id")
	for field, value := range map[string]any{"status_id": status, "assignee_id": ben, "label_ids": []string{label}} {
		eve.patch(beta+"/work-items/"+own, object{"version": 1, field: value}).wantProblem(t, "body."+field)
	}
	for _, filter := range []string{"status=" + status, "assignee=" + ben, "label=" + label, "group_by=status&group=" + status} {
		if r := eve.get(beta+"/projects/OWN/work-items?"+filter).want(t, http.StatusOK, ""); len(r.items(t)) != 0 {
			t.Errorf("%s finds %s", filter, r.raw)
		}
	}
	if got := tm.rafi.item(itemID); got["title"] != "Secret" || got["version"] != 1.0 {
		t.Errorf("the work item is now %v", got)
	}
	if r := eve.get(beta + "/projects"); r.body["total"] != 1.0 || strings.Contains(r.raw, id) {
		t.Errorf("beta lists %s", r.raw)
	}
	if r := eve.get(beta + "/archive"); r.body["project_total"] != 0.0 || r.body["work_item_total"] != 0.0 || len(r.items(t)) != 0 {
		t.Errorf("beta lists %s", r.raw)
	}
	if r := eve.get(beta + "/labels"); r.body["total"] != 0.0 {
		t.Errorf("beta lists %s", r.raw)
	}
	if got := tm.rafi.get(webProject).want(t, http.StatusOK, "").body; got["name"] != created["name"] || got["version"] != 1.0 {
		t.Errorf("the project is now %v", got)
	}

	// Row-Level Security hides the rows again, also from a query that forgets the workspace.
	if err := tm.app.db.InGlobal(t.Context(), func(tx pgx.Tx) error {
		for _, table := range []string{"projects", "project_identifiers", "project_members", "project_statuses", "labels", "work_items", "work_item_labels", "documents"} {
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
