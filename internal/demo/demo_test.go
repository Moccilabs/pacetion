package demo

import (
	"bytes"
	"log/slog"
	"net/netip"
	"slices"
	"strings"
	"testing"

	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/config"
)

func newService(t *testing.T, log *slog.Logger, proxies ...string) *Service {
	t.Helper()
	cfg := config.Demo{PerAddress: 10, MaxActive: 300}
	for _, proxy := range proxies {
		cfg.TrustedProxies = append(cfg.TrustedProxies, netip.MustParsePrefix(proxy))
	}
	s, err := New(nil, cfg, "test-secret-key-test-secret-key-test", Modules{}, log)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// E18-REQ-07: nobody gets around the limit with a header, and nobody shares the one of a proxy.
func TestVisitorAddress(t *testing.T) {
	t.Parallel()
	var log bytes.Buffer
	s := newService(t, slog.New(slog.NewTextHandler(&log, nil)), "10.0.0.0/8", "fd00::/8")
	for _, tc := range []struct {
		peer      string
		forwarded []string
		want      string
	}{
		{"203.0.113.9:4000", nil, "203.0.113.9"},
		{"[2001:db8::7]:4000", nil, "2001:db8::7"},
		{"10.0.0.2:4000", []string{"203.0.113.9"}, "203.0.113.9"},
		{"[::ffff:10.0.0.2]:4000", []string{"203.0.113.9"}, "203.0.113.9"},
		{"[fd00::1]:4000", []string{"2001:db8::7"}, "2001:db8::7"},
		// What the visitor wrote themselves comes first, and does not count.
		{"10.0.0.2:4000", []string{"198.51.100.1, 203.0.113.9"}, "203.0.113.9"},
		{"10.0.0.2:4000", []string{"198.51.100.1", "203.0.113.9"}, "203.0.113.9"},
		// Two proxies in a row.
		{"10.0.0.2:4000", []string{"198.51.100.1, 203.0.113.9, 10.0.0.3"}, "203.0.113.9"},
		// Some proxies add the port.
		{"10.0.0.2:4000", []string{"203.0.113.9:51000"}, "203.0.113.9"},
		{"10.0.0.2:4000", []string{"[2001:db8::7]:51000"}, "2001:db8::7"},
		// Without a name, it is the last one that is known.
		{"10.0.0.2:4000", nil, "10.0.0.2"},
		{"10.0.0.2:4000", []string{"unknown"}, "10.0.0.2"},
		{"10.0.0.2:4000", []string{"203.0.113.9, unknown"}, "10.0.0.2"},
	} {
		if got := s.visitorAddress(t.Context(), tc.peer, tc.forwarded).String(); got != tc.want {
			t.Errorf("%s with %q = %s, want %s", tc.peer, tc.forwarded, got, tc.want)
		}
	}
	if log.Len() != 0 {
		t.Errorf("warned of a proxy that is in the configuration: %s", log.String())
	}
	for range 2 {
		if got := s.visitorAddress(t.Context(), "203.0.113.9:4000", []string{"198.51.100.1"}).String(); got != "203.0.113.9" {
			t.Errorf("believed a stranger: %s", got)
		}
	}
	if n := strings.Count(log.String(), "PACETION_TRUSTED_PROXIES"); n != 1 {
		t.Errorf("%d warnings of a proxy that is missing in the configuration, want 1", n)
	}
}

// E18-REQ-07
func TestAddressesAreHashed(t *testing.T) {
	t.Parallel()
	s := newService(t, slog.New(slog.DiscardHandler))
	hash := func(address string) []byte { return s.hash(netip.MustParseAddr(address)) }
	for name, tc := range map[string]struct {
		a, b string
		same bool
	}{
		"the same":                {"203.0.113.9", "203.0.113.9", true},
		"written as IPv6":         {"203.0.113.9", "::ffff:203.0.113.9", true},
		"neighbors":               {"203.0.113.9", "203.0.113.10", false},
		"one network of IPv6":     {"2001:db8:1:2::1", "2001:db8:1:2:ffff::9", true},
		"another network of IPv6": {"2001:db8:1:2::1", "2001:db8:1:3::1", false},
	} {
		if got := bytes.Equal(hash(tc.a), hash(tc.b)); got != tc.same {
			t.Errorf("%s: %s and %s count together = %v", name, tc.a, tc.b, got)
		}
	}
	if len(s.hash(netip.Addr{})) == 0 {
		t.Error("an unknown address does not count")
	}
	other, err := New(nil, config.Demo{}, "another-secret-key-another-secret-key", Modules{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(hash("203.0.113.9"), other.hash(netip.MustParseAddr("203.0.113.9"))) {
		t.Error("the hash does not depend on the key, so anyone can try all addresses")
	}
}

func TestDuration(t *testing.T) {
	t.Parallel()
	for seconds, want := range map[int]string{1: "1 minute", 60: "1 minute", 61: "2 minutes", 1200: "20 minutes", 3541: "1 hour", 3600: "1 hour", 3601: "2 hours", 86400: "24 hours"} {
		if got := duration(seconds); got != want {
			t.Errorf("duration(%d) = %q, want %q", seconds, got, want)
		}
	}
}

// E18-REQ-03: the examples only mention people and labels that exist, so that a mistake in a text
// does not show up as a name in braces.
func TestExamples(t *testing.T) {
	t.Parallel()
	p, err := newPlan("Pacific/Kiritimati")
	if err != nil {
		t.Fatal(err)
	}
	owners := 0
	for _, person := range p.workspace.People {
		if person.Role == authz.Owner {
			owners++
		}
		if !strings.HasSuffix(person.Email, "."+Domain) || person.Email != strings.ToLower(person.Email) {
			t.Errorf("%s has the address %s", person.Name, person.Email)
		}
	}
	if owners != 1 || p.visitor.Role != authz.Member {
		t.Errorf("%d owners, and the visitor is a %s", owners, p.visitor.Role)
	}
	var check func(e exampleItem)
	check = func(e exampleItem) {
		if _, ok := p.byName[e.assignee]; !ok && e.assignee != "" {
			t.Errorf("%s is assigned to %s, who does not exist", e.title, e.assignee)
		}
		for _, label := range e.labels {
			if !slices.ContainsFunc(exampleLabels, func(l exampleLabel) bool { return l.name == label }) {
				t.Errorf("%s has the label %s, which does not exist", e.title, label)
			}
		}
		for _, comment := range e.comments {
			if _, ok := p.byName[comment.by]; !ok || strings.ContainsAny(p.text(comment.text), "{}") {
				t.Errorf("comment on %s by %s: %s", e.title, comment.by, p.text(comment.text))
			}
		}
		for _, child := range e.subTasks {
			check(child)
		}
	}
	for _, project := range examples {
		for _, item := range project.items {
			check(item)
		}
	}
	for _, comment := range welcome {
		if strings.ContainsAny(p.text(comment.text), "{}") || !slices.ContainsFunc(examples[0].items, func(e exampleItem) bool { return e.title == comment.item }) {
			t.Errorf("welcome on %s: %s", comment.item, p.text(comment.text))
		}
	}
}
