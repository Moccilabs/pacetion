package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Moccilabs/pacetion/internal/document"
	"github.com/Moccilabs/pacetion/internal/platform/config"
	editorschema "github.com/Moccilabs/pacetion/packages/editor-schema"
)

const (
	pages = webProject + "/pages"
	// collabBundle is what `make collab` builds.
	collabBundle = "../../collab/dist/collab.mjs"
)

func pagePath(page map[string]any) string { return acme + "/pages/" + page["id"].(string) }

// textPath is where the text of a page is, or the description of a work item.
func textPath(of map[string]any) string {
	if of["code"] != nil {
		return documentPath(of)
	}
	return acme + "/documents/page/" + of["id"].(string)
}

func (c *client) createPage(title string) map[string]any {
	c.t.Helper()
	return c.post(pages, object{"title": title}).want(c.t, http.StatusCreated, "").body
}

// writeText replaces the whole text of a page.
func (c *client) writeText(page map[string]any, version any, blocks ...object) response {
	c.t.Helper()
	return c.put(textPath(page), object{"version": version, "schema_version": editorschema.Version(), "content": blocks})
}

// textOf returns the lines of the copy that everyone reads.
func (c *client) textOf(page map[string]any) string {
	c.t.Helper()
	var lines []string
	for _, block := range list(c.get(textPath(page)).want(c.t, http.StatusOK, "").body["content"]) {
		line := ""
		for _, part := range list(block["content"]) {
			line += part["text"].(string)
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

// collabService is the real one, in a process of its own like in the image.
type collabService struct {
	t       *testing.T
	address string
	env     []string
	log     *syncBuffer
	process *exec.Cmd
}

// syncBuffer collects a log that several goroutines write.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// startPages returns a team with the project WEB and the collab service.
func startPages(t *testing.T, options ...func(*config.App)) (team, *collabService) {
	t.Helper()
	tm, c := startCollab(t, options...)
	tm.rafi.createProject("WEB")
	return tm, c
}

// freeAddress returns an address where nobody listens. On Linux it is one that only this test uses. On
// 127.0.0.1, a connection to anywhere could get the same port while a test restarts what listens there.
func freeAddress(t *testing.T) string {
	t.Helper()
	for range 100 {
		port := 20_000 + rand.IntN(12_000)
		own := fmt.Sprintf("127.%d.%d.%d:%d", 1+rand.IntN(250), rand.IntN(250), 1+rand.IntN(250), port)
		for _, address := range []string{own, fmt.Sprintf("127.0.0.1:%d", port)} { // macOS has only the second
			if listener, err := net.Listen("tcp", address); err == nil {
				_ = listener.Close()
				return address
			}
		}
	}
	t.Fatal("no port is free")
	return ""
}

// startCollab returns a team with the collab service, for whatever changes a text.
func startCollab(t *testing.T, options ...func(*config.App)) (team, *collabService) {
	t.Helper()
	if _, err := os.Stat(collabBundle); err != nil {
		t.Fatal("the collab service is not built. Run `make collab` first")
	}
	// The app has to know the address before there is anything.
	c := &collabService{t: t, address: freeAddress(t), log: &syncBuffer{}}
	tm := startTeam(t, append(options, func(cfg *config.App) {
		cfg.CollabURL, cfg.InternalSecret = &url.URL{Scheme: "http", Host: c.address}, secretKey
	})...)
	internal := httptest.NewServer(tm.app.documents.Internal())
	t.Cleanup(internal.Close)
	tm.app.documents.Start(t.Context())
	c.env = append(os.Environ(), "PACETION_INTERNAL_SECRET="+secretKey, "PACETION_COLLAB_LISTEN_ADDR="+c.address, "PACETION_APP_INTERNAL_URL="+internal.URL)
	c.start()
	t.Cleanup(func() {
		c.kill()
		if t.Failed() {
			t.Logf("the collab service said:\n%s", c.log)
		}
	})
	return tm, c
}

func (c *collabService) start() {
	c.t.Helper()
	c.process = exec.Command("node", collabBundle)
	c.process.Env, c.process.Stdout, c.process.Stderr = c.env, c.log, c.log
	if err := c.process.Start(); err != nil {
		c.t.Fatal(err)
	}
	for range 600 {
		if r, err := http.Get("http://" + c.address + "/healthz"); err == nil {
			_ = r.Body.Close()
			if r.StatusCode == http.StatusOK {
				return
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	c.t.Fatalf("the collab service does not start:\n%s", c.log)
}

// kill ends the process like a container that is killed: it has no time for anything.
func (c *collabService) kill() {
	if c.process != nil {
		_ = c.process.Process.Kill()
		_ = c.process.Wait()
	}
	c.process = nil
}

// browser is a process with the code of the web app that opens texts, see web/scripts/browser.mjs.
type browser struct {
	t       *testing.T
	in      io.WriteCloser
	mu      sync.Mutex
	next    int
	waiting map[int]chan map[string]any
}

func startBrowser(t *testing.T) *browser {
	t.Helper()
	process := exec.CommandContext(t.Context(), "node", "--no-warnings", "../../web/scripts/browser.mjs")
	process.Stderr = os.Stderr
	in, err := process.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := process.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := process.Start(); err != nil {
		t.Fatal(err)
	}
	b := &browser{t: t, in: in, waiting: map[int]chan map[string]any{}}
	done := make(chan struct{})
	go func() {
		defer close(done)
		lines := bufio.NewScanner(out)
		lines.Buffer(nil, 64<<20)
		for lines.Scan() {
			var answer map[string]any
			if json.Unmarshal(lines.Bytes(), &answer) != nil {
				continue
			}
			b.mu.Lock()
			waiting := b.waiting[int(answer["id"].(float64))]
			b.mu.Unlock()
			waiting <- answer
		}
	}()
	t.Cleanup(func() {
		_ = in.Close()
		<-done
		_ = process.Wait()
	})
	return b
}

// start gives the browser something to do, and returns a function that waits for the answer.
func (b *browser) start(what string, with object) func() map[string]any {
	b.t.Helper()
	b.mu.Lock()
	b.next++
	id, answers := b.next, make(chan map[string]any, 1)
	b.waiting[id] = answers
	b.mu.Unlock()
	command := object{"id": id, "do": what}
	for name, value := range with {
		command[name] = value
	}
	line, err := json.Marshal(command)
	if err == nil {
		_, err = b.in.Write(append(line, '\n'))
	}
	if err != nil {
		b.t.Fatal(err)
	}
	return func() map[string]any {
		b.t.Helper()
		select {
		case answer := <-answers:
			if answer["error"] != nil {
				b.t.Fatalf("%s: %v", what, answer["error"])
			}
			return answer
		case <-time.After(2 * time.Minute):
			b.t.Fatalf("the browser does not answer to %s", what)
			return nil
		}
	}
}

// tab is one open text in a browser.
type tab struct {
	*browser
	name string
}

// open opens the text of a page for the user of c. schema is the version that the web app has.
func (b *browser) open(c *client, page map[string]any, schema int) tab {
	b.t.Helper()
	me := c.get("/api/v1/me").want(b.t, http.StatusOK, "").body
	opened := tab{b, uuid.NewString()}
	opened.do("open", object{"url": c.url, "path": textPath(page), "cookie": c.cookies(), "person": me["id"], "schema": schema})
	return opened
}

func (tb tab) do(what string, with object) map[string]any {
	tb.t.Helper()
	command := object{"tab": tb.name}
	for name, value := range with {
		command[name] = value
	}
	return tb.start(what, command)()
}

func (tb tab) typeText(text string) { tb.t.Helper(); tb.do("type", object{"text": text}) }

// want waits until the tab is in this state.
func (tb tab) want(state object) map[string]any {
	tb.t.Helper()
	got := tb.do("wait", object{"want": state})
	if got["isThere"] != true {
		tb.t.Fatalf("got %v, want %v", got, state)
	}
	return got
}

func (tb tab) wantText(text string) { tb.t.Helper(); tb.want(object{"text": text, "isSaved": true}) }

var (
	online = object{"status": "online", "isLoaded": true}
	schema = editorschema.Version()
)

// openPage opens a page in a browser of its own.
func openPage(t *testing.T, c *client, page map[string]any) tab {
	t.Helper()
	opened := startBrowser(t).open(c, page, schema)
	opened.want(online)
	return opened
}

// E10-REQ-01, INV-1
func TestPages(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	if got := tm.jon.get(pages).want(t, http.StatusOK, "").body; got["can_create"] != true || len(list(got["items"])) != 0 {
		t.Errorf("no pages yet: %v", got)
	}
	tm.ben.get(pages).want(t, http.StatusNotFound, "not_found")
	tm.ben.post(pages, object{}).want(t, http.StatusNotFound, "not_found")
	tm.rafi.put(webProject+"/members/"+tm.id(t, "ben@agency.co"), nil).want(t, http.StatusNoContent, "")

	// Everyone who sees the project can write there, also a guest.
	for _, c := range []*client{tm.rafi, tm.priya, tm.jon, tm.ben} {
		page := c.createPage("")
		if page["title"] != "" || page["can_edit"] != true || page["version"] != 1.0 || page["created_by"] == nil {
			t.Errorf("created %v", page)
		}
		tm.wantEvent(t, "page.created", page["id"])
	}
	page := tm.jon.createPage("  Goals ")
	if page["title"] != "Goals" {
		t.Errorf("title = %q", page["title"])
	}
	if got := tm.ben.get(pagePath(page)).want(t, http.StatusOK, "").body; got["title"] != "Goals" || got["project"].(map[string]any)["identifier"] != "WEB" {
		t.Errorf("page = %v", got)
	}

	renamed := tm.ben.patch(pagePath(page), object{"version": 1, "title": "Plans"}).want(t, http.StatusOK, "").body
	if renamed["version"] != 2.0 || renamed["edited_by"].(map[string]any)["user_id"] != tm.id(t, "ben@agency.co") {
		t.Errorf("renamed %v", renamed)
	}
	r := tm.jon.patch(pagePath(page), object{"version": 1, "title": "Aims"}).want(t, http.StatusConflict, "version_conflict")
	if r.body["current"].(map[string]any)["title"] != "Plans" {
		t.Errorf("current = %v", r.body["current"])
	}
	tm.jon.patch(pagePath(page), object{"version": 1, "title": "Plans"}).want(t, http.StatusOK, "") // the same already
	tm.jon.patch(pagePath(page), object{"version": 2, "title": "two\nlines"}).wantProblem(t, "body.title")
	tm.jon.post(pages, object{"title": strings.Repeat("x", 256)}).wantProblem(t, "body.title")

	first := tm.jon.get(pages+"?limit=3").want(t, http.StatusOK, "").body
	rest := tm.jon.get(pages+"?limit=3&cursor="+first["next_cursor"].(string)).want(t, http.StatusOK, "").body
	if len(list(first["items"])) != 3 || fields(list(rest["items"]), "title") != " Plans" || rest["next_cursor"] != nil {
		t.Errorf("listed %v and %v", first, rest)
	}

	// Outside of the project, a page does not exist.
	tm.rafi.delete(webProject+"/members/"+tm.id(t, "ben@agency.co")).want(t, http.StatusNoContent, "")
	for _, path := range []string{pages, pagePath(page), textPath(page)} {
		tm.ben.get(path).want(t, http.StatusNotFound, "not_found")
	}
	tm.ben.patch(pagePath(page), object{"version": 2, "title": "Mine"}).want(t, http.StatusNotFound, "not_found")
	tm.ben.post(textPath(page)+"/open", object{"schema_version": schema}).want(t, http.StatusNotFound, "not_found")
	tm.jon.get(acme+"/pages/"+uuid.NewString()).want(t, http.StatusNotFound, "not_found")
	outsider := tm.addUser(t, "eve@elsewhere.com")
	outsider.get(pagePath(page)).want(t, http.StatusNotFound, "not_found")
}

// E10-REQ-01: the pages of an archived project can be read and not changed.
func TestPagesOfAnArchivedProject(t *testing.T) {
	t.Parallel()
	tm, _ := startPages(t)
	page := tm.maya.createPage("Goals")
	tm.maya.writeText(page, 1, block("paragraph", "Read me")).want(t, http.StatusOK, "")
	open := openPage(t, tm.jon, page)
	open.want(object{"canWrite": true, "text": "Read me"})
	tm.rafi.post(webProject+"/archive", nil).want(t, http.StatusNoContent, "")
	// Whoever has it open goes on reading, too.
	open.want(object{"canWrite": false, "status": "online"})

	got := tm.jon.get(pagePath(page)).want(t, http.StatusOK, "").body
	if got["can_edit"] != false || got["project"].(map[string]any)["archived_at"] == nil {
		t.Errorf("page = %v", got)
	}
	if got := tm.jon.get(pages).want(t, http.StatusOK, "").body; got["can_create"] != false || len(list(got["items"])) != 1 {
		t.Errorf("pages = %v", got)
	}
	tm.jon.patch(pagePath(page), object{"version": 1, "title": "New"}).want(t, http.StatusConflict, "project_archived")
	tm.jon.post(pages, object{}).want(t, http.StatusConflict, "project_archived")
	tm.jon.writeText(page, 2, block("paragraph", "New")).want(t, http.StatusConflict, "read_only")
	tm.ben.get(pagePath(page)).want(t, http.StatusNotFound, "not_found")
	if got := tm.jon.textOf(page); got != "Read me" {
		t.Errorf("text = %q", got)
	}
}

// E10-REQ-02: every kind of block survives the way through the collab service.
func TestEveryBlockOfAPage(t *testing.T) {
	t.Parallel()
	tm, _ := startPages(t)
	page := tm.maya.createPage("")
	files, err := filepath.Glob("../../packages/editor-schema/samples/accepted/*.json")
	if err != nil || len(files) == 0 {
		t.Fatal(files, err)
	}
	version := 1.0
	for _, file := range files {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		var blocks []any
		if err := json.Unmarshal(raw, &blocks); err != nil {
			t.Fatal(err)
		}
		saved := tm.maya.put(textPath(page), object{"version": version, "schema_version": schema, "content": blocks}).want(t, http.StatusOK, "").body
		version = saved["version"].(float64)
		want, got := kinds(blocks), kinds(saved["content"].([]any))
		// Empty lines at the end are not stored.
		if !strings.HasPrefix(want, got) {
			t.Errorf("%s came back as %s, want %s", filepath.Base(file), got, want)
		}
	}
	open := openPage(t, tm.jon, page)
	open.want(object{"text": open.want(online)["text"]})
}

func kinds(blocks []any) string {
	var all []string
	for _, block := range blocks {
		fields := block.(map[string]any)
		all = append(all, fields["type"].(string)+"("+kinds(fields["children"].([]any))+")")
	}
	return strings.Join(all, " ")
}

// E10-REQ-02: two people write in the same paragraph at random while the service is killed again
// and again. Both have the same text in the end, and nothing is lost (INV-5).
func TestTwoPeopleTypeWhileTheServiceIsKilled(t *testing.T) {
	t.Parallel()
	seed := uint64(time.Now().UnixNano())
	if fixed := os.Getenv("PACETION_TEST_SEED"); fixed != "" {
		if _, err := fmt.Sscan(fixed, &seed); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("to type and kill the same again: PACETION_TEST_SEED=%d", seed)
		}
	})
	random := rand.New(rand.NewPCG(seed, 0))
	tm, collab := startPages(t)
	page := tm.maya.createPage("Notes")
	maya, jon := openPage(t, tm.maya, page), openPage(t, tm.jon, page)
	maya.want(object{"names": []string{"I choose my name", "Jon"}}) // whatever his browser says

	const count = 400
	typing := []func() map[string]any{
		maya.start("random", object{"tab": maya.name, "seed": random.Uint32(), "count": count, "first": 0x4e00}),
		jon.start("random", object{"tab": jon.name, "seed": random.Uint32(), "count": count, "first": 0xac00}),
	}
	for range 4 {
		time.Sleep(time.Duration(200+random.IntN(1500)) * time.Millisecond)
		collab.kill()
		time.Sleep(time.Duration(random.IntN(300)) * time.Millisecond)
		collab.start()
	}
	var typed, removed string
	for _, done := range typing {
		answer := done()
		typed, removed = typed+answer["typed"].(string), removed+answer["removed"].(string)
	}
	maya.want(object{"isSaved": true, "status": "online"})
	jon.want(object{"isSaved": true, "status": "online"})
	text := jon.want(online)["text"].(string)
	maya.wantText(text)
	left := func(from string) string {
		characters := []rune(from)
		characters = slices.DeleteFunc(characters, func(r rune) bool { return strings.ContainsRune(removed, r) })
		slices.Sort(characters)
		return string(characters)
	}
	if got, want := left(text), left(typed); got != want || strings.ContainsAny(text, removed) {
		t.Errorf("%d characters are left, want %d", len([]rune(got)), len([]rune(want)))
	}
	if got := tm.rafi.textOf(page); got != text {
		t.Errorf("the copy for reading has %q, want %q", got, text)
	}
	collab.kill()
	collab.start()
	openPage(t, tm.priya, page).wantText(text)
}

// E10-REQ-02, INV-5: "Saved" is a promise that a killed container does not break. What is not saved
// yet comes from the browser once more.
func TestNothingThatIsSavedGetsLost(t *testing.T) {
	t.Parallel()
	tm, collab := startPages(t)
	page := tm.maya.createPage("")
	maya := openPage(t, tm.maya, page)
	maya.typeText("Saved.")
	if maya.do("wait", object{"want": object{}})["isSaved"] != false {
		t.Error("it is saved before the server has it")
	}
	maya.want(object{"isSaved": true})
	collab.kill()
	maya.do("close", nil) // it cannot send anything again
	collab.start()
	jon := openPage(t, tm.jon, page)
	jon.wantText("Saved.")
	if got := tm.jon.textOf(page); got != "Saved." {
		t.Errorf("the copy has %q", got)
	}

	jon.typeText(" Not yet.")
	collab.kill()
	if got := tm.jon.textOf(page); got != "Saved." {
		t.Fatalf("the service was too fast for this test: %q", got)
	}
	jon.want(object{"status": "paused", "isSaved": false})
	collab.start()
	jon.wantText("Saved. Not yet.")
	openPage(t, tm.maya, page).wantText("Saved. Not yet.")
}

// E10-REQ-02: the first state is made once, from what the page had.
func TestTheFirstStateIsMadeOnce(t *testing.T) {
	t.Parallel()
	tm, _ := startPages(t)
	page := tm.maya.createPage("")
	seed := `[{"id":"p1","type":"paragraph","props":{"textColor":"default","backgroundColor":"default","textAlignment":"left"},"content":[{"type":"text","text":"From before","styles":{}}],"children":[]}]`
	tm.exec(t, "UPDATE documents SET seed = $1, content = $1, schema_version = 1 WHERE owner_type = 'page'", seed)
	browser := startBrowser(t)
	first, second := browser.open(tm.maya, page, schema), browser.open(tm.jon, page, schema)
	first.wantText("From before")
	second.wantText("From before")

	// Another service that has made a first state, too, has to take the stored one.
	stored := tm.internal(t, http.MethodGet, page, "", nil).want(t, http.StatusOK, "").body
	if stored["state"] == nil || stored["version"] != 1.0 {
		t.Fatalf("stored %v", stored)
	}
	put := object{"version": 1, "first": true, "schema_version": schema, "state": []byte("another one"), "content": nil, "user_ids": []string{}}
	tm.internal(t, http.MethodPut, page, "", put).want(t, http.StatusConflict, "state_conflict")
	if again := tm.internal(t, http.MethodGet, page, "", nil).want(t, http.StatusOK, "").body; again["state"] != stored["state"] {
		t.Error("the first state has changed")
	}
}

// internal calls the internal API like the collab service does.
func (tm team) internal(t *testing.T, method string, page map[string]any, more string, body any, headers ...string) response {
	t.Helper()
	server := httptest.NewServer(tm.app.documents.Internal())
	defer server.Close()
	var workspace, id string
	if err := tm.owner.QueryRow(t.Context(), "SELECT workspace_id, id FROM documents WHERE owner_id = $1", page["id"]).Scan(&workspace, &id); err != nil {
		t.Fatal(err)
	}
	c := &client{t: t, url: server.URL, http: server.Client()}
	if len(headers) == 0 {
		headers = []string{"Authorization", "Bearer " + secretKey}
	}
	return c.do(method, "/internal/v1/workspaces/"+workspace+"/documents/"+id+more, body, headers...)
}

func (tm team) internalOnThePublicPort(t *testing.T, page map[string]any) response {
	t.Helper()
	var workspace, id string
	if err := tm.owner.QueryRow(t.Context(), "SELECT workspace_id, id FROM documents WHERE owner_id = $1", page["id"]).Scan(&workspace, &id); err != nil {
		t.Fatal(err)
	}
	return tm.maya.do(http.MethodGet, "/internal/v1/workspaces/"+workspace+"/documents/"+id, nil, "Authorization", "Bearer "+secretKey)
}

// E10-REQ-03: whoever writes without a connection loses nothing, and nobody else gets to see it.
func TestWritingOffline(t *testing.T) {
	t.Parallel()
	tm, _ := startPages(t)
	page := tm.maya.createPage("")
	browser := startBrowser(t)
	maya := browser.open(tm.maya, page, schema)
	maya.want(online)
	maya.typeText("One.")
	maya.want(object{"isSaved": true})
	maya.do("offline", object{"on": true})
	maya.want(object{"status": "offline"})
	maya.typeText(" Offline.")
	maya.want(object{"isSaved": false, "isKept": true})
	jon := openPage(t, tm.jon, page)
	jon.do("type", object{"text": "Zero. ", "at": 0})
	jon.want(object{"isSaved": true})
	maya.do("close", nil)

	mayasID := tm.id(t, "maya@company.com")
	if maya.start("kept", object{"person": mayasID})()["isKept"] != true {
		t.Fatal("the browser has kept nothing")
	}
	// Priya signs in on the same browser: she neither sees nor sends what Maya has typed.
	browser.start("offline", object{"on": false})()
	priya := browser.open(tm.priya, page, schema)
	priya.wantText("Zero. One.")
	priya.typeText(" Priya.")
	priya.want(object{"isSaved": true})
	jon.wantText("Zero. One. Priya.")

	// Maya comes back.
	maya = browser.open(tm.maya, page, schema)
	maya.want(object{"isSaved": true, "status": "online"})
	text := jon.do("wait", object{"want": object{"text": "Zero. One. Offline. Priya."}, "within": 3000})["text"].(string)
	if text != "Zero. One. Offline. Priya." && text != "Zero. One. Priya. Offline." {
		t.Errorf("together: %q", text)
	}
	for range 100 {
		if browser.start("kept", object{"person": mayasID})()["isKept"] == false {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Error("the browser still keeps what the server has")
}

// E10-REQ-04: without the service everything else goes on, and the text can be read.
func TestWithoutTheCollabService(t *testing.T) {
	t.Parallel()
	tm, collab := startPages(t)
	page := tm.maya.createPage("Goals")
	tm.maya.writeText(page, 1, block("heading", "Readable", object{"level": 1})).want(t, http.StatusOK, "")
	open := openPage(t, tm.maya, page)
	collab.kill()
	open.want(object{"status": "paused", "text": "Readable"})
	if got := tm.jon.textOf(page); got != "Readable" {
		t.Errorf("text = %q", got)
	}
	tm.jon.post(textPath(page)+"/open", object{"schema_version": schema}).want(t, http.StatusServiceUnavailable, "collaboration_unavailable")
	tm.jon.writeText(page, 2, block("paragraph", "New")).want(t, http.StatusServiceUnavailable, "collaboration_unavailable")
	tm.jon.patch(pagePath(page), object{"version": 1, "title": "New goals"}).want(t, http.StatusOK, "")
	tm.jon.createPage("Another one")
	tm.jon.get("/healthz").want(t, http.StatusOK, "")

	// The same goes for a description, and the rest of the work item can change.
	item := tm.jon.createItem("WEB", "Still works", object{"description": "As it was"})
	tm.jon.write(item, 1, block("paragraph", "New")).want(t, http.StatusServiceUnavailable, "collaboration_unavailable")
	tm.jon.post(documentPath(item)+"/open", object{"schema_version": schema}).want(t, http.StatusServiceUnavailable, "collaboration_unavailable")
	tm.jon.patch(itemPath(item), object{"version": 1, "priority": "high"}).want(t, http.StatusOK, "")
	if got := tm.maya.textOf(item); got != "As it was" {
		t.Errorf("description = %q", got)
	}
	collab.start()
	open.want(online)
}

// E10-REQ-15: with an old Compose file there is no service, and pages can be read.
func TestAnInstallationWithoutACollabService(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	page := tm.maya.createPage("Goals")
	tm.maya.get(textPath(page)).want(t, http.StatusOK, "")
	tm.maya.post(textPath(page)+"/open", object{"schema_version": schema}).want(t, http.StatusServiceUnavailable, "collaboration_missing")
	tm.maya.writeText(page, 1, block("paragraph", "New")).want(t, http.StatusServiceUnavailable, "collaboration_missing")
	tm.maya.do(http.MethodGet, document.ConnectPath, nil, "Connection", "Upgrade", "Upgrade", "websocket").want(t, http.StatusServiceUnavailable, "collaboration_missing")
	if tm.app.documents.Internal() != nil {
		t.Error("there is an internal API for nobody")
	}
}

// E10-REQ-05: a text that is open closes within 10 seconds for whoever may no longer see it.
func TestLosingAccessClosesTheText(t *testing.T) {
	t.Parallel()
	for name, lose := range map[string]func(t *testing.T, tm team, ben *client){
		"the project": func(t *testing.T, tm team, _ *client) {
			tm.rafi.delete(webProject+"/members/"+tm.id(t, "ben@agency.co")).want(t, http.StatusNoContent, "")
		},
		"the workspace": func(t *testing.T, tm team, _ *client) {
			tm.rafi.remove(tm.rafi.member("ben@agency.co")).want(t, http.StatusNoContent, "")
		},
		"the session": func(t *testing.T, _ team, ben *client) {
			ben.post("/api/v1/auth/logout", nil).want(t, http.StatusNoContent, "")
		},
		"the page": func(t *testing.T, tm team, _ *client) {
			// The app cannot tell the service, whose regular check finds out.
			tm.exec(t, "DELETE FROM project_members WHERE user_id = $1", tm.id(t, "ben@agency.co"))
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			tm, _ := startPages(t)
			page := tm.maya.createPage("")
			tm.rafi.put(webProject+"/members/"+tm.id(t, "ben@agency.co"), nil).want(t, http.StatusNoContent, "")
			ben, jon := openPage(t, tm.ben, page), openPage(t, tm.jon, page)
			ben.typeText("Hello")
			jon.wantText("Hello")
			start := time.Now()
			lose(t, tm, tm.ben)
			ben.want(object{"status": "ended"})
			if took := time.Since(start); took > 10*time.Second {
				t.Errorf("it took %v", took)
			}
			ben.typeText(" again")
			jon.typeText("!")
			jon.want(object{"names": []string{"I choose my name"}}) // his own
			jon.wantText("Hello!")
			if got := tm.jon.textOf(page); got != "Hello!" {
				t.Errorf("text = %q", got)
			}
		})
	}
}

// E10-REQ-05: another role with the same rights changes nothing, and one with fewer closes the text.
func TestAnotherRoleClosesTheText(t *testing.T) {
	t.Parallel()
	tm, _ := startPages(t)
	page := tm.maya.createPage("")
	jon := openPage(t, tm.jon, page)
	tm.rafi.setRole(tm.rafi.member("jon@company.com"), "admin").want(t, http.StatusNoContent, "")
	jon.typeText("Admin")
	jon.want(object{"isSaved": true, "status": "online"})
	tm.rafi.setRole(tm.rafi.member("jon@company.com"), "guest").want(t, http.StatusNoContent, "")
	jon.want(object{"status": "ended"})
}

// AD-14, E10-REQ-13: a page from before an update can only read.
func TestAnOldEditorCannotWrite(t *testing.T) {
	t.Parallel()
	tm, _ := startPages(t)
	page := tm.maya.createPage("")
	startBrowser(t).open(tm.maya, page, schema-1).want(object{"status": "outdated", "isLoaded": false})
	tm.maya.post(textPath(page)+"/open", object{"schema_version": schema - 1}).want(t, http.StatusConflict, "editor_outdated")
	tm.maya.put(textPath(page), object{"version": 1, "schema_version": schema - 1, "content": []object{}}).want(t, http.StatusConflict, "editor_outdated")
	tm.exec(t, "UPDATE documents SET schema_version = $1", schema+1)
	tm.maya.post(textPath(page)+"/open", object{"schema_version": schema}).want(t, http.StatusConflict, "document_newer")
}

// AD-8: a token is for one text, one person, one time and one way to use it.
func TestTokensOfTexts(t *testing.T) {
	t.Parallel()
	tm, _ := startPages(t)
	page, other := tm.maya.createPage("One"), tm.maya.createPage("Two")
	open := func(c *client, page map[string]any) string {
		return c.post(textPath(page)+"/open", object{"schema_version": schema}).want(t, http.StatusOK, "").body["token"].(string)
	}
	token := open(tm.maya, page)
	connect := func(page map[string]any, token string) response {
		return tm.internal(t, http.MethodPost, page, "/connect", object{"token": token})
	}
	if got := connect(page, token).want(t, http.StatusOK, "").body; got["name"] != "Maya" || got["write"] != true || got["user_id"] != tm.id(t, "maya@company.com") {
		t.Errorf("visitor = %v", got)
	}
	connect(other, token).want(t, http.StatusForbidden, "token_refused")
	connect(page, "").want(t, http.StatusForbidden, "token_refused")
	connect(page, token[:len(token)-2]+"xx").want(t, http.StatusForbidden, "token_refused")

	// The same text under the name of another workspace is not there.
	server := httptest.NewServer(tm.app.documents.Internal())
	defer server.Close()
	c := &client{t: t, url: server.URL, http: server.Client()}
	var id string
	if err := tm.owner.QueryRow(t.Context(), "SELECT id FROM documents WHERE owner_id = $1", page["id"]).Scan(&id); err != nil {
		t.Fatal(err)
	}
	elsewhere := "/internal/v1/workspaces/" + uuid.NewString() + "/documents/" + id
	c.do(http.MethodPost, elsewhere+"/connect", object{"token": token}, "Authorization", "Bearer "+secretKey).want(t, http.StatusForbidden, "token_refused")
	c.do(http.MethodGet, elsewhere, nil, "Authorization", "Bearer "+secretKey).want(t, http.StatusNotFound, "not_found")
	// And without the secret nothing is.
	tm.internal(t, http.MethodGet, page, "", nil, "Authorization", "Bearer "+strings.Repeat("x", 40)).want(t, http.StatusUnauthorized, "unauthenticated")
	if r := tm.internalOnThePublicPort(t, page); r.body["seed"] != nil {
		t.Errorf("the port for browsers has the internal API: %s", r.raw)
	}

	// Whoever was allowed when they asked may not be anymore.
	bens := func() string {
		tm.rafi.put(webProject+"/members/"+tm.id(t, "ben@agency.co"), nil).want(t, http.StatusNoContent, "")
		return open(tm.ben, page)
	}()
	tm.rafi.delete(webProject+"/members/"+tm.id(t, "ben@agency.co")).want(t, http.StatusNoContent, "")
	connect(page, bens).want(t, http.StatusForbidden, "token_refused")

	// Other sites cannot connect, not even with a token.
	upgrade := []string{"Connection", "Upgrade", "Upgrade", "websocket", "Sec-WebSocket-Version", "13", "Sec-WebSocket-Key", "dGhlIHNhbXBsZSBub25jZQ=="}
	tm.maya.do(http.MethodGet, document.ConnectPath, nil, append(upgrade, "Origin", "https://evil.example.com")...).want(t, http.StatusForbidden, "cross_origin_request")
	tm.maya.get(document.ConnectPath).want(t, http.StatusUpgradeRequired, "websocket_only")
}

// A connection takes memory of the service before it shows a token, so strangers get none.
func TestOnlyPeopleWithASessionReachTheCollabService(t *testing.T) {
	t.Parallel()
	var reached atomic.Int32
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		reached.Add(1)
		w.WriteHeader(http.StatusTeapot)
	}))
	defer service.Close()
	tm := startTeam(t, func(cfg *config.App) {
		address, err := url.Parse(service.URL)
		if err != nil {
			t.Fatal(err)
		}
		cfg.CollabURL, cfg.InternalSecret = address, secretKey
	})
	upgrade := []string{"Connection", "Upgrade", "Upgrade", "websocket"}
	stranger := tm.client(t)
	stranger.do(http.MethodGet, document.ConnectPath, nil, upgrade...).want(t, http.StatusUnauthorized, "unauthenticated")
	stranger.do(http.MethodGet, document.ConnectPath, nil, append(upgrade, "Cookie", "pacetion_session=made-up")...).want(t, http.StatusUnauthorized, "unauthenticated")
	was := tm.jon.cookies()
	tm.jon.post("/api/v1/auth/logout", nil).want(t, http.StatusNoContent, "")
	stranger.do(http.MethodGet, document.ConnectPath, nil, append(upgrade, "Cookie", was)...).want(t, http.StatusUnauthorized, "unauthenticated")
	if n := reached.Load(); n != 0 {
		t.Errorf("%d requests without a session reached the service", n)
	}
	tm.maya.do(http.MethodGet, document.ConnectPath, nil, upgrade...).want(t, http.StatusTeapot, "")
	if n := reached.Load(); n != 1 {
		t.Errorf("Maya reached the service %d times", n)
	}
}

// INV-5: replacing a text from an old version overwrites nothing. Whoever has it open sees a new one.
func TestReplacingAText(t *testing.T) {
	t.Parallel()
	tm, _ := startPages(t)
	page := tm.maya.createPage("")
	jon := openPage(t, tm.jon, page)
	saved := tm.maya.writeText(page, 1, block("paragraph", "First")).want(t, http.StatusOK, "").body
	if saved["version"] != 2.0 || saved["updated_by"].(map[string]any)["user_id"] != tm.id(t, "maya@company.com") {
		t.Errorf("saved %v", saved)
	}
	jon.wantText("First")
	jon.typeText(" by Jon")
	jon.want(object{"isSaved": true})
	r := tm.maya.writeText(page, 2, block("paragraph", "Second")).want(t, http.StatusConflict, "version_conflict")
	if got := r.body["current"].(map[string]any)["version"]; got != 3.0 {
		t.Errorf("current version = %v", got)
	}
	if got := tm.maya.textOf(page); got != "First by Jon" {
		t.Errorf("text = %q", got)
	}
	tm.maya.writeText(page, 3, block("image", "x")).want(t, http.StatusUnprocessableEntity, "validation_failed")

	// The page says who has edited it, and the activity does not get an entry for every key.
	jon.typeText(".")
	jon.want(object{"isSaved": true})
	if got := tm.maya.get(pagePath(page)).want(t, http.StatusOK, "").body["edited_by"].(map[string]any); got["user_id"] != tm.id(t, "jon@company.com") {
		t.Errorf("edited by %v", got)
	}
	if n := tm.count(t, "SELECT count(*) FROM events WHERE type = 'document.updated' AND subject_type = 'page'"); n != 2 {
		t.Errorf("%d events, want one for each of the two", n)
	}
}

// A message or a text that is too large only ends the connection of whoever sent it.
func TestTextsThatAreTooLarge(t *testing.T) {
	t.Parallel()
	tm, _ := startPages(t)
	page := tm.maya.createPage("")
	maya, jon := openPage(t, tm.maya, page), openPage(t, tm.jon, page)
	maya.typeText(strings.Repeat("x", 6<<20))
	maya.want(object{"status": "too_large", "isSaved": false})
	jon.typeText("Fine")
	jon.wantText("Fine")
	if got := tm.jon.textOf(page); got != "Fine" {
		t.Errorf("text = %q", got)
	}
}

// The state is in backups, which copy the whole database, but not in exports: only Pacetion can read it.
func TestExportOfPages(t *testing.T) {
	t.Parallel()
	tm, _ := startPages(t)
	page := tm.maya.createPage("Goals")
	tm.maya.writeText(page, 1, block("paragraph", "Exported")).want(t, http.StatusOK, "")
	files := unzip(t, tm.rafi.get(filePath(tm.export(t, "completed"))).want(t, http.StatusOK, "").raw)
	if got := rowsOf(t, files, "pages"); len(got) != 1 || got[0]["title"] != "Goals" {
		t.Errorf("pages = %v", got)
	}
	documents := rowsOf(t, files, "documents")
	if len(documents) != 1 || documents[0]["state"] != nil || !strings.Contains(files["json/documents.json"], "Exported") {
		t.Errorf("documents = %v", documents)
	}
}
