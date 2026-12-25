package main

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

const workItems = acme + "/work-items"

func (c *client) createItem(project, title string, more ...object) map[string]any {
	c.t.Helper()
	body := object{"title": title}
	for _, fields := range more {
		for name, value := range fields {
			body[name] = value
		}
	}
	return c.post(projects+"/"+project+"/work-items", body).want(c.t, http.StatusCreated, "").body
}

// item returns a work item by its ID or code.
func (c *client) item(ref string) map[string]any {
	c.t.Helper()
	return c.get(workItems+"/"+ref).want(c.t, http.StatusOK, "").body
}

func (c *client) archive(ids ...string) {
	c.t.Helper()
	c.post(workItems+"/archive", object{"ids": ids}).want(c.t, http.StatusNoContent, "")
}

func (c *client) restore(ids ...string) {
	c.t.Helper()
	c.post(workItems+"/restore", object{"ids": ids}).want(c.t, http.StatusNoContent, "")
}

func (c *client) createLabel(group, name string) string {
	c.t.Helper()
	return c.post(labels, object{"group": group, "name": name, "color": "chart-1"}).want(c.t, http.StatusCreated, "").body["id"].(string)
}

// titles returns what the list of the project WEB shows.
func (c *client) titles(query string) string {
	c.t.Helper()
	return fields(c.get(webProject+"/work-items?"+query).want(c.t, http.StatusOK, "").items(c.t), "title")
}

// groups returns the groups of the project WEB as "Backlog 2, Completed 1".
func (c *client) groups(query string) string {
	c.t.Helper()
	var got []string
	for _, group := range c.get(webProject+"/work-item-groups?"+query).want(c.t, http.StatusOK, "").body["groups"].([]any) {
		g := group.(map[string]any)
		got = append(got, fmt.Sprintf("%s %v", g["name"], g["count"]))
	}
	return strings.Join(got, ", ")
}

func personID(item map[string]any, field string) any {
	person, _ := item[field].(map[string]any)
	return person["user_id"]
}

// E02-REQ-11
func TestCreateWorkItem(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	tm.rafi.createProject("OPS")
	first := tm.maya.createItem("WEB", "  Fix the header  ")
	if first["code"] != "WEB-1" || first["title"] != "Fix the header" || first["priority"] != "none" || first["version"] != 1.0 ||
		first["status_id"] != tm.rafi.status(webProject, "Backlog")["id"] || first["can_archive"] != true {
		t.Errorf("created %v", first)
	}
	if personID(first, "created_by") != tm.id(t, "maya@company.com") || first["assignee"] != nil || first["due_date"] != nil || first["estimate"] != nil {
		t.Errorf("created %v", first)
	}
	tm.wantEvent(t, "work_item.created", first["id"])
	if second := tm.maya.createItem("web", "Second"); second["code"] != "WEB-2" {
		t.Errorf("the second one is %v", second["code"])
	}
	if other := tm.maya.createItem("OPS", "Elsewhere"); other["code"] != "OPS-1" {
		t.Errorf("another project starts with %v", other["code"])
	}

	items := webProject + "/work-items"
	for _, title := range []string{"", "   ", strings.Repeat("a", 256), "two\nlines"} {
		tm.maya.post(items, object{"title": title}).wantProblem(t, "body.title")
	}
	tm.maya.createItem("WEB", strings.Repeat("ä", 255))
	if got := tm.count(t, "SELECT next_number FROM projects WHERE identifier = 'WEB'"); got != 4 {
		t.Errorf("the next number is %d, want 4", got)
	}

	// The project may get another identifier. Codes from before still lead to the work item.
	tm.rafi.patch(webProject, object{"version": 1, "identifier": "SITE"}).want(t, http.StatusOK, "")
	for _, ref := range []string{"WEB-1", "site-1", first["id"].(string)} {
		if got := tm.jon.item(ref); got["id"] != first["id"] || got["code"] != "SITE-1" {
			t.Errorf("%s leads to %v", ref, got)
		}
	}
	for _, ref := range []string{"WEB-99", "NOPE-1", "WEB-0", "WEB", "x", uuid.NewString(), "WEB-999999999999"} {
		tm.jon.get(workItems+"/"+ref).want(t, http.StatusNotFound, "not_found")
	}
}

