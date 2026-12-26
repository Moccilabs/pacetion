package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
)

const comments = acme + "/comments"

func itemPath(item map[string]any) string { return workItems + "/" + item["id"].(string) }

func (c *client) details(ref string) map[string]any {
	c.t.Helper()
	return c.get(workItems+"/"+ref+"/details").want(c.t, http.StatusOK, "").body
}

func documentPath(item map[string]any) string {
	return acme + "/documents/work_item/" + item["id"].(string)
}

// block returns a valid block with one text.
func block(kind, text string, props ...object) object {
	all := object{"textColor": "default", "backgroundColor": "default", "textAlignment": "left"}
	for _, more := range props {
		for name, value := range more {
			all[name] = value
		}
	}
	return object{
		"id": uuid.NewString(), "type": kind, "props": all, "children": []object{},
		"content": []object{{"type": "text", "text": text, "styles": object{}}},
	}
}

func (c *client) write(item map[string]any, version any, blocks ...object) response {
	c.t.Helper()
	return c.put(documentPath(item), object{"version": version, "schema_version": schema, "content": blocks})
}

func (c *client) comment(item map[string]any, text string) response {
	c.t.Helper()
	return c.post(itemPath(item)+"/comments", object{"body": text})
}

func (c *client) link(item map[string]any, other any) response {
	c.t.Helper()
	return c.post(itemPath(item)+"/links", object{"item": other})
}

// links returns the codes that a work item is linked to.
func (c *client) links(item map[string]any) string {
	c.t.Helper()
	return fields(c.get(itemPath(item)+"/links").want(c.t, http.StatusOK, "").items(c.t), "code")
}

// activity returns the entries as "First name type field: from > to", the oldest first.
func (c *client) activity(item map[string]any, query string) string {
	c.t.Helper()
	var lines []string
	for _, entry := range c.get(itemPath(item)+"/activity?"+query).want(c.t, http.StatusOK, "").items(c.t) {
		who, _ := entry["actor"].(map[string]any)
		first, _, _ := strings.Cut(fmt.Sprint(who["name"]), " ")
		line := first + " " + entry["type"].(string)
		if comment, ok := entry["comment"].(map[string]any); ok {
			line += " " + comment["body"].(string)
		}
		if other, ok := entry["work_item"].(map[string]any); ok {
			line += " " + other["code"].(string)
		}
		changes, _ := entry["changes"].([]any)
		for _, change := range changes {
			f := change.(map[string]any)
			line += fmt.Sprintf(" %v: %v > %v", f["field"], f["from"], f["to"])
		}
		lines = append(lines, line)
	}
	slices.Reverse(lines)
	return strings.Join(lines, "\n")
}

func wantText(t *testing.T, what, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("%s:\n%s\nwant:\n%s", what, got, want)
	}
}

// E02-REQ-26
func TestWorkItemDetails(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	project := tm.rafi.createProject("WEB")
	tm.rafi.createProject("OPS", object{"visibility": "private"})
	item := tm.maya.createItem("WEB", "Fix the header", object{"estimate": 5})
	hidden := tm.rafi.createItem("OPS", "Secret")
	tm.rafi.patch(webProject, object{"version": project["version"], "identifier": "SITE"}).want(t, http.StatusOK, "")

	for _, ref := range []string{item["id"].(string), "SITE-1", "WEB-1", "web-1"} {
		got := tm.jon.details(ref)
		shown := got["work_item"].(map[string]any)
		if shown["code"] != "SITE-1" || shown["estimate"] != 5.0 || shown["comment_count"] != 0.0 || shown["can_archive"] != false ||
			got["project"].(map[string]any)["identifier"] != "SITE" || got["archived_at"] != nil || got["parent"] != nil {
			t.Errorf("%s: %v", ref, got)
		}
	}
	for _, ref := range []string{"WEB-2", "OPS-1", hidden["id"].(string), uuid.NewString(), "nothing", "WEB-0"} {
		for _, path := range []string{"/details", "/links", "/activity", "/neighbors"} {
			tm.jon.get(workItems+"/"+ref+path).want(t, http.StatusNotFound, "not_found")
		}
	}
	tm.jon.get(documentPath(hidden)).want(t, http.StatusNotFound, "not_found")
	tm.ben.get(itemPath(item)+"/details").want(t, http.StatusNotFound, "not_found")

	// Archived ones open too, for those who saw them, until they are gone for good.
	tm.maya.archive(item["id"].(string))
	if got := tm.jon.details("SITE-1"); got["archived_at"] == nil || got["work_item"].(map[string]any)["can_archive"] != false {
		t.Errorf("jon opens the archived one: %v", got)
	}
	if got := tm.maya.details("SITE-1"); got["work_item"].(map[string]any)["can_archive"] != true {
		t.Errorf("maya may not restore %v", got)
	}
	tm.jon.get(documentPath(item)).want(t, http.StatusOK, "")
	tm.maya.comment(item, "Late").want(t, http.StatusNotFound, "not_found")
	tm.maya.write(item, 0, block("paragraph", "Late")).want(t, http.StatusConflict, "read_only")
	tm.maya.link(item, item["id"]).want(t, http.StatusNotFound, "not_found")
	tm.exec(t, "UPDATE work_items SET archived_at = now() - INTERVAL '91 days' WHERE title = 'Fix the header'")
	tm.maya.get(itemPath(item)+"/details").want(t, http.StatusNotFound, "not_found")
	tm.maya.get(documentPath(item)).want(t, http.StatusNotFound, "not_found")
}

