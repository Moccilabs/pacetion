package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
)

// fromBefore gives a work item a description as the version before stored it: nobody has opened it for
// editing together.
func (tm team) fromBefore(t *testing.T, item map[string]any, blocks any) {
	t.Helper()
	encoded, err := json.Marshal(blocks)
	if err != nil {
		t.Fatal(err)
	}
	tm.exec(t, "UPDATE documents SET seed = $2, content = $2, state = NULL, version = 3, updated_at = now() - interval '9 days' WHERE owner_id = $1", item["id"], string(encoded))
}

// asStored returns everything about the descriptions that opening them must not change.
func (tm team) asStored(t *testing.T) string {
	t.Helper()
	return tm.text(t, `SELECT concat_ws(' ', (SELECT md5(string_agg(concat_ws(' ', d.owner_id, d.content, d.seed, d.plain_text, d.version, d.schema_version, d.updated_at, d.updated_by), ',' ORDER BY d.owner_id)) FROM documents d),
		(SELECT md5(string_agg(w::text, ',' ORDER BY w.id)) FROM work_items w), (SELECT count(*) FROM events), (SELECT count(*) FROM notifications))`)
}

// E10-REQ-11, INV-5: 1,000 descriptions from before say the same after somebody has opened them. What may differ is
// written at sameForm in packages/editor-schema/convert.ts.
func TestDescriptionsFromBefore(t *testing.T) {
	t.Parallel()
	tm, _ := startPages(t)
	count := 1000
	if testing.Short() {
		count = 60
	}
	raw, err := exec.CommandContext(t.Context(), "node", "--no-warnings", "../../packages/editor-schema/samples/random.ts", fmt.Sprint(count)).Output()
	if err != nil {
		t.Fatal(err)
	}
	var examples [][]any
	if err := json.Unmarshal(raw, &examples); err != nil || len(examples) != count {
		t.Fatal(len(examples), err)
	}
	items := make([]map[string]any, count)
	each := func(do func(n int)) {
		t.Helper()
		var wg sync.WaitGroup
		for worker := range 4 {
			wg.Go(func() {
				for n := worker; n < count; n += 4 {
					do(n)
				}
			})
		}
		wg.Wait()
	}
	each(func(n int) {
		items[n] = tm.rafi.createItem("WEB", fmt.Sprint("Example ", n), object{"description": "Replaced below"})
		tm.fromBefore(t, items[n], examples[n])
	})
	before := tm.asStored(t)
	content := func(n int) string {
		return tm.maya.get(documentPath(items[n])).want(t, http.StatusOK, "").raw
	}
	read := make([]string, count)
	each(func(n int) { read[n] = content(n) })

	// Somebody opens the first ones and closes them at once. The API opens all of them, and has nothing to change.
	browser := startBrowser(t)
	for n := range 40 {
		opened := browser.open(tm.maya, items[n], schema)
		opened.want(object{"status": "online", "isLoaded": true, "isSaved": true})
		opened.do("close", nil)
	}
	each(func(n int) {
		saved := tm.jon.put(documentPath(items[n]), object{"version": 3, "schema_version": schema, "content": examples[n]}).want(t, http.StatusOK, "").body
		if saved["version"] != 3.0 {
			t.Errorf("description %d says something else after it was opened", n)
		}
	})
	if n := tm.count(t, "SELECT count(*) FROM documents WHERE state IS NOT NULL"); n != count {
		t.Errorf("%d of %d descriptions were opened", n, count)
	}
	if after := tm.asStored(t); after != before {
		t.Errorf("opening changed %s to %s", before, after)
	}
	each(func(n int) {
		if content(n) != read[n] {
			t.Errorf("the copy of description %d has changed", n)
		}
	})
}

