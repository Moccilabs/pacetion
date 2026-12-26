package document

import (
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"strings"
	"time"

	"github.com/google/uuid"
)

// tokenLife is how long a token opens a connection. The connection itself lasts as long as its user
// may see the text, which the collab service asks again and again.
const tokenLife = 5 * time.Minute

// claims is what a token says: who may open which text, and what they may do with it.
type claims struct {
	WorkspaceID   uuid.UUID `json:"workspace"`
	DocumentID    uuid.UUID `json:"document"`
	UserID        uuid.UUID `json:"user"`
	SessionID     uuid.UUID `json:"session"`
	Write         bool      `json:"write"`
	SchemaVersion int       `json:"schema_version"`
	Expires       time.Time `json:"expires"`
}

// tokens signs and reads tokens. Its key comes from the secret that both services share, but the
// collab service does not read tokens: it asks this server.
type tokens struct{ key []byte }

func newTokens(secret string) (tokens, error) {
	key, err := hkdf.Key(sha256.New, []byte(secret), nil, "pacetion collaboration tokens v1", sha256.Size)
	return tokens{key: key}, err
}

func (t tokens) sign(c claims) (string, error) {
	payload, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	encoded := base64.RawURLEncoding.EncodeToString(payload)
	return encoded + "." + base64.RawURLEncoding.EncodeToString(t.mac(encoded)), nil
}

// read returns what a token says, and ok=false for one that this server did not sign or whose time is over.
func (t tokens) read(token string, now time.Time) (c claims, ok bool) {
	encoded, signature, _ := strings.Cut(token, ".")
	mac, err := base64.RawURLEncoding.DecodeString(signature)
	if err != nil || !hmac.Equal(mac, t.mac(encoded)) {
		return claims{}, false
	}
	payload, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil || json.Unmarshal(payload, &c) != nil || !now.Before(c.Expires) {
		return claims{}, false
	}
	return c, true
}

func (t tokens) mac(encoded string) []byte {
	mac := hmac.New(sha256.New, t.key)
	mac.Write([]byte(encoded))
	return mac.Sum(nil)
}
