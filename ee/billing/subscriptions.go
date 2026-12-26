package billing

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"
)

// Subscriptions is a payment provider through which workspaces pay for their plan (E17). It keeps
// cards, addresses and invoices, and charges people on its own pages. Every method but Name, Check
// and About sends a request to it.
type Subscriptions interface {
	// Name is stored with every customer, so it never changes.
	Name() string
	// Check makes sure that the provider has sent exactly this body, and only moments ago.
	// Otherwise the error wraps webhook.ErrRefused.
	Check(header http.Header, body []byte) error
	// About reads whom a report that passed Check is about. Reports come late, twice and in another
	// order, so nothing else in them counts: Current tells what is true now.
	About(body []byte) (CustomerReport, error)

	// Customer returns the ID of the customer with this reference, and makes one if there is none.
	Customer(ctx context.Context, c Customer) (id string, err error)
	// Current returns all subscriptions of a customer that go on, and the latest one that has ended.
	// The error wraps ErrNoCustomer if the provider does not know them.
	Current(ctx context.Context, customer string) ([]Subscription, error)
	// SetSeats changes for how many people the customer pays from now on.
	SetSeats(ctx context.Context, subscription string, seats int64) error
	// Cancel ends a subscription at once. It does no harm to one that has ended.
	Cancel(ctx context.Context, subscription string) error

	// Checkout returns the address of the page on which the customer begins to pay for a plan.
	Checkout(ctx context.Context, o Order) (address string, err error)
	// Manage returns the address of a page about a subscription, card and address that are there.
	Manage(ctx context.Context, p ManagePage) (address string, err error)

	// Invoices returns one page, the latest first. next is empty on the last one.
	Invoices(ctx context.Context, customer, cursor string, limit int) (invoices []Invoice, next string, err error)
	// InvoiceFile returns the file that the provider has made of an invoice, a PDF. The error wraps
	// ErrNoInvoice if it is not one of this customer.
	InvoiceFile(ctx context.Context, customer, invoice string) ([]byte, error)
}

var (
	// ErrNoCustomer means that the provider does not know a customer.
	ErrNoCustomer = errors.New("the payment provider does not know this customer")
	// ErrNoInvoice means that a customer has no such invoice.
	ErrNoInvoice = errors.New("the payment provider does not know this invoice")
)

// CustomerReport is what a provider says about a customer.
type CustomerReport struct {
	ID       string // the same each time the provider sends this report
	Customer string // empty when it is about something else
}

// Customer is a workspace as the provider knows it.
type Customer struct {
	Reference   string // the ID of the workspace
	Name, Email string // where invoices go until somebody changes it at the provider
}

// Order is what a customer is about to pay for.
type Order struct {
	Customer  string
	Product   string // the ID that the plan has at the provider
	Seats     int64
	TrialDays int // 0 without a trial
	// Where people come back to after they have paid, and when they have not.
	Paid, Cancelled string
}

// ManagePage says which page to open.
type ManagePage struct {
	Customer string
	Return   string // where people come back to
	// Change opens the page that changes the subscription to another product. Cancel opens the one
	// that ends it. Without both, it is the page with everything.
	Subscription, Change string
	Cancel               bool
}

// Status says whether a customer pays.
type Status string

const (
	Trialing Status = "trialing"
	Active   Status = "active"
	PastDue  Status = "past_due" // the last payment failed, and the provider goes on trying
	Ended    Status = "ended"
)

// Subscription is one as it is now.
type Subscription struct {
	ID, Product string
	Status      Status
	Seats       int64
	StartedAt   time.Time
	RenewsAt    *time.Time // the next payment
	CancelsAt   *time.Time // when it ends because the customer has cancelled it
	TrialEndsAt *time.Time
	FailedAt    *time.Time // with PastDue: when the payment failed first, if the provider knows it
	EndedAt     *time.Time

	BillingEmail string
	Card         *Card
}

// Card is what people recognize a card by.
type Card struct {
	Brand, Last4 string
	Expires      string // MM/YY
}

// The states of an invoice.
const (
	InvoicePaid     = "paid"
	InvoiceOpen     = "open"
	InvoiceRefunded = "refunded"
	InvoiceVoid     = "void"
)

// Invoice is one that the provider has made.
type Invoice struct {
	ID, Number, Description string
	At                      time.Time
	Amount                  int64 // in the smallest unit of the currency, with tax
	Currency                string
	Status                  string
}

// Validate finds mistakes that only a wrong Subscriptions can cause.
func (r CustomerReport) Validate() error {
	if r.ID == "" || len(r.ID) > maxID || len(r.Customer) > maxID {
		return errors.New("the report has no usable ID")
	}
	return nil
}

// Connection is how this server reaches a provider.
type Connection struct {
	SecretKey     string // proves to the provider who asks
	WebhookSecret string // what the provider signs its reports with
	APIURL        string // empty for the usual one
}

// subscriptions is empty until the owner has chosen a provider (OQ-4), see providers.
var subscriptions = map[string]func(Connection) (Subscriptions, error){}

// OpenSubscriptions returns a provider by its name.
func OpenSubscriptions(name string, c Connection) (Subscriptions, error) {
	if open, ok := subscriptions[name]; ok {
		return open(c)
	}
	known := "this build knows none yet"
	if len(subscriptions) > 0 {
		known = "this build knows " + strings.Join(slices.Sorted(maps.Keys(subscriptions)), ", ")
	}
	if name == "" {
		return nil, fmt.Errorf("no payment provider is configured, and %s", known)
	}
	return nil, fmt.Errorf("there is no payment provider %q: %s", name, known)
}
