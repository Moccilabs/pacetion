package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"io/fs"
	"maps"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/minio/minio-go/v7"

	"github.com/Moccilabs/pacetion/internal/platform/config"
	"github.com/Moccilabs/pacetion/internal/platform/db"
	"github.com/Moccilabs/pacetion/internal/platform/dbtest"
	"github.com/Moccilabs/pacetion/internal/platform/s3test"
	"github.com/Moccilabs/pacetion/internal/platform/storage"
)

const attachments = acme + "/attachments"

// sendFile sends a file as browsers do. The size is unknown for a reader that has none.
func (c *client) sendFile(method, path string, content io.Reader) response {
	c.t.Helper()
	req, err := http.NewRequestWithContext(c.t.Context(), method, c.url+path, content)
	if err != nil {
		c.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	return c.send(req)
}

func attachPath(item map[string]any, name string) string {
	return itemPath(item) + "/attachments?name=" + url.QueryEscape(name)
}

func (c *client) attach(item map[string]any, name, content string) response {
	c.t.Helper()
	return c.sendFile(http.MethodPost, attachPath(item, name), strings.NewReader(content))
}

func (c *client) unposted(item map[string]any, name, content string) map[string]any {
	c.t.Helper()
	return c.sendFile(http.MethodPost, attachPath(item, name)+"&draft=true", strings.NewReader(content)).want(c.t, http.StatusCreated, "").body
}

func attachmentPath(a map[string]any) string { return attachments + "/" + a["id"].(string) }

func (c *client) download(a map[string]any) response {
	c.t.Helper()
	return c.get(attachmentPath(a) + "/file")
}

// files returns the names of the files on a work item.
func (c *client) files(item map[string]any) string {
	c.t.Helper()
	return fields(c.get(itemPath(item)+"/attachments").want(c.t, http.StatusOK, "").items(c.t), "name")
}

// contents returns what is stored, wherever that is.
type contents func(t *testing.T) []string

// onEveryStorage runs a test with files on the disk and in S3 (E08-REQ-06).
func onEveryStorage(t *testing.T, test func(t *testing.T, tm team, stored contents)) {
	t.Run("disk", func(t *testing.T) {
		t.Parallel()
		tm := startTeam(t)
		test(t, tm, tm.onDisk)
	})
	t.Run("s3", func(t *testing.T) {
		t.Parallel()
		bucket := s3test.New(t)
		tm := startTeam(t, func(cfg *config.App) {
			s3 := config.S3(bucket)
			cfg.S3 = &s3
		})
		if err := tm.app.files.Check(t.Context()); err != nil {
			t.Fatal(err)
		}
		test(t, tm, func(t *testing.T) []string {
			t.Helper()
			if names := tm.onDisk(t); len(names) != 0 {
				t.Errorf("%q are on the disk", names)
			}
			return bucket.Names(t)
		})
	})
}

func (i *instance) onDisk(t *testing.T) (names []string) {
	t.Helper()
	err := fs.WalkDir(os.DirFS(i.app.cfg.DataDir), "files", func(name string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			names = append(names, name)
		}
		return err
	})
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	return names
}

// wantStored waits until the storage has this many contents.
func wantStored(t *testing.T, stored contents, want int) {
	t.Helper()
	names := stored(t)
	for deadline := time.Now().Add(20 * time.Second); len(names) != want && time.Now().Before(deadline); names = stored(t) {
		time.Sleep(50 * time.Millisecond)
	}
	if len(names) != want {
		t.Fatalf("%d contents are stored, want %d: %q", len(names), want, names)
	}
}

