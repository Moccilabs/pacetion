package main

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
)

const inbox = acme + "/inbox"

// settle waits until every event so far has reached the inboxes. It needs a worker.
func (tm team) settle(t *testing.T) {
	t.Helper()
	for deadline := time.Now().Add(time.Minute); tm.count(t, "SELECT count(*) FROM river_job WHERE kind IN ('event.dispatch', 'event.consume') AND state <> 'completed'") > 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the events are not handled: %s", tm.text(t, "SELECT string_agg(kind || ' ' || state || ' ' || coalesce(errors::text, ''), ', ') FROM river_job WHERE kind LIKE 'event.%' AND state <> 'completed'"))
		}
	}
}

func (c *client) notifications(query string) []map[string]any {
	c.t.Helper()
	return c.get(inbox+query).want(c.t, http.StatusOK, "").items(c.t)
}

// told returns the inbox as "Maya assignment WEB-1, Jon comment WEB-2 *", the latest first. What is
// unread has a star.
func (c *client) told(query string) string {
	c.t.Helper()
	lines := []string{}
	for _, n := range c.notifications(query) {
		var about any
		if item, ok := n["work_item"].(map[string]any); ok {
			about = item["code"]
		} else {
			about = n["cycle"].(map[string]any)["name"]
		}
		line := fmt.Sprint(n["reason"], " ", about)
		if actor, ok := n["actor"].(map[string]any); ok {
			first, _, _ := strings.Cut(actor["name"].(string), " ")
			line = first + " " + line
		}
		if n["read"] == false {
			line += " *"
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, ", ")
}

func (c *client) wantTold(query, want string) {
	c.t.Helper()
	if got := c.told(query); got != want {
		c.t.Errorf("inbox%s has %q, want %q", query, got, want)
	}
}

// wantCounts checks all, mentions, assigned and unread.
func (c *client) wantCounts(all, mentions, assigned, unread int) map[string]any {
	c.t.Helper()
	got := c.get(inbox+"/counts").want(c.t, http.StatusOK, "").body
	if want := []any{float64(all), float64(mentions), float64(assigned), float64(unread)}; !slices.Equal([]any{got["all"], got["mentions"], got["assigned"], got["unread"]}, want) {
		c.t.Errorf("the counts are %v, want %v", got, want)
	}
	return got
}

func (c *client) change(n map[string]any, body object) response {
	c.t.Helper()
	return c.patch(inbox+"/"+n["id"].(string), body)
}

func (c *client) setStatus(item map[string]any, name string) {
	c.t.Helper()
	now := c.item(item["id"].(string))
	c.patch(itemPath(item), object{"version": now["version"], "status_id": c.status(webProject, name)["id"]}).want(c.t, http.StatusOK, "")
}

func (c *client) assign(item map[string]any, userID any) {
	c.t.Helper()
	now := c.item(item["id"].(string))
	c.patch(itemPath(item), object{"version": now["version"], "assignee_id": userID}).want(c.t, http.StatusOK, "")
}

// startInbox returns a team with the project WEB, and runs background jobs.
func startInbox(t *testing.T) team {
	t.Helper()
	tm, _ := startInboxWithWorker(t)
	return tm
}

// startInboxWithWorker also returns the worker. Only after it has stopped, another one queues
// periodic jobs.
func startInboxWithWorker(t *testing.T) (team, *river.Client[pgx.Tx]) {
	t.Helper()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	return tm, tm.startWorker(t, nil)
}

// repeat handles every event of a type a second time.
func (tm team) repeat(t *testing.T, eventType string) {
	t.Helper()
	tm.exec(t, `UPDATE river_job SET state = 'available', finalized_at = NULL, attempt = 0, scheduled_at = now() - random() * interval '1 minute'
		WHERE kind = 'event.consume' AND (SELECT type FROM events WHERE id::text = args ->> 'event_id') = $1`, eventType)
	tm.settle(t)
}

func at(userID string) string { return "<@" + userID + ">" }

// E04-REQ-01, E04-REQ-02
func TestNotifications(t *testing.T) {
	t.Parallel()
	tm := startInbox(t)
	jon, maya, priya := tm.id(t, "jon@company.com"), tm.id(t, "maya@company.com"), tm.id(t, "priya@company.com")
	item := tm.maya.createItem("WEB", "Empty state", object{"assignee_id": jon, "due_date": "2026-12-28", "priority": "medium"})
	tm.maya.createItem("WEB", "Her own", object{"assignee_id": maya})
	tm.settle(t)
	tm.jon.wantTold("", "Maya assignment WEB-1 *")
	tm.maya.wantTold("", "")
	n := tm.jon.notifications("")[0]
	if about := n["work_item"].(map[string]any); about["title"] != "Empty state" || about["due_date"] != "2026-12-28" || about["priority"] != "medium" || about["state"] != "open" {
		t.Errorf("notified of %v", about)
	}

	// Whoever is mentioned hears of the comment once, and with that reason.
	made := tm.rafi.comment(item, "Hi  "+at(jon)+",\n is it done?").want(t, http.StatusCreated, "").body
	tm.settle(t)
	tm.jon.wantTold("", "Rafi mention WEB-1 *, Maya assignment WEB-1 *")
	tm.maya.wantTold("", "Rafi comment WEB-1 *")
	tm.rafi.wantTold("", "")
	if got := tm.jon.notifications("")[0]["comment"].(map[string]any); got["excerpt"] != "Hi @Jon, is it done?" || got["id"] != made["id"] {
		t.Errorf("notified of the comment %v", got)
	}

	// One more mention later tells only that person, and only once.
	made = tm.rafi.patch(comments+"/"+made["id"].(string), object{"version": 1, "body": at(jon) + at(priya) + " please"}).want(t, http.StatusOK, "").body
	tm.rafi.patch(comments+"/"+made["id"].(string), object{"version": 2, "body": at(jon) + at(priya) + " please!"}).want(t, http.StatusOK, "")
	tm.settle(t)
	tm.priya.wantTold("", "Rafi mention WEB-1 *")
	for _, again := range []string{"", "work_item.created", "comment.created", "comment.updated"} {
		if again != "" {
			tm.repeat(t, again) // as if the job had been handed to another worker
		}
		tm.jon.wantCounts(2, 1, 1, 2)
		tm.maya.wantCounts(1, 0, 0, 1)
		tm.priya.wantCounts(1, 1, 0, 1)
	}

	// One change with two reasons is one notification.
	status := tm.rafi.status(webProject, "Working on")
	tm.maya.patch(itemPath(item), object{"version": 1, "assignee_id": priya, "status_id": status["id"]}).want(t, http.StatusOK, "")
	tm.settle(t)
	tm.priya.wantTold("", "Maya assignment WEB-1 *, Rafi mention WEB-1 *")
	tm.jon.wantTold("", "Maya status WEB-1 *, Rafi mention WEB-1 *, Maya assignment WEB-1 *") // he had it before
	if got := tm.jon.notifications("")[0]["status"].(map[string]any); got["from"] != "Backlog" || got["to"] != "Working on" || got["completed"] != false {
		t.Errorf("notified of the status %v", got)
	}
	// Rafi has commented, so he follows it now.
	tm.rafi.wantTold("", "Maya status WEB-1 *")
	// Other changes are no news.
	tm.jon.patch(itemPath(item), object{"version": 2, "title": "Empty states"}).want(t, http.StatusOK, "")
	tm.jon.assign(item, nil)
	tm.settle(t)
	tm.rafi.wantCounts(1, 0, 0, 1)
	tm.priya.wantCounts(2, 1, 1, 2)
	tm.ben.wantTold("", "")

	tm.repeat(t, "work_item.updated")
	tm.rafi.wantCounts(1, 0, 0, 1)
	tm.priya.wantCounts(2, 1, 1, 2)
	tm.jon.wantCounts(3, 1, 1, 3)
}

// E04-REQ-01
func TestImportsNotifyNobody(t *testing.T) {
	t.Parallel()
	tm := startInbox(t)
	tm.rafi.draft("Title,Assignee\nOne,priya@company.com\nTwo,priya@company.com\n").start().wait("completed")
	tm.settle(t)
	if n := tm.count(t, "SELECT count(*) FROM notifications"); n != 0 {
		t.Errorf("an import made %d notifications", n)
	}
	if n := tm.count(t, "SELECT count(*) FROM river_job j WHERE kind = 'event.consume' AND (SELECT import_id FROM events WHERE id::text = j.args ->> 'event_id') IS NOT NULL"); n != 0 {
		t.Errorf("an import made %d jobs that do nothing", n)
	}
	// Whoever has an imported work item follows it like any other.
	tm.jon.comment(map[string]any{"id": tm.text(t, "SELECT id::text FROM work_items WHERE title = 'One'")}, "Hi").want(t, http.StatusCreated, "")
	tm.settle(t)
	tm.priya.wantTold("", "Jon comment WEB-1 *")
	tm.rafi.wantTold("", "Jon comment WEB-1 *")
}

// E04-REQ-01: several changes of the status in a row are one notification.
func TestStatusChangesInARow(t *testing.T) {
	t.Parallel()
	tm := startInbox(t)
	item := tm.rafi.createItem("WEB", "Task")
	tm.settle(t)
	tm.jon.setStatus(item, "Not started")
	tm.jon.setStatus(item, "Working on")
	tm.settle(t)
	tm.maya.comment(item, "Oh").want(t, http.StatusCreated, "")
	tm.settle(t)
	tm.rafi.wantTold("", "Maya comment WEB-1 *, Jon status WEB-1 *")
	tm.jon.setStatus(item, "Completed")
	tm.settle(t)
	// It is on top again.
	tm.rafi.wantTold("", "Jon status WEB-1 *, Maya comment WEB-1 *")
	n := tm.rafi.notifications("")[0]
	if got := n["status"].(map[string]any); got["from"] != "Backlog" || got["to"] != "Completed" || got["completed"] != true {
		t.Errorf("notified of the status %v", got)
	}
	// Someone else is someone else, and what is read stays as it was.
	tm.priya.setStatus(item, "Backlog")
	tm.settle(t)
	tm.rafi.change(n, object{"read": true}).want(t, http.StatusNoContent, "")
	tm.jon.setStatus(item, "Completed")
	tm.settle(t)
	tm.rafi.wantTold("", "Jon status WEB-1 *, Priya status WEB-1 *, Jon status WEB-1, Maya comment WEB-1 *")
	// After a pause, a change is news again.
	tm.exec(t, "UPDATE events SET id = (overlay(id::text placing '01900000-0000' from 1 for 13))::uuid WHERE id IN (SELECT last_event_id FROM notifications)")
	tm.exec(t, "UPDATE notifications SET event_id = (overlay(event_id::text placing '01900000-0000' from 1 for 13))::uuid, last_event_id = (overlay(last_event_id::text placing '01900000-0000' from 1 for 13))::uuid WHERE reason = 'status'")
	tm.jon.setStatus(item, "Backlog")
	tm.settle(t)
	tm.rafi.wantTold("?limit=2", "Jon status WEB-1 *, Jon status WEB-1 *")

	// The jobs of two events can run in the other order.
	other := tm.rafi.createItem("WEB", "Other")
	tm.settle(t)
	tm.exec(t, "CREATE FUNCTION later() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN NEW.scheduled_at = now() + interval '1 hour'; NEW.state = 'scheduled'; RETURN NEW; END $$")
	tm.exec(t, "CREATE TRIGGER later BEFORE INSERT ON river_job FOR EACH ROW WHEN (NEW.kind = 'event.dispatch') EXECUTE FUNCTION later()")
	tm.maya.setStatus(other, "Not started")
	tm.exec(t, "DROP TRIGGER later ON river_job")
	tm.maya.setStatus(other, "Completed")
	for deadline := time.Now().Add(time.Minute); tm.rafi.told("?limit=1") != "Maya status WEB-2 *"; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the second change does not arrive")
		}
	}
	tm.exec(t, "UPDATE river_job SET scheduled_at = now(), state = 'available' WHERE state = 'scheduled' AND kind = 'event.dispatch'")
	tm.settle(t)
	if got := tm.rafi.notifications("")[0]["status"].(map[string]any); got["from"] != "Backlog" || got["to"] != "Completed" {
		t.Errorf("notified of the status %v", got)
	}
	if n := tm.count(t, "SELECT count(*) FROM notifications WHERE work_item_id::text = $1", other["id"]); n != 1 {
		t.Errorf("%d notifications of two changes in a row, want 1", n)
	}
}

