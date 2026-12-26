package main

import (
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/integration/slack/slacktest"
	"github.com/Moccilabs/pacetion/internal/platform/config"
)

const (
	slackPath = acme + "/integrations/slack"
	botToken  = "xoxb-acme-1"
	newToken  = "xoxb-acme-2"
)

// slackers is a team together with a server that acts as Slack. Everyone but Ben is there.
type slackers struct {
	team
	fake *slacktest.Server
	app  *slacktest.App
}

func startSlack(t *testing.T, options ...func(*config.App)) slackers {
	t.Helper()
	s, option := fakeSlack(t)
	s.team = startTeam(t, append(options, option)...)
	s.rafi.createProject("WEB")
	return s
}

// fakeSlack returns a Slack with an app for everyone in the team, and the option to use it.
func fakeSlack(t *testing.T) (slackers, func(*config.App)) {
	t.Helper()
	fake := &slacktest.Server{}
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)
	address, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	app := &slacktest.App{Team: "acme", Users: []slacktest.User{
		{ID: "U1", Email: "Rafi@Company.com"}, {ID: "U2", Email: "priya@company.com"}, {ID: "U3", Email: "maya@company.com"}, {ID: "U4", Email: "jon@company.com"},
	}}
	fake.Add(botToken, app)
	return slackers{fake: fake, app: app}, func(cfg *config.App) { cfg.SlackAPI = address }
}

// startSlackConnected also connects Slack and looks everyone up.
func startSlackConnected(t *testing.T) slackers {
	t.Helper()
	s := startSlack(t)
	s.startWorker(t, nil)
	s.connect(t, s.rafi, botToken)
	return s
}

func (s slackers) connect(t *testing.T, c *client, token string) map[string]any {
	t.Helper()
	version := c.get(slackPath).want(t, http.StatusOK, "").body["version"]
	body := c.put(slackPath, object{"bot_token": token, "version": version}).want(t, http.StatusOK, "").body
	s.matched(t)
	return body
}

// matched waits until everyone is looked up.
func (s slackers) matched(t *testing.T) {
	t.Helper()
	s.waitFor(t, "SELECT count(*) FROM river_job WHERE kind IN ('slack.match', 'slack.find') AND state NOT IN ('completed', 'cancelled', 'discarded')")
}

// idle waits until the only worker has nothing to do, so that a test can measure how long something takes.
func (s slackers) idle(t *testing.T) {
	t.Helper()
	s.waitFor(t, "SELECT count(*) FROM river_job WHERE state IN ('available', 'running')")
}

// sent waits until no message waits any more, and returns them as "maya: Rafi Pratama assigned you / WEB-1 Title".
func (s slackers) sent(t *testing.T) []string {
	t.Helper()
	s.settle(t)
	s.waitFor(t, "SELECT count(*) FROM river_job WHERE kind = 'notify.slack' AND state NOT IN ('completed', 'cancelled', 'discarded')")
	return s.arrived()
}

func (s slackers) arrived() []string {
	lines := []string{}
	for _, m := range s.fake.Messages() {
		name, _, _ := strings.Cut(m.To, "@")
		lines = append(lines, strings.ToLower(name)+": "+strings.ReplaceAll(m.Shown, "\n", " / "))
	}
	return lines
}

