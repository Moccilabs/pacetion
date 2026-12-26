package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

const docs = acme + "/docs"

func (c *client) createPageIn(project string, title string, parent map[string]any) map[string]any {
	c.t.Helper()
	body := object{"title": title}
	if parent != nil {
		body["parent_id"] = parent["id"]
	}
	return c.post(projects+"/"+project+"/pages", body).want(c.t, http.StatusCreated, "").body
}

// tree returns the pages of WEB as "Brand(Colors Type*) Goals". Favorites have a star.
func (c *client) tree() string {
	c.t.Helper()
	var all []map[string]any
	for cursor := ""; ; {
		got := c.get(pages+"?limit=3&cursor="+cursor).want(c.t, http.StatusOK, "")
		all = append(all, got.items(c.t)...)
		next, more := got.body["next_cursor"].(string)
		if !more {
			break
		}
		cursor = next
	}
	slices.SortFunc(all, func(a, b map[string]any) int {
		return strings.Compare(a["position"].(string)+" "+a["id"].(string), b["position"].(string)+" "+b["id"].(string))
	})
	var below func(parent any) string
	below = func(parent any) string {
		var titles []string
		for _, page := range all {
			if page["parent_id"] != parent {
				continue
			}
			title := page["title"].(string)
			if page["favorite"] == true {
				title += "*"
			}
			if inside := below(page["id"]); inside != "" {
				title += "(" + inside + ")"
			}
			titles = append(titles, title)
		}
		return strings.Join(titles, " ")
	}
	return below(nil)
}

func (c *client) wantTree(want string) {
	c.t.Helper()
	if got := c.tree(); got != want {
		c.t.Errorf("the pages are %s, want %s", got, want)
	}
}

func (c *client) treeVersion() any {
	c.t.Helper()
	return c.get(pages+"?limit=1").want(c.t, http.StatusOK, "").body["tree_version"]
}

// movePage moves a page as somebody does who sees the latest tree.
func (c *client) movePage(page map[string]any, to object) response {
	c.t.Helper()
	body := object{"tree_version": c.treeVersion()}
	for name, value := range to {
		body[name] = value
	}
	return c.post(pagePath(page)+"/move", body)
}

func (c *client) archivePage(page map[string]any) int {
	c.t.Helper()
	return int(c.post(pagePath(page)+"/archive", nil).want(c.t, http.StatusOK, "").body["count"].(float64))
}

func (c *client) restorePage(page map[string]any) response {
	c.t.Helper()
	return c.post(pagePath(page)+"/restore", nil)
}

// E10-REQ-06
func TestMovePages(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	tm.rafi.createProject("OPS")
	a, b, c := tm.jon.createPage("A"), tm.jon.createPage("B"), tm.jon.createPage("C")
	d := tm.maya.createPageIn("WEB", "D", a)
	tm.jon.wantTree("A(D) B C")
	if d["parent_id"] != a["id"] {
		t.Errorf("created %v", d)
	}
	elsewhere := tm.jon.createPageIn("OPS", "Elsewhere", nil)

	signals := tm.maya.follow()
	moved := tm.jon.movePage(c, object{"parent_id": a["id"]}).want(t, http.StatusOK, "").body
	if moved["parent_id"] != a["id"] || moved["version"] != 1.0 {
		t.Errorf("moved %v", moved)
	}
	wantNext(t, signals, "page.moved")
	tm.maya.wantTree("A(D C) B")
	for _, step := range []struct {
		page map[string]any
		to   object
		want string
	}{
		{b, object{"parent_id": a["id"], "after_id": d["id"]}, "A(D B C)"},
		{c, object{"parent_id": a["id"], "first": true}, "A(C D B)"},
		{c, object{"parent_id": a["id"], "first": true}, "A(C D B)"}, // it is there already
		{b, object{"parent_id": d["id"]}, "A(C D(B))"},
		{d, object{"first": true}, "D(B) A(C)"},
		{d, object{}, "A(C) D(B)"},
		{d, object{"after_id": a["id"]}, "A(C) D(B)"},
		{a, object{"after_id": d["id"]}, "D(B) A(C)"},
	} {
		tm.jon.movePage(step.page, step.to).want(t, http.StatusOK, "")
		tm.maya.wantTree(step.want)
	}

	// What makes no sense is a mistake, and changes nothing.
	for _, tc := range []struct {
		page  map[string]any
		to    object
		field string
	}{
		{d, object{"parent_id": d["id"]}, "body.parent_id"},
		{d, object{"parent_id": b["id"]}, "body.parent_id"},
		{d, object{"parent_id": elsewhere["id"]}, "body.parent_id"},
		{d, object{"parent_id": uuid.NewString()}, "body.parent_id"},
		{d, object{"after_id": d["id"]}, "body.after_id"},
		{d, object{"after_id": a["id"], "first": true}, "body.after_id"},
	} {
		tm.jon.movePage(tc.page, tc.to).wantProblem(t, tc.field)
	}
	tm.jon.post(pages, object{"title": "x", "parent_id": elsewhere["id"]}).wantProblem(t, "body.parent_id")
	tm.jon.movePage(d, object{"after_id": c["id"]}).want(t, http.StatusConflict, "place_gone") // that is below A now
	tm.jon.movePage(d, object{"after_id": elsewhere["id"]}).want(t, http.StatusConflict, "place_gone")
	tm.ben.post(pagePath(d)+"/move", object{"tree_version": 0}).want(t, http.StatusNotFound, "not_found")
	tm.maya.wantTree("D(B) A(C)")

	// Whoever has not seen the last move of a page does not undo it.
	seen := tm.maya.treeVersion()
	tm.jon.movePage(b, object{"parent_id": a["id"]}).want(t, http.StatusOK, "")
	r := tm.maya.post(pagePath(b)+"/move", object{"first": true, "tree_version": seen}).want(t, http.StatusConflict, "version_conflict")
	if r.body["current"].(map[string]any)["parent_id"] != a["id"] {
		t.Errorf("current = %v", r.body["current"])
	}
	tm.maya.post(pagePath(d)+"/move", object{"tree_version": seen}).want(t, http.StatusOK, "") // another page is no conflict
	tm.maya.wantTree("A(C B) D")

	// The history has every move, and none that changed nothing.
	if n := tm.count(t, "SELECT count(*) FROM events WHERE type = 'page.moved'"); n != 9 {
		t.Errorf("%d moves, want 9", n)
	}
}