// E02-REQ-26
func TestWorkItemNeighbors(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	done := tm.rafi.status(webProject, "Completed")["id"]
	tm.rafi.createItem("WEB", "One", object{"due_date": "2026-03-01", "priority": "low"})
	tm.rafi.createItem("WEB", "Two", object{"due_date": "2026-01-01", "assignee_id": tm.id(t, "maya@company.com")})
	tm.rafi.createItem("WEB", "Three", object{"status_id": done})
	tm.rafi.createItem("WEB", "Four", object{"due_date": "2026-02-01", "priority": "urgent"})
	tm.rafi.archive(tm.rafi.createItem("WEB", "Five")["id"].(string))

	for _, tc := range []struct{ item, query, want string }{
		{"WEB-2", "", "<nil> 1/4 WEB-4"}, // by due date inside the statuses
		{"WEB-4", "", "WEB-2 2/4 WEB-1"},
		{"WEB-3", "", "WEB-1 4/4 <nil>"},
		{"WEB-1", "sort=manual", "<nil> 1/4 WEB-2"},
		{"WEB-2", "sort=manual&completed=false", "WEB-1 2/3 WEB-4"},
		{"WEB-4", "group_by=priority", "<nil> 1/4 WEB-1"},
		{"WEB-1", "group_by=assignee&sort=manual", "WEB-2 2/4 WEB-3"},
		{"WEB-1", "group_by=none&title=o", "WEB-4 3/3 <nil>"},
		// One that the filter leaves out by now keeps its place, and says no number.
		{"WEB-3", "completed=false", "WEB-1 <nil>/3 <nil>"},
		{"WEB-2", "assignee=none&sort=manual", "WEB-1 <nil>/3 WEB-4"},
	} {
		got := tm.jon.get(workItems+"/"+tc.item+"/neighbors?"+tc.query).want(t, http.StatusOK, "").body
		if s := fmt.Sprintf("%v %v/%v %v", got["previous"], got["position"], got["total"], got["next"]); s != tc.want {
			t.Errorf("%s in %q: %s, want %s", tc.item, tc.query, s, tc.want)
		}
	}
	// The order is the one of the list.
	for _, sort := range []string{"due_date", "priority", "created", "updated", "manual"} {
		var codes []string
		for _, group := range tm.jon.get(webProject+"/work-item-groups").want(t, http.StatusOK, "").body["groups"].([]any) {
			list := tm.jon.get(webProject + "/work-items?group_by=status&group=" + group.(map[string]any)["key"].(string) + "&sort=" + sort).items(t)
			for _, item := range list {
				codes = append(codes, item["code"].(string))
			}
		}
		for n, code := range codes[:3] {
			if got := tm.jon.get(workItems + "/" + code + "/neighbors?sort=" + sort).body["next"]; got != codes[n+1] {
				t.Errorf("sorted by %s, %v comes after %s in %v", sort, got, code, codes)
			}
		}
	}
	tm.jon.get(workItems+"/WEB-5/neighbors").want(t, http.StatusNotFound, "not_found")
	tm.jon.get(workItems+"/WEB-1/neighbors?assignee=x").want(t, http.StatusUnprocessableEntity, "validation_failed")
}