func (s slackers) wantSent(t *testing.T, want ...string) {
	t.Helper()
	if got := s.sent(t); !slices.Equal(got, want) {
		t.Errorf("Slack has\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// retry runs the messages that wait for another attempt now.
func (s slackers) retry(t *testing.T) {
	t.Helper()
	s.exec(t, "UPDATE river_job SET state = 'available', scheduled_at = now() - interval '1 second' WHERE kind = 'notify.slack' AND state IN ('scheduled', 'retryable')")
}

func (c *client) wantSlackState(want string) map[string]any {
	c.t.Helper()
	body := c.get(slackPath).want(c.t, http.StatusOK, "").body
	if body["state"] != want {
		c.t.Errorf("Slack is %v, want %s", body, want)
	}
	for _, item := range c.get(acme+"/integrations").want(c.t, http.StatusOK, "").items(c.t) {
		if item["provider"] == "slack" && item["state"] != want {
			c.t.Errorf("the list of integrations says %v, want %s", item, want)
		}
	}
	return body
}

// inSlack returns the people as "Ben missing, Jon matched".
func (c *client) inSlack() string {
	c.t.Helper()
	lines := []string{}
	for cursor := ""; ; {
		page := c.get(slackPath+"/people?limit=2&cursor="+cursor).want(c.t, http.StatusOK, "")
		for _, p := range page.items(c.t) {
			name, _, _ := strings.Cut(p["email"].(string), "@")
			lines = append(lines, fmt.Sprint(name, " ", p["state"]))
		}
		next, more := page.body["next_cursor"].(string)
		if !more {
			slices.Sort(lines)
			return strings.Join(lines, ", ")
		}
		cursor = next
	}
}

// E13-REQ-01
func TestConnectSlack(t *testing.T) {
	t.Parallel()
	s := startSlack(t)
	s.fake.Add("xoxb-few", &slacktest.App{Team: "acme", Scopes: "users:read,chat:write"})
	s.fake.Add("xoxp-person", &slacktest.App{Team: "acme"})
	s.fake.Add("xoxb-gone", &slacktest.App{Team: "acme", Refuses: "account_inactive"})

	for _, c := range []*client{s.maya, s.ben} {
		for _, r := range []response{
			c.get(slackPath), c.put(slackPath, object{"bot_token": botToken, "version": 0}), c.delete(slackPath), c.get(slackPath + "/people"),
			c.post(slackPath+"/match", nil), c.post(slackPath+"/test", nil), c.get(acme + "/integrations"),
		} {
			r.want(t, http.StatusForbidden, "forbidden")
		}
	}
	if draft := s.rafi.wantSlackState("draft"); draft["version"] != 0.0 || draft["account"] != "" || draft["connected_at"] != nil {
		t.Errorf("without a connection it is %v", draft)
	}
	save := func(token string) response { return s.rafi.put(slackPath, object{"bot_token": token, "version": 0}) }
	for token, message := range map[string]string{
		"xoxb-unknown": "doesn't accept", "xoxb-gone": "doesn't accept", "secret": "starts with xoxb-", "xoxp-person": "starts with xoxb-",
		"xoxb-few": "lacks im:write, users:read.email",
	} {
		r := save(token)
		r.wantProblem(t, "body.bot_token")
		if !strings.Contains(r.raw, message) {
			t.Errorf("%s gets %s, want %q", token, r.raw, message)
		}
	}
	s.fake.SetDown(true)
	save(botToken).want(t, http.StatusServiceUnavailable, "slack_unreachable")
	s.fake.SetDown(false)
	s.rafi.wantSlackState("draft")
	if n := s.count(t, "SELECT count(*) FROM integration_connections") + s.count(t, "SELECT count(*) FROM integration_secrets"); n != 0 {
		t.Errorf("%d rows are left of what was refused", n)
	}

	saved := save(" "+botToken+"\n").want(t, http.StatusOK, "").body
	if saved["state"] != "connected" || saved["account"] != "acme.slack.com" || saved["connected_by"] != "Rafi Pratama" || saved["connected_at"] == nil || saved["is_matched"] != false {
		t.Errorf("connected as %v", saved)
	}
	s.priya.wantSlackState("connected")
	s.wantStoredNowhere(t, botToken)

	// INV-5: two admins at once, and whoever has seen an old version.
	s.priya.put(slackPath, object{"bot_token": newToken, "version": 0}).want(t, http.StatusConflict, "version_conflict")
	s.fake.Add(newToken, s.app)
	codes := parallel(
		func() response {
			return s.rafi.put(slackPath, object{"bot_token": newToken, "version": saved["version"]})
		},
		func() response {
			return s.priya.put(slackPath, object{"bot_token": newToken, "version": saved["version"]})
		},
	)
	if codes[http.StatusOK] != 1 || codes[http.StatusConflict] != 1 {
		t.Errorf("two at once get %v", codes)
	}
	if r := s.rafi.get(slackPath); strings.Contains(r.raw, "xoxb") {
		t.Errorf("the answer has the token: %s", r.raw)
	}
	for query, want := range map[string]int{
		"SELECT count(*) FROM events WHERE type = 'integration.connected' AND subject_type = 'integration'": 1,
		"SELECT count(*) FROM events WHERE type = 'integration.updated' AND subject_type = 'integration'":   1,
		"SELECT count(*) FROM events WHERE changes::text LIKE '%xoxb%'":                                     0,
	} {
		if got := s.count(t, query); got != want {
			t.Errorf("%s = %d, want %d", query, got, want)
		}
	}
}

// E13-REQ-02
func TestPeopleInSlack(t *testing.T) {
	t.Parallel()
	s := startSlack(t)
	s.startWorker(t, nil)
	s.fake.SetPageSize(2)
	s.fake.Change(func() {
		s.app.Users = append([]slacktest.User{{ID: "U7", Email: "someone@else.com"}, {ID: "U8"}, {ID: "U9", Email: "ben@agency.co", Deleted: true}, {ID: "U0", Email: "ben@agency.co", Bot: true}}, s.app.Users...)
	})
	s.rafi.get(slackPath+"/people").want(t, http.StatusNotFound, "not_found")
	s.connect(t, s.rafi, botToken)
	const everyone = "ben missing, jon matched, maya matched, priya matched, rafi matched"
	if got := s.rafi.inSlack(); got != everyone {
		t.Errorf("in Slack: %s", got)
	}
	if pages := strings.Count(strings.Join(s.fake.Requests(), " "), "users.list"); pages != 4 {
		t.Errorf("asked for %d pages of people, want 4", pages)
	}
	if s.rafi.wantSlackState("connected")["is_matched"] != true {
		t.Error("the people are not matched")
	}

	// New members come by themselves.
	s.fake.Change(func() { s.app.Users = append(s.app.Users, slacktest.User{ID: "U5", Email: "lina@company.com"}) })
	s.addMember(t, s.rafi, "lina@company.com", "member")
	s.addMember(t, s.rafi, "omar@company.com", "member")
	s.settle(t)
	s.matched(t)
	if got := s.rafi.inSlack(); got != "ben missing, jon matched, lina matched, maya matched, omar missing, priya matched, rafi matched" {
		t.Errorf("in Slack: %s", got)
	}

	// Somebody joins Slack, and somebody leaves it.
	s.fake.Change(func() {
		s.app.Users = append(s.app.Users, slacktest.User{ID: "U6", Email: "omar@company.com"})
		s.app.Users = slices.DeleteFunc(s.app.Users, func(u slacktest.User) bool { return u.ID == "U4" })
	})
	if again := s.priya.post(slackPath+"/match", nil).want(t, http.StatusAccepted, "").body; again["is_matched"] != false {
		t.Errorf("while they are looked up it is %v", again)
	}
	s.matched(t)
	if got := s.rafi.inSlack(); got != "ben missing, jon missing, lina matched, maya matched, omar matched, priya matched, rafi matched" {
		t.Errorf("in Slack: %s", got)
	}
	s.fake.SetDown(true)
	s.priya.post(slackPath+"/match", nil).want(t, http.StatusServiceUnavailable, "slack_unreachable")
	s.fake.SetDown(false)

	// Another address counts from the next message on, and leads to another person.
	s.fake.Change(func() { s.app.Users = append(s.app.Users, slacktest.User{ID: "U10", Email: "lina.new@company.com"}) })
	id := s.id(t, "lina@company.com")
	s.exec(t, "UPDATE users SET email = 'lina.new@company.com' WHERE id = $1", id)
	if got := s.rafi.inSlack(); !strings.Contains(got, "lina.new waiting") {
		t.Errorf("in Slack: %s", got)
	}
	s.rafi.assign(s.rafi.createItem("WEB", "Work"), id)
	s.wantSent(t, "lina.new: Rafi Pratama assigned you / WEB-1 Work")
	if got := s.rafi.inSlack(); !strings.Contains(got, "lina.new matched") {
		t.Errorf("in Slack: %s", got)
	}

	// Who leaves the workspace is forgotten.
	s.rafi.remove(s.rafi.member("lina.new@company.com")).want(t, http.StatusNoContent, "")
	if n := s.count(t, "SELECT count(*) FROM slack_people WHERE user_id = $1", id); n != 0 {
		t.Errorf("%d rows are left", n)
	}
}

// Once a day, everyone is looked up again.
func TestSlackUpkeep(t *testing.T) {
	t.Parallel()
	s := startSlackConnected(t)
	run := func() {
		t.Helper()
		s.exec(t, "UPDATE river_job SET state = 'available', finalized_at = NULL, attempt = 0 WHERE kind = 'slack.upkeep_all'")
		s.waitFor(t, "SELECT count(*) FROM river_job WHERE kind LIKE 'slack.%' AND state <> 'completed'")
	}
	s.waitFor(t, "SELECT CASE WHEN count(*) = 0 THEN 1 ELSE 0 END FROM river_job WHERE kind = 'slack.upkeep_all' AND state = 'completed'")
	before := len(s.fake.Requests())
	run()
	if got := len(s.fake.Requests()); got != before {
		t.Errorf("%d requests, although everyone was just looked up", got-before)
	}
	s.exec(t, "UPDATE integration_connections SET settings = jsonb_set(settings, '{matched_at}', to_jsonb(now() - interval '1 day'))")
	s.fake.Change(func() { s.app.Refuses = "token_revoked" })
	run()
	s.rafi.wantSlackState("reconnect")
	before = len(s.fake.Requests())
	run()
	if got := len(s.fake.Requests()); got != before {
		t.Errorf("%d requests with a token that is refused", got-before)
	}
}

// E13-REQ-03: assignments and mentions are one direct message each, with a link and only the title.
func TestDirectMessages(t *testing.T) {
	t.Parallel()
	s := startSlackConnected(t)
	maya, ben := s.id(t, "maya@company.com"), s.id(t, "ben@agency.co")
	started := time.Now()
	item := s.rafi.createItem("WEB", "Fix <!channel> *now* & <@U4>", object{"assignee_id": maya, "description": "The secret plan"})
	s.wantSent(t, "maya: Rafi Pratama assigned you / WEB-1 Fix <!channel> *now* & <@U4>")
	if took := time.Since(started); took > 10*time.Second {
		t.Errorf("the message took %v", took)
	}
	m := s.fake.Messages()[0]
	if want := s.instance.app.cfg.BaseURL.JoinPath("acme/work-items/WEB-1").String(); m.URL != want {
		t.Errorf("the link leads to %s, want %s", m.URL, want)
	}
	if text := m.Form.Get("text"); text != "Rafi Pratama assigned you: WEB-1 Fix &lt;!channel&gt; *now* &amp; &lt;@U4&gt;" || m.Form.Get("mrkdwn") != "false" {
		t.Errorf("the text is %q", text)
	}

	s.jon.comment(item, "Hidden words for "+at(maya)).want(t, http.StatusCreated, "")
	s.wantSent(t, "maya: Rafi Pratama assigned you / WEB-1 Fix <!channel> *now* & <@U4>", "maya: Jon mentioned you / WEB-1 Fix <!channel> *now* & <@U4>")
	for _, m := range s.fake.Messages() {
		if all := fmt.Sprint(m.Form); strings.Contains(all, "secret") || strings.Contains(all, "Hidden") {
			t.Errorf("the message has more than the title: %s", all)
		}
	}

	// Whom Slack does not know has it in the inbox only. The project is shared with Ben first.
	s.rafi.put(webProject+"/members/"+ben, nil).want(t, http.StatusNoContent, "")
	s.rafi.assign(item, ben)
	s.settle(t)
	s.ben.wantTold("", "Rafi assignment WEB-1 *")
	// Other kinds are off, and handling an event again tells nobody twice.
	s.rafi.setStatus(item, "Working on")
	s.settle(t)
	s.repeat(t, "comment.created")
	s.repeat(t, "work_item.updated")
	s.repeat(t, "work_item.created")
	if got := s.sent(t); len(got) != 2 {
		t.Errorf("Slack has %q", got)
	}
	if got := s.text(t, "SELECT string_agg(slack_state, ',') FROM notifications WHERE reason = 'assignment' AND user_id = '"+ben+"'"); got != "dropped" {
		t.Errorf("the message to Ben is %s", got)
	}
}

// Kinds that are off at first work as well: a status is one message for each change, or for several
// that come before it goes out.
func TestOtherKindsInSlack(t *testing.T) {
	t.Parallel()
	s := startSlackConnected(t)
	item := s.maya.createItem("WEB", "Work")
	s.settle(t)
	s.maya.choose(choice("status", "slack", true))
	s.maya.choose(choice("comment", "slack", true))
	s.maya.choose(choice("comment", "in_app", false))
	s.rafi.setStatus(item, "Working on")
	s.wantSent(t, "maya: Rafi Pratama changed status / WEB-1 Work / Backlog → Working on")
	s.fake.Limit(1, 2)
	s.rafi.setStatus(item, "Backlog")
	s.settle(t)
	s.waitFor(t, "SELECT CASE WHEN count(*) = 0 THEN 1 ELSE 0 END FROM river_job WHERE kind = 'notify.slack' AND state IN ('available', 'scheduled') AND metadata::text LIKE '%snoozes%'")
	s.rafi.setStatus(item, "Completed")
	s.jon.comment(item, "Good").want(t, http.StatusCreated, "")
	got := s.sent(t)
	slices.Sort(got)
	want := []string{
		"maya: Jon commented / WEB-1 Work", "maya: Rafi Pratama changed status / WEB-1 Work / Backlog → Working on", "maya: Rafi Pratama completed / WEB-1 Work / Marked as done",
	}
	if !slices.Equal(got, want) {
		t.Errorf("Slack has %q", got)
	}
	s.maya.wantTold("", "Rafi status WEB-1 *") // nothing of the comment
}

// E13-REQ-04
func TestSlackSettings(t *testing.T) {
	t.Parallel()
	s := startSlack(t)
	s.startWorker(t, nil)
	slackOf := func(c *client) string {
		t.Helper()
		body := c.get(notificationSettings).want(t, http.StatusOK, "").body
		on := []string{}
		for _, item := range body["kinds"].([]any) {
			kind := item.(map[string]any)
			if value, there := kind["slack"]; !there {
				on = append(on, "-")
			} else if value == true {
				on = append(on, kind["kind"].(string))
			}
		}
		return strings.TrimSpace(strings.Join(on, " ") + fmt.Sprint(" ", body["slack"]))
	}
	const without = "- - - - - - <nil>"
	if got := slackOf(s.maya); got != without {
		t.Errorf("without a connection the settings have %s", got)
	}
	s.maya.patch(notificationSettings, choice("status", "slack", true)).wantProblem(t, "body.kinds[0].slack")
	s.maya.patch(notificationSettings, object{"slack_enabled": false}).wantProblem(t, "body.slack_enabled")
	item := s.rafi.createItem("WEB", "Before", object{"assignee_id": s.id(t, "maya@company.com")})
	s.settle(t)

	s.connect(t, s.rafi, botToken)
	if got := slackOf(s.maya); got != "mention assignment map[account:acme.slack.com enabled:true paused:false]" {
		t.Errorf("at first the settings have %s", got)
	}
	s.maya.choose(choice("assignment", "slack", false))
	s.maya.choose(choice("due_date", "slack", true))
	s.maya.choose(object{"slack_enabled": false})
	if got := slackOf(s.maya); got != "mention due_date map[account:acme.slack.com enabled:false paused:false]" {
		t.Errorf("the settings have %s", got)
	}
	if got := slackOf(s.jon); got != "mention assignment map[account:acme.slack.com enabled:true paused:false]" {
		t.Errorf("Jon has %s", got)
	}
	maya := s.id(t, "maya@company.com")
	mention := func() { s.jon.comment(item, "Look "+at(maya)).want(t, http.StatusCreated, "") }
	mention() // all of Slack is off
	s.sent(t)
	s.maya.choose(object{"slack_enabled": true})
	s.rafi.createItem("WEB", "Off", object{"assignee_id": maya})
	s.wantSent(t)
	mention()
	s.wantSent(t, "maya: Jon mentioned you / WEB-1 Before")

	// The choices are still there after a connection comes back.
	s.rafi.delete(slackPath).want(t, http.StatusNoContent, "")
	if got := slackOf(s.maya); got != without {
		t.Errorf("after disconnecting the settings have %s", got)
	}
	s.connect(t, s.rafi, botToken)
	if got := slackOf(s.maya); !strings.HasPrefix(got, "mention due_date map") {
		t.Errorf("the settings have %s", got)
	}
}

// E13-REQ-05, INV-1: whoever may no longer see it when it goes out gets nothing. The same goes for
// what has become old news meanwhile.
func TestAccessIsCheckedBeforeSending(t *testing.T) {
	t.Parallel()
	for name, meanwhile := range map[string]func(s slackers, maya string, item map[string]any){
		"the project": func(s slackers, maya string, _ map[string]any) {
			s.rafi.delete(projects+"/SEC/members/"+maya).want(t, http.StatusNoContent, "")
		},
		"the workspace": func(s slackers, _ string, _ map[string]any) {
			s.rafi.remove(s.rafi.member("maya@company.com")).want(t, http.StatusNoContent, "")
		},
		"the choice": func(s slackers, _ string, _ map[string]any) { s.maya.choose(choice("mention", "slack", false)) },
		"it is read": func(s slackers, _ string, _ map[string]any) {
			s.maya.change(s.maya.notifications("")[0], object{"read": true}).want(t, http.StatusNoContent, "")
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := startSlackConnected(t)
			maya := s.id(t, "maya@company.com")
			s.rafi.createProject("SEC", object{"visibility": "private"})
			s.rafi.put(projects+"/SEC/members/"+maya, nil).want(t, http.StatusNoContent, "")
			item := s.rafi.createItem("SEC", "Hidden")
			s.settle(t)
			s.fake.Limit(1, 600)
			s.rafi.comment(item, "Look "+at(maya)).want(t, http.StatusCreated, "")
			s.settle(t)
			s.waitFor(t, "SELECT CASE WHEN count(*) = 0 THEN 1 ELSE 0 END FROM river_job WHERE kind = 'notify.slack' AND state IN ('available', 'scheduled') AND metadata::text LIKE '%snoozes%'")
			meanwhile(s, maya, item)
			s.retry(t)
			s.wantSent(t)
			if got := s.text(t, "SELECT coalesce(string_agg(slack_state, ','), 'dropped') FROM notifications WHERE slack_reason = 'mention'"); got != "dropped" {
				t.Errorf("the message is %s", got)
			}
		})
	}
}

// A mention in a page leads to that page, unless it is archived before the message goes out.
func TestPageMentionsInSlack(t *testing.T) {
	t.Parallel()
	s, option := fakeSlack(t)
	s.team, _ = startPages(t, option)
	s.startWorker(t, nil)
	s.connect(t, s.rafi, botToken)
	maya := s.id(t, "maya@company.com")
	page := s.rafi.createPage("Goals")
	s.rafi.writeText(page, 1, paragraph(mentionOf(maya))).want(t, http.StatusOK, "")
	want := "maya: Rafi Pratama mentioned you in a page / Goals"
	s.wantSent(t, want)
	if got, to := s.fake.Messages()[0].URL, s.instance.app.cfg.BaseURL.JoinPath("acme/pages", fmt.Sprint(page["id"])).String(); got != to {
		t.Errorf("the link leads to %s, want %s", got, to)
	}

	other := s.rafi.createPage("Old")
	s.fake.Limit(1, 600)
	s.rafi.writeText(other, 1, paragraph(mentionOf(maya))).want(t, http.StatusOK, "")
	s.settle(t)
	s.waitFor(t, "SELECT CASE WHEN count(*) = 0 THEN 1 ELSE 0 END FROM river_job WHERE kind = 'notify.slack' AND state IN ('available', 'scheduled') AND metadata::text LIKE '%snoozes%'")
	s.rafi.archivePage(other)
	s.retry(t)
	s.wantSent(t, want)
}

// What Slack refuses for now while somebody disconnects it does not wait for the next connection.
func TestDisconnectWhileAMessageIsRefused(t *testing.T) {
	t.Parallel()
	s := startSlackConnected(t)
	s.fake.Limit(1, 1)
	s.fake.During("chat.postMessage", func() {
		s.priya.delete(slackPath)
		s.rafi.put(slackPath, object{"bot_token": botToken, "version": 0})
	})
	s.rafi.createItem("WEB", "Refused", object{"assignee_id": s.id(t, "maya@company.com")})
	s.wantSent(t)
	s.rafi.wantSlackState("connected")
}

// The same while Slack answers something that has to be asked first.
func TestAccessIsCheckedWhileSlackAnswers(t *testing.T) {
	t.Parallel()
	s := startSlackConnected(t)
	maya := s.id(t, "maya@company.com")
	s.rafi.createProject("SEC", object{"visibility": "private"})
	s.rafi.put(projects+"/SEC/members/"+maya, nil).want(t, http.StatusNoContent, "")
	item := s.rafi.createItem("SEC", "Hidden")
	var removed response
	s.fake.During("conversations.open", func() { removed = s.rafi.delete(projects + "/SEC/members/" + maya) })
	s.rafi.comment(item, "Look "+at(maya)).want(t, http.StatusCreated, "")
	s.wantSent(t)
	removed.want(t, http.StatusNoContent, "")
	if asked := s.fake.Requests(); asked[len(asked)-1] != "conversations.open" {
		t.Errorf("Slack was asked %q", asked)
	}
	if got := s.text(t, "SELECT string_agg(slack_state, ',') FROM notifications WHERE slack_reason = 'mention'"); got != "dropped" {
		t.Errorf("the message is %s", got)
	}
}

// E13-REQ-06: Slack says how long to wait, and one person gets one message in a second.
func TestSlackLimits(t *testing.T) {
	t.Parallel()
	s := startSlackConnected(t)
	maya, jon := s.id(t, "maya@company.com"), s.id(t, "jon@company.com")
	s.fake.Limit(1, 2)
	started := time.Now()
	s.rafi.createItem("WEB", "Work", object{"assignee_id": maya})
	s.wantSent(t, "maya: Rafi Pratama assigned you / WEB-1 Work")
	if after := s.fake.Messages()[0].At.Sub(started); after < 2*time.Second {
		t.Errorf("sent again after %v, want 2 seconds", after)
	}
	posts := func() int { return strings.Count(strings.Join(s.fake.Requests(), " "), "chat.postMessage") }
	if n := posts(); n != 2 {
		t.Errorf("tried %d times, want 2", n)
	}
	for n := range 4 {
		s.rafi.createItem("WEB", fmt.Sprint("More ", n), object{"assignee_id": maya})
		s.rafi.createItem("WEB", fmt.Sprint("Other ", n), object{"assignee_id": jon})
	}
	if got := s.sent(t); len(got) != 9 || len(slices.Compact(slices.Sorted(slices.Values(got)))) != 9 {
		t.Errorf("Slack has %q", got)
	}
	// The server would have refused two in one second, and nobody even tried.
	if n := posts(); n != 10 {
		t.Errorf("tried %d times, want 10", n)
	}
}

// E13-REQ-06: a message that may have arrived is not sent again, whether the answer or the server is lost.
func TestSlackMessagesAreNeverSentTwice(t *testing.T) {
	t.Parallel()
	s := startSlack(t)
	worker := s.startWorker(t, nil)
	s.connect(t, s.rafi, botToken)
	maya := s.id(t, "maya@company.com")
	s.fake.Lose(1)
	s.rafi.createItem("WEB", "Lost", object{"assignee_id": maya})
	lost := "maya: Rafi Pratama assigned you / WEB-1 Lost"
	s.wantSent(t, lost)

	// The process is killed after the request went out: the row says so, and the job runs again.
	arrived, answer := make(chan struct{}), make(chan struct{})
	s.fake.Hold(func() { close(arrived); <-answer })
	s.rafi.createItem("WEB", "Killed", object{"assignee_id": maya})
	<-arrived
	const state = "SELECT slack_state FROM notifications ORDER BY id DESC LIMIT 1"
	if got := s.text(t, state); got != "sending" {
		t.Errorf("while it goes out it is %s", got)
	}
	s.exec(t, "CREATE TABLE killed AS SELECT n.id, n.slack_job FROM notifications n WHERE slack_state = 'sending'")
	s.fake.Hold(nil)
	close(answer)
	s.sent(t)
	if err := worker.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	s.exec(t, "UPDATE notifications n SET slack_state = 'sending', slack_job = k.slack_job FROM killed k WHERE k.id = n.id")
	s.exec(t, "UPDATE river_job SET state = 'available', finalized_at = NULL, scheduled_at = now() - interval '1 second' WHERE id = (SELECT slack_job FROM killed)")
	s.startWorker(t, nil)
	s.wantSent(t, lost, "maya: Rafi Pratama assigned you / WEB-2 Killed")
	if got := s.text(t, state); got != "dropped" {
		t.Errorf("afterwards it is %s", got)
	}
	s.maya.wantTold("", "Rafi assignment WEB-2 *, Rafi assignment WEB-1 *")
}

// E13-REQ-06: while Slack is down, the inbox works as ever, and messages wait for up to a day.
func TestSlackIsDown(t *testing.T) {
	t.Parallel()
	s := startSlackConnected(t)
	maya := s.id(t, "maya@company.com")
	s.fake.SetDown(true)
	messages := s.maya.follow()
	s.idle(t)
	started := time.Now()
	s.rafi.createItem("WEB", "First", object{"assignee_id": maya})
	wantNext(t, messages, "work_item.created")
	wantNext(t, messages, "inbox.changed")
	s.maya.wantTold("", "Rafi assignment WEB-1 *")
	if took := time.Since(started); took > 3*time.Second {
		t.Errorf("the inbox took %v", took)
	}
	s.rafi.createItem("WEB", "Second", object{"assignee_id": maya})
	s.settle(t)
	waiting := func(want int) {
		t.Helper()
		s.waitFor(t, "SELECT count(*) FROM river_job WHERE kind = 'notify.slack' AND state IN ('available', 'running')")
		if n := s.count(t, "SELECT count(*) FROM notifications WHERE slack_state = 'waiting'"); n != want {
			t.Errorf("%d messages wait, want %d", n, want)
		}
	}
	for range 3 {
		s.retry(t)
		waiting(2)
	}
	if got := s.arrived(); len(got) != 0 {
		t.Errorf("Slack has %q", got)
	}
	s.rafi.wantSlackState("connected") // it is no reason to connect again
	s.exec(t, "UPDATE notifications SET shown_at = shown_at - interval '25 hours' WHERE work_item_id = (SELECT id FROM work_items WHERE title = 'First')")
	s.retry(t)
	waiting(1)
	s.fake.SetDown(false)
	s.retry(t)
	s.wantSent(t, "maya: Rafi Pratama assigned you / WEB-2 Second")
}

// E13-REQ-06: when Slack answers that something went wrong inside, the message may have arrived. Only
// the first one is lost that way: the others wait until Slack works again.
func TestSlackFailsInside(t *testing.T) {
	t.Parallel()
	s := startSlackConnected(t)
	maya, jon := s.id(t, "maya@company.com"), s.id(t, "jon@company.com")
	s.rafi.createItem("WEB", "Before", object{"assignee_id": maya})
	s.sent(t)
	time.Sleep(time.Second)
	posts := func() int { return strings.Count(strings.Join(s.fake.Requests(), " "), "chat.postMessage") }
	before := posts()

	s.fake.SetBroken(true)
	s.rafi.createItem("WEB", "Lost", object{"assignee_id": maya})
	s.sent(t)
	for n, to := range []string{jon, maya, jon} {
		s.rafi.createItem("WEB", fmt.Sprint("Waits ", n), object{"assignee_id": to})
	}
	s.settle(t)
	for range 2 {
		s.retry(t)
		s.waitFor(t, "SELECT count(*) FROM river_job WHERE kind = 'notify.slack' AND state IN ('available', 'running')")
	}
	if n := posts() - before; n != 1 {
		t.Errorf("%d messages went out while Slack failed, want 1", n)
	}
	s.rafi.wantSlackState("connected")
	s.fake.SetBroken(false)
	s.retry(t)
	got := s.sent(t)
	slices.Sort(got)
	if want := []string{
		"jon: Rafi Pratama assigned you / WEB-3 Waits 0", "jon: Rafi Pratama assigned you / WEB-5 Waits 2",
		"maya: Rafi Pratama assigned you / WEB-1 Before", "maya: Rafi Pratama assigned you / WEB-4 Waits 1",
	}; !slices.Equal(got, want) {
		t.Errorf("Slack has %q, want %q", got, want)
	}
}

// Looking everyone up can take minutes, because Slack slows it down. The inbox does not wait for that.
func TestLookingUpPeopleHoldsNothingUp(t *testing.T) {
	t.Parallel()
	s := startSlackConnected(t)
	maya := s.id(t, "maya@company.com")
	messages := s.maya.follow()
	s.idle(t)
	s.fake.Limit(1, 10)
	s.rafi.post(slackPath+"/match", nil).want(t, http.StatusAccepted, "")
	running := "SELECT count(*) FROM river_job WHERE kind = 'slack.match' AND state = 'running'"
	for deadline := time.Now().Add(5 * time.Second); s.count(t, running) == 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("nobody is looked up")
		}
	}
	s.rafi.createItem("WEB", "Meanwhile", object{"assignee_id": maya})
	wantNext(t, messages, "work_item.created")
	wantNext(t, messages, "inbox.changed")
	if s.count(t, running) == 0 {
		t.Error("the inbox was only filled after everyone was looked up")
	}
	s.matched(t)
	s.wantSent(t, "maya: Rafi Pratama assigned you / WEB-1 Meanwhile")
}

