package main

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Moccilabs/pacetion/internal/platform/mail"
)

const notificationSettings = acme + "/notification-settings"

// startEmails returns a team with the project WEB that sends emails, and runs background jobs.
func startEmails(t *testing.T, mailer *fakeMailer) team {
	t.Helper()
	tm := startTeam(t, withSMTP)
	tm.rafi.createProject("WEB")
	tm.startWorker(t, mailer)
	return tm
}

// deliver lets five minutes pass, or the pause after a failure, and waits for the emails.
func (tm team) deliver(t *testing.T) {
	t.Helper()
	tm.settle(t)
	tm.age(t)
	tm.runEmails(t)
}

// age makes what waits for an email old enough for one.
func (tm team) age(t *testing.T) {
	t.Helper()
	tm.exec(t, "UPDATE notifications SET shown_at = shown_at - interval '5 minutes' WHERE awaits_email AND shown_at > now() - interval '5 minutes'")
}

// runEmails runs the jobs that send emails now, whenever they are planned.
func (tm team) runEmails(t *testing.T) {
	t.Helper()
	tm.exec(t, "UPDATE river_job SET state = 'available', scheduled_at = now() - interval '1 second' WHERE kind = 'notify.email' AND state IN ('scheduled', 'retryable')")
	tm.waitFor(t, "SELECT count(*) FROM river_job WHERE kind = 'notify.email' AND state IN ('available', 'running')")
}

// waitFor waits until a count is zero.
func (i *instance) waitFor(t *testing.T, query string) {
	t.Helper()
	for deadline := time.Now().Add(time.Minute); i.count(t, query) > 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("still not zero: %s", query)
		}
	}
}

// take returns the emails since the last time.
func (f *fakeMailer) take() []mail.Message {
	f.mu.Lock()
	defer f.mu.Unlock()
	sent := f.sent
	f.sent = nil
	return sent
}

// one returns the only email since the last time.
func (f *fakeMailer) one(t *testing.T, to, subject string) mail.Message {
	t.Helper()
	sent := f.take()
	if len(sent) != 1 {
		t.Fatalf("sent %d emails, want 1: %+v", len(sent), sent)
	}
	if sent[0].To != to || sent[0].Subject != subject {
		t.Errorf("sent %q to %s, want %q to %s", sent[0].Subject, sent[0].To, subject, to)
	}
	return sent[0]
}

func (f *fakeMailer) none(t *testing.T) {
	t.Helper()
	if sent := f.take(); len(sent) != 0 {
		t.Errorf("sent %+v, want nothing", sent)
	}
}

func choice(kind, channel string, on bool) object {
	return object{"kinds": []object{{"kind": kind, channel: on}}}
}

// chosen returns the settings as "email mention:ae assignment:ae status:a …": a is in-app, e is email.
func chosen(body map[string]any) string {
	var parts []string
	if email, ok := body["email"].(map[string]any); ok && email["enabled"] == true {
		parts = append(parts, "email")
	}
	for _, item := range body["kinds"].([]any) {
		kind := item.(map[string]any)
		part := kind["kind"].(string) + ":"
		if kind["in_app"] == true {
			part += "a"
		}
		if kind["email"] == true {
			part += "e"
		}
		parts = append(parts, part)
	}
	return strings.Join(parts, " ")
}

func (c *client) wantChosen(want string) map[string]any {
	c.t.Helper()
	body := c.get(notificationSettings).want(c.t, http.StatusOK, "").body
	if got := chosen(body); got != want {
		c.t.Errorf("the settings are %q, want %q", got, want)
	}
	return body
}

func (c *client) choose(change object) {
	c.t.Helper()
	c.patch(notificationSettings, change).want(c.t, http.StatusOK, "")
}

const defaultChoice = "email mention:ae assignment:ae status:a comment:a due_date:ae cycle:ae"

