package saml

import (
	"context"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/Moccilabs/pacetion/ee/saml/store"
)

const (
	upkeepInterval = time.Hour
	// metadataAge is how old metadata from an address gets.
	metadataAge = 24 * time.Hour
)

type upkeepArgs struct{}

func (upkeepArgs) Kind() string { return "saml.upkeep" }

type upkeepWorker struct {
	river.WorkerDefaults[upkeepArgs]
	service *Service
}

// AddJobs registers the hourly job that removes what has expired, and loads metadata again that is
// a day old.
func (s *Service) AddJobs(cfg *river.Config) error {
	cfg.PeriodicJobs = append(cfg.PeriodicJobs, river.NewPeriodicJob(river.PeriodicInterval(upkeepInterval),
		func() (river.JobArgs, *river.InsertOpts) { return upkeepArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: true}))
	return river.AddWorkerSafely(cfg.Workers, &upkeepWorker{service: s})
}

func (w *upkeepWorker) Work(ctx context.Context, _ *river.Job[upkeepArgs]) error {
	var outdated []store.ListOutdatedConnectionsRow
	if err := w.service.db.InGlobal(ctx, func(tx pgx.Tx) (err error) {
		q := store.New(tx)
		if _, err := q.DeleteExpiredRequests(ctx); err != nil {
			return err
		}
		if _, err := q.DeleteExpiredAssertions(ctx); err != nil {
			return err
		}
		outdated, err = q.ListOutdatedConnections(ctx, metadataAge)
		return err
	}); err != nil {
		return err
	}
	for _, connection := range outdated {
		if err := w.service.refresh(ctx, connection); err != nil {
			return err
		}
	}
	return nil
}

// refresh loads metadata again, so that people can still sign in after the identity provider has
// replaced its certificate. A new entity ID would be another identity provider, which only an
// admin can choose. If anything is wrong, what is stored stays, and the next job tries again.
func (s *Service) refresh(ctx context.Context, connection store.ListOutdatedConnectionsRow) error {
	metadata, err := s.web.Get(ctx, connection.MetadataUrl, maxMetadata)
	if err != nil {
		slog.WarnContext(ctx, "cannot load SAML metadata", "error", err)
		return nil
	}
	provider, err := parseMetadata(metadata, time.Now())
	if err != nil {
		slog.WarnContext(ctx, "ignored new SAML metadata", "reason", err)
		return nil
	}
	if provider.EntityID != connection.EntityID {
		slog.WarnContext(ctx, "ignored new SAML metadata", "reason", "it has another entity ID")
		return nil
	}
	return s.db.InGlobal(ctx, func(tx pgx.Tx) error {
		return store.New(tx).SetMetadata(ctx, store.SetMetadataParams{ID: connection.ID, Metadata: string(metadata)})
	})
}