// E10-REQ-06: a page can be 8 levels deep, and what is below a page counts.
func TestDepthOfPages(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	var line []map[string]any
	var parent map[string]any
	for n := range 8 {
		parent = tm.jon.createPageIn("WEB", fmt.Sprint(n+1), parent)
		line = append(line, parent)
	}
	tm.jon.post(pages, object{"parent_id": parent["id"]}).wantProblem(t, "body.parent_id")
	pair := tm.jon.createPage("P")
	inside := tm.jon.createPageIn("WEB", "Q", pair)
	tm.jon.movePage(pair, object{"parent_id": line[6]["id"]}).wantProblem(t, "body.parent_id")
	tm.jon.movePage(inside, object{"parent_id": line[6]["id"]}).want(t, http.StatusOK, "")
	tm.jon.movePage(pair, object{"parent_id": line[5]["id"]}).want(t, http.StatusOK, "")
	tm.jon.wantTree("1(2(3(4(5(6(7(8 Q) P))))))")
}

// E10-REQ-06: of two moves that would make a loop together, one succeeds.
func TestOppositeMoves(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	for round := range 5 {
		a, b := tm.jon.createPage("A"), tm.jon.createPage("B")
		tree := tm.jon.treeVersion()
		answers := make(chan response, 2)
		go func() {
			answers <- tm.jon.post(pagePath(a)+"/move", object{"parent_id": b["id"], "tree_version": tree})
		}()
		go func() {
			answers <- tm.maya.post(pagePath(b)+"/move", object{"parent_id": a["id"], "tree_version": tree})
		}()
		first, second := <-answers, <-answers
		if first.status != http.StatusOK {
			first, second = second, first
		}
		first.want(t, http.StatusOK, "")
		second.want(t, http.StatusConflict, "version_conflict")
		if got := tm.jon.tree(); got != "A(B)" && got != "B(A)" {
			t.Errorf("round %d: %s", round, got)
		}
		top := a
		if tm.jon.tree() == "B(A)" {
			top = b
		}
		if tm.jon.archivePage(top) != 2 {
			t.Error("the page below was not archived")
		}
	}
}

// E10-REQ-06: many moves into the same gap leave short positions, and the order holds.
func TestManyMovesIntoOneGap(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	a := tm.jon.createPage("A")
	b, c := tm.jon.createPage("B"), tm.jon.createPage("C")
	d := tm.jon.createPage("D")
	tm.exec(t, "UPDATE pages SET rank = 'a0' || repeat('V', 46) WHERE id = $1", b["id"])
	tm.exec(t, "UPDATE pages SET rank = 'a0' || repeat('V', 47) WHERE id = $1", c["id"])
	tm.exec(t, "UPDATE pages SET rank = 'a0' WHERE id = $1", a["id"])
	tm.jon.wantTree("A B C D")
	for n := range 12 {
		page := []map[string]any{d, a}[n%2]
		tm.jon.movePage(page, object{"after_id": b["id"]}).want(t, http.StatusOK, "")
	}
	tm.jon.wantTree("B A D C")
	if longest := tm.count(t, "SELECT max(length(rank)) FROM pages"); longest > 50 {
		t.Errorf("a position has %d characters", longest)
	}
}

