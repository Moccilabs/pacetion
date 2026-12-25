package sales

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/Moccilabs/pacetion/ee/license"
	"github.com/Moccilabs/pacetion/ee/sales/store"
	"github.com/Moccilabs/pacetion/internal/entitlement"
	"github.com/Moccilabs/pacetion/internal/platform/event"
	"github.com/Moccilabs/pacetion/internal/platform/mail"
)

// AddJobs registers the jobs that make a license key and send it. It does nothing unless the
// sales mode is on.
func (s *Service) AddJobs(cfg *river.Config, mailer Mailer) error {
	if s.cfg == nil {
		return nil
	}
	return errors.Join(
		river.AddWorkerSafely(cfg.Workers, &keyWorker{service: s}),
		river.AddWorkerSafely(cfg.Workers, &emailWorker{service: s, mailer: mailer}),
	)
}

type keyArgs struct {
	OrderID uuid.UUID `json:"order_id"`
}

func (keyArgs) Kind() string { return "sales.license_key" }

type keyWorker struct {
	river.WorkerDefaults[keyArgs]
	service *Service
}

func (w *keyWorker) Work(ctx context.Context, job *river.Job[keyArgs]) error {
	return w.service.db.InGlobal(ctx, func(tx pgx.Tx) error {
		q := store.New(tx)
		order, err := q.LockPaidOrder(ctx, job.Args.OrderID)
		if err != nil {
			return fmt.Errorf("load the payment: %w", err)
		}
		done, err := q.HasKey(ctx, order.ID)
		if err != nil {
			return fmt.Errorf("look for the license key: %w", err)
		}
		if done || order.Refunded || order.Problem != nil {
			return nil
		}
		problem, err := w.service.makeKey(ctx, tx, order)
		if err != nil {
			return err
		}
		if problem != "" {
			slog.WarnContext(ctx, "a payment gets no license key: see `pacetion license list`", "order_id", order.ID, "problem", problem)
			return q.SetProblem(ctx, store.SetProblemParams{ID: order.ID, Problem: problem})
		}
		// One email per payment, whatever happens to this job.
		_, err = river.ClientFromContext[pgx.Tx](ctx).InsertTx(ctx, tx, emailArgs(job.Args), &river.InsertOpts{UniqueOpts: river.UniqueOpts{ByArgs: true}})
		return err
	})
}

// The reasons why a payment gets no license key. They are stored, and problemWords explains them.
const (
	wrongProduct   = "product_wrong"
	wrongCurrency  = "currency_wrong"
	wrongAmount    = "amount_wrong"
	noAddress      = "email_invalid"
	unknownLicense = "license_unknown"
)

func (s *Service) problem(order store.LockPaidOrderRow) string {
	_, validAddress := mail.ParseAddress(order.BuyerEmail)
	switch {
	case order.Product != s.cfg.Product:
		return wrongProduct
	case order.Currency != s.cfg.Currency:
		return wrongCurrency
	case order.Amount != s.cfg.Price:
		return wrongAmount
	case !validAddress:
		return noAddress
	}
	return ""
}

