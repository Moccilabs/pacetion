package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestPercentile(t *testing.T) {
	t.Parallel()
	var times []time.Duration
	for n := range 100 {
		times = append(times, time.Duration(n+1))
	}
	for percent, want := range map[int]time.Duration{50: 50, 95: 95, 100: 100} {
		if got := percentile(times, percent); got != want {
			t.Errorf("percentile %d of 1 to 100 = %d", percent, got)
		}
	}
	if got := percentile(times[:3], 95); got != 3 {
		t.Errorf("percentile 95 of 1 to 3 = %d", got)
	}
	if got := percentile(nil, 95); got != 0 {
		t.Errorf("percentile of nothing = %d", got)
	}
}

// E02-REQ-36: every kind of read is measured, and a slow or failing one ends the test with an error.
func TestRun(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, slow, broken string
		want               []string // nil when it succeeds
	}{
		{name: "fast"},
		{name: "one kind is slow", slow: "/activity", want: []string{"the p95 of", "activity", "is above"}},
		{name: "one kind fails", broken: "/overview", want: []string{"/overview", "status 500", "requests failed"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				cookie, err := r.Cookie("pacetion_session")
				path := strings.TrimPrefix(r.URL.Path, "/api/v1/workspaces/load")
				switch {
				case err != nil || !strings.HasPrefix(cookie.Value, "load-test-"):
					w.WriteHeader(http.StatusUnauthorized)
				case path == "/projects":
					fmt.Fprint(w, `{"items": [{"id": "p1", "identifier": "PAX", "item_count": 7}, {"id": "p2", "identifier": "PBX", "item_count": 0}]}`)
				case strings.HasSuffix(path, "/statuses"):
					fmt.Fprint(w, `{"items": [{"id": "s1"}, {"id": "s2"}]}`)
				case strings.HasSuffix(path, "/details"):
					fmt.Fprint(w, `{"work_item": {"id": "i1"}}`)
				case path == "/events":
					<-r.Context().Done()
				case tc.broken != "" && strings.HasSuffix(path, tc.broken):
					w.WriteHeader(http.StatusInternalServerError)
				default:
					if tc.slow != "" && strings.HasSuffix(path, tc.slow) {
						time.Sleep(2500 * time.Millisecond)
					}
					fmt.Fprint(w, `{}`)
				}
			}))
			defer server.Close()
			var out strings.Builder
			// The limit is far from what the fake server needs, also on a busy machine.
			err := run(context.Background(), config{url: server.URL, people: 20, duration: time.Second, pause: 10 * time.Millisecond, limit: 2 * time.Second}, &out)
			if (err == nil) != (tc.want == nil) {
				t.Fatalf("run = %v\n%s", err, out.String())
			}
			for _, text := range tc.want {
				if !strings.Contains(err.Error(), text) {
					t.Errorf("run = %v, without %q", err, text)
				}
			}
			for _, kind := range append(kinds, total) {
				if !strings.Contains(out.String(), "\n"+kind+" ") {
					t.Errorf("no line for %s:\n%s", kind, out.String())
				}
			}
		})
	}
}

func TestNobodyArrives(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()
	if err := run(context.Background(), config{url: server.URL, people: 1, duration: time.Second}, &strings.Builder{}); err == nil {
		t.Error("run succeeds without a workspace")
	}
}
