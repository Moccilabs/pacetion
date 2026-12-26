package demo

import (
	"context"
	"errors"
	"log/slog"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/platform/config"
	"github.com/Moccilabs/pacetion/internal/platform/dbtest"
	"github.com/Moccilabs/pacetion/internal/platform/tenancy"
)

func TestMain(m *testing.M) { dbtest.Main(m) }

// stuck never creates any account.
type stuck struct{ Accounts }

func (stuck) AddAccounts(ctx context.Context, _ pgx.Tx, _ []Person) error {
	<-ctx.Done()
	return ctx.Err()
}

// E18-REQ-02, E18-REQ-07: whoever waits in vain hears when to try again, and it does not count.
func TestDemosThatTakeTooLong(t *testing.T) {
	t.Parallel()
	pool := dbtest.Pool(t, dbtest.New(t).AppURL())
	s, err := New(tenancy.New(pool), config.Demo{PerAddress: 1, MaxActive: 300}, "test-secret-key-test-secret-key-test", Modules{Accounts: stuck{}}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	s.patience = time.Second
	for range 2 {
		_, err := s.Open(t.Context(), Visitor{Address: netip.MustParseAddr("203.0.113.9")})
		var status huma.StatusError
		var headers huma.HeadersError
		if !errors.As(err, &status) || status.GetStatus() != 503 || !errors.As(err, &headers) || headers.GetHeaders().Get("Retry-After") != "60" ||
			!strings.HasSuffix(status.Error(), busy+" Try again in 1 minute, or install it on your own server.") {
			t.Fatalf("the answer is %v", err)
		}
	}
	var ended int
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM demos WHERE expires_at <= now() AND address_hash IS NULL").Scan(&ended); err != nil || ended != 2 {
		t.Errorf("%d demos have ended without counting, want 2 (%v)", ended, err)
	}
}