// E04-REQ-11
func TestNotificationSettings(t *testing.T) {
	t.Parallel()
	mailer := &fakeMailer{}
	tm := startEmails(t, mailer)
	jon := tm.id(t, "jon@company.com")
	if email := tm.jon.wantChosen(defaultChoice)["email"].(map[string]any); email["address"] != "jon@company.com" {
		t.Errorf("emails go to %v", email)
	}

	// Mentions stay in the inbox, and a request with a mistake changes nothing.
	tm.jon.patch(notificationSettings, object{"kinds": []object{{"kind": "status", "in_app": false}, {"kind": "mention", "in_app": false}}}).wantProblem(t, "body.kinds[1].in_app")
	for _, body := range []object{{}, {"kinds": []object{}}, {"kinds": []object{{"kind": "status"}}}, choice("digest", "in_app", false), choice("all", "in_app", false)} {
		tm.jon.patch(notificationSettings, body).want(t, http.StatusUnprocessableEntity, "validation_failed")
	}
	tm.jon.wantChosen(defaultChoice)
	tm.jon.choose(choice("mention", "in_app", true))

	item := tm.maya.createItem("WEB", "Task")
	tm.jon.put(itemPath(item)+"/subscription", object{"following": true}).want(t, http.StatusOK, "")
	everything := func() {
		t.Helper()
		tm.maya.assign(item, jon)
		tm.maya.comment(item, "Hi").want(t, http.StatusCreated, "")
		tm.maya.comment(item, at(jon)).want(t, http.StatusCreated, "")
		tm.maya.setStatus(item, "Working on")
		tm.maya.assign(item, nil)
		tm.maya.setStatus(item, "Backlog")
		tm.settle(t)
		tm.exec(t, "UPDATE notifications SET done_at = now() WHERE reason = 'status'") // or the next change would stretch it
	}
	made := func(want string) {
		t.Helper()
		if got := tm.text(t, "SELECT coalesce(string_agg(DISTINCT reason, ' ' ORDER BY reason), '') FROM notifications WHERE in_app AND user_id = '"+jon+"'"); got != want {
			t.Errorf("notified of %q, want %q", got, want)
		}
		tm.exec(t, "DELETE FROM notifications")
	}
	everything()
	made("assignment comment mention status")
	for _, tc := range []struct{ off, left string }{
		{"status", "assignment comment mention"},
		{"comment", "assignment mention status"},
		{"assignment", "comment mention status"},
	} {
		tm.jon.choose(object{"kinds": []object{{"kind": tc.off, "in_app": false, "email": false}}})
		everything()
		made(tc.left)
		if n := tm.count(t, "SELECT count(*) FROM notifications"); n != 0 {
			t.Errorf("%d notifications without a channel", n)
		}
		tm.jon.choose(choice(tc.off, "in_app", true))
	}
	tm.jon.wantChosen("email mention:ae assignment:a status:a comment:a due_date:ae cycle:ae")

	// Email as a whole goes off, and the choices for each kind stay.
	tm.jon.choose(object{"email_enabled": false})
	tm.jon.wantChosen("mention:ae assignment:a status:a comment:a due_date:ae cycle:ae")
	tm.deliver(t)
	mailer.take()
	everything()
	tm.deliver(t)
	mailer.none(t)
	made("assignment comment mention status")
	tm.jon.choose(object{"email_enabled": true})
	tm.jon.wantChosen("email mention:ae assignment:a status:a comment:a due_date:ae cycle:ae")

	// The settings of the others, and those in another workspace, are their own.
	tm.maya.wantChosen(defaultChoice)
	tm.ben.wantChosen(defaultChoice)
	tm.rafi.post("/api/v1/workspaces", object{"name": "Other", "slug": "other"}).want(t, http.StatusCreated, "")
	tm.rafi.choose(choice("status", "in_app", false))
	if got := chosen(tm.rafi.get("/api/v1/workspaces/other/notification-settings").want(t, http.StatusOK, "").body); got != defaultChoice {
		t.Errorf("in the other workspace the settings are %q", got)
	}
	// INV-1
	tm.jon.get("/api/v1/workspaces/other/notification-settings").want(t, http.StatusNotFound, "not_found")
	tm.jon.patch("/api/v1/workspaces/other/notification-settings", choice("status", "in_app", false)).want(t, http.StatusNotFound, "not_found")
	if n := tm.count(t, "SELECT count(*) FROM events WHERE type LIKE 'notif%' OR type LIKE 'inbox%'"); n != 0 {
		t.Errorf("%d events about private settings", n)
	}
}

// INV-3
func TestNotificationSettingsWithoutSMTP(t *testing.T) {
	t.Parallel()
	tm := startInbox(t)
	if body := tm.jon.wantChosen("mention:a assignment:a status:a comment:a due_date:a cycle:a"); strings.Contains(fmt.Sprint(body), "email") {
		t.Errorf("the settings mention email: %v", body)
	}
	tm.jon.patch(notificationSettings, object{"email_enabled": true}).wantProblem(t, "body.email_enabled")
	tm.jon.patch(notificationSettings, choice("comment", "email", true)).wantProblem(t, "body.kinds[0].email")
	tm.jon.choose(choice("assignment", "in_app", false))
	jon := tm.id(t, "jon@company.com")
	item := tm.maya.createItem("WEB", "Task", object{"assignee_id": jon})
	tm.maya.comment(item, at(jon)).want(t, http.StatusCreated, "")
	tm.settle(t)
	tm.jon.wantTold("", "Maya mention WEB-1 *")
	if n := tm.count(t, "SELECT count(*) FROM river_job WHERE kind = 'notify.email'"); n != 0 {
		t.Errorf("%d emails queued without SMTP", n)
	}
	if n := tm.count(t, "SELECT count(*) FROM notifications WHERE awaits_email OR NOT in_app"); n != 0 {
		t.Errorf("%d notifications for an email that never comes", n)
	}
}