// E02-REQ-27
func TestSaveDescription(t *testing.T) {
	t.Parallel()
	tm, _ := startCollab(t)
	tm.rafi.createProject("WEB")
	item := tm.rafi.createItem("WEB", "Empty")
	if got := tm.jon.get(documentPath(item)).want(t, http.StatusOK, "").body; got["version"] != 0.0 || got["schema_version"] != float64(schema) || len(got["content"].([]any)) != 0 {
		t.Errorf("nothing is written: %v", got)
	}
	link := block("paragraph", "")
	link["content"] = []object{{"type": "link", "href": "https://example.com", "content": []object{{"type": "text", "text": "here", "styles": object{"bold": true}}}}}
	child := block("bulletListItem", "a & <b>")
	child["children"] = []object{block("checkListItem", "deeper", object{"checked": true})}
	blocks := []object{block("heading", "Goal", object{"level": 2}), child, link}
	saved := tm.jon.write(item, 0, blocks...).want(t, http.StatusOK, "").body
	if saved["version"] != 1.0 || saved["updated_by"].(map[string]any)["name"] != "Jon" {
		t.Errorf("saved %v", saved)
	}
	tm.wantEvent(t, "document.updated", item["id"])
	read := tm.maya.get(documentPath(item)).body
	want, _ := json.Marshal(blocks)
	var decoded any
	_ = json.Unmarshal(want, &decoded)
	if fmt.Sprint(read["content"]) != fmt.Sprint(decoded) {
		t.Errorf("read %v, want %v", read["content"], decoded)
	}
	if n := tm.count(t, `SELECT count(*) FROM documents d JOIN work_items w ON w.document_id = d.id WHERE d.plain_text = E'Goal\na & <b>\ndeeper\nhere'
		AND d.seed = '[]' AND d.schema_version = $1 AND w.version = 1`, schema); n != 1 {
		t.Errorf("stored as %q", tm.text(t, "SELECT plain_text FROM documents"))
	}
	// What editing starts from was never touched. Saving what is there already is no change.
	if again := tm.maya.write(item, 0, blocks...).want(t, http.StatusOK, "").body; again["version"] != 1.0 {
		t.Errorf("saved again: %v", again)
	}

	// The text from creating a work item opens as it is and can be saved.
	plain := tm.rafi.createItem("WEB", "With text", object{"description": "First\n\nThird"})
	was := tm.jon.get(documentPath(plain)).want(t, http.StatusOK, "").body
	if was["version"] != 1.0 || was["updated_by"] != nil {
		t.Errorf("the plain text is %v", was)
	}
	content := append(was["content"].([]any), block("quote", "More"))
	delete(content[3].(object)["props"].(object), "textAlignment")
	tm.jon.put(documentPath(plain), object{"version": 1, "schema_version": schema, "content": content}).want(t, http.StatusOK, "")

	// A guest writes in the projects that are shared with them, and nowhere else.
	tm.ben.write(item, 1, block("paragraph", "Ben")).want(t, http.StatusNotFound, "not_found")
	tm.rafi.put(webProject+"/members/"+tm.id(t, "ben@agency.co"), nil).want(t, http.StatusNoContent, "")
	tm.ben.write(item, 1, block("paragraph", "Ben")).want(t, http.StatusOK, "")
	tm.ben.patch(itemPath(item), object{"version": 1, "title": "By Ben"}).want(t, http.StatusOK, "")
	tm.ben.comment(item, "From outside").want(t, http.StatusCreated, "")
}

// E02-REQ-27
func TestRefusedDescriptions(t *testing.T) {
	t.Parallel()
	tm, _ := startCollab(t)
	tm.rafi.createProject("WEB")
	item := tm.rafi.createItem("WEB", "Text", object{"description": "As it was"})
	save := func(version int, content any) response {
		return tm.rafi.put(documentPath(item), object{"version": 1, "schema_version": version, "content": content})
	}
	script, link, nested := block("paragraph", "x"), block("paragraph", "x"), block("paragraph", "x")
	script["type"] = "script"
	link["content"] = []object{{"type": "link", "href": "javascript:alert(1)", "content": []object{}}}
	for range 60 {
		above := block("paragraph", "x")
		above["children"] = []object{nested}
		nested = above
	}
	for name, content := range map[string][]object{
		"an unknown block": {block("video", "x")}, "a script": {script}, "a link that runs something": {link},
		"too much": {block("paragraph", strings.Repeat("x", 1<<20))}, "too deep": {nested},
	} {
		if r := save(schema, content); r.status != http.StatusUnprocessableEntity || r.code() != "validation_failed" {
			t.Errorf("%s: %d %s", name, r.status, r.code())
		}
	}
	save(schema, "<p>text</p>").want(t, http.StatusUnprocessableEntity, "validation_failed")
	save(schema, nil).want(t, http.StatusUnprocessableEntity, "validation_failed")
	save(schema+1, []object{}).wantProblem(t, "body.schema_version")
	save(schema, []object{block("paragraph", strings.Repeat("<", 1<<19))}).want(t, http.StatusOK, "")

	// A page from before an update would drop what it does not know.
	save(schema-1, []object{block("paragraph", "x")}).want(t, http.StatusConflict, "editor_outdated")
	if n := tm.count(t, "SELECT count(*) FROM events WHERE type = 'document.updated'"); n != 1 {
		t.Errorf("%d saves", n)
	}
	tm.rafi.get(acme+"/documents/project/"+item["id"].(string)).want(t, http.StatusUnprocessableEntity, "validation_failed")
}

