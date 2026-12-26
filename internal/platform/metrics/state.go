package metrics

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
)

func describe(name, help string, labels ...string) *prometheus.Desc {
	return prometheus.NewDesc("pacetion_"+name, help, labels, nil)
}

var (
	databaseUp = describe("database_up", "Whether the database answers. Without it, the numbers that come from there are missing.")
	collabUp   = describe("collab_up", "Whether the service answers that joins what people type into a page.")

	jobs         = describe("jobs", "Background jobs by state. Those that failed for good stay for 7 days.", "state")
	oldestJob    = describe("jobs_oldest_waiting_seconds", "How long the job has waited that waits the longest.")
	archiveOn    = describe("wal_archive_enabled", "Whether PostgreSQL sends its write-ahead log anywhere.")
	archiveLag   = describe("wal_archive_lag_seconds", "The age of the oldest change that is not in the archive: what would be lost now. Until the first part arrives after a start of PostgreSQL, it counts from that start.")
	archiveBytes = describe("wal_archive_waiting_bytes", "How much of the write-ahead log is not in the archive and waits on the disk.")
	archiveFails = describe("wal_archive_failures_total", "How often sending a part of the write-ahead log has failed.")
	backupAt     = describe("backup_last_success_timestamp_seconds", "When a part of the backup was last complete, or 0 if it never was.", "part")
)

// state reads what the database and the collab service say at the moment.
type state struct {
	pool   *pgxpool.Pool
	collab func(context.Context) bool
	log    *slog.Logger
	now    func() time.Time
	lag    lag
}

// Describe implements prometheus.Collector.
func (s *state) Describe(out chan<- *prometheus.Desc) {
	for _, d := range []*prometheus.Desc{databaseUp, collabUp, jobs, oldestJob, archiveOn, archiveLag, archiveBytes, archiveFails, backupAt} {
		out <- d
	}
}

// Collect implements prometheus.Collector.
func (s *state) Collect(out chan<- prometheus.Metric) {
	ctx, cancel := context.WithTimeout(context.Background(), scrapeTimeout)
	defer cancel()
	gauge := func(d *prometheus.Desc, value float64, labels ...string) {
		out <- prometheus.MustNewConstMetric(d, prometheus.GaugeValue, value, labels...)
	}
	works := make(chan bool, 1)
	if s.collab != nil {
		go func() { works <- s.collab(ctx) }()
	}
	found, err := s.read(ctx)
	if err != nil {
		s.log.Warn("the database does not answer for the metrics", "error", err)
	}
	gauge(databaseUp, number(err == nil))
	if err == nil {
		for name, count := range map[string]int64{
			"waiting": found.Waiting, "running": found.Running, "scheduled": found.Scheduled, "retrying": found.Retrying, "failed": found.Failed,
		} {
			gauge(jobs, float64(count), name)
		}
		gauge(oldestJob, found.OldestWaiting)
		gauge(backupAt, found.DatabaseBackup, "database")
		gauge(backupAt, found.FilesBackup, "files")
		gauge(archiveOn, number(found.ArchiveOn))
		if found.ArchiveOn {
			behind, waiting := s.lag.observe(s.now(), found.position())
			gauge(archiveLag, behind.Seconds())
			gauge(archiveBytes, float64(waiting))
			out <- prometheus.MustNewConstMetric(archiveFails, prometheus.CounterValue, float64(found.ArchiveFailures))
		}
	}
	if s.collab != nil {
		gauge(collabUp, number(<-works))
	}
}

func number(is bool) float64 {
	if is {
		return 1
	}
	return 0
}

type numbers struct {
	Waiting, Running, Scheduled, Retrying, Failed int64
	OldestWaiting                                 float64
	DatabaseBackup, FilesBackup                   float64
	ArchiveOn                                     bool
	ArchiveFailures                               int64
	// Written is how far the write-ahead log reaches, and Archived the last part of it that is in the
	// archive, which may be nil.
	Written     int64
	SegmentSize int64
	Archived    *string
	// ArchivedAt is when that part arrived, or else when PostgreSQL started.
	ArchivedAt time.Time
}

// read needs no more than the role of the app may see. Every count has an index: finished jobs, which
// are most of the table, are not looked at. A job whose time has come waits, too, also when no worker
// runs that could say so.
func (s *state) read(ctx context.Context) (numbers, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT j.waiting, j.running, j.scheduled, j.retrying, j.failed, coalesce(greatest(extract(epoch FROM now() - j.oldest), 0), 0)::float8 AS oldest_waiting,
		       coalesce((SELECT extract(epoch FROM succeeded_at) FROM backup_status WHERE part = 'database'), 0)::float8 AS database_backup,
		       coalesce((SELECT extract(epoch FROM succeeded_at) FROM backup_status WHERE part = 'files'), 0)::float8 AS files_backup,
		       current_setting('archive_mode') <> 'off' AS archive_on, a.failed_count AS archive_failures,
		       (pg_current_wal_lsn() - '0/0'::pg_lsn)::bigint AS written, pg_size_bytes(current_setting('wal_segment_size')) AS segment_size,
		       a.last_archived_wal AS archived, coalesce(a.last_archived_time, pg_postmaster_start_time()) AS archived_at
		FROM pg_stat_archiver a, (
			SELECT count(*) FILTER (WHERE state = 'available' OR state IN ('scheduled', 'retryable') AND scheduled_at <= now()) AS waiting,
			       count(*) FILTER (WHERE state = 'running') AS running,
			       count(*) FILTER (WHERE state = 'scheduled' AND scheduled_at > now()) AS scheduled,
			       count(*) FILTER (WHERE state = 'retryable' AND scheduled_at > now()) AS retrying,
			       count(*) FILTER (WHERE state = 'discarded') AS failed,
			       min(scheduled_at) FILTER (WHERE state = 'available' OR state IN ('scheduled', 'retryable') AND scheduled_at <= now()) AS oldest
			FROM river_job WHERE state IN ('available', 'running', 'scheduled', 'retryable', 'discarded')
		) j`)
	if err != nil {
		return numbers{}, fmt.Errorf("read the metrics: %w", err)
	}
	found, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByNameLax[numbers])
	if err != nil {
		return numbers{}, fmt.Errorf("read the metrics: %w", err)
	}
	return found, nil
}