// E04-REQ-12
func TestUnreadNotificationsByEmail(t *testing.T) {
	t.Parallel()
	mailer := &fakeMailer{}
	tm := startEmails(t, mailer)
	jon, ben := tm.id(t, "jon@company.com"), tm.id(t, "ben@agency.co")
	item := tm.maya.createItem("WEB", "Empty <b>state</b>", object{"assignee_id": jon, "due_date": "2030-11-25"})
	for n := range 10 {
		tm.rafi.comment(item, fmt.Sprintf("Look %d %s <img src=x>", n, at(jon))).want(t, http.StatusCreated, "")
	}
	tm.settle(t)
	if n := tm.count(t, "SELECT count(*) FROM river_job WHERE kind = 'notify.email' AND state = 'scheduled' AND scheduled_at BETWEEN now() + interval '4 minutes' AND now() + interval '5 minutes'"); n != 1 {
		t.Fatalf("%d emails are planned in five minutes, want 1", n)
	}
	tm.deliver(t)
	m := mailer.one(t, "jon@company.com", "11 unread notifications in Acme")
	for _, want := range []string{
		"Maya assigned you\nWEB-1 Empty <b>state</b>\nDue 25 Nov 2030\n", "Rafi Pratama mentioned you\nWEB-1 Empty <b>state</b>\nLook 9 @Jon <img src=x>\n",
		"/acme/inbox?notification=" + tm.jon.notifications("")[0]["id"].(string), "/acme/settings/notifications", "Stop emails about mentions: http", "Stop emails about assignments: http",
	} {
		if !strings.Contains(m.Text, want) {
			t.Errorf("the text has no %q:\n%s", want, m.Text)
		}
	}
	if strings.Contains(m.HTML, "<img") || strings.Contains(m.HTML, "<b>") || !strings.Contains(m.HTML, "Empty &lt;b&gt;state&lt;/b&gt;") {
		t.Errorf("the HTML has text that is not escaped:\n%s", m.HTML)
	}
	if strings.Contains(m.Text, "status changes") || m.Unsubscribe == "" {
		t.Errorf("one can stop %q and\n%s", m.Unsubscribe, m.Text)
	}
	tm.deliver(t)
	mailer.none(t) // it was said once

	// What was seen before is not in it, nor what is gone.
	forget := func() { tm.exec(t, "DELETE FROM notifications") }
	forget()
	mention := func(text string) map[string]any {
		return tm.rafi.comment(item, at(jon)+text).want(t, http.StatusCreated, "").body
	}
	mention("read")
	mention("done")
	mention("snoozed")
	deleted := mention("deleted")
	mention("left")
	tm.settle(t)
	all := tm.jon.notifications("")
	tm.jon.change(all[4], object{"read": true}).want(t, http.StatusNoContent, "")
	tm.jon.change(all[3], object{"done": true}).want(t, http.StatusNoContent, "")
	tm.jon.change(all[2], object{"snoozed_until": time.Now().Add(time.Hour)}).want(t, http.StatusNoContent, "")
	tm.rafi.delete(comments+"/"+deleted["id"].(string)).want(t, http.StatusNoContent, "")
	tm.deliver(t)
	if m := mailer.one(t, "jon@company.com", "1 unread notification in Acme"); !strings.Contains(m.Text, "@Jonleft") {
		t.Errorf("sent\n%s", m.Text)
	}
	tm.jon.change(all[4], object{"read": false}).want(t, http.StatusNoContent, "")
	tm.deliver(t)
	mailer.none(t)

	// Nothing is left.
	mention("read soon")
	tm.settle(t)
	tm.jon.post(inbox+"/read", object{"until": time.Now().Add(time.Minute)}).want(t, http.StatusNoContent, "")
	tm.deliver(t)
	mailer.none(t)

	// Whoever turns them off in time gets none.
	mention("not by email")
	tm.settle(t)
	tm.jon.choose(choice("mention", "email", false))
	tm.deliver(t)
	mailer.none(t)
	tm.jon.choose(choice("mention", "email", true))

	// INV-1: access that is lost before the email goes out.
	tm.rafi.put(webProject+"/members/"+ben, nil).want(t, http.StatusNoContent, "")
	tm.rafi.comment(item, at(ben)+at(jon)+"secret").want(t, http.StatusCreated, "")
	tm.settle(t)
	tm.rafi.delete(webProject+"/members/"+ben).want(t, http.StatusNoContent, "")
	tm.deliver(t)
	mailer.one(t, "jon@company.com", "1 unread notification in Acme")
	tm.rafi.comment(item, at(jon)+"secret").want(t, http.StatusCreated, "")
	tm.settle(t)
	tm.rafi.delete(memberPath(tm.rafi.member("jon@company.com"))).want(t, http.StatusNoContent, "")
	tm.deliver(t)
	mailer.none(t)
	tm.rafi.comment(item, at(tm.id(t, "priya@company.com"))+"secret").want(t, http.StatusCreated, "")
	tm.settle(t)
	tm.rafi.post(webProject+"/archive", object{"identifier": "WEB"}).want(t, http.StatusNoContent, "")
	tm.deliver(t)
	mailer.none(t)
	if n := tm.count(t, "SELECT count(*) FROM notifications WHERE awaits_email") + tm.count(t, "SELECT count(*) FROM river_job WHERE kind = 'notify.email' AND state <> 'completed'"); n != 0 {
		t.Errorf("%d emails are still waiting", n)
	}
}