// E08-REQ-01, E08-REQ-03, E08-REQ-07
func TestAttachments(t *testing.T) {
	t.Parallel()
	onEveryStorage(t, func(t *testing.T, tm team, stored contents) {
		tm.maya.createProject("WEB", object{"visibility": "private", "lead_id": tm.id(t, "maya@company.com")})
		tm.maya.put(webProject+"/members/"+tm.id(t, "ben@agency.co"), nil).want(t, http.StatusNoContent, "")
		item := tm.maya.createItem("WEB", "With files")
		other := tm.maya.createItem("WEB", "Without files")

		// A guest with access may.
		pdf := tm.ben.attach(item, "Report 1.pdf", "%PDF-1.7 content").want(t, http.StatusCreated, "").body
		if pdf["name"] != "Report 1.pdf" || pdf["size"] != 16.0 || pdf["is_image"] != false || pdf["can_delete"] != true || pdf["uploaded_by"].(map[string]any)["name"] != "Ben" {
			t.Errorf("attached %v", pdf)
		}
		tm.wantEvent(t, "attachment.added", item["id"])
		photo := tm.maya.attach(item, "photo.png", string(pngOf(3, 2))).want(t, http.StatusCreated, "").body
		wantText(t, "files", tm.priya.files(item), "Report 1.pdf photo.png")
		wantText(t, "files of another one", tm.priya.files(other), "")
		wantStored(t, stored, 2)

		// Everyone who sees the project gets the file with its name.
		for _, c := range []*client{tm.rafi, tm.priya, tm.maya, tm.ben} {
			r := c.download(pdf).want(t, http.StatusOK, "")
			if r.raw != "%PDF-1.7 content" || r.header.Get("Content-Disposition") != `attachment; filename="Report 1.pdf"` || r.header.Get("Content-Type") != "application/octet-stream" {
				t.Errorf("got %q as %v", r.raw, r.header)
			}
		}
		if part := tm.ben.do(http.MethodGet, attachmentPath(pdf)+"/file", nil, "Range", "bytes=1-3"); part.status != http.StatusPartialContent || part.raw != "PDF" {
			t.Errorf("a part of the file is %d %q", part.status, part.raw)
		}
		if r := tm.ben.download(photo).want(t, http.StatusOK, ""); r.header.Get("Content-Type") != "image/png" || !strings.HasPrefix(r.header.Get("Content-Disposition"), "inline") {
			t.Errorf("an image comes as %v", r.header)
		}

		// For all others it does not exist, also with a copied link (INV-1).
		stranger := tm.addUser(t, "stranger@company.com")
		stranger.post("/api/v1/workspaces", object{"name": "Other", "slug": "other"}).want(t, http.StatusCreated, "")
		for name, c := range map[string]*client{"another member": tm.jon, "someone else": stranger} {
			c.download(pdf).want(t, http.StatusNotFound, "not_found")
			c.delete(attachmentPath(pdf)).want(t, http.StatusNotFound, "not_found")
			c.attach(item, "x", "x").want(t, http.StatusNotFound, "not_found")
			c.get(itemPath(item)+"/attachments").want(t, http.StatusNotFound, "not_found")
			if r := c.get("/api/v1/workspaces/other/attachments/" + pdf["id"].(string) + "/file"); r.status != http.StatusNotFound {
				t.Errorf("%s gets %d through another workspace", name, r.status)
			}
		}
		tm.client(t).get(attachmentPath(pdf)+"/file").want(t, http.StatusUnauthorized, "unauthenticated")
		tm.maya.get(attachments+"/"+uuid.NewString()+"/file").want(t, http.StatusNotFound, "not_found")

		// Uploader, lead, admins and owners delete. Nobody else.
		tm.ben.delete(attachmentPath(photo)).want(t, http.StatusForbidden, "forbidden")
		if got := tm.ben.get(itemPath(item) + "/attachments").items(t); got[0]["can_delete"] != true || got[1]["can_delete"] != false {
			t.Errorf("ben sees %v", got)
		}
		for n, c := range []*client{tm.ben, tm.maya, tm.priya, tm.rafi} {
			a := tm.ben.attach(item, fmt.Sprintf("temp%d.txt", n), "x").want(t, http.StatusCreated, "").body
			c.delete(attachmentPath(a)).want(t, http.StatusNoContent, "")
			c.download(a).want(t, http.StatusNotFound, "not_found")
			c.delete(attachmentPath(a)).want(t, http.StatusNotFound, "not_found")
		}
		wantText(t, "files", tm.ben.files(item), "Report 1.pdf photo.png")
		tm.work(t, nil, "storage.remove")
		wantStored(t, stored, 2)

		// The history says what happened, and pages join without a gap.
		page := tm.ben.get(itemPath(item)+"/attachments?limit=1").want(t, http.StatusOK, "").body
		if next := tm.ben.get(itemPath(item) + "/attachments?limit=1&cursor=" + page["next_cursor"].(string)); fields(next.items(t), "name") != "photo.png" || next.body["next_cursor"] != nil {
			t.Errorf("the second page is %s", next.raw)
		}
		entries := tm.ben.get(itemPath(item)+"/activity?show=history&limit=2").want(t, http.StatusOK, "").items(t)
		if entries[0]["type"] != "attachment.removed" || entries[0]["file_name"] != "temp3.txt" || entries[1]["type"] != "attachment.added" || entries[1]["file_name"] != "temp3.txt" {
			t.Errorf("the history says %v", entries)
		}

		// An archived work item stays readable for as long as it can come back, and changes no more.
		tm.maya.archive(item["id"].(string))
		tm.maya.attach(item, "late.txt", "x").want(t, http.StatusNotFound, "not_found")
		tm.maya.delete(attachmentPath(pdf)).want(t, http.StatusNotFound, "not_found")
		tm.maya.download(pdf).want(t, http.StatusOK, "")
		if got := tm.maya.get(itemPath(item) + "/attachments").items(t); got[0]["can_delete"] != false {
			t.Errorf("maya may delete files of an archived work item: %v", got)
		}
		tm.exec(t, "UPDATE work_items SET archived_at = now() - INTERVAL '91 days' WHERE title = 'With files'")
		tm.maya.download(pdf).want(t, http.StatusNotFound, "not_found")
		tm.exec(t, "UPDATE projects SET archived_at = now() WHERE identifier = 'WEB'")
		tm.exec(t, "UPDATE work_items SET archived_at = NULL")
		tm.maya.download(pdf).want(t, http.StatusNotFound, "not_found")
		tm.maya.attach(other, "late.txt", "x").want(t, http.StatusNotFound, "not_found")
	})
}

// E08-REQ-01: files in comments.
func TestFilesInComments(t *testing.T) {
	t.Parallel()
	onEveryStorage(t, func(t *testing.T, tm team, stored contents) {
		tm.rafi.createProject("WEB")
		item, other := tm.rafi.createItem("WEB", "Talk"), tm.rafi.createItem("WEB", "Other")
		image, log := tm.jon.unposted(item, "screen.png", string(pngOf(2, 2))), tm.jon.unposted(item, "server.log", "line")
		ids := []any{image["id"], log["id"]}

		// Nobody learns of a file before its comment.
		wantText(t, "files", tm.jon.files(item), "")
		for _, c := range []*client{tm.jon, tm.rafi} {
			c.download(image).want(t, http.StatusNotFound, "not_found")
		}
		tm.rafi.delete(attachmentPath(image)).want(t, http.StatusNotFound, "not_found")
		if n := tm.count(t, "SELECT count(*) FROM events WHERE type LIKE 'attachment.%'"); n != 0 {
			t.Errorf("%d events about files that nobody has posted", n)
		}
		post := func(c *client, item map[string]any, ids ...any) response {
			return c.post(itemPath(item)+"/comments", object{"body": "Look", "attachment_ids": ids})
		}
		post(tm.maya, item, ids...).wantProblem(t, "body.attachment_ids") // they are jon's
		post(tm.jon, other, ids...).wantProblem(t, "body.attachment_ids")
		post(tm.jon, item, image["id"], uuid.NewString()).wantProblem(t, "body.attachment_ids")
		made := post(tm.jon, item, ids...).want(t, http.StatusCreated, "").body
		post(tm.jon, item, ids...).wantProblem(t, "body.attachment_ids") // once is enough
		check := func(what string, files any) {
			t.Helper()
			list := files.([]any)
			if len(list) != 2 || list[0].(map[string]any)["name"] != "screen.png" || list[0].(map[string]any)["is_image"] != true || list[1].(map[string]any)["name"] != "server.log" {
				t.Errorf("%s has %v", what, files)
			}
		}
		check("the answer", made["attachments"])
		comment := func(c *client) map[string]any {
			t.Helper()
			return c.get(itemPath(item) + "/activity?show=comments").items(t)[0]["comment"].(map[string]any)
		}
		check("the activity", comment(tm.maya)["attachments"])
		path := comments + "/" + made["id"].(string)
		check("an edited comment", tm.jon.patch(path, object{"version": 1, "body": "Look here"}).want(t, http.StatusOK, "").body["attachments"])
		wantText(t, "files of the work item itself", tm.maya.files(item), "")
		if r := tm.maya.download(log).want(t, http.StatusOK, ""); r.raw != "line" {
			t.Errorf("got %q", r.raw)
		}

		// One file can go without the comment, and all of them go with it.
		tm.maya.delete(attachmentPath(log)).want(t, http.StatusForbidden, "forbidden")
		tm.priya.delete(attachmentPath(log)).want(t, http.StatusNoContent, "")
		if got := comment(tm.maya)["attachments"].([]any); len(got) != 1 {
			t.Errorf("left %v", got)
		}
		tm.jon.delete(path).want(t, http.StatusNoContent, "")
		tm.maya.download(image).want(t, http.StatusNotFound, "not_found")

		// Someone who changes their mind takes a file back that waits.
		tm.jon.delete(attachmentPath(tm.jon.unposted(item, "wrong.txt", "x"))).want(t, http.StatusNoContent, "")
		tm.work(t, nil, "storage.remove")
		wantStored(t, stored, 0)
	})
}