// E02-REQ-11, AD-6
func TestWorkItemDescription(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	item := tm.rafi.createItem("WEB", "With text", object{"description": " First line\n\nThird <b>line</b>\n"})
	if n := tm.count(t, `SELECT count(*) FROM documents d JOIN work_items w ON w.document_id = d.id AND d.owner_id = w.id
		WHERE w.id::text = $1 AND d.owner_type = 'work_item' AND d.version = 1 AND d.plain_text = E'First line\n\nThird <b>line</b>' AND d.seed = d.content
		AND jsonb_array_length(d.seed) = 3 AND d.seed->0->>'type' = 'paragraph' AND d.seed->0->'content'->0->>'text' = 'First line'
		AND d.seed->1->'content' = '[]' AND d.seed->0->>'id' <> d.seed->1->>'id'`, item["id"]); n != 1 {
		t.Errorf("the description is stored as %s", tm.text(t, "SELECT seed::text FROM documents"))
	}
	tm.rafi.createItem("WEB", "Without", object{"description": " \n "})
	if n := tm.count(t, "SELECT count(*) FROM documents"); n != 1 {
		t.Errorf("%d documents, want 1", n)
	}
}

// E02-REQ-11: 20 people get 20 codes in a row, and a failed creation uses none up.
func TestCreateWorkItemsAtTheSameTime(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	var calls []func() response
	for n := range 25 {
		title, assignee := fmt.Sprintf("Item %d", n), any(nil)
		if n%5 == 4 {
			assignee = uuid.NewString()
		}
		client := []*client{tm.rafi, tm.maya, tm.jon}[n%3]
		calls = append(calls, func() response {
			body := object{"title": title}
			if assignee != nil {
				body["assignee_id"] = assignee
			}
			return client.post(webProject+"/work-items", body)
		})
	}
	if got := parallel(calls...); got[http.StatusCreated] != 20 || got[http.StatusUnprocessableEntity] != 5 {
		t.Fatalf("answers: %v", got)
	}
	if n := tm.count(t, "SELECT count(DISTINCT number) FROM work_items WHERE number BETWEEN 1 AND 20"); n != 20 {
		t.Errorf("%d different numbers from 1 to 20", n)
	}
	if n := tm.count(t, "SELECT count(DISTINCT rank) FROM work_items"); n != 20 {
		t.Errorf("%d different ranks", n)
	}
	// New ones go to the end of the order that people choose themselves.
	last := tm.rafi.createItem("WEB", "Last")
	if got := tm.rafi.get(webProject + "/work-items?sort=manual").items(t); got[20]["id"] != last["id"] || got[0]["code"] != "WEB-1" {
		t.Errorf("the order is %s", fields(got, "code"))
	}
}

// E02-REQ-12
func TestWorkItemFields(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	tm.rafi.createProject("OPS")
	maya, ben := tm.id(t, "maya@company.com"), tm.id(t, "ben@agency.co")
	working, elsewhere := tm.rafi.status(webProject, "Working on")["id"], tm.rafi.status(projects+"/OPS", "Backlog")["id"]
	bug, feature := tm.rafi.createLabel("type", "Bug"), tm.rafi.createLabel("type", "Feature")
	web, docs := tm.rafi.createLabel("area", "Web"), tm.rafi.createLabel("area", "Docs")

	item := tm.jon.createItem("WEB", "All", object{
		"status_id": working, "priority": "urgent", "assignee_id": maya, "label_ids": []string{bug, web, docs, web}, "due_date": "2026-11-12", "estimate": 100,
	})
	if item["status_id"] != working || item["priority"] != "urgent" || personID(item, "assignee") != maya || len(item["label_ids"].([]any)) != 3 ||
		item["due_date"] != "2026-11-12" || item["estimate"] != 100.0 {
		t.Errorf("created %v", item)
	}

	path := workItems + "/" + item["id"].(string)
	for _, wrong := range []struct {
		field string
		value any
	}{
		{"label_ids", []string{bug, feature}}, {"label_ids", []string{uuid.NewString()}}, {"status_id", elsewhere}, {"status_id", uuid.NewString()},
		{"assignee_id", ben}, {"assignee_id", uuid.NewString()}, {"estimate", 101}, {"estimate", -1}, {"estimate", 1.5}, {"priority", "highest"},
		{"due_date", "2026-02-30"}, {"due_date", "soon"}, {"title", " "},
	} {
		tm.jon.patch(path, object{"version": 1, wrong.field: wrong.value}).wantProblem(t, "body."+wrong.field)
		tm.jon.post(webProject+"/work-items", object{"title": "New", wrong.field: wrong.value}).want(t, http.StatusUnprocessableEntity, "validation_failed")
	}

	changed := tm.jon.patch(path, object{
		"version": 1, "title": " Everything ", "priority": "low", "assignee_id": nil, "label_ids": []string{feature}, "due_date": nil, "estimate": nil,
	}).want(t, http.StatusOK, "").body
	if changed["title"] != "Everything" || changed["priority"] != "low" || changed["assignee"] != nil || changed["due_date"] != nil || changed["estimate"] != nil ||
		!slices.Equal(changed["label_ids"].([]any), []any{feature}) || changed["version"] != 2.0 || changed["status_id"] != working {
		t.Errorf("changed to %v", changed)
	}
	changes := tm.changesOf(t, "work_item.updated")
	if len(changes) != 6 || changes["due_date"]["old"] != "2026-11-12" || changes["due_date"]["new"] != nil || changes["assignee_id"]["old"] != maya ||
		changes["title"]["old"] != "All" || changes["title"]["new"] != "Everything" || changes["estimate"]["old"] != 100.0 || len(changes["label_ids"]["old"].([]any)) != 3 {
		t.Errorf("changes = %v", changes)
	}
	if got := tm.jon.patch(path, object{"version": 2, "label_ids": []string{}, "estimate": 0}).want(t, http.StatusOK, "").body; len(got["label_ids"].([]any)) != 0 || got["estimate"] != 0.0 {
		t.Errorf("changed to %v", got)
	}

	// A guest can have work items as long as they see the project.
	tm.rafi.put(webProject+"/members/"+ben, nil).want(t, http.StatusNoContent, "")
	if got := tm.jon.patch(path, object{"version": 3, "assignee_id": ben}).want(t, http.StatusOK, "").body; personID(got, "assignee") != ben {
		t.Errorf("changed to %v", got)
	}
}