// E04-REQ-12: the first notification starts the clock, but another one may be all that is left.
func TestEmailWaitsForFiveMinutes(t *testing.T) {
	t.Parallel()
	mailer := &fakeMailer{}
	tm := startEmails(t, mailer)
	jon := tm.id(t, "jon@company.com")
	item := tm.maya.createItem("WEB", "Task", object{"assignee_id": jon})
	tm.settle(t)
	tm.age(t)
	readAll := func() {
		t.Helper()
		tm.jon.post(inbox+"/read", object{"until": time.Now().Add(time.Minute)}).want(t, http.StatusNoContent, "")
	}
	mention := func(text string) {
		t.Helper()
		tm.maya.comment(item, at(jon)+text).want(t, http.StatusCreated, "")
		tm.settle(t)
	}
	putOff := func() {
		t.Helper()
		tm.runEmails(t)
		mailer.none(t)
		if n := tm.count(t, "SELECT count(*) FROM river_job WHERE kind = 'notify.email' AND state = 'scheduled' AND scheduled_at BETWEEN now() + interval '4 minutes' AND now() + interval '5 minutes'"); n != 1 {
			t.Errorf("%d emails are put off, want 1", n)
		}
	}
	readAll()
	mention("just now")
	putOff()
	if n := tm.count(t, "SELECT count(*) FROM river_job WHERE kind = 'notify.email' AND attempt = 0 AND errors IS NULL"); n != 1 {
		t.Error("it counts as a failure")
	}

	// A newer one goes along with one that is old enough.
	tm.age(t)
	mention("newer")
	tm.runEmails(t)
	if m := mailer.one(t, "jon@company.com", "2 unread notifications in Acme"); !strings.Contains(m.Text, "just now") || !strings.Contains(m.Text, "newer") {
		t.Errorf("sent\n%s", m.Text)
	}

	// The same while an email is tried again.
	failures := func(n int) {
		mailer.mu.Lock()
		defer mailer.mu.Unlock()
		mailer.failures = n
	}
	failures(100)
	mention("read before the mail server is back")
	tm.deliver(t)
	readAll()
	mention("later")
	failures(0)
	putOff()
	tm.deliver(t)
	if m := mailer.one(t, "jon@company.com", "1 unread notification in Acme"); !strings.Contains(m.Text, "later") {
		t.Errorf("sent\n%s", m.Text)
	}
}

// E04-REQ-11: one event can be several kinds, and each channel tells the first that is on there.
func TestKindsPerChannel(t *testing.T) {
	t.Parallel()
	mailer := &fakeMailer{}
	tm := startEmails(t, mailer)
	jon := tm.id(t, "jon@company.com")
	wantEmail := func(subject, stop string, want ...string) {
		t.Helper()
		tm.deliver(t)
		m := mailer.one(t, "jon@company.com", subject)
		for _, text := range want {
			if !strings.Contains(m.Text, text) {
				t.Errorf("the text has no %q:\n%s", text, m.Text)
			}
		}
		if !strings.Contains(m.Unsubscribe, "/unsubscribe/"+stop+".") {
			t.Errorf("one can stop %s, want %s", m.Unsubscribe, stop)
		}
	}

	item := tm.jon.createItem("WEB", "Task")
	tm.jon.choose(object{"kinds": []object{{"kind": "mention", "email": false}, {"kind": "comment", "email": true}}})
	tm.maya.comment(item, at(jon)+"look").want(t, http.StatusCreated, "")
	tm.settle(t)
	tm.jon.wantTold("", "Maya mention WEB-1 *")
	wantEmail("1 unread notification in Acme", "comment", "Maya commented\nWEB-1 Task\n@Jonlook\n", "Stop emails about comments: ")
	// What the email is about can still be turned off in time.
	tm.maya.comment(item, at(jon)+"look").want(t, http.StatusCreated, "")
	tm.settle(t)
	tm.jon.choose(object{"kinds": []object{{"kind": "mention", "email": true}, {"kind": "comment", "email": false}}})
	tm.deliver(t)
	mailer.none(t)

	// Maya assigns a new work item and changes its status at once.
	both := func(title string) map[string]any {
		t.Helper()
		tm.settle(t)
		tm.exec(t, "DELETE FROM notifications")
		item := tm.maya.createItem("WEB", title)
		tm.maya.patch(itemPath(item), object{"version": item["version"], "assignee_id": jon, "status_id": tm.maya.status(webProject, "Working on")["id"]}).want(t, http.StatusOK, "")
		tm.settle(t)
		return item
	}
	tm.jon.choose(object{"kinds": []object{{"kind": "assignment", "in_app": false, "email": false}}})
	both("Second")
	tm.jon.wantTold("", "Maya status WEB-2 *")
	tm.deliver(t)
	mailer.none(t)

	tm.jon.choose(object{"kinds": []object{{"kind": "assignment", "in_app": true}, {"kind": "status", "email": true}}})
	both("Third")
	tm.jon.wantTold("", "Maya assignment WEB-3 *")
	if body := tm.jon.notifications("")[0]; body["status"] != nil {
		t.Errorf("the inbox has %v", body)
	}
	wantEmail("1 unread notification in Acme", "status", "Maya changed status\nWEB-3 Third\nBacklog → Working on\n")

	// The next change of the status is not hidden in one whose email says something else.
	tm.jon.choose(object{"kinds": []object{{"kind": "assignment", "in_app": false, "email": true}}})
	item = both("Fourth")
	tm.jon.wantTold("", "Maya status WEB-4 *")
	tm.maya.setStatus(item, "Completed")
	tm.settle(t)
	tm.jon.wantTold("", "Maya status WEB-4 *, Maya status WEB-4 *")
	wantEmail("2 unread notifications in Acme", "assignment,status", "Maya assigned you\nWEB-4 Fourth\n", "Maya completed\nWEB-4 Fourth\n")
	if n := tm.count(t, "SELECT count(*) FROM notifications WHERE user_id = $1", jon); n != 2 {
		t.Errorf("%d notifications for two events", n)
	}
}

