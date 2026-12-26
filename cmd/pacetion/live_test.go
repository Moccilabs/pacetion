package main

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Moccilabs/pacetion/internal/platform/config"
	"github.com/Moccilabs/pacetion/internal/platform/dbtest"
	"github.com/Moccilabs/pacetion/internal/platform/event"
)

// inTime is how soon an open page has to learn of a change (E02-REQ-23).
const inTime = 2 * time.Second

// message is one server-sent event.
type message struct {
	name string // "signal" or "reset"
	raw  string
	body map[string]any
}

// follow opens a stream like a browser does, and returns once it is connected. Signals of what
// happened before can still arrive then, so it sends one more and drops everything up to that.
func (c *client) follow(query ...string) <-chan message {
	c.t.Helper()
	ctx, cancel := context.WithCancel(c.t.Context())
	c.t.Cleanup(cancel)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.url+acme+"/events"+strings.Join(query, ""), nil)
	if err != nil {
		c.t.Fatal(err)
	}
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Accept-Encoding", "gzip")
	res, err := c.http.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	if res.StatusCode != http.StatusOK || res.Header.Get("Content-Type") != "text/event-stream" ||
		res.Header.Get("X-Accel-Buffering") != "no" || res.Header.Get("Content-Encoding") != "" || res.Header.Get("Cache-Control") != "no-store" {
		c.t.Fatalf("the stream starts with %d %v", res.StatusCode, res.Header)
	}
	lines := bufio.NewScanner(res.Body)
	for lines.Scan() && lines.Text() != "" { // the first comment
	}
	messages := make(chan message, 1000)
	last, caughtUp := uuid.NewString(), make(chan struct{})
	go func() {
		reached := sync.OnceFunc(func() { close(caughtUp) })
		defer reached()
		isOld := true
		defer res.Body.Close()
		defer close(messages)
		m := message{name: "message"}
		for lines.Scan() {
			field, value, _ := strings.Cut(lines.Text(), ": ")
			switch field {
			case "event":
				m.name = value
			case "data":
				m.raw = value
				_ = json.Unmarshal([]byte(value), &m.body)
			case "":
				isMarker := m.body["id"] == any(uuid.Nil.String()) // of this stream or another one
				if m.raw != "" && !isMarker && (!isOld || m.name != "signal") {
					messages <- m
				}
				if isMarker && m.body["subject_id"] == any(last) {
					isOld = false
					reached()
				}
				m = message{name: "message"}
			}
		}
	}()
	if _, err := c.owner.Exec(ctx, `SELECT pg_notify($1, json_build_object('workspace_id', id, 'type', $2::text, 'subject_id', $3::text)::text)
		FROM workspaces WHERE slug = 'acme'`, event.Channel, event.WorkspaceUpdated, last); err != nil {
		c.t.Fatal(err)
	}
	<-caughtUp
	return messages
}

// next returns "reset", the name of the event, "end" when the stream is over, or "nothing".
func next(messages <-chan message) (string, message) {
	select {
	case m, ok := <-messages:
		if !ok {
			return "end", m
		}
		if m.name == "signal" {
			return m.body["type"].(string), m
		}
		return m.name, m
	case <-time.After(inTime):
		return "nothing", message{}
	}
}

func wantNext(t *testing.T, messages <-chan message, want string) message {
	t.Helper()
	got, m := next(messages)
	if got != want {
		t.Fatalf("got %s %s, want %s", got, m.raw, want)
	}
	return m
}

// E02-REQ-23
func TestOpenPagesLearnOfChanges(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	project := tm.rafi.createProject("WEB")
	jon := tm.jon.follow()
	item := tm.maya.createItem("WEB", "Very secret title")
	m := wantNext(t, jon, "work_item.created")
	if m.body["project_id"] != project["id"] || m.body["subject_id"] != item["id"] || m.body["id"] == nil || len(m.body) != 4 || strings.Contains(m.raw, "secret") {
		t.Errorf("the signal is %s", m.raw)
	}
	path := workItems + "/" + item["id"].(string)
	tm.maya.patch(path, object{"version": 1, "priority": "high"}).want(t, http.StatusOK, "")
	wantNext(t, jon, "work_item.updated")
	tm.maya.archive(item["id"].(string))
	wantNext(t, jon, "work_item.archived")
	tm.maya.restore(item["id"].(string))
	wantNext(t, jon, "work_item.restored")
	tm.rafi.createLabel("area", "Docs")
	wantNext(t, jon, "label.created")
	tm.rafi.patch(webProject, object{"version": 1, "name": "Website"}).want(t, http.StatusOK, "")
	wantNext(t, jon, "project.updated")

	// A refused change is no change.
	tm.maya.patch(path, object{"version": 1, "priority": "low"}).want(t, http.StatusConflict, "version_conflict")
	tm.maya.createItem("WEB", "Next")
	wantNext(t, jon, "work_item.created")
}