// E13-REQ-07
func TestSlackTokenIsRevoked(t *testing.T) {
	t.Parallel()
	s := startSlackConnected(t)
	maya := s.id(t, "maya@company.com")
	s.fake.Limit(1, 2)
	s.rafi.createItem("WEB", "Waits", object{"assignee_id": s.id(t, "jon@company.com")})
	s.settle(t)
	// The message to Jon may be tried again, and refused, right after this change.
	messages := s.priya.follow()
	s.fake.Change(func() { s.app.Refuses = "token_revoked" })
	s.rafi.createItem("WEB", "Refused", object{"assignee_id": maya})
	for deadline := time.Now().Add(30 * time.Second); ; {
		if name, _ := next(messages); strings.HasPrefix(name, "integration.") {
			break
		} else if name == "end" || time.Now().After(deadline) {
			t.Fatal("no signal about the integration")
		}
	}
	s.wantSent(t)
	state := s.priya.wantSlackState("reconnect")
	if state["problem"] != "token_refused" || state["problem_since"] == nil || state["account"] != "acme.slack.com" {
		t.Errorf("Slack is %v", state)
	}
	asked := len(s.fake.Requests())
	s.rafi.createItem("WEB", "Not in Slack", object{"assignee_id": maya})
	s.wantSent(t)
	if n := len(s.fake.Requests()); n != asked {
		t.Errorf("%d requests with a token that is refused", n-asked)
	}
	s.rafi.post(slackPath+"/test", nil).want(t, http.StatusConflict, "slack_reconnect")
	s.rafi.post(slackPath+"/match", nil).want(t, http.StatusConflict, "slack_reconnect")
	if body := s.maya.get(notificationSettings).body["slack"].(map[string]any); body["paused"] != true {
		t.Errorf("the settings say %v", body)
	}
	s.maya.wantTold("", "Rafi assignment WEB-3 *, Rafi assignment WEB-2 *")

	s.fake.Add(newToken, &slacktest.App{Team: "acme", Users: s.app.Users})
	if again := s.connect(t, s.priya, newToken); again["state"] != "connected" || again["connected_by"] != "Priya" || again["problem_since"] != nil {
		t.Errorf("connected again: %v", again)
	}
	s.wantSent(t)
	s.rafi.createItem("WEB", "New", object{"assignee_id": maya})
	s.wantSent(t, "maya: Rafi Pratama assigned you / WEB-4 New")

	// Without a permission it is the same, with another reason.
	s.fake.Add(newToken, &slacktest.App{Team: "acme", Users: s.app.Users, Scopes: "users:read"})
	s.rafi.createItem("WEB", "Refused", object{"assignee_id": maya})
	s.sent(t)
	if state := s.rafi.wantSlackState("reconnect"); state["problem"] != "permission_missing" {
		t.Errorf("Slack is %v", state)
	}
	// The app gets it back, and keeps its token.
	s.rafi.post(slackPath+"/match", nil).want(t, http.StatusConflict, "slack_reconnect")
	s.fake.Add(newToken, &slacktest.App{Team: "acme", Users: s.app.Users})
	s.rafi.post(slackPath+"/match", nil).want(t, http.StatusAccepted, "")
	if state := s.rafi.wantSlackState("connected"); state["problem_since"] != nil {
		t.Errorf("Slack is %v", state)
	}
	s.rafi.createItem("WEB", "Newer", object{"assignee_id": maya})
	s.wantSent(t, "maya: Rafi Pratama assigned you / WEB-4 New", "maya: Rafi Pratama assigned you / WEB-6 Newer")
}

