// Package secret encrypts what other services give a workspace, such as a private key, before it
// goes into the database. The key is not in there: it comes from PACETION_SECRET_KEY, so a copy of
// the database reveals nothing.
package secret

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"

	"github.com/google/uuid"
)

const (
	keyLength = 32 // AES-256
	// current is the number of the key that new values are encrypted with. It is the first byte of
	// every stored value, so that a later key can stand next to this one.
	current byte = 1
)

// ErrUnreadable means that a stored value cannot be decrypted: it was encrypted with another
// PACETION_SECRET_KEY, or for something else.
var ErrUnreadable = errors.New("secret: the stored value cannot be read with this key")

// Box encrypts and decrypts.
type Box struct {
	keys map[byte]cipher.AEAD
}

// NewBox derives its own key from the installation's secret.
func NewBox(installationSecret string) (*Box, error) {
	key, err := hkdf.Key(sha256.New, []byte(installationSecret), nil, "pacetion stored secrets v1", keyLength)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Box{keys: map[byte]cipher.AEAD{current: aead}}, nil
}

// Seal encrypts a value for one field of one workspace. Nobody can move the result to another
// workspace or field: Open refuses it there.
func (b *Box) Seal(workspaceID uuid.UUID, field, value string) ([]byte, error) {
	aead := b.keys[current]
	sealed := make([]byte, 1+aead.NonceSize(), 1+aead.NonceSize()+len(value)+aead.Overhead())
	sealed[0] = current
	if _, err := rand.Read(sealed[1:]); err != nil {
		return nil, fmt.Errorf("choose a nonce: %w", err)
	}
	return aead.Seal(sealed, sealed[1:], []byte(value), belongsTo(workspaceID, field)), nil
}

// Open returns the value that Seal got for the same workspace and field. The error is ErrUnreadable
// for everything else.
func (b *Box) Open(workspaceID uuid.UUID, field string, sealed []byte) (string, error) {
	if len(sealed) == 0 {
		return "", ErrUnreadable
	}
	aead, ok := b.keys[sealed[0]]
	if !ok || len(sealed) < 1+aead.NonceSize() {
		return "", ErrUnreadable
	}
	nonce, content := sealed[1:1+aead.NonceSize()], sealed[1+aead.NonceSize():]
	value, err := aead.Open(nil, nonce, content, belongsTo(workspaceID, field))
	if err != nil {
		return "", ErrUnreadable
	}
	return string(value), nil
}

// belongsTo has a fixed length up to the field, so no two pairs give the same bytes.
func belongsTo(workspaceID uuid.UUID, field string) []byte {
	return append(workspaceID[:], field...)
}