// E02-REQ-13, E02-REQ-14
func TestListWorkItems(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	maya, jon := tm.id(t, "maya@company.com"), tm.id(t, "jon@company.com")
	status := func(name string) string { return tm.rafi.status(webProject, name)["id"].(string) }
	bug, web := tm.rafi.createLabel("type", "Bug"), tm.rafi.createLabel("area", "Web")
	tm.rafi.createItem("WEB", "Alpha", object{"priority": "low", "assignee_id": maya, "due_date": "2026-03-01", "label_ids": []string{bug, web}})
	tm.rafi.createItem("WEB", "Beta", object{"priority": "urgent", "due_date": "2026-02-01", "label_ids": []string{web}})
	tm.rafi.createItem("WEB", "Gamma", object{"assignee_id": jon, "status_id": status("Working on")})
	tm.rafi.createItem("WEB", "100%", object{"priority": "high", "assignee_id": maya, "status_id": status("Completed"), "due_date": "2026-02-01"})
	gone := tm.rafi.createItem("WEB", "Archived", object{"assignee_id": maya, "label_ids": []string{bug}})
	tm.rafi.archive(gone["id"].(string))
	tm.maya.patch(workItems+"/WEB-3", object{"version": 1, "estimate": 3}).want(t, http.StatusOK, "")

	for query, want := range map[string]string{
		"":              "Beta 100% Alpha Gamma", // by due date, those without one last
		"sort=priority": "Beta 100% Alpha Gamma",
		"sort=created":  "100% Gamma Beta Alpha",
		"sort=updated":  "Gamma 100% Beta Alpha",
		"sort=manual":   "Alpha Beta Gamma 100%",
		"status=" + status("Backlog") + "," + status("Completed"): "Beta 100% Alpha",
		"priority=low,urgent":                           "Beta Alpha",
		"assignee=" + maya:                              "100% Alpha",
		"assignee=none":                                 "Beta",
		"assignee=none," + jon:                          "Beta Gamma",
		"label=" + web:                                  "Beta Alpha",
		"label=" + bug + "," + web:                      "Beta Alpha",
		"title=A&sort=manual":                           "Alpha Beta Gamma",
		"title=0%25":                                    "100%",
		"completed=false":                               "Beta Alpha Gamma",
		"completed=true":                                "Beta 100% Alpha Gamma",
		"completed=false&assignee=" + maya:              "Alpha",
		"group_by=assignee&group=none":                  "Beta",
		"group_by=assignee&group=" + maya:               "100% Alpha",
		"group_by=priority&group=high":                  "100%",
		"group_by=status&group=" + status("Working on"): "Gamma",
		// Nothing says whether these exist somewhere (INV-1).
		"status=" + uuid.NewString():   "",
		"assignee=" + uuid.NewString(): "",
		"label=" + uuid.NewString():    "",
	} {
		if got := tm.jon.titles(query); got != want {
			t.Errorf("%q lists %q, want %q", query, got, want)
		}
	}
	for query, want := range map[string]string{
		"":                                   "Backlog 2, Working on 1, Completed 1",
		"group_by=priority":                  "urgent 1, high 1, low 1, none 1",
		"group_by=assignee":                  "Jon 1, Maya 2,  1", // nobody comes last
		"group_by=label":                     "Bug 1, Web 2",
		"completed=false":                    "Backlog 2, Working on 1",
		"group_by=priority&assignee=" + maya: "high 1, low 1",
		"group_by=assignee&label=" + uuid.NewString(): "",
	} {
		if got := tm.jon.groups(query); got != want {
			t.Errorf("%q has the groups %q, want %q", query, got, want)
		}
	}
	if r := tm.jon.get(webProject + "/work-item-groups?priority=low"); r.body["total"] != 4.0 {
		t.Errorf("the total is %v", r.body["total"])
	}
	for _, query := range []string{
		"sort=size", "status=x", "assignee=x", "label=x", "priority=x", "completed=maybe", "limit=0", "limit=101", "group=none", "group_by=status",
		"group_by=size&group=x", "group_by=status&group=x", "group_by=priority&group=foo", "title=" + strings.Repeat("a", 256),
	} {
		tm.jon.get(webProject+"/work-items?"+query).want(t, http.StatusUnprocessableEntity, "validation_failed")
	}
	tm.jon.get(webProject+"/work-item-groups?group_by=size").want(t, http.StatusUnprocessableEntity, "validation_failed")

	// The same counts everywhere.
	project := tm.jon.get(projects).want(t, http.StatusOK, "").items(t)[0]
	if project["item_count"] != 4.0 || project["percent_done"] != 25.0 {
		t.Errorf("the project has %v work items, %v%% done", project["item_count"], project["percent_done"])
	}
	for _, label := range tm.jon.get(labels).want(t, http.StatusOK, "").items(t) {
		if want := map[any]any{"Bug": 1.0, "Web": 2.0}[label["name"]]; label["item_count"] != want {
			t.Errorf("%v has %v work items, want %v", label["name"], label["item_count"], want)
		}
	}
	if got := tm.ben.get(labels).want(t, http.StatusOK, "").items(t); got[0]["item_count"] != 0.0 {
		t.Errorf("a guest learns that hidden work items have a label: %v", got[0])
	}
}