// E04-REQ-04, E04-REQ-05, E04-REQ-06
func TestInbox(t *testing.T) {
	t.Parallel()
	tm := startInbox(t)
	jon := tm.id(t, "jon@company.com")
	tm.jon.wantCounts(0, 0, 0, 0)
	for n := range 3 {
		tm.maya.createItem("WEB", fmt.Sprintf("Task %d", n), object{"assignee_id": jon})
	}
	tm.rafi.comment(tm.rafi.item("WEB-1"), "See "+at(jon)).want(t, http.StatusCreated, "")
	tm.rafi.comment(tm.rafi.item("WEB-2"), "Seen").want(t, http.StatusCreated, "")
	tm.settle(t)
	const c, m, a3, a2, a1 = "Rafi comment WEB-2 *", "Rafi mention WEB-1 *", "Maya assignment WEB-3 *", "Maya assignment WEB-2 *", "Maya assignment WEB-1 *"
	tm.jon.wantTold("", strings.Join([]string{c, m, a3, a2, a1}, ", "))
	tm.jon.wantTold("?tab=mentions", m)
	tm.jon.wantTold("?tab=assigned", strings.Join([]string{a3, a2, a1}, ", "))
	tm.jon.wantCounts(5, 1, 3, 5)

	// Pages of two have everything once.
	var pages []string
	for cursor := ""; ; {
		r := tm.jon.get(inbox + "?limit=2" + cursor)
		pages = append(pages, tm.jon.told("?limit=2"+cursor))
		next, more := r.body["next_cursor"].(string)
		if !more {
			break
		}
		cursor = "&cursor=" + next
	}
	if got := strings.Join(pages, " | "); got != c+", "+m+" | "+a3+", "+a2+" | "+a1 {
		t.Errorf("the pages are %s", got)
	}
	tm.jon.get(inbox+"?cursor=nope").want(t, http.StatusBadRequest, "invalid_cursor")

	all := tm.jon.notifications("")
	tm.jon.change(all[1], object{"read": true}).want(t, http.StatusNoContent, "")
	tm.jon.wantTold("?tab=mentions", "Rafi mention WEB-1")
	tm.jon.wantTold("?tab=unread", strings.Join([]string{c, a3, a2, a1}, ", "))
	tm.jon.wantCounts(5, 1, 3, 4)
	tm.jon.change(all[1], object{"read": false}).want(t, http.StatusNoContent, "")
	tm.jon.wantCounts(5, 1, 3, 5)

	// Done takes it out of every tab, and undoing it brings it back to its place.
	tm.jon.change(all[2], object{"done": true}).want(t, http.StatusNoContent, "")
	tm.jon.wantCounts(4, 1, 2, 4)
	tm.jon.wantTold("?tab=assigned", a2+", "+a1)
	if n := tm.jon.get(inbox+"/"+all[2]["id"].(string)).want(t, http.StatusOK, "").body; n["done"] != true || n["read"] != true {
		t.Errorf("the notification that is done says %v", n)
	}
	tm.jon.change(all[2], object{"done": false, "read": false}).want(t, http.StatusNoContent, "")
	tm.jon.wantTold("", strings.Join([]string{c, m, a3, a2, a1}, ", "))

	// What arrives after the page was loaded stays unread.
	counts := tm.jon.wantCounts(5, 1, 3, 5)
	tm.rafi.comment(tm.rafi.item("WEB-3"), "New").want(t, http.StatusCreated, "")
	tm.settle(t)
	tm.jon.post(inbox+"/read", object{"until": counts["newest_at"]}).want(t, http.StatusNoContent, "")
	tm.jon.wantTold("?tab=unread", "Rafi comment WEB-3 *")
	tm.jon.wantCounts(6, 1, 3, 1)

	// Whoever works meanwhile keeps the others in their inbox as they are.
	tm.maya.wantCounts(3, 0, 0, 3)

	for _, body := range []object{{}, {"done": true, "snoozed_until": time.Now().Add(time.Hour)}, {"snoozed_until": "tomorrow"}} {
		tm.jon.change(all[0], body).want(t, http.StatusUnprocessableEntity, "validation_failed")
	}
}

