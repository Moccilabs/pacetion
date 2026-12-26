package document

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestTokens(t *testing.T) {
	t.Parallel()
	ours, err := newTokens("secret")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	want := claims{WorkspaceID: uuid.New(), DocumentID: uuid.New(), UserID: uuid.New(), SessionID: uuid.New(), Write: true, SchemaVersion: 2, Expires: now.Add(tokenLife).UTC().Truncate(0)}
	token, err := ours.sign(want)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := ours.read(token, now); !ok || got != want {
		t.Errorf("read() = %+v, %v; want %+v", got, ok, want)
	}
	if _, ok := ours.read(token, now.Add(tokenLife)); ok {
		t.Error("a token works after its time")
	}
	theirs, err := newTokens("another secret")
	if err != nil {
		t.Fatal(err)
	}
	other := want
	other.DocumentID = uuid.New()
	forged, err := theirs.sign(other)
	if err != nil {
		t.Fatal(err)
	}
	for name, bad := range map[string]string{
		"with another key": forged, "with the content of another": forged[:len(forged)-43] + token[len(token)-43:],
		"empty": "", "without a signature": token[:len(token)-44], "with an empty signature": token[:len(token)-43],
	} {
		if _, ok := ours.read(bad, now); ok {
			t.Errorf("a token %s works", name)
		}
	}
}
