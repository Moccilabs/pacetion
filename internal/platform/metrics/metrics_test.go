package metrics_test

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus/testutil/promlint"

	"github.com/Moccilabs/pacetion/internal/platform/db"
	"github.com/Moccilabs/pacetion/internal/platform/dbtest"
	"github.com/Moccilabs/pacetion/internal/platform/metrics"
)

func TestMain(m *testing.M) { dbtest.Main(m) }

func scrape(t *testing.T, m *metrics.Metrics) string {
	t.Helper()
	server := httptest.NewServer(m.Handler())
	defer server.Close()
	r, err := http.Get(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	body, err := io.ReadAll(r.Body)
	if err != nil || r.StatusCode != http.StatusOK || !strings.HasPrefix(r.Header.Get("Content-Type"), "text/plain") {
		t.Fatalf("%d %s, %v", r.StatusCode, r.Header.Get("Content-Type"), err)
	}
	return string(body)
}

// value returns one number, and fails when there is none.
func value(t *testing.T, text, series string) float64 {
	t.Helper()
	found := regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(series) + ` (\S+)$`).FindStringSubmatch(text)
	if found == nil {
		t.Fatalf("there is no %s in\n%s", series, text)
	}
	v, err := strconv.ParseFloat(found[1], 64)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func start(t *testing.T, collab func(context.Context) bool) (*metrics.Metrics, *pgxpool.Pool, *pgxpool.Pool) {
	t.Helper()
	d := dbtest.New(t)
	app, err := db.Open(t.Context(), d.AppURL()) // the same rights as `serve`
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Close)
	return metrics.New(app, collab, slog.New(slog.DiscardHandler)), app, dbtest.Pool(t, d.OwnerURL())
}

func exec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

// E17-REQ-13
func TestJobsAndBackups(t *testing.T) {
	t.Parallel()
	works := true
	m, app, owner := start(t, func(context.Context) bool { return works })
	text := scrape(t, m)
	for _, series := range []string{
		`pacetion_jobs{state="waiting"}`, `pacetion_jobs{state="failed"}`, "pacetion_jobs_oldest_waiting_seconds",
		`pacetion_backup_last_success_timestamp_seconds{part="database"}`, `pacetion_backup_last_success_timestamp_seconds{part="files"}`,
		`pacetion_http_requests_total{status="5xx"}`,
	} {
		if v := value(t, text, series); v != 0 {
			t.Errorf("%s is %v at the start", series, v)
		}
	}
	if value(t, text, "pacetion_database_up") != 1 || value(t, text, "pacetion_collab_up") != 1 {
		t.Error("the database or the collab service looks down")
	}

	job := func(state string, scheduled time.Duration, finished bool) {
		t.Helper()
		exec(t, owner, `INSERT INTO river_job (kind, args, max_attempts, state, scheduled_at, finalized_at)
			VALUES ('test', '{"secret": "nobody sees this"}', 3, $1, now() + $2::interval, CASE WHEN $3 THEN now() END)`, state, scheduled, finished)
	}
	job("available", -90*time.Second, false)
	job("available", 0, false)
	job("scheduled", -time.Hour, false) // no worker runs that would start it
	job("scheduled", time.Hour, false)
	job("retryable", time.Hour, false)
	job("running", 0, false)
	job("discarded", 0, true)
	job("completed", 0, true)
	job("cancelled", 0, true)
	exec(t, owner, "INSERT INTO backup_status (part, succeeded_at) VALUES ('database', '2026-12-26 03:00:00Z')")
	works = false
	text = scrape(t, m)
	for series, want := range map[string]float64{
		`pacetion_jobs{state="waiting"}`: 3, `pacetion_jobs{state="scheduled"}`: 1, `pacetion_jobs{state="retrying"}`: 1,
		`pacetion_jobs{state="running"}`: 1, `pacetion_jobs{state="failed"}`: 1, "pacetion_collab_up": 0,
		`pacetion_backup_last_success_timestamp_seconds{part="database"}`: 1798254000,
	} {
		if got := value(t, text, series); got != want {
			t.Errorf("%s is %v, want %v", series, got, want)
		}
	}
	if got := value(t, text, "pacetion_jobs_oldest_waiting_seconds"); got < 3600 || got > 3700 {
		t.Errorf("the oldest job waits for %v s, want an hour", got)
	}
	if strings.Contains(text, "nobody") {
		t.Error("the metrics show the arguments of a job")
	}
	problems, err := promlint.New(strings.NewReader(text)).Lint()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range problems {
		if strings.HasPrefix(p.Metric, "pacetion_") {
			t.Errorf("%s: %s", p.Metric, p.Text)
		}
	}

	// Without the database, the numbers of the process are still there.
	app.Close()
	m.Observe(http.MethodGet, "/api/v1/instance", http.StatusInternalServerError, 300*time.Millisecond)
	text = scrape(t, m)
	if value(t, text, "pacetion_database_up") != 0 || strings.Contains(text, "pacetion_jobs{") {
		t.Error("the metrics do not say that the database is down")
	}
	if value(t, text, `pacetion_http_request_duration_seconds_bucket{method="GET",route="/api/v1/instance",le="0.2"}`) != 0 ||
		value(t, text, `pacetion_http_request_duration_seconds_bucket{method="GET",route="/api/v1/instance",le="0.5"}`) != 1 ||
		value(t, text, `pacetion_http_requests_total{status="5xx"}`) != 1 {
		t.Error("the request is not counted")
	}
}