// E04-REQ-07
func TestSnooze(t *testing.T) {
	t.Parallel()
	tm, worker := startInboxWithWorker(t)
	jon := tm.id(t, "jon@company.com")
	tm.maya.createItem("WEB", "First", object{"assignee_id": jon})
	tm.maya.createItem("WEB", "Second", object{"assignee_id": jon})
	tm.settle(t)
	first := tm.jon.notifications("")[1]
	tm.jon.change(first, object{"snoozed_until": time.Now().Add(-time.Second)}).wantProblem(t, "body.snoozed_until")
	until := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	tm.jon.change(first, object{"read": true}).want(t, http.StatusNoContent, "")
	tm.jon.change(first, object{"snoozed_until": until}).want(t, http.StatusNoContent, "")
	tm.jon.wantTold("", "Maya assignment WEB-2 *")
	tm.jon.wantCounts(1, 0, 1, 1)
	if n := tm.jon.get(inbox+"/"+first["id"].(string)).want(t, http.StatusOK, "").body; n["snoozed_until"] != until.Format(time.RFC3339) {
		t.Errorf("snoozed until %v", n["snoozed_until"])
	}
	// It comes back as unread, whatever happens meanwhile.
	tm.jon.change(first, object{"read": true}).want(t, http.StatusNoContent, "")
	tm.jon.change(first, object{"read": true, "snoozed_until": until}).want(t, http.StatusNoContent, "")
	tm.jon.post(inbox+"/read", object{"until": time.Now().Add(24 * time.Hour)}).want(t, http.StatusNoContent, "")
	if err := worker.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	live := tm.jon.follow()

	// Its time comes. No job has to run for it.
	tm.exec(t, "UPDATE notifications SET snoozed_until = now(), shown_at = now() WHERE snoozed_until IS NOT NULL")
	tm.jon.wantTold("", "Maya assignment WEB-1 *, Maya assignment WEB-2")
	tm.jon.wantCounts(2, 0, 2, 1)
	// The next job tells open pages, also one of a server that has just started.
	tm.exec(t, "DELETE FROM river_job WHERE kind LIKE 'notify.%'")
	tm.work(t, nil, "notify.upkeep")
	wantNext(t, live, "inbox.changed")
	if n := tm.count(t, "SELECT count(*) FROM notifications WHERE snoozed_until IS NOT NULL"); n != 0 {
		t.Error("the notification would wake up again")
	}
}

