package main

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

const (
	overview = webProject + "/overview"
	archive  = acme + "/archive"
)

// parts returns the counts and the percentages of an overview in the order completed, in
// progress, not started, overdue.
func (c *client) parts(query string) string {
	c.t.Helper()
	body := c.get(overview+query).want(c.t, http.StatusOK, "").body
	var counts, percent []string
	sum := 0.0
	for _, name := range []string{"completed", "in_progress", "not_started", "overdue"} {
		part := body[name].(map[string]any)
		counts, percent = append(counts, fmt.Sprint(part["count"])), append(percent, fmt.Sprint(part["percent"]))
		sum += part["percent"].(float64)
	}
	if total := body["total"].(float64); total > 0 && sum != 100 || total == 0 && sum != 0 {
		c.t.Errorf("the percentages of %v add up to %v", body, sum)
	}
	return fmt.Sprintf("%v: %s = %s", body["total"], strings.Join(counts, " "), strings.Join(percent, " "))
}

// E02-REQ-34
func TestProjectOverview(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB", object{"lead_id": tm.id(t, "maya@company.com")})
	if got := tm.maya.parts(""); got != "0: 0 0 0 0 = 0 0 0 0" {
		t.Errorf("an empty project: %s", got)
	}
	working, completed := tm.rafi.status(webProject, "Working on")["id"], tm.rafi.status(webProject, "Completed")["id"]
	// These two never have the same day.
	east, west := "Pacific/Kiritimati", "Etc/GMT+12"
	in := func(zone string, days int) string {
		location, err := time.LoadLocation(zone)
		if err != nil {
			t.Fatal(err)
		}
		return time.Now().In(location).AddDate(0, 0, days).Format(time.DateOnly)
	}
	tm.rafi.createItem("WEB", "Open")
	tm.rafi.createItem("WEB", "Open and due later", object{"due_date": in(east, 5)})
	tm.rafi.createItem("WEB", "In progress", object{"status_id": working})
	tm.rafi.createItem("WEB", "In progress and late", object{"status_id": working, "due_date": in(west, -3)})
	tm.rafi.createItem("WEB", "Completed", object{"status_id": completed})
	tm.rafi.createItem("WEB", "Completed late", object{"status_id": completed, "due_date": in(west, -3)})
	tm.rafi.createItem("WEB", "Due today in the west", object{"due_date": in(west, 0)})
	tm.rafi.archive(tm.rafi.createItem("WEB", "Archived")["id"].(string))

	const now, past = "7: 2 1 3 1 = 28 15 43 14", "7: 2 1 2 2 = 28 14 29 29"
	for _, tc := range []struct{ profile, query, want string }{
		{west, "", now},
		{east, "", past},
		{east, "?timezone=" + "Etc/GMT%2B12", past}, // the choice of the person counts
		{"", "?timezone=" + east, past},
		{"", "?timezone=" + "Etc/GMT%2B12", now},
	} {
		tm.maya.changeMe(object{"timezone": tc.profile}).want(t, http.StatusOK, "")
		if got := tm.maya.parts(tc.query); got != tc.want {
			t.Errorf("in %q with %q: %s, want %s", tc.profile, tc.query, got, tc.want)
		}
	}
	// Nobody chose anything: the workspace decides. A name that does not exist changes nothing.
	tm.exec(t, "UPDATE workspaces SET timezone = $1", east)
	if got := tm.jon.parts("?timezone=Mars/Olympus"); got != past {
		t.Errorf("in the timezone of the workspace: %s, want %s", got, past)
	}
	tm.exec(t, "UPDATE workspaces SET timezone = $1", west)
	if got := tm.jon.parts(""); got != now {
		t.Errorf("in the timezone of the workspace: %s, want %s", got, now)
	}
}

