package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// ending returns the numbers, people and chart of a cycle, without what is about today.
func (c *client) ending(cycle map[string]any) map[string]any {
	c.t.Helper()
	body := c.progress(cycle)
	delete(body, "today")
	return body
}

// into chooses an existing cycle for the rest.
func into(cycle map[string]any) object { return object{"to": "cycle", "cycle_id": cycle["id"]} }

// E06-REQ-08
func TestCompleteCycle(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	tm.rafi.put(webProject+"/members/"+tm.id(t, "ben@agency.co"), nil).want(t, http.StatusNoContent, "")
	done := tm.rafi.status(webProject, "Completed")["id"]
	first, next := tm.rafi.createCycle("Sprint 1", 0, 6), tm.rafi.createCycle("Sprint 2", 7, 13)
	in := func(title string, fields object) map[string]any {
		fields["cycle_id"] = first["id"]
		return tm.maya.createItem("WEB", title, fields)
	}
	a, b, finished := in("A", object{}), in("B", object{"status_id": tm.rafi.status(webProject, "Working on")["id"]}), in("Done", object{"status_id": done})
	away := in("Away", object{})
	tm.rafi.archive(away["id"].(string))

	tm.ben.finish(first, into(next)).want(t, http.StatusForbidden, "forbidden")
	tm.addUser(t, "stranger@company.com").post(cyclePath(first)+"/complete", object{"version": 1, "leftovers": into(next)}).want(t, http.StatusNotFound, "not_found")
	tm.maya.finish(next, object{"to": "none"}).want(t, http.StatusConflict, "cycle_not_started")
	tm.maya.finish(first, object{"to": "cycle"}).wantProblem(t, "body.leftovers.cycle_id")
	tm.maya.finish(first, object{"to": "new_cycle"}).wantProblem(t, "body.leftovers.new_cycle")
	tm.maya.finish(first, object{"to": "later"}).wantProblem(t, "body.leftovers.to")

	r := tm.maya.finish(first, into(next)).want(t, http.StatusOK, "").body
	cycle := r["cycle"].(map[string]any)
	if r["moved"] != 2.0 || r["moved_to"].(map[string]any)["name"] != "Sprint 2" || cycle["state"] != "completed" || cycle["completed_at"] == nil || cycle["version"] != 2.0 ||
		personID(cycle, "completed_by") != tm.id(t, "maya@company.com") {
		t.Errorf("completed %v", r)
	}
	wantText(t, "what stays", tm.maya.titles("cycle="+first["id"].(string)), "Done")
	wantText(t, "what moved", tm.maya.titles("sort=manual&cycle="+next["id"].(string)), "A B")
	if tm.maya.item(finished["id"].(string))["version"] != 1.0 || tm.maya.item(a["id"].(string))["version"] != 2.0 {
		t.Error("not only what moved has a new version")
	}
	// An archived one goes along, and is where the others are when it comes back.
	tm.rafi.restore(away["id"].(string))
	if got := tm.rafi.item(away["id"].(string)); got["cycle_id"] != next["id"] {
		t.Errorf("restored %v", got)
	}

	// The history says why.
	wantText(t, "history", tm.jon.activity(b, "show=history"), "Maya work_item.created\nMaya work_item.updated cycle: [Sprint 1] > [Sprint 2]")
	if cause := tm.jon.get(itemPath(b) + "/activity?show=history").items(t)[0]["cause"]; cause != "cycle.completed" {
		t.Errorf("the cause is %v", cause)
	}
	tm.wantEvent(t, "cycle.completed", first["id"])
	if n := tm.count(t, "SELECT count(*) FROM events e JOIN events c ON c.id = e.cause_id WHERE e.type = 'work_item.updated' AND c.type = 'cycle.completed' AND c.id < e.id"); n != 3 {
		t.Errorf("%d changes because of it, want 3", n)
	}
	wantText(t, "scope of the next cycle", tm.jon.scope(next), "0 added, 3 from Sprint 1")

	// Out of any cycle, and nothing left at all.
	tm.passDays(t, 7)
	if r := tm.jon.finish(next, object{"to": "none"}).want(t, http.StatusOK, "").body; r["moved"] != 3.0 || r["moved_to"] != nil {
		t.Errorf("completed %v", r)
	}
	wantText(t, "without a cycle", tm.jon.titles("sort=manual&cycle=none"), "A B Away")
	wantText(t, "history", tm.jon.activity(b, "show=history"), "Maya work_item.created\nMaya work_item.updated cycle: [Sprint 1] > [Sprint 2]\nJon work_item.updated cycle: [Sprint 2] > []")
	empty := tm.jon.createCycle("Sprint 3", 7, 7)
	tm.passDays(t, 7)
	if r := tm.jon.finish(empty, object{"to": "nothing"}).want(t, http.StatusOK, "").body; r["moved"] != 0.0 {
		t.Errorf("completed %v", r)
	}
	if left := tm.jon.progress(empty)["scope_changes"].(map[string]any)["leftovers"].(map[string]any); left["count"] != 0.0 {
		t.Errorf("left over: %v", left)
	}
}

