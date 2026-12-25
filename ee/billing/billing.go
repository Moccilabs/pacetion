// Package billing is the boundary to the payment provider. The sales mode uses it to sell
// licenses, and the cloud will use it for its subscriptions (E17).
package billing

import (
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"
)

// Provider is a company that takes payments and reports them to an address of this server.
type Provider interface {
	// Name is stored with every payment, so it never changes.
	Name() string
	// Check makes sure that the provider has sent exactly this body, and only moments ago.
	// Otherwise the error wraps webhook.ErrRefused.
	Check(header http.Header, body []byte) error
	// Describe reads a report that passed Check.
	Describe(body []byte) (Report, error)
}

// Kind tells what a report is about.
type Kind string

const (
	Paid     Kind = "paid"
	Refunded Kind = "refunded" // completely or partly
	Other    Kind = "other"    // nothing that matters here
)

// Report is what a provider says about one payment. Amounts are in the smallest unit of the
// currency, without tax.
type Report struct {
	ID        string // the same each time the provider sends this report
	Kind      Kind
	PaymentID string // the same in all reports about this payment

	// For Paid.
	At       time.Time
	Product  string // the ID that the product has at the provider
	Amount   int64
	Currency string // such as EUR
	Buyer    Buyer
	Renews   string // the ID of the license that the buyer pays for again, or empty

	// Refunded is the sum of all refunds of this payment so far.
	Refunded int64
}

// Buyer is what a buyer told the provider.
type Buyer struct{ Name, Email string }

const maxID = 255

// Validate finds mistakes that only a wrong Provider can cause, not a buyer.
func (r Report) Validate() error {
	switch {
	case r.ID == "" || len(r.ID) > maxID:
		return errors.New("the report has no usable ID")
	case r.Kind == Other:
		return nil
	case r.PaymentID == "" || len(r.PaymentID) > maxID:
		return errors.New("the report does not name its payment")
	case r.Kind == Paid && (r.At.IsZero() || r.Amount < 0):
		return errors.New("the payment has no time, or a negative amount")
	case r.Kind == Refunded && r.Refunded <= 0:
		return errors.New("the refund has no amount")
	case r.Kind != Paid && r.Kind != Refunded:
		return fmt.Errorf("%q is no kind of report", r.Kind)
	}
	return nil
}

// providers is empty until the owner has chosen one (OQ-4). Only builds with the tag devkeys add
// the fake one, because everyone can make its payments.
var providers = map[string]func(secret string) Provider{}

// Open returns a provider by its name. secret is what it signs its reports with.
func Open(name, secret string) (Provider, error) {
	if open, ok := providers[name]; ok {
		return open(secret), nil
	}
	known := "this build knows none yet"
	if len(providers) > 0 {
		known = "this build knows " + strings.Join(slices.Sorted(maps.Keys(providers)), ", ")
	}
	if name == "" {
		return nil, fmt.Errorf("no payment provider is configured, and %s", known)
	}
	return nil, fmt.Errorf("there is no payment provider %q: %s", name, known)
}
