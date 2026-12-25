package main

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func (c *client) move(item map[string]any, version any, statusID any, place ...any) response {
	c.t.Helper()
	body := object{"version": version, "status_id": statusID}
	for n := 0; n+1 < len(place); n += 2 {
		body[place[n].(string)] = place[n+1]
	}
	return c.post(workItems+"/"+item["id"].(string)+"/move", body)
}

// order returns the titles of the project WEB in the order that people choose.
func (c *client) order() string { c.t.Helper(); return c.titles("sort=manual") }

func (c *client) column(statusID any) string {
	c.t.Helper()
	return c.titles(fmt.Sprintf("sort=manual&group_by=status&group=%s", statusID))
}

// E02-REQ-21
func TestMoveWorkItem(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	project := tm.rafi.createProject("WEB")
	backlog, working := tm.rafi.status(webProject, "Backlog")["id"], tm.rafi.status(webProject, "Working on")["id"]
	a, b, c, d := tm.maya.createItem("WEB", "A"), tm.maya.createItem("WEB", "B"), tm.maya.createItem("WEB", "C"), tm.maya.createItem("WEB", "D")
	check := func(want string) {
		t.Helper()
		if got := tm.jon.order(); got != want {
			t.Fatalf("the order is %s, want %s", got, want)
		}
	}
	check("A B C D")

	// Into a column that is empty.
	r := tm.jon.move(a, 1, working).want(t, http.StatusOK, "")
	if r.body["status_id"] != working || r.body["version"] != 2.0 {
		t.Errorf("moved to %v", r.body)
	}
	check("B C D A")
	tm.jon.move(b, 1, working, "after", a["id"]).want(t, http.StatusOK, "")
	check("C D A B")
	tm.jon.move(b, 2, working, "before", a["id"]).want(t, http.StatusOK, "")
	check("C D B A")
	tm.jon.move(d, 1, backlog, "before", c["id"]).want(t, http.StatusOK, "")
	check("D C B A")
	tm.jon.move(d, 2, working, "after", b["id"]).want(t, http.StatusOK, "")
	check("C B D A")
	if got := tm.jon.column(working); got != "B D A" {
		t.Errorf("the column is %s", got)
	}

	// One command is one event, with the status and the place.
	if n := tm.count(t, "SELECT count(*) FROM events WHERE type = 'work_item.updated' AND subject_id::text = $1", a["id"]); n != 1 {
		t.Errorf("%d events for one move", n)
	}
	if n := tm.count(t, `SELECT count(*) FROM events WHERE type = 'work_item.updated' AND subject_id::text = $1 AND project_id::text = $2 AND subject_version = 2
		AND changes->'status_id'->>'new' = $3 AND changes ? 'rank'`, a["id"], project["id"], working); n != 1 {
		t.Error("the event does not have the status and the place")
	}
	// Where it is already: nothing happens.
	if r := tm.jon.move(d, 3, working, "before", a["id"]).want(t, http.StatusOK, ""); r.body["version"] != 3.0 {
		t.Errorf("a move to the same place made version %v", r.body["version"])
	}

	// Archived work items keep their place in between.
	tm.maya.archive(b["id"].(string))
	tm.jon.move(c, 1, working, "before", d["id"]).want(t, http.StatusOK, "")
	tm.maya.restore(b["id"].(string))
	check("B C D A")
}

// E02-REQ-21, INV-5
func TestRefusedMoves(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	tm.rafi.createProject("OPS")
	backlog, working := tm.rafi.status(webProject, "Backlog")["id"], tm.rafi.status(webProject, "Working on")["id"]
	a, b, c := tm.maya.createItem("WEB", "A"), tm.maya.createItem("WEB", "B"), tm.maya.createItem("WEB", "C")
	other := tm.maya.createItem("OPS", "Elsewhere")

	// Somebody moved the neighbor away, or archived it, or it never was here.
	tm.maya.move(b, 1, working).want(t, http.StatusOK, "")
	r := tm.jon.move(a, 1, backlog, "after", b["id"]).want(t, http.StatusConflict, "place_gone")
	if current := r.body["current"].(map[string]any); current["id"] != a["id"] || current["version"] != 1.0 {
		t.Errorf("current is %v", current)
	}
	tm.maya.archive(c["id"].(string))
	for _, id := range []any{c["id"], other["id"], uuid.NewString()} {
		tm.jon.move(a, 1, backlog, "before", id).want(t, http.StatusConflict, "place_gone")
	}

	// Somebody else moved the same card.
	tm.maya.move(a, 1, working, "after", b["id"]).want(t, http.StatusOK, "")
	r = tm.jon.move(a, 1, backlog).want(t, http.StatusConflict, "version_conflict")
	if current := r.body["current"].(map[string]any); current["status_id"] != working || current["version"] != 2.0 {
		t.Errorf("current is %v", current)
	}
	if got := tm.jon.order(); got != "B A" {
		t.Errorf("the order is %s", got)
	}
	// A change of something else is no conflict.
	tm.maya.patch(workItems+"/"+a["id"].(string), object{"version": 2, "priority": "high"}).want(t, http.StatusOK, "")
	if r := tm.jon.move(a, 2, working, "before", b["id"]).want(t, http.StatusOK, ""); r.body["priority"] != "high" || r.body["version"] != 4.0 {
		t.Errorf("moved to %v", r.body)
	}

	tm.jon.move(a, 4, uuid.NewString()).wantProblem(t, "body.status_id")
	tm.jon.move(a, 4, tm.rafi.status(projects+"/OPS", "Backlog")["id"]).wantProblem(t, "body.status_id")
	tm.jon.move(a, 4, working, "after", a["id"]).wantProblem(t, "body.status_id")
	tm.jon.move(a, 4, working, "after", b["id"], "before", b["id"]).wantProblem(t, "body.before")
	tm.jon.move(c, 1, working).want(t, http.StatusNotFound, "not_found")
	tm.ben.move(a, 4, working).want(t, http.StatusNotFound, "not_found")
	if n := tm.count(t, "SELECT count(*) FROM events WHERE type = 'work_item.updated' AND changes ? 'rank'"); n != 3 {
		t.Errorf("%d events for 3 moves", n)
	}
}