// E04-REQ-11, E04-REQ-12: kinds that somebody turns on, and those that they only want by email.
func TestOtherKindsByEmail(t *testing.T) {
	t.Parallel()
	mailer := &fakeMailer{}
	tm := startEmails(t, mailer)
	item := tm.jon.createItem("WEB", "Task")
	tm.maya.comment(item, "Hi").want(t, http.StatusCreated, "")
	tm.maya.setStatus(item, "Working on")
	tm.deliver(t)
	mailer.none(t) // not by default
	tm.exec(t, "DELETE FROM notifications")

	tm.jon.choose(object{"kinds": []object{{"kind": "comment", "email": true}, {"kind": "status", "in_app": false, "email": true}}})
	tm.maya.comment(item, "Hi").want(t, http.StatusCreated, "")
	tm.maya.setStatus(item, "Completed")
	tm.settle(t)
	tm.jon.wantTold("", "Maya comment WEB-1 *")
	tm.jon.wantCounts(1, 0, 0, 1)
	hidden := map[string]any{"id": tm.text(t, "SELECT id::text FROM notifications WHERE NOT in_app")}
	tm.jon.get(inbox+"/"+hidden["id"].(string)).want(t, http.StatusNotFound, "not_found")
	tm.jon.change(hidden, object{"read": true}).want(t, http.StatusNotFound, "not_found")
	tm.deliver(t)
	m := mailer.one(t, "jon@company.com", "2 unread notifications in Acme")
	for _, want := range []string{"Maya commented\nWEB-1 Task\nHi\n", "Maya completed\nWEB-1 Task\nMarked as done\n", "/acme/work-items/WEB-1\n"} {
		if !strings.Contains(m.Text, want) {
			t.Errorf("the text has no %q:\n%s", want, m.Text)
		}
	}
	// Another change of the status right after the email is news again.
	tm.maya.setStatus(item, "Backlog")
	tm.deliver(t)
	if m := mailer.one(t, "jon@company.com", "1 unread notification in Acme"); !strings.Contains(m.Text, "Working on → Backlog") {
		t.Errorf("sent\n%s", m.Text)
	}
	// Back in the inbox, a new change does not end up in the one that nobody sees there.
	tm.jon.choose(choice("status", "in_app", true))
	tm.maya.setStatus(item, "Completed")
	tm.settle(t)
	tm.jon.wantTold("", "Maya status WEB-1 *, Maya comment WEB-1 *")
}

