package main

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// find searches for words and returns the answer.
func (c *client) find(words string) map[string]any {
	c.t.Helper()
	return c.get(workItems+"/search?limit=20&search="+url.QueryEscape(words)).want(c.t, http.StatusOK, "").body
}

// found returns the hits as "CODE place", and "+" if there are more.
func (c *client) found(words string) string {
	c.t.Helper()
	body := c.find(words)
	var hits []string
	for _, item := range list(body["items"]) {
		hits = append(hits, fmt.Sprintf("%s %s", item["code"], item["found_in"]))
	}
	if body["has_more"] == true {
		hits = append(hits, "+")
	}
	return strings.Join(hits, ", ")
}

// marked returns a text with the matches in brackets.
func marked(text any, matches any) string {
	units := utf16.Encode([]rune(text.(string)))
	var out strings.Builder
	at := 0
	for _, m := range list(matches) {
		start, end := int(m["start"].(float64)), int(m["end"].(float64))
		out.WriteString(string(utf16.Decode(units[at:start])) + "[" + string(utf16.Decode(units[start:end])) + "]")
		at = end
	}
	return out.String() + string(utf16.Decode(units[at:]))
}

func (c *client) excerpts(words string) string {
	c.t.Helper()
	var texts []string
	for _, item := range list(c.find(words)["items"]) {
		line := marked(item["title"], item["title_matches"])
		if e, ok := item["excerpt"].(map[string]any); ok {
			line += " | " + marked(e["text"], e["matches"])
		}
		texts = append(texts, line)
	}
	return strings.Join(texts, "\n")
}

// E09-REQ-01, 03 and 08
func TestSearchFindsWords(t *testing.T) {
	t.Parallel()
	tm, _ := startCollab(t)
	tm.rafi.createProject("WEB")
	inComment := tm.rafi.createItem("WEB", "Talk")
	inDescription := tm.rafi.createItem("WEB", "Plan")
	inTitle := tm.rafi.createItem("WEB", "Onboarding Empty STATE")
	spread := tm.rafi.createItem("WEB", "State of things")
	tm.rafi.createItem("WEB", "Something with a state")
	maya := tm.id(t, "maya@company.com")
	tm.jon.comment(inComment, "Hi <@"+maya+">,\nplease show an empty\n\nstate until it is done").want(t, http.StatusCreated, "")
	tm.jon.write(inDescription, 0, block("heading", "Rules", object{"level": 2}), block("paragraph", "An empty state says what to do")).want(t, http.StatusOK, "")
	tm.jon.comment(spread, "It is empty 🎉 today").want(t, http.StatusCreated, "")

	wantText(t, "the title counts most", tm.jon.found("empty state"), "WEB-3 title, WEB-4 comment, WEB-2 description, WEB-1 comment")
	wantText(t, "all words must occur", tm.jon.found("empty state onboarding zebra"), "")
	wantText(t, "in any order and case", tm.jon.found("STATE  onboarding"), "WEB-3 title")
	wantText(t, "the beginning of a word", tm.jon.found("empt onb"), "WEB-3 title")
	wantText(t, "not the end of one", tm.jon.found("mpty"), "")
	wantText(t, "where the words are", tm.jon.excerpts("empty sta"), strings.Join([]string{
		"Onboarding [Empty] [STA]TE",
		"[Sta]te of things | It is [empty] 🎉 today",
		"Plan | Rules An [empty] [sta]te says what to do",
		"Talk | …@Maya, please show an [empty] [sta]te until it is done",
	}, "\n"))
	wantText(t, "someone in a mention", tm.jon.found(maya), "")

	wantText(t, "one letter", tm.jon.found("e"), "")
	wantText(t, "two letters", tm.jon.found("em"), "WEB-3 title, WEB-2 description, WEB-4 comment, WEB-1 comment")

	// The search sees each change at once, and forgets what was there before.
	entry := tm.jon.get(itemPath(inComment) + "/activity?show=comments").items(t)[0]
	path := comments + "/" + entry["id"].(string)
	for _, change := range []struct {
		name, before, after, hit string
		save                     func() response
	}{
		{"title", "onboarding", "welcome", "WEB-3 title", func() response {
			return tm.rafi.patch(itemPath(inTitle), object{"version": 1, "title": "Welcome page"})
		}},
		{"description", "rules", "nothing see", "WEB-2 description", func() response {
			return tm.jon.write(inDescription, 1, block("paragraph", "Nothing to see"))
		}},
		{"comment", "until done", "blank", "WEB-1 comment", func() response {
			return tm.jon.patch(path, object{"version": 1, "body": "A blank page"})
		}},
	} {
		wantText(t, "the "+change.name+" before", tm.jon.found(change.before), change.hit)
		change.save().want(t, http.StatusOK, "")
		saved := time.Now()
		wantText(t, "the new "+change.name, tm.jon.found(change.after), change.hit)
		if took := time.Since(saved); took > 2*time.Second {
			t.Errorf("the new %s was found after %s", change.name, took)
		}
		wantText(t, "the old "+change.name, tm.jon.found(change.before), "")
	}
	tm.jon.delete(path).want(t, http.StatusNoContent, "")
	wantText(t, "a deleted comment", tm.jon.found("blank"), "")
}

