// Package sales is the sales mode, in which the product owner sells licenses (E14). It turns a
// payment that the provider reports into one license key, and one email to the buyer.
//
// A report only stores the payment and a job. The job makes the key and stores it together with
// a second job, which sends the email. So a server that is killed goes on where it stopped, and
// a mail server that is down never leads to another key.
package sales

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/Moccilabs/pacetion/ee/billing"
	"github.com/Moccilabs/pacetion/ee/license"
	"github.com/Moccilabs/pacetion/ee/sales/store"
	"github.com/Moccilabs/pacetion/internal/platform/event"
	"github.com/Moccilabs/pacetion/internal/platform/mail"
	"github.com/Moccilabs/pacetion/internal/platform/tenancy"
	"github.com/Moccilabs/pacetion/internal/platform/webhook"
)

// Path is where the payment provider sends its reports, below /api/v1.
const Path = "/sales/reports"

// Mailer sends one email.
type Mailer interface {
	Send(ctx context.Context, m mail.Message) error
}

// Service keeps the orders and licenses.
type Service struct {
	db   *tenancy.DB
	jobs func() *river.Client[pgx.Tx]
	cfg  *Config // nil unless the sales mode is on
}

// New returns the service. cfg is nil when the sales mode is off: then there is no address for
// reports, and no job. A process that runs jobs also checks the private key.
func New(db *tenancy.DB, jobs func() *river.Client[pgx.Tx], cfg *Config, runsJobs bool, log *slog.Logger) (*Service, error) {
	if cfg != nil && runsJobs {
		if _, err := license.OpenSigner(cfg.PrivateKeyFile); err != nil {
			return nil, fmt.Errorf("%s: %w", envKeyFile, err)
		}
		log.Info("this installation sells licenses", "provider", cfg.Provider.Name(), "product", cfg.Product, "price", cfg.Price, "currency", cfg.Currency)
	}
	return &Service{db: db, jobs: jobs, cfg: cfg}, nil
}

// Register adds the address for the payment provider, which has no account.
func (s *Service) Register(api huma.API) {
	if s.cfg == nil {
		return
	}
	webhook.Register(api, s.db, huma.Operation{OperationID: "receive-payment-report", Path: Path}, webhook.Receiver[billing.Report]{
		Source: "sales:" + s.cfg.Provider.Name(), Open: s.open, Store: s.save,
	})
}

func (s *Service) open(header http.Header, body []byte) (string, billing.Report, error) {
	if err := s.cfg.Provider.Check(header, body); err != nil {
		return "", billing.Report{}, err
	}
	report, err := s.cfg.Provider.Describe(body)
	if err == nil {
		err = report.Validate()
	}
	return report.ID, report, err
}

func (s *Service) save(ctx context.Context, tx pgx.Tx, r billing.Report) error {
	id, err := uuid.NewV7()
	if err != nil {
		return err
	}
	q, provider := store.New(tx), s.cfg.Provider.Name()
	switch r.Kind {
	case billing.Paid:
		// What the buyer typed is cleaned already here: PostgreSQL refuses some characters.
		id, err = q.SavePayment(ctx, store.SavePaymentParams{
			ID: id, Provider: provider, PaymentID: r.PaymentID, PaidAt: r.At, Product: r.Product, Amount: r.Amount, Currency: r.Currency,
			BuyerName: license.CleanHolder(r.Buyer.Name), BuyerEmail: mail.NormalizeAddress(license.OneLine(r.Buyer.Email)), Renews: license.OneLine(r.Renews),
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil // another report about the same payment
		}
		if err != nil {
			return fmt.Errorf("save the payment: %w", err)
		}
		if err := event.Record(ctx, tx, event.PaymentReceived, uuid.Nil); err != nil {
			return err
		}
		_, err = s.jobs().InsertTx(ctx, tx, keyArgs{OrderID: id}, nil)
		return err
	case billing.Refunded:
		changed, err := q.SaveRefund(ctx, store.SaveRefundParams{ID: id, Provider: provider, PaymentID: r.PaymentID, RefundedAmount: r.Refunded})
		if err != nil {
			return fmt.Errorf("save the refund: %w", err)
		}
		if changed > 0 {
			return event.Record(ctx, tx, event.PaymentRefunded, uuid.Nil)
		}
	}
	return nil
}