// E02-REQ-28, INV-5
func TestDescriptionSavedMeanwhile(t *testing.T) {
	t.Parallel()
	tm, _ := startCollab(t)
	tm.rafi.createProject("WEB")
	item := tm.rafi.createItem("WEB", "Text", object{"description": "As it was"})
	tm.maya.write(item, 1, block("paragraph", "By Maya")).want(t, http.StatusOK, "")
	refused := tm.jon.write(item, 1, block("paragraph", "By Jon")).want(t, http.StatusConflict, "version_conflict").body["current"].(map[string]any)
	if refused["version"] != 2.0 || refused["updated_by"].(map[string]any)["name"] != "Maya" || !strings.Contains(fmt.Sprint(refused["content"]), "By Maya") {
		t.Errorf("current is %v", refused)
	}
	tm.jon.write(item, 9, block("paragraph", "By Jon")).want(t, http.StatusConflict, "version_conflict")
	if got := tm.text(t, "SELECT plain_text FROM documents"); got != "By Maya" {
		t.Errorf("stored %q", got)
	}
	tm.jon.write(item, 2, block("paragraph", "By Jon")).want(t, http.StatusOK, "")

	// Of two first texts at once, one wins and the other one is told.
	empty := tm.rafi.createItem("WEB", "Empty")
	var calls []func() response
	for n, c := range []*client{tm.rafi, tm.maya, tm.jon, tm.priya} {
		calls = append(calls, func() response { return c.write(empty, 0, block("paragraph", fmt.Sprint(n))) })
	}
	if got := parallel(calls...); got[http.StatusOK] != 1 || got[http.StatusConflict] != 3 {
		t.Errorf("answers: %v", got)
	}
}

// E02-REQ-29
func TestSubTasks(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	tm.rafi.createProject("OPS")
	done := tm.rafi.status(webProject, "Completed")["id"]
	parent := tm.rafi.createItem("WEB", "Parent")
	one := tm.jon.createItem("WEB", "One", object{"parent_id": parent["id"]})
	two := tm.jon.createItem("WEB", "Two", object{"parent_id": parent["id"], "status_id": done})
	other := tm.rafi.createItem("OPS", "Elsewhere")
	if one["parent_id"] != parent["id"] {
		t.Errorf("created %v", one)
	}
	progress := func() string {
		got := tm.maya.details("WEB-1")["work_item"].(map[string]any)
		listed := tm.maya.get(webProject + "/work-items?title=Parent").items(t)[0]
		if listed["sub_task_count"] != got["sub_task_count"] || listed["done_sub_task_count"] != got["done_sub_task_count"] {
			t.Errorf("the list says %v, the page %v", listed, got)
		}
		return fmt.Sprintf("%v/%v", got["done_sub_task_count"], got["sub_task_count"])
	}
	wantText(t, "progress", progress(), "1/2")
	wantText(t, "sub-tasks", tm.maya.titles("sort=manual&parent="+parent["id"].(string)), "One Two")
	if got := tm.maya.details("WEB-2")["parent"].(map[string]any); got["code"] != "WEB-1" || got["title"] != "Parent" {
		t.Errorf("the parent is %v", got)
	}
	tm.rafi.archive(two["id"].(string))
	wantText(t, "progress", progress(), "0/1")
	tm.rafi.restore(two["id"].(string))

	set := func(item map[string]any, parent any) response {
		return tm.jon.patch(itemPath(item), object{"version": tm.jon.item(item["id"].(string))["version"], "parent_id": parent})
	}
	set(parent, parent["id"]).wantProblem(t, "body.parent_id")
	set(parent, one["id"]).wantProblem(t, "body.parent_id")
	set(two, one["id"]).want(t, http.StatusOK, "")
	set(parent, two["id"]).wantProblem(t, "body.parent_id")
	set(one, other["id"]).wantProblem(t, "body.parent_id")
	set(one, uuid.NewString()).wantProblem(t, "body.parent_id")
	tm.jon.post(webProject+"/work-items", object{"title": "x", "parent_id": other["id"]}).wantProblem(t, "body.parent_id")
	set(two, nil).want(t, http.StatusOK, "")
	wantText(t, "history of the parent", tm.maya.activity(parent, ""), strings.Join([]string{
		"Rafi work_item.created", "Jon work_item.sub_task_added WEB-2", "Jon work_item.sub_task_added WEB-3", "Jon work_item.sub_task_removed WEB-3",
	}, "\n"))
	if got := tm.maya.activity(two, ""); !strings.Contains(got, "Jon work_item.updated parent: [WEB-1 Parent] > [WEB-2 One]\nJon work_item.updated parent: [WEB-2 One] > []") {
		t.Errorf("history of the sub-task:\n%s", got)
	}

	// The history keeps the names from then. Events from before they were stored have the ones of today.
	set(one, nil).want(t, http.StatusOK, "")
	set(one, parent["id"]).want(t, http.StatusOK, "")
	tm.jon.patch(itemPath(parent), object{"version": tm.jon.item(parent["id"].(string))["version"], "title": "Renamed"}).want(t, http.StatusOK, "")
	wantText(t, "history after a new title", tm.maya.activity(one, ""), strings.Join([]string{
		"Jon work_item.created", "Jon work_item.sub_task_added WEB-3", "Jon work_item.sub_task_removed WEB-3",
		"Jon work_item.updated parent: [WEB-1 Parent] > []", "Jon work_item.updated parent: [] > [WEB-1 Parent]",
	}, "\n"))
	tm.exec(t, "UPDATE events SET changes = changes #- '{parent_id,old_name}' #- '{parent_id,new_name}'")
	if got := tm.maya.activity(one, ""); !strings.Contains(got, "parent: [WEB-1 Renamed] > []") {
		t.Errorf("without names:\n%s", got)
	}

	// Without a parent to show, the sub-tasks stay where they are.
	tm.rafi.archive(parent["id"].(string))
	if got := tm.maya.details("WEB-2"); got["parent"] != nil {
		t.Errorf("the archived parent shows: %v", got["parent"])
	}
	wantText(t, "titles", tm.maya.titles("sort=manual"), "One Two")
	set(two, parent["id"]).wantProblem(t, "body.parent_id")

	// Nor does a history name one that is gone for good.
	tm.rafi.archive(two["id"].(string))
	tm.rafi.restore(parent["id"].(string))
	if got := tm.maya.activity(parent, ""); !strings.Contains(got, "sub_task_added WEB-3") {
		t.Errorf("the archived sub-task is missing:\n%s", got)
	}
	tm.exec(t, "UPDATE work_items SET archived_at = now() - INTERVAL '91 days' WHERE title = 'Two'")
	if got := tm.maya.activity(parent, ""); strings.Contains(got, "WEB-3") || !strings.Contains(got, "sub_task_added WEB-2") || strings.Contains(got, "added\n") {
		t.Errorf("the history names what is gone:\n%s", got)
	}
}

