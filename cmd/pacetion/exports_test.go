package main

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/Moccilabs/pacetion/internal/integration"
	"github.com/Moccilabs/pacetion/internal/platform/dbtest"
	"github.com/Moccilabs/pacetion/internal/platform/storage"
)

const exports = acme + "/exports"

// INV-4: every table that belongs to a workspace, and each of its columns, is in the export or
// left out for a reason.
func TestExportHasEveryTable(t *testing.T) {
	t.Parallel()
	db := dbtest.Pool(t, dbtest.New(t).OwnerURL())
	problems := func() string {
		t.Helper()
		found, err := exportedData(nil).Problems(t.Context(), db)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Join(found, "\n")
	}
	if got := problems(); got != "" {
		t.Fatalf("the export is not complete:\n%s", got)
	}
	for _, sql := range []string{
		"CREATE TABLE comments (id uuid, workspace_id uuid)", "ALTER TABLE work_items ADD reviewer_id uuid", "CREATE TABLE settings (id uuid)",
	} {
		if _, err := db.Exec(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	got := strings.Split(problems(), "\n")
	if len(got) != 2 || !strings.HasPrefix(got[0], "table comments is not in the export") || !strings.HasPrefix(got[1], "column reviewer_id of table work_items has to be exported") {
		t.Errorf("problems with a forgotten table and column: %q", got)
	}
}

// export asks for an export and makes it.
func (tm team) export(t *testing.T, state string) map[string]any {
	t.Helper()
	id := tm.rafi.post(exports, nil).want(t, http.StatusAccepted, "").body["id"]
	tm.work(t, nil, "integration.export")
	list := tm.rafi.get(exports).want(t, http.StatusOK, "").items(t)
	if list[0]["id"] != id || list[0]["state"] != state {
		t.Fatalf("the export %v is %v, want %s", id, list[0], state)
	}
	return list[0]
}

func filePath(e map[string]any) string { return exports + "/" + e["id"].(string) + "/file" }

// unzip returns the files in a ZIP file.
func unzip(t *testing.T, raw string) map[string]string {
	t.Helper()
	z, err := zip.NewReader(strings.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	for _, f := range z.File {
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		content, err := io.ReadAll(r)
		if err != nil {
			t.Fatal(err)
		}
		files[f.Name] = string(content)
	}
	return files
}

func rowsOf(t *testing.T, files map[string]string, table string) (rows []map[string]any) {
	t.Helper()
	if err := json.Unmarshal([]byte(files["json/"+table+".json"]), &rows); err != nil {
		t.Fatalf("%s: %v", table, err)
	}
	return rows
}

// stored returns the files with exports on the server.
func (i *instance) stored(t *testing.T) (names []string) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(i.app.cfg.DataDir, "exports"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// E03-REQ-12, E03-REQ-13, E03-REQ-16
func TestExportWorkspace(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	jon := tm.id(t, "jon@company.com")
	tm.rafi.createProject("WEB")
	tm.maya.createProject("SEC", object{"visibility": "private", "lead_id": tm.id(t, "maya@company.com")})
	old := tm.rafi.createProject("OLD")
	bug, design := tm.rafi.createLabel("type", "Bug"), tm.rafi.createLabel("area", "Design, web")
	const formula = `=HYPERLINK("http://evil","x")`
	cycle := tm.rafi.createCycle("Sprint 1", 0, 13)
	first := tm.rafi.createItem("WEB", formula, object{
		"cycle_id":  cycle["id"],
		"label_ids": []string{bug, design}, "assignee_id": jon, "priority": "high", "due_date": "2027-03-04", "estimate": 5, "description": "@one\n\ntwo",
	})
	archived := tm.rafi.createItem("WEB", "Put away")
	tm.rafi.comment(archived, "Ask <@"+tm.id(t, "priya@company.com")+">, =she knows").want(t, http.StatusCreated, "")
	tm.rafi.archive(archived["id"].(string))
	tm.maya.link(first, tm.maya.createItem("SEC", "Hidden")["id"]).want(t, http.StatusNoContent, "")
	tm.rafi.createItem("OLD", "From before")
	tm.maya.finish(tm.rafi.createCycle("Sprint 0", -20, -7), object{"to": "none"}).want(t, http.StatusOK, "")
	tm.exec(t, "UPDATE projects SET archived_at = now() WHERE id::text = $1", old["id"])
	tm.rafi.remove(tm.rafi.member("priya@company.com")).want(t, http.StatusNoContent, "")
	secrets := []string{
		password, tm.text(t, "SELECT password_hash FROM users LIMIT 1"), tm.rafi.joinToken(),
		tokenOf(t, tm.rafi.invite("new@company.com", "member")["url"]),
	}

	asked := tm.rafi.post(exports, nil).want(t, http.StatusAccepted, "").body
	if asked["state"] != "running" || asked["requested_by"].(map[string]any)["name"] != "Rafi Pratama" || asked["expires_at"] != nil {
		t.Errorf("asked for %v", asked)
	}
	tm.rafi.post(exports, nil).want(t, http.StatusConflict, "export_running")
	tm.rafi.get(filePath(asked)).want(t, http.StatusConflict, "export_not_ready")
	tm.wantEvent(t, "export.started", asked["id"])
	tm.work(t, nil, "integration.export")
	done := tm.rafi.get(exports).want(t, http.StatusOK, "").items(t)[0]
	if done["state"] != "completed" || done["project_count"] != 3.0 || done["work_item_count"] != 4.0 || done["expires_at"] == nil {
		t.Fatalf("done %v", done)
	}
	tm.wantEvent(t, "export.completed", asked["id"])

	r := tm.rafi.get(filePath(done)).want(t, http.StatusOK, "")
	if r.header.Get("Content-Type") != "application/zip" || r.header.Get("X-Content-Type-Options") != "nosniff" ||
		!strings.HasPrefix(r.header.Get("Content-Disposition"), "attachment; filename=acme-export-20") || float64(len(r.raw)) != done["size"] {
		t.Errorf("sent as %v with %d bytes, want %v", r.header, len(r.raw), done["size"])
	}
	if part := tm.rafi.do(http.MethodGet, filePath(done), nil, "Range", "bytes=0-3"); part.status != http.StatusPartialContent || part.raw != "PK\x03\x04" {
		t.Errorf("the start of the file is %d %q", part.status, part.raw)
	}

	files := unzip(t, r.raw)
	names := slices.Sorted(maps.Keys(files))
	want := []string{
		"README.txt", "csv/OLD/comments.csv", "csv/OLD/cycles.csv", "csv/OLD/work-items.csv", "csv/SEC/comments.csv", "csv/SEC/cycles.csv", "csv/SEC/work-items.csv",
		"csv/WEB/comments.csv", "csv/WEB/cycles.csv", "csv/WEB/work-items.csv", "csv/labels.csv", "csv/members.csv",
		"json/cycles.json", "json/documents.json", "json/events.json", "json/files.json",
		"json/github_pull_request_links.json", "json/github_pull_requests.json", "json/github_repositories.json", "json/github_status_changes.json",
		"json/imports.json", "json/integration_connections.json", "json/invites.json", "json/labels.json", "json/memberships.json", "json/notification_settings.json", "json/notifications.json", "json/page_favorites.json", "json/page_files.json", "json/pages.json", "json/people.json",
		"json/project_identifiers.json", "json/project_members.json", "json/project_statuses.json", "json/projects.json", "json/slack_people.json", "json/subscriptions.json", "json/views.json", "json/work_item_attachments.json",
		"json/work_item_comment_mentions.json", "json/work_item_comments.json", "json/work_item_images.json", "json/work_item_labels.json", "json/work_item_links.json", "json/work_items.json", "json/workspaces.json",
	}
	if !slices.Equal(names, want) {
		t.Errorf("files %q", names)
	}
	// Nothing was written to these tables since.
	for _, table := range []string{
		"cycles", "documents", "invites", "labels", "memberships", "project_identifiers", "project_members", "project_statuses", "projects",
		"work_item_comment_mentions", "work_item_comments", "work_item_labels", "work_item_links", "work_items", "workspaces",
	} {
		if got, want := len(rowsOf(t, files, table)), tm.count(t, "SELECT count(*) FROM "+table); got != want || want == 0 {
			t.Errorf("%d rows of %s, want %d", got, table, want)
		}
	}
	// The last event says that the export is done.
	if got, want := len(rowsOf(t, files, "events")), tm.count(t, "SELECT count(*) FROM events")-1; got != want {
		t.Errorf("%d events, want %d", got, want)
	}

	// JSON has the true values. In CSV, no spreadsheet runs them.
	items := rowsOf(t, files, "work_items")
	if items[0]["title"] != formula || items[0]["due_date"] != "2027-03-04" || items[1]["archived_at"] == nil {
		t.Errorf("work items %v", items)
	}
	rows := readCSV(t, files["csv/WEB/work-items.csv"], ',')
	if got, want := rows[1], []string{
		"WEB-1", "'" + formula, "Backlog", "High", "jon@company.com", `Bug, "Design, web"`, "2027-03-04", "5", "Sprint 1", "'@one\n\ntwo", "",
	}; !slices.Equal(got, want) {
		t.Errorf("CSV %q, want %q", got, want)
	}
	if len(rows) != 3 || rows[2][1] != "Put away" || rows[2][10] != time.Now().UTC().Format(time.DateOnly) {
		t.Errorf("CSV %q", rows)
	}
	if rows := readCSV(t, files["csv/SEC/work-items.csv"], ','); len(rows) != 2 || rows[1][1] != "Hidden" {
		t.Errorf("the private project has %q", rows)
	}
	if rows := readCSV(t, files["csv/WEB/comments.csv"], ','); len(rows) != 2 || rows[1][0] != "WEB-2" || rows[1][1] != "Rafi Pratama" || rows[1][4] != "Ask @Priya, =she knows" {
		t.Errorf("comments %q", rows)
	}
	if rows := readCSV(t, files["csv/members.csv"], ','); len(rows) != 5 || rows[1][0] != "Rafi Pratama" || rows[1][1] != "rafi@company.com" || rows[1][2] != "owner" {
		t.Errorf("members %q", rows)
	}

	// Everybody whose ID is somewhere has a name. The address of those who left is not with it, but
	// the history is complete, and still has the one that they were invited with.
	people := map[any]map[string]any{}
	for _, p := range rowsOf(t, files, "people") {
		people[p["id"]] = p
	}
	for table, columns := range map[string][]string{"events": {"actor_id"}, "work_items": {"created_by", "assignee_id"}, "projects": {"lead_id"}, "invites": {"invited_by"},
		"work_item_comments": {"created_by"}, "work_item_comment_mentions": {"user_id"}, "work_item_links": {"created_by"}} {
		for _, row := range rowsOf(t, files, table) {
			for _, column := range columns {
				if row[column] != nil && people[row[column]] == nil {
					t.Errorf("nobody has the %s of %v", column, row)
				}
			}
		}
	}
	left := 0
	for _, p := range people {
		if p["is_member"] == false {
			left++
			if p["name"] != "Priya" || p["email"] != nil {
				t.Errorf("left: %v", p)
			}
		}
	}
	if left != 1 || !strings.Contains(files["json/events.json"], "priya@company.com") {
		t.Errorf("%d people have left, want 1 with an invite in the history", left)
	}

	// Nothing in it lets anyone in.
	everything := strings.Join(slices.Collect(maps.Values(files)), "\n")
	for _, secret := range secrets {
		if strings.Contains(everything, secret) {
			t.Errorf("the export contains %q", secret)
		}
	}
	for _, name := range names {
		if strings.HasPrefix(name, "json/") && !strings.Contains(files["README.txt"], name+"\r\n") {
			t.Errorf("README.txt does not explain %s", name)
		}
	}

	// A failed or a finished one makes room for the next.
	tm.rafi.post(exports, nil).want(t, http.StatusAccepted, "")
	page := tm.rafi.get(exports+"?limit=1").want(t, http.StatusOK, "").body
	if next := tm.rafi.get(exports + "?limit=1&cursor=" + page["next_cursor"].(string)).items(t); len(next) != 1 || next[0]["id"] != done["id"] {
		t.Errorf("the second page has %v", next)
	}
}

// E03-REQ-14
func TestExportIsForOwners(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	done := tm.export(t, "completed")
	stranger := tm.addUser(t, "stranger@company.com")
	for _, path := range []string{exports, filePath(done)} {
		for _, c := range []*client{tm.priya, tm.maya, tm.ben} {
			c.get(path).want(t, http.StatusForbidden, "forbidden")
		}
		stranger.get(path).want(t, http.StatusNotFound, "not_found")
		tm.client(t).get(path).want(t, http.StatusUnauthorized, "unauthenticated")
	}
	for _, c := range []*client{tm.priya, tm.maya, tm.ben} {
		c.post(exports, nil).want(t, http.StatusForbidden, "forbidden")
	}
	stranger.post(exports, nil).want(t, http.StatusNotFound, "not_found")
	if n := tm.count(t, "SELECT count(*) FROM exports"); n != 1 {
		t.Errorf("%d exports, want 1", n)
	}

	// An export of one workspace is not in another one.
	tm.rafi.post("/api/v1/workspaces", object{"name": "Other", "slug": "other"}).want(t, http.StatusCreated, "")
	tm.rafi.get(strings.Replace(filePath(done), "/acme/", "/other/", 1)).want(t, http.StatusNotFound, "not_found")

	// Who is no owner any more cannot fetch what they asked for as one.
	tm.rafi.setRole(tm.rafi.member("priya@company.com"), "owner").want(t, http.StatusNoContent, "")
	tm.priya.get(filePath(done)).want(t, http.StatusOK, "")
	tm.priya.setRole(tm.priya.member("rafi@company.com"), "admin").want(t, http.StatusNoContent, "")
	tm.rafi.get(filePath(done)).want(t, http.StatusForbidden, "forbidden")
	tm.rafi.get(exports).want(t, http.StatusForbidden, "forbidden")
}

// E03-REQ-15
func TestExportExpires(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	done := tm.export(t, "completed")
	upkeep := func() {
		t.Helper()
		tm.exec(t, "DELETE FROM river_job")
		tm.work(t, nil, "integration.import_upkeep")
	}
	upkeep()
	if tm.rafi.get(filePath(done)).want(t, http.StatusOK, ""); len(tm.stored(t)) != 1 {
		t.Errorf("files %q", tm.stored(t))
	}

	tm.exec(t, "UPDATE exports SET created_at = created_at - interval '8 days', finished_at = finished_at - interval '8 days'")
	// The time counts, not when the file is deleted.
	tm.rafi.get(filePath(done)).want(t, http.StatusGone, "export_expired")
	upkeep()
	if files := tm.stored(t); len(files) != 0 {
		t.Errorf("files %q are left", files)
	}
	if n := tm.count(t, "SELECT count(*) FROM exports WHERE file IS NULL"); n != 1 {
		t.Error("the export still has a file")
	}
	tm.rafi.get(filePath(done)).want(t, http.StatusGone, "export_expired")
	if got := tm.rafi.get(exports).items(t); len(got) != 1 || got[0]["state"] != "expired" || got[0]["project_count"] != done["project_count"] {
		t.Errorf("the history has %v", got)
	}

	// A restored database knows files that the new server does not have.
	done = tm.export(t, "completed")
	if err := os.RemoveAll(filepath.Join(tm.app.cfg.DataDir, "exports")); err != nil {
		t.Fatal(err)
	}
	tm.rafi.get(filePath(done)).want(t, http.StatusGone, "export_expired")
	upkeep()
	if got := tm.rafi.get(exports).items(t); got[0]["state"] != "expired" {
		t.Errorf("without its file, the export is %v", got[0])
	}

	// The files of a deleted workspace go too, and what a crash left.
	tm.export(t, "completed")
	tm.exec(t, "DELETE FROM exports")
	if err := os.WriteFile(filepath.Join(tm.app.cfg.DataDir, "exports", "01900000-0000-7000-8000-000000000000-x.zip"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tm.app.cfg.DataDir, "exports", "temporary-1"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	upkeep()
	if files := tm.stored(t); len(files) != 0 {
		t.Errorf("files %q are left", files)
	}
}

// slowFiles stops in the middle of the first file, until its context ends.
type slowFiles struct {
	integration.Files
	begun chan struct{}
	once  atomic.Bool
}

func (f *slowFiles) Create(ctx context.Context, name string, write func(w io.Writer) error) (int64, error) {
	if f.once.Swap(true) {
		return f.Files.Create(ctx, name, write)
	}
	return f.Files.Create(ctx, name, func(w io.Writer) error {
		if _, err := io.WriteString(w, "PK half of a file"); err != nil {
			return err
		}
		close(f.begun)
		<-ctx.Done()
		return ctx.Err()
	})
}

// E03-REQ-12: when the process ends in the middle, the export is made again from the start.
func TestInterruptedExport(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	files := &slowFiles{Files: tm.app.imports.Files, begun: make(chan struct{})}
	tm.app.imports.Files = files
	asked := tm.rafi.post(exports, nil).want(t, http.StatusAccepted, "").body
	worker := tm.startWorker(t, nil)
	<-files.begun
	half := tm.stored(t)
	tm.rafi.get(filePath(asked)).want(t, http.StatusConflict, "export_not_ready")
	if err := worker.StopAndCancel(context.Background()); err != nil {
		t.Fatal(err)
	}
	// Like after kill -9: half of a file is left, and the job still looks as if it was running.
	if len(half) != 1 {
		t.Fatalf("files %q", half)
	}
	if err := os.WriteFile(filepath.Join(tm.app.cfg.DataDir, "exports", half[0]), []byte("PK half"), 0o600); err != nil {
		t.Fatal(err)
	}
	tm.exec(t, "DELETE FROM river_job WHERE kind LIKE 'integration.import_upkeep%'")
	tm.exec(t, "UPDATE exports SET attempts = 1")
	tm.exec(t, `UPDATE river_job SET state = 'running', attempt = 1, attempted_at = now(), attempted_by = '{gone}', finalized_at = NULL
		WHERE kind = 'integration.export'`)

	tm.startWorker(t, nil)
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		got := tm.rafi.get(exports).items(t)[0]
		if got["state"] == "completed" {
			break
		}
		if got["state"] != "running" || time.Now().After(deadline) {
			t.Fatalf("the export is %v", got)
		}
	}
	if got := unzip(t, tm.rafi.get(filePath(asked)).want(t, http.StatusOK, "").raw); len(rowsOf(t, got, "projects")) != 1 {
		t.Errorf("projects %v", rowsOf(t, got, "projects"))
	}
	if left := tm.stored(t); len(left) != 1 || strings.HasSuffix(left[0], ".part") {
		t.Errorf("files %q", left)
	}
	tm.wantEvent(t, "export.completed", asked["id"])
}

// An orderly shutdown does not wait for an export, and costs it no attempt.
func TestShutdownDuringExport(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	asked := tm.rafi.post(exports, nil).want(t, http.StatusAccepted, "").body
	newProcess := func() *app {
		cfg := tm.app.cfg
		cfg.ListenAddr = "127.0.0.1:0"
		a, err := newApp(t.Context(), cfg, slog.New(slog.DiscardHandler), true)
		if err != nil {
			t.Fatal(err)
		}
		a.softStop = 100 * time.Millisecond
		return a
	}
	for name, command := range map[string]func(*app, context.Context) error{"serve": (*app).serve, "worker": (*app).work} {
		a := newProcess()
		files := &slowFiles{Files: a.imports.Files, begun: make(chan struct{})}
		a.imports.Files = files
		ctx, stop := context.WithCancel(t.Context())
		defer stop()
		stopped := make(chan error, 1)
		go func() {
			err := command(a, ctx)
			a.close()
			stopped <- err
		}()
		select {
		case <-files.begun:
		case <-time.After(20 * time.Second):
			t.Fatalf("%s: the export does not begin", name)
		}
		stop()
		select {
		case err := <-stopped:
			if err != nil {
				t.Errorf("%s stopped with %v", name, err)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s does not stop", name)
		}
		if n := tm.count(t, "SELECT attempts FROM exports WHERE state = 'running'"); n != 0 {
			t.Errorf("%s: the export lost %d attempts", name, n)
		}
		if n := tm.count(t, "SELECT count(*) FROM river_job WHERE kind = 'integration.export' AND state = 'available' AND attempt = 0"); n == 0 {
			t.Errorf("%s: no job is waiting for the next start", name)
		}
		if left := tm.stored(t); len(left) != 0 {
			t.Errorf("%s left %q", name, left)
		}
	}

	a := newProcess()
	ctx, stop := context.WithCancel(t.Context())
	stopped := make(chan error, 1)
	go func() { stopped <- a.work(ctx) }()
	defer func() {
		stop()
		<-stopped
		a.close()
	}()
	for deadline := time.Now().Add(20 * time.Second); tm.rafi.get(filePath(asked)).status != http.StatusOK; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the export is %v", tm.rafi.get(exports).items(t))
		}
	}
}

// brokenFiles cannot write.
type brokenFiles struct {
	integration.Files
	err error
}

func (f brokenFiles) Create(ctx context.Context, name string, write func(w io.Writer) error) (int64, error) {
	return f.Files.Create(ctx, name, func(w io.Writer) error { return write(brokenWriter{w, f.err}) })
}

func (f brokenFiles) Temporary(folder string) (storage.TemporaryFile, error) {
	file, err := f.Files.Temporary(folder)
	return brokenFile{file, f.err}, err
}

type brokenFile struct {
	storage.TemporaryFile
	err error
}

func (f brokenFile) Write([]byte) (int, error) { return 0, f.err }

type brokenWriter struct {
	w   io.Writer
	err error
}

func (b brokenWriter) Write(p []byte) (int, error) {
	n, _ := b.w.Write(p[:len(p)/2])
	return n, b.err
}

// E03-REQ-12: the history says why there is no file.
func TestFailedExport(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	working := tm.app.imports.Files
	tm.app.imports.Files = brokenFiles{working, &os.PathError{Op: "write", Path: "x", Err: syscall.ENOSPC}}
	full := tm.export(t, "failed")
	if full["failure"] != "disk_full" || full["finished_at"] == nil || full["expires_at"] != nil {
		t.Errorf("failed as %v", full)
	}
	tm.wantEvent(t, "export.failed", full["id"])
	tm.rafi.createProject("WEB")
	tm.rafi.get(webProject+"/export").want(t, http.StatusInsufficientStorage, "disk_full")
	tm.rafi.get(filePath(full)).want(t, http.StatusConflict, "export_not_ready")

	// Anything else is tried again, but not forever.
	tm.app.imports.Files = brokenFiles{working, errors.New("broken")}
	id := tm.rafi.post(exports, nil).want(t, http.StatusAccepted, "").body["id"]
	tm.exec(t, "UPDATE exports SET attempts = 4 WHERE state = 'running'")
	tm.work(t, nil, "integration.export")
	if got := tm.rafi.get(exports).items(t)[0]; got["id"] != id || got["state"] != "failed" || got["failure"] != "internal" {
		t.Errorf("failed as %v", got)
	}
	if files := tm.stored(t); len(files) != 0 {
		t.Errorf("files %q are left", files)
	}

	tm.app.imports.Files = working
	tm.export(t, "completed")
}

// E03-REQ-13: people go on working while the export is made, and its numbers still fit together.
func TestExportIsOneMoment(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	tm.rafi.createItem("WEB", "First")
	changing := &changingFiles{Files: tm.app.imports.Files, change: func() {
		tm.maya.createItem("WEB", "Second", object{"description": "Too late"})
		tm.rafi.createProject("OPS")
	}}
	tm.app.imports.Files = changing
	done := tm.export(t, "completed")
	files := unzip(t, tm.rafi.get(filePath(done)).want(t, http.StatusOK, "").raw)
	if done["project_count"] != 1.0 || done["work_item_count"] != 1.0 || len(rowsOf(t, files, "documents")) != 0 ||
		len(readCSV(t, files["csv/WEB/work-items.csv"], ',')) != 2 {
		t.Errorf("exported %v", done)
	}
	if n := tm.count(t, "SELECT count(*) FROM work_items"); n != 2 {
		t.Errorf("%d work items, want 2", n)
	}
}

// changingFiles lets something happen after the export has begun.
type changingFiles struct {
	integration.Files
	change func()
}

func (f *changingFiles) Create(ctx context.Context, name string, write func(w io.Writer) error) (int64, error) {
	f.change()
	return f.Files.Create(ctx, name, write)
}

// E03-REQ-13: 100,000 work items, with 100 MB of descriptions, go through a small part of the
// memory. It does not run beside other tests, because it measures the whole process.
func TestLargeExport(t *testing.T) {
	if testing.Short() {
		t.Skip("takes some seconds")
	}
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	tm.exec(t, `INSERT INTO documents (id, workspace_id, owner_type, owner_id, seed, content, plain_text)
		SELECT gen_random_uuid(), w.id, 'work_item', gen_random_uuid(), '[]', '[]', repeat(md5(n::text), 32) FROM workspaces w, generate_series(1, 100000) n`)
	tm.exec(t, "ANALYZE")
	tm.exec(t, `INSERT INTO work_items (id, workspace_id, project_id, number, title, status_id, document_id, rank, created_by)
		SELECT d.owner_id, d.workspace_id, p.id, row_number() OVER (), 'Item', s.id, d.id, lpad((row_number() OVER ())::text, 6, '0'), p.lead_id
		FROM documents d, projects p JOIN LATERAL (SELECT id FROM project_statuses WHERE project_id = p.id LIMIT 1) s ON true`)
	tm.exec(t, "ANALYZE")
	runtime.GC()
	var before, now runtime.MemStats
	runtime.ReadMemStats(&before)
	stop, peak := make(chan struct{}), make(chan uint64)
	go func() {
		var most uint64
		for {
			select {
			case <-stop:
				peak <- most
				return
			case <-time.After(20 * time.Millisecond):
				runtime.ReadMemStats(&now)
				most = max(most, now.HeapAlloc)
			}
		}
	}()
	began := time.Now()
	done := tm.export(t, "completed")
	close(stop)
	if grown := (int64(<-peak) - int64(before.HeapAlloc)) >> 20; grown > 48 {
		t.Errorf("the export needed %d MB of memory", grown)
	} else {
		t.Logf("the export needed %d MB of memory and %v for a file of %.0f MB", grown, time.Since(began), done["size"].(float64)/(1<<20))
	}
	if done["work_item_count"] != 100000.0 {
		t.Errorf("exported %v", done)
	}
}

// E03-REQ-17
func TestExportProject(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	tm.maya.createProject("SEC", object{"visibility": "private", "lead_id": tm.id(t, "maya@company.com")})
	tm.rafi.put(webProject+"/members/"+tm.id(t, "ben@agency.co"), nil).want(t, http.StatusNoContent, "")
	tm.rafi.createItem("WEB", "Open", object{"assignee_id": tm.id(t, "jon@company.com")})
	tm.rafi.archive(tm.rafi.createItem("WEB", "Put away")["id"].(string))
	const path = webProject + "/export"

	r := tm.jon.get(path).want(t, http.StatusOK, "")
	if r.header.Get("Content-Type") != "text/csv; charset=utf-8" || r.header.Get("X-Content-Type-Options") != "nosniff" ||
		r.header.Get("Content-Disposition") != "attachment; filename=WEB-work-items.csv" || !strings.HasPrefix(r.raw, "\uFEFFCode,Title,") {
		t.Errorf("sent as %v: %q", r.header, r.raw)
	}
	if rows := readCSV(t, r.raw, ','); len(rows) != 2 || rows[1][1] != "Open" || rows[1][4] != "jon@company.com" {
		t.Errorf("a member gets %q", rows)
	}
	// Guests do not see email addresses anywhere.
	if raw := tm.ben.get(path).want(t, http.StatusOK, "").raw; strings.Contains(raw, "@") || !strings.Contains(raw, ",Jon,") {
		t.Errorf("a guest gets %q", raw)
	}

	for _, c := range []*client{tm.jon, tm.ben} {
		c.get(projects+"/SEC/export").want(t, http.StatusNotFound, "not_found")
	}
	tm.maya.get(projects+"/SEC/export").want(t, http.StatusOK, "")
	tm.ben.get(projects+"/NONE/export").want(t, http.StatusNotFound, "not_found")
	tm.addUser(t, "stranger@company.com").get(path).want(t, http.StatusNotFound, "not_found")
	tm.exec(t, "UPDATE projects SET archived_at = now() WHERE identifier = 'WEB'")
	tm.jon.get(path).want(t, http.StatusNotFound, "not_found")
}

// E03-REQ-17, E03-REQ-16: what goes out comes back in without any help.
func TestExportedProjectCanBeImported(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	tm.rafi.createProject("NEW")
	jon, maya := tm.id(t, "jon@company.com"), tm.id(t, "maya@company.com")
	tm.exec(t, "UPDATE users SET name = 'Alex' WHERE id::text IN ($1, $2)", jon, maya) // names alone would not do
	qa := object{"name": "In QA; almost", "category": "in_progress", "color": "chart-1"}
	status := tm.rafi.post(webProject+"/statuses", qa).want(t, http.StatusCreated, "").body["id"]
	tm.rafi.post(projects+"/NEW/statuses", qa).want(t, http.StatusCreated, "")
	bug, web, plain := tm.rafi.createLabel("type", "Bug"), tm.rafi.createLabel("area", `Web, "new"`), tm.rafi.createLabel("area", "-Minus")
	spaces, twice, again := tm.rafi.createLabel("area", "Web  app"), tm.rafi.createLabel("type", "Twice"), tm.rafi.createLabel("area", "Twice")
	for _, item := range []object{
		{"title": "=1+1", "status_id": status, "priority": "urgent", "assignee_id": jon, "label_ids": []string{bug, web, plain}, "due_date": "2027-02-01", "estimate": 0},
		{"title": "'@quoted", "priority": "low", "assignee_id": maya, "due_date": "2027-12-11", "estimate": 100, "description": "-first\n\n\"second\", with ; and ,"},
		{"title": "'plain", "label_ids": []string{spaces, twice, again}}, {"title": "-5", "label_ids": []string{again}}, {"title": "Ünïcode 日本 🎉", "priority": "medium", "label_ids": []string{plain}},
	} {
		title := item["title"].(string)
		delete(item, "title")
		tm.rafi.createItem("WEB", title, item)
	}
	tm.exec(t, "UPDATE work_items SET assignee_text = '+Budi' WHERE title = '-5'")
	// E06-REQ-12: the cycles of the other project have the same names.
	tm.rafi.plan(tm.rafi.createCycle("Sprint 1", 0, 6)["id"], tm.rafi.get(webProject + "/work-items").items(t)[0]).want(t, http.StatusOK, "")
	tm.rafi.post(projects+"/NEW/cycles", cycleBody("Sprint 1", 20, 26)).want(t, http.StatusCreated, "")

	raw := tm.rafi.get(webProject+"/export").want(t, http.StatusOK, "").raw
	created := tm.rafi.upload(acme, "NEW", "WEB-work-items.csv", raw).want(t, http.StatusCreated, "").body
	d := &draft{c: tm.rafi, path: imports + "/" + created["id"].(string), body: created}
	if d.fields() != ",title,status,priority,assignee,labels,due_date,estimate,cycle,description" || d.missing() != "" || d.problems() != "" {
		t.Fatalf("suggested %s, missing %q, problems %s", d.fields(), d.missing(), d.problems())
	}
	d.start()
	tm.work(t, nil, "integration.import_batch")
	d.wait("completed")
	const query = `SELECT string_agg(concat_ws(' | ', w.title, s.name, w.priority, w.assignee_id, w.assignee_text, w.due_date, w.estimate, c.name, d.plain_text,
			ARRAY(SELECT l.label_group || l.name FROM work_item_labels wl JOIN labels l ON l.id = wl.label_id WHERE wl.work_item_id = w.id ORDER BY 1)), E'\n' ORDER BY w.rank)
		FROM work_items w JOIN projects p ON p.id = w.project_id JOIN project_statuses s ON s.id = w.status_id LEFT JOIN documents d ON d.id = w.document_id
		LEFT JOIN cycles c ON c.id = w.cycle_id WHERE p.identifier = `
	if before, after := tm.text(t, query+"'WEB'"), tm.text(t, query+"'NEW'"); before != after || strings.Count(after, "\n") < 4 {
		t.Errorf("came back as\n%s\nwant\n%s", after, before)
	}
	if n := tm.count(t, "SELECT count(*) FROM labels"); n != 6 {
		t.Errorf("%d labels, want 6", n)
	}
}

// Two people who ask at the same moment get one export.
func TestParallelExports(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	ask := func() response { return tm.rafi.post(exports, nil) }
	if got := parallel(ask, ask, ask, ask); got[http.StatusAccepted] != 1 || got[http.StatusConflict] != 3 {
		t.Errorf("answers %v", got)
	}
	if n := tm.count(t, "SELECT count(*) FROM river_job WHERE kind = 'integration.export'"); n != 1 {
		t.Errorf("%d jobs, want 1", n)
	}
	// Two jobs for the same one, as after a restart: only the first makes a file.
	tm.exec(t, "INSERT INTO river_job (kind, args, max_attempts, queue, state) SELECT kind, args, max_attempts, queue, state FROM river_job WHERE kind = 'integration.export'")
	tm.work(t, nil, "integration.export")
	if files := tm.stored(t); len(files) != 1 {
		t.Errorf("files %q", files)
	}
	if n := tm.count(t, "SELECT count(*) FROM events WHERE type = 'export.completed'"); n != 1 {
		t.Errorf("%d events, want 1", n)
	}
}