// E10-REQ-11: the first state is made once, and everybody who opens the description shares it.
func TestTwoPeopleOpenADescriptionForTheFirstTime(t *testing.T) {
	t.Parallel()
	tm, _ := startPages(t)
	item := tm.rafi.createItem("WEB", "Header", object{"description": "Line one"})
	browser := startBrowser(t)
	maya, jon := browser.open(tm.maya, item, schema), browser.open(tm.jon, item, schema)
	maya.wantText("Line one")
	jon.wantText("Line one")
	maya.typeText(" by Maya")
	jon.want(object{"text": "Line one by Maya"})
	jon.typeText(" and Jon")
	maya.wantText("Line one by Maya and Jon")
	jon.want(object{"isSaved": true})
	if got := tm.rafi.textOf(item); got != "Line one by Maya and Jon" {
		t.Errorf("the copy has %q", got)
	}
	if n := tm.count(t, "SELECT count(*) FROM documents WHERE seed::text LIKE '%Line one%' AND seed::text NOT LIKE '%Maya%'"); n != 1 {
		t.Error("what editing started from has changed")
	}

	// One that nobody has written yet begins the same way, and is version 0 until then.
	empty := tm.rafi.createItem("WEB", "Empty")
	maya, jon = browser.open(tm.maya, empty, schema), browser.open(tm.jon, empty, schema)
	maya.want(online)
	jon.want(online)
	if got := tm.rafi.get(documentPath(empty)).want(t, http.StatusOK, "").body; got["version"] != 0.0 || got["updated_at"] != nil {
		t.Errorf("nobody has written anything: %v", got)
	}
	maya.typeText("First")
	jon.want(object{"text": "First"})
	maya.want(object{"isSaved": true})
	if n := tm.count(t, "SELECT count(*) FROM documents d JOIN work_items w ON w.document_id = d.id WHERE d.plain_text = 'First' AND w.version = 1"); n != 1 {
		t.Error("the work item does not know its description")
	}
}

// E10-REQ-11, INV-5: what no editor can show can be read, and nobody writes over it.
func TestADescriptionThatCannotBeOpened(t *testing.T) {
	t.Parallel()
	tm, collab := startPages(t)
	item := tm.rafi.createItem("WEB", "Table", object{"description": "Replaced below"})
	cell := object{"type": "tableCell", "content": []object{{"type": "text", "text": "Tall", "styles": object{}}}, "props": object{"textColor": "default", "backgroundColor": "default", "textAlignment": "left", "colspan": 1, "rowspan": 3}}
	tm.fromBefore(t, item, []object{{"id": "t", "type": "table", "props": object{"textColor": "default"}, "children": []object{}, "content": object{"type": "tableContent", "columnWidths": []any{}, "rows": []object{{"cells": []object{cell}}}}}})
	before := tm.asStored(t)
	startBrowser(t).open(tm.maya, item, schema).want(object{"status": "unreadable", "isLoaded": false})
	tm.maya.write(item, 3, block("paragraph", "New")).want(t, http.StatusConflict, "document_unreadable")
	if got := tm.maya.get(documentPath(item)).want(t, http.StatusOK, ""); !strings.Contains(got.raw, "Tall") {
		t.Errorf("read %s", got.raw)
	}
	if after := tm.asStored(t); after != before {
		t.Error("something has changed")
	}
	if n := tm.count(t, "SELECT count(*) FROM documents WHERE state IS NOT NULL"); n != 0 {
		t.Error("a state is stored")
	}
	if !strings.Contains(collab.log.String(), "cannot be opened for editing") || strings.Contains(collab.log.String(), "Tall") {
		t.Errorf("the log says %s", collab.log)
	}
}

// INV-5: what no editor can show does not take the place of a text either, and the answer says why.
func TestANewContentThatCannotBeShown(t *testing.T) {
	t.Parallel()
	tm, _ := startPages(t)
	item := tm.rafi.createItem("WEB", "Table", object{"description": "Before"})
	tm.maya.write(item, 1, block("paragraph", "Now")).want(t, http.StatusOK, "")
	cell := func(colspan, rowspan int) object {
		return object{"type": "tableCell", "content": []object{}, "props": object{"textColor": "default", "backgroundColor": "default", "textAlignment": "left", "colspan": colspan, "rowspan": rowspan}}
	}
	state := "SELECT md5(concat_ws(' ', encode(state, 'hex'), content, version)) FROM documents"
	before := tm.text(t, state)
	for name, rows := range map[string][]object{
		"overlapping": {{"cells": []object{cell(1, 1), cell(1, 2)}}, {"cells": []object{cell(2, 1)}}},
		"too tall":    {{"cells": []object{cell(1, 3)}}},
	} {
		table := object{"id": "t", "type": "table", "props": object{"textColor": "default"}, "children": []object{}, "content": object{"type": "tableContent", "columnWidths": []any{}, "rows": rows}}
		r := tm.maya.write(item, 2, table)
		r.wantProblem(t, "body.content")
		if !strings.Contains(r.raw, "cannot be shown in the editor") {
			t.Errorf("%s: the answer is %s", name, r.raw)
		}
		if after := tm.text(t, state); after != before {
			t.Errorf("%s: something has changed", name)
		}
	}
}