// E02-REQ-29: two changes that are fine one by one close no circle together.
func TestNoCircleOfParents(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	a, b := tm.rafi.createItem("WEB", "A"), tm.rafi.createItem("WEB", "B")
	for round := range 5 {
		version := round*2 + 1
		set := func(c *client, item, parent map[string]any) func() response {
			return func() response {
				return c.patch(itemPath(item), object{"version": tm.rafi.item(item["id"].(string))["version"], "parent_id": parent["id"]})
			}
		}
		if got := parallel(set(tm.maya, a, b), set(tm.jon, b, a)); got[http.StatusOK] != 1 || got[http.StatusUnprocessableEntity] != 1 {
			t.Fatalf("round %d: %v", version, got)
		}
		for _, item := range []map[string]any{a, b} {
			tm.rafi.patch(itemPath(item), object{"version": tm.rafi.item(item["id"].(string))["version"], "parent_id": nil}).want(t, http.StatusOK, "")
		}
	}
}

// E02-REQ-30, INV-1
func TestLinks(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	tm.rafi.createProject("OPS", object{"visibility": "private"})
	web, api, secret := tm.rafi.createItem("WEB", "Web"), tm.rafi.createItem("WEB", "Api"), tm.rafi.createItem("OPS", "Secret")
	jon := tm.jon.follow()

	tm.jon.link(web, "web-2").want(t, http.StatusNoContent, "")
	wantNext(t, jon, "work_item.linked")
	wantNext(t, jon, "work_item.linked")
	tm.jon.link(api, web["id"]).want(t, http.StatusNoContent, "") // there already
	if tm.jon.links(web) != "WEB-2" || tm.jon.links(api) != "WEB-1" || tm.count(t, "SELECT count(*) FROM work_item_links") != 1 {
		t.Errorf("linked: %q and %q", tm.jon.links(web), tm.jon.links(api))
	}
	tm.jon.link(web, "WEB-1").wantProblem(t, "body.item")
	for _, ref := range []any{"OPS-1", secret["id"], "WEB-9", uuid.NewString(), "x"} {
		tm.jon.link(web, ref).want(t, http.StatusNotFound, "not_found")
	}

	// Whoever sees one side only does not learn that there is another.
	tm.rafi.link(web, "OPS-1").want(t, http.StatusNoContent, "")
	wantText(t, "links", tm.rafi.links(web), "WEB-2 OPS-1")
	wantText(t, "links", tm.jon.links(web), "WEB-2")
	for _, item := range tm.jon.get(webProject + "/work-items").items(t) {
		if strings.Contains(fmt.Sprint(item), "OPS") {
			t.Errorf("jon sees %v", item)
		}
	}
	wantText(t, "history", tm.jon.activity(web, "show=history"), "Rafi work_item.created\nJon work_item.linked WEB-2")
	wantText(t, "history", tm.rafi.activity(web, "show=history"), "Rafi work_item.created\nJon work_item.linked WEB-2\nRafi work_item.linked OPS-1")
	if page := tm.jon.get(itemPath(web) + "/activity?limit=1").body; page["next_cursor"] == nil || !strings.Contains(fmt.Sprint(page["items"]), "WEB-2") {
		t.Errorf("the first page is %v", page)
	}
	if raw := tm.text(t, "SELECT string_agg(changes::text, ' ') FROM events WHERE type = 'work_item.linked'"); strings.Contains(raw, "Secret") || strings.Contains(raw, "OPS") {
		t.Errorf("the events say %s", raw)
	}
	hidden := tm.jon.delete(itemPath(web)+"/links/"+secret["id"].(string)).want(t, http.StatusNotFound, "not_found")
	if nothing := tm.jon.delete(itemPath(web) + "/links/" + uuid.NewString()); nothing.body["detail"] != hidden.body["detail"] {
		t.Errorf("%v differs from %v", nothing.body, hidden.body)
	}
	tm.rafi.delete(itemPath(secret)+"/links/"+web["id"].(string)).want(t, http.StatusNoContent, "")
	tm.jon.delete(itemPath(api)+"/links/"+web["id"].(string)).want(t, http.StatusNoContent, "")
	tm.jon.delete(itemPath(api)+"/links/"+web["id"].(string)).want(t, http.StatusNoContent, "")
	// Jon hears only of the link that he sees.
	if first := wantNext(t, jon, "work_item.unlinked"); first.body["subject_id"] == secret["id"] || len(first.body) != 4 {
		t.Errorf("jon hears %s", first.raw)
	}
	wantNext(t, jon, "work_item.unlinked")
	if tm.rafi.links(web) != "" || tm.rafi.links(secret) != "" || tm.rafi.links(api) != "" {
		t.Error("links are left")
	}

	// An archived one is out of sight until it comes back.
	tm.rafi.link(web, "WEB-2").want(t, http.StatusNoContent, "")
	tm.rafi.archive(api["id"].(string))
	wantText(t, "links", tm.jon.links(web), "")
	tm.rafi.restore(api["id"].(string))
	wantText(t, "links", tm.jon.links(web), "WEB-2")
}