// E04-REQ-12
func TestEmailWhenTheMailServerIsDown(t *testing.T) {
	t.Parallel()
	mailer := &fakeMailer{failures: 2}
	tm := startEmails(t, mailer)
	jon := tm.id(t, "jon@company.com")
	item := tm.maya.createItem("WEB", "First", object{"assignee_id": jon})
	tm.deliver(t)
	mailer.none(t)
	pause := "SELECT count(*) FROM river_job WHERE kind = 'notify.email' AND state = 'retryable' AND scheduled_at < now() + interval '31 minutes'"
	if n := tm.count(t, pause); n != 1 {
		t.Fatalf("%d emails are tried again, want 1", n)
	}
	tm.maya.comment(item, at(jon)+"second").want(t, http.StatusCreated, "")
	tm.deliver(t)
	tm.deliver(t)
	mailer.one(t, "jon@company.com", "2 unread notifications in Acme")
	tm.deliver(t)
	mailer.none(t)

	// After a day it is old news. What is younger still goes out.
	mailer.mu.Lock()
	mailer.failures = 1
	mailer.mu.Unlock()
	tm.maya.comment(item, at(jon)+"old").want(t, http.StatusCreated, "")
	tm.settle(t)
	tm.exec(t, "UPDATE notifications SET shown_at = now() - interval '25 hours' WHERE awaits_email")
	tm.maya.comment(item, at(jon)+"young").want(t, http.StatusCreated, "")
	tm.deliver(t)
	tm.deliver(t)
	if m := mailer.one(t, "jon@company.com", "1 unread notification in Acme"); !strings.Contains(m.Text, "young") {
		t.Errorf("sent\n%s", m.Text)
	}

	// The process dies between sending an email and writing that down: it goes out again, and mail
	// programs can tell that it is the same one.
	tm.maya.comment(item, at(jon)+"twice").want(t, http.StatusCreated, "")
	tm.settle(t)
	tm.exec(t, "CREATE FUNCTION fail() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'gone'; END $$")
	tm.exec(t, "CREATE TRIGGER fail BEFORE UPDATE ON notifications FOR EACH ROW WHEN (NEW.emailed_at IS NOT NULL AND OLD.awaits_email) EXECUTE FUNCTION fail()")
	tm.deliver(t)
	tm.exec(t, "DROP TRIGGER fail ON notifications")
	tm.deliver(t)
	sent := mailer.take()
	if len(sent) < 2 || sent[0].ID == "" || slices.ContainsFunc(sent, func(m mail.Message) bool { return m.ID != sent[0].ID }) {
		t.Errorf("sent %+v", sent)
	}
	tm.deliver(t)
	mailer.none(t)
}

// E04-REQ-12: what arrives while an email goes out is in the next one.
func TestNotificationDuringAnEmail(t *testing.T) {
	t.Parallel()
	mailer := &fakeMailer{}
	tm := startEmails(t, mailer)
	jon := tm.id(t, "jon@company.com")
	item := tm.maya.createItem("WEB", "First", object{"assignee_id": jon})
	tm.settle(t)
	arrived := false
	mailer.during = func() {
		if arrived {
			return
		}
		arrived = true
		// The one worker is busy with this email, so the notification comes in without it.
		tm.exec(t, `INSERT INTO notifications (id, workspace_id, user_id, project_id, work_item_id, reason, event_id, last_event_id, shown_at, email_reason, awaits_email)
			SELECT uuidv7(), workspace_id, user_id, project_id, work_item_id, reason, uuidv7(), uuidv7(), clock_timestamp(), email_reason, true FROM notifications`)
	}
	tm.deliver(t)
	first := mailer.one(t, "jon@company.com", "1 unread notification in Acme")
	if n := tm.count(t, "SELECT count(*) FROM river_job WHERE kind = 'notify.email' AND state = 'scheduled' AND scheduled_at > now() + interval '4 minutes'"); n != 1 {
		t.Fatalf("%d emails are planned for what arrived meanwhile, want 1", n)
	}
	tm.deliver(t)
	if second := mailer.one(t, "jon@company.com", "1 unread notification in Acme"); second.ID == first.ID || second.Text == first.Text {
		t.Error("the second email looks like the first one")
	}
	tm.maya.comment(item, at(jon)).want(t, http.StatusCreated, "")
	tm.deliver(t)
	mailer.one(t, "jon@company.com", "1 unread notification in Acme")
}

