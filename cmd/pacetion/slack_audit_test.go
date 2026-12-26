//go:build ee && devkeys

package main

import (
	"net/http"
	"strings"
	"testing"
)

// Connecting, replacing the token and disconnecting are in the audit log, without the token. What is
// sent, and looking people up, is not there.
func TestAuditSlack(t *testing.T) {
	t.Parallel()
	s := startSlack(t)
	s.fake.Add(newToken, s.app)
	s.startWorker(t, nil)
	s.record(t, s.rafi)
	s.connect(t, s.rafi, botToken)
	s.connect(t, s.priya, newToken)
	s.rafi.post(slackPath+"/match", nil).want(t, http.StatusAccepted, "")
	s.matched(t)
	s.rafi.post(slackPath+"/test", nil).want(t, http.StatusNoContent, "")
	s.priya.delete(slackPath).want(t, http.StatusNoContent, "")

	r := s.priya.get(auditLog + "?group=integrations")
	var lines []string
	for _, e := range r.entries(t) {
		if e.Subject.Name != "Slack" {
			t.Errorf("%s is about %q", e.Event, e.Subject.Name)
		}
		lines = append(lines, e.who()+" "+e.Event)
	}
	if got, want := strings.Join(lines, ", "), "Priya integration.disconnected, Priya integration.updated, Rafi Pratama integration.connected"; got != want {
		t.Errorf("the audit log has %s, want %s", got, want)
	}
	if all := s.priya.get(auditLog).raw; strings.Contains(all, "xoxb-") {
		t.Errorf("the audit log has %s", all)
	}
}
