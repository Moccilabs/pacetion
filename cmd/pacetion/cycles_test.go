package main

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

const cycles = webProject + "/cycles"

// dayFrom returns a day before or after today in UTC, which is the timezone of Acme.
func dayFrom(n int) string { return time.Now().UTC().AddDate(0, 0, n).Format(time.DateOnly) }

func cycleBody(name string, starts, ends int) object {
	return object{"name": name, "starts_on": dayFrom(starts), "ends_on": dayFrom(ends)}
}

// createCycle plans a cycle in the project WEB. The days count from today.
func (c *client) createCycle(name string, starts, ends int) map[string]any {
	c.t.Helper()
	return c.post(cycles, cycleBody(name, starts, ends)).want(c.t, http.StatusCreated, "").body
}

func cyclePath(cycle map[string]any) string { return cycles + "/" + cycle["id"].(string) }

// plan moves work items into a cycle, or out of any with nil.
func (c *client) plan(cycleID any, items ...map[string]any) response {
	c.t.Helper()
	targets := make([]object, len(items))
	for n, item := range items {
		targets[n] = object{"id": item["id"], "version": c.item(item["id"].(string))["version"]}
	}
	return c.patch(workItems, object{"items": targets, "cycle_id": cycleID})
}

// set changes one field of a work item, on top of its latest version.
func (c *client) set(item map[string]any, field string, value any) {
	c.t.Helper()
	c.patch(itemPath(item), object{"version": c.item(item["id"].(string))["version"], field: value}).want(c.t, http.StatusOK, "")
}

func (c *client) progress(cycle map[string]any) map[string]any {
	c.t.Helper()
	return c.get(cyclePath(cycle)+"/progress").want(c.t, http.StatusOK, "").body
}

// burndown returns "points 8: 5 3 2" with what remained on each day that has begun.
func (c *client) burndown(cycle map[string]any) string {
	c.t.Helper()
	b := c.progress(cycle)["burndown"].(map[string]any)
	got := fmt.Sprintf("%s %v:", b["unit"], b["scope"])
	for _, day := range list(b["days"]) {
		if remaining, ok := day["remaining"]; ok {
			got += fmt.Sprintf(" %v", remaining)
		}
	}
	return got
}

// scope returns "2 added, 1 from Sprint 1".
func (c *client) scope(cycle map[string]any) string {
	c.t.Helper()
	changes := c.progress(cycle)["scope_changes"].(map[string]any)
	got := fmt.Sprintf("%v added", changes["added"])
	for _, source := range list(changes["carried_over"]) {
		got += fmt.Sprintf(", %v from %s", source["count"], source["from"].(map[string]any)["name"])
	}
	return got
}

// passDays makes everything that happened until now happen some days earlier.
func (i *instance) passDays(t *testing.T, days int) {
	t.Helper()
	i.exec(t, "UPDATE events SET created_at = created_at - make_interval(days => $1)", days)
	i.exec(t, "UPDATE cycles SET starts_on = starts_on - $1::int, ends_on = ends_on - $1::int, completed_at = completed_at - make_interval(days => $1)", days)
}

// finish completes a cycle on top of its latest version.
func (c *client) finish(cycle map[string]any, leftovers object) response {
	c.t.Helper()
	version := c.get(cyclePath(cycle)).want(c.t, http.StatusOK, "").body["version"]
	return c.post(cyclePath(cycle)+"/complete", object{"version": version, "leftovers": leftovers})
}

// complete does so and leaves the rest without a cycle.
func (tm team) complete(t *testing.T, cycle map[string]any) {
	t.Helper()
	tm.rafi.finish(cycle, object{"to": "none"}).want(t, http.StatusOK, "")
}

