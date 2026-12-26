package secret

import (
	"bytes"
	"errors"
	"testing"

	"github.com/google/uuid"
)

func box(t *testing.T, secret string) *Box {
	t.Helper()
	b, err := NewBox(secret)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestSealAndOpen(t *testing.T) {
	t.Parallel()
	workspace, value := uuid.New(), "-----BEGIN KEY-----\nabc\n"
	sealed, err := box(t, "one").Seal(workspace, "github/private_key", value)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, []byte("KEY")) {
		t.Error("the stored value has the secret in it")
	}
	// Another process with the same secret, such as after a restart.
	if got, err := box(t, "one").Open(workspace, "github/private_key", sealed); err != nil || got != value {
		t.Errorf("Open() = %q, %v", got, err)
	}
	again, err := box(t, "one").Seal(workspace, "github/private_key", value)
	if err != nil || bytes.Equal(again, sealed) {
		t.Error("the same value looks the same twice, so the database shows who has the same secret")
	}
}

func TestOpenRefuses(t *testing.T) {
	t.Parallel()
	workspace := uuid.New()
	b := box(t, "one")
	sealed, err := b.Seal(workspace, "github/private_key", "value")
	if err != nil {
		t.Fatal(err)
	}
	changed := bytes.Clone(sealed)
	changed[len(changed)-1] ^= 1
	otherNumber := bytes.Clone(sealed)
	otherNumber[0] = 9
	for name, open := range map[string]func() (string, error){
		"another installation's key": func() (string, error) { return box(t, "two").Open(workspace, "github/private_key", sealed) },
		"another workspace":          func() (string, error) { return b.Open(uuid.New(), "github/private_key", sealed) },
		"another field":              func() (string, error) { return b.Open(workspace, "github/webhook_secret", sealed) },
		"a changed value":            func() (string, error) { return b.Open(workspace, "github/private_key", changed) },
		"an unknown key number":      func() (string, error) { return b.Open(workspace, "github/private_key", otherNumber) },
		"nothing":                    func() (string, error) { return b.Open(workspace, "github/private_key", nil) },
		"only a number":              func() (string, error) { return b.Open(workspace, "github/private_key", sealed[:1]) },
	} {
		if value, err := open(); !errors.Is(err, ErrUnreadable) || value != "" {
			t.Errorf("%s: %q, %v", name, value, err)
		}
	}
}