// E10-REQ-06: a favorite is only for whoever chose it.
func TestFavoritePages(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	page := tm.jon.createPage("Goals")
	jons, mayas := tm.jon.follow(), tm.maya.follow()
	for range 2 {
		tm.jon.put(pagePath(page)+"/favorite", nil).want(t, http.StatusNoContent, "")
	}
	wantNext(t, jons, "favorites.changed")
	tm.jon.wantTree("Goals*")
	tm.maya.wantTree("Goals")
	if tm.jon.get(pagePath(page)).body["favorite"] != true || tm.maya.get(pagePath(page)).body["favorite"] != false {
		t.Error("the page does not say whose favorite it is")
	}
	tm.jon.delete(pagePath(page)+"/favorite").want(t, http.StatusNoContent, "")
	tm.jon.wantTree("Goals")
	tm.maya.createPage("Next")
	wantNext(t, mayas, "page.created") // and nothing of Jon's favorites before
	tm.ben.put(pagePath(page)+"/favorite", nil).want(t, http.StatusNotFound, "not_found")
	if n := tm.count(t, "SELECT count(*) FROM events WHERE type LIKE 'favorites%' OR subject_id::text = $1 AND type <> 'page.created'", page["id"]); n != 0 {
		t.Errorf("%d events", n)
	}
}

// E10-REQ-07
func TestArchivePages(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	brand := tm.maya.createPage("Brand")
	colors := tm.maya.createPageIn("WEB", "Colors", brand)
	dark := tm.maya.createPageIn("WEB", "Dark", colors)
	tm.maya.createPageIn("WEB", "Type", brand)
	goals := tm.maya.createPage("Goals")
	tm.jon.put(pagePath(colors)+"/favorite", nil).want(t, http.StatusNoContent, "")

	if n := tm.jon.archivePage(colors); n != 2 {
		t.Errorf("%d pages archived, want 2", n)
	}
	tm.jon.wantTree("Brand(Type) Goals")
	for _, path := range []string{pagePath(colors), pagePath(dark), textPath(dark)} {
		tm.jon.get(path).want(t, http.StatusNotFound, "not_found")
	}
	tm.jon.patch(pagePath(dark), object{"version": 1, "title": "x"}).want(t, http.StatusNotFound, "not_found")
	tm.jon.post(pagePath(colors)+"/archive", nil).want(t, http.StatusNotFound, "not_found")
	tm.jon.movePage(goals, object{"parent_id": colors["id"]}).want(t, http.StatusConflict, "place_gone")
	if n := tm.jon.get(pages).body["archived"]; n != 1.0 {
		t.Errorf("%v can be restored, want 1", n)
	}

	// The archive has the page that somebody archived, and not those below it.
	r := tm.maya.get(archive+"?type=page").want(t, http.StatusOK, "")
	item := r.items(t)[0]
	if r.body["page_total"] != 1.0 || len(r.items(t)) != 1 || item["type"] != "page" || item["title"] != "Colors" || item["code"] != "WEB" || item["can_restore"] != true || item["archived_by"].(map[string]any)["user_id"] != tm.id(t, "jon@company.com") {
		t.Errorf("the archive has %v", r.body)
	}
	if got := tm.ben.get(archive).want(t, http.StatusOK, ""); got.body["page_total"] != 0.0 || len(got.items(t)) != 0 {
		t.Errorf("a guest sees %v", got.body)
	}
	tm.ben.post(pagePath(colors)+"/restore", nil).want(t, http.StatusNotFound, "not_found")
	tm.jon.restorePage(dark).want(t, http.StatusNotFound, "not_found") // only as a part of the other one
	tm.jon.restorePage(goals).want(t, http.StatusNotFound, "not_found")

	// Undo: the same tree as before, with the favorite.
	back := tm.jon.restorePage(colors).want(t, http.StatusOK, "").body
	if back["parent_id"] != brand["id"] {
		t.Errorf("restored %v", back)
	}
	tm.jon.wantTree("Brand(Colors*(Dark) Type) Goals")
	tm.jon.restorePage(colors).want(t, http.StatusNotFound, "not_found")

	// What was archived before is not part of what comes back, and it goes to the top while the page above is away.
	tm.jon.archivePage(dark)
	if n := tm.jon.archivePage(brand); n != 3 {
		t.Errorf("%d pages archived, want 3", n)
	}
	tm.jon.wantTree("Goals")
	if got := tm.jon.restorePage(dark).want(t, http.StatusOK, "").body; got["parent_id"] != nil {
		t.Errorf("restored %v", got)
	}
	tm.jon.wantTree("Goals Dark")
	tm.jon.restorePage(brand).want(t, http.StatusOK, "")
	tm.jon.wantTree("Brand(Colors* Type) Goals Dark")

	// Nothing of it works in an archived project.
	tm.jon.archivePage(goals)
	tree := tm.jon.treeVersion()
	tm.rafi.post(webProject+"/archive", nil).want(t, http.StatusNoContent, "")
	tm.jon.post(pagePath(dark)+"/archive", nil).want(t, http.StatusConflict, "project_archived")
	tm.jon.post(pagePath(dark)+"/move", object{"first": true, "tree_version": tree}).want(t, http.StatusConflict, "project_archived")
	if status := tm.jon.restorePage(goals).status; status != http.StatusConflict {
		t.Errorf("restoring in an archived project: %d", status)
	}
	if got := tm.jon.get(archive + "?type=page").body["page_total"]; got != 0.0 {
		t.Errorf("%v pages of an archived project can be restored", got)
	}
}