// E06-REQ-01
func TestCreateCycle(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	tm.rafi.createProject("OPS", object{"visibility": "private"})
	tm.rafi.put(webProject+"/members/"+tm.id(t, "ben@agency.co"), nil).want(t, http.StatusNoContent, "")
	maya := tm.id(t, "maya@company.com")

	created := tm.jon.post(cycles, object{
		"name": " Sprint 1 ", "description": "Ship it.\nReally. ", "starts_on": "2026-11-04", "ends_on": "2026-11-17", "lead_id": maya,
	}).want(t, http.StatusCreated, "").body
	if created["name"] != "Sprint 1" || created["description"] != "Ship it.\nReally." || created["starts_on"] != "2026-11-04" || created["ends_on"] != "2026-11-17" ||
		personID(created, "lead") != maya || created["version"] != 1.0 {
		t.Errorf("created %v", created)
	}
	tm.wantEvent(t, "cycle.created", created["id"])
	if got := tm.ben.get(cyclePath(created)).want(t, http.StatusOK, "").body; got["name"] != "Sprint 1" {
		t.Errorf("a guest of the project sees %v", got)
	}
	tm.priya.post(cycles, object{"name": "One day", "starts_on": "2026-12-01", "ends_on": "2026-12-01"}).want(t, http.StatusCreated, "")
	// 366 days are as long as a leap year.
	tm.rafi.post(cycles, object{"name": "Year", "starts_on": "2028-01-01", "ends_on": "2028-12-31"}).want(t, http.StatusCreated, "")

	for _, wrong := range []struct {
		location string
		change   object
	}{
		{"body.ends_on", object{"ends_on": "2030-01-31"}}, {"body.ends_on", object{"ends_on": "2031-02-02"}}, {"body.starts_on", object{"starts_on": "2030-02-30"}},
		{"body.name", object{"name": " "}}, {"body.name", object{"name": strings.Repeat("a", 81)}},
		{"body.lead_id", object{"lead_id": uuid.NewString()}},
	} {
		body := object{"name": "Wrong", "starts_on": "2030-02-01", "ends_on": "2030-02-14"}
		for name, value := range wrong.change {
			body[name] = value
		}
		tm.maya.post(cycles, body).wantProblem(t, wrong.location)
	}

	// A guest may see the project, but not plan. Who does not see it learns nothing (INV-1).
	tm.ben.post(cycles, cycleBody("Mine", 100, 110)).want(t, http.StatusForbidden, "forbidden")
	tm.ben.patch(cyclePath(created), object{"version": 1, "name": "Mine"}).want(t, http.StatusForbidden, "forbidden")
	tm.ben.delete(cyclePath(created)).want(t, http.StatusForbidden, "forbidden")
	hidden := tm.rafi.post(projects+"/OPS/cycles", cycleBody("Secret", 0, 5)).want(t, http.StatusCreated, "").body["id"].(string)
	for _, path := range []string{projects + "/OPS/cycles/" + hidden, projects + "/OPS/cycles/" + hidden + "/progress", projects + "/OPS/cycles", cycles + "/" + hidden, cycles + "/" + hidden + "/progress"} {
		tm.maya.get(path).want(t, http.StatusNotFound, "not_found")
	}
	tm.maya.post(projects+"/OPS/cycles", cycleBody("Mine", 100, 110)).want(t, http.StatusNotFound, "not_found")
	tm.maya.delete(projects+"/OPS/cycles/"+hidden).want(t, http.StatusNotFound, "not_found")
	if permissions := fmt.Sprint(tm.ben.get(webProject).body["permissions"], tm.maya.get(webProject).body["permissions"]); strings.Count(permissions, "cycle.manage") != 1 {
		t.Errorf("permissions: %s", permissions)
	}
}

// E06-REQ-02
func TestCyclesDoNotOverlap(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	tm.rafi.createProject("OPS")
	first := tm.maya.createCycle("Sprint 1", 0, 13)
	for _, days := range [][2]int{{13, 20}, {-5, 0}, {3, 4}, {-5, 40}} {
		r := tm.jon.post(cycles, cycleBody("Sprint 2", days[0], days[1])).want(t, http.StatusConflict, "cycle_overlap")
		if !strings.Contains(r.body["detail"].(string), "Sprint 1") {
			t.Errorf("the answer does not name the cycle: %s", r.raw)
		}
	}
	second := tm.jon.createCycle("Sprint 2", 14, 27)
	tm.jon.post(projects+"/OPS/cycles", cycleBody("Elsewhere", 0, 13)).want(t, http.StatusCreated, "")

	tm.jon.patch(cyclePath(second), object{"version": 1, "starts_on": dayFrom(13)}).want(t, http.StatusConflict, "cycle_overlap")
	// A cycle never overlaps with itself.
	tm.jon.patch(cyclePath(second), object{"version": 1, "starts_on": dayFrom(15)}).want(t, http.StatusOK, "")
	tm.jon.patch(cyclePath(first), object{"version": 1, "ends_on": dayFrom(14)}).want(t, http.StatusOK, "")

	var calls []func() response
	for n := range 6 {
		client := []*client{tm.rafi, tm.maya, tm.jon}[n%3]
		calls = append(calls, func() response { return client.post(cycles, cycleBody(fmt.Sprintf("Race %d", n), 100+n, 110+n)) })
	}
	if got := parallel(calls...); got[http.StatusCreated] != 1 || got[http.StatusConflict] != 5 {
		t.Errorf("answers: %v", got)
	}
}