// E04-REQ-08: a reply is a comment like any other. The page marks it as done or not.
func TestReplyFromTheInbox(t *testing.T) {
	t.Parallel()
	tm := startInbox(t)
	jon, maya := tm.id(t, "jon@company.com"), tm.id(t, "maya@company.com")
	item := tm.rafi.createItem("WEB", "Task")
	tm.maya.comment(item, at(jon)+" can you?").want(t, http.StatusCreated, "")
	tm.settle(t)
	about := tm.jon.notifications("")[0]["work_item"].(map[string]any)
	tm.jon.comment(about, at(maya)+" yes").want(t, http.StatusCreated, "")
	tm.jon.comment(about, at(tm.id(t, "ben@agency.co"))+" too").wantProblem(t, "body.body") // he does not see the project
	tm.settle(t)
	tm.maya.wantTold("", "Jon mention WEB-1 *")
	tm.rafi.wantTold("", "Jon comment WEB-1 *, Maya comment WEB-1 *")
}

// E04-REQ-09, INV-1
func TestInboxShowsOnlyWhatOneMaySee(t *testing.T) {
	t.Parallel()
	tm := startInbox(t)
	ben, jon := tm.id(t, "ben@agency.co"), tm.id(t, "jon@company.com")
	share := func() { tm.rafi.put(webProject+"/members/"+ben, nil).want(t, http.StatusNoContent, "") }
	share()
	item := tm.maya.createItem("WEB", "Secret", object{"assignee_id": ben})
	tm.settle(t)
	n := tm.ben.notifications("")[0]
	tm.ben.wantCounts(1, 0, 1, 1)

	// Nobody else learns of it, whatever their role is.
	for _, c := range []*client{tm.rafi, tm.priya, tm.maya} {
		c.get(inbox+"/"+n["id"].(string)).want(t, http.StatusNotFound, "not_found")
		c.change(n, object{"done": true}).want(t, http.StatusNotFound, "not_found")
	}
	tm.ben.change(map[string]any{"id": uuid.NewString()}, object{"done": true}).want(t, http.StatusNotFound, "not_found")

	tm.rafi.delete(webProject+"/members/"+ben).want(t, http.StatusNoContent, "")
	tm.ben.wantTold("", "")
	tm.ben.wantCounts(0, 0, 0, 0)
	tm.ben.get(inbox+"/"+n["id"].(string)).want(t, http.StatusNotFound, "not_found")
	tm.ben.change(n, object{"read": true}).want(t, http.StatusNotFound, "not_found")
	tm.ben.post(inbox+"/read", object{"until": time.Now().Add(time.Hour)}).want(t, http.StatusNoContent, "")
	// He still follows it, but hears nothing of what happens meanwhile.
	tm.maya.comment(item, "Without him").want(t, http.StatusCreated, "")
	tm.settle(t)
	if n := tm.count(t, "SELECT count(*) FROM notifications WHERE user_id::text = $1", ben); n != 1 {
		t.Errorf("%d notifications for someone who lost access, want 1", n)
	}
	share()
	tm.ben.wantTold("", "Maya assignment WEB-1 *")

	// An archived project takes its notifications along, and brings them back as they were.
	tm.maya.comment(item, "To "+at(jon)).want(t, http.StatusCreated, "")
	tm.settle(t)
	tm.maya.assign(item, tm.id(t, "rafi@company.com"))
	tm.settle(t)
	hidden := tm.rafi.notifications("")[0]
	tm.rafi.post(webProject+"/archive", object{"identifier": "WEB"}).want(t, http.StatusNoContent, "")
	tm.jon.wantTold("", "")
	tm.jon.wantCounts(0, 0, 0, 0)
	// The same for an owner, who may see every project.
	tm.rafi.wantCounts(0, 0, 0, 0)
	tm.rafi.get(inbox+"/"+hidden["id"].(string)).want(t, http.StatusNotFound, "not_found")
	tm.rafi.change(hidden, object{"done": true}).want(t, http.StatusNotFound, "not_found")
	for _, c := range []*client{tm.rafi, tm.jon} {
		c.post(inbox+"/read", object{"until": time.Now().Add(time.Hour)}).want(t, http.StatusNoContent, "")
	}
	tm.rafi.post(webProject+"/restore", nil).want(t, http.StatusOK, "")
	tm.rafi.wantTold("", "Maya assignment WEB-1 *")
	tm.jon.wantTold("", "Maya mention WEB-1 *")

	// Someone who has left gets nothing.
	other := tm.rafi.createProject("API")
	task := tm.maya.createItem("API", "Task", object{"assignee_id": jon})
	tm.settle(t)
	tm.rafi.delete(memberPath(tm.rafi.member("jon@company.com"))).want(t, http.StatusNoContent, "")
	tm.maya.comment(task, "Hm").want(t, http.StatusCreated, "")
	tm.settle(t)
	if n := tm.count(t, "SELECT count(*) FROM notifications WHERE user_id::text = $1 AND project_id::text = $2", jon, other["id"]); n != 1 {
		t.Errorf("%d notifications for someone who left, want 1", n)
	}
}

