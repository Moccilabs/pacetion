package identity

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"runtime"
	"strings"

	"golang.org/x/crypto/argon2"
)

// Argon2id settings from the OWASP password storage guide. Each hash stores its
// own settings, so raising these keeps existing passwords working.
const (
	argonMemoryKiB = 19 * 1024
	argonTime      = 2
	argonThreads   = 1
	argonKeyLength = 32
	saltLength     = 16
)

// hasher limits how many hashes run at once: each one takes 19 MiB, and sign-in
// is open to everyone.
type hasher struct {
	slots chan struct{}
	// dummy is checked when an email is unknown, so that the answer takes as long
	// as for a wrong password.
	dummy string
}

func newHasher() (*hasher, error) {
	h := &hasher{slots: make(chan struct{}, 2*runtime.NumCPU())}
	dummy, err := h.hash(context.Background(), rand.Text())
	if err != nil {
		return nil, err
	}
	h.dummy = dummy
	return h, nil
}

func (h *hasher) acquire(ctx context.Context) (release func(), err error) {
	select {
	case h.slots <- struct{}{}:
		return func() { <-h.slots }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (h *hasher) hash(ctx context.Context, password string) (string, error) {
	release, err := h.acquire(ctx)
	if err != nil {
		return "", err
	}
	defer release()
	salt := make([]byte, saltLength)
	rand.Read(salt) // never fails: crypto/rand aborts the program instead
	key := argon2.IDKey([]byte(password), salt, argonTime, argonMemoryKiB, argonThreads, argonKeyLength)
	b64 := base64.RawStdEncoding
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, argonMemoryKiB, argonTime, argonThreads,
		b64.EncodeToString(salt), b64.EncodeToString(key)), nil
}

func (h *hasher) verify(ctx context.Context, password, encoded string) (bool, error) {
	var version int
	var memory, time uint32
	var threads uint8
	var saltAndKey string
	if _, err := fmt.Sscanf(encoded, "$argon2id$v=%d$m=%d,t=%d,p=%d$%s", &version, &memory, &time, &threads, &saltAndKey); err != nil {
		return false, fmt.Errorf("stored password hash is malformed: %w", err)
	}
	salt, key, err := decodeSaltAndKey(saltAndKey)
	if err != nil || version != argon2.Version {
		return false, errors.New("stored password hash is malformed")
	}
	release, err := h.acquire(ctx)
	if err != nil {
		return false, err
	}
	defer release()
	got := argon2.IDKey([]byte(password), salt, time, memory, threads, uint32(len(key)))
	return subtle.ConstantTimeCompare(got, key) == 1, nil
}

func decodeSaltAndKey(s string) (salt, key []byte, err error) {
	saltText, keyText, found := strings.Cut(s, "$")
	if !found {
		return nil, nil, errors.New("no key")
	}
	if salt, err = base64.RawStdEncoding.DecodeString(saltText); err != nil {
		return nil, nil, err
	}
	key, err = base64.RawStdEncoding.DecodeString(keyText)
	return salt, key, err
}