// E17-REQ-13: when the archive stops, the lag grows, and it is gone when the archive is back. This
// changes the whole server, so it only runs on one that archives: `make e2e-recovery` starts it.
func TestArchiveStops(t *testing.T) {
	m, _, owner := start(t, nil)
	var on bool
	if err := owner.QueryRow(t.Context(), "SELECT current_setting('archive_mode') <> 'off'").Scan(&on); err != nil {
		t.Fatal(err)
	}
	if !on {
		if text := scrape(t, m); value(t, text, "pacetion_wal_archive_enabled") != 0 || strings.Contains(text, "pacetion_wal_archive_lag") {
			t.Error("the metrics do not say that there is no archive")
		}
		t.Skip("this PostgreSQL has no archive: `make e2e-recovery` runs the rest of this test")
	}
	archive := func(command string) {
		t.Helper()
		exec(t, owner, "ALTER SYSTEM SET archive_command = '"+command+"'")
		exec(t, owner, "SELECT pg_reload_conf()")
	}
	write := func() {
		t.Helper()
		exec(t, owner, "CREATE TABLE IF NOT EXISTS some_work (n int)")
		exec(t, owner, "INSERT INTO some_work VALUES (1)")
	}
	lag := func() float64 { t.Helper(); return value(t, scrape(t, m), "pacetion_wal_archive_lag_seconds") }
	until := func(what string, done func() bool) {
		t.Helper()
		for deadline := time.Now().Add(90 * time.Second); !done(); time.Sleep(200 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal(what)
			}
		}
	}
	var before string
	if err := owner.QueryRow(t.Context(), "SELECT current_setting('archive_command')").Scan(&before); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = owner.Exec(context.Background(), "ALTER SYSTEM SET archive_command = '"+before+"'")
		_, _ = owner.Exec(context.Background(), "SELECT pg_reload_conf()")
	})
	archive("true")
	write()
	exec(t, owner, "SELECT pg_switch_wal()")
	until("the lag never goes down", func() bool { return lag() < 2 })

	archive("false")
	write()
	exec(t, owner, "SELECT pg_switch_wal()")
	stopped := time.Now()
	time.Sleep(3 * time.Second)
	first := lag()
	time.Sleep(3 * time.Second)
	second := lag()
	if passed := time.Since(stopped).Seconds(); first < 2 || second < first+2 || second > passed+3 {
		t.Errorf("the lag is %.1f s and then %.1f s, %.1f s after the archive stopped", first, second, passed)
	}
	text := scrape(t, m)
	if value(t, text, "pacetion_wal_archive_waiting_bytes") <= 0 {
		t.Error("no bytes wait")
	}
	until("no failure is counted", func() bool { return value(t, scrape(t, m), "pacetion_wal_archive_failures_total") > 0 })

	archive("true")
	until("the lag stays although the archive is back", func() bool { return lag() < 2 })
}

// E17-REQ-13: counting must not slow requests down. `go test -bench . ./internal/platform/metrics`
func BenchmarkObserve(b *testing.B) {
	m := metrics.New(nil, nil, slog.New(slog.DiscardHandler))
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			m.Observe(http.MethodGet, "/api/v1/workspaces/{slug}/projects/{project}/work-items", http.StatusOK, 30*time.Millisecond)
		}
	})
}
