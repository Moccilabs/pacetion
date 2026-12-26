//go:build ee && devkeys

package main

import (
	"net/http"
	"strings"
	"testing"
)

// Whoever changes what GitHub may do is in the audit log, without any secret. What GitHub itself does
// is work, and is not there.
func TestAuditGitHub(t *testing.T) {
	t.Parallel()
	o := startOcto(t)
	o.startWorker(t, nil)
	o.record(t, o.rafi)
	o.connect(t)
	o.mapStatuses(t, "Working on", "Completed", "").want(t, http.StatusOK, "")
	o.maya.createItem("WEB", "Work")
	p := pull(1, "opened", 0)
	p.Title = "Fixes WEB-1"
	o.deliver(t, merged(p))
	version := o.rafi.get(gitHub).body["version"]
	o.rafi.put(gitHub+"/app", o.credentials(version)).want(t, http.StatusOK, "")
	o.synced(t)
	o.priya.delete(gitHub).want(t, http.StatusNoContent, "")

	r := o.priya.get(auditLog + "?group=integrations")
	var lines []string
	for _, e := range r.entries(t) {
		if e.Subject.Name != "GitHub" {
			t.Errorf("%s is about %q", e.Event, e.Subject.Name)
		}
		lines = append(lines, e.who()+" "+e.Event+" "+e.changes())
	}
	t.Log(strings.Join(lines, "\n"))
	if len(lines) != 5 || !strings.HasPrefix(lines[0], "Priya integration.disconnected") || !strings.HasPrefix(lines[4], "Rafi Pratama integration.connected") {
		t.Errorf("the audit log has:\n%s", strings.Join(lines, "\n"))
	}
	if all := o.priya.get(auditLog).raw; strings.Contains(all, gitHubSecret) || strings.Contains(all, strings.Split(o.key, "\n")[3]) || strings.Contains(all, "pull_request") {
		t.Errorf("the audit log has %s", all)
	}
}