// E02-REQ-34, INV-1
func TestProjectOverviewPeople(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB", object{"lead_id": tm.id(t, "jon@company.com")})
	tm.maya.changeMe(object{"title": "Designer"}).want(t, http.StatusOK, "")
	people := func(c *client) string {
		t.Helper()
		body := c.get(overview).want(t, http.StatusOK, "").body
		var names []string
		for _, person := range list(body["members"]) {
			name := strings.Split(person["name"].(string), " ")[0]
			if person["is_lead"] == true {
				name += "*"
			}
			if person["title"] != "" {
				name += " (" + person["title"].(string) + ")"
			}
			names = append(names, name)
		}
		return fmt.Sprintf("%v: %s", body["member_total"], strings.Join(names, ", "))
	}
	name := func(email string) string { return strings.Split(tm.rafi.member(email)["name"].(string), " ")[0] }
	rafi, priya, maya, jon, ben := name("rafi@company.com"), name("priya@company.com"), name("maya@company.com"), name("jon@company.com"), name("ben@agency.co")
	if got, want := people(tm.maya), fmt.Sprintf("4: %s*, %s, %s, %s (Designer)", jon, rafi, priya, maya); got != want {
		t.Errorf("maya sees %s, want %s", got, want)
	}
	tm.ben.get(overview).want(t, http.StatusNotFound, "not_found")
	tm.rafi.put(webProject+"/members/"+tm.id(t, "ben@agency.co"), nil).want(t, http.StatusNoContent, "")
	if got, want := people(tm.ben), fmt.Sprintf("5: %s*, %s, %s, %s, %s", jon, rafi, priya, maya, ben); got != want {
		t.Errorf("ben sees %s, want %s", got, want)
	}
	tm.rafi.patch(webProject, object{"version": 1, "visibility": "private"}).want(t, http.StatusOK, "")
	tm.maya.get(overview).want(t, http.StatusNotFound, "not_found")
	if got, want := people(tm.jon), fmt.Sprintf("4: %s*, %s, %s, %s", jon, rafi, priya, ben); got != want {
		t.Errorf("jon sees %s, want %s", got, want)
	}
	tm.jon.post(webProject+"/archive", nil).want(t, http.StatusNoContent, "")
	tm.rafi.get(overview).want(t, http.StatusNotFound, "not_found")
}

// archived returns the archive as someone sees it: a + stands for what they may restore.
func (c *client) archived(query string) string {
	c.t.Helper()
	r := c.get(archive+query).want(c.t, http.StatusOK, "")
	var entries []string
	for _, item := range r.items(c.t) {
		entry := item["code"].(string)
		if item["can_restore"] == true {
			entry += "+"
		}
		entries = append(entries, entry)
	}
	return fmt.Sprintf("%v/%v: %s", r.body["project_total"], r.body["work_item_total"], strings.Join(entries, " "))
}