// E02-REQ-13, E02-REQ-14: pages continue where they ended, whatever the order.
func TestWorkItemPages(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	priorities := []string{"none", "low", "medium", "high", "urgent"}
	for n := range 23 {
		body := object{"priority": priorities[n%5]}
		if n%3 > 0 {
			body["due_date"] = fmt.Sprintf("2026-01-%02d", 1+n%4)
		}
		tm.rafi.createItem("WEB", fmt.Sprintf("Item-%d", n), body)
	}
	for _, sort := range []string{"due_date", "priority", "created", "updated", "manual"} {
		want := strings.Fields(tm.jon.titles("limit=100&sort=" + sort))
		var got []string
		cursor := ""
		for {
			page := tm.jon.get(webProject+"/work-items?limit=5&sort="+sort+"&cursor="+cursor).want(t, http.StatusOK, "")
			got = append(got, strings.Fields(fields(page.items(t), "title"))...)
			next, ok := page.body["next_cursor"].(string)
			if !ok {
				break
			}
			cursor = next
		}
		if len(want) != 23 || !slices.Equal(got, want) {
			t.Errorf("%s: the pages have %v, the list %v", sort, got, want)
		}
	}
	page := tm.jon.get(webProject + "/work-items?limit=5&sort=due_date")
	cursor := url.QueryEscape(page.body["next_cursor"].(string))
	tm.jon.get(webProject+"/work-items?sort=priority&cursor="+cursor).want(t, http.StatusBadRequest, "invalid_cursor")
	tm.jon.get(webProject+"/work-items?cursor=x").want(t, http.StatusBadRequest, "invalid_cursor")

	// A group says how many work items it has, also if they do not fit on one page.
	if got := tm.jon.groups(""); got != "Backlog 23" {
		t.Errorf("the groups are %q", got)
	}
	// The last row of a page may change before the next one is loaded.
	last := page.items(t)[4]
	tm.rafi.patch(workItems+"/"+last["id"].(string), object{"version": 1, "due_date": nil}).want(t, http.StatusOK, "")
	next := tm.jon.get(webProject+"/work-items?limit=1&sort=due_date&cursor="+cursor).want(t, http.StatusOK, "").items(t)
	all := tm.jon.get(webProject + "/work-items?limit=100&sort=due_date").items(t)
	if next[0]["id"] != all[4]["id"] {
		t.Errorf("the next page starts with %v, want %v", next[0]["title"], all[4]["title"])
	}
}