// E02-REQ-23: what changes between loading a page and connecting is not lost.
func TestPagesThatLoadedBeforeAChangeLoadAgain(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	tm.exec(t, "UPDATE events SET created_at = created_at - interval '1 minute'")
	tm.rafi.createItem("WEB", "Just now")
	wantNext(t, tm.jon.follow("?loaded_ago=500"), "reset")
	// A guest does not learn that something happened elsewhere.
	ben := tm.ben.follow("?loaded_ago=500")
	tm.rafi.createLabel("area", "Docs")
	wantNext(t, ben, "label.created")

	tm.exec(t, "UPDATE events SET created_at = created_at - interval '1 minute'")
	jon := tm.jon.follow("?loaded_ago=500")
	tm.rafi.createItem("WEB", "Next")
	wantNext(t, jon, "work_item.created")

	// The last change is two hours old, and the page five.
	tm.exec(t, "UPDATE events SET created_at = created_at - interval '2 hours'")
	wantNext(t, tm.maya.follow("?loaded_ago=18000000"), "reset")
	wantNext(t, tm.maya.follow("?loaded_ago=9223372036854775807"), "reset")
}

// E02-REQ-24: who lost access between loading a page and connecting has to drop what it shows,
// although the change itself is about something that they no longer see.
func TestPagesThatLoadedBeforeTheAccessEndedLoadAgain(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	tm.rafi.createProject("OPS")
	ben := webProject + "/members/" + tm.id(t, "ben@agency.co")
	tm.rafi.put(ben, nil).want(t, http.StatusNoContent, "")
	for _, c := range []struct {
		name string
		page *client
		end  func()
	}{
		{"a removed project member", tm.ben, func() { tm.rafi.delete(ben).want(t, http.StatusNoContent, "") }},
		{"a project made private", tm.jon, func() {
			tm.rafi.patch(webProject, object{"version": 1, "visibility": "private"}).want(t, http.StatusOK, "")
		}},
		{"a member who became a guest", tm.maya, func() {
			tm.rafi.setRole(tm.rafi.member("maya@company.com"), "guest").want(t, http.StatusNoContent, "")
		}},
	} {
		tm.exec(t, "UPDATE events SET created_at = created_at - interval '1 minute'")
		c.end()
		if got, _ := next(c.page.follow("?loaded_ago=500")); got != "reset" {
			t.Errorf("%s: got %s, want reset", c.name, got)
		}
	}
}

// E02-REQ-23: a signal is for one workspace, and only who can open that may follow it.
func TestSignalsStayInTheirWorkspace(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.post("/api/v1/workspaces", object{"name": "Other", "slug": "other"}).want(t, http.StatusCreated, "")
	rafi := tm.rafi.follow()
	tm.rafi.post("/api/v1/workspaces/other/projects", object{"name": "Elsewhere", "identifier": "ELSE"}).want(t, http.StatusCreated, "")
	tm.rafi.createLabel("area", "Docs")
	wantNext(t, rafi, "label.created")

	tm.maya.get("/api/v1/workspaces/other/events").want(t, http.StatusNotFound, "not_found")
	tm.client(t).get(acme+"/events").want(t, http.StatusUnauthorized, "unauthenticated")
}