// E06-REQ-08: the cycle for the rest is gone before the click.
func TestCompleteCycleWithoutItsTarget(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	tm.rafi.createProject("OPS")
	first, late := tm.rafi.createCycle("Sprint 1", -6, 0), tm.rafi.createCycle("Sprint 0", -20, -10)
	deleted, completed, open := tm.rafi.createCycle("Deleted", 1, 5), tm.rafi.createCycle("Completed", -30, -21), tm.rafi.createCycle("Open", 6, 9)
	elsewhere := tm.rafi.post(projects+"/OPS/cycles", cycleBody("Elsewhere", 0, 5)).want(t, http.StatusCreated, "").body
	item := tm.rafi.createItem("WEB", "A", object{"cycle_id": first["id"]})
	tm.rafi.delete(cyclePath(deleted)).want(t, http.StatusNoContent, "")
	tm.complete(t, completed)
	events := tm.count(t, "SELECT count(*) FROM events")
	for _, gone := range []map[string]any{deleted, completed, elsewhere, first, {"id": uuid.NewString()}} {
		tm.maya.finish(first, into(gone)).want(t, http.StatusConflict, "target_gone")
	}
	// INV-5: whoever has not seen the latest version changes nothing.
	tm.jon.patch(cyclePath(first), object{"version": 1, "name": "Sprint One"}).want(t, http.StatusOK, "")
	tm.maya.post(cyclePath(first)+"/complete", object{"version": 1, "leftovers": into(open)}).want(t, http.StatusConflict, "version_conflict")
	if got := tm.maya.item(item["id"].(string)); got["cycle_id"] != first["id"] || got["version"] != 1.0 {
		t.Errorf("it moved: %v", got)
	}
	if got := tm.maya.get(cyclePath(first)).body; got["state"] != "active" || got["version"] != 2.0 {
		t.Errorf("the cycle is %v", got)
	}
	if n := tm.count(t, "SELECT count(*) FROM events"); n != events+1 {
		t.Errorf("%d events, want %d", n, events+1)
	}
	// One that has started already can take them, too.
	if r := tm.maya.finish(late, into(first)).want(t, http.StatusOK, "").body; r["moved_to"].(map[string]any)["name"] != "Sprint One" {
		t.Errorf("completed %v", r)
	}
}

// E06-REQ-08
func TestCompleteCycleIntoANewOne(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	first := tm.rafi.createCycle("Sprint 1", -6, 0)
	tm.rafi.createCycle("Sprint 5", 20, 30)
	tm.rafi.createItem("WEB", "A", object{"cycle_id": first["id"]})
	fresh := func(name string, starts, ends int) object {
		return object{"to": "new_cycle", "new_cycle": cycleBody(name, starts, ends)}
	}
	r := tm.maya.finish(first, fresh("Sprint 2", 15, 20)).want(t, http.StatusConflict, "cycle_overlap")
	if !strings.Contains(r.body["detail"].(string), "Sprint 5") {
		t.Errorf("the answer does not name the cycle: %s", r.raw)
	}
	tm.maya.finish(first, fresh("Sprint 2", 0, 7)).want(t, http.StatusConflict, "cycle_overlap") // with the one that is completed
	tm.maya.finish(first, fresh(" ", 1, 7)).wantProblem(t, "body.leftovers.new_cycle.name")
	tm.maya.finish(first, fresh("Sprint 2", 7, 1)).wantProblem(t, "body.leftovers.new_cycle.ends_on")
	if n := tm.count(t, "SELECT count(*) FROM cycles") + tm.count(t, "SELECT count(*) FROM events WHERE type = 'cycle.completed'"); n != 2 {
		t.Errorf("%d cycles and completions, want 2", n)
	}
	r = tm.maya.finish(first, fresh("Sprint 2", 1, 7)).want(t, http.StatusOK, "")
	next := r.body["moved_to"].(map[string]any)
	if got := tm.maya.get(cyclePath(next)).want(t, http.StatusOK, "").body; r.body["moved"] != 1.0 || got["name"] != "Sprint 2" || got["starts_on"] != dayFrom(1) || got["ends_on"] != dayFrom(7) {
		t.Errorf("moved %v into %v", r.body["moved"], got)
	}
	tm.wantEvent(t, "cycle.created", next["id"])
	wantText(t, "filled", tm.maya.titles("cycle="+next["id"].(string)), "A")
}