// E02-REQ-13: the first page has to be there within 200 ms.
func TestListOfAThousandWorkItemsIsFast(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	tm.exec(t, `INSERT INTO work_items (id, workspace_id, project_id, number, title, status_id, rank, due_date, assignee_id)
		SELECT uuidv7(), p.workspace_id, p.id, n, 'Item ' || n, (SELECT id FROM project_statuses s WHERE s.project_id = p.id ORDER BY (s.position + n) % 4 LIMIT 1),
			'b' || lpad(n::text, 4, '0'), DATE '2026-01-01' + n % 200, (SELECT user_id FROM memberships LIMIT 1)
		FROM projects p, generate_series(1, 1000) n`)
	tm.exec(t, "ANALYZE work_items")
	fastest := time.Hour // other tests run at the same time
	for range 5 {
		started := time.Now()
		if got := len(tm.jon.get(webProject+"/work-items").want(t, http.StatusOK, "").items(t)); got != 50 {
			t.Fatalf("%d items on the first page", got)
		}
		tm.jon.get(webProject+"/work-item-groups").want(t, http.StatusOK, "")
		fastest = min(fastest, time.Since(started))
	}
	t.Logf("the groups and the first page took %s", fastest)
	if fastest > 200*time.Millisecond {
		t.Errorf("the groups and the first page took %s", fastest)
	}
}

// E02-REQ-17, INV-5
func TestTwoPeopleChangeOneWorkItem(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	item := tm.rafi.createItem("WEB", "Shared")
	path := workItems + "/" + item["id"].(string)
	updates := func() int {
		return tm.count(t, "SELECT count(*) FROM events WHERE type = 'work_item.updated' AND subject_id::text = $1", item["id"])
	}

	// Different fields: both win, although the second one has not seen the first change.
	tm.maya.patch(path, object{"version": 1, "priority": "high"}).want(t, http.StatusOK, "")
	if got := tm.jon.patch(path, object{"version": 1, "title": "Ours"}).want(t, http.StatusOK, "").body; got["priority"] != "high" || got["title"] != "Ours" || got["version"] != 3.0 {
		t.Errorf("both changes give %v", got)
	}
	// The same field: the second one gets what is there now, and nothing of their change is saved.
	r := tm.jon.patch(path, object{"version": 1, "priority": "low", "estimate": 5}).want(t, http.StatusConflict, "version_conflict")
	if current := r.body["current"].(map[string]any); current["priority"] != "high" || current["title"] != "Ours" || current["version"] != 3.0 || current["estimate"] != nil {
		t.Errorf("the conflict answers with %v", current)
	}
	if got := tm.jon.item("WEB-1"); got["priority"] != "high" || got["estimate"] != nil {
		t.Errorf("the conflict left %v", got)
	}
	// The same value is no conflict and no change, however old the version is.
	if got := tm.jon.patch(path, object{"version": 1, "priority": "high"}).want(t, http.StatusOK, "").body; got["version"] != 3.0 {
		t.Errorf("saving the same value gives %v", got)
	}
	if n := updates(); n != 2 {
		t.Errorf("%d events, want 2", n)
	}
	// A version from the future is not trusted.
	tm.jon.patch(path, object{"version": 9, "priority": "low"}).want(t, http.StatusConflict, "version_conflict")
	// When the events do not reach back far enough, nobody knows what changed.
	tm.exec(t, "DELETE FROM events WHERE subject_id::text = $1 AND subject_version = 2", item["id"])
	tm.jon.patch(path, object{"version": 1, "estimate": 1}).want(t, http.StatusConflict, "version_conflict")

	// At the same moment too, one change of the same field wins and all of different ones.
	save := func(c *client, change object) func() response {
		change["version"] = 3
		return func() response { return c.patch(path, change) }
	}
	if got := parallel(
		save(tm.maya, object{"priority": "low"}), save(tm.jon, object{"priority": "medium"}), save(tm.rafi, object{"priority": "urgent"}),
		save(tm.maya, object{"estimate": 8}), save(tm.jon, object{"due_date": "2026-05-05"}),
	); got[http.StatusOK] != 3 || got[http.StatusConflict] != 2 {
		t.Errorf("at the same moment: %v", got)
	}
	if got := tm.jon.item("WEB-1"); got["version"] != 6.0 || got["estimate"] != 8.0 || got["due_date"] != "2026-05-05" {
		t.Errorf("that left %v", got)
	}
}