// E06-REQ-03
func TestCycleStates(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	tm.rafi.createCycle("Later", 30, 40)
	tm.rafi.createCycle("Next", 14, 20)
	now := tm.rafi.createCycle("Now", 0, 13)
	if now["state"] != "active" {
		t.Errorf("it starts as %v", now["state"])
	}
	late := tm.rafi.createCycle("Late", -10, -2)
	old, older := tm.rafi.createCycle("Old", -30, -20), tm.rafi.createCycle("Older", -50, -40)
	tm.complete(t, old)
	tm.complete(t, older)

	shown := func(query string) string {
		t.Helper()
		var got []string
		for _, cycle := range tm.maya.get(cycles+query).want(t, http.StatusOK, "").items(t) {
			got = append(got, fmt.Sprintf("%s %s", cycle["name"], cycle["state"]))
		}
		return strings.Join(got, ", ")
	}
	const all = "Late active, Now active, Next upcoming, Later upcoming, Old completed, Older completed"
	wantText(t, "all cycles", shown(""), all)
	wantText(t, "completed cycles", shown("?state=completed"), "Old completed, Older completed")
	wantText(t, "upcoming cycles", shown("?state=upcoming"), "Next upcoming, Later upcoming")
	wantText(t, "a search", shown("?search=LATE"), "Late active, Later upcoming")
	if got := tm.maya.get(cyclePath(late)).body["state"]; got != "active" {
		t.Errorf("a cycle after its last day is %v", got)
	}
	body := tm.maya.get(cycles+"?search=nothing").want(t, http.StatusOK, "").body
	if got := fmt.Sprint(body["counts"]); got != "map[active:2 completed:2 upcoming:2]" || body["today"] != dayFrom(0) {
		t.Errorf("counts %s on %v", got, body["today"])
	}

	var paged []string
	for cursor := ""; ; {
		page := tm.maya.get(cycles+"?limit=2&cursor="+cursor).want(t, http.StatusOK, "")
		for _, cycle := range page.items(t) {
			paged = append(paged, fmt.Sprintf("%s %s", cycle["name"], cycle["state"]))
		}
		if cursor, _ = page.body["next_cursor"].(string); cursor == "" {
			break
		}
	}
	wantText(t, "page by page", strings.Join(paged, ", "), all)
	tm.maya.get(cycles+"?cursor=x").want(t, http.StatusBadRequest, "invalid_cursor")
	tm.maya.get(cycles+"?state=draft").want(t, http.StatusUnprocessableEntity, "validation_failed")
}

// E06-REQ-03: a cycle starts when the day begins where the workspace is. It is never the same day
// in these two timezones.
func TestCycleStartsInTheTimezoneOfTheWorkspace(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	east, err := time.LoadLocation("Pacific/Kiritimati")
	if err != nil {
		t.Fatal(err)
	}
	day := time.Now().In(east).Format(time.DateOnly)
	cycle := tm.rafi.post(cycles, object{"name": "Sprint 1", "starts_on": day, "ends_on": day}).want(t, http.StatusCreated, "").body
	tm.rafi.createItem("WEB", "Today", object{"cycle_id": cycle["id"]})
	for _, tc := range []struct{ timezone, state, active, burndown string }{
		{"Pacific/Kiritimati", "active", "Today", "items 1: 1"},
		{"Pacific/Pago_Pago", "upcoming", "", "items 1:"},
	} {
		version := int(tm.rafi.get(acme).body["version"].(float64))
		tm.rafi.save(version, object{"timezone": tc.timezone}).want(t, http.StatusOK, "")
		one, listed := tm.maya.get(cyclePath(cycle)).body["state"], tm.maya.get(cycles).items(t)[0]["state"]
		if one != tc.state || listed != tc.state {
			t.Errorf("in %s it is %v, and %v in the list", tc.timezone, one, listed)
		}
		wantText(t, "work items of the active cycle", tm.maya.titles("cycle=active"), tc.active)
		wantText(t, "burndown", tm.maya.burndown(cycle), tc.burndown)
	}
}

