package signedid

import (
	"strings"
	"testing"

	"github.com/google/uuid"
)

func signer(t *testing.T, secret string) *Signer {
	t.Helper()
	s, err := NewSigner(secret)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestTokenRoundTrip(t *testing.T) {
	t.Parallel()
	a, b := uuid.New(), uuid.New()
	s := signer(t, "secret")
	token := s.Token("invite", a, b)
	ids, ok := s.Parse("invite", token, 2)
	if !ok || ids[0] != a || ids[1] != b {
		t.Fatalf("Parse() = %v, %v", ids, ok)
	}
	if again := signer(t, "secret").Token("invite", a, b); again != token {
		t.Error("the same secret gives another token after a restart")
	}
}

func TestParseRefusesOtherTokens(t *testing.T) {
	t.Parallel()
	s := signer(t, "secret")
	token := s.Token("invite", uuid.New(), uuid.New())
	if _, ok := s.Parse("join", token, 2); ok {
		t.Error("accepted for another purpose")
	}
	if _, ok := s.Parse("invite", token, 1); ok {
		t.Error("accepted with another number of IDs")
	}
	if _, ok := signer(t, "other").Parse("invite", token, 2); ok {
		t.Error("accepted with another secret")
	}
	for i := range token {
		other := "A"
		if token[i] == 'A' {
			other = "B"
		}
		if _, ok := s.Parse("invite", token[:i]+other+token[i+1:], 2); ok {
			t.Errorf("accepted with character %d changed", i)
		}
	}
	for _, bad := range []string{"", "x", token[1:], token + "A", token[:63] + "\n", strings.Repeat("!", len(token))} {
		if _, ok := s.Parse("invite", bad, 2); ok {
			t.Errorf("accepted %q", bad)
		}
	}
}
