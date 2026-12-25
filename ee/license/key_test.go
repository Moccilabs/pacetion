package license

import (
	"crypto/ed25519"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Moccilabs/pacetion/internal/entitlement"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
)

func newPair(t *testing.T) (ed25519.PrivateKey, PublicKeys) {
	t.Helper()
	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	return private, PublicKeys{keyID(public): public}
}

func sample() License {
	return License{
		ID: uuid.New(), Holder: "Müller & Söhne “GmbH”", Issued: time.Date(2026, 12, 25, 8, 0, 0, 0, time.UTC),
		Ends: time.Date(2027, 12, 24, 23, 59, 59, 0, time.UTC), Features: entitlement.Features(),
	}
}

func mustSign(t *testing.T, l License, private ed25519.PrivateKey) string {
	t.Helper()
	text, err := sign(l, private)
	if err != nil {
		t.Fatal(err)
	}
	return text
}

// signPayload signs what sign never would.
func signPayload(private ed25519.PrivateKey, payload string) string {
	signed := prefix + encoding.EncodeToString([]byte(payload))
	return signed + "." + encoding.EncodeToString(ed25519.Sign(private, []byte(signed)))
}

func wantRefused(t *testing.T, name, text string, keys PublicKeys, codes ...string) {
	t.Helper()
	_, _, err := parse(text, keys)
	problem, ok := err.(*httpapi.Problem)
	if !ok {
		t.Errorf("%s: got %v, want one of %v", name, err, codes)
		return
	}
	for _, code := range codes {
		if problem.Code == code {
			return
		}
	}
	t.Errorf("%s: refused with %s, want one of %v", name, problem.Code, codes)
}

// E14-REQ-01
func TestKeysSurviveEmail(t *testing.T) {
	t.Parallel()
	private, keys := newPair(t)
	want := sample()
	text := mustSign(t, want, private)
	var broken strings.Builder
	for i, r := range text {
		if i > 0 && i%60 == 0 {
			broken.WriteString(" \r\n\t\u00a0\u200b")
		}
		broken.WriteRune(r)
	}
	for name, pasted := range map[string]string{"as it is": text, "in several lines": "\ufeff\n " + broken.String() + "\r\n\r\n"} {
		got, cleaned, err := parse(pasted, keys)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if cleaned != text {
			t.Errorf("%s: the key that is stored is not the one that was made", name)
		}
		if got.ID != want.ID || got.Holder != want.Holder || !got.Ends.Equal(want.Ends) || !got.Issued.Equal(want.Issued) || len(got.Features) != 2 {
			t.Errorf("%s: read %+v, want %+v", name, got, want)
		}
	}
}

// E14-REQ-02: whatever single character is changed, the key is refused.
func TestEveryChangedCharacterIsNoticed(t *testing.T) {
	t.Parallel()
	private, keys := newPair(t)
	text := mustSign(t, sample(), private)
	for i := range text {
		for _, replacement := range []byte("AB9_.") {
			if text[i] == replacement {
				continue
			}
			changed := text[:i] + string(replacement) + text[i+1:]
			if _, _, err := parse(changed, keys); err == nil {
				t.Fatalf("a key with another character at %d is accepted", i)
			}
		}
		if _, _, err := parse(text[:i]+text[i+1:], keys); err == nil {
			t.Fatalf("a key without the character at %d is accepted", i)
		}
	}
	// The last character has bits that a decoder may ignore.
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"
	for _, last := range alphabet {
		changed := text[:len(text)-1] + string(last)
		if _, _, err := parse(changed, keys); err == nil && changed != text {
			t.Errorf("a key that ends with %c instead of %c is accepted", last, text[len(text)-1])
		}
	}
}

// E14-REQ-02
func TestRefusedKeys(t *testing.T) {
	t.Parallel()
	private, keys := newPair(t)
	stranger, _ := newPair(t)
	text := mustSign(t, sample(), private)
	l := sample()
	l.Product, l.KeyID = "other", keyID(private.Public().(ed25519.PublicKey))
	other, err := json.Marshal(l)
	if err != nil {
		t.Fatal(err)
	}
	// Claims to be signed with a key that is known.
	forged := signPayload(stranger, strings.Replace(string(other), `"other"`, `"pacetion"`, 1))

	wantRefused(t, "nothing", "", keys, "license_key_unreadable")
	wantRefused(t, "text before", "Your key: "+text, keys, "license_key_unreadable")
	wantRefused(t, "text after", text+"\nBest regards", keys, "license_key_unreadable")
	wantRefused(t, "quotes", `"`+text+`"`, keys, "license_key_unreadable")
	wantRefused(t, "twice", text+"\n"+text, keys, "license_key_unreadable")
	wantRefused(t, "half", text[:len(text)/2], keys, "license_key_unreadable")
	wantRefused(t, "1 MB", strings.Repeat("a", 1<<20), keys, "license_key_unreadable")
	wantRefused(t, "1 MB of spaces", strings.Repeat(" ", 1<<20)+text, keys, "license_key_unreadable")
	wantRefused(t, "a longer key", prefix+strings.Repeat("a", maxKeyLength)+text[strings.LastIndex(text, "."):], keys, "license_key_unreadable")
	wantRefused(t, "another version", "PACETION-2."+text[len(prefix):], keys, "license_key_version")
	wantRefused(t, "another product", signPayload(private, string(other)), keys, "license_key_product")
	wantRefused(t, "another signer", mustSign(t, sample(), stranger), keys, "license_key_unknown_signer")
	wantRefused(t, "forged", forged, keys, "license_key_signature")
	wantRefused(t, "no JSON", signPayload(private, "hello"), keys, "license_key_signature")
	wantRefused(t, "no keys known", text, PublicKeys{}, "license_key_unknown_signer")
}

// Accepting the official keys must not depend on somebody running the app.
func TestPublicKeysInTheCode(t *testing.T) {
	t.Parallel()
	for id := range parsePublicKeys(officialKeys) {
		if _, isTestKey := testKeys[id]; isTestKey {
			t.Errorf("the test key %s is among the official ones", id)
		}
	}
	defer func() {
		if recover() == nil {
			t.Error("a damaged public key is accepted")
		}
	}()
	parsePublicKeys(map[string]string{"000000000000": "S6qgXEbfwXYnx/0qrVto5PdokSwRj28eif1P9xf2hrg="})
}