// E06-REQ-04
func TestWorkItemsInCycles(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	tm.rafi.createProject("OPS")
	tm.rafi.put(webProject+"/members/"+tm.id(t, "ben@agency.co"), nil).want(t, http.StatusNoContent, "")
	first, second, old := tm.rafi.createCycle("Sprint 1", 0, 13), tm.rafi.createCycle("Sprint 2", 14, 27), tm.rafi.createCycle("Sprint 0", -14, -1)
	elsewhere := tm.rafi.post(projects+"/OPS/cycles", cycleBody("Other", 0, 13)).want(t, http.StatusCreated, "").body

	a := tm.maya.createItem("WEB", "A", object{"cycle_id": first["id"]})
	if a["cycle_id"] != first["id"] {
		t.Errorf("created %v", a)
	}
	b, c, d := tm.maya.createItem("WEB", "B"), tm.maya.createItem("WEB", "C"), tm.maya.createItem("WEB", "D")
	if _, ok := b["cycle_id"]; ok {
		t.Errorf("created %v", b)
	}
	tm.jon.plan(second["id"], a, b).want(t, http.StatusOK, "") // a moves
	tm.ben.plan(first["id"], c).want(t, http.StatusOK, "")     // guests fill cycles, too
	tm.jon.set(d, "cycle_id", old["id"])
	tm.jon.set(d, "status_id", tm.jon.status(webProject, "Completed")["id"])
	tm.complete(t, old)
	wantText(t, "history", tm.jon.activity(a, "show=history"), "Maya work_item.created\nJon work_item.updated cycle: [Sprint 1] > [Sprint 2]")

	for _, wrong := range []any{elsewhere["id"], old["id"], uuid.NewString()} {
		tm.jon.plan(wrong, a, b).wantProblem(t, "body.cycle_id")
		tm.jon.post(webProject+"/work-items", object{"title": "New", "cycle_id": wrong}).wantProblem(t, "body.cycle_id")
	}

	wantText(t, "groups", tm.jon.groups("group_by=cycle"), "Sprint 1 1, Sprint 2 2, Sprint 0 1")
	e := tm.jon.createItem("WEB", "E")
	wantText(t, "groups", tm.jon.groups("group_by=cycle"), "Sprint 1 1, Sprint 2 2, Sprint 0 1,  1")
	for query, want := range map[string]string{
		"cycle=" + second["id"].(string):             "A B",
		"cycle=none":                                 "E",
		"cycle=active":                               "C",
		"cycle=active,none":                          "C E",
		"group_by=cycle&group=none":                  "E",
		"group_by=cycle&group=" + old["id"].(string): "D",
		"cycle=active&priority=high":                 "",
		"cycle=" + uuid.NewString():                  "",
	} {
		wantText(t, query, tm.jon.titles("sort=manual&"+query), want)
	}
	tm.jon.get(webProject+"/work-items?cycle=soon").wantProblem(t, "query.cycle")
	if got := tm.jon.get(itemPath(c)+"/neighbors?group_by=cycle&sort=manual").want(t, http.StatusOK, "").body; got["position"] != 1.0 || got["next"] != a["code"] {
		t.Errorf("the first of the active cycle: %v", got)
	}
	if got := tm.jon.get(itemPath(e)+"/neighbors?group_by=cycle&sort=manual").want(t, http.StatusOK, "").body; got["position"] != 5.0 || got["previous"] != d["code"] {
		t.Errorf("the one without a cycle: %v", got)
	}
	if got := tm.jon.get(itemPath(e)+"/neighbors?cycle=active").want(t, http.StatusOK, "").body; got["position"] != nil || got["total"] != 1.0 {
		t.Errorf("out of the list: %v", got)
	}

	tm.jon.plan(nil, a).want(t, http.StatusOK, "")
	if got := tm.jon.details(a["code"].(string))["work_item"].(map[string]any); got["cycle_id"] != nil {
		t.Errorf("taken out: %v", got)
	}
	tm.complete(t, first)
	wantText(t, "work items of no active cycle", tm.jon.titles("cycle=active"), "")

	// Two people put it into different cycles (INV-5).
	version := tm.jon.item(b["id"].(string))["version"]
	tm.jon.patch(itemPath(b), object{"version": version, "cycle_id": nil}).want(t, http.StatusOK, "")
	tm.maya.patch(itemPath(b), object{"version": version, "cycle_id": second["id"]}).want(t, http.StatusConflict, "version_conflict")
	tm.maya.patch(itemPath(b), object{"version": version, "priority": "high"}).want(t, http.StatusOK, "")
}