// E02-REQ-35, INV-1
func TestArchivePage(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	for identifier, fields := range map[string]object{
		"WEB": {"lead_id": tm.id(t, "maya@company.com")}, "OPS": {"lead_id": tm.id(t, "maya@company.com")}, "SEC": {"visibility": "private"},
	} {
		tm.rafi.createProject(identifier, fields)
	}
	if got := tm.rafi.archived(""); got != "0/0: " {
		t.Errorf("the empty archive has %s", got)
	}
	ids := map[string]string{}
	for _, item := range []map[string]any{
		tm.jon.createItem("WEB", "By Jon"), tm.rafi.createItem("WEB", "By Rafi"), tm.rafi.createItem("SEC", "Secret"),
		tm.jon.createItem("OPS", "On its own"), tm.jon.createItem("OPS", "Together with its project"),
	} {
		ids[item["code"].(string)] = item["id"].(string)
	}
	tm.jon.archive(ids["WEB-1"])
	tm.priya.archive(ids["WEB-2"])
	tm.rafi.archive(ids["SEC-1"])
	tm.jon.archive(ids["OPS-1"])
	if got, want := tm.maya.archived(""), "0/3: OPS-1+ WEB-2+ WEB-1+"; got != want {
		t.Errorf("maya sees %s, want %s", got, want)
	}
	tm.maya.post(projects+"/OPS/archive", nil).want(t, http.StatusNoContent, "")
	tm.rafi.put(webProject+"/members/"+tm.id(t, "ben@agency.co"), nil).want(t, http.StatusNoContent, "")

	for _, tc := range []struct {
		who         *client
		query, want string
	}{
		{tm.rafi, "", "1/3: OPS+ SEC-1+ WEB-2+ WEB-1+"},
		{tm.priya, "", "1/3: OPS+ SEC-1+ WEB-2+ WEB-1+"},
		{tm.maya, "", "1/2: OPS+ WEB-2+ WEB-1+"}, // she leads both projects
		{tm.maya, "?type=project", "1/2: OPS+"},
		{tm.maya, "?type=work_item", "1/2: WEB-2+ WEB-1+"},
		{tm.jon, "", "0/2: WEB-2 WEB-1+"},
		{tm.ben, "", "0/2: WEB-2 WEB-1"},
	} {
		if got := tc.who.archived(tc.query); got != tc.want {
			t.Errorf("with %q someone sees %s, want %s", tc.query, got, tc.want)
		}
	}

	r := tm.rafi.get(archive).want(t, http.StatusOK, "")
	first, second := r.items(t)[0], r.items(t)[2]
	if first["type"] != "project" || first["title"] != "Project OPS" || first["archived_by"].(map[string]any)["user_id"] != tm.id(t, "maya@company.com") {
		t.Errorf("the project is %v", first)
	}
	if second["type"] != "work_item" || second["title"] != "By Rafi" || second["archived_by"].(map[string]any)["user_id"] != tm.id(t, "priya@company.com") {
		t.Errorf("the work item is %v", second)
	}
	at, _ := time.Parse(time.RFC3339Nano, second["archived_at"].(string))
	until, _ := time.Parse(time.RFC3339Nano, second["deleted_at"].(string))
	if time.Since(at) > time.Minute || until.Sub(at) != 90*24*time.Hour {
		t.Errorf("archived at %v and deleted at %v", at, until)
	}

	// Pages follow each other, whatever is archived meanwhile.
	var pages []string
	for cursor := ""; ; {
		r := tm.rafi.get(archive+"?limit=2&cursor="+cursor).want(t, http.StatusOK, "")
		pages = append(pages, fields(r.items(t), "code"))
		next, more := r.body["next_cursor"].(string)
		if !more {
			break
		}
		if cursor == "" {
			tm.rafi.archive(tm.rafi.createItem("WEB", "New")["id"].(string))
		}
		cursor = next
	}
	if len(pages) != 2 || !strings.Contains(pages[1], "WEB-2") || !strings.Contains(pages[1], "WEB-1") {
		t.Errorf("pages = %q", pages)
	}
	cursor := tm.rafi.get(archive + "?limit=1").body["next_cursor"].(string)
	tm.rafi.get(archive+"?type=project&cursor="+cursor).want(t, http.StatusBadRequest, "invalid_cursor")

	// What cannot come back any more is no longer there, even before the daily job.
	tm.exec(t, "UPDATE work_items SET archived_at = now() - interval '90 days' WHERE title = 'By Jon'")
	tm.exec(t, "UPDATE projects SET archived_at = now() - interval '90 days' WHERE identifier = 'OPS'")
	if got := tm.maya.archived(""); got != "0/2: WEB-3+ WEB-2+" {
		t.Errorf("after 90 days maya sees %s", got)
	}
	// Someone who archives, restores and archives again is the one that counts.
	tm.maya.restore(ids["WEB-2"])
	tm.maya.archive(ids["WEB-2"])
	if by := tm.rafi.get(archive).items(t)[0]["archived_by"].(map[string]any)["user_id"]; by != tm.id(t, "maya@company.com") {
		t.Errorf("archived by %v, want maya", by)
	}
}