// E04-REQ-13
func TestUnsubscribe(t *testing.T) {
	t.Parallel()
	mailer := &fakeMailer{}
	tm := startEmails(t, mailer)
	jon := tm.id(t, "jon@company.com")
	item := tm.maya.createItem("WEB", "Task", object{"assignee_id": jon})
	tm.maya.comment(item, at(jon)).want(t, http.StatusCreated, "")
	tm.deliver(t)
	m := mailer.one(t, "jon@company.com", "2 unread notifications in Acme")
	path := func(link string) string {
		u, err := url.Parse(link)
		if err != nil {
			t.Fatal(err)
		}
		return u.Path
	}
	after := func(text, before string) string {
		_, rest, _ := strings.Cut(text, before)
		link, _, _ := strings.Cut(rest, "\n")
		return link
	}
	about := path(after(m.Text, "Stop emails about mentions: "))
	token := strings.TrimPrefix(about, "/unsubscribe/")
	anyone := tm.client(t)
	lookUp := func(token string) response { return anyone.post("/api/v1/unsubscribe/lookup", object{"token": token}) }

	// Opening the link, as mail scanners do, changes nothing.
	anyone.get(about)
	found := lookUp(token).want(t, http.StatusOK, "").body
	if found["email"] != "jon@company.com" || found["workspace_name"] != "Acme" || found["workspace_slug"] != "acme" || fmt.Sprint(found["kinds"]) != "[mention]" ||
		found["in_inbox"] != true || found["stopped"] != false {
		t.Errorf("found %v", found)
	}
	tm.jon.wantChosen(defaultChoice)

	// A changed link stops nothing.
	last := byte('A')
	if token[len(token)-2] == 'A' {
		last = 'B'
	}
	_, signed, _ := strings.Cut(token, ".")
	for _, changed := range []string{token[:len(token)-2] + string(last) + token[len(token)-1:], "assignment." + signed, "mention,assignment." + signed, signed, "mention.", "", strings.Repeat("x", 600)} {
		lookUp(changed).want(t, http.StatusBadRequest, "unsubscribe_invalid")
		anyone.post("/api/v1/unsubscribe", object{"token": changed}).want(t, http.StatusBadRequest, "unsubscribe_invalid")
		anyone.post("/unsubscribe/"+changed, nil).want(t, http.StatusBadRequest, "unsubscribe_invalid")
	}
	tm.jon.wantChosen(defaultChoice)

	if done := anyone.post("/api/v1/unsubscribe", object{"token": token}).want(t, http.StatusOK, "").body; done["stopped"] != true {
		t.Errorf("stopped %v", done)
	}
	tm.jon.wantChosen("email mention:a assignment:ae status:a comment:a due_date:ae cycle:ae")
	tm.maya.wantChosen(defaultChoice)
	tm.maya.comment(item, at(jon)).want(t, http.StatusCreated, "")
	tm.deliver(t)
	mailer.none(t)
	tm.jon.wantTold("?limit=1", "Maya mention WEB-1 *")

	// Mail programs send what is in the header of the email, without a cookie (RFC 8058). It is about
	// every kind in that email.
	tm.jon.choose(choice("mention", "email", true))
	req, err := http.NewRequest(http.MethodPost, tm.url+path(m.Unsubscribe), strings.NewReader("List-Unsubscribe=One-Click"))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	anyone.send(req).want(t, http.StatusOK, "")
	tm.jon.wantChosen("email mention:a assignment:a status:a comment:a due_date:ae cycle:ae")

	// With email off as a whole, there is still something to stop: it could come back on.
	tm.jon.choose(object{"email_enabled": false, "kinds": []object{{"kind": "mention", "email": true}}})
	if found := lookUp(token).want(t, http.StatusOK, "").body; found["stopped"] != false {
		t.Errorf("found %v", found)
	}
	if done := anyone.post("/api/v1/unsubscribe", object{"token": token}).want(t, http.StatusOK, "").body; done["stopped"] != true {
		t.Errorf("stopped %v", done)
	}
	tm.jon.choose(object{"email_enabled": true})
	tm.jon.wantChosen("email mention:a assignment:a status:a comment:a due_date:ae cycle:ae")

	// It works for as long as there is something to stop, and says nothing to those who have left.
	tm.exec(t, "UPDATE workspaces SET archived_at = now()")
	lookUp(token).want(t, http.StatusBadRequest, "unsubscribe_invalid")
	tm.exec(t, "UPDATE workspaces SET archived_at = NULL")
	lookUp(token).want(t, http.StatusOK, "")
	tm.rafi.delete(memberPath(tm.rafi.member("jon@company.com"))).want(t, http.StatusNoContent, "")
	lookUp(token).want(t, http.StatusBadRequest, "unsubscribe_invalid")
	anyone.post("/api/v1/unsubscribe", object{"token": token}).want(t, http.StatusBadRequest, "unsubscribe_invalid")
	anyone.post(about, nil).want(t, http.StatusBadRequest, "unsubscribe_invalid")
}

// clockAt returns a timezone where it is that hour now, and the date there. It is never a time at
// which the day changes soon.
func clockAt(t *testing.T, hour int) (timezone string, today time.Time) {
	t.Helper()
	for offset := -12; offset <= 14; offset++ {
		name := fmt.Sprintf("Etc/GMT%+d", -offset) // the signs of these names are the other way round
		at, err := time.LoadLocation(name)
		if err != nil {
			t.Fatal(err)
		}
		if now := time.Now().In(at); now.Hour() == hour {
			year, month, day := now.Date()
			return name, time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
		}
	}
	t.Fatalf("it is %d:00 nowhere", hour)
	return "", time.Time{}
}

// remind runs the job that looks for what is due, as every quarter of an hour.
func (tm team) remind(t *testing.T) {
	t.Helper()
	tm.settle(t)
	tm.exec(t, `INSERT INTO river_job (kind, args, queue, priority, max_attempts, state, scheduled_at)
		SELECT 'notify.upkeep', jsonb_build_object('workspace_id', id, 'task', 'remind'), 'default', 1, 1, 'available', now() FROM workspaces`)
	tm.waitFor(t, "SELECT count(*) FROM river_job WHERE kind = 'notify.upkeep' AND args ->> 'task' = 'remind' AND state NOT IN ('completed', 'discarded')")
	if failed := tm.text(t, "SELECT coalesce(string_agg(errors::text, ' '), '') FROM river_job WHERE kind = 'notify.upkeep' AND state = 'discarded'"); failed != "" {
		t.Fatal(failed)
	}
}