// makeKey stores the license key for a payment, or returns why there is none.
func (s *Service) makeKey(ctx context.Context, tx pgx.Tx, order store.LockPaidOrderRow) (problem string, err error) {
	if problem := s.problem(order); problem != "" {
		return problem, nil
	}
	q := store.New(tx)
	l := license.License{Issued: order.DatabaseTime.UTC().Truncate(time.Second), Features: entitlement.Features()}
	starts := order.DatabaseTime
	if order.Renews == "" {
		if l.Holder = order.BuyerName; l.Holder == "" {
			l.Holder = order.BuyerEmail
		}
		if l.ID, err = uuid.NewV7(); err != nil {
			return "", err
		}
		if err := q.CreateLicense(ctx, store.CreateLicenseParams{ID: l.ID, Holder: l.Holder}); err != nil {
			return "", fmt.Errorf("save the license: %w", err)
		}
	} else {
		if l.ID, err = uuid.Parse(order.Renews); err != nil {
			return unknownLicense, nil
		}
		if l.Holder, err = q.LockLicense(ctx, l.ID); errors.Is(err, pgx.ErrNoRows) {
			return unknownLicense, nil
		} else if err != nil {
			return "", fmt.Errorf("load the license: %w", err)
		}
		before, err := q.LatestEnd(ctx, l.ID)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return "", fmt.Errorf("load the end of the license: %w", err)
		}
		if before.After(starts) {
			starts = before
		}
	}
	l.Ends = license.NextEnd(starts, time.Time{})
	signer, err := license.OpenSigner(s.cfg.PrivateKeyFile)
	if err != nil {
		return "", err
	}
	key, err := signer.Sign(l)
	if err != nil {
		return "", fmt.Errorf("sign the license: %w", err)
	}
	if err := q.SaveKey(ctx, store.SaveKeyParams{OrderID: order.ID, LicenseID: l.ID, Key: key, StartsAt: starts, EndsAt: l.Ends}); err != nil {
		return "", fmt.Errorf("save the license key: %w", err)
	}
	return "", event.Record(ctx, tx, event.LicenseKeyMade, uuid.Nil)
}

type emailArgs struct {
	OrderID uuid.UUID `json:"order_id"`
}

func (emailArgs) Kind() string { return "sales.license_email" }

type emailWorker struct {
	river.WorkerDefaults[emailArgs]
	service *Service
	mailer  Mailer
}

func (w *emailWorker) Work(ctx context.Context, job *river.Job[emailArgs]) error {
	row, err := w.service.key(ctx, job.Args.OrderID)
	if err != nil {
		return err
	}
	if row.EmailedAt != nil || row.Refunded {
		return nil // sent with `pacetion license resend`, or paid back before the email went out
	}
	m := compose(row)
	// If this process dies before it can note that the email is out, the next attempt sends the
	// same one, and mail programs show it only once.
	m.ID = "license-" + job.Args.OrderID.String()
	return w.service.send(ctx, w.mailer, job.Args.OrderID, m)
}

func (s *Service) key(ctx context.Context, orderID uuid.UUID) (row store.GetKeyRow, err error) {
	err = s.db.InGlobal(ctx, func(tx pgx.Tx) (err error) {
		row, err = store.New(tx).GetKey(ctx, orderID)
		return err
	})
	if err != nil {
		return row, fmt.Errorf("load the license key: %w", err)
	}
	return row, nil
}

// noteTimeout is shorter than the time that cancelled jobs have at a shutdown.
const noteTimeout = 5 * time.Second

func (s *Service) send(ctx context.Context, mailer Mailer, orderID uuid.UUID, m mail.Message) error {
	if err := mailer.Send(ctx, m); err != nil {
		return err
	}
	// The email is out. A shutdown or the time limit of the job must not lead to a second one.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), noteTimeout)
	defer cancel()
	return s.db.InGlobal(ctx, func(tx pgx.Tx) error { return store.New(tx).SetEmailed(ctx, orderID) })
}

func compose(row store.GetKeyRow) mail.Message {
	subject, first := "Your Pacetion license key", "Thank you for buying Pacetion."
	if row.Renewal {
		subject = "Your new Pacetion license key, valid until " + license.FormatDate(row.EndsAt)
		first = "Thank you for extending your Pacetion license. This key replaces the one that you have."
	}
	return mail.Message{
		To: row.BuyerEmail, Subject: subject,
		Text: fmt.Sprintf(`%s

This is the license key for %s. It is valid until %s, for one installation with any number of users:

%s

To use it, sign in as an admin of your installation, open Settings > License, paste the whole key and save it. The installation needs no internet for that.

License ID: %s

Keep this email. The license ID is needed to extend the license.
`, first, row.Holder, license.FormatDate(row.EndsAt), row.Key, row.LicenseID),
	}
}
