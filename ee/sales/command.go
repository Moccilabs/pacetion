package sales

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strconv"
	"text/tabwriter"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/ee/license"
	"github.com/Moccilabs/pacetion/ee/sales/store"
	"github.com/Moccilabs/pacetion/internal/platform/export"
)

// Command is `pacetion license list`, `resend` or `retry`. license.Usage describes them.
type Command struct {
	run func(ctx context.Context, s *Service, mailer Mailer, stdout, stderr io.Writer) error
}

// ParseCommand reads the arguments after `pacetion license`. ok is false for the commands of
// ee/license. After license.ErrUsage, it has said on stderr what is wrong.
func ParseCommand(args []string, stderr io.Writer) (c Command, ok bool, err error) {
	if len(args) == 0 || args[0] != "list" && args[0] != "resend" && args[0] != "retry" {
		return Command{}, false, nil
	}
	usage := func(problem string) (Command, bool, error) {
		fmt.Fprintf(stderr, "%s\n%s", problem, license.Usage)
		return Command{}, true, license.ErrUsage
	}
	flags := flag.NewFlagSet("license "+args[0], flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() { fmt.Fprint(stderr, license.Usage) }
	asCSV := false
	if args[0] == "list" {
		flags.BoolVar(&asCSV, "csv", false, "write a CSV file")
	}
	if flags.Parse(args[1:]) != nil {
		return Command{}, true, license.ErrUsage
	}
	if args[0] == "list" {
		if flags.NArg() > 0 {
			return usage(fmt.Sprintf("unexpected argument %q", flags.Arg(0)))
		}
		return Command{run: func(ctx context.Context, s *Service, _ Mailer, stdout, stderr io.Writer) error {
			return s.list(ctx, asCSV, stdout, stderr)
		}}, true, nil
	}
	if args[0] == "retry" {
		if flags.NArg() != 1 {
			return usage("license retry needs the ID of one payment")
		}
		return Command{run: func(ctx context.Context, s *Service, _ Mailer, _, stderr io.Writer) error {
			return s.retry(ctx, flags.Arg(0), stderr)
		}}, true, nil
	}
	if flags.NArg() != 1 {
		return usage("license resend needs the ID of one license")
	}
	id, err := uuid.Parse(flags.Arg(0))
	if err != nil {
		return usage(fmt.Sprintf("%q is not the ID of a license: `pacetion license list` shows them", flags.Arg(0)))
	}
	return Command{run: func(ctx context.Context, s *Service, mailer Mailer, _, stderr io.Writer) error {
		return s.resend(ctx, mailer, id, stderr)
	}}, true, nil
}

// Run runs the command. mailer is nil when the installation sends no email.
func (c Command) Run(ctx context.Context, s *Service, mailer Mailer, stdout, stderr io.Writer) error {
	return c.run(ctx, s, mailer, stdout, stderr)
}

const stateActive = "active"

// list also works while the sales mode is off. In a CSV file there are only the licenses, and
// the rest goes to stderr.
func (s *Service) list(ctx context.Context, asCSV bool, stdout, stderr io.Writer) error {
	var licenses []store.ListLicensesRow
	var payments []store.ListPaymentsToCheckRow
	err := s.db.InGlobal(ctx, func(tx pgx.Tx) (err error) {
		q := store.New(tx)
		if licenses, err = q.ListLicenses(ctx); err != nil {
			return err
		}
		payments, err = q.ListPaymentsToCheck(ctx)
		return err
	})
	if err != nil {
		return fmt.Errorf("list the licenses: %w", err)
	}
	active := 0
	for _, l := range licenses {
		if l.State == stateActive {
			active++
		}
	}
	words := stdout
	if asCSV {
		if err := writeCSV(stdout, licenses); err != nil {
			return err
		}
		words = stderr
	}
	fmt.Fprintf(words, "Active licenses: %d\nThis does not count licenses from `pacetion license create`, which are only in the register file licenses.jsonl.\n", active)
	if !asCSV && len(licenses) > 0 {
		fmt.Fprintln(words)
		table := tabwriter.NewWriter(words, 0, 0, 2, ' ', 0)
		fmt.Fprintln(table, "STATE\tVALID UNTIL\tHOLDER\tBUYER\tLICENSE ID")
		for _, l := range licenses {
			fmt.Fprintf(table, "%s\t%s\t%s\t%s\t%s\n", l.State, license.FormatDate(l.EndsAt), l.Holder, l.BuyerEmail, l.ID)
		}
		if err := table.Flush(); err != nil {
			return err
		}
	}
	if len(payments) > 0 {
		fmt.Fprintln(words, "\nPayments to look at, with amounts in the smallest unit of the currency:")
		for _, p := range payments {
			fmt.Fprintf(words, "- %s at %s, %s", p.PaymentID, p.Provider, p.At.UTC().Format(time.DateOnly))
			if p.BuyerEmail != "" {
				fmt.Fprintf(words, ", %s", p.BuyerEmail)
			}
			fmt.Fprintf(words, ": %s\n", describe(p))
		}
	}
	return nil
}

func describe(p store.ListPaymentsToCheckRow) string {
	text, retry := "", fmt.Sprintf(" (`pacetion license retry %s` tries again with the present settings)", p.PaymentID)
	switch {
	case !p.Paid:
		return fmt.Sprintf("%d was refunded, but the payment itself was never reported", p.RefundedAmount)
	case p.Refunded:
		return fmt.Sprintf("it was refunded completely, but the license %s had been extended and still goes on until %s", p.LicenseID, license.FormatDate(p.GoesOnUntil))
	case p.Problem != "":
		text = "no license key, because " + problemWords(p) + retry
	case p.LicenseID == nil:
		text = "the license key is not made yet. The log of the server says why" + retry
	case !p.Emailed:
		text = fmt.Sprintf("the license key of %s could not be sent yet. The log of the server says why", p.LicenseID)
	}
	if p.RefundedAmount > 0 {
		if text != "" {
			text += "; "
		}
		text += fmt.Sprintf("%d of %d %s was refunded", p.RefundedAmount, p.Amount, p.Currency)
		if p.LicenseID != nil {
			text += fmt.Sprintf(", and the license %s goes on", p.LicenseID)
		}
	}
	return text
}

func problemWords(p store.ListPaymentsToCheckRow) string {
	switch p.Problem {
	case wrongProduct:
		return fmt.Sprintf("it is for the product %q", p.Product)
	case wrongCurrency:
		return fmt.Sprintf("it is in another currency: %d %s", p.Amount, p.Currency)
	case wrongAmount:
		return fmt.Sprintf("%d %s is not the price", p.Amount, p.Currency)
	case noAddress:
		return fmt.Sprintf("%q is no email address", p.BuyerEmail)
	case unknownLicense:
		return fmt.Sprintf("it extends the license %q, which was not sold here", p.Renews)
	}
	return p.Problem
}

func writeCSV(w io.Writer, licenses []store.ListLicensesRow) error {
	csv := export.NewCSV(w, ',')
	if err := csv.Header([]string{"license_id", "holder", "buyer_email", "state", "valid_until"}); err != nil {
		return err
	}
	for _, l := range licenses {
		if err := csv.Write(export.Text(l.ID.String()), export.Text(l.Holder), export.Text(l.BuyerEmail), export.Text(l.State),
			export.Text(l.EndsAt.UTC().Format(time.DateOnly))); err != nil {
			return err
		}
	}
	return csv.Flush()
}

// retry makes the server try again to make the license key for a payment.
func (s *Service) retry(ctx context.Context, paymentID string, stderr io.Writer) error {
	if s.cfg == nil {
		return errors.New("the sales mode is off, so nothing would make the license key: set " + envSales)
	}
	provider := s.cfg.Provider.Name()
	err := s.db.InGlobal(ctx, func(tx pgx.Tx) error {
		q := store.New(tx)
		order, err := q.LockPayment(ctx, store.LockPaymentParams{Provider: provider, PaymentID: paymentID})
		if errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("%s has reported no payment %q", provider, paymentID)
		}
		if err != nil {
			return fmt.Errorf("find the payment: %w", err)
		}
		if order.Refunded {
			return fmt.Errorf("the payment %s was refunded, so it gets no license key", paymentID)
		}
		done, err := q.HasKey(ctx, order.ID)
		if err != nil {
			return fmt.Errorf("look for the license key: %w", err)
		}
		if done {
			return fmt.Errorf("the payment %s has a license key already: `pacetion license resend` sends it again", paymentID)
		}
		if err := q.ClearProblem(ctx, order.ID); err != nil {
			return fmt.Errorf("clear the problem: %w", err)
		}
		// An earlier job that still waits does no harm: the first one makes the key.
		_, err = s.jobs().InsertTx(ctx, tx, keyArgs{OrderID: order.ID}, nil)
		return err
	})
	if err != nil {
		return err
	}
	fmt.Fprintf(stderr, "The server tries again to make the license key for the payment %s. `pacetion license list` shows the result.\n", paymentID)
	return nil
}

func (s *Service) resend(ctx context.Context, mailer Mailer, licenseID uuid.UUID, stderr io.Writer) error {
	if mailer == nil {
		return errors.New("PACETION_SMTP_URL is not set, so this installation sends no email")
	}
	var newest store.NewestOrderRow
	err := s.db.InGlobal(ctx, func(tx pgx.Tx) (err error) {
		newest, err = store.New(tx).NewestOrder(ctx, licenseID)
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("no license %s was sold here", licenseID)
	}
	if err != nil {
		return fmt.Errorf("find the license: %w", err)
	}
	if newest.Refunded {
		return fmt.Errorf("the license %s was refunded, so its key is not sent", licenseID)
	}
	row, err := s.key(ctx, newest.OrderID)
	if err != nil {
		return err
	}
	if err := s.send(ctx, mailer, newest.OrderID, compose(row)); err != nil {
		return err
	}
	fmt.Fprintf(stderr, "Sent the license key of %s, valid until %s, to %s.\n", strconv.Quote(row.Holder), license.FormatDate(row.EndsAt), row.BuyerEmail)
	return nil
}