// E02-REQ-16
func TestChangeSeveralWorkItems(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	tm.rafi.createProject("OPS", object{"visibility": "private"})
	hidden := tm.rafi.createItem("OPS", "Hidden")["id"].(string)
	var ids []string
	for n := range 100 {
		ids = append(ids, tm.rafi.createItem("WEB", fmt.Sprintf("Item %d", n))["id"].(string))
	}
	own := tm.maya.createItem("WEB", "Maya's")["id"].(string)
	change := func(version int, ids []string, fields object) object {
		items := []object{}
		for _, id := range ids {
			items = append(items, object{"id": id, "version": version})
		}
		fields["items"] = items
		return fields
	}
	updates := func() int { return tm.count(t, "SELECT count(*) FROM events WHERE type = 'work_item.updated'") }

	done := tm.rafi.status(webProject, "Completed")["id"].(string)
	r := tm.maya.patch(workItems, change(1, ids, object{"status_id": done})).want(t, http.StatusOK, "")
	if got := r.items(t); len(got) != 100 || got[99]["id"] != ids[99] || got[99]["status_id"] != done || got[99]["version"] != 2.0 {
		t.Errorf("changed %d work items: %v", len(got), got[len(got)-1])
	}
	if got := updates(); got != 100 {
		t.Errorf("%d events, want one for each", got)
	}
	tm.maya.patch(workItems, change(2, append(slices.Clone(ids), own), object{"priority": "low"})).want(t, http.StatusUnprocessableEntity, "validation_failed")
	tm.maya.patch(workItems, change(2, nil, object{"priority": "low"})).want(t, http.StatusUnprocessableEntity, "validation_failed")
	tm.maya.patch(workItems, change(2, []string{ids[0], ids[0]}, object{"priority": "low"})).wantProblem(t, "body.items[1]")

	// One that is missing or hidden stops all. The answer says which, and gives nothing away.
	for _, foreign := range []string{hidden, uuid.NewString()} {
		r = tm.maya.patch(workItems, change(2, []string{ids[0], foreign, ids[1]}, object{"priority": "low"})).want(t, http.StatusNotFound, "not_found")
		if !strings.Contains(r.raw, `"body.items[1]"`) || strings.Contains(r.raw, "OPS") {
			t.Errorf("the answer is %s", r.raw)
		}
	}
	// Archiving needs more than editing.
	r = tm.maya.post(workItems+"/archive", object{"ids": []string{own, ids[2]}}).want(t, http.StatusForbidden, "forbidden")
	if !strings.Contains(r.raw, `"body.ids[1]"`) || !strings.Contains(r.raw, "WEB-3") {
		t.Errorf("the answer is %s", r.raw)
	}
	// One conflict stops all too.
	tm.jon.patch(workItems+"/"+ids[1], object{"version": 2, "priority": "high"}).want(t, http.StatusOK, "")
	r = tm.maya.patch(workItems, change(2, ids[:3], object{"priority": "low"})).want(t, http.StatusConflict, "version_conflict")
	if current := r.body["current"].([]any); len(current) != 1 || current[0].(map[string]any)["id"] != ids[1] || current[0].(map[string]any)["priority"] != "high" {
		t.Errorf("the conflict is about %v", current)
	}
	if got := updates(); got != 101 {
		t.Errorf("%d events after commands that failed", got)
	}
	if got := tm.jon.item(ids[0]); got["priority"] != "none" || got["version"] != 2.0 {
		t.Errorf("a command that failed left %v", got)
	}

	tm.rafi.archive(ids...)
	if got := tm.jon.titles(""); got != "Maya's" {
		t.Errorf("still listed: %q", got)
	}
	tm.rafi.restore(ids...)
	if got := tm.jon.groups(""); got != "Backlog 1, Completed 100" {
		t.Errorf("restored: %q", got)
	}
}

// Two commands about the same work items in another order do not wait for each other forever.
func TestChangeWorkItemsAtTheSameTime(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	tm.rafi.createProject("OPS")
	var items []object
	for n := range 10 {
		items = append(items, object{"id": tm.rafi.createItem([]string{"WEB", "OPS"}[n%2], "Item")["id"], "version": 1})
	}
	backwards := slices.Clone(items)
	slices.Reverse(backwards)
	var calls []func() response
	for n := range 12 {
		body := []object{
			{"items": items, "priority": "high"}, {"items": backwards, "estimate": 1}, {"items": backwards, "due_date": "2026-01-01"},
		}[n%3]
		calls = append(calls, func() response { return tm.maya.patch(workItems, body) },
			func() response { return tm.jon.post(webProject+"/work-items", object{"title": "New"}) })
	}
	if got := parallel(calls...); got[http.StatusOK] != 12 || got[http.StatusCreated] != 12 {
		t.Errorf("answers: %v", got)
	}
}

