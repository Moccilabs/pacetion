package webhook

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Names of the headers of Svix, which sends the reports of Clerk and of many others.
const (
	svixID        = "Svix-Id"
	svixTimestamp = "Svix-Timestamp"
	svixSignature = "Svix-Signature"
)

// svixKey reads a secret in the form that Svix shows: "whsec_" and base64.
func svixKey(secret string) ([]byte, error) {
	encoded, ok := strings.CutPrefix(secret, "whsec_")
	key, err := base64.StdEncoding.DecodeString(encoded)
	if !ok || err != nil || len(key) == 0 {
		return nil, fmt.Errorf("%w: there is no secret to check it with", ErrRefused)
	}
	return key, nil
}

func svixSum(key []byte, id, unix string, body []byte) string {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(id + "." + unix + "."))
	mac.Write(body)
	return "v1," + base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

// SignSvix returns the headers of a report as Svix signs it. id has no dot.
func SignSvix(secret, id string, at time.Time, body []byte) (http.Header, error) {
	key, err := svixKey(secret)
	if err != nil {
		return nil, err
	}
	unix := strconv.FormatInt(at.Unix(), 10)
	header := http.Header{}
	header.Set(svixID, id)
	header.Set(svixTimestamp, unix)
	header.Set(svixSignature, svixSum(key, id, unix, body))
	return header, nil
}

// CheckSvix checks a report from Svix and returns its ID, which stays the same when it is sent again.
// There may be several signatures, while a service changes its secret. Errors wrap ErrRefused.
func CheckSvix(secret string, header http.Header, now time.Time, body []byte) (id string, err error) {
	key, err := svixKey(secret)
	if err != nil {
		return "", err
	}
	id, unix := header.Get(svixID), header.Get(svixTimestamp)
	if id == "" || strings.Contains(id, ".") { // a dot would let the parts of the signed text move
		return "", fmt.Errorf("%w: it has no ID", ErrRefused)
	}
	want, matches := []byte(svixSum(key, id, unix, body)), false
	for _, got := range strings.Fields(header.Get(svixSignature)) {
		matches = hmac.Equal([]byte(got), want) || matches
	}
	if !matches {
		return "", fmt.Errorf("%w: the signature is missing or wrong", ErrRefused)
	}
	return id, checkTime(unix, now)
}
