package clerk

import (
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/Moccilabs/pacetion/internal/identity/clerk/clerktest"
	"github.com/Moccilabs/pacetion/internal/platform/outbound"
)

// clock is a time that only the test moves.
type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) read() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) pass(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// E17-REQ-03: how often Clerk is asked for its keys, and for how long they are good without an answer.
func TestKeys(t *testing.T) {
	t.Parallel()
	fake := clerktest.New("")
	server := httptest.NewServer(fake.Handler())
	t.Cleanup(server.Close)
	time0 := &clock{now: time.Now()}
	k := newKeys(server.URL+"/.well-known/jwks.json", outbound.NewTrusted(), time0.read)
	asked := 0
	// want is "found", "unknown", or "unavailable".
	find := func(step, id, want string, requests int) {
		t.Helper()
		key, err := k.find(t.Context(), id)
		got := "found"
		if _, unknown := invalid(err); unknown {
			got = "unknown"
		} else if err != nil {
			got = "unavailable"
		}
		if got != want || (key == nil) != (err != nil) {
			t.Errorf("%s: %s (%v), want %s", step, got, err, want)
		}
		if n := fake.Asked("GET") - asked; n != requests {
			t.Errorf("%s: %d requests, want %d", step, n, requests)
		}
		asked = fake.Asked("GET")
	}

	first := fake.KeyID()
	fake.SetDown(true)
	find("the first time, out of order", first, "unavailable", 1)
	find("at once again", first, "unavailable", 0)
	fake.SetDown(false)
	time0.pass(keysRetry)
	find("a moment later", first, "found", 1)
	find("known", first, "found", 0)
	find("made up", "ins_x", "unknown", 0)

	fake.ChangeKey()
	second := fake.KeyID()
	find("a new key, right after a request", second, "unknown", 0)
	time0.pass(keysPause)
	find("a new key, a minute later", second, "found", 1)
	find("the old key", first, "unknown", 0)

	time0.pass(keysPause)
	fake.SetDown(true)
	find("made up, out of order", "ins_x", "unavailable", 1)
	find("made up again", "ins_x", "unavailable", 0)
	time0.pass(keysFresh)
	find("an old one, out of order", second, "found", 1)
	find("at once again", second, "found", 0)
	time0.pass(keysUsable)
	find("a very old one", second, "unavailable", 1)
	fake.SetDown(false)
	time0.pass(keysRetry)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if _, err := k.find(t.Context(), second); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	find("after many at once", second, "found", 1)
}