// E02-REQ-35
func TestRestoreRules(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB", object{"lead_id": tm.id(t, "maya@company.com")})
	tm.rafi.createProject("SEC", object{"visibility": "private"})
	own, rest, secret := tm.jon.createItem("WEB", "Archived on its own"), tm.jon.createItem("WEB", "Stays"), tm.rafi.createItem("SEC", "Secret")
	tm.jon.comment(rest, "Still here")
	before := tm.jon.item("WEB-2")
	try := func(c *client, item map[string]any) response {
		return c.post(workItems+"/restore", object{"ids": []any{item["id"]}})
	}
	tm.jon.archive(own["id"].(string))
	tm.rafi.put(webProject+"/members/"+tm.id(t, "ben@agency.co"), nil).want(t, http.StatusNoContent, "")
	try(tm.ben, own).want(t, http.StatusForbidden, "forbidden")

	tm.maya.post(webProject+"/archive", nil).want(t, http.StatusNoContent, "")
	tm.rafi.post(projects+"/SEC/archive", nil).want(t, http.StatusNoContent, "")
	for _, c := range []*client{tm.rafi, tm.maya, tm.jon} {
		try(c, own).want(t, http.StatusConflict, "project_archived")
		try(c, rest).want(t, http.StatusConflict, "project_archived")
	}
	try(tm.ben, own).want(t, http.StatusForbidden, "forbidden")
	try(tm.maya, secret).want(t, http.StatusNotFound, "not_found") // she never saw that project
	tm.jon.post(webProject+"/restore", nil).want(t, http.StatusForbidden, "forbidden")
	tm.jon.patch(itemPath(rest), object{"version": 1, "title": "Changed"}).want(t, http.StatusNotFound, "not_found")
	tm.jon.post(workItems+"/archive", object{"ids": []any{rest["id"]}}).want(t, http.StatusNotFound, "not_found")

	tm.maya.post(webProject+"/restore", nil).want(t, http.StatusOK, "")
	if got := tm.jon.item("WEB-2"); fmt.Sprint(got) != fmt.Sprint(before) {
		t.Errorf("came back as %v, was %v", got, before)
	}
	if got := tm.jon.titles(""); got != "Stays" {
		t.Errorf("the project came back with %s", got)
	}
	tm.jon.restore(own["id"].(string))
	if got := tm.jon.titles("sort=manual"); got != "Archived on its own, Stays" && got != "Archived on its own Stays" {
		t.Errorf("after restoring both: %s", got)
	}
	// Too late, with or without its project.
	tm.jon.archive(own["id"].(string))
	tm.exec(t, "UPDATE work_items SET archived_at = now() - interval '91 days' WHERE archived_at IS NOT NULL")
	try(tm.jon, own).want(t, http.StatusNotFound, "not_found")
	tm.maya.post(webProject+"/archive", nil).want(t, http.StatusNoContent, "")
	try(tm.jon, own).want(t, http.StatusNotFound, "not_found")
}

// traces returns where a text still is in the tables of the workspaces.
func (i *instance) traces(t *testing.T, text any) (found []string) {
	t.Helper()
	tables := strings.Fields(i.text(t, "SELECT string_agg(table_name, ' ') FROM information_schema.columns WHERE table_schema = 'public' AND column_name = 'workspace_id'"))
	if !slices.Contains(tables, "documents") || !slices.Contains(tables, "work_item_comments") {
		t.Fatalf("tables = %v", tables)
	}
	for _, table := range tables {
		if n := i.count(t, "SELECT count(*) FROM "+table+" x WHERE strpos(x::text, $1) > 0", text); n > 0 {
			found = append(found, fmt.Sprintf("%s: %d", table, n))
		}
	}
	return found
}

