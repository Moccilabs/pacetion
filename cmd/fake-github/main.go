// Command fake-github is a server that acts as GitHub for the browser tests, which have no internet.
// It is part of no release.
package main

import (
	"log"
	"net/http"
	"time"

	"github.com/Moccilabs/pacetion/internal/integration/github/githubtest"
)

func main() {
	fake := &githubtest.Server{}
	// e2e/github.spec.ts knows these numbers and names. It makes its own private key, so any is good.
	fake.Add("123456", &githubtest.App{Slug: "pacetion-acme", Installations: map[int64]*githubtest.Installation{
		7001: {Account: "acme-labs", Repositories: []githubtest.Repository{
			{ID: 1, FullName: "acme-labs/web", DefaultBranch: "main"}, {ID: 2, FullName: "acme-labs/api", DefaultBranch: "main"},
			{ID: 3, FullName: "acme-labs/ios", DefaultBranch: "develop"},
		}},
	}})
	server := &http.Server{Addr: ":8090", Handler: fake, ReadHeaderTimeout: 5 * time.Second}
	log.Fatal(server.ListenAndServe())
}