// E02-REQ-30
func TestSearchWorkItems(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	project := tm.rafi.createProject("WEB")
	ops := tm.rafi.createProject("OPS", object{"visibility": "private"})
	for n := range 11 {
		tm.rafi.createItem("WEB", fmt.Sprintf("Header %d", n))
	}
	tm.rafi.createItem("OPS", "Header of ops")
	found := func(c *client, query string) string {
		return fields(c.get(workItems+"/search?limit=3&search="+query).want(t, http.StatusOK, "").items(t), "code")
	}
	wantText(t, "by code", found(tm.jon, "web-1"), "WEB-1 WEB-11 WEB-10")
	wantText(t, "by title", found(tm.jon, "HEADER%2010"), "WEB-11")
	wantText(t, "hidden", found(tm.jon, "ops"), "")
	wantText(t, "for the owner", found(tm.rafi, "ops"), "OPS-1")
	wantText(t, "in one project", found(tm.rafi, "header&project="+ops["id"].(string)), "OPS-1")
	wantText(t, "in a hidden project", found(tm.jon, "header&project="+ops["id"].(string)), "")
	wantText(t, "by nothing special", found(tm.jon, "%25"), "")
	tm.rafi.patch(webProject, object{"version": project["version"], "identifier": "SITE"}).want(t, http.StatusOK, "")
	wantText(t, "by an old code", found(tm.jon, "WEB-7"), "SITE-7")
	wantText(t, "by an old code that others begin with", found(tm.jon, "web-1"), "SITE-1 SITE-11 SITE-10")
	tm.jon.get(workItems+"/search?search=").want(t, http.StatusUnprocessableEntity, "validation_failed")
}

