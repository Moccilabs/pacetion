// Command fake-slack is a server that acts as Slack for the browser tests, which have no internet. It
// is part of no release.
package main

import (
	"encoding/json"
	"log"
	"net/http"
	"time"

	"github.com/Moccilabs/pacetion/internal/integration/slack/slacktest"
)

func main() {
	fake := &slacktest.Server{}
	// e2e/workspace-slack.spec.ts knows these tokens and people.
	acme := &slacktest.App{Team: "acme", Users: []slacktest.User{{ID: "U1", Email: "rafi@company.com"}, {ID: "U2", Email: "slack.member@company.com"}}}
	fake.Add("xoxb-acme", acme)
	fake.Add("xoxb-acme-new", &slacktest.App{Team: "acme", Users: acme.Users})
	fake.Add("xoxb-acme-few", &slacktest.App{Team: "acme", Scopes: "users:read,users:read.email,chat:write"})
	mux := http.NewServeMux()
	mux.Handle("/api/", fake)
	// Only for the tests, which look at what has arrived and take a token away.
	mux.HandleFunc("GET /messages", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(append([]slacktest.Message{}, fake.Messages()...)) // the client is gone; nothing left to tell it
	})
	mux.HandleFunc("GET /revoke", func(http.ResponseWriter, *http.Request) { fake.Change(func() { acme.Refuses = "token_revoked" }) })
	server := &http.Server{Addr: ":8091", Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	log.Fatal(server.ListenAndServe())
}