// E06-REQ-08: somebody reopens one after the page said that nothing is left. Nobody chose where it goes.
func TestSomethingIsLeftAfterAll(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	done := tm.rafi.status(webProject, "Completed")["id"]
	cycle := tm.rafi.createCycle("Sprint 1", 0, 6)
	item := tm.rafi.createItem("WEB", "A", object{"cycle_id": cycle["id"], "status_id": done})
	tm.jon.set(item, "status_id", tm.jon.status(webProject, "Backlog")["id"])
	events := tm.count(t, "SELECT count(*) FROM events")
	tm.maya.finish(cycle, object{"to": "nothing"}).want(t, http.StatusConflict, "something_left")
	if got := tm.maya.get(cyclePath(cycle)).want(t, http.StatusOK, "").body; got["state"] != "active" || got["version"] != 1.0 {
		t.Errorf("the cycle is %v", got)
	}
	if got := tm.maya.item(item["id"].(string)); got["cycle_id"] != cycle["id"] || got["version"] != 2.0 {
		t.Errorf("it moved: %v", got)
	}
	if n := tm.count(t, "SELECT count(*) FROM events"); n != events {
		t.Errorf("%d new events", n-events)
	}
	tm.jon.set(item, "status_id", done)
	if r := tm.maya.finish(cycle, object{"to": "nothing"}).want(t, http.StatusOK, "").body; r["moved"] != 0.0 {
		t.Errorf("completed %v", r)
	}
}

// E06-REQ-08: somebody completes one of the work items while the question is on the screen.
func TestLeftoversChangeMeanwhile(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	cycle, next := tm.rafi.createCycle("Sprint 1", 0, 6), tm.rafi.createCycle("Sprint 2", 7, 13)
	a, b := tm.rafi.createItem("WEB", "A", object{"cycle_id": cycle["id"]}), tm.rafi.createItem("WEB", "B", object{"cycle_id": cycle["id"]})
	seen := tm.maya.progress(cycle)["cycle"].(map[string]any)
	tm.jon.set(a, "status_id", tm.jon.status(webProject, "Completed")["id"])
	r := tm.maya.post(cyclePath(cycle)+"/complete", object{"version": seen["version"], "leftovers": into(next)}).want(t, http.StatusOK, "").body
	if r["moved"] != 1.0 {
		t.Errorf("%v moved, want 1", r["moved"])
	}
	wantText(t, "what moved", tm.maya.titles("cycle="+next["id"].(string)), b["title"].(string))
	if got := tm.maya.progress(cycle)["cycle"].(map[string]any)["completed"].(map[string]any)["count"]; got != 1.0 {
		t.Errorf("%v are completed, want 1", got)
	}
}

// E06-REQ-09
func TestTwoPeopleCompleteACycle(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	cycle, next := tm.rafi.createCycle("Sprint 1", 0, 6), tm.rafi.createCycle("Sprint 2", 7, 13)
	for n := range 4 {
		tm.rafi.createItem("WEB", fmt.Sprintf("Item%d", n), object{"cycle_id": cycle["id"]})
	}
	var calls []func() response
	for n := range 6 {
		who, rest := []*client{tm.maya, tm.jon, tm.priya}[n%3], object{"to": "none"}
		if n%2 == 0 {
			rest = into(next)
		}
		calls = append(calls, func() response {
			return who.post(cyclePath(cycle)+"/complete", object{"version": 1, "leftovers": rest})
		})
	}
	if got := parallel(calls...); got[http.StatusOK] != 1 || got[http.StatusConflict] != 5 {
		t.Fatalf("answers: %v", got)
	}
	if n := tm.count(t, "SELECT count(*) FROM events WHERE type = 'work_item.updated'"); n != 4 {
		t.Errorf("%d moves, want 4", n)
	}
	who := tm.rafi.get(cyclePath(cycle)).body["completed_by"].(map[string]any)["name"].(string)
	// The second one has an old version by now. Who was faster says more than that.
	r := tm.rafi.post(cyclePath(cycle)+"/complete", object{"version": 1, "leftovers": into(next)}).want(t, http.StatusConflict, "already_completed")
	if r.body["detail"] != who+" has already completed this cycle." {
		t.Errorf("the answer is %v", r.body["detail"])
	}
}