// E06-REQ-05
func TestCycleProgress(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	maya, jon := tm.id(t, "maya@company.com"), tm.id(t, "jon@company.com")
	cycle := tm.rafi.createCycle("Sprint 1", 0, 13)
	empty := tm.rafi.progress(cycle)
	if got := empty["cycle"].(map[string]any); got["total"] != 0.0 || len(empty["assignees"].([]any)) != 0 {
		t.Errorf("an empty cycle has %v", empty)
	}
	working, done := tm.rafi.status(webProject, "Working on")["id"], tm.rafi.status(webProject, "Completed")["id"]
	for _, fields := range []object{
		{"assignee_id": maya, "status_id": done}, {"assignee_id": maya, "status_id": working}, {"assignee_id": maya},
		{"assignee_id": jon, "status_id": done}, {}, {},
	} {
		fields["cycle_id"] = cycle["id"]
		tm.rafi.createItem("WEB", "Work", fields)
	}
	gone := tm.rafi.createItem("WEB", "Archived", object{"cycle_id": cycle["id"]})
	tm.rafi.archive(gone["id"].(string))
	tm.rafi.createItem("WEB", "Not in it", object{"assignee_id": jon})

	progress := tm.maya.progress(cycle)
	listed := tm.maya.get(cycles).items(t)[0]
	for where, c := range map[string]map[string]any{"progress": progress["cycle"].(map[string]any), "list": listed} {
		got := fmt.Sprintf("%v %v %v %v, %s of %v", c["total"], c["completed"], c["in_progress"], c["not_started"], fields(list(c["assignees"]), "name"), c["assignee_count"])
		wantText(t, where, got, "6 map[count:2 percent:33] map[count:1 percent:17] map[count:3 percent:50], Maya Jon of 2")
	}
	var people []string
	for _, share := range list(progress["assignees"]) {
		name := "Unassigned"
		if person, ok := share["person"].(map[string]any); ok {
			name = person["name"].(string)
		}
		people = append(people, fmt.Sprintf("%s %v/%v", name, share["completed"], share["total"]))
	}
	wantText(t, "assignees", strings.Join(people, ", "), "Maya 1/3, Jon 1/1, Unassigned 0/2")
	wantText(t, "burndown", tm.maya.burndown(cycle), "items 6: 4")
}

// E06-REQ-06
func TestBurndown(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	open, done := tm.rafi.status(webProject, "Not started")["id"], tm.rafi.status(webProject, "Completed")["id"]
	cycle := tm.rafi.createCycle("Sprint 1", 1, 8)
	items := make([]map[string]any, 6)
	for n := range items {
		items[n] = tm.rafi.createItem("WEB", fmt.Sprintf("Item %d", n))
	}
	tm.rafi.plan(cycle["id"], items[:5]...).want(t, http.StatusOK, "")
	wantText(t, "before it starts", tm.rafi.burndown(cycle), "items 5:")
	tm.passDays(t, 1)
	wantText(t, "the first day", tm.rafi.burndown(cycle), "items 5: 5")
	tm.rafi.set(items[0], "status_id", done)
	wantText(t, "one completed", tm.rafi.burndown(cycle), "items 5: 4")
	tm.passDays(t, 1)
	tm.rafi.set(items[1], "status_id", done)
	tm.passDays(t, 1)
	tm.rafi.set(items[0], "status_id", open) // opened again
	wantText(t, "one opened again", tm.rafi.burndown(cycle), "items 5: 4 3 4")
	tm.passDays(t, 1)
	tm.rafi.plan(cycle["id"], items[5]).want(t, http.StatusOK, "") // added
	tm.passDays(t, 1)
	tm.rafi.plan(nil, items[2]).want(t, http.StatusOK, "") // removed
	tm.rafi.archive(items[3]["id"].(string))               // and archived
	wantText(t, "removed and archived", tm.rafi.burndown(cycle), "items 4: 4 3 4 5 3")
	tm.passDays(t, 1)
	tm.rafi.restore(items[3]["id"].(string))
	wantText(t, "restored", tm.rafi.burndown(cycle), "items 5: 4 3 4 5 3 4")

	// The category of a status changes later. What remained on the days before stays the same.
	working := tm.rafi.status(webProject, "Working on")
	tm.rafi.set(items[4], "status_id", working["id"])
	tm.passDays(t, 1)
	tm.rafi.patch(webProject+"/statuses/"+working["id"].(string), object{"version": working["version"], "category": "done"}).want(t, http.StatusOK, "")
	const history = "4 3 4 5 3 4 3"
	wantText(t, "another category", tm.rafi.burndown(cycle), "items 5: "+history)
	// The same from events that do not say which category it was.
	tm.exec(t, "UPDATE events SET changes = changes #- '{status_id,new_category}' #- '{status_id,old_category}' WHERE changes ? 'status_id'")
	wantText(t, "events without categories", tm.rafi.burndown(cycle), "items 5: "+history)

	// The chart stops at the last day, which was yesterday.
	tm.passDays(t, 2)
	if got := tm.rafi.get(cyclePath(cycle)).body; got["ends_on"] != dayFrom(-1) || got["state"] != "active" {
		t.Errorf("the ended cycle is %v", got)
	}
	tm.rafi.set(items[4], "status_id", open)
	wantText(t, "after its last day", tm.rafi.burndown(cycle), "items 5: "+history+" 3")
	ideal := tm.rafi.progress(cycle)["burndown"].(map[string]any)["days"].([]any)
	if first, last := ideal[0].(map[string]any), ideal[7].(map[string]any); len(ideal) != 8 || first["ideal"] != 5.0 || last["ideal"] != 0.0 {
		t.Errorf("the ideal line goes from %v to %v", first, last)
	}
}

