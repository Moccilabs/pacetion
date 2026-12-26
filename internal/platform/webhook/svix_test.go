package webhook

import (
	"errors"
	"net/http"
	"testing"
	"time"
)

func TestSvix(t *testing.T) {
	t.Parallel()
	// The example in the documentation of Svix.
	const (
		secret = "whsec_MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw"
		id     = "msg_p5jXN8AQM9LWM0D4loKWxJek"
		known  = "v1,g0hM9SsE+OTPJTGt/tmIKtSyZlE3uFJELVlNIOLJ1OE="
		body   = `{"test": 2432232314}`
	)
	at := time.Unix(1614265330, 0)
	signed, err := SignSvix(secret, id, at, []byte(body))
	if err != nil || signed.Get("svix-signature") != known {
		t.Fatalf("signed %v, %v", signed, err)
	}
	with := func(name, value string) http.Header {
		h := signed.Clone()
		h.Set(name, value)
		return h
	}
	for name, tc := range map[string]struct {
		secret   string
		header   http.Header
		now      time.Time
		body     string
		accepted bool
	}{
		"good":                 {secret, signed, at, body, true},
		"one of two secrets":   {secret, with("svix-signature", "v1,b2xk v1a,eA== "+known), at, body, true},
		"5 minutes late":       {secret, signed, at.Add(Tolerance), body, true},
		"later":                {secret, signed, at.Add(Tolerance + time.Second), body, false},
		"earlier":              {secret, signed, at.Add(-Tolerance - time.Second), body, false},
		"another time":         {secret, with("svix-timestamp", "1614265331"), at, body, false},
		"another ID":           {secret, with("svix-id", "msg_2"), at, body, false},
		"no ID":                {secret, with("svix-id", ""), at, body, false},
		"another secret":       {"whsec_b2xk", signed, at, body, false},
		"no secret configured": {"", signed, at, body, false},
		"another body":         {secret, signed, at, body + " ", false},
		"no signature":         {secret, with("svix-signature", ""), at, body, false},
		"nothing":              {secret, http.Header{}, at, body, false},
	} {
		got, err := CheckSvix(tc.secret, tc.header, tc.now, []byte(tc.body))
		if (err == nil) != tc.accepted || err != nil && !errors.Is(err, ErrRefused) || tc.accepted && got != id {
			t.Errorf("%s: %q, %v", name, got, err)
		}
	}
}