// E04-REQ-05
func TestNotificationsOfWhatIsGone(t *testing.T) {
	t.Parallel()
	tm, worker := startInboxWithWorker(t)
	jon := tm.id(t, "jon@company.com")
	item := tm.maya.createItem("WEB", "Task", object{"assignee_id": jon})
	comment := tm.maya.comment(item, at(jon)+" look").want(t, http.StatusCreated, "").body
	tm.settle(t)
	tm.maya.delete(comments+"/"+comment["id"].(string)).want(t, http.StatusNoContent, "")
	if n := tm.jon.notifications("")[0]; n["reason"] != "mention" || n["comment"] != nil {
		t.Errorf("the notification of a deleted comment is %v", n)
	}
	state := func(want, code, title string) {
		t.Helper()
		for _, n := range tm.jon.notifications("") {
			if got := n["work_item"].(map[string]any); got["state"] != want || got["code"] != code || got["title"] != title {
				t.Errorf("the work item is %v, want %s", got, want)
			}
		}
		tm.jon.wantCounts(2, 1, 1, 2)
	}
	tm.maya.archive(item["id"].(string))
	state("archived", "WEB-1", "Task")
	tm.exec(t, "UPDATE work_items SET archived_at = now() - interval '91 days'")
	state("deleted", "WEB-1", "")
	tm.settle(t)
	if err := worker.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	tm.exec(t, "DELETE FROM river_job WHERE kind LIKE 'project.cleanup%'")
	tm.work(t, nil, "project.cleanup")
	if n := tm.count(t, "SELECT count(*) FROM work_items"); n != 0 {
		t.Fatal("the work item is still there")
	}
	state("deleted", "WEB-1", "")
	if n := tm.count(t, "SELECT count(*) FROM subscriptions"); n != 0 {
		t.Errorf("%d people follow what is gone", n)
	}
	tm.jon.change(tm.jon.notifications("")[0], object{"done": true}).want(t, http.StatusNoContent, "")
}

