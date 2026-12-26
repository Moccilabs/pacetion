//go:build devkeys

// Command fake-payments is a server that acts as a payment provider for the browser tests, which have
// no internet. It is part of no release.
package main

import (
	"log"
	"net/http"
	"os"
	"time"

	"github.com/Moccilabs/pacetion/ee/billing/fakeprovider"
)

func main() {
	// The products of e2e/plans.yaml.
	provider := fakeprovider.New(os.Getenv("FAKE_PAYMENTS_URL"), map[string]int64{"prod_pro": 800, "prod_business": 1600},
		fakeprovider.Deliver(os.Getenv("FAKE_PAYMENTS_WEBHOOK_URL"), &http.Client{Timeout: 5 * time.Second}))
	server := &http.Server{Addr: ":443", Handler: provider.Handler(), ReadHeaderTimeout: 5 * time.Second}
	log.Fatal(server.ListenAndServeTLS(os.Getenv("FAKE_PAYMENTS_CERTIFICATE"), os.Getenv("FAKE_PAYMENTS_KEY")))
}
