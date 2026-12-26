package clerk

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/Moccilabs/pacetion/internal/identity"
	"github.com/Moccilabs/pacetion/internal/platform/webhook"
)

// Queue is for the jobs that wait for Clerk. They have few workers, so that a slow answer keeps nothing
// else from running, and QueueWorkers connections to the database at most.
const (
	Queue        = "clerk"
	QueueWorkers = 2
)

// checkTimeout is for the daily check, which asks once for every pageSize people.
const checkTimeout = 30 * time.Minute

// report is what Clerk says about a change. Pacetion only believes that something has changed, and asks
// what it is like now: reports can come late, and in another order.
type report struct {
	Type string `json:"type"`
	Data struct {
		ID string `json:"id"`
	} `json:"data"`
}

func (s *Service) openReport(_ context.Context, in webhook.Request) (string, report, error) {
	id, err := webhook.CheckSvix(s.Config.WebhookSecret, in.Header, time.Now(), in.Body)
	if err != nil {
		return "", report{}, err
	}
	var r report
	if err := json.Unmarshal(in.Body, &r); err != nil {
		return id, r, fmt.Errorf("read the report: %w", err)
	}
	if strings.HasPrefix(r.Type, "user.") && (r.Data.ID == "" || len(r.Data.ID) > maxID) {
		return id, r, fmt.Errorf("a report of the type %q names nobody", r.Type)
	}
	return id, r, nil
}

func (s *Service) storeReport(ctx context.Context, tx pgx.Tx, r report) error {
	if !strings.HasPrefix(r.Type, "user.") {
		return nil // about something that Pacetion does not use, such as sessions
	}
	return s.queue(ctx, tx, syncArgs{Subject: r.Data.ID, Deleted: r.Type == "user.deleted"})
}

func (s *Service) queue(ctx context.Context, tx pgx.Tx, args river.JobArgs) error {
	if _, err := s.Jobs().InsertTx(ctx, tx, args, nil); err != nil {
		return fmt.Errorf("queue %s: %w", args.Kind(), err)
	}
	return nil
}

// AccountCreated implements identity.OpenProvider.
func (s *Service) AccountCreated(ctx context.Context, tx pgx.Tx, subject string) error {
	return s.queue(ctx, tx, syncArgs{Subject: subject})
}

// SessionsEnded implements identity.OpenProvider.
func (s *Service) SessionsEnded(ctx context.Context, tx pgx.Tx, sessions []string) error {
	for _, session := range sessions {
		if err := s.queue(ctx, tx, endArgs{Session: session}); err != nil {
			return err
		}
	}
	return nil
}

// AddJobs adds the jobs that follow what happens at Clerk, and the check that finds once a day what no
// report has told. accounts is called when a job runs.
func (s *Service) AddJobs(cfg *river.Config, accounts func() *identity.Service) error {
	cfg.PeriodicJobs = append(cfg.PeriodicJobs, river.NewPeriodicJob(river.PeriodicInterval(24*time.Hour),
		func() (river.JobArgs, *river.InsertOpts) { return checkArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: true}))
	return errors.Join(
		river.AddWorkerSafely(cfg.Workers, &syncWorker{service: s, accounts: accounts}),
		river.AddWorkerSafely(cfg.Workers, &endWorker{service: s}),
		river.AddWorkerSafely(cfg.Workers, &checkWorker{service: s, accounts: accounts}),
	)
}

// syncArgs makes one account follow Clerk.
type syncArgs struct {
	Subject string `json:"subject"`
	Deleted bool   `json:"deleted"` // Clerk has said so itself
}

func (syncArgs) Kind() string                 { return "clerk.sync" }
func (syncArgs) InsertOpts() river.InsertOpts { return river.InsertOpts{Queue: Queue} }

type syncWorker struct {
	river.WorkerDefaults[syncArgs]
	service  *Service
	accounts func() *identity.Service
}