// E02-REQ-24, INV-1. The labels are for everyone, so they show that nothing came before them.
func TestGuestsLearnOnlyOfTheirProjects(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	tm.rafi.createProject("OPS")
	ben := tm.id(t, "ben@agency.co")
	messages := tm.ben.follow()
	marker := func(name string) {
		t.Helper()
		tm.rafi.createLabel("area", name)
		wantNext(t, messages, "label.created")
	}

	tm.maya.createItem("WEB", "Hidden")
	tm.rafi.invite("new@company.com", "member")
	tm.rafi.joinToken()
	tm.rafi.setRole(tm.rafi.member("jon@company.com"), "admin").want(t, http.StatusNoContent, "")
	tm.rafi.createProject("NEW")
	marker("One")

	// Someone shares a project with him while he is connected.
	tm.rafi.put(webProject+"/members/"+ben, nil).want(t, http.StatusNoContent, "")
	wantNext(t, messages, "reset")
	item := tm.maya.createItem("WEB", "Shared")
	wantNext(t, messages, "work_item.created")
	tm.maya.createItem("OPS", "Hidden")
	marker("Two")

	// The sharing ends. All that he learns is that he has to load again.
	tm.rafi.delete(webProject+"/members/"+ben).want(t, http.StatusNoContent, "")
	wantNext(t, messages, "reset")
	tm.maya.patch(workItems+"/"+item["id"].(string), object{"version": 1, "priority": "high"}).want(t, http.StatusOK, "")
	tm.maya.createItem("WEB", "Hidden again")
	marker("Three")
}

// E02-REQ-24
func TestPrivateProjectsSendNoSignalsToOthers(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	jon, priya := tm.jon.follow(), tm.priya.follow()
	tm.rafi.patch(webProject, object{"version": 1, "visibility": "private"}).want(t, http.StatusOK, "")
	wantNext(t, jon, "reset")
	wantNext(t, priya, "project.updated")
	tm.rafi.createItem("WEB", "Hidden")
	wantNext(t, priya, "work_item.created")
	tm.rafi.createCycle("Sprint 1", 0, 13)
	wantNext(t, priya, "cycle.created")
	tm.rafi.createLabel("area", "Docs")
	wantNext(t, jon, "label.created")

	// Members do not manage invites, so they learn nothing of them.
	tm.rafi.invite("new@company.com", "member")
	wantNext(t, priya, "label.created")
	wantNext(t, priya, "invite.created")
	tm.rafi.createLabel("area", "More")
	wantNext(t, jon, "label.created")
}

// E02-REQ-23, E03-REQ-08: an import tells open pages once per batch, and only who may see
// imports learns that there is one.
func TestImportsSendFewSignals(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	d := tm.rafi.draft(largeFile(200))
	streams := map[string]<-chan message{"jon": tm.jon.follow(), "priya": tm.priya.follow()}
	d.start()
	tm.startWorker(t, nil)
	d.wait("completed")
	tm.rafi.createLabel("type", "The end")
	for name, messages := range streams {
		seen := map[string]int{}
		for {
			got, m := next(messages)
			if got == "nothing" || got == "end" {
				t.Fatalf("%s: the last signal is missing after %v", name, seen)
			}
			seen[got]++
			if got == "label.created" && seen[got] == 9 { // 8 of the import
				break
			}
			if m.raw == "" {
				t.Errorf("%s: an empty message", name)
			}
		}
		if seen["work_item.created"] != 2 {
			t.Errorf("%s: %d signals of new work items, want one for each of 2 batches", name, seen["work_item.created"])
		}
		want := map[string]int{"jon": 0, "priya": 1}[name]
		if seen["import.started"] != want || seen["import.completed"] != want {
			t.Errorf("%s: signals of the import are %v, want %d of each", name, seen, want)
		}
	}
}

// E02-REQ-24, E03-REQ-14: only owners learn that somebody exports the workspace.
func TestExportsSignalOnlyOwners(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	rafi, priya := tm.rafi.follow(), tm.priya.follow()
	tm.rafi.post(exports, nil).want(t, http.StatusAccepted, "")
	wantNext(t, rafi, "export.started")
	tm.rafi.createLabel("area", "Docs")
	wantNext(t, rafi, "label.created")
	wantNext(t, priya, "label.created")
}