// E09-REQ-01
func TestSearchFindsWordsInSeveralPlaces(t *testing.T) {
	t.Parallel()
	tm, _ := startCollab(t)
	tm.rafi.createProject("WEB")
	tm.rafi.createItem("WEB", "First")
	fill := func(from, to int, title, description string) {
		t.Helper()
		tm.exec(t, `INSERT INTO work_items (id, workspace_id, project_id, number, title, status_id, rank)
			SELECT gen_random_uuid(), workspace_id, project_id, n, $3, status_id, rank FROM work_items, generate_series($1::int, $2::int) n WHERE number = 1`, from, to, title)
		tm.exec(t, `INSERT INTO documents (id, workspace_id, owner_type, owner_id, seed, content, plain_text)
			SELECT gen_random_uuid(), workspace_id, 'work_item', id, '[]', '[]', $3 FROM work_items WHERE number BETWEEN $1 AND $2`, from, to, description)
		tm.exec(t, "UPDATE work_items w SET document_id = d.id FROM documents d WHERE d.owner_id = w.id AND w.document_id IS NULL")
		tm.exec(t, "UPDATE projects SET next_number = $1", to+1)
	}

	// More descriptions with all words than anyone asks for do not hide a title with one of them.
	fill(2, 60, "Other", "An invoice for the laptop")
	better := tm.rafi.createItem("WEB", "Laptop")
	tm.rafi.write(better, 0, block("paragraph", "Where is the invoice?")).want(t, http.StatusOK, "")
	if got := tm.jon.found("invoice laptop"); !strings.HasPrefix(got, "WEB-61 description, ") || !strings.HasSuffix(got, ", +") {
		t.Errorf("the words in title and description: %s", got)
	}

	// A rare word is looked up, however short it is and however common the others are.
	fill(62, 1300, "Customers reported a problem", "Nothing")
	rare := tm.rafi.createItem("WEB", "Customers reported a problem")
	tm.rafi.comment(rare, "It is the QX7").want(t, http.StatusCreated, "")
	wantText(t, "a rare short word", tm.jon.found("customers reported problem QX7"), "WEB-1301 comment")
}

