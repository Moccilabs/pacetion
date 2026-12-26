package main

import (
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

const (
	home     = acme + "/home"
	yourWork = acme + "/your-work"
)

var periods = []string{"last_7_days", "last_30_days", "last_90_days", "all_time"}

// home returns the numbers of the home page.
func (c *client) home(query string) map[string]any {
	c.t.Helper()
	return c.get(home+"?"+query).want(c.t, http.StatusOK, "").body
}

// number returns one of the numbers as the page shows it, such as "created count".
func number(home map[string]any, path string) int {
	card, field, _ := strings.Cut(path, " ")
	return int(home[card].(map[string]any)[field].(float64))
}

// workload returns the parts as "open 2 due 2026-12-28 from Maya, in_progress 0, done 1 from Jon".
func workload(home map[string]any) string {
	var parts []string
	for _, part := range list(home["workload"].(map[string]any)["parts"]) {
		text := fmt.Sprintf("%s %v", part["category"], part["count"])
		if due, ok := part["next_due"]; ok {
			text += fmt.Sprintf(" due %s", due)
		}
		if creators := firstNames(list(part["creators"])); creators != "" {
			text += " from " + creators
		}
		parts = append(parts, text)
	}
	return strings.Join(parts, ", ")
}

func firstNames(people []map[string]any) string {
	names := make([]string, len(people))
	for n, person := range people {
		names[n], _, _ = strings.Cut(person["name"].(string), " ")
	}
	return strings.Join(names, " and ")
}

// yourWork returns the titles of a list, page by page.
func (c *client) yourWork(query string) (titles []string) {
	c.t.Helper()
	for cursor := ""; ; {
		page := c.get(yourWork+"?limit=2&"+query+"&cursor="+cursor).want(c.t, http.StatusOK, "")
		for _, item := range page.items(c.t) {
			titles = append(titles, item["title"].(string))
		}
		next, more := page.body["next_cursor"].(string)
		if !more {
			return titles
		}
		cursor = next
	}
}

// dues returns the groups of a list as "overdue 1, today 2", and checks that each has as many work
// items as it says.
func (c *client) dues(query string) string {
	c.t.Helper()
	body := c.get(yourWork+"/groups?"+query).want(c.t, http.StatusOK, "").body
	var got []string
	total := 0
	for _, group := range list(body["groups"]) {
		count := int(group["count"].(float64))
		total += count
		got = append(got, fmt.Sprintf("%s %d", group["due"], count))
		if listed := len(c.yourWork(query + "&due=" + group["due"].(string))); listed != count {
			c.t.Errorf("the group %s of %s says %d, and its list has %d", group["due"], query, count, listed)
		}
	}
	if body["total"] != float64(total) {
		c.t.Errorf("the total of %s is %v, want %d", query, body["total"], total)
	}
	return strings.Join(got, ", ")
}

// wantHomeLists compares every number of the home page with the list that it opens.
func (c *client) wantHomeLists(who string) {
	c.t.Helper()
	for _, within := range periods {
		numbers := c.home("within=" + within)
		for path, query := range map[string]string{
			"created count": "list=created&within=" + within, "created this_week": "list=created&within=this_week",
			"assigned count": "list=assigned&within=" + within, "assigned due_today": "list=assigned&due=today&within=" + within,
			"subscribed count": "list=subscribed&within=" + within, "subscribed today": "list=subscribed&within=today",
			"workload open": "list=assigned&completed=false",
		} {
			if got, listed := number(numbers, path), c.yourWork(query); got != len(listed) {
				c.t.Errorf("%s: %s in %s says %d, and the list has %v", who, path, within, got, listed)
			}
			c.dues(query)
		}
		for _, part := range list(numbers["workload"].(map[string]any)["parts"]) {
			if listed := c.yourWork("category=" + part["category"].(string)); float64(len(listed)) != part["count"] {
				c.t.Errorf("%s: %s says %v, and the list has %v", who, part["category"], part["count"], listed)
			}
		}
	}
}

func (tm team) startedAgo(t *testing.T, title string, days int) {
	t.Helper()
	tm.exec(t, "UPDATE work_items SET created_at = created_at - make_interval(days => $2), assigned_at = assigned_at - make_interval(days => $2) WHERE title = $1", title, days)
	tm.exec(t, "UPDATE subscriptions SET created_at = created_at - make_interval(days => $2) WHERE work_item_id = (SELECT id FROM work_items WHERE title = $1)", title, days)
}

// E07-REQ-01, E07-REQ-02, E07-REQ-03, E07-REQ-07: everyone gets numbers about what they see, and each
// number is that of the list behind it.
func TestHomeNumbersAreThoseOfTheirLists(t *testing.T) {
	t.Parallel()
	tm := startInbox(t)
	jon, ben := tm.id(t, "jon@company.com"), tm.id(t, "ben@agency.co")
	tm.rafi.createProject("OPS")
	tm.rafi.createProject("SEC", object{"visibility": "private"})
	tm.rafi.put(webProject+"/members/"+ben, nil).want(t, http.StatusNoContent, "")
	tm.rafi.put(projects+"/SEC/members/"+jon, nil).want(t, http.StatusNoContent, "")

	today := tm.maya.createItem("WEB", "Due today", object{"assignee_id": jon, "due_date": dayFrom(0)})
	tm.maya.createItem("WEB", "Late", object{"assignee_id": jon, "due_date": dayFrom(-3)})
	tm.jon.createItem("OPS", "Old", object{"assignee_id": jon})
	tm.maya.createItem("OPS", "Older", object{"assignee_id": jon, "due_date": dayFrom(40)})
	done := tm.jon.createItem("WEB", "Done", object{"assignee_id": jon, "due_date": dayFrom(0)})
	secret := tm.jon.createItem("SEC", "Secret", object{"assignee_id": jon, "due_date": dayFrom(0)})
	tm.jon.createItem("WEB", "For Ben", object{"assignee_id": ben, "due_date": dayFrom(0)})
	gone := tm.jon.createItem("WEB", "Archived", object{"assignee_id": jon})
	tm.rafi.archive(gone["id"].(string))
	tm.jon.setStatus(done, "Completed")
	tm.jon.setStatus(today, "Working on")
	tm.settle(t)
	tm.startedAgo(t, "Old", 20)
	tm.startedAgo(t, "Older", 60)

	for who, c := range map[string]*client{"Jon": tm.jon, "Maya": tm.maya, "Ben": tm.ben, "Priya": tm.priya} {
		c.wantHomeLists(who)
	}
	// Jon has five work items, two of them for longer than a week and one of them completed.
	for query, want := range map[string][5]int{
		"within=last_7_days": {3, 4, 2, 5, 4}, "within=last_30_days": {4, 5, 2, 6, 4}, "within=last_90_days": {4, 6, 2, 7, 4}, "within=all_time": {4, 6, 2, 7, 4},
	} {
		h := tm.jon.home(query)
		if got := [5]int{number(h, "created count"), number(h, "assigned count"), number(h, "assigned due_today"), number(h, "subscribed count"), int(h["workload"].(map[string]any)["open"].(float64)) - 1}; got != want {
			t.Errorf("%s: Jon has %v, want %v", query, got, want)
		}
	}
	if got, want := workload(tm.jon.home("")), "open 4 due "+dayFrom(-3)+" from Maya and Jon, in_progress 1 due "+dayFrom(0)+" from Maya, done 1 from Jon"; got != want {
		if got != strings.Replace(want, "Maya and Jon", "Jon and Maya", 1) {
			t.Errorf("the workload of Jon is %q, want %q", got, want)
		}
	}
	// Ben, a guest, sees one of the three projects.
	h := tm.ben.home("")
	if number(h, "assigned count") != 1 || number(h, "assigned due_today") != 1 || number(h, "created count") != 0 || h["empty"] != false {
		t.Errorf("Ben has %v", h)
	}
	if got := tm.ben.yourWork("list=assigned"); !slices.Equal(got, []string{"For Ben"}) {
		t.Errorf("the list of Ben has %v", got)
	}

	// Without access to a project, nothing of it counts any more, though the work items stay.
	tm.exec(t, "DELETE FROM project_members WHERE user_id::text = $1", jon)
	if got := tm.jon.yourWork("list=created"); slices.Contains(got, "Secret") {
		t.Errorf("Jon still sees %v of a private project", got)
	}
	tm.jon.wantHomeLists("Jon without SEC")
	tm.jon.get(workItems+"/"+secret["id"].(string)).want(t, http.StatusNotFound, "not_found")
	tm.rafi.post(projects+"/OPS/archive", nil).want(t, http.StatusNoContent, "")
	if got := tm.jon.yourWork("list=assigned"); slices.Contains(got, "Old") {
		t.Errorf("Jon still sees %v of an archived project", got)
	}
	tm.jon.wantHomeLists("Jon without OPS")
}

// E07-REQ-01: an assignment counts from the day on which it happened.
func TestAssignedSince(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	jon, maya := tm.id(t, "jon@company.com"), tm.id(t, "maya@company.com")
	one := tm.maya.createItem("WEB", "One", object{"assignee_id": jon})
	two := tm.maya.createItem("WEB", "Two")
	assigned := func(c *client) int { return number(c.home("within=last_7_days"), "assigned count") }
	tm.startedAgo(t, "One", 30)
	tm.startedAgo(t, "Two", 30)
	tm.jon.set(one, "title", "Still one")
	tm.jon.set(one, "assignee_id", jon)
	if got := assigned(tm.jon); got != 0 {
		t.Errorf("another title makes it a new assignment: %d", got)
	}
	tm.jon.set(two, "assignee_id", jon)
	if got := assigned(tm.jon); got != 1 {
		t.Errorf("Jon got %d work items this week, want 1", got)
	}
	tm.jon.set(one, "assignee_id", maya)
	if got := assigned(tm.maya); got != 1 {
		t.Errorf("Maya got %d work items this week, want 1", got)
	}
	tm.jon.set(one, "assignee_id", nil)
	if n := tm.count(t, "SELECT count(*) FROM work_items WHERE (assignee_id IS NULL) <> (assigned_at IS NULL)"); n != 0 {
		t.Errorf("%d work items have a time without an assignee, or none with one", n)
	}

	// The migration finds the same times in the history.
	tm.jon.set(one, "assignee_id", jon)
	three := tm.maya.createItem("WEB", "Three", object{"assignee_id": jon})
	tm.maya.set(three, "title", "Still three")
	tm.exec(t, "CREATE TABLE before AS SELECT id, assigned_at FROM work_items")
	tm.exec(t, "UPDATE work_items SET assigned_at = NULL")
	migration, err := os.ReadFile("../../migrations/00020_your_work.sql")
	if err != nil {
		t.Fatal(err)
	}
	_, statement, _ := strings.Cut(string(migration), "UPDATE work_items")
	statement, _, _ = strings.Cut(statement, ";")
	tm.exec(t, "UPDATE work_items"+statement)
	if n := tm.count(t, "SELECT count(*) FROM work_items w JOIN before b USING (id) WHERE w.assigned_at IS DISTINCT FROM b.assigned_at"); n != 0 {
		t.Errorf("the migration gives %d work items another time", n)
	}
	tm.exec(t, "DROP TABLE before")
}

// E07-REQ-04: the groups follow the days of the reader and the week of the workspace.
func TestYourWorkGroups(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	tm.rafi.createProject("OPS")
	jon := tm.id(t, "jon@company.com")
	// Of the days on which a week can start, the one that leaves most of this week: at least two days.
	now := time.Now().UTC()
	startsOn, left := "", 0
	for days := 1; days <= 7; days++ {
		if name := strings.ToLower(now.AddDate(0, 0, days).Weekday().String()); slices.Contains([]string{"monday", "sunday", "saturday"}, name) {
			startsOn, left = name, days-1
		}
	}
	tm.rafi.save(1, object{"week_start": startsOn}).want(t, http.StatusOK, "")
	tm.jon.createItem("WEB", "Late", object{"assignee_id": jon, "due_date": dayFrom(-1)})
	tm.jon.createItem("OPS", "Very late", object{"assignee_id": jon, "due_date": dayFrom(-9)})
	tm.jon.createItem("WEB", "Today", object{"assignee_id": jon, "due_date": dayFrom(0)})
	tm.jon.createItem("OPS", "Today and urgent", object{"assignee_id": jon, "due_date": dayFrom(0), "priority": "urgent"})
	tm.jon.createItem("WEB", "Last day of the week", object{"assignee_id": jon, "due_date": dayFrom(left)})
	tm.jon.createItem("WEB", "Next week", object{"assignee_id": jon, "due_date": dayFrom(left + 1)})
	tm.jon.createItem("WEB", "Some day", object{"assignee_id": jon})
	tm.jon.createItem("WEB", "Some day and urgent", object{"assignee_id": jon, "priority": "urgent"})
	tm.jon.setStatus(tm.jon.createItem("WEB", "First done", object{"assignee_id": jon, "due_date": dayFrom(-1)}), "Completed")
	tm.jon.setStatus(tm.jon.createItem("WEB", "Then done", object{"assignee_id": jon}), "Completed")

	wantGroups, wantTitles := "overdue 2, today 2, this_week 1, later 1, none 2, completed 2", "Very late, Late, Today and urgent, Today, Last day of the week, Next week, Some day and urgent, Some day, Then done, First done"
	if got := tm.jon.dues(""); got != wantGroups {
		t.Errorf("the groups are %q, want %q", got, wantGroups)
	}
	if got := strings.Join(tm.jon.yourWork(""), ", "); got != wantTitles {
		t.Errorf("the list is %q, want %q", got, wantTitles)
	}
	if got := tm.jon.dues("completed=false"); strings.Contains(got, "completed") {
		t.Errorf("without completed ones there is %q", got)
	}
	// Somewhere it is another day than in UTC at any time, and there the same dates are in other groups.
	zone, ahead := "Pacific/Kiritimati", now.Hour() >= 10
	if !ahead {
		zone = "Pacific/Niue" // 11 hours behind
	}
	elsewhere := tm.jon.dues("list=assigned&timezone=" + zone)
	switch {
	case ahead && !strings.HasPrefix(elsewhere, "overdue 4"):
		t.Errorf("where it is tomorrow, the groups are %q", elsewhere)
	case !ahead && !strings.HasPrefix(elsewhere, "overdue 1, today 1"):
		t.Errorf("where it is yesterday, the groups are %q", elsewhere)
	}
	// The timezone in the profile wins over that of the browser.
	tm.jon.changeMe(object{"timezone": "UTC"}).want(t, http.StatusOK, "")
	if got := tm.jon.dues("timezone=" + zone); got != wantGroups {
		t.Errorf("with a timezone in the profile, the groups are %q", got)
	}

	item := tm.jon.get(yourWork+"?limit=1").want(t, http.StatusOK, "").items(t)[0]
	if item["project"].(map[string]any)["identifier"] != "OPS" || item["status"].(map[string]any)["category"] != "open" || item["code"] != "OPS-1" || item["due"] != "overdue" || item["can_archive"] != true {
		t.Errorf("a work item in the list is %v", item)
	}
	tm.jon.get(yourWork+"?cursor=nonsense").want(t, http.StatusBadRequest, "invalid_cursor")
	tm.jon.get(yourWork+"?within=yesterday").want(t, http.StatusUnprocessableEntity, "validation_failed")
	tm.instance.client(t).get(yourWork).want(t, http.StatusUnauthorized, "unauthenticated")
}

// E07-REQ-04: the list Subscribed has the work items whose page says that the reader follows them.
func TestSubscribedAgreesWithTheWorkItems(t *testing.T) {
	t.Parallel()
	tm := startInbox(t)
	jon := tm.id(t, "jon@company.com")
	var items []map[string]any
	for _, title := range []string{"Created", "Muted", "Unmuted"} {
		items = append(items, tm.jon.createItem("WEB", title))
	}
	for _, title := range []string{"Assigned", "Commented", "Followed", "Nothing to do with it", "Mentioned"} {
		items = append(items, tm.maya.createItem("WEB", title))
	}
	tm.maya.assign(items[3], jon)
	tm.jon.comment(items[4], "Hello").want(t, http.StatusCreated, "")
	tm.jon.comment(items[4], "Again").want(t, http.StatusCreated, "")
	tm.maya.comment(items[7], "Look, "+at(jon)).want(t, http.StatusCreated, "")
	tm.jon.put(itemPath(items[5])+"/subscription", object{"following": true}).want(t, http.StatusOK, "")
	tm.jon.put(itemPath(items[1])+"/subscription", object{"following": false}).want(t, http.StatusOK, "")
	tm.jon.put(itemPath(items[2])+"/subscription", object{"following": false}).want(t, http.StatusOK, "")
	tm.jon.put(itemPath(items[2])+"/subscription", object{"following": true}).want(t, http.StatusOK, "")
	tm.settle(t)
	check := func(when string) {
		t.Helper()
		listed := tm.jon.yourWork("list=subscribed")
		slices.Sort(listed)
		var want []string
		for _, item := range items {
			if tm.jon.get(itemPath(item)+"/subscription").want(t, http.StatusOK, "").body["following"] == true {
				want = append(want, item["title"].(string))
			}
		}
		if slices.Sort(want); !slices.Equal(listed, want) || len(want) < 5 {
			t.Errorf("%s: the list has %v, and Jon follows %v", when, listed, want)
		}
	}
	check("with a row for everything")
	// As after an import, or before the inbox existed.
	tm.exec(t, "DELETE FROM subscriptions WHERE state = 'followed' AND work_item_id::text <> ALL ($1)", []string{items[5]["id"].(string)})
	check("without rows")
	// What Jon did last does not count, but when he began.
	tm.jon.comment(items[0], "Still on it").want(t, http.StatusCreated, "")
	tm.settle(t)
	tm.exec(t, "DELETE FROM subscriptions WHERE state = 'followed' AND work_item_id::text <> ALL ($1)", []string{items[5]["id"].(string)})
	tm.exec(t, "UPDATE work_items SET created_at = created_at - INTERVAL '10 days' WHERE title = 'Created'")
	tm.exec(t, "UPDATE work_item_comments SET created_at = created_at - INTERVAL '10 days' WHERE body = 'Hello'")
	check("without rows, for all time")
	listed := tm.jon.yourWork("list=subscribed&within=last_7_days")
	if slices.Sort(listed); !slices.Equal(listed, []string{"Assigned", "Followed", "Unmuted"}) {
		t.Errorf("since a week ago, Jon follows %v", listed)
	}
}

// E07-REQ-01, E07-REQ-04: somebody follows since the day on which they began, whenever the row about
// it is written.
func TestFollowedSince(t *testing.T) {
	t.Parallel()
	tm := startInbox(t)
	rafi, priya := tm.id(t, "rafi@company.com"), tm.id(t, "priya@company.com")
	item := tm.jon.createItem("WEB", "Old", object{"assignee_id": rafi})
	tm.settle(t)
	tm.startedAgo(t, "Old", 365)
	tm.exec(t, "UPDATE events SET created_at = created_at - INTERVAL '365 days' WHERE subject_id::text = $1", item["id"])
	// As after an import, or before the inbox existed.
	tm.exec(t, "DELETE FROM subscriptions")
	check := func(when string, want map[*client]int) {
		t.Helper()
		for c, n := range want {
			today, all := c.yourWork("list=subscribed&within=today"), c.yourWork("list=subscribed")
			if got := number(c.home("within=all_time"), "subscribed today"); got != n || len(today) != n || len(all) != 1 {
				t.Errorf("%s: %d new today, and the lists have %v and %v, want %d", when, got, today, all, n)
			}
		}
	}
	check("without rows", map[*client]int{tm.jon: 0, tm.rafi: 0})

	tm.maya.comment(item, "Any news?").want(t, http.StatusCreated, "")
	tm.settle(t)
	if n := tm.count(t, "SELECT count(*) FROM subscriptions"); n != 3 {
		t.Fatalf("%d people have a row, want 3", n)
	}
	check("after a comment", map[*client]int{tm.jon: 0, tm.rafi: 0, tm.maya: 1})

	// Whoever had it follows it since they got it, not since they lost it.
	tm.exec(t, "DELETE FROM subscriptions WHERE user_id::text = $1", rafi)
	tm.maya.assign(item, priya)
	tm.settle(t)
	check("for somebody else", map[*client]int{tm.jon: 0, tm.rafi: 0, tm.maya: 1, tm.priya: 1})

	// The migration corrects rows that say when they were written.
	tm.exec(t, "CREATE TABLE before AS SELECT user_id, created_at FROM subscriptions")
	tm.exec(t, "UPDATE subscriptions SET created_at = now()")
	migration, err := os.ReadFile("../../migrations/00020_your_work.sql")
	if err != nil {
		t.Fatal(err)
	}
	_, statement, _ := strings.Cut(string(migration), "UPDATE subscriptions")
	statement, _, _ = strings.Cut(statement, ";")
	tm.exec(t, "UPDATE subscriptions"+statement)
	if n := tm.count(t, "SELECT count(*) FROM subscriptions s JOIN before b USING (user_id) WHERE s.created_at <> b.created_at"); n != 0 {
		t.Errorf("the migration gives %d rows another time", n)
	}
	tm.exec(t, "DROP TABLE before")

	choose := func(following bool) {
		t.Helper()
		tm.jon.put(itemPath(item)+"/subscription", object{"following": following}).want(t, http.StatusOK, "")
	}
	choose(true)
	check("after a choice that changes nothing", map[*client]int{tm.jon: 0})
	choose(false)
	choose(true)
	check("after following again", map[*client]int{tm.jon: 1})
}

// E07-REQ-05
func TestTeamPerformance(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("OPS")
	tm.rafi.createProject("WEB")
	tm.rafi.createProject("SEC", object{"visibility": "private"})
	jon, maya, ben := tm.id(t, "jon@company.com"), tm.id(t, "maya@company.com"), tm.id(t, "ben@agency.co")
	performance := func(c *client, query string) string {
		t.Helper()
		body := c.get(home+"/team?"+query).want(t, http.StatusOK, "").body
		var got []string
		for _, person := range list(body["people"]) {
			completed := person["completed"].(map[string]any)
			got = append(got, fmt.Sprintf("%s %v/%v %v%%", firstNames([]map[string]any{person["person"].(map[string]any)}), completed["count"], person["assigned"], completed["percent"]))
		}
		project, _ := body["project"].(map[string]any)
		return fmt.Sprint(project["identifier"], ": ", strings.Join(got, ", "))
	}
	if got := performance(tm.ben, ""); got != "<nil>: " {
		t.Errorf("a guest without a project sees %q", got)
	}
	for n, title := range []string{"One", "Two", "Three", "Four"} {
		item := tm.maya.createItem("WEB", title, object{"assignee_id": jon})
		if n == 0 || n == 3 {
			tm.jon.setStatus(item, "Completed")
		}
	}
	tm.jon.setStatus(tm.maya.createItem("WEB", "Hers", object{"assignee_id": maya}), "Completed")
	tm.maya.createItem("WEB", "Of nobody")
	tm.startedAgo(t, "Four", 10)
	for query, want := range map[string]string{
		"project=WEB": "WEB: Jon 1/3 33%, Maya 1/1 100%", "project=WEB&within=last_30_days": "WEB: Jon 2/4 50%, Maya 1/1 100%", "project=OPS": "OPS: ",
	} {
		if got := performance(tm.jon, query); got != want {
			t.Errorf("%s: %q, want %q", query, got, want)
		}
	}
	// Without a choice it is the project in which the reader has most to do, or else the oldest.
	if got := performance(tm.jon, ""); !strings.HasPrefix(got, "WEB") {
		t.Errorf("Jon starts with %q", got)
	}
	if got := performance(tm.priya, ""); !strings.HasPrefix(got, "OPS") {
		t.Errorf("Priya starts with %q", got)
	}
	tm.jon.get(home+"/team?project=SEC").want(t, http.StatusNotFound, "not_found")
	tm.jon.get(home+"/team?project=NONE").want(t, http.StatusNotFound, "not_found")
	tm.ben.get(home+"/team?project=WEB").want(t, http.StatusNotFound, "not_found")
	tm.rafi.put(webProject+"/members/"+ben, nil).want(t, http.StatusNoContent, "")
	if got := performance(tm.ben, "project=WEB"); got != "WEB: Jon 1/3 33%, Maya 1/1 100%" {
		t.Errorf("a guest in the project sees %q", got)
	}
}

// latest returns the activity as "Maya comment WEB-1, Jon work_item.updated status WEB-1".
func (c *client) latest(query string) (entries []string) {
	c.t.Helper()
	for cursor := ""; ; {
		page := c.get(home+"/activity?limit=3&"+query+"&cursor="+cursor).want(c.t, http.StatusOK, "")
		for _, entry := range page.items(c.t) {
			line := fmt.Sprintf("%s %s %s", firstNames([]map[string]any{entry["actor"].(map[string]any)}), entry["type"], entry["work_item"].(map[string]any)["code"])
			if changes, ok := entry["changes"]; ok {
				for _, change := range list(changes) {
					line += fmt.Sprintf(" %s", change["field"])
				}
			}
			if other, ok := entry["other"].(map[string]any); ok {
				line += fmt.Sprintf(" with %s", other["code"])
			}
			if entry["completed"] == true {
				line += " done"
			}
			if excerpt, ok := entry["excerpt"]; ok {
				line += fmt.Sprintf(" %q", excerpt)
			}
			entries = append(entries, line)
		}
		next, more := page.body["next_cursor"].(string)
		if !more {
			return entries
		}
		cursor = next
	}
}

// E07-REQ-06, E07-REQ-07
func TestLatestActivity(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	tm.rafi.createProject("SEC", object{"visibility": "private"})
	jon := tm.id(t, "jon@company.com")
	web, secret := tm.maya.createItem("WEB", "Web"), tm.rafi.createItem("SEC", "Secret")
	tm.maya.comment(web, "Please look,\n"+at(jon)).want(t, http.StatusCreated, "")
	tm.rafi.comment(secret, "Nobody else").want(t, http.StatusCreated, "")
	tm.rafi.link(secret, web["id"]).want(t, http.StatusNoContent, "")
	tm.jon.comment(web, "Done").want(t, http.StatusCreated, "")
	tm.jon.setStatus(web, "Completed")
	want := []string{"Jon work_item.updated WEB-1 status done", `Jon comment WEB-1 "Done"`, `Maya comment WEB-1 "Please look, @Jon"`, "Maya work_item.created WEB-1"}
	for who, c := range map[string]*client{"Jon": tm.jon, "Maya": tm.maya} {
		got := c.latest("")
		for n := range got {
			got[n] = strings.ReplaceAll(got[n], c.nameOf(t, "jon@company.com"), "Jon")
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s sees %q, want %q", who, got, want)
		}
	}
	admin := tm.rafi.latest("")
	if len(admin) != 8 || !slices.Contains(admin, "Rafi work_item.linked SEC-1 with WEB-1") || !slices.Contains(admin, "Rafi work_item.linked WEB-1 with SEC-1") {
		t.Errorf("Rafi sees %q", admin)
	}
	if got := tm.jon.latest("show=comments"); len(got) != 2 {
		t.Errorf("the comments are %q", got)
	}
	if got := tm.jon.latest("show=mentions"); len(got) != 1 || !strings.HasPrefix(got[0], "Maya comment WEB-1") {
		t.Errorf("the mentions of Jon are %q", got)
	}
	if got := tm.maya.latest("show=mentions"); len(got) != 0 {
		t.Errorf("the mentions of Maya are %q", got)
	}
	if got := tm.ben.latest(""); len(got) != 0 {
		t.Errorf("a guest without a project sees %q", got)
	}
	// Names are not unique, so an assignment also says who it is.
	tm.jon.assign(web, jon)
	assigned := list(tm.maya.get(home+"/activity?limit=1").want(t, http.StatusOK, "").items(t)[0]["changes"])[0]
	if assigned["field"] != "assignee" || assigned["to_user_id"] != jon {
		t.Errorf("the assignment is %v", assigned)
	}
	// What an import created would hide everything else.
	tm.exec(t, "UPDATE events SET import_id = $1 WHERE type = 'work_item.created' AND subject_id::text = $2", uuid.NewString(), web["id"])
	if got := tm.jon.latest(""); len(got) != 4 {
		t.Errorf("with an import, Jon sees %q", got)
	}
}

func (c *client) nameOf(t *testing.T, email string) string {
	t.Helper()
	return c.member(email)["name"].(string)
}

// E07-REQ-08
func TestHomeCycles(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	jon, maya := tm.id(t, "jon@company.com"), tm.id(t, "maya@company.com")
	active, next := tm.jon.createCycle("Sprint 1", -3, 3), tm.jon.createCycle("Sprint 2", 4, 9)
	var items []map[string]any
	for _, person := range []string{jon, maya, maya} {
		items = append(items, tm.jon.createItem("WEB", "In the sprint", object{"assignee_id": person}))
	}
	later := tm.jon.createItem("WEB", "Next", object{"assignee_id": jon})
	tm.jon.plan(active["id"], items[1:]...).want(t, http.StatusOK, "")
	tm.jon.plan(next["id"], later).want(t, http.StatusOK, "")
	cycles := func(c *client) string {
		var got []string
		for _, cycle := range list(c.home("")["cycles"]) {
			got = append(got, fmt.Sprintf("%s %s %v of %v, %v%%", cycle["project"].(map[string]any)["identifier"], cycle["name"], cycle["completed"].(map[string]any)["count"], cycle["total"], cycle["completed"].(map[string]any)["percent"]))
		}
		return strings.Join(got, ", ")
	}
	if got := cycles(tm.jon); got != "" {
		t.Errorf("Jon has nothing in an active cycle, and sees %q", got)
	}
	tm.jon.plan(active["id"], items[0]).want(t, http.StatusOK, "")
	tm.maya.setStatus(items[1], "Completed")
	for who, c := range map[string]*client{"Jon": tm.jon, "Maya": tm.maya} {
		if got := cycles(c); got != "WEB Sprint 1 1 of 3, 33%" {
			t.Errorf("%s sees %q", who, got)
		}
	}
	if got := cycles(tm.priya); got != "" {
		t.Errorf("Priya has no work items, and sees %q", got)
	}
}

// E07-REQ-01: somebody new.
func TestHomeOfSomebodyNew(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	h := tm.jon.home("")
	if h["empty"] != true || number(h, "created count") != 0 || workload(h) != "open 0, in_progress 0, done 0" || len(list(h["cycles"])) != 0 || h["joined_at"] == nil {
		t.Errorf("the home page of somebody new is %v", h)
	}
	if got := tm.jon.dues(""); got != "" {
		t.Errorf("the groups of somebody new are %q", got)
	}
	tm.rafi.createProject("WEB")
	tm.jon.createItem("WEB", "First")
	tm.startedAgo(t, "First", 200)
	if h = tm.jon.home(""); h["empty"] != false || number(h, "created count") != 0 {
		t.Errorf("with old work, the home page is %v", h)
	}
}