// E04-REQ-10
func TestSubscriptions(t *testing.T) {
	t.Parallel()
	tm := startInbox(t)
	jon, priya := tm.id(t, "jon@company.com"), tm.id(t, "priya@company.com")
	item := tm.maya.createItem("WEB", "Task", object{"assignee_id": jon})
	follows := func(c *client, want bool) {
		t.Helper()
		if got := c.get(itemPath(item)+"/subscription").want(t, http.StatusOK, "").body["following"]; got != want {
			t.Errorf("following = %v, want %v", got, want)
		}
	}
	choose := func(c *client, following bool) {
		t.Helper()
		c.put(itemPath(item)+"/subscription", object{"following": following}).want(t, http.StatusOK, "")
		follows(c, following)
	}
	// Also before any job has run.
	follows(tm.maya, true)
	follows(tm.jon, true)
	follows(tm.priya, false)
	tm.settle(t)

	choose(tm.priya, true)
	choose(tm.jon, false)
	tm.rafi.comment(item, "One").want(t, http.StatusCreated, "")
	tm.settle(t)
	follows(tm.rafi, true)
	tm.priya.wantTold("", "Rafi comment WEB-1 *")
	tm.jon.wantTold("", "Maya assignment WEB-1 *")

	// The choice outlives a comment of his own and another assignment.
	tm.jon.comment(item, "Mine").want(t, http.StatusCreated, "")
	tm.rafi.assign(item, priya)
	tm.rafi.assign(item, jon)
	tm.settle(t)
	follows(tm.jon, false)
	tm.jon.wantTold("", "Rafi assignment WEB-1 *, Maya assignment WEB-1 *")
	tm.rafi.comment(item, "Two").want(t, http.StatusCreated, "")
	tm.rafi.setStatus(item, "Completed")
	tm.rafi.comment(item, "Three "+at(jon)).want(t, http.StatusCreated, "")
	tm.settle(t)
	tm.jon.wantTold("", "Rafi mention WEB-1 *, Rafi assignment WEB-1 *, Maya assignment WEB-1 *")
	choose(tm.jon, true)
	tm.rafi.comment(item, "Four").want(t, http.StatusCreated, "")
	tm.settle(t)
	tm.jon.wantTold("?limit=1", "Rafi comment WEB-1 *")

	// INV-1
	tm.ben.get(itemPath(item)+"/subscription").want(t, http.StatusNotFound, "not_found")
	tm.ben.put(itemPath(item)+"/subscription", object{"following": true}).want(t, http.StatusNotFound, "not_found")
	tm.maya.archive(item["id"].(string))
	tm.maya.put(itemPath(item)+"/subscription", object{"following": false}).want(t, http.StatusNotFound, "not_found")
}