// E09-REQ-01
func TestSearchTakesAnyText(t *testing.T) {
	t.Parallel()
	tm, _ := startCollab(t)
	tm.rafi.createProject("WEB")
	tm.rafi.createItem("WEB", `100% "of" a & b <b>bold</b> login/logout don't héllo it's:*`)
	for _, words := range []string{`"of"`, "a & b", "<b>bold", "b:*", "100%", "logout", "don't", "HÉLLO", "it's:*", `\ of`, "(login | nothing)"[:7], "!bold", "a <-> b", "of:A"[:3]} {
		if got := tm.jon.found(words); got != "WEB-1 title" {
			t.Errorf("%q finds %q", words, got)
		}
	}
	for _, words := range []string{"%%", "&|!", ":*", "''", `\\`, "   ", "<->", "🎉🎉", "nothing & bold", strings.Repeat("x", 1000), strings.Repeat("ab ", 333), strings.Repeat("é", 1000)} {
		if got := tm.jon.found(words); got != "" {
			t.Errorf("%q finds %q", words, got)
		}
	}
	wantText(t, "HTML stays text", tm.jon.excerpts("bold"), `100% "of" a & b <b>[bold]</b> login/logout don't héllo it's:*`)
	tm.jon.get(workItems+"/search?search="+strings.Repeat("x", 1001)).want(t, http.StatusUnprocessableEntity, "validation_failed")
	tm.jon.get(workItems+"/search?search=a%00b").want(t, http.StatusUnprocessableEntity, "validation_failed")
	tm.jon.get(workItems+"/search?search=").want(t, http.StatusUnprocessableEntity, "validation_failed")

	// The longest texts can be saved. What comes after the first 200,000 characters is not found.
	item := tm.rafi.createItem("WEB", "Long")
	tm.rafi.write(item, 0, block("paragraph", "Short")).want(t, http.StatusOK, "")
	var different strings.Builder
	for n := 0; different.Len() < 199_000; n++ {
		fmt.Fprintf(&different, "%x ", 0x100000+n*7919)
	}
	tm.exec(t, "UPDATE documents SET plain_text = $2 WHERE owner_id::text = $1", item["id"], "beginning "+different.String()+strings.Repeat("漢字 ", 700_000)+" afterwards")
	wantText(t, "in the first part", tm.jon.found("beginning"), "WEB-2 description")
	wantText(t, "in the last part", tm.jon.found("afterwards"), "")
}

// E09-REQ-02 and 03
func TestSearchFindsCodes(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	web := tm.rafi.createProject("WEB")
	tm.rafi.createProject("OPS")
	for n := range 12 {
		tm.rafi.createItem("WEB", fmt.Sprintf("Step %d", n+1))
	}
	tm.rafi.createItem("OPS", "Like WEB-12, but later")
	tm.rafi.createItem("OPS", "Top 12 wishes")
	wantText(t, "the code first", tm.jon.found("WEB-12"), "WEB-12 code, OPS-1 title")
	wantText(t, "in lower case", tm.jon.found(" web-12 "), "WEB-12 code, OPS-1 title")
	wantText(t, "the beginning of a code", tm.jon.found("web-1"), "WEB-1 code, WEB-12 code, WEB-11 code, WEB-10 code, OPS-1 title")
	wantText(t, "a number", tm.jon.found("12"), "WEB-12 code, OPS-2 title, OPS-1 title")
	wantText(t, "one digit", tm.jon.found("2"), "OPS-2 code, WEB-2 code")
	wantText(t, "no such number", tm.jon.found("999999999"), "")
	wantText(t, "a huge number", tm.jon.found("web-9999999999999999999"), "")
	wantText(t, "a code that nobody has", tm.jon.found("zzz-1"), "")
	wantText(t, "every code of a project", tm.jon.get(workItems + "/search?limit=2&search=ops-").items(t)[1]["code"].(string), "OPS-1")

	tm.rafi.patch(webProject, object{"version": web["version"], "identifier": "SITE"}).want(t, http.StatusOK, "")
	wantText(t, "a code from before", tm.jon.found("web-12"), "SITE-12 code, OPS-1 title")

	page := tm.jon.get(workItems+"/search?limit=5&search=step").want(t, http.StatusOK, "")
	if len(page.items(t)) != 5 || page.body["has_more"] != true {
		t.Errorf("a page of 5 is %v", page.body)
	}
	if page := tm.jon.find("step"); page["has_more"] != false || len(list(page["items"])) != 12 {
		t.Errorf("a page of 20 is %v", page)
	}
}