// E06-REQ-10
func TestCompletedCycleStaysAsItWas(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	jon, maya := tm.id(t, "jon@company.com"), tm.id(t, "maya@company.com")
	done := tm.rafi.status(webProject, "Completed")
	earlier := tm.rafi.createCycle("Sprint 0", -4, -1)
	body := cycleBody("Sprint 1", 0, 6)
	body["lead_id"] = jon
	cycle := tm.rafi.post(cycles, body).want(t, http.StatusCreated, "").body
	next := tm.rafi.createCycle("Sprint 2", 7, 13)
	var items []map[string]any
	for n, fields := range []object{{"assignee_id": jon, "estimate": 5}, {"assignee_id": jon, "estimate": 3}, {"assignee_id": maya, "estimate": 2}, {"estimate": 1}} {
		fields["cycle_id"] = cycle["id"]
		items = append(items, tm.rafi.createItem("WEB", fmt.Sprintf("Item%d", n), fields))
	}
	carried := tm.rafi.createItem("WEB", "Carried", object{"cycle_id": earlier["id"], "estimate": 8})
	tm.rafi.plan(cycle["id"], carried).want(t, http.StatusOK, "")
	tm.passDays(t, 2)
	tm.rafi.set(items[0], "status_id", done["id"])
	tm.rafi.createItem("WEB", "Added", object{"cycle_id": cycle["id"], "estimate": 1})
	tm.rafi.set(items[2], "status_id", done["id"])

	// What is frozen is what everybody saw a moment before.
	live, before := tm.maya.ending(cycle), tm.maya.burndown(cycle)
	wantText(t, "burndown", before, "points 20: 19 19 13")
	tm.jon.finish(cycle, into(next)).want(t, http.StatusOK, "")
	frozen := tm.maya.ending(cycle)
	// The cycle on its own, and in both files of the export.
	views := func(c *client) (all [3]any) {
		all[0] = c.get(cyclePath(cycle)).want(t, http.StatusOK, "").body
		files := unzip(t, tm.rafi.get(filePath(tm.export(t, "completed"))).want(t, http.StatusOK, "").raw)
		for _, row := range readCSV(t, files["csv/WEB/cycles.csv"], ',') {
			if row[0] == "Sprint 1" {
				all[1] = row
			}
		}
		for _, row := range rowsOf(t, files, "cycles") {
			if row["id"] == cycle["id"] {
				all[2] = row
			}
		}
		if people := rowsOf(t, files, "people"); !slices.ContainsFunc(people, func(p map[string]any) bool { return p["id"] == jon }) {
			t.Errorf("the lead is not among %v", people)
		}
		return all
	}
	kept := views(tm.maya)
	if lead := personID(kept[0].(map[string]any), "lead"); lead != jon || kept[1].([]string)[3] != "Jon" || kept[2].(map[string]any)["lead_id"] != jon {
		t.Errorf("the lead is missing in %v", kept)
	}
	scope, listed := frozen["scope_changes"].(map[string]any), frozen["cycle"].(map[string]any)
	if left := scope["leftovers"].(map[string]any); left["count"] != 4.0 || left["moved_to"].(map[string]any)["name"] != "Sprint 2" {
		t.Errorf("left over: %v", left)
	}
	if listed["state"] != "completed" || personID(listed, "completed_by") != jon {
		t.Errorf("the cycle is %v", listed)
	}
	same := func(now map[string]any) {
		t.Helper()
		var with, without map[string]any
		for _, copied := range []struct {
			from map[string]any
			to   *map[string]any
		}{{live, &with}, {now, &without}} {
			text, err := json.Marshal(copied.from)
			if err == nil {
				err = json.Unmarshal(text, copied.to)
			}
			if err != nil {
				t.Fatal(err)
			}
			for _, field := range []string{"state", "version", "completed_at", "completed_by"} {
				delete((*copied.to)["cycle"].(map[string]any), field)
			}
			delete((*copied.to)["scope_changes"].(map[string]any), "leftovers")
		}
		if !reflect.DeepEqual(with, without) {
			t.Errorf("before %v\nafter  %v", with, without)
		}
	}
	same(frozen)

	// Everything about it changes: work items, people, statuses, the day and the other cycles.
	tm.rafi.set(items[0], "estimate", 100)
	tm.rafi.set(items[0], "status_id", tm.rafi.status(webProject, "Backlog")["id"])
	tm.rafi.set(items[2], "assignee_id", nil)
	tm.rafi.plan(next["id"], items[2]).want(t, http.StatusOK, "")
	tm.rafi.archive(items[0]["id"].(string))
	tm.exec(t, "UPDATE work_items SET archived_at = now() - INTERVAL '91 days' WHERE id::text = $1", items[0]["id"])
	tm.work(t, nil, "project.cleanup")
	if n := tm.count(t, "SELECT count(*) FROM work_items WHERE id::text = $1", items[0]["id"]); n != 0 {
		t.Fatal("it is not deleted for good")
	}
	tm.rafi.patch(webProject+"/statuses/"+done["id"].(string), object{"version": done["version"], "name": "Shipped"}).want(t, http.StatusOK, "")
	tm.rafi.delete(cyclePath(earlier)).want(t, http.StatusNoContent, "")
	tm.rafi.patch(cyclePath(next), object{"version": 1, "name": "Renamed"}).want(t, http.StatusOK, "")
	tm.rafi.remove(tm.rafi.member("jon@company.com")).want(t, http.StatusNoContent, "") // the lead, who has completed it
	tm.exec(t, "UPDATE users SET name = 'Someone else' WHERE id::text = $1", maya)

	if n := tm.count(t, "SELECT count(*) FROM cycles WHERE id = $1 AND lead_id IS NULL", cycle["id"]); n != 1 {
		t.Fatal("the lead is still in the column")
	}
	after := tm.priya.ending(cycle)
	same(after)
	if !reflect.DeepEqual(after, frozen) {
		t.Errorf("before %v\nafter  %v", frozen, after)
	}
	if now := views(tm.priya); !reflect.DeepEqual(now, kept) {
		t.Errorf("before %v\nafter  %v", kept, now)
	}
	if n := tm.count(t, "SELECT count(*) FROM events WHERE type = 'cycle.updated' AND subject_id = $1", cycle["id"]); n != 0 {
		t.Errorf("%d changes of a completed cycle", n)
	}
	if left := after["scope_changes"].(map[string]any)["leftovers"]; !reflect.DeepEqual(left, scope["leftovers"]) {
		t.Errorf("left over: %v, before %v", left, scope["leftovers"])
	}
	wantText(t, "burndown", tm.priya.burndown(cycle), before)
	for _, one := range tm.priya.get(cycles + "?state=completed").items(t) {
		if want := after["cycle"]; !reflect.DeepEqual(one, want) {
			t.Errorf("the list has %v, want %v", one, want)
		}
	}
	// Nobody opens or changes it again, and nothing comes into it.
	tm.priya.delete(cyclePath(cycle)).want(t, http.StatusConflict, "cycle_completed")
	tm.priya.plan(cycle["id"], items[1]).wantProblem(t, "body.cycle_id")
	tm.exec(t, "UPDATE cycles SET result = jsonb_set(result, '{format}', '2') WHERE result IS NOT NULL")
	tm.priya.get(cyclePath(cycle)+"/progress").want(t, http.StatusInternalServerError, "internal_error")
}