// E04-REQ-03, INV-1: only the open pages of one person learn of it.
func TestInboxesAreLive(t *testing.T) {
	t.Parallel()
	tm := startInbox(t)
	jon := tm.id(t, "jon@company.com")
	item := tm.maya.createItem("WEB", "Task")
	tm.settle(t)
	live, others := tm.jon.follow(), tm.rafi.follow()
	start := time.Now()
	tm.maya.comment(item, "Hi "+at(jon)).want(t, http.StatusCreated, "")
	wantNext(t, live, "comment.created")
	m := wantNext(t, live, "inbox.changed")
	if m.body["subject_id"] != jon || m.body["project_id"] != nil || len(m.body) != 3 {
		t.Errorf("the signal is %s", m.raw)
	}
	tm.jon.wantTold("", "Maya mention WEB-1 *")
	if took := time.Since(start); took > inTime {
		t.Errorf("it took %s", took)
	}
	wantNext(t, others, "comment.created")
	// What someone does with it reaches their other pages.
	n := tm.jon.notifications("")[0]
	for _, do := range []func() response{
		func() response { return tm.jon.change(n, object{"read": true}) },
		func() response { return tm.jon.change(n, object{"done": true}) },
		func() response { return tm.jon.change(n, object{"done": false, "read": false}) },
		func() response { return tm.jon.post(inbox+"/read", object{"until": time.Now().Add(time.Minute)}) },
	} {
		do().want(t, http.StatusNoContent, "")
		wantNext(t, live, "inbox.changed")
	}
	tm.jon.put(itemPath(item)+"/subscription", object{"following": false}).want(t, http.StatusOK, "")
	wantNext(t, live, "subscription.changed")
	if got, m := next(others); got != "nothing" {
		t.Errorf("someone else learns of %s %s", got, m.raw)
	}
	if n := tm.count(t, "SELECT count(*) FROM events WHERE type LIKE 'inbox%' OR type LIKE 'subscription%'"); n != 0 {
		t.Errorf("%d events about what is private", n)
	}
}