// E02-REQ-35
func TestDeleteArchivedWorkItems(t *testing.T) {
	t.Parallel()
	tm, _ := startCollab(t)
	tm.rafi.createProject("WEB")
	bug := tm.rafi.createLabel("type", "Bug")
	old := tm.maya.createItem("WEB", "Old secret", object{"description": "Words nobody needs", "label_ids": []string{bug}})
	recent, child, friend := tm.maya.createItem("WEB", "Recent"), tm.maya.createItem("WEB", "Child", object{"parent_id": old["id"]}), tm.maya.createItem("WEB", "Friend")
	tm.maya.comment(old, "A remark").want(t, http.StatusCreated, "")
	tm.maya.link(old, friend["id"])
	tm.maya.link(old, recent["id"])
	tm.maya.write(old, 1, block("paragraph", "Other words")).want(t, http.StatusOK, "")
	// Deleted together with its parent, and one that is archived itself but stays.
	gone := tm.maya.createItem("WEB", "Child that goes too", object{"parent_id": old["id"]})
	hidden := tm.maya.createItem("WEB", "Hidden child", object{"parent_id": old["id"]})
	tm.maya.archive(old["id"].(string), recent["id"].(string), gone["id"].(string), hidden["id"].(string))
	// An event that another one of the work item caused must not block.
	tm.exec(t, `INSERT INTO events (id, workspace_id, type, subject_type, subject_id, cause_id, depth)
		SELECT gen_random_uuid(), workspace_id, 'test.happened', 'test', gen_random_uuid(), id, 1 FROM events WHERE type = 'work_item.archived'`)
	tm.exec(t, "UPDATE work_items SET archived_at = now() - interval '91 days' WHERE number IN (1, 5)")
	tm.exec(t, "UPDATE work_items SET archived_at = now() - interval '89 days' WHERE number IN (2, 6)")

	tm.work(t, nil, "project.cleanup")

	for _, text := range []string{"Old secret", "Words nobody needs", "Other words", "A remark"} {
		if found := tm.traces(t, text); len(found) != 0 {
			t.Errorf("%q is still in %v", text, found)
		}
	}
	if n := tm.count(t, "SELECT count(*) FROM events WHERE subject_id::text = $1", old["id"]); n != 1 {
		t.Errorf("%d events about the work item, want 1", n)
	}
	if got := tm.text(t, "SELECT string_agg(changes::text, ' ' ORDER BY changes::text) FROM events WHERE type = 'work_item.deleted'"); got != `{"code": {"new": null, "old": "WEB-1"}} {"code": {"new": null, "old": "WEB-5"}}` {
		t.Errorf("work_item.deleted says %s", got)
	}
	// Its label, its sub-task, and what was linked to it are untouched.
	if n := tm.count(t, "SELECT count(*) FROM labels"); n != 1 {
		t.Errorf("%d labels, want 1", n)
	}
	if got := tm.maya.titles("sort=manual"); !strings.Contains(got, "Child") || !strings.Contains(got, "Friend") {
		t.Errorf("the project has %s", got)
	}
	if got := tm.maya.item(child["id"].(string)); got["parent_id"] != nil {
		t.Errorf("the sub-task has the parent %v", got["parent_id"])
	}
	// That is a change like any other (AD-4). It names the parent by its code only.
	for _, item := range []map[string]any{child, hidden} {
		got := tm.text(t, fmt.Sprintf(`SELECT string_agg(concat_ws(' ', type, actor_id, subject_version, changes), '; ') FROM events
			WHERE subject_id = '%s' AND changes ? 'parent_id' AND type = 'work_item.updated'`, item["id"]))
		want := fmt.Sprintf(`work_item.updated 2 {"parent_id": {"new": null, "old": "%s", "old_name": "WEB-1"}}`, old["id"])
		wantText(t, "events of a sub-task", got, want)
	}
	if n := tm.count(t, "SELECT version FROM work_items WHERE number = 3"); n != 2 {
		t.Errorf("the sub-task has the version %d, want 2", n)
	}
	tm.maya.patch(workItems+"/"+child["id"].(string), object{"version": 1, "parent_id": friend["id"]}).want(t, http.StatusConflict, "version_conflict")
	tm.maya.restore(recent["id"].(string))
	if n := tm.count(t, "SELECT count(*) FROM events WHERE subject_id::text = $1", recent["id"]); n < 3 {
		t.Errorf("%d events about the one that stays", n)
	}
	tm.maya.get(workItems+"/WEB-1").want(t, http.StatusNotFound, "not_found")
	if got := tm.maya.createItem("WEB", "Next")["code"]; got != "WEB-7" {
		t.Errorf("the next one is %v, want WEB-7", got)
	}
	// Nothing has happened in the project because of the job.
	tm.exec(t, "UPDATE events SET created_at = now() - interval '5 days' WHERE type <> 'work_item.deleted'")
	if at, _ := time.Parse(time.RFC3339Nano, tm.maya.get(projects).items(t)[0]["updated_at"].(string)); time.Since(at) < 4*24*time.Hour {
		t.Errorf("the project was updated at %v", at)
	}
}

// E02-REQ-35
func TestHistoryIsKept(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	web := tm.rafi.createProject("WEB")
	item := tm.rafi.createItem("WEB", "Alive")
	label := tm.rafi.createLabel("type", "Bug")
	workspace, err := uuid.Parse(tm.text(t, "SELECT id::text FROM workspaces"))
	if err != nil {
		t.Fatal(err)
	}
	// As the role of the app, which cannot delete events itself.
	try := func(sql string, args ...any) error {
		return tm.app.db.InWorkspace(t.Context(), workspace, func(tx pgx.Tx) error {
			_, err := tx.Exec(t.Context(), sql, args...)
			return err
		})
	}
	const forget, forgetProject = "SELECT forget_events(ARRAY[$1]::uuid[])", "SELECT forget_project_events($1, 100)"
	before := tm.count(t, "SELECT count(*) FROM events")
	refused := func(what string, err error, message string) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), message) {
			t.Errorf("%s: %v", what, err)
		}
	}
	refused("a live work item", try(forget, item["id"]), "still exists")
	refused("a live project", try(forget, web["id"]), "still exists")
	refused("everything in a live project", try(forgetProject, web["id"]), "90 days")
	tm.exec(t, "UPDATE projects SET archived_at = now() - interval '89 days'")
	refused("everything in an archived project", try(forgetProject, web["id"]), "90 days")
	if err := try(forget, label); err != nil {
		t.Error(err)
	}
	if after := tm.count(t, "SELECT count(*) FROM events"); after != before {
		t.Errorf("%d events, want %d", after, before)
	}
}

