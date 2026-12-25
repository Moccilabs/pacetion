package license

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/Moccilabs/pacetion/ee/license/store"
	"github.com/Moccilabs/pacetion/internal/entitlement"
	"github.com/Moccilabs/pacetion/internal/platform/mail"
)

// Mailer sends one email.
type Mailer interface {
	Send(ctx context.Context, m mail.Message) error
}

// Admins finds the people who manage the installation.
type Admins interface {
	InstanceAdmins(ctx context.Context, tx pgx.Tx) (map[uuid.UUID]string, error)
}

// checkInterval is shorter than the hour that has to pass before the clock is raised again.
// Otherwise a check that comes a moment early would cost another hour.
const checkInterval = 10 * time.Minute

type checkArgs struct{}

func (checkArgs) Kind() string { return "license.check" }

// checkWorker raises the clock, and queues the reminder once per license.
type checkWorker struct {
	river.WorkerDefaults[checkArgs]
	service *Service
	admins  Admins
	mails   bool
}

// AddJobs registers the regular check of the license and the job that sends a reminder. mailer
// is nil when the installation sends no email.
func (s *Service) AddJobs(cfg *river.Config, admins Admins, baseURL *url.URL, mailer Mailer) error {
	cfg.PeriodicJobs = append(cfg.PeriodicJobs, river.NewPeriodicJob(river.PeriodicInterval(checkInterval),
		func() (river.JobArgs, *river.InsertOpts) { return checkArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: true}))
	return errors.Join(
		river.AddWorkerSafely(cfg.Workers, &checkWorker{service: s, admins: admins, mails: mailer != nil}),
		river.AddWorkerSafely(cfg.Workers, &reminderWorker{service: s, admins: admins, baseURL: baseURL, mailer: mailer}),
	)
}

func (w *checkWorker) Work(ctx context.Context, _ *river.Job[checkArgs]) error {
	return w.service.db.InGlobal(ctx, func(tx pgx.Tx) error {
		q := store.New(tx)
		if err := q.LockLicense(ctx); err != nil {
			return err
		}
		i, err := w.service.read(ctx, tx)
		if err != nil {
			return err
		}
		if _, err := q.RaiseClock(ctx, w.service.clock.limit()); err != nil {
			return fmt.Errorf("raise the clock: %w", err)
		}
		// Without a mail server the reminder waits: there may be one later.
		if !w.mails || i.reminded || !i.endsSoon() {
			return nil
		}
		admins, err := w.admins.InstanceAdmins(ctx, tx)
		if err != nil {
			return fmt.Errorf("list the admins of the installation: %w", err)
		}
		// One job each, so that a failure for one of them sends nobody a second email.
		for id := range admins {
			if _, err := river.ClientFromContext[pgx.Tx](ctx).InsertTx(ctx, tx, reminderArgs{UserID: id, LicenseVersion: i.version}, nil); err != nil {
				return err
			}
		}
		return q.SetReminded(ctx)
	})
}

type reminderArgs struct {
	UserID         uuid.UUID `json:"user_id"`
	LicenseVersion int32     `json:"license_version"`
}

func (reminderArgs) Kind() string { return "license.reminder_email" }

type reminderWorker struct {
	river.WorkerDefaults[reminderArgs]
	service *Service
	admins  Admins
	baseURL *url.URL
	mailer  Mailer
}

func (w *reminderWorker) Work(ctx context.Context, job *river.Job[reminderArgs]) error {
	if w.mailer == nil {
		return river.JobCancel(errors.New("SMTP is no longer configured"))
	}
	var i *installed
	var admins map[uuid.UUID]string
	err := w.service.db.InGlobal(ctx, func(tx pgx.Tx) (err error) {
		if i, err = w.service.read(ctx, tx); err != nil {
			return err
		}
		admins, err = w.admins.InstanceAdmins(ctx, tx)
		return err
	})
	if err != nil {
		return err
	}
	to, isAdmin := admins[job.Args.UserID]
	if !isAdmin || i.version != job.Args.LicenseVersion || i.state() != entitlement.Active {
		return nil // no longer an admin, or the license was replaced or ended before the email went out
	}
	return w.mailer.Send(ctx, mail.Message{
		To:      to,
		Subject: "Your Pacetion license ends on " + FormatDate(i.Ends),
		Text: fmt.Sprintf(`The Pacetion license of %s is valid until %s.

After that, paid features that are set up keep running, but their settings are locked. Your data stays and can be exported.

To go on, paste a new license key under Settings > License:

%s

You get this email because you manage this installation. It is only sent once.
`, i.Holder, FormatDate(i.Ends), w.baseURL),
	})
}
