// Package metrics tells whoever runs the cloud how it is doing, in the format of Prometheus: how fast
// the API answers, what waits in the job queue, and how far the backup is behind.
//
// The numbers are for alarms. They have no names, no IDs and nothing that people wrote, and how many
// time series there are depends only on the code. deploy/cloud/alarms.yaml has examples for alarms.
package metrics

import (
	"context"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// Path is where the numbers are, on the internal port only.
const Path = "/metrics"

// scrapeTimeout is how long the database and the collab service have to answer. Prometheus gives up
// after 10 seconds.
const scrapeTimeout = 5 * time.Second

// other is the route of requests that belong to no operation: the web app, and addresses that do not
// exist.
const other = "other"

// Metrics counts requests, and reads everything else when somebody asks for the numbers.
type Metrics struct {
	registry  *prometheus.Registry
	durations *prometheus.HistogramVec
	requests  *prometheus.CounterVec
	log       *slog.Logger
}

// New returns the metrics of this process. collab tells whether the collab service works. It is nil in
// an installation without that service.
func New(pool *pgxpool.Pool, collab func(context.Context) bool, log *slog.Logger) *Metrics {
	m := &Metrics{
		registry: prometheus.NewRegistry(),
		// Few buckets, because every operation has its own: around the goal of 200 ms and the limit of
		// 500 ms (OKR-5).
		durations: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name: "pacetion_http_request_duration_seconds", Help: "How long the server took to answer, by operation. Without downloads and connections that stay open.",
			Buckets: []float64{.025, .05, .1, .2, .5, 1, 2.5, 10},
		}, []string{"method", "route"}),
		requests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "pacetion_http_requests_total", Help: "Answers by the class of their status.",
		}, []string{"status"}),
		log: log,
	}
	// They exist from the start, so that an alarm sees the first error as an increase.
	for class := 2; class <= 5; class++ {
		m.requests.WithLabelValues(statusClass(100 * class))
	}
	m.registry.MustRegister(m.durations, m.requests, collectors.NewGoCollector(), collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
		&state{pool: pool, collab: collab, log: log, now: time.Now})
	return m
}

// Observe counts a request. It is an httpapi.Observer.
func (m *Metrics) Observe(method, route string, status int, took time.Duration) {
	if route == "" {
		method, route = other, other
	}
	m.durations.WithLabelValues(method, route).Observe(took.Seconds())
	m.requests.WithLabelValues(statusClass(status)).Inc()
}

func statusClass(status int) string { return strconv.Itoa(status/100) + "xx" }

// Handler answers with all numbers.
func (m *Metrics) Handler() http.Handler {
	return promhttp.HandlerFor(m.registry, promhttp.HandlerOpts{
		ErrorLog: slog.NewLogLogger(m.log.Handler(), slog.LevelWarn), ErrorHandling: promhttp.ContinueOnError,
		// Whoever asks more often than the database answers has to wait for the next time.
		MaxRequestsInFlight: 2,
	})
}