// E02-REQ-31
func TestComments(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	item := tm.rafi.createItem("WEB", "Talk")
	first := tm.jon.comment(item, "  <b>First</b>\r\nline  ").want(t, http.StatusCreated, "").body
	if first["body"] != "<b>First</b>\nline" || first["edited_at"] != nil || first["can_edit"] != true || first["author"].(map[string]any)["name"] != "Jon" {
		t.Errorf("created %v", first)
	}
	tm.wantEvent(t, "comment.created", item["id"])
	path := comments + "/" + first["id"].(string)
	for _, text := range []string{"", "  \n "} {
		tm.jon.comment(item, text).want(t, http.StatusUnprocessableEntity, "validation_failed")
		tm.jon.patch(path, object{"version": 1, "body": text}).want(t, http.StatusUnprocessableEntity, "validation_failed")
	}
	// Not even the owner of the workspace speaks for somebody else.
	for _, c := range []*client{tm.rafi, tm.maya} {
		c.patch(path, object{"version": 1, "body": "Changed"}).want(t, http.StatusForbidden, "forbidden")
		c.delete(path).want(t, http.StatusForbidden, "forbidden")
	}
	tm.ben.delete(path).want(t, http.StatusNotFound, "not_found")

	edited := tm.jon.patch(path, object{"version": 1, "body": "Second"}).want(t, http.StatusOK, "").body
	if edited["body"] != "Second" || edited["edited_at"] == nil || edited["version"] != 2.0 {
		t.Errorf("edited %v", edited)
	}
	if current := tm.jon.patch(path, object{"version": 1, "body": "From another tab"}).want(t, http.StatusConflict, "version_conflict").body["current"].(map[string]any); current["body"] != "Second" {
		t.Errorf("current is %v", current)
	}
	tm.maya.comment(item, "Another").want(t, http.StatusCreated, "")
	entry := tm.maya.get(itemPath(item) + "/activity?show=comments").items(t)[1]
	if comment := entry["comment"].(map[string]any); comment["can_edit"] != false || comment["edited_at"] == nil {
		t.Errorf("maya sees %v", comment)
	}
	if got := tm.maya.get(webProject + "/work-items").items(t)[0]["comment_count"]; got != 2.0 {
		t.Errorf("%v comments", got)
	}

	tm.jon.delete(path).want(t, http.StatusNoContent, "")
	tm.jon.delete(path).want(t, http.StatusNotFound, "not_found")
	wantText(t, "comments", tm.maya.activity(item, "show=comments"), "Maya comment Another")
	wantText(t, "everything", tm.maya.activity(item, ""), "Rafi work_item.created\nMaya comment Another\nJon comment.deleted")
	if n := tm.count(t, `SELECT (SELECT count(*) FROM events WHERE changes::text LIKE '%Second%') + (SELECT count(*) FROM work_item_comments WHERE body = 'Second')`); n != 0 {
		t.Errorf("the text is still in %d places", n)
	}
}

// E02-REQ-32
func TestMentions(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	item := tm.rafi.createItem("WEB", "Talk")
	maya, ben := tm.id(t, "maya@company.com"), tm.id(t, "ben@agency.co")
	made := tm.jon.comment(item, "Hi <@"+maya+">, and <@"+maya+"> again").want(t, http.StatusCreated, "").body
	if got := made["mentions"].([]any); len(got) != 1 || got[0].(map[string]any)["name"] != "Maya" {
		t.Errorf("mentions %v", got)
	}
	if n := tm.count(t, "SELECT count(*) FROM work_item_comment_mentions WHERE user_id::text = $1", maya); n != 1 {
		t.Errorf("%d mentions are stored", n)
	}
	path := comments + "/" + made["id"].(string)
	for _, id := range []string{ben, uuid.NewString()} {
		tm.jon.comment(item, "Hi <@"+id+">").wantProblem(t, "body.body")
		tm.jon.patch(path, object{"version": 1, "body": "Hi <@" + id + ">"}).wantProblem(t, "body.body")
	}
	tm.jon.comment(item, "Only text: <@nobody> @maya").want(t, http.StatusCreated, "")

	// The name is the one of today, and who leaves stays mentioned.
	tm.maya.changeMe(object{"name": "Maya Two"}).want(t, http.StatusOK, "")
	tm.rafi.remove(tm.rafi.member("maya@company.com")).want(t, http.StatusNoContent, "")
	entries := tm.jon.get(itemPath(item) + "/activity?show=comments").items(t)
	if got := entries[1]["comment"].(map[string]any)["mentions"].([]any)[0].(map[string]any)["name"]; got != "Maya Two" {
		t.Errorf("mentions %v", got)
	}
	tm.jon.patch(path, object{"version": 1, "body": "Bye <@" + maya + ">"}).want(t, http.StatusOK, "")
	tm.jon.patch(path, object{"version": 2, "body": "Bye"}).want(t, http.StatusOK, "")
	if n := tm.count(t, "SELECT count(*) FROM work_item_comment_mentions"); n != 0 {
		t.Errorf("%d mentions are left", n)
	}
	tm.jon.patch(path, object{"version": 3, "body": "Hi <@" + maya + ">"}).wantProblem(t, "body.body")
}