// Moving many work items is one notice to nobody, and costs no job for each of their readers.
func TestLeftoversNotifyNobody(t *testing.T) {
	t.Parallel()
	tm := startInbox(t)
	jon := tm.id(t, "jon@company.com")
	cycle := tm.rafi.createCycle("Sprint 1", 0, 6)
	for n := range 5 {
		tm.rafi.createItem("WEB", fmt.Sprintf("Item%d", n), object{"cycle_id": cycle["id"], "assignee_id": jon})
	}
	tm.settle(t)
	tm.exec(t, "DELETE FROM notifications")
	jobs := tm.count(t, "SELECT count(*) FROM river_job WHERE kind = 'event.consume'")
	tm.complete(t, cycle)
	tm.settle(t)
	tm.jon.wantTold("", "")
	if n := tm.count(t, "SELECT count(*) FROM river_job WHERE kind = 'event.consume'"); n != jobs {
		t.Errorf("%d jobs for it", n-jobs)
	}
}

// E06-REQ-11
func TestCycleReminders(t *testing.T) {
	t.Parallel()
	mailer := &fakeMailer{}
	tm := startEmails(t, mailer)
	jon, priya, ben, maya := tm.id(t, "jon@company.com"), tm.id(t, "priya@company.com"), tm.id(t, "ben@agency.co"), tm.id(t, "maya@company.com")
	noon, today := clockAt(t, 12)
	early, _ := clockAt(t, 5)
	day := func(n int) string { return today.AddDate(0, 0, n).Format(time.DateOnly) }
	for _, c := range []*client{tm.jon, tm.maya, tm.ben} {
		c.changeMe(object{"timezone": noon}).want(t, http.StatusOK, "")
	}
	tm.priya.changeMe(object{"timezone": early}).want(t, http.StatusOK, "")
	tm.rafi.put(webProject+"/members/"+ben, nil).want(t, http.StatusNoContent, "")
	plan := func(name string, starts, ends int) map[string]any {
		return tm.rafi.post(cycles, object{"name": name, "starts_on": day(starts), "ends_on": day(ends)}).want(t, http.StatusCreated, "").body
	}
	cycle, later := plan("Sprint 1", -5, 1), plan("Sprint 2", 2, 9)
	done := tm.rafi.status(webProject, "Completed")["id"]
	add := func(cycle map[string]any, fields object) map[string]any {
		fields["cycle_id"] = cycle["id"]
		return tm.rafi.createItem("WEB", "Work", fields)
	}
	left := []map[string]any{add(cycle, object{"assignee_id": jon}), add(cycle, object{"assignee_id": jon})}
	add(cycle, object{"assignee_id": priya})
	add(cycle, object{"assignee_id": maya, "status_id": done})
	tm.rafi.archive(add(cycle, object{"assignee_id": maya})["id"].(string))
	add(cycle, object{})
	add(cycle, object{"assignee_id": ben})
	add(later, object{"assignee_id": maya})
	tm.rafi.delete(webProject+"/members/"+ben).want(t, http.StatusNoContent, "")
	tm.exec(t, "UPDATE work_items SET assignee_id = $1 WHERE assignee_id IS NULL AND archived_at IS NULL AND title = 'Work' AND number = 7", ben) // as if it had stayed theirs
	tm.settle(t)
	tm.exec(t, "DELETE FROM notifications")

	// The job runs at the same time in two processes, and again a quarter of an hour later.
	tm.remind(t)
	tm.remind(t)
	tm.jon.wantTold("", "cycle Sprint 1 *")
	reminded := tm.jon.notifications("")[0]
	if about := reminded["cycle"].(map[string]any); reminded["due_date"] != day(1) || reminded["actor"] != nil || reminded["work_item"] != nil ||
		about["id"] != cycle["id"] || about["state"] != "open" || about["project"] != "WEB" || about["open_count"] != 2.0 {
		t.Errorf("reminded of %v", reminded)
	}
	tm.jon.wantCounts(1, 0, 0, 1)
	reminders := func(want int) {
		t.Helper()
		tm.remind(t)
		if n := tm.count(t, "SELECT count(*) FROM notifications WHERE reason = 'cycle'"); n != want {
			t.Errorf("%d reminders, want %d", n, want)
		}
	}
	reminders(1)
	// It is not nine o'clock yet where Priya is.
	tm.priya.changeMe(object{"timezone": noon}).want(t, http.StatusOK, "")
	reminders(2)
	tm.priya.wantTold("", "cycle Sprint 1 *")

	tm.deliver(t)
	sent := mailer.take()
	if len(sent) != 2 {
		t.Fatalf("sent %d emails, want 2", len(sent))
	}
	for _, m := range sent {
		if m.To == "jon@company.com" && (!strings.Contains(m.Text, "Cycle ends tomorrow\nSprint 1\nYou have 2 open work items in it\n") || !strings.Contains(m.Text, "Stop emails about cycle reminders: ") ||
			!strings.Contains(m.Unsubscribe, "/unsubscribe/cycle.")) {
			t.Errorf("sent\n%s\nto stop: %s", m.Text, m.Unsubscribe)
		}
	}
	// It can be put off and finished like any other.
	tm.jon.change(reminded, object{"read": true, "done": true}).want(t, http.StatusNoContent, "")
	tm.jon.wantTold("", "")

	// Whoever only wants an email gets a link to the cycles. One that is out of date is not sent.
	again := func(who *client) {
		t.Helper()
		tm.exec(t, "DELETE FROM notifications")
		who.choose(object{"kinds": []object{{"kind": "cycle", "in_app": false, "email": true}}})
		tm.remind(t)
	}
	again(tm.jon)
	tm.jon.wantTold("", "")
	tm.deliver(t)
	if sent := mailer.take(); !strings.Contains(fmt.Sprint(sent), "/acme/projects/WEB/cycles\n") {
		t.Errorf("sent %+v", sent)
	}
	again(tm.jon)
	tm.priya.post(inbox+"/read", object{"until": time.Now().Add(time.Minute)}).want(t, http.StatusNoContent, "")
	for _, item := range left {
		tm.jon.set(item, "status_id", done)
	}
	tm.deliver(t)
	mailer.none(t)

	// What became of the cycle shows in the inbox.
	state := func(want string) {
		t.Helper()
		if got := tm.priya.notifications("")[0]["cycle"].(map[string]any); fmt.Sprintf("%v %v %v", got["name"], got["state"], got["open_count"]) != want {
			t.Errorf("it is about %v, want %s", got, want)
		}
	}
	state("Sprint 1 open 1")
	tm.complete(t, cycle)
	state("Sprint 1 completed 0")
	reminders(2) // of a completed one, nobody is reminded
	tm.exec(t, "UPDATE cycles SET ends_on = $1, starts_on = $1 WHERE id = $2", day(1), later["id"])
	tm.remind(t)
	tm.maya.wantTold("", "cycle Sprint 2 *")
	tm.rafi.delete(cyclePath(later)).want(t, http.StatusNoContent, "")
	if got := tm.maya.notifications("")[0]["cycle"].(map[string]any); got["state"] != "deleted" || got["name"] != "Sprint 2" {
		t.Errorf("it is about %v", got)
	}

	// Another last day is another reminder.
	tm.exec(t, "UPDATE cycles SET starts_on = starts_on - 20, ends_on = ends_on - 20 WHERE id = $1", cycle["id"])
	third := plan("Sprint 3", 1, 1)
	add(third, object{"assignee_id": maya})
	tm.exec(t, "DELETE FROM notifications")
	reminders(1)
	tm.rafi.patch(cyclePath(third), object{"version": 1, "ends_on": day(5)}).want(t, http.StatusOK, "")
	tm.exec(t, "UPDATE cycles SET starts_on = starts_on - 4, ends_on = ends_on - 4 WHERE id = $1", third["id"]) // the days pass
	tm.exec(t, "UPDATE notifications SET event_id = uuidv7(), due_date = due_date - 4")
	reminders(2)
	reminders(2)

	// The job of Rafi, who has no timezone: the one of the workspace counts.
	add(third, object{"assignee_id": tm.id(t, "rafi@company.com")})
	tm.exec(t, "UPDATE workspaces SET timezone = $1", early)
	reminders(2)
	tm.exec(t, "UPDATE workspaces SET timezone = $1", noon)
	reminders(3)
	if n := tm.count(t, "SELECT count(*) FROM notifications WHERE user_id = $1", ben); n != 0 {
		t.Errorf("%d reminders for someone without access", n)
	}
}