// E10-REQ-07: whoever has a page open loses it as soon as the page or one above it is archived, and
// gets it back.
func TestArchivingClosesTheText(t *testing.T) {
	t.Parallel()
	tm, _ := startPages(t)
	top := tm.maya.createPage("Top")
	page := tm.maya.createPageIn("WEB", "Below", top)
	open := openPage(t, tm.jon, page)
	open.typeText("Hello")
	open.wantText("Hello")
	start := time.Now()
	tm.maya.archivePage(top)
	open.want(object{"status": "ended"})
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("it took %v", took)
	}
	open.typeText(" again")
	tm.maya.restorePage(top).want(t, http.StatusOK, "")
	openPage(t, tm.jon, page).want(object{"text": "Hello"})
}

// E10-REQ-07: after 90 days nothing is left, and what is still needed stays.
func TestDeleteArchivedPages(t *testing.T) {
	t.Parallel()
	tm, _ := startPages(t)
	page := tm.maya.createPage("Page nobody reads")
	below := tm.maya.createPageIn("WEB", "Below nobody reads", page)
	kept := tm.maya.createPage("Kept")
	shot, shared := tm.maya.pageImage(below, "lost.png"), tm.maya.pageImage(below, "shared.png")
	tm.maya.writeText(below, 1, block("paragraph", "Words nobody reads"), imageOf(shot), imageOf(shared), paragraph(mentionOf(tm.id(t, "jon@company.com")))).want(t, http.StatusOK, "")
	tm.maya.writeText(kept, 1, imageOf(shared)).want(t, http.StatusOK, "")
	tm.jon.put(pagePath(below)+"/favorite", nil).want(t, http.StatusNoContent, "")
	tm.jon.post(pagePath(below)+"/visit", nil).want(t, http.StatusNoContent, "")
	tm.maya.patch(pagePath(page), object{"version": 1, "title": "Newer title nobody reads"}).want(t, http.StatusOK, "")
	tm.maya.archivePage(page)
	clean := func(age string) {
		t.Helper()
		tm.exec(t, "UPDATE pages SET archived_at = now() - $1::interval WHERE archived_at IS NOT NULL", age)
		tm.exec(t, "DELETE FROM river_job WHERE kind = 'project.cleanup'")
		tm.work(t, nil, "project.cleanup")
	}
	clean("89 days")
	if n := tm.count(t, "SELECT count(*) FROM pages"); n != 3 {
		t.Fatalf("%d pages after 89 days, want 3", n)
	}
	tm.exec(t, "UPDATE pages SET archived_at = now() - interval '90 days' WHERE archived_at IS NOT NULL")
	tm.jon.restorePage(page).want(t, http.StatusNotFound, "not_found") // even before the job
	clean("91 days")
	tm.exec(t, "UPDATE files SET created_at = now() - interval '91 days'")
	for _, job := range []string{"storage.tend_all", "storage.tend", "storage.remove"} {
		tm.work(t, nil, job)
	}
	for _, text := range []string{"nobody reads", "lost.png"} {
		if found := tm.traces(t, text); len(found) != 0 {
			t.Errorf("%q is still in %v", text, found)
		}
	}
	if n := tm.count(t, "SELECT (SELECT count(*) FROM pages) * 100 + (SELECT count(*) FROM documents) * 10 + (SELECT count(*) FROM page_favorites) + (SELECT count(*) FROM page_visits) + (SELECT count(*) FROM page_mentions)"); n != 110 {
		t.Errorf("left %d, want one page with its text and nothing else", n)
	}
	tm.maya.pageFile(shared).want(t, http.StatusOK, "")
	tm.maya.pageFile(shot).want(t, http.StatusNotFound, "not_found")
	if got := tm.text(t, fmt.Sprintf("SELECT string_agg(DISTINCT type, ' ' ORDER BY type) FROM events WHERE subject_id = '%s'", page["id"])); got != "page.deleted" {
		t.Errorf("events of the page: %s", got)
	}
}

func mentionOf(user string) object {
	return object{"type": "mention", "props": object{"id": uuid.NewString(), "user": user}}
}

func linkTo(item map[string]any) object {
	return object{"type": "workItem", "props": object{"item": item["id"]}}
}

func paragraph(content ...object) object {
	made := block("paragraph", "")
	made["content"] = append([]object{}, content...)
	return made
}