func TestOldNotificationsAreDeleted(t *testing.T) {
	t.Parallel()
	tm, worker := startInboxWithWorker(t)
	jon := tm.id(t, "jon@company.com")
	for n := range 3 {
		tm.maya.createItem("WEB", fmt.Sprintf("Task %d", n), object{"assignee_id": jon})
	}
	tm.settle(t)
	if err := worker.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	all := tm.jon.notifications("")
	tm.jon.change(all[0], object{"done": true}).want(t, http.StatusNoContent, "")
	tm.jon.change(all[1], object{"read": true}).want(t, http.StatusNoContent, "")
	tm.exec(t, "UPDATE notifications SET shown_at = now() - interval '181 days' WHERE id::text <> $1", all[1]["id"])
	tm.exec(t, "DELETE FROM river_job WHERE kind LIKE 'notify.%'")
	tm.work(t, nil, "notify.upkeep")
	tm.jon.wantTold("", "Maya assignment WEB-2, Maya assignment WEB-1 *")
	if n := tm.count(t, "SELECT count(*) FROM notifications"); n != 2 {
		t.Errorf("%d notifications are left, want 2", n)
	}
}

// E04-REQ-15
func TestUnreadNotifications(t *testing.T) {
	tm := startInbox(t)
	run := func(parts ...string) {
		t.Helper()
		out, _, err := tm.command(t, "unread-notifications")
		if err != nil {
			t.Fatal(err)
		}
		out = strings.Join(strings.Fields(out), " ")
		for _, part := range parts {
			if !strings.Contains(out, part) {
				t.Errorf("unread-notifications says %q, without %q", out, part)
			}
		}
	}
	run("Acme (acme) 0 0 none yet", "Total 0 0 none yet")
	jon, priya := tm.id(t, "jon@company.com"), tm.id(t, "priya@company.com")
	for n := range 5 {
		tm.maya.createItem("WEB", fmt.Sprintf("Task %d", n), object{"assignee_id": jon})
	}
	tm.maya.createItem("WEB", "For someone who leaves", object{"assignee_id": priya})
	tm.settle(t)
	run("Acme (acme) 0 0 none yet") // they are all new
	tm.exec(t, "UPDATE notifications SET created_at = now() - interval '8 days'")
	all := tm.jon.notifications("")
	tm.jon.change(all[0], object{"read": true}).want(t, http.StatusNoContent, "") // too late
	tm.jon.change(all[1], object{"done": true}).want(t, http.StatusNoContent, "")
	tm.jon.change(all[2], object{"read": true}).want(t, http.StatusNoContent, "")
	tm.jon.change(all[2], object{"read": false}).want(t, http.StatusNoContent, "") // counts as read
	tm.exec(t, "UPDATE notifications SET first_read_at = created_at + interval '6 days' WHERE id::text = ANY ($1)", []any{all[1]["id"], all[2]["id"]})
	tm.exec(t, "UPDATE notifications SET created_at = now() - interval '181 days' WHERE id::text = $1", all[4]["id"])
	tm.rafi.delete(memberPath(tm.rafi.member("priya@company.com"))).want(t, http.StatusNoContent, "")
	run("Acme (acme) 2 4 50.0%", "Total 2 4 50.0%")

	// What nobody can open does not count.
	ben := tm.id(t, "ben@agency.co")
	tm.rafi.put(webProject+"/members/"+ben, nil).want(t, http.StatusNoContent, "")
	tm.rafi.createProject("OPS")
	tm.maya.createItem("WEB", "For a guest", object{"assignee_id": ben})
	tm.maya.createItem("OPS", "In another project", object{"assignee_id": jon})
	tm.settle(t)
	tm.exec(t, "UPDATE notifications SET created_at = now() - interval '8 days' WHERE created_at > now() - interval '1 day'")
	run("Acme (acme) 4 6 66.7%")
	tm.rafi.delete(webProject+"/members/"+ben).want(t, http.StatusNoContent, "")
	run("Acme (acme) 3 5 60.0%")
	tm.rafi.post(projects+"/OPS/archive", object{"identifier": "OPS"}).want(t, http.StatusNoContent, "")
	run("Acme (acme) 2 4 50.0%", "are left out")
	tm.exec(t, "UPDATE projects SET visibility = 'private' WHERE identifier = 'WEB'") // Jon is not a member of it
	run("Acme (acme) 0 0 none yet")
}
