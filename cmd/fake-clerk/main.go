// Command fake-clerk is a server that acts as Clerk for the browser tests, which have no internet. It is
// part of no release.
package main

import (
	"bytes"
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/Moccilabs/pacetion/internal/identity/clerk/clerktest"
)

func main() {
	fake := clerktest.New(os.Getenv("FAKE_CLERK_ISSUER"))
	mux := http.NewServeMux()
	mux.Handle("/", fake.Handler())
	// What an admin does in the dashboard of Clerk, such as POST /fake/user.deleted?email=maya@acme.com.
	mux.HandleFunc("POST /fake/{kind}", func(w http.ResponseWriter, r *http.Request) {
		if err := change(r.Context(), fake, r.PathValue("kind"), r.URL.Query().Get("email")); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
		}
	})
	server := &http.Server{Addr: ":443", Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	log.Fatal(server.ListenAndServeTLS(os.Getenv("FAKE_CLERK_CERTIFICATE"), os.Getenv("FAKE_CLERK_KEY")))
}

func change(ctx context.Context, fake *clerktest.Clerk, kind, email string) error {
	id, err := fake.Find(email)
	if err != nil {
		return err
	}
	switch kind {
	case "user.deleted":
		fake.Delete(id)
	case "user.updated": // bans the person, or takes that back
		person := fake.Get(id)
		person.Banned = !person.Banned
		fake.Save(person)
	default:
		return fmt.Errorf("%s is no change", kind)
	}
	body, header := fake.Report(kind, id)
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, os.Getenv("FAKE_CLERK_WEBHOOK_URL"), bytes.NewReader(body))
	if err != nil {
		return err
	}
	request.Header = header
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusNoContent {
		return fmt.Errorf("the report was answered with status %d", response.StatusCode)
	}
	return nil
}