// unsized hides the size of a content, so that it is sent without a Content-Length.
type unsized struct{ io.Reader }

// endless counts how much of it was read. The client may still be reading when it has its answer.
type endless struct{ read atomic.Int64 }

func (e *endless) Read(p []byte) (int, error) {
	e.read.Add(int64(len(p)))
	return len(p), nil
}

// E08-REQ-02
func TestTooLargeFiles(t *testing.T) {
	t.Parallel()
	onEveryStorage(t, func(t *testing.T, tm team, stored contents) {
		tm.rafi.createProject("WEB")
		item := tm.rafi.createItem("WEB", "Large")
		if got := tm.client(t).get("/api/v1/instance").body["max_file_bytes"]; got != float64(maxFileBytes) {
			t.Errorf("the limit is %v", got)
		}
		exact := strings.Repeat("x", maxFileBytes)
		tm.rafi.sendFile(http.MethodPost, attachPath(item, "exact"), unsized{strings.NewReader(exact)}).want(t, http.StatusCreated, "")
		tm.rafi.attach(item, "sized", exact).want(t, http.StatusCreated, "")

		// With a size the answer comes before the content: the server never asks for it.
		conn := tm.rafi.dial(t)
		fmt.Fprintf(conn, "POST %s HTTP/1.1\r\nHost: x\r\nCookie: %s\r\nContent-Length: %d\r\n\r\n", attachPath(item, "x"), tm.rafi.cookies(), maxFileBytes+1)
		answer := make([]byte, 12)
		if _, err := io.ReadFull(conn, answer); err != nil || string(answer) != "HTTP/1.1 413" {
			t.Errorf("answered %q, %v", answer, err)
		}
		// Without one, it comes as soon as the limit is reached.
		body := &endless{}
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, tm.url+attachPath(item, "x"), unsized{body})
		if err != nil {
			t.Fatal(err)
		}
		if res, err := tm.rafi.http.Do(req); err == nil {
			raw, _ := io.ReadAll(res.Body)
			_ = res.Body.Close()
			if res.StatusCode != http.StatusRequestEntityTooLarge || !strings.Contains(string(raw), "file_too_large") || !strings.Contains(string(raw), "larger than 1 MB") {
				t.Errorf("answered %d %s", res.StatusCode, raw)
			}
		} // Otherwise the server closed the connection while the client was still sending.
		if read := body.read.Load(); read > 20*maxFileBytes {
			t.Errorf("read %d bytes", read)
		}
		wantText(t, "files", tm.rafi.files(item), "exact sized")
		wantStored(t, stored, 2)
		// Other requests keep their own, smaller limit.
		tm.rafi.comment(item, strings.Repeat("x", 2<<20)).want(t, http.StatusRequestEntityTooLarge, "request_too_large")
	})
}