// E06-REQ-06
func TestBurndownAfterAStatusIsDeleted(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	open, done := tm.rafi.status(webProject, "Not started")["id"], tm.rafi.status(webProject, "Completed")["id"]
	working := tm.rafi.status(webProject, "Working on")
	path := webProject + "/statuses/" + working["id"].(string)
	cycle := tm.rafi.createCycle("Sprint 1", 0, 9)
	a := tm.rafi.createItem("WEB", "A", object{"cycle_id": cycle["id"], "status_id": working["id"]})
	b := tm.rafi.createItem("WEB", "B", object{"cycle_id": cycle["id"]})
	tm.rafi.createItem("WEB", "C", object{"cycle_id": cycle["id"]})
	tm.passDays(t, 1)
	tm.rafi.patch(path, object{"version": working["version"], "category": "done"}).want(t, http.StatusOK, "")
	tm.passDays(t, 1)
	tm.rafi.set(b, "status_id", working["id"])
	tm.passDays(t, 1)
	tm.rafi.set(b, "status_id", open)
	tm.passDays(t, 1)
	tm.rafi.set(a, "status_id", open)
	tm.rafi.set(a, "status_id", working["id"])
	const history = "items 3: 3 2 1 2 2"
	wantText(t, "before the deletion", tm.rafi.burndown(cycle), history)
	tm.rafi.delete(path+"?replacement="+done.(string)).want(t, http.StatusNoContent, "")
	wantText(t, "after the deletion", tm.rafi.burndown(cycle), history)
	// The same from events that do not say which category it was.
	tm.exec(t, "UPDATE events SET changes = changes #- '{status_id,new_category}' #- '{status_id,old_category}' WHERE changes ? 'status_id'")
	wantText(t, "events without categories", tm.rafi.burndown(cycle), history)
}

// E06-REQ-06
func TestBurndownInPoints(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	done := tm.rafi.status(webProject, "Completed")["id"]
	cycle := tm.rafi.createCycle("Sprint 1", 0, 9)
	a := tm.rafi.createItem("WEB", "A", object{"cycle_id": cycle["id"], "estimate": 5})
	b := tm.rafi.createItem("WEB", "B", object{"cycle_id": cycle["id"]})
	wantText(t, "one without an estimate", tm.rafi.burndown(cycle), "items 2: 2")
	tm.passDays(t, 1)
	tm.rafi.set(b, "estimate", 3)
	// An estimate that comes later is no new work.
	wantText(t, "all with an estimate", tm.rafi.burndown(cycle), "points 8: 8 8")
	tm.rafi.set(a, "estimate", 8)
	tm.rafi.set(b, "status_id", done)
	wantText(t, "another estimate", tm.rafi.burndown(cycle), "points 11: 8 8")
	tm.passDays(t, 1)
	tm.rafi.set(a, "estimate", 0)
	wantText(t, "nothing to do", tm.rafi.burndown(cycle), "points 3: 8 8 0")
	tm.rafi.set(a, "estimate", nil)
	wantText(t, "without an estimate again", tm.rafi.burndown(cycle), "items 2: 2 1 1")
}