// E10-REQ-11: new work items start with what editing begins with, also while the service is down.
func TestNewDescriptionsWhileTheServiceIsDown(t *testing.T) {
	t.Parallel()
	tm, collab := startPages(t)
	collab.kill()
	item := tm.maya.createItem("WEB", "New", object{"description": "One\n\nThree"})
	if got := tm.jon.textOf(item); got != "One\n\nThree" {
		t.Errorf("text = %q", got)
	}
	if n := tm.count(t, "SELECT count(*) FROM documents WHERE state IS NULL AND seed = content"); n != 1 {
		t.Error("it does not start with a seed")
	}
	collab.start()
	opened := openPage(t, tm.jon, item)
	opened.wantText("One\n\nThree")
}

// E10-REQ-12: whoever has a description open sees what somebody writes through the API, which goes by versions
// (INV-5). One that was never opened changes the same way.
func TestChangingADescriptionThroughTheAPI(t *testing.T) {
	t.Parallel()
	tm, _ := startPages(t)
	item := tm.rafi.createItem("WEB", "Header", object{"description": "As it was"})
	jon := openPage(t, tm.jon, item)
	tm.maya.write(item, 1, block("paragraph", "By the API")).want(t, http.StatusOK, "")
	jon.want(object{"text": "By the API"})
	jon.typeText(", and Jon")
	jon.want(object{"isSaved": true})
	refused := tm.maya.write(item, 2, block("paragraph", "Late")).want(t, http.StatusConflict, "version_conflict").body["current"].(map[string]any)
	if refused["version"] != 3.0 || !strings.Contains(fmt.Sprint(refused["content"]), "By the API, and Jon") {
		t.Errorf("current = %v", refused)
	}
	jon.wantText("By the API, and Jon")

	other := tm.rafi.createItem("WEB", "Never opened", object{"description": "As it was"})
	tm.maya.write(other, 1, block("paragraph", "New")).want(t, http.StatusOK, "")
	if n := tm.count(t, "SELECT count(*) FROM documents WHERE owner_id = $1 AND version = 2 AND seed::text LIKE '%As it was%' AND content::text LIKE '%New%' AND state IS NOT NULL", other["id"]); n != 1 {
		t.Error("the change did not go through the service")
	}
}

// E10-REQ-12, INV-1: nobody writes in what they may only read, and whoever loses access loses the text.
func TestAccessToDescriptions(t *testing.T) {
	t.Parallel()
	tm, _ := startPages(t)
	tm.rafi.put(webProject+"/members/"+tm.id(t, "ben@agency.co"), nil).want(t, http.StatusNoContent, "")
	item := tm.rafi.createItem("WEB", "Header", object{"description": "Read me"})
	browser := startBrowser(t)
	ben, jon := browser.open(tm.ben, item, schema), browser.open(tm.jon, item, schema)
	ben.want(object{"text": "Read me", "canWrite": true})
	jon.want(online)

	tm.rafi.delete(webProject+"/members/"+tm.id(t, "ben@agency.co")).want(t, http.StatusNoContent, "")
	ben.want(object{"status": "ended"})
	tm.ben.post(documentPath(item)+"/open", object{"schema_version": schema}).want(t, http.StatusNotFound, "not_found")
	tm.ben.write(item, 1, block("paragraph", "Mine")).want(t, http.StatusNotFound, "not_found")

	// An archived work item can be read until it is gone for good.
	tm.rafi.archive(item["id"].(string))
	jon.want(object{"canWrite": false, "status": "online"})
	jon.typeText("!")
	tm.jon.write(item, 1, block("paragraph", "Mine")).want(t, http.StatusConflict, "read_only")
	if got := tm.jon.post(documentPath(item)+"/open", object{"schema_version": schema}).want(t, http.StatusOK, "").body["mode"]; got != "read" {
		t.Errorf("mode = %v", got)
	}
	if got := tm.maya.textOf(item); got != "Read me" {
		t.Errorf("text = %q", got)
	}
	tm.rafi.post(webProject+"/archive", nil).want(t, http.StatusNoContent, "")
	jon.want(object{"status": "ended"})
	tm.jon.write(item, 1, block("paragraph", "Mine")).want(t, http.StatusNotFound, "not_found")
}