func imageOf(file map[string]any) object {
	return object{"id": uuid.NewString(), "type": "image", "props": object{"file": file["id"], "name": file["name"]}, "content": []object{}, "children": []object{}}
}

func (c *client) sendImage(page map[string]any, name string, content []byte) response {
	c.t.Helper()
	return c.sendFile(http.MethodPost, pagePath(page)+"/files?name="+url.QueryEscape(name), bytes.NewReader(content))
}

func (c *client) pageImage(page map[string]any, name string) map[string]any {
	c.t.Helper()
	return c.sendImage(page, name, pngOf(4, 3)).want(c.t, http.StatusCreated, "").body
}

func (c *client) pageFile(file map[string]any) response {
	c.t.Helper()
	return c.get(acme + "/page-files/" + file["id"].(string))
}

func (c *client) references(page map[string]any, query string) map[string]any {
	c.t.Helper()
	return c.get(textPath(page)+"/references?"+query).want(c.t, http.StatusOK, "").body
}

// E10-REQ-08: a mention tells the person once, and only when they may see the project.
func TestMentionsInPages(t *testing.T) {
	t.Parallel()
	tm, _ := startPages(t)
	tm.startWorker(t, nil)
	jon, maya, ben := tm.id(t, "jon@company.com"), tm.id(t, "maya@company.com"), tm.id(t, "ben@agency.co")
	page := tm.maya.createPage("Goals")
	first, second := mentionOf(jon), mentionOf(jon)
	about := func(c *client) string {
		t.Helper()
		var lines []string
		for _, n := range c.notifications("") {
			lines = append(lines, fmt.Sprint(n["reason"], " ", n["actor"].(map[string]any)["name"], " ", n["page"].(map[string]any)["title"], " ", n["page"].(map[string]any)["state"]))
		}
		return strings.Join(lines, ", ")
	}
	tm.maya.writeText(page, 1, paragraph(first), paragraph(mentionOf(ben), mentionOf(maya), mentionOf(uuid.NewString()))).want(t, http.StatusOK, "")
	tm.settle(t)
	wantText(t, "Jon", about(tm.jon), "mention Maya Goals open")
	tm.jon.wantCounts(1, 1, 0, 1)
	tm.ben.wantCounts(0, 0, 0, 0)
	tm.maya.wantCounts(0, 0, 0, 0) // nobody tells themselves
	// The same mention in another version of the text is no news, and neither is the event a second time.
	tm.maya.writeText(page, 2, paragraph(), paragraph(first), block("paragraph", "More")).want(t, http.StatusOK, "")
	tm.settle(t)
	tm.repeat(t, "page.mentioned")
	tm.jon.wantCounts(1, 1, 0, 1)
	// Another one is.
	tm.priya.writeText(page, 3, paragraph(first, second)).want(t, http.StatusOK, "")
	tm.settle(t)
	wantText(t, "Jon", about(tm.jon), "mention Priya Goals open, mention Maya Goals open")

	// A guest who gets access later is not told of what was written before.
	guest := mentionOf(ben)
	tm.maya.writeText(page, 4, paragraph(first, second, guest)).want(t, http.StatusOK, "")
	tm.rafi.put(webProject+"/members/"+ben, nil).want(t, http.StatusNoContent, "")
	tm.maya.writeText(page, 5, paragraph(first, second, guest, linkTo(tm.maya.createItem("WEB", "x")))).want(t, http.StatusOK, "")
	tm.settle(t)
	tm.ben.wantCounts(0, 0, 0, 0)

	// What the page is called and who the people are is looked up for whoever reads it.
	tm.maya.patch(pagePath(page), object{"version": 1, "title": "Aims"}).want(t, http.StatusOK, "")
	wantText(t, "Jon", about(tm.jon), "mention Priya Aims open, mention Maya Aims open")
	tm.maya.archivePage(page)
	wantText(t, "Jon", about(tm.jon), "mention Priya Aims archived, mention Maya Aims archived")
	tm.maya.restorePage(page).want(t, http.StatusOK, "")
	tm.rafi.patch(webProject, object{"version": 1, "visibility": "private"}).want(t, http.StatusOK, "")
	wantText(t, "Jon without access", about(tm.jon), "")
}

