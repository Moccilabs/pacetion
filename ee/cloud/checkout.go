package cloud

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/ee/billing"
	"github.com/Moccilabs/pacetion/ee/cloud/store"
	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/platform/quota"
)

var (
	errUnavailable = httpapi.NewProblem(http.StatusServiceUnavailable, "billing_unavailable",
		"The payment provider does not answer at the moment. Try again in a minute. Nothing has changed.")
	errCurrent = httpapi.NewProblem(http.StatusConflict, "plan_current",
		"This workspace has that plan already. Load the page again to see it.")
)

// failed logs why the provider could not be asked, and returns what people are told.
func (s *Service) failed(ctx context.Context, err error) error {
	s.Log.WarnContext(ctx, "the payment provider did not answer", "error", err)
	return errUnavailable
}

// overview is what the page shows.
type overview struct {
	row     store.CloudSubscription
	current current
	usage   map[quota.Kind]int64
}

func (s *Service) overview(ctx context.Context, workspaceID uuid.UUID) (o overview, err error) {
	o.usage = map[quota.Kind]int64{}
	err = s.DB.InWorkspace(ctx, workspaceID, func(tx pgx.Tx) error {
		if o.row, err = load(ctx, tx, workspaceID); err != nil {
			return err
		}
		if o.current, err = s.currentOf(o.row); err != nil {
			return err
		}
		for _, kind := range quota.Kinds() {
			if o.usage[kind], err = s.Usage.Used(ctx, tx, workspaceID, kind); err != nil {
				return err
			}
		}
		return nil
	})
	// People may have closed the page of the provider long ago.
	if since := o.row.WaitingSince; since != nil && time.Since(*since) > waiting {
		o.row.WaitingPlan, o.row.WaitingSince = nil, nil
	}
	return o, err
}

// openCustomer returns the customer that a workspace is, and makes one at the provider if it is none,
// or still the one that is gone there.
func (s *Service) openCustomer(ctx context.Context, actor authz.Actor, gone string) (id, slug string, isNew bool, err error) {
	if s.Config.Provider == nil {
		return "", "", false, httpapi.NotFound()
	}
	who := billing.Customer{Reference: actor.WorkspaceID.String()}
	if err := s.DB.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) (err error) {
		if id, err = s.customer(ctx, tx, actor.WorkspaceID); err != nil {
			return err
		}
		if who.Name, slug, _, _, err = s.Workspaces.About(ctx, tx, actor.WorkspaceID); err != nil {
			return err
		}
		who.Email, _, err = s.Users.Contact(ctx, tx, actor.UserID)
		return err
	}); err != nil || id != "" && id != gone {
		return id, slug, false, err
	}
	// Nothing waits for the provider inside a transaction. Whoever asks twice gets the same customer.
	if id, err = s.Config.Provider.Customer(ctx, who); err != nil {
		return "", "", false, s.failed(ctx, err)
	}
	return id, slug, true, s.DB.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		q, provider := store.New(tx), s.Config.Provider.Name()
		if err := q.AddCustomer(ctx, store.AddCustomerParams{WorkspaceID: actor.WorkspaceID, Provider: provider, CustomerID: id}); err != nil {
			return err
		}
		// The provider may have reported them already, when nobody here knew them.
		return q.DeleteProblem(ctx, store.DeleteProblemParams{Provider: provider, CustomerID: id})
	})
}

// checkout returns the page of the provider on which a workspace gets another plan. Nothing changes
// before the provider reports it.
func (s *Service) checkout(ctx context.Context, actor authz.Actor, planID string) (string, error) {
	plan, ok := s.Config.Plans.byID(planID)
	if !ok {
		return "", huma.Error422UnprocessableEntity("Check the highlighted fields.", &huma.ErrorDetail{Location: "body.plan", Message: "there is no such plan"})
	}
	customer, slug, isNew, err := s.openCustomer(ctx, actor, "")
	if err != nil {
		return "", err
	}
	if !isNew {
		// A report may still be on its way. Nobody should pay twice because of that.
		gone, err := s.syncForRequest(ctx, actor.WorkspaceID)
		if err != nil {
			return "", s.failed(ctx, err)
		}
		if gone {
			if customer, slug, _, err = s.openCustomer(ctx, actor, customer); err != nil {
				return "", err
			}
		}
	}
	o, err := s.overview(ctx, actor.WorkspaceID)
	if err != nil {
		return "", err
	}
	row, live := o.row, lives(o.row.Status)
	manage := billing.ManagePage{Customer: customer, Return: s.page(slug, "back")}
	if live {
		manage.Subscription = *row.SubscriptionID
	}
	var address string
	switch {
	case plan.Price == 0 && (!live || row.CancelsAt != nil), live && *row.Product == plan.Product && row.CancelsAt == nil && row.FailedAt == nil:
		return "", errCurrent
	case plan.Price == 0:
		manage.Cancel = true
		address, err = s.Config.Provider.Manage(ctx, manage)
	case live:
		if *row.Product != plan.Product {
			manage.Change = plan.Product
		}
		address, err = s.Config.Provider.Manage(ctx, manage)
	default:
		order := billing.Order{
			Customer: customer, Product: plan.Product, Seats: max(o.usage[quota.Seats], 1),
			Paid: s.page(slug, "done"), Cancelled: s.page(slug, "back"),
		}
		if row.SubscriptionID == nil { // nobody tries twice
			order.TrialDays = plan.TrialDays
		}
		address, err = s.Config.Provider.Checkout(ctx, order)
	}
	if err == nil {
		err = checkAddress(address)
	}
	if err != nil {
		return "", s.failed(ctx, err)
	}
	if plan.Price == 0 || live && *row.Product == plan.Product {
		return address, nil
	}
	return address, s.DB.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		return store.New(tx).SetWaiting(ctx, store.SetWaitingParams{WorkspaceID: actor.WorkspaceID, Plan: plan.ID})
	})
}