// E09-REQ-04
func TestSearchHidesWhatThePersonMayNotSee(t *testing.T) {
	t.Parallel()
	tm, _ := startCollab(t)
	tm.rafi.createProject("WEB")
	shared := tm.rafi.createProject("API")
	tm.rafi.createProject("SEC", object{"visibility": "private"})
	var items []map[string]any
	for _, project := range []string{"WEB", "API", "SEC"} {
		item := tm.rafi.createItem(project, "Budget "+project)
		tm.rafi.comment(item, "zebra").want(t, http.StatusCreated, "")
		tm.rafi.write(item, 0, block("paragraph", "giraffe")).want(t, http.StatusOK, "")
		items = append(items, item)
	}
	refs := func(c *client) string {
		c.t.Helper()
		query := "?id=" + uuid.NewString()
		for _, item := range items {
			query += "," + item["id"].(string)
		}
		return fields(c.get(workItems+"/refs"+query).want(t, http.StatusOK, "").items(t), "code")
	}
	check := func(who string, c *client, codes ...string) {
		t.Helper()
		for words, place := range map[string]string{"budget": "title", "giraffe": "description", "zebra": "comment"} {
			var want []string
			for _, code := range codes {
				want = append(want, code+" "+place)
			}
			wantText(t, who+" searches for "+words, c.found(words), strings.Join(want, ", "))
		}
		for _, code := range []string{"SEC-1", "WEB-1", "API-1"} {
			want := ""
			for _, visible := range codes {
				if visible == code {
					want = code + " code"
				}
			}
			wantText(t, who+" searches for "+code, c.found(code), want)
		}
	}
	tm.rafi.put(projects+"/API/members/"+tm.id(t, "ben@agency.co"), nil).want(t, http.StatusNoContent, "")
	check("the owner", tm.rafi, "SEC-1", "API-1", "WEB-1")
	check("a member", tm.jon, "API-1", "WEB-1")
	check("a guest", tm.ben, "API-1")
	wantText(t, "names for the owner", refs(tm.rafi), "WEB-1 API-1 SEC-1")
	wantText(t, "names for a guest", refs(tm.ben), "API-1")
	tm.ben.get(workItems+"/search?search=budget&project="+shared["id"].(string)).want(t, http.StatusOK, "")

	// Nothing from here is found in another workspace, not even by the same person.
	tm.rafi.post("/api/v1/workspaces", object{"name": "Other", "slug": "other"}).want(t, http.StatusCreated, "")
	other := tm.rafi.get("/api/v1/workspaces/other/work-items/search?search=budget").want(t, http.StatusOK, "")
	if len(other.items(t)) != 0 || other.body["has_more"] != false {
		t.Errorf("the other workspace finds %v", other.body)
	}
	tm.jon.get("/api/v1/workspaces/other/work-items/search?search=budget").want(t, http.StatusNotFound, "not_found")

	tm.rafi.archive(items[0]["id"].(string))
	check("an archived work item", tm.jon, "API-1")
	wantText(t, "names without the archived one", refs(tm.jon), "API-1")
	tm.rafi.restore(items[0]["id"].(string))
	check("a restored work item", tm.jon, "API-1", "WEB-1")
	tm.exec(t, "UPDATE projects SET archived_at = now() WHERE identifier = 'WEB'")
	check("an archived project", tm.jon, "API-1")

	// The function itself, with every way to ask for too much (INV-1).
	call := func(workspace string, all bool, only []string) (n int) {
		t.Helper()
		err := pgx.BeginFunc(t.Context(), tm.owner, func(tx pgx.Tx) error {
			if _, err := tx.Exec(t.Context(), "SELECT set_config('app.workspace_id', $1, true)", workspace); err != nil {
				return err
			}
			return tx.QueryRow(t.Context(), "SELECT count(*) FROM search_work_items('budget', $1, $2::text[]::uuid[], 50)", all, only).Scan(&n)
		})
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	acmeID, otherID := tm.text(t, "SELECT id::text FROM workspaces WHERE slug = 'acme'"), tm.text(t, "SELECT id::text FROM workspaces WHERE slug = 'other'")
	api := shared["id"].(string)
	for name, got := range map[string][2]int{
		"everything":                    {call(acmeID, true, []string{}), 2},
		"one project":                   {call(acmeID, false, []string{api}), 1},
		"no project":                    {call(acmeID, false, []string{}), 0},
		"projects that are NULL":        {call(acmeID, false, nil), 0},
		"no workspace":                  {call("", true, []string{api}), 0},
		"a project of another":          {call(otherID, false, []string{api}), 0},
		"everything in an empty one":    {call(otherID, true, []string{api}), 0},
		"a workspace that nobody knows": {call(uuid.NewString(), true, []string{api}), 0},
	} {
		if got[0] != got[1] {
			t.Errorf("%s: %d hits, want %d", name, got[0], got[1])
		}
	}
}

// E09-REQ-05: `make load` measures it with 100,000 work items.
func TestSearchUsesItsIndexes(t *testing.T) {
	t.Parallel()
	tm, _ := startCollab(t)
	tm.rafi.createProject("WEB")
	item := tm.rafi.createItem("WEB", "Fix the header")
	tm.rafi.write(item, 0, block("paragraph", "It is broken")).want(t, http.StatusOK, "")
	tm.rafi.comment(item, "Since when?").want(t, http.StatusCreated, "")
	// With a handful of rows it does not matter how PostgreSQL finds them.
	tm.exec(t, `INSERT INTO work_items (id, workspace_id, project_id, number, title, status_id, rank)
		SELECT gen_random_uuid(), workspace_id, project_id, 1 + n, 'Other', status_id, rank FROM work_items, generate_series(1, 5000) n`)
	tm.exec(t, `INSERT INTO documents (id, workspace_id, owner_type, owner_id, seed, content, plain_text)
		SELECT gen_random_uuid(), workspace_id, 'work_item', id, '[]', '[]', 'Something else' FROM work_items WHERE number > 1`)
	tm.exec(t, "INSERT INTO work_item_comments (id, workspace_id, work_item_id, body) SELECT gen_random_uuid(), workspace_id, id, 'Something else' FROM work_items")
	tm.exec(t, "ANALYZE work_items, documents, work_item_comments")
	err := pgx.BeginFunc(t.Context(), tm.owner, func(tx pgx.Tx) error {
		if _, err := tx.Exec(t.Context(), "SELECT set_config('app.workspace_id', (SELECT id::text FROM workspaces), true)"); err != nil {
			return err
		}
		before := scans(t, tx)
		var hits int
		if err := tx.QueryRow(t.Context(), "SELECT count(*) FROM search_work_items('header broken since', true, '{}', 21)").Scan(&hits); err != nil {
			return err
		}
		after := scans(t, tx)
		if hits != 1 {
			t.Errorf("%d hits", hits)
		}
		for name, n := range after {
			if used := n > before[name]; used != strings.HasSuffix(name, "_search_idx") {
				t.Errorf("%s was read: %v", name, used)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// scans returns how often this transaction read each search index, and each table as a whole.
func scans(t *testing.T, tx pgx.Tx) map[string]int64 {
	t.Helper()
	names := map[string]int64{}
	rows, _ := tx.Query(t.Context(), `SELECT name, pg_stat_get_xact_numscans(name::regclass) FROM unnest(ARRAY[
		'work_items', 'documents', 'work_item_comments', 'work_items_search_idx', 'documents_search_idx', 'work_item_comments_search_idx']) name`)
	var name string
	var n int64
	if _, err := pgx.ForEachRow(rows, []any{&name, &n}, func() error { names[name] = n; return nil }); err != nil {
		t.Fatal(err)
	}
	return names
}
