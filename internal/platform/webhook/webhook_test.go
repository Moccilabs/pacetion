package webhook

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/platform/dbtest"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/platform/tenancy"
)

func TestMain(m *testing.M) { dbtest.Main(m) }

func TestSignature(t *testing.T) {
	t.Parallel()
	now := time.Unix(1_800_000_000, 0)
	body := []byte(`{"a":1}`)
	// From `printf '1800000000.{"a":1}' | openssl dgst -sha256 -hmac secret`.
	const known = "t=1800000000,v1=440dfbb83aabca24d9e5027629cfd81cb45254690f8d410bb28f1cc17c990dbc"
	good := Sign("secret", now, body)
	if good != known {
		t.Errorf("signed %s", good)
	}
	sum := strings.TrimPrefix(good, "t=1800000000,")
	for name, tc := range map[string]struct {
		secret, signature string
		now               time.Time
		body              string
		accepted          bool
	}{
		"good":                 {"secret", good, now, `{"a":1}`, true},
		"with spaces":          {"secret", strings.Replace(good, ",", ", ", 1), now, `{"a":1}`, true},
		"one of two secrets":   {"secret", strings.Replace(Sign("old", now, body), "v1", "v0=x,v1", 1) + "," + sum, now, `{"a":1}`, true},
		"5 minutes late":       {"secret", good, now.Add(Tolerance), `{"a":1}`, true},
		"5 minutes early":      {"secret", good, now.Add(-Tolerance), `{"a":1}`, true},
		"later":                {"secret", good, now.Add(Tolerance + time.Second), `{"a":1}`, false},
		"earlier":              {"secret", good, now.Add(-Tolerance - time.Second), `{"a":1}`, false},
		"another secret":       {"guess", good, now, `{"a":1}`, false},
		"no secret configured": {"", Sign("", now, body), now, `{"a":1}`, false},
		"another body":         {"secret", good, now, `{"a":2}`, false},
		"moved dot":            {"secret", "t=1800000000.," + sum, now, `{"a":1}`, false},
		"no time":              {"secret", sum, now, `{"a":1}`, false},
		"no signature":         {"secret", "t=1800000000", now, `{"a":1}`, false},
		"huge time":            {"secret", Sign("secret", time.Unix(1<<62, 0), body), now, `{"a":1}`, false},
		"empty":                {"secret", "", now, `{"a":1}`, false},
	} {
		err := CheckSignature(tc.secret, tc.signature, tc.now, []byte(tc.body))
		if (err == nil) != tc.accepted || err != nil && !errors.Is(err, ErrRefused) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestBodySignature(t *testing.T) {
	t.Parallel()
	body := []byte("Hello, World!")
	// The example in the documentation of GitHub.
	const secret, known = "It's a Secret to Everybody", "sha256=757107ea0eb2509fc211221cce984b8a37570b6d7586c22c46f4379c8b043e17"
	if got := SignBody(secret, body); got != known {
		t.Errorf("signed %s", got)
	}
	for name, tc := range map[string]struct {
		secret, signature, body string
		accepted                bool
	}{
		"good":                 {secret, known, "Hello, World!", true},
		"another secret":       {"guess", known, "Hello, World!", false},
		"another body":         {secret, known, "Hello, World", false},
		"no secret configured": {"", SignBody("", body), "Hello, World!", false},
		"no signature":         {secret, "", "Hello, World!", false},
		"another kind":         {secret, "sha1=" + known[7:], "Hello, World!", false},
		"only a part":          {secret, known[:20], "Hello, World!", false},
	} {
		err := CheckBodySignature(tc.secret, tc.signature, []byte(tc.body))
		if (err == nil) != tc.accepted || err != nil && !errors.Is(err, ErrRefused) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestRegister(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	db := tenancy.New(dbtest.Pool(t, d.AppURL()))
	var mu sync.Mutex
	var stored []string
	fail := true
	router := chi.NewRouter()
	api := httpapi.NewAPI(router, func(api huma.API) {
		for _, source := range []string{"a", "b"} {
			Register(api, db, huma.Operation{OperationID: "receive-" + source, Path: "/" + source}, Receiver[string]{
				Source: source,
				Open: func(_ context.Context, r Request) (string, string, error) {
					switch r.Header.Get("X-Signature") {
					case "good":
						return r.Header.Get("X-Id"), string(r.Body), nil
					case "unchecked":
						return "", "", fmt.Errorf("%w: the database is away", ErrUnchecked)
					case "early":
						return r.Header.Get("X-Id"), string(r.Body), ErrIgnored
					case "strange":
						return "", "", errors.New("what is this?")
					}
					return "", "", ErrRefused
				},
				Store: func(_ context.Context, _ pgx.Tx, report string) error {
					mu.Lock()
					defer mu.Unlock()
					if report == "fails once" && fail {
						fail = false
						return errors.New("the database is full")
					}
					stored = append(stored, source+" "+report)
					return nil
				},
			})
		}
	})
	if len(api.OpenAPI().Paths) != 0 {
		t.Error("the API description has the addresses")
	}
	send := func(path, signature, id, body string) int {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1"+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Signature", signature)
		req.Header.Set("X-Id", id)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w.Code
	}
	for _, tc := range []struct {
		path, signature, id, body string
		status                    int
	}{
		{"/a", "bad", "1", "x", http.StatusUnauthorized},
		{"/a", "unchecked", "1", "x", http.StatusInternalServerError},
		{"/a", "strange", "1", "x", http.StatusUnprocessableEntity},
		{"/a", "early", "1", "x", http.StatusNoContent}, // the ID can still be used
		{"/a", "good", "", "x", http.StatusUnprocessableEntity},
		{"/a", "good", strings.Repeat("1", maxID+1), "x", http.StatusUnprocessableEntity},
		{"/a", "good", "1", strings.Repeat("x", maxBody+1), http.StatusRequestEntityTooLarge},
		{"/a", "good", "1", "{ exactly\n this }", http.StatusNoContent},
		{"/a", "good", "1", "again", http.StatusNoContent},
		{"/b", "good", "1", "another service", http.StatusNoContent},
		// What could not be stored may be sent again.
		{"/a", "good", "2", "fails once", http.StatusInternalServerError},
		{"/a", "good", "2", "fails once", http.StatusNoContent},
	} {
		if got := send(tc.path, tc.signature, tc.id, tc.body); got != tc.status {
			t.Errorf("%s %s %.10s: %d, want %d", tc.path, tc.signature, tc.id, got, tc.status)
		}
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() { send("/a", "good", "3", "at once") })
	}
	wg.Wait()
	if got := strings.Join(stored, "|"); got != "a { exactly\n this }|b another service|a fails once|a at once" {
		t.Errorf("stored %q", got)
	}
}