func (c *client) dial(t *testing.T) net.Conn {
	t.Helper()
	conn, err := net.Dial("tcp", strings.TrimPrefix(c.url, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	_ = conn.SetDeadline(time.Now().Add(30 * time.Second))
	return conn
}

func (c *client) cookies() string {
	c.t.Helper()
	u, err := url.Parse(c.url)
	if err != nil {
		c.t.Fatal(err)
	}
	var list []string
	for _, cookie := range c.http.Jar.Cookies(u) {
		list = append(list, cookie.Name+"="+cookie.Value)
	}
	return strings.Join(list, "; ")
}

// E08-REQ-04: whatever a file says about itself, no browser runs it.
func TestDangerousFiles(t *testing.T) {
	t.Parallel()
	onEveryStorage(t, func(t *testing.T, tm team, _ contents) {
		tm.rafi.createProject("WEB")
		item := tm.rafi.createItem("WEB", "Danger")
		const script = "<script>alert(1)</script>"
		svg := `<svg xmlns="http://www.w3.org/2000/svg">` + script + `</svg>`
		for name, content := range map[string]string{
			"page.html": "<html>" + script, "image.svg": svg, "photo.png": "<html>" + script, "photo.jpg": svg, "page.pdf": "%PDF-1.7", "text.txt": "hello", "empty": "",
			"polyglot.gif": "GIF8" + script, "script.js": "alert(1)",
		} {
			a := tm.rafi.attach(item, name, content).want(t, http.StatusCreated, "").body
			r := tm.rafi.download(a).want(t, http.StatusOK, "")
			if a["is_image"] != false || r.raw != content || r.header.Get("Content-Type") != "application/octet-stream" ||
				!strings.HasPrefix(r.header.Get("Content-Disposition"), "attachment") || r.header.Get("X-Content-Type-Options") != "nosniff" ||
				!strings.Contains(r.header.Get("Content-Security-Policy"), "sandbox") {
				t.Errorf("%s is %v and comes as %v", name, a, r.header)
			}
		}
		// A picture stays one with any name, and still runs nothing.
		a := tm.rafi.attach(item, "page.html", string(pngOf(2, 2))+script).want(t, http.StatusCreated, "").body
		r := tm.rafi.download(a)
		if a["is_image"] != true || r.header.Get("Content-Type") != "image/png" || r.header.Get("X-Content-Type-Options") != "nosniff" || !strings.Contains(r.header.Get("Content-Security-Policy"), "sandbox") {
			t.Errorf("a picture called page.html is %v and comes as %v", a, r.header)
		}
	})
}

// E08-REQ-05
func TestFileNames(t *testing.T) {
	t.Parallel()
	onEveryStorage(t, func(t *testing.T, tm team, stored contents) {
		tm.rafi.createProject("WEB")
		item := tm.rafi.createItem("WEB", "Names")
		for given, want := range map[string]string{
			"../../../etc/passwd": "passwd", `..\..\boot.ini`: "boot.ini", "a\r\nSet-Cookie: x=y": "a  Set-Cookie: x=y", "レポート 📎 تقرير.pdf": "レポート 📎 تقرير.pdf",
			strings.Repeat("n", 900) + ".txt": strings.Repeat("n", 196) + ".txt", `quote"; filename=x.exe`: `quote"; filename=x.exe`, "..": "file",
		} {
			a := tm.rafi.attach(item, given, given).want(t, http.StatusCreated, "").body
			r := tm.rafi.download(a).want(t, http.StatusOK, "")
			_, params, err := mime.ParseMediaType(r.header.Get("Content-Disposition"))
			if a["name"] != want || err != nil || params["filename"] != want || r.header.Get("Set-Cookie") != "" || r.raw != given {
				t.Errorf("%q is called %q and sent as %q (%v), want %q", given, a["name"], r.header.Get("Content-Disposition"), err, want)
			}
		}
		tm.rafi.sendFile(http.MethodPost, itemPath(item)+"/attachments", strings.NewReader("x")).want(t, http.StatusUnprocessableEntity, "validation_failed")
		tm.rafi.attach(item, strings.Repeat("n", 1001), "x").want(t, http.StatusUnprocessableEntity, "validation_failed")
		workspace := tm.text(t, "SELECT id::text FROM workspaces")
		for _, name := range stored(t) {
			folder, id, _ := strings.Cut(strings.TrimPrefix(name, "files/"), "/")
			if _, err := uuid.Parse(id); err != nil || folder != workspace {
				t.Errorf("stored as %q", name)
			}
		}
	})
}

// E08-REQ-05: large files do not need more memory than small ones.
func TestLargeFilesNeedLittleMemory(t *testing.T) {
	const size = 300 << 20
	for _, place := range []string{"disk", "s3"} {
		t.Run(place, func(t *testing.T) {
			tm := startTeam(t, func(cfg *config.App) {
				cfg.MaxFileBytes = size
				if place == "s3" {
					s3 := config.S3(s3test.New(t))
					cfg.S3 = &s3
				}
			})
			tm.rafi.createProject("WEB")
			item := tm.rafi.createItem("WEB", "Large")
			runtime.GC()
			var before, now runtime.MemStats
			runtime.ReadMemStats(&before)
			stop, peak := make(chan struct{}), make(chan uint64)
			go func() {
				highest := uint64(0)
				for {
					select {
					case <-stop:
						peak <- highest
						return
					case <-time.After(20 * time.Millisecond):
						runtime.ReadMemStats(&now)
						highest = max(highest, now.HeapInuse)
					}
				}
			}()
			a := tm.rafi.sendFile(http.MethodPost, attachPath(item, "large"), unsized{io.LimitReader(&endless{}, size)}).want(t, http.StatusCreated, "").body
			res, err := tm.rafi.http.Get(tm.url + attachmentPath(a) + "/file")
			if err != nil {
				t.Fatal(err)
			}
			n, err := io.Copy(io.Discard, res.Body)
			_ = res.Body.Close()
			close(stop)
			if highest := <-peak; n != size || err != nil || highest > before.HeapInuse+64<<20 {
				t.Errorf("%d bytes arrived (%v) and needed %d MB of memory", n, err, (highest-before.HeapInuse)>>20)
			}
		})
	}
}

// E08-REQ-06: without S3, only files do not work.
func TestS3Away(t *testing.T) {
	t.Parallel()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := l.Addr().String()
	_ = l.Close() // nobody listens there now
	tm := startTeam(t, func(cfg *config.App) {
		cfg.S3 = &config.S3{Endpoint: &url.URL{Scheme: "http", Host: address}, Region: "us-east-1", Bucket: "files", AccessKey: "a", SecretKey: "secret"}
	})
	if err := tm.app.files.Check(t.Context()); err == nil {
		t.Error("the check at the start finds nothing wrong")
	}
	tm.rafi.createProject("WEB")
	item := tm.rafi.createItem("WEB", "Works")
	if r := tm.rafi.attach(item, "x.txt", "x").want(t, http.StatusServiceUnavailable, "storage_unavailable"); !strings.Contains(r.raw, "Everything else still works") {
		t.Errorf("answered %s", r.raw)
	}
	tm.rafi.sendFile(http.MethodPut, "/api/v1/me/picture", bytes.NewReader(pngOf(2, 2))).want(t, http.StatusServiceUnavailable, "storage_unavailable")
	if n := tm.count(t, "SELECT (SELECT count(*) FROM files) + (SELECT count(*) FROM user_files)"); n != 0 {
		t.Errorf("%d files are left in the database", n)
	}

	// Files that were stored before cannot be opened, but deleted. The work item works as ever.
	tm.exec(t, `INSERT INTO files (id, workspace_id, state, owner_type, owner_id, location, name, size, created_by)
		SELECT gen_random_uuid(), workspace_id, 'ready', 'work_item', id, 's3', 'old.txt', 1, created_by FROM work_items`)
	tm.exec(t, "INSERT INTO work_item_attachments (file_id, workspace_id, work_item_id) SELECT id, workspace_id, owner_id FROM files")
	wantText(t, "files", tm.rafi.files(item), "old.txt")
	old := tm.rafi.get(itemPath(item) + "/attachments").items(t)[0]
	tm.rafi.download(old).want(t, http.StatusServiceUnavailable, "storage_unavailable")
	tm.rafi.delete(attachmentPath(old)).want(t, http.StatusNoContent, "")
	tm.rafi.comment(item, "Still here").want(t, http.StatusCreated, "")
	tm.rafi.patch(itemPath(item), object{"version": 1, "title": "Still works"}).want(t, http.StatusOK, "")
}

// E08-REQ-06: files from before S3 was configured stay on the disk and keep working, and those in S3
// say what is missing when the settings are gone.
func TestStorageChanges(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	item := tm.rafi.createItem("WEB", "Moves")
	old := tm.rafi.attach(item, "old.txt", "old").want(t, http.StatusCreated, "").body
	tm.exec(t, "UPDATE files SET location = 's3'")
	tm.rafi.download(old).want(t, http.StatusServiceUnavailable, "storage_unavailable")
	tm.exec(t, "UPDATE files SET location = 'disk'")
	if err := os.Remove(filepath.Join(tm.app.cfg.DataDir, tm.onDisk(t)[0])); err != nil {
		t.Fatal(err)
	}
	tm.rafi.download(old).want(t, http.StatusGone, "file_lost")

	bucket := s3test.New(t)
	both := startTeam(t, func(cfg *config.App) {
		s3 := config.S3(bucket)
		cfg.S3 = &s3
	})
	both.rafi.createProject("WEB")
	item = both.rafi.createItem("WEB", "Both")
	first := both.rafi.attach(item, "first.txt", "first").want(t, http.StatusCreated, "").body
	name := bucket.Names(t)[0]
	path := filepath.Join(both.app.cfg.DataDir, name)
	if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, []byte("disk"), 0o600)); err != nil {
		t.Fatal(err)
	}
	both.exec(t, "UPDATE files SET location = 'disk'")
	both.rafi.attach(item, "second.txt", "second").want(t, http.StatusCreated, "")
	if r := both.rafi.download(first).want(t, http.StatusOK, ""); r.raw != "disk" {
		t.Errorf("got %q", r.raw)
	}
	// The one that is in the wrong place is swept away, and the others stay.
	both.work(t, nil, "storage.sweep_all")
	both.work(t, nil, "storage.sweep")
	if files := both.onDisk(t); len(files) != 1 {
		t.Errorf("the disk has %q", files)
	}
}