// A token that is replaced while Slack refuses the old one is no reason to connect again: the same goes
// out with the new one.
func TestSlackTokenIsReplacedMeanwhile(t *testing.T) {
	t.Parallel()
	s := startSlackConnected(t)
	third := "xoxb-acme-3"
	s.fake.Add(newToken, &slacktest.App{Team: "acme", Users: s.app.Users})
	s.fake.Add(third, &slacktest.App{Team: "acme", Users: s.app.Users})
	replace := func(token string) func() {
		return func() {
			s.priya.put(slackPath, object{"bot_token": token, "version": s.priya.get(slackPath).body["version"]})
		}
	}
	refuse := func(token string) { s.fake.Add(token, &slacktest.App{Team: "acme", Refuses: "token_revoked"}) }

	refuse(botToken)
	s.fake.During("auth.test", replace(newToken))
	s.rafi.createItem("WEB", "Work", object{"assignee_id": s.id(t, "maya@company.com")})
	work := "maya: Rafi Pratama assigned you / WEB-1 Work"
	s.wantSent(t, work)
	s.matched(t)

	s.rafi.post(slackPath+"/test", nil).want(t, http.StatusNoContent, "")
	time.Sleep(time.Second)
	refuse(newToken)
	s.fake.During("chat.postMessage", replace(third))
	s.rafi.post(slackPath+"/test", nil).want(t, http.StatusNoContent, "")
	s.rafi.wantSlackState("connected")
	test := "rafi: This is a test. Your notifications will arrive here. / Acme"
	s.wantSent(t, work, test, test)
}