// E02-REQ-19
func TestArchiveWorkItem(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	jon := tm.id(t, "jon@company.com")
	tm.rafi.createProject("WEB", object{"lead_id": tm.id(t, "maya@company.com")})
	bug := tm.rafi.createLabel("type", "Bug")
	item := tm.jon.createItem("WEB", "Jon's", object{"assignee_id": jon, "label_ids": []string{bug}, "due_date": "2026-01-01"})
	id := item["id"].(string)
	tm.rafi.createItem("WEB", "Rafi's")

	for name, client := range map[string]*client{"owner": tm.rafi, "admin": tm.priya, "lead": tm.maya, "creator": tm.jon} {
		client.archive(id)
		client.archive(id) // twice is fine
		tm.wantEvent(t, "work_item.archived", id)
		if got := tm.jon.titles(""); got != "Rafi's" {
			t.Errorf("%s: still listed: %q", name, got)
		}
		tm.jon.get(workItems+"/"+id).want(t, http.StatusNotFound, "not_found")
		tm.jon.patch(workItems+"/"+id, object{"version": 1, "title": "X"}).want(t, http.StatusNotFound, "not_found")
		client.restore(id)
		client.restore(id)
		tm.wantEvent(t, "work_item.restored", id)
		tm.exec(t, "DELETE FROM events WHERE type IN ('work_item.archived', 'work_item.restored')")
		if got := tm.jon.item(id); fmt.Sprint(got) != fmt.Sprint(item) {
			t.Errorf("%s: restored %v, want %v", name, got, item)
		}
	}
	if got := tm.jon.item("WEB-2"); got["can_archive"] != false {
		t.Errorf("jon is told that he can archive %v", got)
	}
	tm.jon.post(workItems+"/archive", object{"ids": []string{tm.jon.item("WEB-2")["id"].(string)}}).want(t, http.StatusForbidden, "forbidden")

	tm.rafi.archive(id)
	tm.exec(t, "UPDATE work_items SET archived_at = now() - INTERVAL '91 days' WHERE id::text = $1", id)
	tm.rafi.post(workItems+"/restore", object{"ids": []string{id}}).want(t, http.StatusNotFound, "not_found")
}

// E02-REQ-18, INV-1
func TestGuestAndWorkItems(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	ben := tm.id(t, "ben@agency.co")
	tm.rafi.createProject("WEB")
	tm.rafi.createProject("OPS")
	shared, secret := tm.rafi.createItem("WEB", "Shared")["id"].(string), tm.rafi.createItem("OPS", "Secret")["id"].(string)
	tm.ben.get(workItems+"/"+shared).want(t, http.StatusNotFound, "not_found")
	tm.rafi.put(webProject+"/members/"+ben, nil).want(t, http.StatusNoContent, "")

	if got := tm.ben.patch(workItems+"/"+shared, object{"version": 1, "priority": "low"}).want(t, http.StatusOK, "").body; got["can_archive"] != false {
		t.Errorf("ben changed it to %v", got)
	}
	tm.ben.post(workItems+"/archive", object{"ids": []string{shared}}).want(t, http.StatusForbidden, "forbidden")
	own := tm.ben.createItem("WEB", "Ben's")["id"].(string)
	tm.ben.archive(own)
	tm.ben.restore(own)

	for _, path := range []string{projects + "/OPS/work-items", projects + "/OPS/work-item-groups", projects + "/OPS/people", workItems + "/" + secret, workItems + "/OPS-1"} {
		tm.ben.get(path).want(t, http.StatusNotFound, "not_found")
	}
	tm.ben.post(projects+"/OPS/work-items", object{"title": "X"}).want(t, http.StatusNotFound, "not_found")
	tm.ben.patch(workItems+"/"+secret, object{"version": 1, "title": "X"}).want(t, http.StatusNotFound, "not_found")
	tm.ben.post(workItems+"/archive", object{"ids": []string{secret}}).want(t, http.StatusNotFound, "not_found")

	// A failed attempt in a hidden project does not use up a number.
	if got := tm.rafi.createItem("OPS", "Next"); got["code"] != "OPS-2" {
		t.Errorf("the next one is %v", got["code"])
	}

	// Once it is no longer shared, not even their own work items are left.
	tm.rafi.delete(webProject+"/members/"+ben).want(t, http.StatusNoContent, "")
	tm.ben.post(workItems+"/archive", object{"ids": []string{own}}).want(t, http.StatusNotFound, "not_found")
	tm.ben.get(webProject+"/work-items").want(t, http.StatusNotFound, "not_found")

	// Nor for anyone in an archived project.
	tm.rafi.post(webProject+"/archive", nil).want(t, http.StatusNoContent, "")
	tm.rafi.get(workItems+"/"+own).want(t, http.StatusNotFound, "not_found")
	tm.rafi.patch(workItems+"/"+own, object{"version": 1, "title": "X"}).want(t, http.StatusNotFound, "not_found")
	tm.rafi.post(webProject+"/restore", nil).want(t, http.StatusOK, "")
	if got := tm.rafi.item("WEB-2"); got["title"] != "Ben's" {
		t.Errorf("restored with %v", got)
	}
}