// E10-REQ-12: one entry in the history for each person and 10 minutes, and the search knows a text within
// 2 seconds after it was stored.
func TestHistoryAndSearchOfDescriptions(t *testing.T) {
	t.Parallel()
	tm, _ := startPages(t)
	item := tm.rafi.createItem("WEB", "Header")
	maya, jon := openPage(t, tm.maya, item), openPage(t, tm.jon, item)
	for _, word := range []string{"zebra", " giraffe", " okapi"} {
		maya.typeText(word)
		maya.want(object{"isSaved": true})
		jon.typeText(".")
		jon.want(object{"isSaved": true})
	}
	saved := time.Now()
	for tm.jon.found("okapi") != "WEB-1 description" {
		if time.Since(saved) > 2*time.Second {
			t.Fatal("the search does not know the text")
		}
		time.Sleep(50 * time.Millisecond)
	}
	history := strings.Split(tm.rafi.activity(item, "show=history"), "\n")
	slices.Sort(history)
	wantText(t, "history", strings.Join(history, "\n"), "Jon document.updated\nMaya document.updated\nRafi work_item.created")
	tm.exec(t, "UPDATE events SET created_at = created_at - INTERVAL '11 minutes'")
	maya.typeText("!")
	maya.want(object{"isSaved": true})
	if got := strings.Count(tm.rafi.activity(item, "show=history"), "Maya document.updated"); got != 2 {
		t.Errorf("%d entries, want another one after 10 minutes", got)
	}
}

// E10-REQ-12: a mention in a description tells the person once, in the inbox, by email and in Slack.
func TestMentionsInDescriptions(t *testing.T) {
	t.Parallel()
	mailer := &fakeMailer{}
	s, option := fakeSlack(t)
	s.team, _ = startPages(t, option, withSMTP)
	s.startWorker(t, mailer)
	s.connect(t, s.rafi, botToken)
	jon, ben := s.id(t, "jon@company.com"), s.id(t, "ben@agency.co")
	item := s.rafi.createItem("WEB", "Header")
	first := mentionOf(jon)
	s.maya.write(item, 0, paragraph(first), paragraph(mentionOf(ben), mentionOf(s.id(t, "maya@company.com")), mentionOf(uuid.NewString()))).want(t, http.StatusOK, "")
	want := "jon: Maya mentioned you in a description / WEB-1 Header"
	s.wantSent(t, want)
	s.jon.wantCounts(1, 1, 0, 1)
	got := s.jon.notifications("")[0]
	if got["reason"] != "mention" || got["in_description"] != true || got["comment"] != nil || got["work_item"].(map[string]any)["code"] != "WEB-1" {
		t.Errorf("told %v", got)
	}
	s.deliver(t)
	if m := mailer.one(t, "jon@company.com", "1 unread notification in Acme"); !strings.Contains(m.Text, "Maya mentioned you in a description\nWEB-1 Header\n") {
		t.Errorf("the email says\n%s", m.Text)
	}

	// The same one in another version of the text is no news, and neither is the event a second time.
	s.maya.write(item, 1, paragraph(), paragraph(first), block("paragraph", "More")).want(t, http.StatusOK, "")
	s.settle(t)
	s.repeat(t, "work_item.mentioned")
	s.jon.wantCounts(1, 1, 0, 1)
	s.ben.wantCounts(0, 0, 0, 0)
	s.maya.wantCounts(0, 0, 0, 0)
	s.wantSent(t, want)

	// What stood in a description before somebody opened it for the first time is no news either.
	old := s.rafi.createItem("WEB", "Old", object{"description": "Replaced below"})
	there := mentionOf(jon)
	s.fromBefore(t, old, []object{paragraph(there)})
	s.priya.write(old, 3, paragraph(there), block("paragraph", "More")).want(t, http.StatusOK, "")
	s.settle(t)
	s.jon.wantCounts(1, 1, 0, 1)
	if n := s.count(t, "SELECT count(*) FROM work_item_mentions WHERE user_id = $1", jon); n != 2 {
		t.Errorf("%d mentions are remembered", n)
	}
	// Whoever has left keeps the name in the texts that mentioned them.
	s.rafi.remove(s.rafi.member("jon@company.com")).want(t, http.StatusNoContent, "")
	if people := list(s.maya.references(old, "user="+jon)["people"]); len(people) != 1 || people[0]["name"] != "Jon" || people[0]["has_access"] != false {
		t.Errorf("people = %v", people)
	}
}

func (c *client) attached(file map[string]any) response {
	c.t.Helper()
	return c.get(acme + "/attachments/" + file["id"].(string) + "/file")
}