// E10-REQ-08, INV-1: a text only has IDs. What they stand for depends on the reader.
func TestReferencesInTexts(t *testing.T) {
	t.Parallel()
	tm, _ := startPages(t)
	tm.rafi.createProject("SEC", object{"visibility": "private"})
	jon, ben := tm.id(t, "jon@company.com"), tm.id(t, "ben@agency.co")
	open := tm.jon.createItem("WEB", "Empty state", object{"assignee_id": jon})
	secret := tm.rafi.createItem("SEC", "Secret plan")
	page := tm.rafi.createPage("Goals")
	tm.rafi.writeText(page, 1, paragraph(linkTo(open), linkTo(secret), mentionOf(jon), mentionOf(ben))).want(t, http.StatusOK, "")
	query := fmt.Sprintf("item=%s,%s&user=%s,%s,%s", open["id"], secret["id"], jon, ben, uuid.NewString())

	got := tm.rafi.references(page, query)
	if items := list(got["items"]); fields(items, "code") != "SEC-1 WEB-1" && fields(items, "code") != "WEB-1 SEC-1" {
		t.Errorf("Rafi sees %v", items)
	}
	raw := tm.jon.get(textPath(page)+"/references?"+query).want(t, http.StatusOK, "")
	items, people := list(raw.body["items"]), list(raw.body["people"])
	if len(items) != 1 || items[0]["code"] != "WEB-1" || items[0]["title"] != "Empty state" || items[0]["status_name"] != "Backlog" || items[0]["assignee"].(map[string]any)["user_id"] != jon {
		t.Errorf("Jon sees %v", items)
	}
	for _, r := range []response{raw, tm.jon.get(textPath(page))} {
		if strings.Contains(r.raw, "Secret") || strings.Contains(r.raw, "SEC-1") {
			t.Errorf("Jon learns of the secret: %s", r.raw)
		}
	}
	access := map[any]any{}
	for _, p := range people {
		access[p["name"]] = p["has_access"]
	}
	if len(access) != 2 || access["Jon"] != true || access["Ben"] != false {
		t.Errorf("people = %v", people)
	}

	// The link follows the work item.
	tm.jon.patch(itemPath(open), object{"version": 1, "title": "First run"}).want(t, http.StatusOK, "")
	tm.jon.setStatus(open, "Completed")
	if got := list(tm.jon.references(page, query)["items"])[0]; got["title"] != "First run" || got["status_category"] != "done" {
		t.Errorf("after the change: %v", got)
	}
	tm.ben.get(textPath(page)+"/references?"+query).want(t, http.StatusNotFound, "not_found")
	description := acme + "/documents/work_item/" + open["id"].(string) + "/references?" + query
	if got := list(tm.jon.get(description).want(t, http.StatusOK, "").body["items"]); len(got) != 1 {
		t.Errorf("for a description: %v", got)
	}
	tm.jon.get(acme+"/documents/work_item/"+secret["id"].(string)+"/references?"+query).want(t, http.StatusNotFound, "not_found")
}

// E10-REQ-09
func TestImagesInPages(t *testing.T) {
	t.Parallel()
	tm, _ := startPages(t)
	tm.rafi.createProject("SEC", object{"visibility": "private"})
	page, secret := tm.maya.createPage("Goals"), tm.rafi.createPageIn("SEC", "Plans", nil)
	shot := tm.maya.pageImage(page, "shot.png")
	if shot["name"] != "shot.png" || shot["size"] != float64(len(pngOf(4, 3))) {
		t.Errorf("uploaded %v", shot)
	}
	tm.maya.writeText(page, 1, imageOf(shot)).want(t, http.StatusOK, "")
	r := tm.jon.pageFile(shot).want(t, http.StatusOK, "")
	if r.raw != string(pngOf(4, 3)) || r.header.Get("Content-Type") != "image/png" {
		t.Errorf("got %d bytes of %s", len(r.raw), r.header.Get("Content-Type"))
	}
	tm.ben.pageFile(shot).want(t, http.StatusNotFound, "not_found")
	tm.addUser(t, "eve@elsewhere.com").pageFile(shot).want(t, http.StatusNotFound, "not_found")

	// What it does not take leaves nothing behind.
	tm.maya.sendImage(page, "notes.txt", []byte("Hello")).wantProblem(t, "body")
	tm.maya.sendImage(page, "page.png", []byte("<svg xmlns='http://www.w3.org/2000/svg'><script/></svg>")).wantProblem(t, "body")
	tm.maya.sendImage(page, "large.png", append(pngOf(4, 3), make([]byte, maxFileBytes)...)).want(t, http.StatusRequestEntityTooLarge, "file_too_large")
	tm.ben.sendImage(page, "a.png", pngOf(4, 3)).want(t, http.StatusNotFound, "not_found")
	tm.work(t, nil, "storage.remove")
	wantStored(t, tm.onDisk, 1)

	// An image of a private project stays there, also when somebody writes its ID into another page.
	hidden := tm.rafi.pageImage(secret, "plan.png")
	tm.jon.writeText(page, 2, imageOf(shot), imageOf(hidden)).want(t, http.StatusOK, "")
	tm.jon.pageFile(hidden).want(t, http.StatusNotFound, "not_found")
	// Somebody who sees it, and writes next to it, has not put it there.
	tm.rafi.writeText(page, 3, imageOf(shot), imageOf(hidden), block("paragraph", "Look")).want(t, http.StatusOK, "")
	tm.jon.pageFile(hidden).want(t, http.StatusNotFound, "not_found")
	// Copied by somebody who sees both, it belongs to both, and outlives the first one.
	tm.rafi.writeText(page, 4, imageOf(shot)).want(t, http.StatusOK, "")
	tm.rafi.writeText(page, 5, imageOf(shot), imageOf(hidden)).want(t, http.StatusOK, "")
	tm.jon.pageFile(hidden).want(t, http.StatusOK, "")

	// Taken out of the text, it stays with the page: somebody can undo that.
	tm.maya.writeText(page, 6, paragraph()).want(t, http.StatusOK, "")
	tm.jon.pageFile(shot).want(t, http.StatusOK, "")

	last := tm.rafi.pageImage(secret, "last.png")
	tm.rafi.archivePage(page)
	tm.lastWords(t, page, tm.id(t, "rafi@company.com"), imageOf(last), paragraph(mentionOf(tm.id(t, "jon@company.com"))))
	tm.rafi.restorePage(page).want(t, http.StatusOK, "")
	tm.jon.pageFile(last).want(t, http.StatusOK, "")
	if n := tm.count(t, "SELECT count(*) FROM page_mentions"); n != 0 {
		t.Errorf("%d people are mentioned in an archived page", n)
	}
}