// E04-REQ-14
func TestDueDateReminders(t *testing.T) {
	t.Parallel()
	mailer := &fakeMailer{}
	tm := startEmails(t, mailer)
	jon, priya, ben := tm.id(t, "jon@company.com"), tm.id(t, "priya@company.com"), tm.id(t, "ben@agency.co")
	noon, today := clockAt(t, 12)
	early, _ := clockAt(t, 5)
	day := func(n int) string { return today.AddDate(0, 0, n).Format(time.DateOnly) }
	tm.jon.changeMe(object{"timezone": noon}).want(t, http.StatusOK, "")
	tm.priya.changeMe(object{"timezone": noon}).want(t, http.StatusOK, "")
	tm.rafi.put(webProject+"/members/"+ben, nil).want(t, http.StatusNoContent, "")
	tm.ben.changeMe(object{"timezone": noon}).want(t, http.StatusOK, "")
	create := func(title, assignee string, due int) map[string]any {
		return tm.maya.createItem("WEB", title, object{"assignee_id": assignee, "due_date": day(due)})
	}
	item := create("Tomorrow", jon, 1)
	create("Today", jon, 0)
	create("Later", jon, 2)
	completed, archived := create("Completed", jon, 1), create("Archived", jon, 1)
	tm.maya.setStatus(completed, "Completed")
	tm.maya.archive(archived["id"].(string))
	tm.maya.createItem("WEB", "Nobody", object{"due_date": day(1)})
	create("No access", ben, 1)
	tm.rafi.delete(webProject+"/members/"+ben).want(t, http.StatusNoContent, "")
	tm.settle(t)
	tm.exec(t, "DELETE FROM notifications")

	// The job runs at the same time in two processes, and again a quarter of an hour later.
	tm.remind(t)
	tm.remind(t)
	tm.jon.wantTold("", "due_date WEB-1 *")
	if n := tm.jon.notifications("")[0]; n["due_date"] != day(1) || n["actor"] != nil {
		t.Errorf("reminded of %v", n)
	}
	if n := tm.count(t, "SELECT count(*) FROM notifications"); n != 1 {
		t.Errorf("%d reminders, want 1", n)
	}
	tm.deliver(t)
	if m := mailer.one(t, "jon@company.com", "1 unread notification in Acme"); !strings.Contains(m.Text, "Due tomorrow\nWEB-1 Tomorrow\n") {
		t.Errorf("sent\n%s", m.Text)
	}

	set := func(field string, value any) {
		t.Helper()
		now := tm.maya.item(item["id"].(string))
		tm.maya.patch(itemPath(item), object{"version": now["version"], field: value}).want(t, http.StatusOK, "")
	}
	reminders := func(want int) {
		t.Helper()
		tm.remind(t)
		if n := tm.count(t, "SELECT count(*) FROM notifications WHERE reason = 'due_date'"); n != want {
			t.Errorf("%d reminders, want %d", n, want)
		}
	}
	// Another date is another reminder, once its time has come.
	set("due_date", day(5))
	reminders(1)
	tm.exec(t, "UPDATE work_items SET due_date = $1 WHERE id = $2", day(1), item["id"]) // the days pass
	tm.exec(t, "UPDATE notifications SET event_id = uuidv7(), due_date = due_date - 4") // of the first date
	reminders(2)
	reminders(2)
	// Someone else hears of it too, unless they have turned it off or it is too early for them.
	set("assignee_id", priya)
	tm.priya.choose(object{"kinds": []object{{"kind": "due_date", "in_app": false, "email": false}}})
	reminders(2)
	tm.priya.choose(choice("due_date", "in_app", true))
	tm.priya.changeMe(object{"timezone": early}).want(t, http.StatusOK, "")
	reminders(2)
	tm.priya.changeMe(object{"timezone": noon}).want(t, http.StatusOK, "")
	reminders(3)
	tm.priya.wantTold("?limit=1", "due_date WEB-1 *")

	// The timezone of the workspace counts until somebody has chosen one.
	tm.exec(t, "UPDATE workspaces SET timezone = $1", noon)
	tm.maya.createItem("WEB", "Hers", object{"assignee_id": tm.id(t, "maya@company.com"), "due_date": day(1)})
	tm.remind(t)
	tm.maya.wantTold("", "due_date WEB-8 *")

	// A reminder that is out of date does not become an email.
	tm.deliver(t)
	mailer.take()
	other := create("Finished in time", jon, 1)
	tm.remind(t)
	tm.exec(t, "UPDATE notifications SET awaits_email = false WHERE reason <> 'due_date'")
	tm.maya.setStatus(other, "Completed")
	tm.deliver(t)
	mailer.none(t)
}

func TestSettingsReachOtherPages(t *testing.T) {
	t.Parallel()
	tm := startInbox(t)
	live, others := tm.jon.follow(), tm.maya.follow()
	tm.jon.choose(choice("status", "in_app", false))
	wantNext(t, live, "inbox.changed")
	if got, m := next(others); got != "nothing" {
		t.Errorf("someone else learns of %s %s", got, m.raw)
	}
}