// E06-REQ-07
func TestScopeChanges(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	first, next := tm.rafi.createCycle("Sprint 1", 0, 6), tm.rafi.createCycle("Sprint 2", 7, 13)
	last := tm.rafi.createCycle("Sprint 3", 14, 20)
	var items []map[string]any
	for n := range 6 {
		items = append(items, tm.rafi.createItem("WEB", fmt.Sprintf("Item%d", n)))
	}
	tm.rafi.plan(first["id"], items[0], items[1], items[2]).want(t, http.StatusOK, "")
	tm.rafi.plan(next["id"], items[3]).want(t, http.StatusOK, "")
	tm.rafi.plan(last["id"], items[5]).want(t, http.StatusOK, "")
	tm.rafi.plan(next["id"], items[2], items[5]).want(t, http.StatusOK, "") // from one that has started, and from a later one
	wantText(t, "before it starts", tm.rafi.scope(next), "0 added, 1 from Sprint 1")
	tm.passDays(t, 8)
	tm.rafi.plan(next["id"], items[0], items[4]).want(t, http.StatusOK, "")
	wantText(t, "on the second day", tm.rafi.scope(next), "1 added, 2 from Sprint 1")
	wantText(t, "the one before", tm.rafi.scope(first), "0 added")

	of := "sort=manual&cycle=" + next["id"].(string)
	wantText(t, "added", tm.maya.titles(of+"&scope=added"), "Item4")
	wantText(t, "carried over", tm.maya.titles(of+"&scope="+first["id"].(string)), "Item0 Item2")
	wantText(t, "carried over from nowhere", tm.maya.titles(of+"&scope="+uuid.NewString()), "")
	wantText(t, "groups", tm.maya.groups(of+"&scope=added"), "Backlog 1")
	if got := tm.maya.get(itemPath(items[0])+"/neighbors?"+of+"&scope="+first["id"].(string)).want(t, http.StatusOK, "").body; got["total"] != 2.0 || got["next"] != items[2]["code"] {
		t.Errorf("neighbors: %v", got)
	}
	for _, query := range []string{"scope=added", "scope=added&cycle=active", of + "&scope=soon", of + ",none&scope=added"} {
		tm.maya.get(webProject+"/work-items?"+query).wantProblem(t, "query.scope")
	}

	// Going out and coming in again counts from the last time.
	tm.rafi.plan(nil, items[0], items[3]).want(t, http.StatusOK, "")
	tm.rafi.plan(next["id"], items[0], items[3]).want(t, http.StatusOK, "")
	wantText(t, "in and out", tm.rafi.scope(next), "3 added, 1 from Sprint 1")
}

// E06-REQ-01
func TestDeleteCycle(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	cycle, old := tm.rafi.createCycle("Sprint 1", 0, 6), tm.rafi.createCycle("Sprint 0", -7, -1)
	a := tm.rafi.createItem("WEB", "A", object{"cycle_id": cycle["id"]})
	b := tm.rafi.createItem("WEB", "B", object{"cycle_id": cycle["id"]})
	tm.rafi.archive(b["id"].(string))
	tm.maya.delete(cyclePath(cycle)).want(t, http.StatusNoContent, "")
	tm.maya.delete(cyclePath(cycle)).want(t, http.StatusNotFound, "not_found")
	tm.maya.get(cyclePath(cycle)+"/progress").want(t, http.StatusNotFound, "not_found")
	tm.wantEvent(t, "cycle.deleted", cycle["id"])
	tm.rafi.restore(b["id"].(string))
	for _, item := range []map[string]any{a, b} {
		if got := tm.rafi.item(item["id"].(string)); got["cycle_id"] != nil || got["version"] != 2.0 {
			t.Errorf("it is %v", got)
		}
	}
	wantText(t, "history", tm.jon.activity(a, "show=history"), "Rafi work_item.created\nMaya work_item.updated cycle: [Sprint 1] > []")
	tm.rafi.plan(cycle["id"], a).wantProblem(t, "body.cycle_id")

	tm.complete(t, old)
	tm.rafi.delete(cyclePath(old)).want(t, http.StatusConflict, "cycle_completed")
	tm.rafi.patch(cyclePath(old), object{"version": 1, "name": "New"}).want(t, http.StatusConflict, "cycle_completed")
}