// E10-REQ-12: an image in a description is an attachment of the work item. Copied into another text by somebody
// who sees it, it belongs there, too, and outlives the first one.
func TestImagesInDescriptions(t *testing.T) {
	t.Parallel()
	tm, _ := startPages(t)
	tm.rafi.createProject("SEC", object{"visibility": "private"})
	secret, item := tm.rafi.createItem("SEC", "Plan"), tm.maya.createItem("WEB", "Header")
	shot := tm.maya.attach(item, "shot.png", string(pngOf(4, 3))).want(t, http.StatusCreated, "").body
	tm.maya.write(item, 0, imageOf(shot)).want(t, http.StatusOK, "")
	tm.jon.attached(shot).want(t, http.StatusOK, "")
	tm.ben.attached(shot).want(t, http.StatusNotFound, "not_found")
	if n := tm.count(t, "SELECT count(*) FROM work_item_images"); n != 0 {
		t.Errorf("%d copies of an attachment", n)
	}

	// Writing the ID of a hidden image somewhere shows it to nobody.
	hidden := tm.rafi.attach(secret, "plan.png", string(pngOf(5, 5))).want(t, http.StatusCreated, "").body
	tm.jon.write(item, 1, imageOf(shot), imageOf(hidden)).want(t, http.StatusOK, "")
	tm.jon.attached(hidden).want(t, http.StatusNotFound, "not_found")
	// Somebody who sees it, and writes next to it, has not put it there.
	tm.rafi.write(item, 2, imageOf(shot), imageOf(hidden), block("paragraph", "Look")).want(t, http.StatusOK, "")
	tm.jon.attached(hidden).want(t, http.StatusNotFound, "not_found")
	tm.rafi.write(item, 3, imageOf(shot)).want(t, http.StatusOK, "")
	tm.rafi.write(item, 4, imageOf(shot), imageOf(hidden)).want(t, http.StatusOK, "")
	tm.jon.attached(hidden).want(t, http.StatusOK, "")
	if got := tm.jon.files(item); got != "shot.png" {
		t.Errorf("attachments = %q", got)
	}

	// Between a description and a page it works in both directions.
	page := tm.maya.createPage("Goals")
	drawn := tm.maya.pageImage(page, "drawn.png")
	tm.maya.writeText(page, 1, imageOf(drawn), imageOf(shot)).want(t, http.StatusOK, "")
	tm.jon.pageFile(shot).want(t, http.StatusOK, "")
	tm.maya.write(item, 5, imageOf(shot), imageOf(hidden), imageOf(drawn)).want(t, http.StatusOK, "")
	tm.jon.attached(drawn).want(t, http.StatusOK, "")

	// Whoever deletes the attachment takes it away from this work item, and not from the page.
	tm.maya.delete(acme+"/attachments/"+shot["id"].(string)).want(t, http.StatusNoContent, "")
	tm.jon.attached(shot).want(t, http.StatusNotFound, "not_found")
	tm.jon.pageFile(shot).want(t, http.StatusOK, "")
	// The text still has it, and writing next to it does not bring it back.
	tm.maya.write(item, 6, imageOf(shot), imageOf(hidden), imageOf(drawn), block("paragraph", "More")).want(t, http.StatusOK, "")
	tm.jon.attached(shot).want(t, http.StatusNotFound, "not_found")
	tm.rafi.delete(acme+"/attachments/"+hidden["id"].(string)).want(t, http.StatusNoContent, "")
	tm.jon.attached(hidden).want(t, http.StatusOK, "")

	// An archived work item keeps its images as long as it can come back.
	tm.rafi.archive(item["id"].(string))
	tm.jon.attached(drawn).want(t, http.StatusOK, "")
	wantStored(t, tm.onDisk, 3)
	// The last words before that bring their images, and tell nobody.
	last := tm.maya.pageImage(page, "last.png")
	tm.lastWords(t, item, tm.id(t, "maya@company.com"), imageOf(drawn), imageOf(last), paragraph(mentionOf(tm.id(t, "jon@company.com"))))
	tm.jon.attached(last).want(t, http.StatusOK, "")
	if n := tm.count(t, "SELECT count(*) FROM work_item_mentions"); n != 0 {
		t.Errorf("%d people are mentioned in an archived work item", n)
	}

	// With the last text that has it, the content goes.
	tm.exec(t, "DELETE FROM work_items WHERE id = $1", item["id"])
	tm.jon.attached(hidden).want(t, http.StatusNotFound, "not_found")
	tm.jon.pageFile(drawn).want(t, http.StatusOK, "")
	tm.exec(t, "UPDATE files SET created_at = created_at - interval '2 days'")
	for _, job := range []string{"storage.tend_all", "storage.tend", "storage.remove"} {
		tm.work(t, nil, job)
	}
	wantStored(t, tm.onDisk, 3)
}