// E17-REQ-11: after a restore, the files are listed whose content did not come back. What people
// called them stays private.
func TestMissingFiles(t *testing.T) {
	t.Parallel()
	onEveryStorage(t, func(t *testing.T, tm team, stored contents) {
		tm.rafi.createProject("WEB")
		item := tm.rafi.createItem("WEB", "With files")
		tm.rafi.attach(item, "kept.txt", "kept").want(t, http.StatusCreated, "")
		lost := tm.rafi.attach(item, "salaries.txt", "lost").want(t, http.StatusCreated, "").body
		tm.rafi.sendFile(http.MethodPut, "/api/v1/me/picture", bytes.NewReader(pngOf(2, 2))).want(t, http.StatusOK, "")
		// An upload that has just begun has no content yet, and nobody misses it.
		tm.exec(t, `INSERT INTO files (id, workspace_id, owner_type, owner_id, location, name) SELECT gen_random_uuid(), id, 'work_item', id, 'disk', 'arriving' FROM workspaces LIMIT 1`)

		check := func(wantTotal int, want ...string) {
			t.Helper()
			var ids []string
			total, err := tm.app.files.Missing(t.Context(), func(f storage.File) { ids = append(ids, f.ID.String()) })
			if err != nil || total != wantTotal || !slices.Equal(ids, want) {
				t.Errorf("%q of %d are missing (%v), want %q of %d", ids, total, err, want, wantTotal)
			}
		}
		check(3)
		var picture string
		if err := tm.owner.QueryRow(t.Context(), "SELECT id FROM user_files").Scan(&picture); err != nil {
			t.Fatal(err)
		}
		for _, name := range stored(t) {
			if strings.HasSuffix(name, lost["id"].(string)) || strings.HasSuffix(name, picture) {
				if err := tm.removeContent(t, name); err != nil {
					t.Fatal(err)
				}
			}
		}
		check(3, picture, lost["id"].(string))
	})
}

// removeContent deletes a content behind the back of the server.
func (i *instance) removeContent(t *testing.T, name string) error {
	t.Helper()
	s3 := i.app.cfg.S3
	if s3 == nil {
		return os.Remove(filepath.Join(i.app.cfg.DataDir, name))
	}
	return s3test.Bucket(*s3).Client(t).RemoveObject(t.Context(), s3.Bucket, name, minio.RemoveObjectOptions{})
}

// The command for whoever restores: a table without names, and an exit code.
func TestMissingFilesCommand(t *testing.T) {
	d, dir := dbtest.New(t), t.TempDir()
	for name, value := range map[string]string{
		"PACETION_BASE_URL": "http://localhost:8080", "PACETION_DATABASE_URL": d.AppURL(), "PACETION_DATA_DIR": dir, "PACETION_SECRET_KEY": secretKey, "PACETION_INTERNAL_SECRET": secretKey,
	} {
		t.Setenv(name, value)
	}
	var stdout, stderr bytes.Buffer
	if err := run(t.Context(), []string{"missing-files"}, &stdout, &stderr); err != nil || !strings.Contains(stdout.String(), "All 0 files are there") {
		t.Errorf("got %q, %v", stdout.String(), err)
	}
	owner := dbtest.Pool(t, d.OwnerURL())
	if _, err := owner.Exec(t.Context(), `WITH w AS (INSERT INTO workspaces (id, name, slug) VALUES (gen_random_uuid(), 'Acme', 'acme') RETURNING id)
		INSERT INTO files (id, workspace_id, owner_type, owner_id, location, name, state, size) SELECT gen_random_uuid(), id, 'work_item', id, 'disk', 'salaries.txt', 'ready', 42 FROM w`); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	err := run(t.Context(), []string{"missing-files"}, &stdout, &stderr)
	if !errors.Is(err, errFilesMissing) || !strings.Contains(err.Error(), "1 of 1 files are missing") {
		t.Errorf("got %v", err)
	}
	// Whoever cannot look must not say that files are missing.
	t.Setenv("PACETION_SECRET_KEY", "")
	if err := run(t.Context(), []string{"missing-files"}, io.Discard, &stderr); err == nil || errors.Is(err, errFilesMissing) {
		t.Errorf("without a key: got %v", err)
	}
	if text := stdout.String(); !strings.Contains(text, "work_item") || !strings.Contains(text, "42") || strings.Contains(text, "salaries") {
		t.Errorf("got %q", text)
	}
}

// E08-REQ-08: a connection that breaks leaves nothing.
func TestInterruptedUploads(t *testing.T) {
	t.Parallel()
	onEveryStorage(t, func(t *testing.T, tm team, stored contents) {
		tm.rafi.createProject("WEB")
		item := tm.rafi.createItem("WEB", "Broken")
		conn := tm.rafi.dial(t)
		fmt.Fprintf(conn, "POST %s HTTP/1.1\r\nHost: x\r\nCookie: %s\r\nContent-Length: 1000000\r\n\r\n%s", attachPath(item, "half"), tm.rafi.cookies(), strings.Repeat("x", 500_000))
		wait := func(what, query string, want int) {
			t.Helper()
			for deadline := time.Now().Add(20 * time.Second); tm.count(t, query) != want; time.Sleep(20 * time.Millisecond) {
				if time.Now().After(deadline) {
					t.Fatal(what)
				}
			}
		}
		wait("the upload does not begin", "SELECT count(*) FROM files WHERE state = 'pending'", 1)
		wantText(t, "files", tm.rafi.files(item), "")
		_ = conn.Close()
		wait("the row stays", "SELECT count(*) FROM files", 0)
		tm.work(t, nil, "storage.remove")
		wantStored(t, stored, 0)

		// The work item can go while its file arrives.
		body, in := io.Pipe()
		done := make(chan response)
		go func() { done <- tm.rafi.sendFile(http.MethodPost, attachPath(item, "late"), body) }()
		if _, err := in.Write([]byte("first half")); err != nil {
			t.Fatal(err)
		}
		wait("the upload does not begin", "SELECT count(*) FROM files WHERE state = 'pending'", 1)
		tm.rafi.archive(item["id"].(string))
		_ = in.Close()
		(<-done).want(t, http.StatusNotFound, "not_found")
		if n := tm.count(t, "SELECT count(*) FROM files"); n != 0 {
			t.Errorf("%d files are left", n)
		}
	})
}