// INV-5
func TestTwoPeopleChangeTheDaysOfACycle(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	cycle := tm.rafi.createCycle("Sprint 1", 0, 6)
	saved := tm.maya.patch(cyclePath(cycle), object{"version": 1, "ends_on": dayFrom(9)}).want(t, http.StatusOK, "").body
	if saved["ends_on"] != dayFrom(9) || saved["version"] != 2.0 {
		t.Errorf("saved %v", saved)
	}
	tm.jon.patch(cyclePath(cycle), object{"version": 1, "ends_on": dayFrom(4)}).want(t, http.StatusConflict, "version_conflict")
	if got := tm.jon.get(cyclePath(cycle)).body; got["ends_on"] != dayFrom(9) {
		t.Errorf("the second one overwrote it: %v", got)
	}
	tm.wantEvent(t, "cycle.updated", cycle["id"])
	if n := tm.count(t, "SELECT count(*) FROM events WHERE type = 'cycle.updated'"); n != 1 {
		t.Errorf("%d events", n)
	}
	// The same values again are no change.
	if got := tm.jon.patch(cyclePath(cycle), object{"version": 2, "ends_on": dayFrom(9), "name": "Sprint 1", "lead_id": nil}).want(t, http.StatusOK, "").body; got["version"] != 2.0 {
		t.Errorf("version %v", got["version"])
	}
	tm.jon.patch(cyclePath(cycle), object{"version": 2, "ends_on": dayFrom(-1)}).wantProblem(t, "body.ends_on")
}

// Whoever no longer sees a project does not lead a cycle in it either.
func TestCycleLosesItsLead(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	lead := func(cycle map[string]any) any { return personID(tm.rafi.get(cyclePath(cycle)).body, "lead") }
	var led []map[string]any
	for n, email := range []string{"maya@company.com", "jon@company.com", "priya@company.com"} {
		body := cycleBody(email, 10*n, 10*n+5)
		body["lead_id"] = tm.id(t, email)
		led = append(led, tm.rafi.post(cycles, body).want(t, http.StatusCreated, "").body)
	}
	maya := tm.rafi.member("maya@company.com")
	tm.rafi.remove(maya).want(t, http.StatusNoContent, "")
	if lead(led[0]) != nil {
		t.Error("someone who left still leads a cycle")
	}
	tm.wantEvent(t, "cycle.updated", led[0]["id"])
	tm.rafi.patch(webProject, object{"version": 1, "visibility": "private"}).want(t, http.StatusOK, "")
	if lead(led[1]) != nil || lead(led[2]) == nil {
		t.Errorf("in the private project %v and %v lead", lead(led[1]), lead(led[2]))
	}
}

// An archived project comes back with its cycles, and takes them along when it is deleted for good.
func TestCyclesOfAnArchivedProject(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	cycle := tm.rafi.createCycle("Sprint 1", 0, 6)
	item := tm.rafi.createItem("WEB", "A", object{"cycle_id": cycle["id"]})
	tm.rafi.post(webProject+"/archive", nil).want(t, http.StatusNoContent, "")
	for _, path := range []string{cycles, cyclePath(cycle), cyclePath(cycle) + "/progress"} {
		tm.rafi.get(path).want(t, http.StatusNotFound, "not_found")
	}
	tm.rafi.patch(cyclePath(cycle), object{"version": 1, "name": "X"}).want(t, http.StatusNotFound, "not_found")
	tm.rafi.post(webProject+"/restore", nil).want(t, http.StatusOK, "")
	if got := tm.rafi.item(item["id"].(string)); got["cycle_id"] != cycle["id"] {
		t.Errorf("it came back as %v", got)
	}
	tm.rafi.post(webProject+"/archive", nil).want(t, http.StatusNoContent, "")
	tm.exec(t, "UPDATE projects SET archived_at = now() - INTERVAL '91 days'")
	tm.work(t, nil, "project.cleanup")
	if n := tm.count(t, "SELECT (SELECT count(*) FROM cycles) + (SELECT count(*) FROM work_items) + (SELECT count(*) FROM events WHERE subject_type = 'cycle')"); n != 0 {
		t.Errorf("%d rows are left", n)
	}
	if got := tm.traces(t, cycle["id"]); len(got) > 0 {
		t.Errorf("the cycle is still in %v", got)
	}
}
