package webhook

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Tolerance is how far the time of a report may be from the clock of this server.
const Tolerance = 5 * time.Minute

// Sign returns a signature in the form that many services use: "t=<unix time>,v1=<hex>", where
// the second part is the HMAC-SHA256 of "<unix time>.<body>".
func Sign(secret string, at time.Time, body []byte) string {
	unix := strconv.FormatInt(at.Unix(), 10)
	return "t=" + unix + ",v1=" + hex.EncodeToString(sum(secret, unix, body))
}

func sum(secret, unix string, body []byte) []byte {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(unix + "."))
	mac.Write(body)
	return mac.Sum(nil)
}

// CheckSignature checks a signature from Sign. The time is part of what is signed, so nobody can
// send an old report again as a new one. There may be several signatures, while a service
// changes its secret. Errors wrap ErrRefused.
func CheckSignature(secret, signature string, now time.Time, body []byte) error {
	if secret == "" {
		return fmt.Errorf("%w: there is no secret to check it with", ErrRefused)
	}
	var unix string
	var sums [][]byte
	for part := range strings.SplitSeq(signature, ",") {
		name, value, _ := strings.Cut(strings.TrimSpace(part), "=")
		switch name {
		case "t":
			unix = value
		case "v1":
			if decoded, err := hex.DecodeString(value); err == nil {
				sums = append(sums, decoded)
			}
		}
	}
	if unix == "" || len(sums) == 0 {
		return fmt.Errorf("%w: it has no signature", ErrRefused)
	}
	want, matches := sum(secret, unix, body), false
	for _, got := range sums {
		matches = hmac.Equal(got, want) || matches
	}
	if !matches {
		return fmt.Errorf("%w: the signature is wrong", ErrRefused)
	}
	return checkTime(unix, now)
}

// checkTime checks when a report was signed, in seconds since 1970.
func checkTime(unix string, now time.Time) error {
	seconds, err := strconv.ParseInt(unix, 10, 64)
	if err != nil {
		return fmt.Errorf("%w: it does not say when it was signed", ErrRefused)
	}
	// Compared as times, so that no number of seconds can overflow.
	if at := time.Unix(seconds, 0); at.Before(now.Add(-Tolerance)) || at.After(now.Add(Tolerance)) {
		return fmt.Errorf("%w: it was signed at %s, more than %s from the time of this server", ErrRefused, at.UTC().Format(time.RFC3339), Tolerance)
	}
	return nil
}

// SignBody returns a signature in the other form that services use, such as GitHub: "sha256=<hex>",
// the HMAC-SHA256 of the body alone.
func SignBody(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

// CheckBodySignature checks a signature from SignBody. It says nothing about when the report was
// sent, so an old one can come again: its receiver has to find out what is newer. Errors wrap
// ErrRefused.
func CheckBodySignature(secret, signature string, body []byte) error {
	if secret == "" {
		return fmt.Errorf("%w: there is no secret to check it with", ErrRefused)
	}
	if signature == "" {
		return fmt.Errorf("%w: it has no signature", ErrRefused)
	}
	if !hmac.Equal([]byte(signature), []byte(SignBody(secret, body))) {
		return fmt.Errorf("%w: the signature is wrong", ErrRefused)
	}
	return nil
}