// checkAddress refuses an address that a browser would not just open.
func checkAddress(address string) error {
	u, err := url.Parse(address)
	if err != nil || u.Host == "" || u.Scheme != "https" && u.Scheme != "http" {
		return errors.New("the address of its page is no web address")
	}
	return nil
}

// stopWaiting is for people who come back without having paid. If they did pay, the provider says so.
func (s *Service) stopWaiting(ctx context.Context, actor authz.Actor) error {
	if s.Config.Provider != nil {
		_, err := s.syncForRequest(ctx, actor.WorkspaceID)
		if errors.Is(err, errBusy) {
			return s.failed(ctx, err)
		}
		if err != nil {
			s.Log.WarnContext(ctx, "the payment provider did not answer", "error", err) // a report or the daily check follows
		}
	}
	return s.DB.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error { return store.New(tx).StopWaiting(ctx, actor.WorkspaceID) })
}

// portal returns the page of the provider with the card, the address and the open payment.
func (s *Service) portal(ctx context.Context, actor authz.Actor) (string, error) {
	customer, slug, _, err := s.openCustomer(ctx, actor, "")
	if err != nil {
		return "", err
	}
	address, err := s.Config.Provider.Manage(ctx, billing.ManagePage{Customer: customer, Return: s.page(slug, "")})
	if err == nil {
		err = checkAddress(address)
	}
	if err != nil {
		return "", s.failed(ctx, err)
	}
	return address, nil
}

// invoices returns one page of what the provider has charged.
func (s *Service) invoices(ctx context.Context, workspaceID uuid.UUID, cursor string, limit int) (list []billing.Invoice, next string, err error) {
	customer, err := s.knownCustomer(ctx, workspaceID)
	if err != nil || customer == "" {
		return nil, "", err
	}
	list, next, err = s.Config.Provider.Invoices(ctx, customer, cursor, limit)
	if errors.Is(err, billing.ErrNoCustomer) {
		return nil, "", nil
	}
	if err != nil {
		return nil, "", s.failed(ctx, err)
	}
	return list, next, nil
}

func (s *Service) knownCustomer(ctx context.Context, workspaceID uuid.UUID) (customer string, err error) {
	if s.Config.Provider == nil {
		return "", nil
	}
	err = s.DB.InWorkspace(ctx, workspaceID, func(tx pgx.Tx) (err error) {
		customer, err = s.customer(ctx, tx, workspaceID)
		return err
	})
	return customer, err
}

// maxInvoices is how many invoices are in one download.
const maxInvoices = 1000

// allInvoices returns the invoices for the download of all of them.
func (s *Service) allInvoices(ctx context.Context, workspaceID uuid.UUID) (all []billing.Invoice, err error) {
	for cursor := ""; ; {
		page, next, err := s.invoices(ctx, workspaceID, cursor, pageSize)
		if err != nil {
			return nil, err
		}
		all = append(all, page...)
		if next == "" || len(all) >= maxInvoices || len(page) == 0 {
			return slices.Clip(all), nil
		}
		cursor = next
	}
}

func (s *Service) invoiceFile(ctx context.Context, workspaceID uuid.UUID, id string) ([]byte, error) {
	customer, err := s.knownCustomer(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	if customer == "" {
		return nil, httpapi.NotFound()
	}
	file, err := s.Config.Provider.InvoiceFile(ctx, customer, id)
	if errors.Is(err, billing.ErrNoInvoice) {
		return nil, httpapi.NotFound()
	}
	if err != nil {
		return nil, s.failed(ctx, err)
	}
	return file, nil
}