// E02-REQ-35
func TestDeleteArchivedProjects(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	web := tm.rafi.createProject("WEB", object{"name": "Old project"})
	tm.rafi.createProject("OPS")
	other := tm.rafi.createItem("OPS", "Elsewhere")
	first := tm.rafi.createItem("WEB", "First secret", object{"description": "Words nobody needs"})
	tm.rafi.createItem("WEB", "Second secret", object{"parent_id": first["id"]})
	gone := tm.rafi.createItem("WEB", "Deleted earlier")
	tm.rafi.link(first, other["id"])
	tm.rafi.draft("Title\nNever imported\n")
	tm.rafi.createPage("Page nobody reads")
	tm.exec(t, "UPDATE documents SET content = '[\"Paragraph nobody reads\"]' WHERE owner_type = 'page'")
	tm.rafi.patch(webProject, object{"version": 1, "identifier": "SITE"}).want(t, http.StatusOK, "")
	tm.rafi.archive(gone["id"].(string))
	tm.exec(t, "UPDATE work_items SET archived_at = now() - interval '95 days' WHERE archived_at IS NOT NULL")
	tm.work(t, nil, "project.cleanup")
	tm.rafi.post(projects+"/SITE/archive", nil).want(t, http.StatusNoContent, "")
	tm.exec(t, "UPDATE projects SET archived_at = now() - interval '89 days' WHERE archived_at IS NOT NULL")
	tm.exec(t, "DELETE FROM river_job")
	tm.work(t, nil, "project.cleanup")
	if n := tm.count(t, "SELECT count(*) FROM work_items"); n != 3 {
		t.Fatalf("%d work items after 89 days, want 3", n)
	}

	tm.exec(t, "UPDATE projects SET archived_at = now() - interval '91 days' WHERE archived_at IS NOT NULL")
	tm.exec(t, "DELETE FROM river_job")
	tm.work(t, nil, "project.cleanup")
	for _, text := range []string{"Old project", "First secret", "Second secret", "Words nobody needs", "Never imported", "Page nobody reads", "Paragraph nobody reads"} {
		if found := tm.traces(t, text); len(found) != 0 {
			t.Errorf("%q is still in %v", text, found)
		}
	}
	// What remains is that it was deleted, and what was deleted before it.
	if got := tm.text(t, fmt.Sprintf("SELECT string_agg(type, ' ' ORDER BY id) FROM events WHERE project_id = '%s'", web["id"])); got != "work_item.deleted project.deleted" {
		t.Errorf("events of the project: %s", got)
	}
	if changes := tm.changesOf(t, "project.deleted"); changes["identifier"]["old"] != "SITE" {
		t.Errorf("project.deleted says %v", changes)
	}
	if got := tm.rafi.titlesOf("OPS"); got != "Elsewhere" {
		t.Errorf("the other project has %s", got)
	}
	for _, identifier := range []string{"WEB", "SITE"} {
		tm.rafi.get(projects+"/"+identifier).want(t, http.StatusNotFound, "not_found")
		tm.rafi.post(projects+"/"+identifier+"/restore", nil).want(t, http.StatusNotFound, "not_found")
		tm.rafi.post(projects, object{"name": "New", "identifier": identifier}).want(t, http.StatusConflict, "identifier_taken")
	}
}

func (c *client) titlesOf(project string) string {
	c.t.Helper()
	return fields(c.get(projects+"/"+project+"/work-items").want(c.t, http.StatusOK, "").items(c.t), "title")
}

