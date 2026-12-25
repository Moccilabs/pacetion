// Package signedid makes tokens for links, such as invites, that the server can
// recognize without storing them.
//
// A token is a list of IDs followed by a signature over the IDs and the purpose.
// The database only holds the IDs, so a copy of it opens no link. Whoever holds the
// secret key can build the token again.
package signedid

import (
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"

	"github.com/google/uuid"
)

const (
	idLength        = 16
	signatureLength = 16
)

// Signer signs tokens. Tokens for one purpose are not valid for another.
type Signer struct {
	key []byte
}

// NewSigner derives its own key from the installation's secret. Changing the secret
// invalidates every token.
func NewSigner(secret string) (*Signer, error) {
	key, err := hkdf.Key(sha256.New, []byte(secret), nil, "pacetion signed links v1", sha256.Size)
	if err != nil {
		return nil, err
	}
	return &Signer{key: key}, nil
}

// Token returns the token for the IDs. It is safe to put in a URL.
func (s *Signer) Token(purpose string, ids ...uuid.UUID) string {
	var payload []byte
	for _, id := range ids {
		payload = append(payload, id[:]...)
	}
	return base64.RawURLEncoding.EncodeToString(append(payload, s.sign(purpose, payload)...))
}

// Parse returns the count IDs of a token, or ok=false when this server did not sign
// it for the purpose. It says nothing about whether the IDs still exist.
func (s *Signer) Parse(purpose, token string, count int) (ids []uuid.UUID, ok bool) {
	want := count*idLength + signatureLength
	if len(token) != base64.RawURLEncoding.EncodedLen(want) {
		return nil, false
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(token)
	if err != nil || len(raw) != want {
		return nil, false
	}
	payload, signature := raw[:count*idLength], raw[count*idLength:]
	if !hmac.Equal(signature, s.sign(purpose, payload)) {
		return nil, false
	}
	ids = make([]uuid.UUID, count)
	for i := range ids {
		copy(ids[i][:], payload[i*idLength:])
	}
	return ids, true
}

func (s *Signer) sign(purpose string, payload []byte) []byte {
	mac := hmac.New(sha256.New, s.key)
	mac.Write([]byte(purpose))
	mac.Write([]byte{0}) // no purpose contains it, so purpose and payload cannot run together
	mac.Write(payload)
	return mac.Sum(nil)[:signatureLength]
}