// lastWords stores what somebody has typed before a text could only be read, as the collab service does.
func (tm team) lastWords(t *testing.T, of map[string]any, user string, blocks ...object) {
	t.Helper()
	stored := tm.internal(t, http.MethodGet, of, "", nil).want(t, http.StatusOK, "").body
	tm.internal(t, http.MethodPut, of, "", object{
		"version": stored["version"], "first": false, "schema_version": schema, "state": stored["state"], "content": blocks, "user_ids": []string{user},
	}).want(t, http.StatusOK, "")
}

// E10-REQ-10
func TestDocs(t *testing.T) {
	t.Parallel()
	tm, _ := startPages(t)
	tm.rafi.createProject("OPS")
	tm.rafi.createProject("SEC", object{"visibility": "private"})
	one, two := tm.maya.createPage("One"), tm.jon.createPageIn("OPS", "Two", nil)
	three := tm.maya.createPageIn("WEB", "Three", one)
	secret := tm.rafi.createPageIn("SEC", "Secret", nil)
	gone := tm.jon.createPage("Gone")
	for _, page := range []map[string]any{three, gone, one, two} {
		tm.jon.post(pagePath(page)+"/visit", nil).want(t, http.StatusNoContent, "")
		tm.exec(t, "UPDATE page_visits SET opened_at = opened_at - interval '1 hour'")
	}
	tm.jon.post(pagePath(secret)+"/visit", nil).want(t, http.StatusNotFound, "not_found")
	tm.jon.archivePage(gone)
	tm.jon.writeText(one, 1, block("paragraph", "New")).want(t, http.StatusOK, "") // the latest change

	first := tm.jon.get(docs+"?limit=2").want(t, http.StatusOK, "")
	rest := tm.jon.get(docs+"?limit=2&cursor="+first.body["next_cursor"].(string)).want(t, http.StatusOK, "")
	if got := fields(first.items(t), "title") + " | " + fields(rest.items(t), "title"); got != "One Three | Two" || first.body["total"] != 3.0 || rest.body["next_cursor"] != nil {
		t.Errorf("listed %s, %v", got, first.body)
	}
	if got := fields(list(first.body["recent"]), "title"); got != "Two One Three" || len(list(rest.body["recent"])) != 0 {
		t.Errorf("recently opened: %s", got)
	}
	doc := rest.items(t)[0]
	if doc["project"].(map[string]any)["name"] != "Project OPS" || doc["author"].(map[string]any)["name"] != "Jon" || doc["edited_at"] == nil {
		t.Errorf("listed %v", doc)
	}
	// Another visit within a minute writes nothing, and nobody else sees one.
	tm.jon.post(pagePath(three)+"/visit", nil).want(t, http.StatusNoContent, "")
	at := tm.text(t, "SELECT max(opened_at)::text FROM page_visits")
	tm.jon.post(pagePath(three)+"/visit", nil).want(t, http.StatusNoContent, "")
	if again := tm.text(t, "SELECT max(opened_at)::text FROM page_visits"); again != at {
		t.Errorf("visited at %s and %s", at, again)
	}
	if got := tm.jon.get(docs).body["recent"]; fields(list(got), "title") != "Three Two One" {
		t.Errorf("recently opened: %v", got)
	}
	// Going back to a page puts it on top, however soon that is.
	tm.jon.post(pagePath(two)+"/visit", nil).want(t, http.StatusNoContent, "")
	tm.jon.post(pagePath(three)+"/visit", nil).want(t, http.StatusNoContent, "")
	tm.jon.post(pagePath(two)+"/visit", nil).want(t, http.StatusNoContent, "")
	if got := tm.jon.get(docs).body["recent"]; fields(list(got), "title") != "Two Three One" {
		t.Errorf("recently opened after going back: %v", got)
	}
	if got := tm.maya.get(docs).body["recent"]; len(list(got)) != 0 {
		t.Errorf("Maya has opened %v", got)
	}
	if got := tm.ben.get(docs).want(t, http.StatusOK, ""); got.body["total"] != 0.0 || len(got.items(t)) != 0 {
		t.Errorf("a guest sees %v", got.body)
	}
	if got := tm.rafi.get(docs).body["total"]; got != 4.0 {
		t.Errorf("Rafi has %v documents, want 4", got)
	}
	tm.rafi.post(projects+"/OPS/archive", nil).want(t, http.StatusNoContent, "")
	if got := tm.jon.get(docs); got.body["total"] != 2.0 || fields(list(got.body["recent"]), "title") != "Three One" {
		t.Errorf("without the archived project: %v", got.body)
	}
	tm.jon.get(docs+"?cursor=x").want(t, http.StatusBadRequest, "invalid_cursor")
}