// After a restore with another PACETION_SECRET_KEY, members see the same as admins: it is paused.
func TestSlackWithAnotherKey(t *testing.T) {
	t.Parallel()
	s := startSlack(t)
	worker := s.startWorker(t, nil)
	s.connect(t, s.rafi, botToken)
	maya := s.id(t, "maya@company.com")
	s.fake.Limit(1, 600)
	s.rafi.createItem("WEB", "Waits", object{"assignee_id": maya})
	s.settle(t)
	const waiting = "SELECT count(*) FROM notifications WHERE slack_state = 'waiting'"
	s.waitFor(t, "SELECT count(*) FROM river_job WHERE kind = 'notify.slack' AND state IN ('available', 'running')")
	if n := s.count(t, waiting); n != 1 {
		t.Fatalf("%d messages wait, want 1", n)
	}
	if err := worker.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}

	cfg := s.instance.app.cfg
	cfg.SecretKey = strings.Repeat("another key ", 4)
	a, err := newApp(t.Context(), cfg, slog.New(slog.DiscardHandler), false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.close)
	server := httptest.NewServer(a.handler())
	t.Cleanup(server.Close)
	old, before := s.rafi.url, s.instance.app
	s.instance.app, s.rafi.url, s.maya.url = a, server.URL, server.URL
	defer func() { s.instance.app, s.rafi.url, s.maya.url = before, old, old }()
	s.startWorker(t, nil)
	if state := s.rafi.wantSlackState("reconnect"); state["problem"] != "secrets_unreadable" {
		t.Errorf("Slack is %v", state)
	}
	if body := s.maya.get(notificationSettings).body["slack"].(map[string]any); body["paused"] != true {
		t.Errorf("the settings say %v", body)
	}
	s.rafi.createItem("WEB", "Not in Slack", object{"assignee_id": maya})
	s.settle(t)
	if n := s.count(t, "SELECT count(*) FROM notifications WHERE slack_state IS NOT NULL") + s.count(t, "SELECT count(*) FROM river_job WHERE kind = 'notify.slack'"); n != 2 {
		t.Errorf("something new is queued for Slack: %d", n)
	}
	s.connect(t, s.rafi, botToken)
	if n := s.count(t, waiting); n != 0 {
		t.Errorf("%d messages from before still wait", n)
	}
	s.retry(t)
	s.wantSent(t)
	s.rafi.createItem("WEB", "New", object{"assignee_id": maya})
	s.wantSent(t, "maya: Rafi Pratama assigned you / WEB-3 New")
}