// E02-REQ-33
func TestHistory(t *testing.T) {
	t.Parallel()
	tm, _ := startCollab(t)
	tm.rafi.createProject("WEB")
	bug, docs := tm.rafi.createLabel("type", "Bug"), tm.rafi.createLabel("area", "Docs")
	review := tm.rafi.post(webProject+"/statuses", object{"name": "Review", "category": "in_progress", "color": "chart-2"}).want(t, http.StatusCreated, "").body
	backlog := tm.rafi.status(webProject, "Backlog")
	item := tm.rafi.createItem("WEB", "Old", object{"label_ids": []string{bug}})
	version := 0
	change := func(c *client, fields object) {
		t.Helper()
		version++
		fields["version"] = version
		c.patch(itemPath(item), fields).want(t, http.StatusOK, "")
	}
	change(tm.jon, object{"title": "New", "priority": "high"})
	change(tm.jon, object{"status_id": review["id"]})
	change(tm.maya, object{"assignee_id": tm.id(t, "maya@company.com"), "due_date": "2026-05-01", "estimate": 3})
	change(tm.maya, object{"label_ids": []string{docs}, "estimate": nil})
	tm.jon.move(tm.jon.item("WEB-1"), 5, review["id"]).want(t, http.StatusOK, "") // no change of the order
	tm.jon.write(item, 0, block("paragraph", "1")).want(t, http.StatusOK, "")
	tm.jon.write(item, 1, block("paragraph", "2")).want(t, http.StatusOK, "")
	tm.maya.write(item, 2, block("paragraph", "3")).want(t, http.StatusOK, "")
	tm.exec(t, "UPDATE events SET created_at = created_at - INTERVAL '1 hour'")
	tm.jon.write(item, 3, block("paragraph", "4")).want(t, http.StatusOK, "")

	// Names stay as they were, whatever happens to what they belong to.
	tm.rafi.patch(labels+"/"+bug, object{"version": 1, "name": "Defect"}).want(t, http.StatusOK, "")
	tm.rafi.delete(labels+"/"+docs).want(t, http.StatusNoContent, "")
	tm.rafi.delete(webProject+"/statuses/"+review["id"].(string)+"?replacement="+backlog["id"].(string)).want(t, http.StatusNoContent, "")
	tm.rafi.remove(tm.rafi.member("maya@company.com")).want(t, http.StatusNoContent, "")
	wantText(t, "history", tm.jon.activity(item, "show=history"), strings.Join([]string{
		"Rafi work_item.created",
		"Jon work_item.updated title: [Old] > [New] priority: [none] > [high]",
		"Jon work_item.updated status: [Backlog] > [Review]",
		"Maya work_item.updated assignee: [] > [Maya] due_date: [] > [2026-05-01] estimate: [] > [3]",
		"Maya work_item.updated labels: [Bug] > [Docs] estimate: [3] > []",
		"Jon document.updated",
		"Maya document.updated",
		"Jon document.updated",
		"Rafi work_item.updated status: [Review] > [Backlog]",
		"Rafi work_item.updated assignee: [Maya] > []",
	}, "\n"))

	// Events from before names were stored in them have the names of today.
	tm.exec(t, "UPDATE events SET changes = changes #- '{label_ids,old_name}' #- '{label_ids,new_name}'")
	if got := tm.jon.activity(item, "show=history"); !strings.Contains(got, "labels: [Defect] > []") {
		t.Errorf("without names:\n%s", got)
	}

	// Pages join without a gap.
	var codes []string
	cursor := ""
	for {
		page := tm.jon.get(itemPath(item)+"/activity?limit=3"+cursor).want(t, http.StatusOK, "")
		for _, entry := range page.items(t) {
			codes = append(codes, entry["id"].(string))
		}
		if page.body["next_cursor"] == nil {
			break
		}
		cursor = "&cursor=" + page.body["next_cursor"].(string)
	}
	slices.Sort(codes)
	if len(slices.Compact(codes)) != 10 {
		t.Errorf("%d entries on all pages", len(codes))
	}
	tm.jon.get(itemPath(item)+"/activity?cursor=x").want(t, http.StatusBadRequest, "invalid_cursor")
}
