package main

import (
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

const views = webProject + "/views"

// viewSettings returns settings with some filters or columns of their own.
func viewSettings(more object) object {
	settings := object{"format": 1, "columns": []string{"status", "priority"}}
	maps.Copy(settings, more)
	return settings
}

// createView saves a view of the project WEB.
func (c *client) createView(name, visibility string, settings object) map[string]any {
	c.t.Helper()
	return c.post(views, object{"name": name, "visibility": visibility, "settings": viewSettings(settings)}).want(c.t, http.StatusCreated, "").body
}

func viewPath(view map[string]any) string { return views + "/" + view["id"].(string) }

// open returns the titles that somebody sees in a view, like a browser does: it reads the view, and
// lists the work items with its settings.
func (c *client) open(view map[string]any) string {
	c.t.Helper()
	return c.titles(listQuery(c.get(viewPath(view)).want(c.t, http.StatusOK, "").body["view"].(map[string]any)))
}

// listQuery writes the settings of a view as parameters of the list.
func listQuery(view map[string]any) string {
	query := url.Values{}
	for name, value := range view["settings"].(map[string]any) {
		switch name {
		case "format", "columns", "group_by":
		default:
			if values, ok := value.([]any); ok {
				var texts []string
				for _, v := range values {
					texts = append(texts, fmt.Sprint(v))
				}
				value = strings.Join(texts, ",")
			}
			query.Set(name, fmt.Sprint(value))
		}
	}
	return query.Encode()
}

// missing returns the filters of a view that find nothing, such as "status".
func (c *client) missing(view map[string]any) string {
	c.t.Helper()
	got := []string{}
	for _, filter := range c.get(viewPath(view)).want(c.t, http.StatusOK, "").body["missing"].([]any) {
		got = append(got, filter.(map[string]any)["filter"].(string))
	}
	return strings.Join(got, " ")
}

// E11-REQ-03
func TestSaveView(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	backlog := tm.rafi.status(webProject, "Backlog")["id"].(string)
	settings := object{
		"format": 1, "status": []any{backlog}, "priority": []any{"high", "urgent"}, "assignee": []any{"me", "none"}, "due": []any{"this_week"}, "completed": false,
		"title": "page", "sort": "title", "order": "desc", "group_by": "status", "columns": []any{"due_date", "status", "labels"},
	}
	created := tm.maya.post(views, object{"name": " My week ", "settings": settings}).want(t, http.StatusCreated, "").body
	maya := tm.id(t, "maya@company.com")
	if created["name"] != "My week" || created["visibility"] != "personal" || created["version"] != 1.0 || created["can_edit"] != true || personID(created, "author") != maya || personID(created, "updated_by") != maya {
		t.Errorf("created %v", created)
	}
	got := tm.maya.get(viewPath(created)).want(t, http.StatusOK, "").body["view"].(map[string]any)
	for name, want := range settings {
		if value := got["settings"].(map[string]any)[name]; fmt.Sprint(value) != fmt.Sprint(want) {
			t.Errorf("%s is %v, want %v", name, value, want)
		}
	}
	if len(got["settings"].(map[string]any)) != len(settings) {
		t.Errorf("settings %v", got["settings"])
	}
	tm.wantEvent(t, "view.created", created["id"])

	// Without them, a view has every work item by due date, also completed ones.
	plain := tm.maya.createView("Plain", "shared", nil)["settings"].(map[string]any)
	if plain["completed"] != true || plain["sort"] != "due_date" || plain["group_by"] != "none" || len(plain) != 5 {
		t.Errorf("settings %v", plain)
	}
	if listed := tm.maya.get(views+"?limit=1").want(t, http.StatusOK, ""); listed.items(t)[0]["name"] != "My week" {
		t.Errorf("the first page has %v", listed.raw)
	} else if next := tm.maya.get(views + "?limit=1&cursor=" + listed.body["next_cursor"].(string)); fields(next.items(t), "name") != "Plain" || next.body["next_cursor"] != nil {
		t.Errorf("the second page has %v", next.raw)
	}

	change := func(more object) object {
		body := object{"name": "Wrong", "visibility": "shared", "settings": viewSettings(nil)}
		maps.Copy(body, more)
		return body
	}
	for location, body := range map[string]object{
		"body.name":                change(object{"name": "  "}),
		"body.visibility":          change(object{"visibility": "everyone"}),
		"body.settings.assignee":   change(object{"settings": viewSettings(object{"assignee": []string{"Maya"}})}),
		"body.settings.cycle":      change(object{"settings": viewSettings(object{"cycle": []string{"next"}})}),
		"body.settings.scope":      change(object{"settings": viewSettings(object{"scope": "added"})}),
		"body.settings.sort":       change(object{"settings": viewSettings(object{"sort": "size"})}),
		"body.settings.due[0]":     change(object{"settings": viewSettings(object{"due": []string{"2027-01-01"}})}),
		"body.settings.columns":    change(object{"settings": viewSettings(object{"columns": []string{"status", "status"}})}),
		"body.settings.columns[0]": change(object{"settings": viewSettings(object{"columns": []string{"title"}})}),
		"body.settings.format":     change(object{"settings": viewSettings(object{"format": 2})}),
		"body.settings":            change(object{"settings": object{"format": 1, "columns": []string{}, "results": []string{"WEB-1"}}}),
	} {
		if location == "body.settings" {
			tm.maya.post(views, body).want(t, http.StatusUnprocessableEntity, "validation_failed")
			continue
		}
		tm.maya.post(views, body).wantProblem(t, location)
	}
	for _, name := range []string{"", strings.Repeat("a", 81), "two\nlines"} {
		tm.maya.post(views, change(object{"name": name})).wantProblem(t, "body.name")
		tm.maya.patch(viewPath(created), object{"version": 1, "name": name}).wantProblem(t, "body.name")
	}
	tm.maya.patch(viewPath(created), object{"version": 1, "name": strings.Repeat("ä", 80)}).want(t, http.StatusOK, "")
	if n := tm.count(t, "SELECT count(*) FROM views"); n != 2 {
		t.Errorf("%d views, want 2", n)
	}
}

// E11-REQ-03: this week is the one of the workspace, and me whoever looks.
func TestFiltersThatDependOnWhoLooksAndWhen(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	done := tm.rafi.status(webProject, "Completed")["id"]
	for n := -8; n <= 8; n++ {
		tm.rafi.createItem("WEB", fmt.Sprintf("D%d", n), object{"due_date": dayFrom(n)})
	}
	tm.rafi.createItem("WEB", "Never")
	tm.rafi.createItem("WEB", "Done", object{"due_date": dayFrom(-1), "status_id": done})

	week := func(first time.Weekday) string {
		start := time.Now().UTC()
		for start.Weekday() != first {
			start = start.AddDate(0, 0, -1)
		}
		var want []string
		for n := range 7 {
			ago := int(start.AddDate(0, 0, n).Sub(time.Now().UTC()).Round(24*time.Hour).Hours() / 24)
			want = append(want, fmt.Sprintf("D%d", ago))
		}
		return strings.Join(want, " ")
	}
	for name, first := range map[string]time.Weekday{"monday": time.Monday, "sunday": time.Sunday} {
		version := int(tm.rafi.get(acme).body["version"].(float64))
		tm.rafi.save(version, object{"week_start": name}).want(t, http.StatusOK, "")
		wantText(t, "this week from "+name, tm.jon.titles("due=this_week&completed=false"), week(first))
	}
	wantText(t, "overdue", tm.jon.titles("due=overdue"), "D-8 D-7 D-6 D-5 D-4 D-3 D-2 D-1")
	wantText(t, "without a due date", tm.jon.titles("due=none"), "Never")
	wantText(t, "both", tm.jon.titles("due=overdue,none"), "D-8 D-7 D-6 D-5 D-4 D-3 D-2 D-1 Never")
	wantText(t, "groups", tm.jon.groups("due=overdue,none"), "Backlog 9")
	tm.jon.get(webProject+"/work-items?due=tomorrow").want(t, http.StatusUnprocessableEntity, "validation_failed")

	for _, who := range []string{"maya", "jon"} {
		tm.rafi.createItem("WEB", "Of-"+who, object{"assignee_id": tm.id(t, who+"@company.com"), "estimate": 3})
	}
	mine := tm.maya.createView("Mine", "shared", object{"assignee": []string{"me"}, "completed": false})
	wantText(t, "what Maya sees", tm.maya.open(mine), "Of-maya")
	wantText(t, "what Jon sees", tm.jon.open(mine), "Of-jon")
	wantText(t, "what Priya sees", tm.priya.open(mine), "")
	if missing := tm.priya.missing(mine); missing != "" {
		t.Errorf("without %q", missing)
	}
	groups := tm.jon.get(webProject+"/work-item-groups?assignee=me").want(t, http.StatusOK, "").body
	if group := list(groups["groups"])[0]; group["estimate"] != 3.0 || group["count"] != 1.0 {
		t.Errorf("the sum of the estimates: %v", group)
	}
}

// E11-REQ-01: every column sorts in both directions, with pages, and so do the neighbors of a work item.
func TestSortByEveryColumn(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	people := []any{tm.id(t, "maya@company.com"), nil, tm.id(t, "jon@company.com")}
	cycles := []any{tm.rafi.createCycle("Later", 20, 30)["id"], nil, tm.rafi.createCycle("Now", 0, 10)["id"]}
	backlog, done := tm.rafi.status(webProject, "Backlog")["id"], tm.rafi.status(webProject, "Completed")["id"]
	titles := []string{"b", "Ä", "a", "bb", "ab", "c", "A2"}
	for n, title := range titles {
		body := object{"assignee_id": people[n%3], "cycle_id": cycles[n%3], "status_id": backlog, "priority": []string{"high", "none", "low"}[n%3]}
		if n%2 == 0 {
			body["status_id"], body["estimate"], body["due_date"] = done, n, dayFrom(-n)
		}
		tm.rafi.createItem("WEB", title, body)
	}
	for query, want := range map[string]string{
		"sort=title": "a A2 ab b bb c Ä", "sort=title&order=desc": "Ä c bb b ab A2 a",
		"sort=number": "b Ä a bb ab c A2", "sort=number&order=desc": "A2 c ab bb a Ä b",
		"sort=created": "A2 c ab bb a Ä b", "sort=created&order=asc": "b Ä a bb ab c A2",
		"sort=due_date": "A2 ab a b Ä bb c", "sort=due_date&order=desc": "b a ab A2 Ä bb c",
		"sort=estimate": "b a ab A2 Ä bb c", "sort=estimate&order=desc": "A2 ab a b Ä bb c",
		"sort=priority": "b bb A2 a c Ä ab", "sort=priority&order=asc": "a c b bb A2 Ä ab",
		"sort=assignee": "a c b bb A2 Ä ab", "sort=assignee&order=desc": "b bb A2 a c Ä ab",
		"sort=cycle": "a c b bb A2 Ä ab", "sort=cycle&order=desc": "b bb A2 a c Ä ab",
		"sort=status": "Ä bb c b a ab A2", "sort=status&order=desc": "b a ab A2 Ä bb c",
		"sort=manual": "b Ä a bb ab c A2", "sort=manual&order=desc": "A2 c ab bb a Ä b",
	} {
		wantText(t, query, tm.jon.titles(query), want)
		var paged, codes []string
		for cursor, more := "", true; more; {
			page := tm.jon.get(webProject+"/work-items?limit=2&"+query+"&cursor="+url.QueryEscape(cursor)).want(t, http.StatusOK, "")
			for _, item := range page.items(t) {
				paged, codes = append(paged, item["title"].(string)), append(codes, item["code"].(string))
			}
			cursor, more = page.body["next_cursor"].(string)
		}
		wantText(t, query+" in pages", strings.Join(paged, " "), want)
		for n, code := range codes {
			got := tm.jon.get(workItems+"/"+code+"/neighbors?group_by=none&"+query).want(t, http.StatusOK, "").body
			if got["position"] != float64(n+1) || n+1 < len(codes) && got["next"] != codes[n+1] || n > 0 && got["previous"] != codes[n-1] {
				t.Errorf("%s: the neighbors of %s are %v in %v", query, code, got, codes)
			}
		}
	}
	// A cursor belongs to one direction.
	cursor := tm.jon.get(webProject + "/work-items?limit=2&sort=title").body["next_cursor"].(string)
	tm.jon.get(webProject+"/work-items?limit=2&sort=title&order=desc&cursor="+url.QueryEscape(cursor)).want(t, http.StatusBadRequest, "invalid_cursor")
}

// E11-REQ-03: a filter whose value is gone never makes a view wider.
func TestViewWithDeletedValues(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	review := tm.rafi.post(webProject+"/statuses", object{"name": "Review", "category": "in_progress", "color": "chart-1"}).want(t, http.StatusCreated, "").body
	bug, cycle := tm.rafi.createLabel("type", "Bug"), tm.rafi.createCycle("Sprint 1", 0, 5)
	item := tm.rafi.createItem("WEB", "One", object{"status_id": review["id"], "label_ids": []string{bug}, "cycle_id": cycle["id"]})
	backlog := tm.rafi.status(webProject, "Backlog")["id"]
	byStatus := tm.maya.createView("Review", "shared", object{"status": []any{review["id"]}})
	byLabel := tm.maya.createView("Bugs", "shared", object{"label": []string{bug}})
	byCycle := tm.maya.createView("Sprint", "shared", object{"cycle": []any{cycle["id"]}})
	earlier, later := tm.rafi.createCycle("Sprint 0", -9, -5), tm.rafi.createCycle("Sprint 2", 10, 15)
	carried := tm.maya.createView("Carried over", "shared", object{"cycle": []any{later["id"]}, "scope": earlier["id"]})
	wantText(t, "missing before", tm.jon.missing(carried), "")
	either := tm.maya.createView("Either", "shared", object{"status": []any{review["id"], backlog}})
	for _, view := range []map[string]any{byStatus, byLabel, byCycle, either} {
		wantText(t, "before", tm.jon.open(view), "One")
		wantText(t, "missing before", tm.jon.missing(view), "")
	}

	tm.rafi.delete(webProject+"/statuses/"+review["id"].(string)+"?replacement="+backlog.(string)).want(t, http.StatusNoContent, "")
	tm.rafi.delete(labels+"/"+bug).want(t, http.StatusNoContent, "")
	tm.rafi.delete(cyclePath(cycle)).want(t, http.StatusNoContent, "")
	tm.rafi.delete(cyclePath(earlier)).want(t, http.StatusNoContent, "")
	wantText(t, "missing after", tm.jon.missing(carried), "scope")
	if tm.rafi.item(item["id"].(string))["status_id"] != backlog {
		t.Fatal("the work item has another status")
	}
	for view, want := range map[*map[string]any][2]string{&byStatus: {"", "status"}, &byLabel: {"", "label"}, &byCycle: {"", "cycle"}, &either: {"One", "status"}} {
		name := (*view)["name"].(string)
		wantText(t, name, tm.jon.open(*view), want[0])
		wantText(t, "missing in "+name, tm.jon.missing(*view), want[1])
	}
	// The list says the same, for filters that nobody has saved.
	r := tm.jon.get(webProject+"/work-item-groups?"+listQuery(tm.jon.get(viewPath(byStatus)).body["view"].(map[string]any))).want(t, http.StatusOK, "")
	if missing := list(r.body["missing"]); len(missing) != 1 || missing[0]["filter"] != "status" || missing[0]["value"] != review["id"] {
		t.Errorf("missing: %v", r.raw)
	}
	// Whoever may change the view can still save something else in it.
	tm.maya.patch(viewPath(byStatus), object{"version": 1, "name": "Was review"}).want(t, http.StatusOK, "")
}

// E11-REQ-04
func TestPersonalViews(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB", object{"lead_id": tm.id(t, "jon@company.com")})
	tm.rafi.put(webProject+"/members/"+tm.id(t, "ben@agency.co"), nil).want(t, http.StatusNoContent, "")
	owner, guest := tm.rafi.follow(), tm.ben.follow()
	secret := tm.maya.createView("Secret plan", "personal", nil)
	wantText(t, "what Maya lists", fields(tm.maya.get(views).items(t), "name"), "Secret plan")
	for _, c := range []*client{tm.rafi, tm.priya, tm.jon, tm.ben} {
		if got := c.get(views).want(t, http.StatusOK, ""); strings.Contains(got.raw, "Secret") || len(got.items(t)) != 0 {
			t.Errorf("somebody else lists %s", got.raw)
		}
		c.get(viewPath(secret)).want(t, http.StatusNotFound, "not_found")
		c.patch(viewPath(secret), object{"version": 1, "name": "Mine"}).want(t, http.StatusNotFound, "not_found")
		c.patch(viewPath(secret), object{"version": 7, "visibility": "shared"}).want(t, http.StatusNotFound, "not_found")
		c.delete(viewPath(secret)).want(t, http.StatusNotFound, "not_found")
	}
	tm.maya.patch(viewPath(secret), object{"version": 1, "name": "Secret name"}).want(t, http.StatusOK, "")
	tm.maya.delete(viewPath(secret)).want(t, http.StatusNoContent, "")
	// None of that told anybody. The next thing they learn is about something else.
	tm.rafi.createItem("WEB", "One")
	wantNext(t, owner, "work_item.created")
	wantNext(t, guest, "work_item.created")
	if n := tm.count(t, "SELECT count(*) FROM events WHERE type LIKE 'view.%' AND private_to::text <> $1", tm.id(t, "maya@company.com")) +
		tm.count(t, "SELECT count(*) FROM events WHERE type LIKE 'view.%' AND private_to IS NULL"); n != 0 {
		t.Errorf("%d events are not private", n)
	}

	// Guests have personal views too, and lose them with the project.
	own := tm.ben.createView("Of a guest", "personal", nil)
	tm.rafi.get(viewPath(own)).want(t, http.StatusNotFound, "not_found")
	tm.ben.patch(viewPath(own), object{"version": 1, "visibility": "shared"}).want(t, http.StatusForbidden, "forbidden")
	tm.ben.post(views, object{"name": "Shared", "visibility": "shared", "settings": viewSettings(nil)}).want(t, http.StatusForbidden, "forbidden")
	tm.rafi.delete(webProject+"/members/"+tm.id(t, "ben@agency.co")).want(t, http.StatusNoContent, "")
	tm.ben.get(viewPath(own)).want(t, http.StatusNotFound, "not_found")
	tm.ben.get(views).want(t, http.StatusNotFound, "not_found")
	tm.ben.post(views, object{"name": "Another", "settings": viewSettings(nil)}).want(t, http.StatusNotFound, "not_found")
	tm.rafi.remove(tm.rafi.member("ben@agency.co")).want(t, http.StatusNoContent, "")
	if n := tm.count(t, "SELECT count(*) FROM views"); n != 0 {
		t.Errorf("%d views are left of someone who is gone", n)
	}
}

// E11-REQ-04
func TestSharedViews(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB", object{"lead_id": tm.id(t, "jon@company.com")})
	tm.rafi.put(webProject+"/members/"+tm.id(t, "ben@agency.co"), nil).want(t, http.StatusNoContent, "")
	other := tm.addMember(t, tm.rafi, "tom@company.com", "member")
	messages := other.follow()
	view := tm.maya.createView("Planning", "personal", object{"priority": []string{"high"}})
	view = tm.maya.patch(viewPath(view), object{"version": 1, "visibility": "shared", "name": "Plan"}).want(t, http.StatusOK, "").body
	// Others learn that there is a view now, and nothing about the time before.
	if m := wantNext(t, messages, "view.updated"); m.body["subject_id"] != view["id"] {
		t.Errorf("the signal is %s", m.raw)
	}
	if public := tm.text(t, "SELECT string_agg(changes::text, ' ') FROM events WHERE type LIKE 'view.%' AND private_to IS NULL"); public != `{"visibility": {"new": "shared", "old": "personal"}}` {
		t.Errorf("everyone can read %s", public)
	}

	for _, tc := range []struct {
		c       *client
		canEdit bool
	}{{tm.rafi, true}, {tm.priya, true}, {tm.jon, true}, {tm.maya, true}, {other, false}, {tm.ben, false}} {
		got := tc.c.get(viewPath(view)).want(t, http.StatusOK, "").body["view"].(map[string]any)
		listed := tc.c.get(views).want(t, http.StatusOK, "").items(t)
		if got["can_edit"] != tc.canEdit || len(listed) != 1 || listed[0]["can_edit"] != tc.canEdit || got["name"] != "Plan" {
			t.Errorf("can edit: %v, listed %v, want %v", got["can_edit"], listed, tc.canEdit)
		}
		version := got["version"]
		if !tc.canEdit {
			tc.c.patch(viewPath(view), object{"version": version, "name": "Mine"}).want(t, http.StatusForbidden, "forbidden")
			tc.c.delete(viewPath(view)).want(t, http.StatusForbidden, "forbidden")
			continue
		}
		changed := tc.c.patch(viewPath(view), object{"version": version, "settings": viewSettings(object{"title": fmt.Sprint(version)})}).want(t, http.StatusOK, "").body
		if changed["settings"].(map[string]any)["title"] != fmt.Sprint(version) || changed["settings"].(map[string]any)["priority"] != nil || changed["name"] != "Plan" {
			t.Errorf("changed %v", changed)
		}
		wantNext(t, messages, "view.updated")
	}

	// Saving the same again changes nothing.
	now := tm.maya.get(viewPath(view)).body["view"].(map[string]any)
	if same := tm.maya.patch(viewPath(view), object{"version": now["version"], "name": "Plan", "visibility": "shared", "settings": now["settings"]}).want(t, http.StatusOK, "").body; same["version"] != now["version"] {
		t.Errorf("version %v after %v", same["version"], now["version"])
	}

	// It goes back to whoever made it, also if somebody else does that.
	tm.priya.patch(viewPath(view), object{"version": now["version"], "visibility": "personal"}).want(t, http.StatusOK, "")
	wantNext(t, messages, "view.updated")
	tm.priya.get(viewPath(view)).want(t, http.StatusNotFound, "not_found")
	other.get(viewPath(view)).want(t, http.StatusNotFound, "not_found")
	tm.maya.get(viewPath(view)).want(t, http.StatusOK, "")

	kept := tm.maya.createView("Kept", "shared", nil)
	if canMakePersonal := tm.priya.get(viewPath(kept)).body["view"].(map[string]any)["can_make_personal"]; canMakePersonal != true {
		t.Errorf("can make personal: %v", canMakePersonal)
	}
	tm.rafi.remove(tm.rafi.member("maya@company.com")).want(t, http.StatusNoContent, "")
	wantText(t, "the views after Maya left", fields(tm.priya.get(views).items(t), "name"), "Kept")
	tm.priya.patch(viewPath(kept), object{"version": 1, "visibility": "personal"}).wantProblem(t, "body.visibility")
	if canMakePersonal := tm.priya.get(viewPath(kept)).body["view"].(map[string]any)["can_make_personal"]; canMakePersonal != false {
		t.Errorf("can make personal after Maya left: %v", canMakePersonal)
	}
	tm.jon.delete(viewPath(kept)).want(t, http.StatusNoContent, "")
	tm.jon.delete(viewPath(kept)).want(t, http.StatusNotFound, "not_found")
}

// E11-REQ-04: nobody could open, change or delete a personal view whose owner does not see the project.
func TestViewWhoseAuthorLostTheProject(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB", object{"visibility": "private"})
	maya := webProject + "/members/" + tm.id(t, "maya@company.com")
	tm.rafi.put(maya, nil).want(t, http.StatusNoContent, "")
	view := tm.maya.createView("Planning", "shared", nil)
	if view["can_make_personal"] != true {
		t.Errorf("created %v", view)
	}
	tm.rafi.delete(maya).want(t, http.StatusNoContent, "")

	tm.rafi.patch(viewPath(view), object{"version": 1, "visibility": "personal"}).wantProblem(t, "body.visibility")
	renamed := tm.rafi.patch(viewPath(view), object{"version": 1, "name": "Still shared"}).want(t, http.StatusOK, "").body
	got := tm.rafi.get(viewPath(view)).want(t, http.StatusOK, "").body["view"].(map[string]any)
	listed := tm.rafi.get(views).want(t, http.StatusOK, "").items(t)[0]
	for name, v := range map[string]map[string]any{"changed": renamed, "read": got, "listed": listed} {
		if v["visibility"] != "shared" || v["can_edit"] != true || v["can_make_personal"] != false {
			t.Errorf("%s: %v", name, v)
		}
	}

	tm.rafi.put(maya, nil).want(t, http.StatusNoContent, "")
	tm.rafi.patch(viewPath(view), object{"version": 2, "visibility": "personal"}).want(t, http.StatusOK, "")
	tm.maya.get(viewPath(view)).want(t, http.StatusOK, "")
}

// E11-REQ-05: one shared view, opened by an Owner, a Member and a Guest.
func TestSharedViewShowsWhatEachReaderMaySee(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	tm.rafi.createProject("OPS", object{"visibility": "private"})
	tm.rafi.put(webProject+"/members/"+tm.id(t, "ben@agency.co"), nil).want(t, http.StatusNoContent, "")
	hidden := projects + "/OPS"
	tm.addMember(t, tm.rafi, "tom@company.com", "member")
	tom, maya := tm.id(t, "tom@company.com"), tm.id(t, "maya@company.com")
	tm.rafi.createItem("WEB", "Of-maya", object{"assignee_id": maya, "due_date": dayFrom(0)})
	tm.rafi.createItem("WEB", "Of-tom", object{"assignee_id": tom, "due_date": dayFrom(0)})
	tm.rafi.createItem("WEB", "Nobody", object{"due_date": dayFrom(0)})
	tm.rafi.createItem("OPS", "Hidden", object{"assignee_id": tm.id(t, "rafi@company.com"), "due_date": dayFrom(0)})

	view := tm.maya.createView("Due this week", "shared", object{"due": []string{"this_week"}})
	for name, c := range map[string]*client{"owner": tm.rafi, "member": tm.jon, "guest": tm.ben} {
		// The same as the list of this person with the same filters, and nothing of the other project.
		wantText(t, name, c.open(view), c.titles("due=this_week"))
		wantText(t, name, c.open(view), "Of-maya Of-tom Nobody")
	}
	// The view belongs to one project. In another one, or for someone who does not see it, there is none.
	tm.rafi.get(hidden+"/views/"+view["id"].(string)).want(t, http.StatusNotFound, "not_found")
	secret := tm.rafi.post(hidden+"/views", object{"name": "Secret", "visibility": "shared", "settings": viewSettings(nil)}).want(t, http.StatusCreated, "").body["id"].(string)
	for _, c := range []*client{tm.jon, tm.ben} {
		c.get(hidden+"/views").want(t, http.StatusNotFound, "not_found")
		c.get(hidden+"/views/"+secret).want(t, http.StatusNotFound, "not_found")
		c.get(views+"/"+secret).want(t, http.StatusNotFound, "not_found")
		c.patch(hidden+"/views/"+secret, object{"version": 1, "name": "Mine"}).want(t, http.StatusNotFound, "not_found")
	}

	// Somebody who is gone is "Unavailable person": no answer has the name, and the rest still works.
	people := tm.maya.createView("Two people", "shared", object{"assignee": []string{maya, tom}})
	wantText(t, "before", tm.ben.open(people), "Of-maya Of-tom")
	tm.rafi.remove(tm.rafi.member("tom@company.com")).want(t, http.StatusNoContent, "")
	for _, c := range []*client{tm.rafi, tm.jon, tm.ben} {
		r := c.get(viewPath(people)).want(t, http.StatusOK, "")
		if missing := list(r.body["missing"]); len(missing) != 1 || missing[0]["filter"] != "assignee" || missing[0]["value"] != tom || strings.Contains(r.raw, "Tom") {
			t.Errorf("the view says %s", r.raw)
		}
		wantText(t, "after", c.open(people), "Of-maya")
	}

	// Another workspace has none of this.
	tm.rafi.post("/api/v1/workspaces", object{"name": "Other", "slug": "other"}).want(t, http.StatusCreated, "")
	tm.rafi.post("/api/v1/workspaces/other/projects", object{"name": "Web", "identifier": "WEB"}).want(t, http.StatusCreated, "")
	tm.rafi.get(strings.Replace(viewPath(view), "/acme/", "/other/", 1)).want(t, http.StatusNotFound, "not_found")
}

// E11-REQ-07
func TestTwoPeopleSaveOneView(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	view := tm.maya.createView("Planning", "shared", nil)
	tm.priya.patch(viewPath(view), object{"version": 1, "settings": viewSettings(object{"priority": []string{"high"}})}).want(t, http.StatusOK, "")
	r := tm.maya.patch(viewPath(view), object{"version": 1, "settings": viewSettings(object{"priority": []string{"low"}}), "name": "Mine"}).want(t, http.StatusConflict, "version_conflict")
	current := r.body["current"].(map[string]any)
	if current["version"] != 2.0 || personID(current, "updated_by") != tm.id(t, "priya@company.com") || fmt.Sprint(current["settings"].(map[string]any)["priority"]) != "[high]" || current["name"] != "Planning" {
		t.Errorf("the answer has %s", r.raw)
	}
	stored := tm.maya.get(viewPath(view)).body["view"].(map[string]any)
	if stored["version"] != 2.0 || stored["name"] != "Planning" || fmt.Sprint(stored["settings"].(map[string]any)["priority"]) != "[high]" {
		t.Errorf("stored %v", stored)
	}

	var calls []func() response
	for n := range 6 {
		c := []*client{tm.rafi, tm.maya, tm.priya}[n%3]
		calls = append(calls, func() response {
			return c.patch(viewPath(view), object{"version": 2, "name": fmt.Sprintf("Race %d", n)})
		})
	}
	if got := parallel(calls...); got[http.StatusOK] != 1 || got[http.StatusConflict] != 5 {
		t.Errorf("answers: %v", got)
	}
}

// E11-REQ-08
func TestExportHasOnlyTheViewsThatTheOwnerSees(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	tom := tm.addMember(t, tm.rafi, "tom@company.com", "member")
	shared := tom.createView("For all", "shared", object{"assignee": []string{"me", tm.id(t, "ben@agency.co")}})
	tm.rafi.createView("Of the owner", "personal", nil)
	tm.maya.createView("Of Maya", "personal", object{"title": "between us"})
	hidden := tm.jon.createView("Of Jon", "personal", nil)
	tm.jon.patch(viewPath(hidden), object{"version": 1, "name": "Still of Jon"}).want(t, http.StatusOK, "")
	tm.rafi.remove(tm.rafi.member("tom@company.com")).want(t, http.StatusNoContent, "")

	files := unzip(t, tm.rafi.get(filePath(tm.export(t, "completed"))).want(t, http.StatusOK, "").raw)
	rows := rowsOf(t, files, "views")
	wantText(t, "views", fields(rows, "name"), "For all Of the owner")
	if rows[0]["id"] != shared["id"] || rows[0]["settings"].(map[string]any)["columns"] == nil {
		t.Errorf("exported %v", rows[0])
	}
	everything := strings.Join(slices.Collect(maps.Values(files)), "\n")
	for _, private := range []string{"Of Maya", "between us", "Of Jon", hidden["id"].(string)} {
		if strings.Contains(everything, private) {
			t.Errorf("the export contains %q", private)
		}
	}
	for _, want := range []string{"2 personal views of other people", "3 changes of the personal views of other people"} {
		if !strings.Contains(files["README.txt"], want) {
			t.Errorf("README.txt does not say %q", want)
		}
	}
	named := fields(rowsOf(t, files, "people"), "name")
	if !strings.Contains(named, "Tom") {
		t.Errorf("nobody knows who made the view: %s", named)
	}
	if got := len(rowsOf(t, files, "events")); got != tm.count(t, "SELECT count(*) FROM events")-1-3 {
		t.Errorf("%d events", got)
	}
}

// An ID in a notation that PostgreSQL does not know must not get as far as the export.
func TestExportWithIDsInOtherNotations(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	ben, cycle := tm.id(t, "ben@agency.co"), tm.rafi.createCycle("Sprint 1", 0, 5)["id"].(string)
	for _, id := range []string{"urn:uuid:" + ben, "{" + ben + "}", "x" + ben + "x", strings.ReplaceAll(ben, "-", "")} {
		for location, settings := range map[string]object{
			"body.settings.assignee": {"assignee": []string{id}},
			"body.settings.cycle":    {"cycle": []string{id}},
			"body.settings.scope":    {"cycle": []string{cycle}, "scope": id},
		} {
			tm.maya.post(views, object{"name": "Wrong", "visibility": "shared", "settings": viewSettings(settings)}).wantProblem(t, location)
		}
	}
	upper := object{"assignee": []string{strings.ToUpper(ben)}, "cycle": []string{strings.ToUpper(cycle)}, "scope": strings.ToUpper(cycle)}
	created := tm.maya.createView("Upper case", "shared", upper)["settings"].(map[string]any)
	if fmt.Sprintf("%v %v %v", created["assignee"], created["cycle"], created["scope"]) != fmt.Sprintf("[%s] [%s] %s", ben, cycle, cycle) {
		t.Errorf("stored %v", created)
	}
	files := unzip(t, tm.rafi.get(filePath(tm.export(t, "completed"))).want(t, http.StatusOK, "").raw)
	wantText(t, "views", fields(rowsOf(t, files, "views"), "name"), "Upper case")
}

// A view that somebody asks for is gone together with its project, and no answer tells them apart.
func TestViewsOfAnArchivedProject(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	view := tm.maya.createView("Planning", "shared", nil)
	tm.maya.get(views+"/"+uuid.NewString()).want(t, http.StatusNotFound, "not_found")
	tm.maya.get(views+"/planning").want(t, http.StatusUnprocessableEntity, "validation_failed")
	tm.exec(t, "UPDATE projects SET archived_at = now()")
	tm.maya.get(viewPath(view)).want(t, http.StatusNotFound, "not_found")
	tm.maya.get(views).want(t, http.StatusNotFound, "not_found")
	tm.maya.patch(viewPath(view), object{"version": 1, "name": "New"}).want(t, http.StatusNotFound, "not_found")
	tm.maya.delete(viewPath(view)).want(t, http.StatusNotFound, "not_found")
}