// INV-5: every new connection starts with the same version. A page from before somebody disconnected
// does not overwrite the next one.
func TestOldPageOfAnotherSlackConnection(t *testing.T) {
	t.Parallel()
	s := startSlack(t)
	s.fake.Add(newToken, &slacktest.App{Team: "globex"})
	seen := s.rafi.put(slackPath, object{"bot_token": botToken, "version": 0}).want(t, http.StatusOK, "").body
	s.priya.delete(slackPath).want(t, http.StatusNoContent, "")
	next := s.priya.put(slackPath, object{"bot_token": newToken, "version": 0}).want(t, http.StatusOK, "").body
	if next["version"] != seen["version"] || next["connection_id"] == seen["connection_id"] {
		t.Fatalf("the next connection is %v, after %v", next, seen)
	}
	save := func(seen map[string]any) response {
		return s.rafi.put(slackPath, object{"bot_token": botToken, "version": seen["version"], "connection_id": seen["connection_id"]})
	}
	save(seen).want(t, http.StatusConflict, "version_conflict")
	if got := s.rafi.get(slackPath).body["account"]; got != "globex.slack.com" {
		t.Errorf("connected to %v", got)
	}
	save(next).want(t, http.StatusOK, "")
}

// E13-REQ-08
func TestSlackTestMessage(t *testing.T) {
	t.Parallel()
	s := startSlackConnected(t)
	s.priya.post(slackPath+"/test", nil).want(t, http.StatusNoContent, "")
	s.wantSent(t, "priya: This is a test. Your notifications will arrive here. / Acme")
	time.Sleep(time.Second)

	s.fake.Limit(1, 1)
	s.priya.post(slackPath+"/test", nil).want(t, http.StatusServiceUnavailable, "slack_busy")
	time.Sleep(1100 * time.Millisecond)
	s.fake.Lose(1)
	s.priya.post(slackPath+"/test", nil).want(t, http.StatusServiceUnavailable, "slack_unclear")
	s.fake.SetDown(true)
	time.Sleep(time.Second)
	s.priya.post(slackPath+"/test", nil).want(t, http.StatusServiceUnavailable, "slack_unreachable")
	s.fake.SetDown(false)

	// Lina is an admin whom Slack does not know, until she joins it.
	lina := s.addMember(t, s.rafi, "lina@company.com", "admin")
	lina.post(slackPath+"/test", nil).want(t, http.StatusConflict, "slack_not_matched")
	s.fake.Change(func() { s.app.Users = append(s.app.Users, slacktest.User{ID: "U5", Email: "lina@company.com"}) })
	time.Sleep(time.Second)
	lina.post(slackPath+"/test", nil).want(t, http.StatusNoContent, "")
	s.fake.Change(func() { s.app.Refuses = "invalid_auth" })
	time.Sleep(time.Second)
	lina.post(slackPath+"/test", nil).want(t, http.StatusConflict, "slack_reconnect")
	s.rafi.wantSlackState("reconnect")
}

