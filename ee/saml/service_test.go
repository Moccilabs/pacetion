package saml

import (
	"context"
	"crypto/x509"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/ee/saml/samltest"
	"github.com/Moccilabs/pacetion/internal/entitlement"
	"github.com/Moccilabs/pacetion/internal/platform/dbtest"
	"github.com/Moccilabs/pacetion/internal/platform/outbound"
	"github.com/Moccilabs/pacetion/internal/platform/tenancy"
)

func TestMain(m *testing.M) { dbtest.Main(m) }

type licensed struct{}

func (licensed) State(context.Context, uuid.UUID, entitlement.Feature) (entitlement.State, error) {
	return entitlement.Active, nil
}

type nobody struct{}

func (nobody) Owners(context.Context, pgx.Tx, time.Time) ([]uuid.UUID, error) { return nil, nil }

// E15-REQ-01: the metadata is loaded when an admin saves, and once a day after that. A new
// certificate is used, and a new entity ID is not.
func TestMetadataFromAnAddress(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	owner := dbtest.Pool(t, d.OwnerURL())
	idp := samltest.New(testIssuer)
	var document atomic.Value
	document.Store(idp.Metadata())
	var loads atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		loads.Add(1)
		text := document.Load().(string)
		if text == "" {
			w.WriteHeader(http.StatusBadGateway)
		}
		_, _ = w.Write([]byte(text))
	}))
	t.Cleanup(server.Close)
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	s := New(Options{
		DB: tenancy.New(dbtest.Pool(t, d.AppURL())), BaseURL: &url.URL{Scheme: "https", Host: "pacetion.example.com"}, License: licensed{}, Owners: nobody{},
		Web: outbound.New([]netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")}, roots),
	})
	admin := uuid.New()
	if _, err := owner.Exec(t.Context(), "INSERT INTO users (id, name, email, password_hash) VALUES ($1, 'Rafi', 'rafi@acme.com', 'x')", admin); err != nil {
		t.Fatal(err)
	}
	if err := s.save(t.Context(), admin, newSettings{MetadataURL: server.URL + "/metadata.xml", Hours: 12}); err != nil {
		t.Fatal(err)
	}
	upkeep := func(wantLoads int32) settings {
		t.Helper()
		before := loads.Load()
		if err := (&upkeepWorker{service: s}).Work(t.Context(), nil); err != nil {
			t.Fatal(err)
		}
		if n := loads.Load() - before; n != wantLoads {
			t.Errorf("loaded %d times, want %d", n, wantLoads)
		}
		now, err := s.settings(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return now
	}
	age := func() {
		t.Helper()
		if _, err := owner.Exec(t.Context(), "UPDATE saml_connections SET fetched_at = now() - interval '25 hours'"); err != nil {
			t.Fatal(err)
		}
	}
	first := upkeep(0) // not again on the same day
	if first.Saved.Metadata != idp.Metadata() || first.Version != 1 {
		t.Errorf("saved %+v", first)
	}

	replaced := samltest.NewOtherKey(testIssuer).Metadata()
	document.Store(replaced)
	age()
	if now := upkeep(1); now.Saved.Metadata != replaced || now.Saved.ID != first.Saved.ID || now.Version != 1 || time.Since(now.Saved.FetchedAt) > time.Hour {
		t.Errorf("after a new certificate: %+v", now)
	}
	for name, text := range map[string]string{
		"another entity ID": samltest.NewOtherKey("https://evil.example.com").Metadata(), "nonsense": "<html/>", "out of order": "",
		"expired certificate": samltest.New(testIssuer).Until(time.Now().Add(-time.Hour)).Metadata(), "too large": replaced + strings.Repeat(" ", maxMetadata),
	} {
		document.Store(text)
		age()
		if now := upkeep(1); now.Saved.Metadata != replaced {
			t.Errorf("%s replaced the metadata", name)
		}
	}
}