// E08-REQ-08, E08-REQ-10: what a killed server leaves is gone within a day, and so are files whose
// owner is gone, whoever deleted it.
func TestTidyStorage(t *testing.T) {
	t.Parallel()
	onEveryStorage(t, func(t *testing.T, tm team, stored contents) {
		tm.rafi.createProject("WEB")
		item, gone := tm.rafi.createItem("WEB", "Stays"), tm.rafi.createItem("WEB", "Goes")
		kept := tm.rafi.attach(item, "kept.txt", "kept").want(t, http.StatusCreated, "").body
		tm.rafi.attach(gone, "gone.txt", "gone").want(t, http.StatusCreated, "")
		waiting, old := tm.rafi.unposted(item, "waiting.txt", "x"), tm.rafi.unposted(item, "old.txt", "x")
		tm.rafi.sendFile(http.MethodPut, "/api/v1/me/picture", bytes.NewReader(pngOf(2, 2))).want(t, http.StatusOK, "")
		logo := tm.rafi.sendFile(http.MethodPut, acme+"/logo?version=1", bytes.NewReader(pngOf(2, 2))).want(t, http.StatusOK, "").body
		// The server was killed before the owner took them.
		tm.rafi.attach(item, "untaken.txt", "x").want(t, http.StatusCreated, "")
		tm.exec(t, "DELETE FROM work_item_attachments WHERE file_id = (SELECT id FROM files WHERE name = 'untaken.txt')")
		tm.exec(t, "UPDATE files SET state = 'stored' WHERE name = 'untaken.txt'")
		tm.exec(t, "INSERT INTO user_files (id, user_id, location, name, state, created_at) SELECT gen_random_uuid(), id, 'disk', 'untaken', 'stored', now() - INTERVAL '1 day' FROM users LIMIT 1")
		tm.exec(t, "UPDATE files SET created_at = now() - INTERVAL '1 day' WHERE name IN ('untaken.txt', 'waiting.txt')")
		wantStored(t, stored, 7)
		tm.exec(t, "DELETE FROM work_items WHERE title = 'Goes'") // as another module may do it
		tm.exec(t, "UPDATE files SET created_at = now() - INTERVAL '8 days' WHERE name = 'old.txt'")
		insert := `INSERT INTO files (id, workspace_id, owner_type, owner_id, location, name, created_at) SELECT gen_random_uuid(), id, 'work_item', id, 'disk', $1, now() - $2::interval FROM workspaces`
		tm.exec(t, insert, "killed", 24*time.Hour)
		tm.exec(t, insert, "running", time.Hour)
		tm.exec(t, "INSERT INTO user_files (id, user_id, location, name, created_at) SELECT gen_random_uuid(), id, 'disk', 'killed', now() - INTERVAL '1 day' FROM users LIMIT 1")

		tm.work(t, nil, "storage.tend_all")
		tm.work(t, nil, "storage.tend")
		tm.work(t, nil, "storage.remove")
		rows, _ := tm.owner.Query(t.Context(), "SELECT name FROM files ORDER BY name")
		var names []string
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				t.Fatal(err)
			}
			names = append(names, name)
		}
		if !slices.Equal(names, []string{"kept.txt", "logo.png", "running", "waiting.txt"}) {
			t.Errorf("left %q", names)
		}
		if n := tm.count(t, "SELECT count(*) FROM user_files"); n != 1 {
			t.Errorf("%d pictures are left", n)
		}
		wantStored(t, stored, 4)
		tm.rafi.download(kept).want(t, http.StatusOK, "")
		tm.rafi.get(acme+"/logo/"+logo["logo_id"].(string)).want(t, http.StatusOK, "")
		tm.rafi.delete(attachmentPath(waiting)).want(t, http.StatusNoContent, "")
		tm.rafi.delete(attachmentPath(old)).want(t, http.StatusNotFound, "not_found")

		// Contents that the database has never heard of go too, but not those of other installations.
		tm.exec(t, "DELETE FROM river_job")
		tm.exec(t, "DELETE FROM files WHERE name = 'kept.txt'")
		tm.exec(t, "UPDATE users SET picture_id = NULL")
		tm.exec(t, "DELETE FROM user_files")
		tm.work(t, nil, "storage.sweep_all")
		tm.work(t, nil, "storage.sweep")
		if left := stored(t); len(left) != 1 || !strings.HasSuffix(left[0], logo["logo_id"].(string)) {
			t.Errorf("left %q", left)
		}
		tm.exec(t, "DELETE FROM river_job")
		tm.exec(t, "DELETE FROM workspaces")
		tm.work(t, nil, "storage.sweep_all")
		wantStored(t, stored, 1)
	})
}

// E08-REQ-10: while a backup is made, no content disappears.
func TestBackupHoldsContents(t *testing.T) {
	t.Parallel()
	tm := startTeam(t)
	tm.rafi.createProject("WEB")
	item := tm.rafi.createItem("WEB", "Backup")
	a := tm.rafi.attach(item, "a.txt", "a").want(t, http.StatusCreated, "").body
	unlock, err := db.ShareFiles(t.Context(), tm.owner)
	if err != nil {
		t.Fatal(err)
	}
	tm.rafi.delete(attachmentPath(a)).want(t, http.StatusNoContent, "")
	tm.rafi.download(a).want(t, http.StatusNotFound, "not_found") // gone at once for people
	worker := tm.startWorker(t, nil)
	const waiting = "SELECT count(*) FROM river_job WHERE kind = 'storage.remove' AND state = 'scheduled'"
	for deadline := time.Now().Add(20 * time.Second); tm.count(t, waiting) == 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the deletion does not wait for the backup")
		}
	}
	_ = worker.Stop(context.Background())
	wantStored(t, tm.onDisk, 1)
	unlock()
	tm.exec(t, "UPDATE river_job SET state = 'available', scheduled_at = now() WHERE kind = 'storage.remove'")
	tm.work(t, nil, "storage.remove")
	wantStored(t, tm.onDisk, 0)
}

// E08-REQ-10
func TestPurgeTakesFilesAlong(t *testing.T) {
	t.Parallel()
	onEveryStorage(t, func(t *testing.T, tm team, stored contents) {
		tm.rafi.createProject("WEB")
		item := tm.rafi.createItem("WEB", "Purge")
		tm.rafi.attach(item, "a.txt", "a").want(t, http.StatusCreated, "")
		tm.rafi.unposted(item, "b.txt", "b")
		tm.rafi.sendFile(http.MethodPut, acme+"/logo?version=1", bytes.NewReader(pngOf(2, 2))).want(t, http.StatusOK, "")
		tm.rafi.sendFile(http.MethodPut, "/api/v1/me/picture", bytes.NewReader(pngOf(2, 2))).want(t, http.StatusOK, "")
		wantStored(t, stored, 4)
		tm.exec(t, "UPDATE workspaces SET archived_at = now() - INTERVAL '90 days'")
		tm.work(t, nil, "workspace.purge")
		tm.work(t, nil, "storage.remove_all")
		wantStored(t, stored, 1) // the picture belongs to the person
		folders, err := os.ReadDir(filepath.Join(tm.app.cfg.DataDir, "files"))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			t.Fatal(err)
		}
		for _, folder := range folders {
			if folder.Name() != "people" {
				t.Errorf("the folder %s is left", folder.Name())
			}
		}
	})
}