// E02-REQ-35: a job that stops halfway loses nothing, and a workspace with a problem does not
// hold up the others.
func TestDeletionGoesOn(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	const beta = "/api/v1/workspaces/beta"
	tm.rafi.post("/api/v1/workspaces", object{"name": "Beta", "slug": "beta"}).want(t, http.StatusCreated, "")
	for _, base := range []string{acme, beta} {
		tm.rafi.post(base+"/projects", object{"name": "Web", "identifier": "WEB"}).want(t, http.StatusCreated, "")
		tm.rafi.post(base+"/projects/WEB/work-items", object{"title": "First"}).want(t, http.StatusCreated, "")
	}
	tm.exec(t, `INSERT INTO work_items (id, workspace_id, project_id, number, title, status_id, priority, rank)
		SELECT uuidv7(), w.workspace_id, w.project_id, n, CASE n WHEN 240 THEN 'Stuck' ELSE 'One of many' END, w.status_id, w.priority, w.rank || lpad(n::text, 4, '0')
		FROM work_items w, generate_series(2, 240) n`)
	tm.exec(t, "UPDATE projects SET archived_at = now() - interval '91 days'")
	tm.exec(t, `CREATE FUNCTION refuse() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'this one is stuck'; END $$`)
	tm.exec(t, `CREATE TRIGGER refuse BEFORE DELETE ON work_items FOR EACH ROW
		WHEN (OLD.title = 'Stuck' AND OLD.workspace_id = '`+tm.text(t, "SELECT id::text FROM workspaces WHERE slug = 'beta'")+`') EXECUTE FUNCTION refuse()`)

	left := func(slug string) int {
		return tm.count(t, "SELECT count(*) FROM work_items i JOIN workspaces w ON w.id = i.workspace_id WHERE w.slug = $1", slug)
	}
	worker := tm.startWorker(t, nil)
	for deadline := time.Now().Add(time.Minute); tm.count(t, "SELECT count(*) FROM river_job WHERE kind = 'project.cleanup' AND errors IS NOT NULL") == 0 ||
		tm.count(t, "SELECT count(*) FROM river_job WHERE kind = 'project.cleanup' AND state = 'completed'") == 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the jobs do not run")
		}
	}
	_ = worker.StopAndCancel(context.Background())
	if left("acme") != 0 || left("beta") != 40 || tm.count(t, "SELECT count(*) FROM projects") != 1 {
		t.Fatalf("left: %d in Acme, %d in Beta, %d projects", left("acme"), left("beta"), tm.count(t, "SELECT count(*) FROM projects"))
	}
	tm.exec(t, "DROP TRIGGER refuse ON work_items")
	tm.exec(t, "UPDATE river_job SET state = 'available', scheduled_at = now() WHERE state = 'retryable'")
	tm.work(t, nil, "project.cleanup")
	if left("beta") != 0 || tm.count(t, "SELECT count(*) FROM projects") != 0 {
		t.Errorf("the next run left %d work items and %d projects", left("beta"), tm.count(t, "SELECT count(*) FROM projects"))
	}
	if n := tm.count(t, "SELECT count(*) FROM events WHERE type = 'project.deleted'"); n != 2 {
		t.Errorf("%d projects deleted, want 2", n)
	}
}