// E06-REQ-12
func TestExportCycles(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	body := cycleBody("Sprint 1", 0, 6)
	body["description"], body["lead_id"] = "=Ship it", tm.id(t, "maya@company.com")
	first := tm.rafi.post(cycles, body).want(t, http.StatusCreated, "").body
	next := tm.rafi.createCycle("Sprint 2", 7, 13)
	tm.rafi.createItem("WEB", "Done", object{"cycle_id": first["id"], "status_id": tm.rafi.status(webProject, "Completed")["id"]})
	open := tm.rafi.createItem("WEB", "Open", object{"cycle_id": first["id"]})
	tm.rafi.createItem("WEB", "Backlog")
	tm.jon.finish(first, into(next)).want(t, http.StatusOK, "")
	// Half past one in the morning of the next day where the workspace is.
	tm.exec(t, "UPDATE workspaces SET timezone = 'Asia/Jakarta'")
	tm.exec(t, "UPDATE cycles SET completed_at = '2026-03-09T18:30:00Z' WHERE id = $1", first["id"])

	cell := func(content string) string {
		t.Helper()
		var got []string
		for _, row := range readCSV(t, content, ',')[1:] {
			got = append(got, row[1]+": "+row[8])
		}
		return strings.Join(got, ", ")
	}
	const want = "Done: Sprint 1, Open: Sprint 2, Backlog: "
	wantText(t, "CSV of the project", cell(tm.jon.get(webProject+"/export").want(t, http.StatusOK, "").raw), want)

	files := unzip(t, tm.rafi.get(filePath(tm.export(t, "completed"))).want(t, http.StatusOK, "").raw)
	wantText(t, "CSV of the workspace", cell(files["csv/WEB/work-items.csv"]), want)
	wantText(t, "cycles", fmt.Sprintf("%q", readCSV(t, files["csv/WEB/cycles.csv"], ',')[1:]), fmt.Sprintf("%q", [][]string{
		{"Sprint 1", dayFrom(0), dayFrom(6), "Maya", "2026-03-10", "Jon", "'=Ship it"}, {"Sprint 2", dayFrom(7), dayFrom(13), "", "", "", ""},
	}))
	rows := map[any]map[string]any{}
	for _, row := range rowsOf(t, files, "cycles") {
		rows[row["id"]] = row
	}
	result, _ := rows[first["id"]]["result"].(map[string]any)
	if rows[first["id"]]["completed_by"] != tm.id(t, "jon@company.com") || result["format"] != 1.0 || result["left"] != 1.0 || rows[next["id"]]["result"] != nil {
		t.Errorf("exported %v", rows)
	}
	for _, row := range rowsOf(t, files, "work_items") {
		if row["id"] == open["id"] && row["cycle_id"] != next["id"] {
			t.Errorf("exported %v", row)
		}
	}
}