// E08-REQ-10, INV-4
func TestExportHasFiles(t *testing.T) {
	t.Parallel()
	onEveryStorage(t, func(t *testing.T, tm team, stored contents) {
		tm.rafi.createProject("WEB")
		item := tm.rafi.createItem("WEB", "Export")
		a := tm.jon.attach(item, "../nul.txt", "first").want(t, http.StatusCreated, "").body
		b := tm.jon.unposted(item, "レポート.pdf", "second")
		tm.jon.post(itemPath(item)+"/comments", object{"body": "Look", "attachment_ids": []any{b["id"]}}).want(t, http.StatusCreated, "")
		dots := tm.jon.attach(item, ". .", "third").want(t, http.StatusCreated, "").body
		tm.jon.unposted(item, "unposted.txt", "secret")
		tm.jon.sendFile(http.MethodPut, "/api/v1/me/picture", bytes.NewReader(pngOf(2, 2))).want(t, http.StatusOK, "")
		logo := tm.rafi.sendFile(http.MethodPut, acme+"/logo?version=1", bytes.NewReader(pngOf(2, 2))).want(t, http.StatusOK, "").body
		tm.rafi.remove(tm.rafi.member("jon@company.com")).want(t, http.StatusNoContent, "")
		files := unzip(t, tm.rafi.get(filePath(tm.export(t, "completed"))).want(t, http.StatusOK, "").raw)
		var got []string
		for _, name := range slices.Sorted(maps.Keys(files)) {
			if strings.HasPrefix(name, "files/") {
				got = append(got, name)
			}
		}
		first, second := fmt.Sprintf("files/%s/_nul.txt", a["id"]), fmt.Sprintf("files/%s/レポート.pdf", b["id"])
		third := fmt.Sprintf("files/%s/file", dots["id"])
		if want := []string{first, second, third, fmt.Sprintf("files/%s/logo.png", logo["logo_id"])}; !slices.Equal(got, want) {
			t.Errorf("the export has %q, want %q", got, want)
		}
		if files[first] != "first" || files[second] != "second" || files[third] != "third" {
			t.Errorf("contents %q, %q and %q", files[first], files[second], files[third])
		}
		rows := rowsOf(t, files, "files")
		if len(rows) != 4 || rows[0]["name"] != "nul.txt" || rows[0]["owner_id"] != item["id"] || rows[0]["created_by"] == nil || rows[0]["location"] != nil {
			t.Errorf("files.json has %v", rows)
		}
		known := false
		for _, p := range rowsOf(t, files, "people") {
			known = known || p["id"] == rows[0]["created_by"] && p["name"] == "Jon"
		}
		if !known {
			t.Error("people.json does not know who uploaded a file")
		}
		if links := rowsOf(t, files, "work_item_attachments"); len(links) != 3 || links[0]["comment_id"] != nil || links[1]["comment_id"] == nil {
			t.Errorf("work_item_attachments.json has %v", links)
		}
		if rowsOf(t, files, "workspaces")[0]["logo_id"] != logo["logo_id"] {
			t.Error("the workspace has no logo")
		}
		if text := files["README.txt"]; !strings.Contains(text, "files/<id>/ has one file each") || !strings.Contains(text, "user_files:") {
			t.Errorf("README.txt says %s", text)
		}

		// One that is lost does not stop the others.
		tm.exec(t, "UPDATE workspaces SET logo_id = NULL")
		tm.exec(t, "UPDATE files SET id = gen_random_uuid() WHERE name = 'logo.png'")
		tm.exec(t, "DELETE FROM river_job")
		files = unzip(t, tm.rafi.get(filePath(tm.export(t, "completed"))).want(t, http.StatusOK, "").raw)
		if files[first] != "first" || !strings.Contains(files["README.txt"], "/logo.png: The content was deleted while the export was made, or is lost.") {
			t.Errorf("README.txt does not say what is lost: %s", files["README.txt"])
		}
	})
}

func pngOf(width, height int) []byte {
	m := image.NewNRGBA(image.Rect(0, 0, width, height))
	for n := range m.Pix {
		m.Pix[n] = uint8(n * 40)
	}
	var out bytes.Buffer
	if err := png.Encode(&out, m); err != nil {
		panic(err)
	}
	return out.Bytes()
}

// pngHeader is the beginning of a PNG that claims to be very large.
func pngHeader(width, height uint32) []byte {
	raw := pngOf(1, 1)
	binary.BigEndian.PutUint32(raw[16:], width)
	binary.BigEndian.PutUint32(raw[20:], height)
	binary.BigEndian.PutUint32(raw[29:], crc32.ChecksumIEEE(raw[12:29]))
	return raw
}

// jpegWithPlace has metadata as phones write them.
func jpegWithPlace(width, height int) []byte {
	m := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := range height {
		for x := range width {
			m.Set(x, y, color.RGBA{uint8(x), uint8(y), 100, 255})
		}
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, m, nil); err != nil {
		panic(err)
	}
	exif := "Exif\x00\x00MM\x00\x2a\x00\x00\x00\x08\x00\x00GPS 6.2088 S 106.8456 E"
	return slices.Concat(out.Bytes()[:2], []byte{0xFF, 0xE1, 0, byte(len(exif) + 2)}, []byte(exif), out.Bytes()[2:])
}

// webpImage is the smallest WebP image: one pixel.
var webpImage, _ = base64.StdEncoding.DecodeString("UklGRhoAAABXRUJQVlA4TA0AAAAvAAAAEAcQERGIiP4HAA==")