func TestProjectPeople(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	tm.rafi.createProject("OPS", object{"visibility": "private"})
	tm.rafi.put(projects+"/OPS/members/"+tm.id(t, "maya@company.com"), nil).want(t, http.StatusNoContent, "")
	tm.rafi.put(webProject+"/members/"+tm.id(t, "ben@agency.co"), nil).want(t, http.StatusNoContent, "")
	names := func(c *client, path string) string {
		return fields(c.get(projects+path).want(t, http.StatusOK, "").items(t), "name")
	}
	for path, want := range map[string]string{
		"/WEB/people": "Rafi Pratama Priya Maya Jon Ben", "/OPS/people": "Rafi Pratama Priya Maya",
		"/WEB/people?search=J": "Jon", "/WEB/people?limit=2": "Rafi Pratama Priya",
	} {
		if got := names(tm.rafi, path); got != want {
			t.Errorf("%s = %q, want %q", path, got, want)
		}
	}
	// A guest assigns work items too, so they see the names, but no email addresses.
	if r := tm.ben.get(webProject+"/people").want(t, http.StatusOK, ""); strings.Contains(r.raw, "@") || len(r.items(t)) != 5 {
		t.Errorf("ben sees %s", r.raw)
	}
}

// E02-REQ-08
func TestLosingAccessClearsTheAssignee(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	maya, jon, ben := tm.id(t, "maya@company.com"), tm.id(t, "jon@company.com"), tm.id(t, "ben@agency.co")
	tm.rafi.createProject("WEB")
	tm.rafi.createProject("OPS")
	tm.rafi.put(webProject+"/members/"+ben, nil).want(t, http.StatusNoContent, "")
	tm.rafi.put(projects+"/OPS/members/"+ben, nil).want(t, http.StatusNoContent, "")
	create := func(project, assignee string) string {
		return tm.rafi.createItem(project, "Item", object{"assignee_id": assignee})["id"].(string)
	}
	want := func(id string, assignee any) {
		t.Helper()
		got := tm.rafi.item(id)
		if personID(got, "assignee") != assignee {
			t.Errorf("%v belongs to %v, want %v", got["code"], got["assignee"], assignee)
		}
		if assignee == nil {
			tm.wantEvent(t, "work_item.updated", id)
			if got["version"] != 2.0 {
				t.Errorf("%v has version %v", got["code"], got["version"])
			}
		}
	}

	// Not shared with a guest anymore. Other projects stay as they are.
	bens, bensArchived, elsewhere := create("WEB", ben), create("WEB", ben), create("OPS", ben)
	tm.rafi.archive(bensArchived)
	tm.rafi.delete(webProject+"/members/"+ben).want(t, http.StatusNoContent, "")
	tm.rafi.restore(bensArchived)
	want(bens, nil)
	want(bensArchived, nil)
	want(elsewhere, ben)
	if changes := tm.changesOf(t, "work_item.updated"); changes["assignee_id"]["old"] != ben || changes["assignee_id"]["new"] != nil {
		t.Errorf("changes = %v", changes)
	}

	// A project becomes private. Whoever is in it keeps their work items.
	mayas, jons := create("WEB", maya), create("WEB", jon)
	tm.rafi.patch(webProject, object{"version": 1, "visibility": "private", "lead_id": jon}).want(t, http.StatusOK, "")
	want(mayas, nil)
	want(jons, jon)
	tm.rafi.patch(webProject, object{"version": 2, "visibility": "workspace", "lead_id": nil}).want(t, http.StatusOK, "")

	// A member who becomes a guest only sees the projects that they are in.
	inWeb, inOps := create("WEB", jon), create("OPS", jon)
	tm.rafi.setRole(tm.rafi.member("jon@company.com"), "guest").want(t, http.StatusNoContent, "")
	want(inWeb, jon) // jon has been in it since he was the lead of the private project
	want(inOps, nil)

	// Someone leaves the workspace.
	last := create("OPS", maya)
	tm.rafi.remove(tm.rafi.member("maya@company.com")).want(t, http.StatusNoContent, "")
	want(last, nil)
}

func TestDeletingTakesWorkItemsAlong(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	bug := tm.rafi.createLabel("type", "Bug")
	item := tm.rafi.createItem("WEB", "Item", object{"label_ids": []string{bug}, "description": "Text", "assignee_id": tm.id(t, "maya@company.com")})
	tm.rafi.delete(labels+"/"+bug).want(t, http.StatusNoContent, "")
	if got := tm.rafi.item("WEB-1"); len(got["label_ids"].([]any)) != 0 || got["version"] != item["version"] {
		t.Errorf("without the label it is %v", got)
	}
	tm.exec(t, "DELETE FROM workspaces")
	if n := tm.count(t, "SELECT (SELECT count(*) FROM work_items) + (SELECT count(*) FROM documents)"); n != 0 {
		t.Errorf("%d rows are left", n)
	}
}
