package clerk

import (
	"context"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"

	"github.com/Moccilabs/pacetion/internal/platform/outbound"
)

const (
	// leeway is how far the clocks of Clerk and of this server may be apart.
	leeway = 5 * time.Second
	// maxID is the longest ID that fits in the tables.
	maxID = 256
)

// invalidError is about a token that proves nothing. Any other error means that this server could not
// find out.
type invalidError struct{ reason string }

func (e invalidError) Error() string { return e.reason }

func invalid(err error) (string, bool) {
	var e invalidError
	ok := errors.As(err, &e)
	return e.reason, ok
}

// claims is what a session token of Clerk says besides the registered names.
type claims struct {
	jwt.Claims
	AuthorizedParty string `json:"azp"`
	SessionID       string `json:"sid"`
	Status          string `json:"sts"`
}

// verified is who signed in, and with which session at Clerk.
type verified struct{ subject, session string }

// verify checks a session token of Clerk: one that Clerk has signed a moment ago, for this website.
func (s *Service) verify(ctx context.Context, raw string) (verified, error) {
	// Only this algorithm: the header of a token must not choose how it is checked.
	token, err := jwt.ParseSigned(raw, []jose.SignatureAlgorithm{jose.RS256})
	if err != nil {
		return verified{}, invalidError{"it is no token that is signed with RS256"}
	}
	if len(token.Headers) != 1 {
		return verified{}, invalidError{"it does not have one signature"}
	}
	key, err := s.keys.find(ctx, token.Headers[0].KeyID)
	if err != nil {
		return verified{}, err
	}
	var c claims
	if err := token.Claims(key, &c); err != nil {
		return verified{}, invalidError{"the signature is wrong"}
	}
	if c.Expiry == nil {
		return verified{}, invalidError{"it never expires"}
	}
	if err := c.ValidateWithLeeway(jwt.Expected{Issuer: s.Config.Issuer, Time: time.Now()}, leeway); err != nil {
		return verified{}, invalidError{err.Error()}
	}
	switch {
	case c.AuthorizedParty != s.BaseURL.String():
		return verified{}, invalidError{fmt.Sprintf("it is for the website %q, not for %s", c.AuthorizedParty, s.BaseURL)}
	case c.Status != "" && c.Status != "active":
		return verified{}, invalidError{"the person has not finished signing in"}
	case c.Subject == "" || len(c.Subject) > maxID || c.SessionID == "" || len(c.SessionID) > maxID:
		return verified{}, invalidError{"it names no person or no session"}
	}
	return verified{c.Subject, c.SessionID}, nil
}

const (
	// keysFresh is how long keys are used before Clerk is asked again. One that was withdrawn stops
	// working by then.
	keysFresh = time.Hour
	// keysUsable is how long they are used when Clerk does not answer.
	keysUsable = 24 * time.Hour
	// keysPause is how long nobody asks again because of an unknown key: whoever makes up names of keys
	// must not make this server send requests. keysRetry is the same for keys that are needed for sure,
	// after a request that failed.
	keysPause = time.Minute
	keysRetry = 5 * time.Second
	maxKeys   = 1 << 20 // bytes

	minKeyBits = 2048
)

// keys has the public keys of the application at Clerk.
type keys struct {
	address string
	web     *outbound.Client
	now     func() time.Time

	fetching sync.Mutex // held during a request, so that there is one at a time

	mu      sync.Mutex
	known   map[string]*rsa.PublicKey
	fetched time.Time // when known was fetched
	tried   time.Time
	failure error // of the last try
}

func newKeys(address string, web *outbound.Client, now func() time.Time) *keys {
	return &keys{address: address, web: web, now: now}
}

// look returns what is known without a request. done is false when a request is needed.
func (k *keys) look(id string) (key *rsa.PublicKey, done bool, err error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	now := k.now()
	key, age, paused := k.known[id], now.Sub(k.fetched), now.Sub(k.tried)
	if key != nil && age < keysFresh {
		return key, true, nil
	}
	pause := keysPause
	if key != nil || len(k.known) == 0 {
		pause = keysRetry
	}
	if k.failure != nil && paused < pause {
		if key != nil && age < keysUsable {
			return key, true, nil
		}
		return nil, true, k.failure
	}
	if key == nil && k.failure == nil && paused < keysPause {
		return nil, true, invalidError{"the key that signed it is unknown"}
	}
	return nil, false, nil
}

// find returns the key with the ID. An invalidError means that Clerk has no such key.
func (k *keys) find(ctx context.Context, id string) (*rsa.PublicKey, error) {
	if key, done, err := k.look(id); done {
		return key, err
	}
	k.fetching.Lock()
	defer k.fetching.Unlock()
	if key, done, err := k.look(id); done { // somebody else has asked in the meantime
		return key, err
	}
	// Not for this request alone: whoever closes the page must not break it for the others.
	k.fetch(context.WithoutCancel(ctx))
	key, _, err := k.look(id)
	if key == nil && err == nil {
		err = errors.New("the keys of Clerk are too old")
	}
	return key, err
}

func (k *keys) fetch(ctx context.Context) {
	known, err := fetchKeys(ctx, k.web, outbound.Request{Method: http.MethodGet, Address: k.address, MaxBytes: maxKeys})
	k.mu.Lock()
	defer k.mu.Unlock()
	k.tried, k.failure = k.now(), err
	if err == nil {
		k.known, k.fetched = known, k.tried
	}
}

// fetchKeys reads a list of keys. What is no key for RS256 is left out.
func fetchKeys(ctx context.Context, web *outbound.Client, r outbound.Request) (map[string]*rsa.PublicKey, error) {
	response, err := web.Do(ctx, r)
	if err != nil {
		return nil, fmt.Errorf("fetch the keys of Clerk: %w", err)
	}
	if response.Status != http.StatusOK {
		return nil, fmt.Errorf("fetch the keys of Clerk: status %d", response.Status)
	}
	var list struct {
		Keys []json.RawMessage `json:"keys"`
	}
	if err := json.Unmarshal(response.Body, &list); err != nil {
		return nil, errors.New("fetch the keys of Clerk: the answer is not JSON")
	}
	found := map[string]*rsa.PublicKey{}
	for _, raw := range list.Keys {
		var key jose.JSONWebKey
		if key.UnmarshalJSON(raw) != nil || key.KeyID == "" || key.Use != "" && key.Use != "sig" || key.Algorithm != "" && key.Algorithm != string(jose.RS256) {
			continue
		}
		if public, ok := key.Key.(*rsa.PublicKey); ok && public.N.BitLen() >= minKeyBits {
			found[key.KeyID] = public
		}
	}
	if len(found) == 0 {
		return nil, errors.New("fetch the keys of Clerk: there is none for RS256")
	}
	return found, nil
}
