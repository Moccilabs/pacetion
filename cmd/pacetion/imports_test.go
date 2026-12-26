package main

import (
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

const imports = acme + "/imports"

func (c *client) upload(base, project, name, content string) response {
	c.t.Helper()
	req, err := http.NewRequestWithContext(c.t.Context(), http.MethodPost,
		c.url+base+"/projects/"+project+"/imports?file_name="+url.QueryEscape(name), strings.NewReader(content))
	if err != nil {
		c.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "text/csv")
	return c.send(req)
}

// draft uploads a file into the project WEB.
func (c *client) draft(content string) *draft {
	c.t.Helper()
	r := c.upload(acme, "WEB", "tasks.csv", content).want(c.t, http.StatusCreated, "")
	return &draft{c: c, path: imports + "/" + r.body["id"].(string), body: r.body}
}

// draft is an import as its last answer showed it.
type draft struct {
	c    *client
	path string
	body map[string]any
}

func (d *draft) mapping() map[string]any { return d.body["mapping"].(map[string]any) }

func (d *draft) missing() string { return joined(d.mapping()["missing"]) }

func (d *draft) fields() string {
	var fields []any
	for _, column := range list(d.mapping()["columns"]) {
		fields = append(fields, column["field"])
	}
	return joined(fields)
}

// choose replaces the mapping. The fields stay as they are unless the change has some.
func (d *draft) choose(change object) *draft {
	d.c.t.Helper()
	body := object{"version": d.body["version"], "fields": strings.Split(d.fields(), ",")}
	for name, value := range change {
		body[name] = value
	}
	d.body = d.c.put(d.path+"/mapping", body).want(d.c.t, http.StatusOK, "").body
	return d
}

func (d *draft) preview() map[string]any {
	d.c.t.Helper()
	return d.c.get(d.path+"/preview").want(d.c.t, http.StatusOK, "").body
}

// problems returns every row that would be left out as "41: message (value)".
func (d *draft) problems() string {
	d.c.t.Helper()
	return problemsOf(d.c.get(d.path+"/problems?limit=100").want(d.c.t, http.StatusOK, "").body)
}

func problemsOf(body map[string]any) string {
	var lines []string
	for _, row := range list(body["items"]) {
		for _, p := range list(row["problems"]) {
			lines = append(lines, fmt.Sprintf("%v: %v (%v)", row["row"], p["message"], p["value"]))
		}
	}
	return strings.Join(lines, "\n")
}

func (d *draft) start() *draft {
	d.c.t.Helper()
	preview := d.preview()
	d.body = d.c.post(d.path+"/start", object{"version": preview["version"], "basis": preview["basis"]}).want(d.c.t, http.StatusAccepted, "").body
	return d
}

// wait returns the import once it is in the state.
func (d *draft) wait(state string) map[string]any {
	d.c.t.Helper()
	for deadline := time.Now().Add(90 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		body := d.c.get(d.path).want(d.c.t, http.StatusOK, "").body
		if body["state"] == state {
			return body
		}
		if time.Now().After(deadline) {
			d.c.t.Fatalf("the import is %v", body)
		}
	}
}

func list(value any) (items []map[string]any) {
	for _, item := range value.([]any) {
		items = append(items, item.(map[string]any))
	}
	return items
}

func joined(value any) string {
	var texts []string
	for _, item := range value.([]any) {
		texts = append(texts, fmt.Sprint(item))
	}
	return strings.Join(texts, ",")
}

func readCSV(t *testing.T, content string, comma rune) [][]string {
	t.Helper()
	r := csv.NewReader(strings.NewReader(strings.TrimPrefix(content, "\uFEFF")))
	r.Comma, r.FieldsPerRecord = comma, -1
	rows, err := r.ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

// The "Verify" line of the story: 130 rows, 2 of them broken, and one person without an account.
func spreadsheet() string {
	var b strings.Builder
	b.WriteString("\uFEFFTask;State;Owner;Due;Tags\r\n")
	for n := 2; n <= 131; n++ {
		title, owner, due, tag := fmt.Sprintf("Task %d", n), "priya@company.com", "12/01/2027", "Design"
		switch {
		case n == 41:
			due = "next friday"
		case n == 77:
			title = ""
		case n%20 == 0:
			owner = "Budi"
		case n == 5:
			due, tag = "31/01/2027", "Frontend, Legal"
		}
		fmt.Fprintf(&b, "%s;To do;%s;%s;%s\r\n", title, owner, due, tag)
	}
	return b.String()
}

// E03-REQ-01, E03-REQ-03 to E03-REQ-08, E03-REQ-10, E03-REQ-11
func TestImportASpreadsheet(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB", object{"lead_id": tm.id(t, "maya@company.com")})
	tm.rafi.createItem("WEB", "Was here before")
	backlog := tm.rafi.status(webProject, "Backlog")["id"]

	// Maya leads the project and is no admin, so she may import but not manage labels.
	d := tm.maya.draft(spreadsheet())
	if d.body["state"] != "draft" || d.body["row_count"] != 130.0 || d.fields() != "title,status,assignee,due_date,labels" || d.missing() != "statuses" ||
		d.mapping()["date_order"] != "day_first" || d.mapping()["people_total"] != 2.0 || d.mapping()["people_matched"] != 1.0 {
		t.Fatalf("draft %v", d.body)
	}
	tm.maya.get(d.path+"/preview").want(t, http.StatusConflict, "import_mapping_incomplete")
	d.choose(object{"statuses": []object{{"value": "to do", "status_id": backlog}}})
	preview := d.preview()
	if preview["create_count"] != 128.0 || preview["problem_count"] != 2.0 || joined(preview["new_labels"]) != "Design,Frontend,Legal" || len(list(preview["items"])) != 5 {
		t.Errorf("preview %v", preview)
	}
	if kept := list(preview["kept_names"]); len(kept) != 1 || kept[0]["name"] != "Budi" || kept[0]["rows"] != 6.0 {
		t.Errorf("kept names %v", kept)
	}
	if first := list(preview["items"])[0]; first["title"] != "Task 2" || first["due_date"] != "2027-01-12" || first["status"] != "Backlog" || first["row"] != 2.0 {
		t.Errorf("the first item is %v", first)
	}
	if got, want := d.problems(), "41: The due date is not a date (next friday)\n77: The title is empty ()"; got != want {
		t.Errorf("problems\n%s\nwant\n%s", got, want)
	}
	if n := tm.count(t, "SELECT count(*) FROM work_items") + tm.count(t, "SELECT count(*) FROM labels"); n != 1 {
		t.Errorf("the preview created something: %d", n)
	}
	if items := tm.maya.get(imports).want(t, http.StatusOK, "").items(t); len(items) != 0 {
		t.Errorf("a draft is in the history: %v", items)
	}

	d.start()
	if d.body["state"] != "running" || d.body["mapping"] != nil {
		t.Errorf("started %v", d.body)
	}
	// The order of the answers of a double click does not matter.
	tm.maya.post(d.path+"/start", object{"version": d.body["version"], "basis": preview["basis"]}).want(t, http.StatusAccepted, "")
	tm.maya.get(d.path+"/left-out-rows").want(t, http.StatusConflict, "import_not_finished")
	tm.startWorker(t, nil)
	done := d.wait("completed")
	if done["created_count"] != 128.0 || done["left_out_count"] != 2.0 || done["label_count"] != 3.0 || done["text_name_count"] != 1.0 || done["can_download"] != true {
		t.Errorf("finished as %v", done)
	}

	// The items are like any others: codes, events, labels.
	items := tm.jon.get(webProject+"/work-items?sort=manual&limit=100").want(t, http.StatusOK, "").items(t)
	if items[0]["code"] != "WEB-1" || items[1]["code"] != "WEB-2" || items[1]["title"] != "Task 2" || items[99]["title"] != "Task 102" {
		t.Errorf("the list starts with %v", items[:2])
	}
	if personID(items[1], "assignee") != tm.id(t, "priya@company.com") || items[1]["assignee_text"] != nil || personID(items[1], "created_by") != tm.id(t, "maya@company.com") {
		t.Errorf("the first item is %v", items[1])
	}
	budis := items[19]
	if budis["title"] != "Task 20" || budis["assignee"] != nil || budis["assignee_text"] != "Budi" {
		t.Errorf("Budi's item is %v", budis)
	}
	id := strings.TrimPrefix(d.path, imports+"/")
	if n := tm.count(t, `SELECT count(DISTINCT subject_id) FROM events WHERE type = 'work_item.created' AND import_id::text = $1
		AND subject_id IN (SELECT id FROM work_items)`, id); n != 128 {
		t.Errorf("%d events of new items, want 128", n)
	}
	if n := tm.count(t, "SELECT count(*) FROM events WHERE type = 'label.created' AND import_id::text = $1", id); n != 3 {
		t.Errorf("%d events of new labels, want 3", n)
	}
	for _, kind := range []string{"import.started", "import.completed"} {
		tm.wantEvent(t, kind, id)
	}
	if next := tm.jon.createItem("WEB", "After"); next["code"] != "WEB-130" {
		t.Errorf("the next code is %v", next["code"])
	}

	// E03-REQ-05: choosing someone replaces the name. So does leaving it to nobody.
	path := workItems + "/" + budis["id"].(string)
	changed := tm.jon.patch(path, object{"version": 1, "assignee_id": tm.id(t, "jon@company.com")}).want(t, http.StatusOK, "").body
	if changed["assignee_text"] != nil || personID(changed, "assignee") != tm.id(t, "jon@company.com") {
		t.Errorf("assigned %v", changed)
	}
	if got := tm.jon.patch(path, object{"version": 2, "assignee_id": nil}).want(t, http.StatusOK, "").body; got["assignee_text"] != nil || got["assignee"] != nil {
		t.Errorf("the name came back: %v", got)
	}
	other := workItems + "/" + items[39]["id"].(string)
	if got := tm.jon.patch(other, object{"version": 1, "priority": "low"}).want(t, http.StatusOK, "").body; got["assignee_text"] != "Budi" {
		t.Errorf("another change removed the name: %v", got)
	}
	tm.jon.patch(other, object{"version": 2, "assignee_id": nil}).want(t, http.StatusOK, "")
	tm.maya.patch(other, object{"version": 1, "assignee_id": tm.id(t, "maya@company.com")}).want(t, http.StatusConflict, "version_conflict")

	// The download has the original columns and can be imported again.
	r := tm.maya.get(d.path+"/left-out-rows").want(t, http.StatusOK, "")
	if h := r.header; !strings.HasPrefix(h.Get("Content-Type"), "text/csv") || h.Get("Content-Disposition") != "attachment; filename=tasks-left-out.csv" {
		t.Errorf("headers %v", h)
	}
	rows := readCSV(t, r.raw, ';')
	if len(rows) != 3 || !slices.Equal(rows[0], []string{"Task", "State", "Owner", "Due", "Tags", "Import problem"}) ||
		!slices.Equal(rows[1], []string{"Task 41", "To do", "priya@company.com", "next friday", "Design", "The due date is not a date"}) || rows[2][5] != "The title is empty" {
		t.Errorf("the download is %q", rows)
	}
	again := tm.maya.draft(strings.ReplaceAll(r.raw, "next friday", "2027-02-01"))
	if again.fields() != "title,status,assignee,due_date,labels," || again.body["row_count"] != 2.0 {
		t.Errorf("imported again as %v", again.body)
	}

	history := tm.priya.get(imports).want(t, http.StatusOK, "").items(t)
	if len(history) != 1 || history[0]["file_name"] != "tasks.csv" || history[0]["created_count"] != 128.0 || history[0]["left_out_count"] != 2.0 ||
		history[0]["state"] != "completed" || history[0]["started_by"].(map[string]any)["user_id"] != tm.id(t, "maya@company.com") ||
		history[0]["project"].(map[string]any)["identifier"] != "WEB" || history[0]["finished_at"] == nil {
		t.Errorf("history %v", history)
	}
}

// E03-REQ-02: refused with a reason, and nothing is stored.
func TestImportRefusesBadFiles(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	for name, tc := range map[string]struct{ content, code string }{
		"binary":     {"\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR", "import_not_csv"},
		"11 MB":      {"Title\n" + strings.Repeat("0123456789\n", 1<<20), "import_file_too_large"},
		"Latin-1":    {"Title\nK\xf6ln", "import_not_utf8"},
		"long":       {"Title\n" + strings.Repeat("a\n", 10_001), "import_too_many_rows"},
		"no rows":    {"Title,Status\n", "import_no_rows"},
		"no name":    {"Title,\na,b\n", "import_column_without_name"},
		"twice":      {"Title,title\na,b\n", "import_column_twice"},
		"empty":      {"", "import_file_empty"},
		"open quote": {"Title\n\"a\n", "import_quotes"},
	} {
		if r := tm.rafi.upload(acme, "WEB", "x.csv", tc.content); r.status != http.StatusUnprocessableEntity || r.code() != tc.code || r.body["detail"] == "" {
			t.Errorf("%s: %d %s", name, r.status, r.raw)
		}
	}
	if n := tm.count(t, "SELECT count(*) FROM imports") + tm.count(t, "SELECT count(*) FROM import_rows"); n != 0 {
		t.Errorf("%d rows are stored", n)
	}
	// Close to the limits, it works.
	content := "Title,Description\n" + strings.Repeat("a,"+strings.Repeat("b", 1000)+"\n", 10_000)
	if d := tm.rafi.draft(content); d.body["row_count"] != 10_000.0 || d.preview()["create_count"] != 10_000.0 {
		t.Errorf("a large file is %v", d.body)
	}
	// Other operations still accept no more than 1 MB.
	tm.rafi.post(webProject+"/work-items", object{"title": "x", "description": strings.Repeat("a", 2<<20)}).want(t, http.StatusRequestEntityTooLarge, "request_too_large")
}

// E03-REQ-01: owners, admins and the lead. INV-1: whoever may not see an import gets a 404.
func TestWhoMayImport(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	maya := tm.id(t, "maya@company.com")
	tm.rafi.createProject("WEB", object{"lead_id": maya})
	tm.rafi.createProject("OPS")
	tm.rafi.createProject("SEC", object{"visibility": "private"})
	tm.rafi.put(webProject+"/members/"+tm.id(t, "ben@agency.co"), nil).want(t, http.StatusNoContent, "")
	const file = "Title\nx\n"
	for _, c := range []*client{tm.rafi, tm.priya, tm.maya} {
		c.upload(acme, "WEB", "x.csv", file).want(t, http.StatusCreated, "")
	}
	// The reason why the file is bad is not for them either.
	tm.jon.upload(acme, "WEB", "x.csv", "").want(t, http.StatusForbidden, "forbidden")
	tm.ben.upload(acme, "WEB", "x.csv", file).want(t, http.StatusForbidden, "forbidden")
	tm.maya.upload(acme, "OPS", "x.csv", file).want(t, http.StatusForbidden, "forbidden")
	tm.ben.upload(acme, "OPS", "x.csv", file).want(t, http.StatusNotFound, "not_found")
	tm.jon.upload(acme, "SEC", "x.csv", file).want(t, http.StatusNotFound, "not_found")

	eve := tm.addUser(t, "eve@example.com")
	const beta = "/api/v1/workspaces/beta"
	eve.post("/api/v1/workspaces", object{"name": "Beta", "slug": "beta"}).want(t, http.StatusCreated, "")
	eve.post(beta+"/projects", object{"name": "Own", "identifier": "OWN"}).want(t, http.StatusCreated, "")

	d := tm.rafi.draft(file)
	id := strings.TrimPrefix(d.path, imports+"/")
	finished := tm.rafi.draft(file).start()
	ops := tm.rafi.upload(acme, "OPS", "ops.csv", file).want(t, http.StatusCreated, "").body
	preview := tm.rafi.get(imports+"/"+ops["id"].(string)+"/preview").want(t, http.StatusOK, "").body
	tm.rafi.post(imports+"/"+ops["id"].(string)+"/start", object{"version": 1, "basis": preview["basis"]}).want(t, http.StatusAccepted, "")
	tm.work(t, nil, "integration.import_batch")
	calls := []struct {
		method, path string
		body         any
	}{
		{http.MethodGet, "", nil}, {http.MethodGet, "/preview", nil}, {http.MethodGet, "/problems", nil}, {http.MethodGet, "/left-out-rows", nil},
		{http.MethodPut, "/mapping", object{"version": 1, "fields": []string{""}}}, {http.MethodPost, "/start", object{"version": 1, "basis": "x"}},
	}
	for _, who := range []struct {
		name string
		c    *client
		base string
	}{{"another workspace", eve, beta}, {"another workspace, in Acme", eve, acme}, {"a member", tm.jon, acme}, {"a guest", tm.ben, acme}} {
		for _, call := range calls {
			for _, which := range []string{id, strings.TrimPrefix(finished.path, imports+"/"), uuid.NewString()} {
				if r := who.c.do(call.method, who.base+"/imports/"+which+call.path, call.body); r.status != http.StatusNotFound || r.code() != "not_found" {
					t.Errorf("%s: %s %s = %d %s", who.name, call.method, call.path, r.status, r.raw)
				}
			}
		}
	}
	eve.upload(acme, "WEB", "x.csv", file).want(t, http.StatusNotFound, "not_found")
	eve.upload(beta, "WEB", "x.csv", file).want(t, http.StatusNotFound, "not_found")
	eve.get(acme+"/imports").want(t, http.StatusNotFound, "not_found")

	// E03-REQ-11: a lead sees the imports of their projects, owners and admins see all.
	for _, tc := range []struct {
		c    *client
		path string
		want int
	}{{tm.rafi, imports, 2}, {tm.priya, imports, 2}, {tm.maya, imports, 1}, {tm.jon, imports, 0}, {tm.ben, imports, 0}, {eve, beta + "/imports", 0}} {
		if got := tc.c.get(tc.path).want(t, http.StatusOK, "").items(t); len(got) != tc.want {
			t.Errorf("%s has %d imports, want %d", tc.path, len(got), tc.want)
		}
	}
	if err := tm.app.db.InGlobal(t.Context(), func(tx pgx.Tx) error {
		for _, table := range []string{"imports", "import_rows"} {
			var n int
			if err := tx.QueryRow(t.Context(), "SELECT count(*) FROM "+table).Scan(&n); err != nil {
				return err
			}
			if n != 0 {
				t.Errorf("the app role sees %d rows of %s without a workspace", n, table)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// An archived project hides its imports.
	tm.rafi.post(webProject+"/archive", nil).want(t, http.StatusNoContent, "")
	for _, call := range calls {
		tm.rafi.do(call.method, d.path+call.path, call.body).want(t, http.StatusNotFound, "not_found")
	}
	if got := tm.rafi.get(imports).items(t); len(got) != 1 {
		t.Errorf("%d imports after archiving, want 1", len(got))
	}
}

// E03-REQ-03, E03-REQ-04
func TestImportMapping(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	working := tm.rafi.status(webProject, "Working on")["id"]
	d := tm.rafi.draft("Nama;Judul;Prioritas;Penanggung Jawab;Tenggat;Status;Kategori;Tags;Estimasi;Deskripsi;Kota\n" +
		"x;Satu;tinggi;;;working ON;A;B;3;Teks;Solo\ny;Dua;P1;;;;;;;;\nz;Tiga;;;;QA;;;;;\n")
	if want := ",title,priority,assignee,due_date,status,labels,labels,estimate,description,"; d.fields() != want {
		t.Errorf("suggested %s, want %s", d.fields(), want)
	}
	if sample := list(d.mapping()["columns"])[10]; sample["name"] != "Kota" || sample["sample"] != "Solo" {
		t.Errorf("the last column is %v", sample)
	}
	// The same name is suggested; the other value needs a decision; an empty one does not.
	statuses := list(d.mapping()["statuses"])
	if len(statuses) != 2 || statuses[0]["status_id"] != working || statuses[1]["value"] != "QA" || statuses[1]["status_id"] != nil || d.missing() != "statuses" {
		t.Errorf("statuses %v, missing %s", statuses, d.missing())
	}

	fields := strings.Split(d.fields(), ",")
	without := slices.Clone(fields)
	without[1] = ""
	if d.choose(object{"fields": without}).missing() != "title,statuses" {
		t.Errorf("missing %s without a title", d.missing())
	}
	twice := slices.Clone(fields)
	twice[0] = "title"
	tm.rafi.put(d.path+"/mapping", object{"version": 2, "fields": twice}).wantProblem(t, "body.fields[1]")
	tm.rafi.put(d.path+"/mapping", object{"version": 2, "fields": fields[1:]}).wantProblem(t, "body.fields")
	// INV-5
	tm.priya.put(d.path+"/mapping", object{"version": 1, "fields": fields}).want(t, http.StatusConflict, "version_conflict")
	tm.priya.post(d.path+"/start", object{"version": 1, "basis": "x"}).want(t, http.StatusConflict, "version_conflict")
	// A status of nobody's project is no choice.
	if d.choose(object{"fields": fields, "statuses": []object{{"value": "QA", "status_id": uuid.NewString()}}}).missing() != "statuses" {
		t.Error("accepted a status that does not exist")
	}
	d.choose(object{"statuses": []object{{"value": "qa", "status_id": working}}})
	items := list(d.preview()["items"])
	if d.missing() != "" || items[0]["status"] != "Working on" || items[1]["status"] != "Backlog" || items[2]["status"] != "Working on" || joined(items[0]["labels"]) != "A,B" {
		t.Errorf("items %v", items)
	}

	var many strings.Builder
	many.WriteString("Title,Status\n")
	for n := range 101 {
		fmt.Fprintf(&many, "x,%d\n", n)
	}
	if wrong := tm.rafi.draft(many.String()); wrong.missing() != "status_value" {
		t.Errorf("missing %s with 101 statuses", wrong.missing())
	}
}

// E03-REQ-05
func TestImportAssignees(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB", object{"visibility": "private"})
	jon, maya, priya := tm.id(t, "jon@company.com"), tm.id(t, "maya@company.com"), tm.id(t, "priya@company.com")
	for _, person := range []string{jon, maya} {
		tm.rafi.put(webProject+"/members/"+person, nil).want(t, http.StatusNoContent, "")
	}
	name := func(id, name string) { tm.exec(t, "UPDATE users SET name = $2 WHERE id::text = $1", id, name) }
	name(jon, "Alex Kim")
	name(maya, "Alex Kim")
	name(priya, "Priya Nair")
	name(tm.id(t, "ben@agency.co"), "Ben Outside")

	d := tm.rafi.draft("Title,Assignee\na,alex  KIM\nb,JON@company.com\nc,priya nair\nd,Ben Outside\ne,Budi\nf,\n")
	people := list(d.mapping()["people"])
	if d.missing() != "people" || len(people) != 3 || people[0]["decided"] != false || len(list(people[0]["candidates"])) != 2 ||
		list(people[0]["candidates"])[0]["email"] != "jon@company.com" || d.mapping()["people_total"] != 5.0 || d.mapping()["people_matched"] != 2.0 {
		t.Fatalf("missing %s, people %v", d.missing(), people)
	}
	tm.rafi.get(d.path+"/preview").want(t, http.StatusConflict, "import_mapping_incomplete")
	tm.rafi.post(d.path+"/start", object{"version": 1, "basis": "x"}).want(t, http.StatusConflict, "import_project_changed")

	d.choose(object{"people": []object{{"value": "Alex Kim", "user_id": maya}, {"value": "budi", "user_id": priya}}})
	var got []string
	for _, item := range list(d.preview()["items"]) {
		got = append(got, fmt.Sprint(personID(item, "assignee"), item["assignee_text"]))
	}
	if want := []string{maya + "<nil>", jon + "<nil>", priya + "<nil>", "<nil>Ben Outside", priya + "<nil>"}; !slices.Equal(got, want) {
		t.Errorf("assigned %v, want %v", got, want)
	}
	// "As text" is a decision too.
	d.choose(object{"people": []object{{"value": "Alex Kim", "user_id": nil}}})
	if first := list(d.preview()["items"])[0]; d.missing() != "" || first["assignee_text"] != "alex  KIM" {
		t.Errorf("kept as %v, missing %s", first, d.missing())
	}
}

// E03-REQ-05: more names need a decision than one answer shows.
func TestImportManyAmbiguousNames(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	tm.exec(t, `WITH twins AS (
			INSERT INTO users (id, name, email, password_hash)
			SELECT gen_random_uuid(), 'Twin ' || n, n || '@' || side || '.example', 'x' FROM generate_series(1, 101) n, unnest(ARRAY['a', 'b']) side
			RETURNING id)
		INSERT INTO memberships (id, workspace_id, user_id, role) SELECT gen_random_uuid(), (SELECT id FROM workspaces), id, 'member' FROM twins`)
	var file strings.Builder
	file.WriteString("Title,Assignee\n")
	for n := 1; n <= 101; n++ {
		fmt.Fprintf(&file, "x,Twin %d\n", n)
	}
	d := tm.rafi.draft(file.String())
	for _, undecided := range []int{100, 1} {
		var choices []object
		for _, person := range list(d.mapping()["people"]) {
			if person["decided"] == false {
				choices = append(choices, object{"value": person["value"], "user_id": list(person["candidates"])[0]["user_id"]})
			}
		}
		if len(choices) != undecided || d.missing() != "people" {
			t.Fatalf("%d names to decide, want %d; missing %s", len(choices), undecided, d.missing())
		}
		d.choose(object{"people": choices})
	}
	if preview := d.preview(); d.missing() != "" || d.mapping()["people_matched"] != 101.0 || preview["kept_name_count"] != 0.0 {
		t.Errorf("missing %s, preview %v", d.missing(), preview)
	}
}

// E03-REQ-06, and every other reason to leave a row out.
func TestImportProblems(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	tm.rafi.createLabel("type", "Bug")
	tm.rafi.createLabel("type", "Feature")
	d := tm.rafi.draft("Title,Due\na,04/01/2027\nb,05/01/2027\n")
	if d.missing() != "date_order" || d.mapping()["ask_date_order"] != true {
		t.Fatalf("missing %s", d.missing())
	}
	if first := list(d.choose(object{"date_order": "month_first"}).preview()["items"])[0]; first["due_date"] != "2027-04-01" {
		t.Errorf("read as %v", first)
	}
	if first := list(d.choose(object{"date_order": "day_first"}).preview()["items"])[0]; first["due_date"] != "2027-01-04" {
		t.Errorf("read as %v", first)
	}

	long := strings.Repeat("ä", 256)
	d = tm.rafi.draft("Title,Description,Priority,Estimate,Labels,Due,Assignee\n" +
		"ok,\"one\ntwo\",Highest,5.0,\"bug, New; new\",2027-01-31,\n" + // 2
		long + ",,,,,,\n" +
		"b,,soon,,,,\n" +
		"c,,,101,,,\n" +
		"d,,,1.5,,,\n" +
		"e,,,,\"Bug, feature\",,\n" +
		"f,,,,\"" + strings.Repeat("x", 41) + "\",,\n" +
		"g,,,,,2027-02-30,\n" +
		"h,,,,,,," + "extra\n" +
		"i,,,,,," + long + "\n" +
		"j," + strings.Repeat("d", 20_001) + ",,,,,\n" +
		",,,x,,,\n" +
		"\"two\nlines\",,,\"0,00\",,,\n" + // 14
		"k,,,\"1,000\",,,\n" +
		"l,,,1.000,,,\n" +
		"m,,,1e2,,,\n")
	shown := strings.Repeat("ä", 199) + "…"
	want := "3: The title is longer than 255 characters (" + shown + ")\n4: The priority is not known (soon)\n" +
		"5: The estimate is not a whole number from 0 to 100 (101)\n6: The estimate is not a whole number from 0 to 100 (1.5)\n" +
		"7: A work item has only one label of the group Type (Bug, feature)\n8: A label is longer than 40 characters (" + strings.Repeat("x", 41) + ")\n" +
		"9: The due date is not a date (2027-02-30)\n10: The row has more values than there are columns (extra)\n" +
		"11: The assignee is longer than 255 characters (" + shown + ")\n12: The description is longer than 20,000 characters (" + strings.Repeat("d", 199) + "…)\n" +
		"13: The title is empty ()\n13: The estimate is not a whole number from 0 to 100 (x)\n" +
		"15: The estimate is not a whole number from 0 to 100 (1,000)\n16: The estimate is not a whole number from 0 to 100 (1.000)\n" +
		"17: The estimate is not a whole number from 0 to 100 (1e2)"
	if got := d.problems(); got != want {
		t.Errorf("problems\n%s\nwant\n%s", got, want)
	}
	page := tm.rafi.get(d.path+"/problems?limit=2").want(t, http.StatusOK, "").body
	if next := tm.rafi.get(fmt.Sprintf("%s/problems?limit=100&after=%v", d.path, page["next_after"])).body; problemsOf(page)+"\n"+problemsOf(next) != want {
		t.Errorf("the pages are different: %v, %v", page, next)
	}
	if preview := d.preview(); preview["create_count"] != 2.0 || preview["problem_count"] != 14.0 || joined(preview["new_labels"]) != "New" {
		t.Errorf("preview %v", preview)
	}
	d.start()
	tm.work(t, nil, "integration.import_batch")
	if done := d.wait("completed"); done["created_count"] != 2.0 || done["left_out_count"] != 14.0 {
		t.Errorf("finished as %v", done)
	}
	items := tm.rafi.get(webProject + "/work-items?sort=manual").items(t)
	if items[0]["priority"] != "urgent" || items[0]["estimate"] != 5.0 || len(items[0]["label_ids"].([]any)) != 2 || items[1]["title"] != "two lines" || items[1]["estimate"] != 0.0 {
		t.Errorf("created %v", items)
	}
	if text := tm.text(t, "SELECT plain_text FROM documents"); text != "one\ntwo" {
		t.Errorf("the description is %q", text)
	}
	rows := readCSV(t, tm.rafi.get(d.path+"/left-out-rows").want(t, http.StatusOK, "").raw, ',')
	if len(rows) != 15 || rows[11][7] != "The title is empty; The estimate is not a whole number from 0 to 100" || rows[8][8] != "extra" {
		t.Errorf("the download is %q", rows)
	}

	none := tm.rafi.draft("Title\n \n")
	basis := none.preview()["basis"]
	tm.rafi.post(none.path+"/start", object{"version": 1, "basis": basis}).want(t, http.StatusConflict, "import_nothing_to_create")
}

// E03-REQ-10: a spreadsheet runs nothing from the file.
func TestLeftOutRowsAreSafe(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	d := tm.rafi.draft("Title,Due,Import problem\n\"=HYPERLINK(\"\"http://evil\"\",\"\"x\"\")\",+1,@x\nfine,,\n").start()
	tm.work(t, nil, "integration.import_batch")
	d.wait("completed")
	raw := tm.rafi.get(d.path+"/left-out-rows").want(t, http.StatusOK, "").raw
	rows := readCSV(t, raw, ',')
	if want := []string{`'=HYPERLINK("http://evil","x")`, "'+1", "'@x", "The due date is not a date"}; !slices.Equal(rows[1], want) || rows[0][3] != "Import problem (new)" {
		t.Errorf("rows %q", rows)
	}
	if again := tm.rafi.draft(raw); again.choose(object{"fields": []string{"title", "", "", ""}}).preview()["create_count"] != 1.0 ||
		list(again.preview()["items"])[0]["title"] != `=HYPERLINK("http://evil","x")` {
		t.Errorf("imported again as %v", again.preview())
	}

	// The rows are deleted a week later. The entry in the history stays.
	tm.exec(t, "UPDATE imports SET finished_at = finished_at - interval '8 days', updated_at = updated_at - interval '8 days'")
	tm.exec(t, "DELETE FROM river_job")
	tm.work(t, nil, "integration.import_upkeep")
	if n := tm.count(t, "SELECT count(*) FROM import_rows") + tm.count(t, "SELECT count(*) FROM imports WHERE state = 'draft'"); n != 0 {
		t.Errorf("%d rows and drafts are left", n)
	}
	tm.rafi.get(d.path+"/left-out-rows").want(t, http.StatusGone, "import_rows_deleted")
	if got := tm.rafi.get(d.path).want(t, http.StatusOK, "").body; got["can_download"] != false || got["left_out_count"] != 1.0 {
		t.Errorf("the entry is %v", got)
	}
}

// E03-REQ-07: what somebody confirms is what they have seen.
func TestProjectChangesAfterThePreview(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	const file = "Title,Status,Assignee\na,QA,maya@company.com\n"
	qa := func() string {
		return tm.rafi.post(webProject+"/statuses", object{"name": "QA", "category": "open", "color": "chart-1"}).want(t, http.StatusCreated, "").body["id"].(string)
	}
	first := qa()
	d := tm.rafi.draft(file)
	d.choose(object{"statuses": []object{{"value": "QA", "status_id": first}}})
	seen := d.preview()
	backlog := tm.rafi.status(webProject, "Backlog")["id"].(string)
	tm.rafi.delete(webProject+"/statuses/"+first+"?replacement="+backlog).want(t, http.StatusNoContent, "")
	confirm := func(p map[string]any) response {
		return tm.rafi.post(d.path+"/start", object{"version": p["version"], "basis": p["basis"]})
	}
	confirm(seen).want(t, http.StatusConflict, "import_project_changed")
	if d.body = tm.rafi.get(d.path).body; d.missing() != "statuses" {
		t.Errorf("missing %s", d.missing())
	}

	d.choose(object{"statuses": []object{{"value": "QA", "status_id": backlog}}})
	seen = d.preview()
	tm.rafi.remove(tm.rafi.member("maya@company.com")).want(t, http.StatusNoContent, "")
	confirm(seen).want(t, http.StatusConflict, "import_project_changed")
	if n := tm.count(t, "SELECT count(*) FROM work_items") + tm.count(t, "SELECT count(*) FROM river_job WHERE kind = 'integration.import_batch'"); n != 0 {
		t.Errorf("a refused import started: %d", n)
	}
	seen = d.preview()
	if seen["kept_name_count"] != 1.0 {
		t.Errorf("the preview is now %v", seen)
	}

	// E03-REQ-08: a double click starts one import.
	got := parallel(func() response { return confirm(seen) }, func() response { return confirm(seen) }, func() response { return confirm(seen) })
	if got[http.StatusAccepted] != 3 {
		t.Errorf("answers %v", got)
	}
	if n := tm.count(t, "SELECT count(*) FROM river_job WHERE kind = 'integration.import_batch'"); n != 1 {
		t.Errorf("%d jobs, want 1", n)
	}
	for path, body := range map[string]any{"/mapping": object{"version": 3, "fields": []string{"title", "", ""}}} {
		tm.rafi.put(d.path+path, body).want(t, http.StatusConflict, "import_started")
	}
	tm.rafi.get(d.path+"/preview").want(t, http.StatusConflict, "import_started")
	tm.work(t, nil, "integration.import_batch")
	if d.wait("completed"); tm.count(t, "SELECT count(*) FROM work_items") != 1 {
		t.Error("not exactly one work item")
	}
}

func largeFile(rows int) string {
	var b strings.Builder
	b.WriteString("Title,Labels,Assignee,Priority\n")
	for n := range rows {
		title := fmt.Sprintf("Row %d", n)
		if n%50 == 49 {
			title = ""
		}
		fmt.Fprintf(&b, "%s,\"L%d, all\",%s,high\n", title, n%7, []string{"Budi", "priya@company.com"}[n%2])
	}
	return b.String()
}

// wantAll checks that every row became exactly one work item or was left out.
func (tm team) wantAll(t *testing.T, done map[string]any, rows int) {
	t.Helper()
	left := rows / 50
	if done["created_count"] != float64(rows-left) || done["left_out_count"] != float64(left) || done["label_count"] != 8.0 {
		t.Errorf("finished as %v", done)
	}
	if n := tm.count(t, "SELECT count(*) FROM work_items WHERE title LIKE 'Row %'"); n != rows-left {
		t.Errorf("%d work items, want %d", n, rows-left)
	}
	if n := tm.count(t, "SELECT count(DISTINCT title) FROM work_items WHERE title LIKE 'Row %'"); n != rows-left {
		t.Errorf("%d different work items, want %d", n, rows-left)
	}
	if n := tm.count(t, "SELECT count(*) FROM work_items w WHERE title LIKE 'Row %' AND 2 <> (SELECT count(*) FROM work_item_labels l WHERE l.work_item_id = w.id)"); n != 0 {
		t.Errorf("%d work items do not have their two labels", n)
	}
	if n := tm.count(t, "SELECT count(*) FROM events WHERE type = 'work_item.created' AND import_id IS NOT NULL"); n != rows-left {
		t.Errorf("%d events, want %d", n, rows-left)
	}
}

// E03-REQ-09: a worker is stopped in the middle, again and again, and its job is handed to
// another one while it may still be running.
func TestInterruptedImport(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	d := tm.rafi.draft(largeFile(2000)).start()
	before := 0
	for range 4 {
		worker := tm.startWorker(t, nil)
		for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(5 * time.Millisecond) {
			if n := tm.count(t, "SELECT created_count FROM imports"); n > before {
				before = n
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("the import does not go on")
			}
		}
		if err := worker.StopAndCancel(context.Background()); err != nil {
			t.Fatal(err)
		}
		// Like a process that was killed: its job looks as if it was still running, until it is handed on.
		tm.exec(t, "UPDATE river_job SET state = 'available', attempt = 0, finalized_at = NULL, scheduled_at = now() WHERE kind = 'integration.import_batch' AND state <> 'completed'")
		if got, items := tm.count(t, "SELECT created_count FROM imports"), tm.count(t, "SELECT count(*) FROM work_items"); got != items || got >= 1960 {
			t.Fatalf("stopped with %d work items, and the import says %d", items, got)
		}
	}
	// One job too many, as after a rescue of a job that was only slow.
	args := fmt.Sprintf(`{"workspace_id": "%s", "import_id": "%s"}`, tm.text(t, "SELECT workspace_id::text FROM imports"), strings.TrimPrefix(d.path, imports+"/"))
	tm.exec(t, "INSERT INTO river_job (kind, args, max_attempts, queue, state) VALUES ('integration.import_batch', $1, 5, 'default', 'available')", args)
	tm.startWorker(t, nil)
	tm.startWorker(t, nil)
	tm.wantAll(t, d.wait("completed"), 2000)
}

// E03-REQ-09: after repeated failures it ends as failed, and still accounts for every row.
func TestFailedImport(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB", object{"lead_id": tm.id(t, "maya@company.com")})
	// Something nobody has thought of: the database refuses one row in the second batch.
	tm.exec(t, "ALTER TABLE work_items ADD CONSTRAINT surprise CHECK (title <> 'Row 150')")
	d := tm.maya.draft(largeFile(300)).start()
	worker := tm.startWorker(t, nil)
	for deadline := time.Now().Add(60 * time.Second); tm.count(t, "SELECT count(*) FROM imports WHERE state = 'running'") > 0; time.Sleep(50 * time.Millisecond) {
		// The attempts are minutes apart.
		tm.exec(t, "UPDATE river_job SET scheduled_at = now(), state = 'available' WHERE kind = 'integration.import_batch' AND state = 'retryable'")
		if time.Now().After(deadline) {
			t.Fatal("the import does not end")
		}
	}
	failed := d.wait("failed")
	if failed["failure"] != "internal" || failed["created_count"] != 98.0 || failed["left_out_count"] != 202.0 || failed["can_download"] != true {
		t.Errorf("failed as %v", failed)
	}
	if n := tm.count(t, "SELECT count(*) FROM work_items"); n != 98 {
		t.Errorf("%d work items, want 98", n)
	}
	tm.wantEvent(t, "import.failed", strings.TrimPrefix(d.path, imports+"/"))
	rows := readCSV(t, tm.maya.get(d.path+"/left-out-rows").want(t, http.StatusOK, "").raw, ',')
	if len(rows) != 203 || rows[1][4] != "The title is empty" || rows[202][4] != "The import stopped before this row" {
		t.Errorf("the download has %d rows, from %q to %q", len(rows), rows[1], rows[len(rows)-1])
	}
	_ = worker.StopAndCancel(context.Background())

	// Whoever may no longer import does not go on in the background.
	d = tm.maya.draft(largeFile(100)).start()
	tm.rafi.patch(webProject, object{"version": 1, "lead_id": nil}).want(t, http.StatusOK, "")
	d.c = tm.rafi
	worker = tm.startWorker(t, nil)
	if lost := d.wait("failed"); lost["failure"] != "access_lost" || lost["created_count"] != 0.0 || lost["left_out_count"] != 100.0 {
		t.Errorf("failed as %v", lost)
	}

}

// E03-REQ-09: after more than an hour without a server, an import goes on. Its job may still
// be there, or not.
func TestSilentImport(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]string{
		"with its job":    "UPDATE river_job SET state = 'running', attempt = 1, attempted_at = now() - interval '61 minutes' WHERE kind = 'integration.import_batch'",
		"without its job": "DELETE FROM river_job WHERE kind = 'integration.import_batch'",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			tm := startTeam(t)
			tm.rafi.createProject("WEB")
			d := tm.rafi.draft(largeFile(300)).start()
			tm.exec(t, change)
			tm.exec(t, "UPDATE imports SET updated_at = now() - interval '61 minutes'")
			tm.work(t, nil, "integration.import_upkeep")
			tm.startWorker(t, nil)
			tm.wantAll(t, d.wait("completed"), 300)
			// The job that was there has nothing left to do.
			tm.exec(t, "UPDATE river_job SET state = 'available' WHERE kind = 'integration.import_batch' AND state = 'running'")
			tm.work(t, nil, "integration.import_batch")
			tm.wantAll(t, d.wait("completed"), 300)
		})
	}
}

// E03-REQ-11: the import that was started last comes first, not the one that was uploaded last.
func TestImportHistoryOrder(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	first, second := tm.rafi.draft("Title\nx\n"), tm.rafi.draft("Title\ny\n")
	second.start()
	first.start()
	page := tm.rafi.get(imports+"?limit=1").want(t, http.StatusOK, "")
	next := tm.rafi.get(imports+"?limit=1&cursor="+fmt.Sprint(page.body["next_cursor"])).want(t, http.StatusOK, "")
	for n, got := range []response{page, next} {
		if items := got.items(t); len(items) != 1 || items[0]["id"] != []*draft{first, second}[n].body["id"] {
			t.Errorf("page %d has %v", n+1, items)
		}
	}
	if next.body["next_cursor"] != nil {
		t.Errorf("a page follows the last one: %v", next.body)
	}
}

// E03-REQ-08: 10,000 rows, while others work in the project.
func TestLargeImport(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	begin := time.Now()
	d := tm.rafi.draft(largeFile(10_000)).start()
	t.Logf("uploaded, previewed and confirmed in %v", time.Since(begin))
	tm.startWorker(t, nil)
	var slowest time.Duration
	others, progress := 0, map[any]bool{}
	for begin = time.Now(); ; others++ {
		start := time.Now()
		tm.jon.createItem("WEB", "Meanwhile")
		slowest = max(slowest, time.Since(start))
		body := tm.rafi.get(d.path).want(t, http.StatusOK, "").body
		if progress[body["created_count"]] = true; body["state"] == "completed" {
			break
		}
		if time.Since(begin) > 5*time.Minute {
			t.Fatalf("still %v", body)
		}
		time.Sleep(50 * time.Millisecond)
	}
	total := time.Since(begin)
	t.Logf("10,000 rows in %v; others created %d work items, the slowest took %v", total, others+1, slowest)
	// An import has 100 batches, and somebody may wait for a few of them, but never for the import. On
	// a machine that is busy with other tests all of them take longer.
	if limit := max(5*time.Second, total/10); slowest > limit {
		t.Errorf("someone had to wait %v, want at most %v", slowest, limit)
	}
	if len(progress) < 5 {
		t.Errorf("only %d steps of progress", len(progress))
	}
	tm.wantAll(t, d.wait("completed"), 10_000)
	if n := tm.count(t, "SELECT count(DISTINCT number) FROM work_items"); n != 9_800+others+1 {
		t.Errorf("%d different numbers, want %d", n, 9_800+others+1)
	}
}

// A slow connection has more time for a file than for other requests.
func TestSlowUpload(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	r, w := io.Pipe()
	go func() {
		_, _ = io.WriteString(w, "Title\n")
		time.Sleep(6 * time.Second) // others get 5
		_, _ = io.WriteString(w, "x\n")
		_ = w.Close()
	}()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, tm.url+webProject+"/imports", r)
	if err != nil {
		t.Fatal(err)
	}
	tm.rafi.send(req).want(t, http.StatusCreated, "")
}