// E02-REQ-21: everyone puts a card at the same place at the same moment.
func TestMovesAtTheSameTime(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	working := tm.rafi.status(webProject, "Working on")["id"]
	first, last := tm.maya.createItem("WEB", "First", object{"status_id": working}), tm.maya.createItem("WEB", "Last", object{"status_id": working})
	people := []*client{tm.rafi, tm.priya, tm.maya, tm.jon}
	var calls []func() response
	for n := range 24 {
		who := people[n%len(people)]
		if n%6 == 5 { // new ones arrive in between
			calls = append(calls, func() response {
				return who.post(projects+"/WEB/work-items", object{"title": "New", "status_id": working})
			})
			continue
		}
		item := tm.maya.createItem("WEB", fmt.Sprintf("Item-%02d", n))
		if n%2 == 0 {
			calls = append(calls, func() response { return who.move(item, 1, working, "after", first["id"]) })
		} else {
			calls = append(calls, func() response { return who.move(item, 1, working, "before", last["id"]) })
		}
	}
	if got := parallel(calls...); got[http.StatusOK] != 20 || got[http.StatusCreated] != 4 {
		t.Fatalf("statuses = %v", got)
	}
	if n := tm.count(t, "SELECT count(*) - count(DISTINCT rank) FROM work_items"); n != 0 {
		t.Errorf("%d work items share their place with another one", n)
	}
	got := strings.Fields(tm.jon.column(working))
	if len(got) != 26 || got[0] != "First" || slices.Index(got, "Last") != 21 {
		t.Errorf("the column is %v", got)
	}
}

// E02-REQ-21
func TestRanksStayShort(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	backlog := tm.rafi.status(webProject, "Backlog")["id"]
	a, b := tm.maya.createItem("WEB", "A"), tm.maya.createItem("WEB", "B")
	c, d := tm.maya.createItem("WEB", "C"), tm.maya.createItem("WEB", "D")
	tm.maya.archive(d["id"].(string))
	// B and C take turns right after A. This halves the same gap over and over.
	moved := []map[string]any{b, c}
	for n := range 1000 {
		item := moved[(n+1)%2]
		item["version"] = tm.maya.move(item, item["version"], backlog, "after", a["id"]).want(t, http.StatusOK, "").body["version"]
	}
	if got := tm.jon.order(); got != "A B C" {
		t.Errorf("the order is %s", got)
	}
	if n := tm.count(t, "SELECT max(length(rank)) FROM work_items"); n > 50 {
		t.Errorf("a rank has %d characters", n)
	}
	// Writing the ranks anew is no change of the others, and moves nothing.
	tm.maya.restore(d["id"].(string))
	if got := tm.jon.order(); got != "A B C D" {
		t.Errorf("the order is %s", got)
	}
	if got := tm.jon.item("WEB-1")["version"]; got != 1.0 {
		t.Errorf("A has version %v, but nobody changed it", got)
	}
	// Equal ranks can only come from outside, and get sorted out too.
	tm.exec(t, "UPDATE work_items SET rank = 'a0'")
	order := strings.Fields(tm.jon.order())
	items := map[string]map[string]any{"A": a, "B": b, "C": c, "D": d}
	first, last := items[order[0]], items[order[3]]
	tm.maya.move(last, tm.jon.item(last["id"].(string))["version"], backlog, "after", first["id"]).want(t, http.StatusOK, "")
	if got := tm.jon.order(); got != strings.Join([]string{order[0], order[3], order[1], order[2]}, " ") {
		t.Errorf("the order is %s after %v", got, order)
	}
}
