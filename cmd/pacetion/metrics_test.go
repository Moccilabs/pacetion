package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/Moccilabs/pacetion/internal/platform/config"
	"github.com/Moccilabs/pacetion/internal/platform/metrics"
)

func withMetrics(cfg *config.App) { cfg.Metrics = true }

// numbers returns what the internal port says to Prometheus.
func (i *instance) numbers(t *testing.T) string {
	t.Helper()
	w := httptest.NewRecorder()
	i.app.internalHandler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, metrics.Path, nil))
	if w.Code != http.StatusOK {
		t.Fatalf("the metrics answer %d", w.Code)
	}
	return w.Body.String()
}

// E17-REQ-13: the metrics are on the internal port and nowhere else. They have no names, no IDs and
// nothing that people wrote or that a stranger sent.
func TestMetricsOfRequests(t *testing.T) {
	t.Parallel()
	tm := startTeam(t, withMetrics)
	tm.rafi.createProject("WEB")
	item := tm.rafi.createItem("WEB", "Very secret plan")
	tm.rafi.get(itemPath(item)).want(t, http.StatusOK, "")
	tm.rafi.get(acme+"/projects/NOPE").want(t, http.StatusNotFound, "not_found")
	tm.rafi.get("/healthz")

	// How fast a download is says more about the connection of the visitor.
	file := tm.rafi.attach(item, "plan.txt", "content").want(t, http.StatusCreated, "").body
	tm.rafi.get(acme+"/attachments/"+file["id"].(string)+"/file").want(t, http.StatusOK, "")
	tm.rafi.get(acme+"/attachments/"+tm.id(t, "rafi@company.com")+"/file").want(t, http.StatusNotFound, "not_found")

	text := tm.numbers(t)
	if count := regexp.MustCompile(`duration_seconds_count\{method="GET",route="[^"]*/attachments/\{[a-z]+\}/file"\} (.*)`).FindStringSubmatch(text); len(count) != 2 || count[1] != "1" {
		t.Errorf("of a download and a 404, %q are counted", count)
	}
	const read = `pacetion_http_request_duration_seconds_count{method="GET",route="/api/v1/workspaces/{slug}/work-items/{item}"} `
	if !regexp.MustCompile(regexp.QuoteMeta(read) + `[1-9]`).MatchString(text) {
		t.Errorf("there is no line %s in\n%s", read, text)
	}
	if !regexp.MustCompile(`pacetion_http_requests_total\{status="4xx"\} [1-9]`).MatchString(text) {
		t.Error("the 404 is not counted")
	}

	series := func() int { return len(regexp.MustCompile(`(?m)^pacetion_`).FindAllString(tm.numbers(t), -1)) }
	stranger := tm.client(t)
	stranger.do("INVENTED", "/api/v1/instance", nil)
	stranger.do("INVENTED", "/invented-0", nil)
	before := series()
	for n := range 50 {
		stranger.get(fmt.Sprintf("/invented-%d", n))
		stranger.get(fmt.Sprintf("/api/v1/invented-%d", n))
		stranger.do(fmt.Sprintf("INVENTED%d", n), "/api/v1/instance", nil)
		stranger.do(fmt.Sprintf("INVENTED%d", n), fmt.Sprintf("/api/v1/invented-%d", n), nil)
	}
	tm.rafi.createItem("WEB", "Another plan")
	if after := series(); after != before {
		t.Errorf("strangers can add time series: %d before and %d after", before, after)
	}

	text = strings.ToLower(tm.numbers(t))
	for _, private := range []string{"invented", "acme", "rafi", "maya", "secret plan", "web-1", "nope", "company.com", "healthz", item["id"].(string), tm.id(t, "rafi@company.com")} {
		if strings.Contains(text, strings.ToLower(private)) {
			t.Errorf("the metrics contain %q", private)
		}
	}
	if regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-`).MatchString(text) {
		t.Error("the metrics contain an ID")
	}

	for _, c := range []*client{stranger, tm.rafi} {
		for _, path := range []string{"/metrics", "/api/v1/metrics", "/internal/v1/metrics", "//metrics"} {
			if r := c.get(path); strings.Contains(r.raw, "pacetion_") {
				t.Errorf("%s answers with the metrics on the public port", path)
			}
		}
	}
}

// The largest number of time series depends only on the operations that there are.
func TestTheNumberOfTimeSeriesIsBounded(t *testing.T) {
	t.Parallel()
	i := start(t, withMetrics)
	r := i.client(t).get("/api/v1/openapi.json").want(t, http.StatusOK, "")
	operations := 1 // everything that is none
	for _, path := range r.body["paths"].(map[string]any) {
		operations += len(path.(map[string]any))
	}
	// 8 limits, one without a limit, the sum and the count. The rest is about 60.
	if most := operations*11 + 60; operations < 100 || most > 3000 {
		t.Errorf("%d operations can make %d time series", operations, most)
	}
}

func TestMetricsAreOffByDefault(t *testing.T) {
	t.Parallel()
	i := start(t)
	if i.app.metrics != nil || i.app.internalHandler() != nil {
		t.Error("an installation without the variable opens the internal port")
	}
}

// The internal port serves both, and the collab service still needs its secret there.
func TestMetricsNextToTheCollabService(t *testing.T) {
	t.Parallel()
	tm, service := startPages(t, withMetrics)
	if text := tm.numbers(t); !strings.Contains(text, "\npacetion_collab_up 1\n") {
		t.Error("the collab service looks down")
	}
	w := httptest.NewRecorder()
	tm.app.internalHandler().ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/internal/v1/access", strings.NewReader("{}")))
	if w.Code != http.StatusUnauthorized {
		t.Errorf("a call without the secret gets %d", w.Code)
	}
	service.kill()
	if text := tm.numbers(t); !strings.Contains(text, "\npacetion_collab_up 0\n") {
		t.Error("the collab service looks as if it works")
	}
}