// E02-REQ-24
func TestStreamsEndWithTheAccess(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")

	maya := tm.maya.follow()
	tm.maya.do(http.MethodPost, "/api/v1/auth/logout", nil).want(t, http.StatusNoContent, "")
	wantNext(t, maya, "end")

	// Another browser of the same person stays connected.
	laptop := tm.client(t)
	login(laptop, "jon@company.com", password).want(t, http.StatusOK, "")
	jon, jonsLaptop := tm.jon.follow(), laptop.follow()
	laptop.do(http.MethodPost, "/api/v1/me/sessions/end-others", nil).want(t, http.StatusNoContent, "")
	wantNext(t, jon, "end")
	tm.rafi.createItem("WEB", "Still here")
	wantNext(t, jonsLaptop, "work_item.created")
	tm.rafi.remove(tm.rafi.member("jon@company.com")).want(t, http.StatusNoContent, "")
	wantNext(t, jonsLaptop, "end")
	laptop.get(acme+"/events").want(t, http.StatusNotFound, "not_found")

	priya := tm.priya.follow()
	tm.rafi.setRole(tm.rafi.member("priya@company.com"), "guest").want(t, http.StatusNoContent, "")
	wantNext(t, priya, "reset")
	tm.rafi.createItem("WEB", "Hidden from guests")
	tm.rafi.createLabel("area", "Docs")
	wantNext(t, priya, "label.created")

	rafi := tm.rafi.follow()
	tm.rafi.post(acme+"/archive", object{"name": "Acme"}).want(t, http.StatusNoContent, "")
	wantNext(t, rafi, "end")
	wantNext(t, priya, "end")
}

// E02-REQ-25
func TestSignalsReturnAfterTheDatabaseWasAway(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	jon := tm.jon.follow()
	for range 2 {
		if n := tm.count(t, `SELECT count(pg_terminate_backend(pid)) FROM pg_stat_activity
			WHERE datname = current_database() AND query LIKE 'LISTEN %'`); n != 1 {
			t.Fatalf("%d connections listen, want 1", n)
		}
		wantNext(t, jon, "reset")
		tm.rafi.createItem("WEB", "After the reset")
		wantNext(t, jon, "work_item.created")
	}
}

// E02-REQ-25: requests have a time limit, but streams do not.
func TestStreamsOutliveTheTimeoutsOfTheServer(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	server := httptest.NewUnstartedServer(tm.app.handler())
	server.Config.ReadTimeout = 300 * time.Millisecond
	server.Start()
	t.Cleanup(server.Close)
	t.Cleanup(tm.app.live.Close)
	jon := *tm.jon
	jon.url = server.URL
	messages := jon.follow()
	time.Sleep(time.Second)
	tm.rafi.createLabel("area", "Docs")
	wantNext(t, messages, "label.created")
}

// E02-REQ-25: open pages do not keep the server from stopping.
func TestServeStopsWithOpenStreams(t *testing.T) {
	t.Parallel()
	free, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := free.Addr().String()
	free.Close()
	d := dbtest.New(t)
	base := &url.URL{Scheme: "http", Host: address}
	a, err := newApp(t.Context(), config.App{BaseURL: base, DatabaseURL: d.AppURL(), ListenAddr: address, SecretKey: secretKey}, slog.New(slog.DiscardHandler), false)
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	i := &instance{app: a, url: base.String(), owner: dbtest.Pool(t, d.OwnerURL())}
	token, err := a.identity.IssueSetupToken(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	result := make(chan error, 1)
	go func() { result <- a.serve(ctx) }()
	rafi := i.client(t)
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if res, err := http.Get(i.url + "/healthz"); err == nil {
			_, _ = io.Copy(io.Discard, res.Body)
			res.Body.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the server does not start")
		}
	}
	// The token was issued again when the server started.
	if token, err = a.identity.IssueSetupToken(t.Context()); err != nil {
		t.Fatal(err)
	}
	rafi.post("/api/v1/setup", setupBody(token)).want(t, http.StatusCreated, "")
	rafi.post("/api/v1/workspaces", object{"name": "Acme", "slug": "acme"}).want(t, http.StatusCreated, "")
	messages := rafi.follow()
	stop()
	wantNext(t, messages, "end")
	select {
	case err := <-result:
		if err != nil {
			t.Errorf("stopped with %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("does not stop")
	}
}