// E06-REQ-12
func TestImportCycles(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	tm.rafi.createProject("OPS")
	first, old := tm.rafi.createCycle("Sprint 14", 0, 6), tm.rafi.createCycle("Sprint 13", -9, -1)
	tm.rafi.createCycle("Sprint 14", 20, 26) // the first one with the name counts
	tm.rafi.post(projects+"/OPS/cycles", cycleBody("Elsewhere", 0, 6)).want(t, http.StatusCreated, "")
	tm.complete(t, old)
	d := tm.rafi.draft("Title,Sprint,Due date\na,sprint  14,\nb,Sprint 99,\nc,,\nd,sprint 99,\ne,Sprint 13,\nf,Elsewhere,\ng,Sprint 98,soon\n")
	if d.fields() != "title,cycle,due_date" || d.missing() != "" {
		t.Fatalf("suggested %s, missing %q", d.fields(), d.missing())
	}
	seen := d.preview()
	unknown := func(preview map[string]any) string {
		var got []string
		for _, name := range list(preview["unknown_cycles"]) {
			got = append(got, fmt.Sprintf("%v %v", name["name"], name["rows"]))
		}
		return fmt.Sprintf("%v of %v rows, %v unknown: %s", seen["create_count"], preview["row_count"], preview["unknown_cycle_count"], strings.Join(got, ", "))
	}
	wantText(t, "preview", unknown(seen), "6 of 7 rows, 3 unknown: Sprint 99 2, Sprint 13 1, Elsewhere 1")
	if items := list(seen["items"]); items[0]["cycle"] != "Sprint 14" || items[1]["cycle"] != nil {
		t.Errorf("the preview has %v", items)
	}
	// Someone plans it after the preview.
	tm.maya.createCycle("Sprint 99", 7, 13)
	tm.rafi.post(d.path+"/start", object{"version": seen["version"], "basis": seen["basis"]}).want(t, http.StatusConflict, "import_project_changed")
	wantText(t, "preview", unknown(d.preview()), "6 of 7 rows, 2 unknown: Sprint 13 1, Elsewhere 1")

	// The cycle is completed after the start: the row is still imported.
	d.start()
	tm.complete(t, first)
	tm.work(t, nil, "integration.import_batch")
	if done := d.wait("completed"); done["created_count"] != 6.0 || done["left_out_count"] != 1.0 {
		t.Errorf("done %v", done)
	}
	wantText(t, "cycles of the work items", tm.text(t, "SELECT string_agg(w.title || ' ' || COALESCE(c.name, '-'), ', ' ORDER BY w.rank) FROM work_items w LEFT JOIN cycles c ON c.id = w.cycle_id"),
		"a -, b Sprint 99, c -, d Sprint 99, e -, f -")
	wantText(t, "burndown", tm.rafi.burndown(tm.rafi.get(cycles + "?search=99").items(t)[0]), "items 2:")
}