// E13-REQ-09
func TestDisconnectSlack(t *testing.T) {
	t.Parallel()
	s := startSlackConnected(t)
	s.fake.Limit(1, 2)
	s.rafi.createItem("WEB", "Waits", object{"assignee_id": s.id(t, "maya@company.com")})
	s.settle(t)
	s.waitFor(t, "SELECT CASE WHEN count(*) = 0 THEN 1 ELSE 0 END FROM notifications WHERE slack_state = 'waiting'")
	id := s.text(t, "SELECT id::text FROM integration_connections")
	s.priya.delete(slackPath).want(t, http.StatusNoContent, "")
	for _, table := range []string{"integration_connections", "integration_secrets", "integration_addresses", "slack_people"} {
		if n := s.count(t, "SELECT count(*) FROM "+table); n != 0 {
			t.Errorf("%d rows are left in %s", n, table)
		}
	}
	s.wantEvent(t, "integration.disconnected", id)
	s.connect(t, s.rafi, botToken) // what waited is not sent through a new connection
	s.wantSent(t)
	s.rafi.delete(slackPath).want(t, http.StatusNoContent, "")
	s.rafi.delete(slackPath).want(t, http.StatusNotFound, "not_found")
	s.rafi.wantSlackState("draft")
}

// INV-1: Rafi and Eve have a workspace each, with a Slack of their own, and Maya is in both.
func TestTwoWorkspacesWithSlack(t *testing.T) {
	t.Parallel()
	s := startSlackConnected(t)
	const globexToken, beta = "xoxb-globex", "/api/v1/workspaces/beta"
	s.fake.Add(globexToken, &slacktest.App{Team: "globex", Users: []slacktest.User{{ID: "U3", Email: "eve@example.com"}, {ID: "U1", Email: "maya@company.com"}}})
	eve := s.addUser(t, "eve@example.com")
	eve.post("/api/v1/workspaces", object{"name": "Beta", "slug": "beta"}).want(t, http.StatusCreated, "")
	eve.put(beta+"/integrations/slack", object{"bot_token": globexToken, "version": 0}).want(t, http.StatusOK, "")
	url := eve.post(beta+"/invites", invitesBody("maya@company.com", "member")).want(t, http.StatusCreated, "").items(t)[0]["url"]
	s.maya.accept(tokenOf(t, url)).want(t, http.StatusOK, "")
	eve.post(beta+"/projects", object{"name": "Beta", "identifier": "BET"}).want(t, http.StatusCreated, "")
	s.settle(t)
	s.matched(t)

	maya := s.id(t, "maya@company.com")
	s.rafi.createItem("WEB", "Of Acme", object{"assignee_id": maya})
	s.sent(t)
	eve.post(beta+"/projects/BET/work-items", object{"title": "Of Beta", "assignee_id": maya}).want(t, http.StatusCreated, "")
	s.sent(t)
	var got []string
	for _, m := range s.fake.Messages() {
		got = append(got, m.Team+" "+m.To+" "+m.Form.Get("channel")+" "+m.Shown[strings.Index(m.Shown, "\n")+1:])
	}
	if want := []string{"acme maya@company.com DU3 WEB-1 Of Acme", "globex maya@company.com DU1 BET-1 Of Beta"}; !slices.Equal(got, want) {
		t.Errorf("Slack has %q, want %q", got, want)
	}

	for _, r := range []response{
		eve.get(slackPath), eve.put(slackPath, object{"bot_token": globexToken, "version": 1}), eve.delete(slackPath), eve.get(slackPath + "/people"),
		eve.post(slackPath+"/match", nil), eve.post(slackPath+"/test", nil),
	} {
		r.want(t, http.StatusNotFound, "not_found")
	}
	if r := eve.get(beta+"/integrations/slack/people").want(t, http.StatusOK, ""); strings.Contains(r.raw, "rafi") {
		t.Errorf("Beta has %s", r.raw)
	}
	eve.delete(beta+"/integrations/slack").want(t, http.StatusNoContent, "")
	s.rafi.wantSlackState("connected")
	if got := s.rafi.inSlack(); got != "ben missing, jon matched, maya matched, priya matched, rafi matched" {
		t.Errorf("in Slack: %s", got)
	}
	// Row-Level Security hides the rows again, also from a query that forgets the workspace.
	if err := s.instance.app.db.InGlobal(t.Context(), func(tx pgx.Tx) error {
		var n int
		err := tx.QueryRow(t.Context(), "SELECT count(*) FROM slack_people").Scan(&n)
		if n != 0 {
			t.Errorf("the app role sees %d people without a workspace", n)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}
