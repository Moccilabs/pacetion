// Package license opens the paid features of an installation with a signed license key, which
// is checked without the internet (E14). It is the entitlement.Source of the enterprise edition.
//
// A key is "PACETION-1.<payload>.<signature>". The payload is JSON and the signature Ed25519
// over everything before the last dot, both in base64url without padding.
package license

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"

	"github.com/Moccilabs/pacetion/internal/entitlement"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
)

const (
	product = "pacetion"
	prefix  = "PACETION-1."
	// maxKeyLength is much more than the longest key that Create makes.
	maxKeyLength = 8192
)

// The reasons to refuse a key. Every one of them leaves the present license as it is.
var (
	errKeyUnreadable = httpapi.NewProblem(http.StatusUnprocessableEntity, "license_key_unreadable",
		"This is not a complete Pacetion license key. Paste everything from PACETION-1 to the end, and nothing else.")
	errKeyVersion = httpapi.NewProblem(http.StatusUnprocessableEntity, "license_key_version",
		"This license key is for another version of Pacetion. Update Pacetion, then try again.")
	errKeyUnknownSigner = httpapi.NewProblem(http.StatusUnprocessableEntity, "license_key_unknown_signer",
		"This license key is not from the makers of Pacetion, or it is newer than this version. Copy it again, or update Pacetion.")
	errKeySignature = httpapi.NewProblem(http.StatusUnprocessableEntity, "license_key_signature",
		"This license key was changed after it was made. Copy it again from your purchase email.")
	errKeyProduct = httpapi.NewProblem(http.StatusUnprocessableEntity, "license_key_product",
		"This license key is for another product.")
)

// License is what a key says.
type License struct {
	ID      uuid.UUID `json:"id"`
	Product string    `json:"product"`
	Holder  string    `json:"holder"`
	Issued  time.Time `json:"issued"`
	// Ends is the last moment of the license.
	Ends     time.Time             `json:"ends"`
	Features []entitlement.Feature `json:"features"`
	KeyID    string                `json:"key_id"` // of the public key that checks the signature
}

func (l License) ended(now time.Time) bool { return now.After(l.Ends) }

func (l License) includes(f entitlement.Feature) bool { return slices.Contains(l.Features, f) }

// PublicKeys holds the keys that check signatures, by their ID.
type PublicKeys map[string]ed25519.PublicKey

// keyID names a public key.
func keyID(key ed25519.PublicKey) string {
	sum := sha256.Sum256(key)
	return hex.EncodeToString(sum[:6])
}

func parsePublicKeys(encoded map[string]string) PublicKeys {
	keys := PublicKeys{}
	for id, text := range encoded {
		key, err := base64.StdEncoding.DecodeString(text)
		if err != nil || len(key) != ed25519.PublicKeySize || keyID(key) != id {
			panic("license: the public key " + id + " in the source code is damaged")
		}
		keys[id] = key
	}
	return keys
}

// Strict refuses a last character that differs only in bits that mean nothing.
var encoding = base64.RawURLEncoding.Strict()

// sign returns the key for a license.
func sign(l License, key ed25519.PrivateKey) (string, error) {
	l.Product, l.KeyID = product, keyID(key.Public().(ed25519.PublicKey))
	payload, err := json.Marshal(l)
	if err != nil {
		return "", err
	}
	signed := prefix + encoding.EncodeToString(payload)
	text := signed + "." + encoding.EncodeToString(ed25519.Sign(key, []byte(signed)))
	if len(text) > maxKeyLength {
		return "", errors.New("the license key would be too long")
	}
	return text, nil
}

var (
	form       = regexp.MustCompile(`^PACETION-1\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]{86}$`)
	anyVersion = regexp.MustCompile(`^PACETION-[0-9]+\.`)
)

// clean removes what email programs add to a long line. It must not be called for a text of
// any length.
func clean(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || unicode.Is(unicode.Cf, r) { // Cf: invisible characters
			return -1
		}
		return r
	}, text)
}

// parse reads a key and checks its signature. The error is a Problem that says what is wrong.
// A license that has ended is no error.
func parse(text string, keys PublicKeys) (l License, cleaned string, err error) {
	if len(text) > 2*maxKeyLength {
		return License{}, "", errKeyUnreadable
	}
	text = clean(text)
	if anyVersion.MatchString(text) && !strings.HasPrefix(text, prefix) {
		return License{}, "", errKeyVersion
	}
	if len(text) > maxKeyLength || !form.MatchString(text) {
		return License{}, "", errKeyUnreadable
	}
	dot := strings.LastIndexByte(text, '.')
	payload, err := encoding.DecodeString(text[len(prefix):dot])
	if err != nil {
		return License{}, "", errKeySignature
	}
	signature, err := encoding.DecodeString(text[dot+1:])
	if err != nil {
		return License{}, "", errKeySignature
	}
	// Nothing of this may be believed before the signature is checked.
	var claimed License
	if json.Unmarshal(payload, &claimed) != nil {
		return License{}, "", errKeySignature
	}
	key, ok := keys[claimed.KeyID]
	if !ok {
		return License{}, "", errKeyUnknownSigner
	}
	if !ed25519.Verify(key, []byte(text[:dot]), signature) {
		return License{}, "", errKeySignature
	}
	if claimed.Product != product {
		return License{}, "", errKeyProduct
	}
	return claimed, text, nil
}