// E10-REQ-14: every page that is not archived is in the export, in Markdown and JSON.
func TestExportHasPages(t *testing.T) {
	t.Parallel()
	tm, _ := startPages(t)
	tm.rafi.createProject("OPS")
	item := tm.maya.createItem("WEB", "Empty state")
	page := tm.maya.createPage("Colors / tokens")
	shot := tm.maya.pageImage(page, "dark mode.png")
	cell := func(text string) object {
		return object{"type": "tableCell", "content": []object{{"type": "text", "text": text, "styles": object{}}}, "props": object{"textColor": "default", "backgroundColor": "default", "textAlignment": "left", "colspan": 1, "rowspan": 1}}
	}
	table := object{"id": "t", "type": "table", "props": object{"textColor": "default"}, "children": []object{}, "content": object{
		"type": "tableContent", "columnWidths": []any{nil, nil}, "headerRows": 1,
		"rows": []object{{"cells": []object{cell("Token"), cell("Value")}}, {"cells": []object{cell("accent"), cell("#3B82F6")}}},
	}}
	tm.maya.writeText(page, 1, paragraph(mentionOf(tm.id(t, "jon@company.com")), object{"type": "text", "text": " see ", "styles": object{}}, linkTo(item)), table, imageOf(shot)).want(t, http.StatusOK, "")
	for _, title := range []string{"Notes", "notes", "Notes (2)", "", "..", strings.Repeat("é", 255), strings.Repeat("é", 255)} {
		tm.maya.createPageIn("WEB", title, page)
	}
	tm.jon.createPageIn("OPS", "Notes", nil)
	tm.maya.archivePage(tm.maya.createPage("Away"))

	files := unzip(t, tm.rafi.get(filePath(tm.export(t, "completed"))).want(t, http.StatusOK, "").raw)
	var names []string
	unique := map[string]bool{}
	for name := range files {
		if strings.HasPrefix(name, "pages/") {
			names = append(names, name)
			unique[strings.ToLower(name)] = true
		}
		if len(name) > 255 {
			t.Errorf("%q is too long", name)
		}
	}
	slices.Sort(names)
	if want := 2 * tm.count(t, "SELECT count(*) FROM pages WHERE archived_at IS NULL"); len(names) != want || len(unique) != want {
		t.Errorf("%d files for pages, want %d: %q", len(names), want, names)
	}
	for _, name := range []string{"WEB/Notes", "WEB/notes (2)", "WEB/Notes (2) (2)", "WEB/Untitled", "WEB/file", "OPS/Notes"} {
		if files["pages/"+name+".md"] == "" || files["pages/"+name+".json"] == "" {
			t.Errorf("no %s in %q", name, names)
		}
	}
	path := fmt.Sprintf("files/%s/dark mode.png", shot["id"])
	want := fmt.Sprintf("# Colors / tokens\n\n@Jon see WEB-1 Empty state\n\n| Token | Value |\n| --- | --- |\n| accent | #3B82F6 |\n\n![dark mode.png](<../../files/%s/dark%%20mode.png>)\n", shot["id"])
	if got := files["pages/WEB/Colors - tokens.md"]; got != want {
		t.Errorf("the page is\n%s\nwant\n%s", got, want)
	}
	if files[path] != string(pngOf(4, 3)) {
		t.Errorf("%s is not there", path)
	}
	var stored map[string]any
	if err := json.Unmarshal([]byte(files["pages/WEB/notes (2).json"]), &stored); err != nil || stored["title"] != "notes" || stored["parent_id"] != page["id"] || stored["project"] != "Project WEB" {
		t.Errorf("the JSON is %v, %v", stored, err)
	}
	if text := files["README.txt"]; !strings.Contains(text, "pages/ - THE PAGES OF EACH PROJECT") || !strings.Contains(text, "files/ - WHAT PEOPLE HAVE UPLOADED") {
		t.Errorf("README.txt says %s", text)
	}
}