func (w *syncWorker) Work(ctx context.Context, job *river.Job[syncArgs]) error {
	s, subject := w.service, job.Args.Subject
	return w.accounts().SyncOpen(ctx, s.Config.Issuer, subject, func(ctx context.Context) (identity.OpenAccount, error) {
		if job.Args.Deleted {
			return identity.OpenAccount{Deleted: true}, nil
		}
		p, err := s.api.person(ctx, subject)
		if err != nil {
			return identity.OpenAccount{}, err
		}
		if p == nil {
			// Closing an account for good is no answer to a mistake in the settings.
			return identity.OpenAccount{Deleted: true}, s.checkSecretKey(ctx)
		}
		return identity.OpenAccount{Banned: p.Banned, Email: p.email()}, nil
	})
}

// checkSecretKey makes sure that the secret key belongs to the application that signs the tokens. With
// the key of another one, Clerk knows none of the people here, as if all had been deleted.
func (s *Service) checkSecretKey(ctx context.Context) error {
	found, err := fetchKeys(ctx, s.api.web, s.api.request(http.MethodGet, "/jwks"))
	if err != nil {
		return err
	}
	var unknown error
	for id := range found {
		if _, err := s.keys.find(ctx, id); err == nil {
			return nil
		} else {
			unknown = err
		}
	}
	if _, ok := invalid(unknown); ok {
		return errors.New("PACETION_CLERK_SECRET_KEY and PACETION_CLERK_PUBLISHABLE_KEY belong to different applications at Clerk")
	}
	return unknown
}

// endArgs ends a session at Clerk that somebody has ended here.
type endArgs struct {
	Session string `json:"session"`
}

func (endArgs) Kind() string                 { return "clerk.end_session" }
func (endArgs) InsertOpts() river.InsertOpts { return river.InsertOpts{Queue: Queue} }

type endWorker struct {
	river.WorkerDefaults[endArgs]
	service *Service
}

func (w *endWorker) Work(ctx context.Context, job *river.Job[endArgs]) error {
	return w.service.api.endSession(ctx, job.Args.Session)
}

// checkArgs compares all accounts with Clerk.
type checkArgs struct{}

func (checkArgs) Kind() string { return "clerk.check" }

// InsertOpts implements river.JobArgsWithInsertOpts. A restart starts no second check on the same day.
func (checkArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: Queue, UniqueOpts: river.UniqueOpts{ByPeriod: 24 * time.Hour}}
}

type checkWorker struct {
	river.WorkerDefaults[checkArgs]
	service  *Service
	accounts func() *identity.Service
}

func (*checkWorker) Timeout(*river.Job[checkArgs]) time.Duration { return checkTimeout }

func (w *checkWorker) Work(ctx context.Context, _ *river.Job[checkArgs]) error {
	s := w.service
	var after uuid.UUID
	for {
		page, err := w.accounts().OpenIdentities(ctx, s.Config.Issuer, after, pageSize)
		if err != nil || len(page) == 0 {
			return err
		}
		after = page[len(page)-1].ID
		subjects := make([]string, len(page))
		for n, p := range page {
			subjects[n] = p.Subject
		}
		found, err := s.api.people(ctx, subjects)
		if err != nil {
			return err
		}
		var changed []syncArgs
		for _, p := range page {
			// Whoever is missing here is looked up again before anything happens to them.
			now, exists := found[p.Subject]
			if email := strings.ToLower(now.email()); !exists || now.Banned != p.Closed || !p.Closed && email != "" && email != p.Email {
				changed = append(changed, syncArgs{Subject: p.Subject})
			}
		}
		if len(changed) == 0 {
			continue
		}
		s.Log.InfoContext(ctx, "the check found accounts that have changed at Clerk", "accounts", len(changed))
		if err := s.DB.InGlobal(ctx, func(tx pgx.Tx) error {
			for _, args := range changed {
				if err := s.queue(ctx, tx, args); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			return err
		}
	}
}