// E02-REQ-37
func TestActiveMembers(t *testing.T) {
	i, rafi := startWithWorkspace(t)
	run := func(args ...string) string {
		t.Helper()
		out, _, err := i.command(t, append([]string{"active-members"}, args...)...)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Join(strings.Fields(out), " ")
	}
	want := func(out string, parts ...string) {
		t.Helper()
		for _, part := range parts {
			if !strings.Contains(out, part) {
				t.Errorf("active-members says %q, without %q", out, part)
			}
		}
	}
	monday := time.Now().UTC().Truncate(24 * time.Hour)
	for monday = monday.AddDate(0, 0, -7); monday.Weekday() != time.Monday; monday = monday.AddDate(0, 0, -1) {
	}
	day := func(n int) string { return monday.AddDate(0, 0, n).Format(time.DateOnly) }

	// The workspace did not exist in that week yet.
	want(run(), "from "+day(0)+" to "+day(6)+" (UTC)", "Total 0 0 no members", "Guests are left out")

	maya, jon, priya, ben := i.addMember(t, rafi, "maya@company.com", "member"), i.addMember(t, rafi, "jon@company.com", "member"),
		i.addMember(t, rafi, "priya@company.com", "admin"), i.addMember(t, rafi, "ben@agency.co", "guest")
	rafi.createProject("WEB")
	rafi.put(webProject+"/members/"+rafi.member("ben@agency.co")["user_id"].(string), nil).want(t, http.StatusNoContent, "")
	// Everything until here happened long before the week.
	i.exec(t, "UPDATE workspaces SET created_at = now() - interval '60 days'")
	i.exec(t, "UPDATE events SET created_at = now() - interval '60 days'")
	happened := func(at time.Time) {
		t.Helper()
		i.exec(t, "UPDATE events SET created_at = $1 WHERE created_at > now() - interval '1 hour'", at)
	}
	item := maya.createItem("WEB", "One")
	ben.createItem("WEB", "By a guest")
	happened(monday)
	jon.comment(item, "Seen").want(t, http.StatusCreated, "")
	jon.comment(item, "And again").want(t, http.StatusCreated, "")
	happened(monday.AddDate(0, 0, 7).Add(-time.Second))
	priya.patch(webProject, object{"version": 1, "name": "Website"}).want(t, http.StatusOK, "") // this is no work item
	happened(monday.AddDate(0, 0, 3))
	rafi.createItem("WEB", "After the week")
	happened(monday.AddDate(0, 0, 7))
	priya.createItem("WEB", "Before the week")
	happened(monday.Add(-time.Second))
	want(run(), "Acme (acme) 2 4 50.0%", "Total 2 4 50.0%")
	want(run("-week", day(3)), "Acme (acme) 2 4 50.0%")
	want(run("-week", day(-1)), "from "+day(-7), "Acme (acme) 1 4 25.0%")

	// What changed after the week does not change it.
	rafi.setRole(rafi.member("jon@company.com"), "guest").want(t, http.StatusNoContent, "")
	rafi.remove(rafi.member("maya@company.com")).want(t, http.StatusNoContent, "")
	rafi.setRole(rafi.member("ben@agency.co"), "member").want(t, http.StatusNoContent, "")
	i.addMember(t, rafi, "new@company.com", "member")
	happened(monday.AddDate(0, 0, 7).Add(time.Hour))
	want(run(), "Acme (acme) 2 4 50.0%")
	i.exec(t, "UPDATE events SET created_at = $1 WHERE type LIKE 'member.%' AND created_at = $2", monday.AddDate(0, 0, 6), monday.AddDate(0, 0, 7).Add(time.Hour))
	// Now they did: Jon is a guest, Maya is gone, Ben and the new one are members.
	want(run(), "Acme (acme) 1 4 25.0%")

	// Rafi is in two workspaces and counts once in the total.
	rafi.post("/api/v1/workspaces", object{"name": "Beta", "slug": "beta"}).want(t, http.StatusCreated, "")
	rafi.post("/api/v1/workspaces/beta/projects", object{"name": "Own", "identifier": "OWN"}).want(t, http.StatusCreated, "")
	rafi.post("/api/v1/workspaces/beta/projects/OWN/work-items", object{"title": "Own"}).want(t, http.StatusCreated, "")
	i.exec(t, "UPDATE workspaces SET created_at = now() - interval '60 days'")
	happened(monday.AddDate(0, 0, 1))
	want(run(), "Acme (acme) 1 4 25.0%", "Beta (beta) 1 1 100.0%", "Total 2 4 50.0%")
}

func TestChosenWeek(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 25, 10, 0, 0, 0, time.FixedZone("", 7*3600)) // a Friday
	for day, want := range map[string]string{
		"": "2026-12-14", "2026-12-14": "2026-12-14", "2026-12-20": "2026-12-14", "2026-12-13": "2026-12-07", "2027-01-01": "", "2026-12-21": "", "14 December": "",
	} {
		monday, err := chosenWeek(day, now)
		if got := monday.Format(time.DateOnly); err == nil && got != want || (err != nil) != (want == "") {
			t.Errorf("chosenWeek(%q) = %s (%v), want %q", day, got, err, want)
		}
	}
	if monday, err := chosenWeek("", time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)); err != nil || monday.Day() != 14 {
		t.Errorf("on a Monday the last full week starts at %v (%v)", monday, err)
	}
}