// E08-REQ-09
func TestPictures(t *testing.T) {
	t.Parallel()
	onEveryStorage(t, func(t *testing.T, tm team, stored contents) {
		tm.rafi.createProject("WEB")
		tm.rafi.createProject("SEC", object{"visibility": "private"})
		tm.rafi.put(projects+"/SEC/members/"+tm.id(t, "ben@agency.co"), nil).want(t, http.StatusNoContent, "")
		const mine = "/api/v1/me/picture"
		set := func(c *client, content []byte) response {
			return c.sendFile(http.MethodPut, mine, bytes.NewReader(content))
		}
		look := func(c *client, id any) (image.Config, string, response) {
			t.Helper()
			r := c.get(acme+"/pictures/"+id.(string)).want(t, http.StatusOK, "")
			cfg, format, err := image.DecodeConfig(strings.NewReader(r.raw))
			if err != nil {
				t.Fatal(err)
			}
			return cfg, format, r
		}
		people := func(c *client) string {
			t.Helper()
			var names []string
			for _, p := range c.get(acme+"/pictures").want(t, http.StatusOK, "").items(t) {
				names = append(names, tm.text(t, "SELECT name FROM users WHERE id = '"+p["user_id"].(string)+"'"))
			}
			slices.Sort(names)
			return strings.Join(names, " ")
		}

		first := set(tm.jon, jpegWithPlace(900, 300)).want(t, http.StatusOK, "").body["picture_id"]
		cfg, format, r := look(tm.maya, first)
		if cfg.Width != 256 || cfg.Height != 256 || format != "jpeg" || strings.Contains(r.raw, "GPS") || strings.Contains(r.raw, "Exif") {
			t.Errorf("the picture is a %s of %dx%d", format, cfg.Width, cfg.Height)
		}
		if h := r.header; h.Get("Content-Type") != "image/jpeg" || !strings.HasPrefix(h.Get("Cache-Control"), "private, max-age=") || !strings.Contains(h.Get("Cache-Control"), "immutable") {
			t.Errorf("sent as %v", h)
		}
		wantText(t, "pictures for maya", people(tm.maya), "Jon")
		// Another one has another address, and replaces it.
		second := set(tm.jon, pngOf(100, 40)).want(t, http.StatusOK, "").body["picture_id"]
		if cfg, format, _ := look(tm.jon, second); cfg.Width != 40 || cfg.Height != 40 || format != "png" || second == first {
			t.Errorf("the second picture is a %s of %dx%d", format, cfg.Width, cfg.Height)
		}
		tm.maya.get(acme+"/pictures/"+first.(string)).want(t, http.StatusNotFound, "not_found")
		set(tm.jon, webpImage).want(t, http.StatusOK, "")

		// What is refused changes nothing.
		for name, tc := range map[string]struct {
			content []byte
			status  int
			code    string
		}{
			"20,000 x 20,000": {pngHeader(20_000, 20_000), http.StatusUnprocessableEntity, "validation_failed"},
			"no picture":      {[]byte("hello"), http.StatusUnprocessableEntity, "validation_failed"},
			"svg":             {[]byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`), http.StatusUnprocessableEntity, "validation_failed"},
			"gif":             {[]byte("GIF89a\x01\x00\x01\x00\x00\x00\x00;"), http.StatusUnprocessableEntity, "validation_failed"},
			"broken":          {pngOf(300, 300)[:200], http.StatusUnprocessableEntity, "validation_failed"},
			"empty":           {nil, http.StatusUnprocessableEntity, "validation_failed"},
			"6 MB":            {make([]byte, 6<<20), http.StatusRequestEntityTooLarge, "file_too_large"},
		} {
			if r := set(tm.jon, tc.content); r.status != tc.status || r.code() != tc.code {
				t.Errorf("%s: %d %s", name, r.status, r.raw)
			}
		}
		if r := set(tm.jon, pngHeader(20_000, 20_000)); !strings.Contains(r.raw, "40 megapixels") {
			t.Errorf("answered %s", r.raw)
		}
		third := tm.jon.get("/api/v1/me").body["picture_id"]
		look(tm.jon, third)

		// Guests see the people of their projects.
		hidden := set(tm.maya, pngOf(3, 3)).want(t, http.StatusOK, "").body["picture_id"]
		own := set(tm.ben, pngOf(3, 3)).want(t, http.StatusOK, "").body["picture_id"]
		set(tm.rafi, pngOf(3, 3)).want(t, http.StatusOK, "")
		wantText(t, "pictures for priya", people(tm.priya), "Ben Jon Maya Rafi Pratama")
		wantText(t, "pictures for ben", people(tm.ben), "Ben Rafi Pratama")
		look(tm.ben, own)
		tm.ben.get(acme+"/pictures/"+hidden.(string)).want(t, http.StatusNotFound, "not_found")
		stranger := tm.addUser(t, "stranger@company.com")
		stranger.post("/api/v1/workspaces", object{"name": "Other", "slug": "other"}).want(t, http.StatusCreated, "")
		stranger.get("/api/v1/workspaces/other/pictures/"+third.(string)).want(t, http.StatusNotFound, "not_found")

		tm.jon.delete(mine).want(t, http.StatusOK, "")
		tm.jon.delete(mine).want(t, http.StatusOK, "") // twice is fine
		if got := tm.jon.get("/api/v1/me").body["picture_id"]; got != nil {
			t.Errorf("jon still has %v", got)
		}
		tm.work(t, nil, "storage.remove")
		wantStored(t, stored, 3)
	})
}

// E08-REQ-09
func TestWorkspaceLogo(t *testing.T) {
	t.Parallel()
	onEveryStorage(t, func(t *testing.T, tm team, stored contents) {
		set := func(c *client, version int) response {
			return c.sendFile(http.MethodPut, fmt.Sprintf("%s/logo?version=%d", acme, version), bytes.NewReader(pngOf(300, 300)))
		}
		for _, c := range []*client{tm.maya, tm.ben} {
			set(c, 1).want(t, http.StatusForbidden, "forbidden")
			c.delete(acme+"/logo?version=1").want(t, http.StatusForbidden, "forbidden")
		}
		first := set(tm.priya, 1).want(t, http.StatusOK, "").body
		if first["version"] != 2.0 {
			t.Errorf("version %v", first["version"])
		}
		tm.wantEvent(t, "workspace.updated", first["id"])
		set(tm.rafi, 1).want(t, http.StatusConflict, "version_conflict")
		tm.rafi.delete(acme+"/logo?version=1").want(t, http.StatusConflict, "version_conflict")
		path := acme + "/logo/" + first["logo_id"].(string)
		for _, c := range []*client{tm.maya, tm.ben} {
			if r := c.get(path).want(t, http.StatusOK, ""); r.header.Get("Content-Type") != "image/png" || !strings.Contains(r.header.Get("Cache-Control"), "immutable") {
				t.Errorf("sent as %v", r.header)
			}
			if got := c.get(acme).body["logo_id"]; got != first["logo_id"] {
				t.Errorf("the workspace has the logo %v", got)
			}
		}
		stranger := tm.addUser(t, "stranger@company.com")
		stranger.get(path).want(t, http.StatusNotFound, "not_found")

		second := set(tm.rafi, 2).want(t, http.StatusOK, "").body
		tm.maya.get(path).want(t, http.StatusNotFound, "not_found")
		// The other settings keep it.
		tm.rafi.save(3, object{"name": "Acme Two"}).want(t, http.StatusOK, "")
		if got := tm.rafi.get(acme).body["logo_id"]; got != second["logo_id"] {
			t.Errorf("the logo is %v", got)
		}
		if got := tm.rafi.delete(acme+"/logo?version=4").want(t, http.StatusOK, "").body; got["logo_id"] != nil || got["version"] != 5.0 {
			t.Errorf("without a logo: %v", got)
		}
		tm.work(t, nil, "storage.remove")
		wantStored(t, stored, 0)
	})
}
