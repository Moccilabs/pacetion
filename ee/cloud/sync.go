package cloud

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/ee/billing"
	"github.com/Moccilabs/pacetion/ee/cloud/store"
	"github.com/Moccilabs/pacetion/internal/platform/event"
	"github.com/Moccilabs/pacetion/internal/platform/webhook"
)

// The reasons why the product owner should look at a customer. They are stored, and problemWords
// explains them.
const (
	customerUnknown      = "customer_unknown"
	productUnknown       = "product_unknown"
	severalSubscriptions = "several_subscriptions"
)

var last4, expires = regexp.MustCompile(`^[0-9]{4}$`), regexp.MustCompile(`^[0-9]{2}/[0-9]{2}$`)

func (s *Service) openReport(_ context.Context, r webhook.Request) (string, billing.CustomerReport, error) {
	if err := s.Config.Provider.Check(r.Header, r.Body); err != nil {
		return "", billing.CustomerReport{}, err
	}
	report, err := s.Config.Provider.About(r.Body)
	if err == nil {
		err = report.Validate()
	}
	return report.ID, report, err
}

// storeReport only finds the workspace. What has changed is for a job, which asks the provider.
func (s *Service) storeReport(ctx context.Context, tx pgx.Tx, r billing.CustomerReport) error {
	if r.Customer == "" {
		return nil // about something that Pacetion does not use
	}
	q, provider := store.New(tx), s.Config.Provider.Name()
	workspaceID, err := q.FindWorkspace(ctx, store.FindWorkspaceParams{Provider: provider, CustomerID: r.Customer})
	if errors.Is(err, pgx.ErrNoRows) {
		s.Log.WarnContext(ctx, "the payment provider reported something about a customer that is no workspace: see `pacetion cloud stats`", "customer", r.Customer)
		return q.SaveProblem(ctx, store.SaveProblemParams{Provider: provider, CustomerID: r.Customer, Problem: customerUnknown})
	}
	if err != nil {
		return fmt.Errorf("find the workspace of a customer: %w", err)
	}
	return s.queue(ctx, tx, syncArgs{WorkspaceID: workspaceID})
}

// customer returns the ID that a workspace has at the provider, or "" if it has none yet.
func (s *Service) customer(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID) (string, error) {
	id, err := store.New(tx).GetCustomer(ctx, store.GetCustomerParams{WorkspaceID: workspaceID, Provider: s.Config.Provider.Name()})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return id, err
}

// patience is how long a request waits for a slot. People should not look at a page that does nothing.
const patience = 3 * time.Second

// errBusy means that a request did not get a slot in time: the provider is slow.
var errBusy = errors.New("too many others wait for the payment provider")

// syncForRequest does the same as sync, and gives up when too many others ask the provider.
func (s *Service) syncForRequest(ctx context.Context, workspaceID uuid.UUID) (gone bool, err error) {
	soon, cancel := context.WithTimeout(ctx, patience)
	defer cancel()
	release, err := s.slot(soon)
	if err != nil {
		return false, errBusy
	}
	defer release()
	_, gone, err = s.syncInSlot(ctx, workspaceID)
	return gone, err
}

// sync asks the provider what a workspace pays for now, and stores the answer. It returns the
// subscription that goes on, or nil.
func (s *Service) sync(ctx context.Context, workspaceID uuid.UUID) (*billing.Subscription, error) {
	release, err := s.slot(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	live, _, err := s.syncInSlot(ctx, workspaceID)
	return live, err
}

// slot waits until the provider may be asked inside a transaction. However slow it is, jobs and
// requests together hold only a few connections to the database meanwhile.
func (s *Service) slot(ctx context.Context) (release func(), err error) {
	select {
	case s.slots <- struct{}{}:
		return func() { <-s.slots }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// syncInSlot asks while it holds the lock on the row, so that an answer from before never replaces a
// later one. gone means that the provider no longer knows the customer.
func (s *Service) syncInSlot(ctx context.Context, workspaceID uuid.UUID) (live *billing.Subscription, gone bool, err error) {
	err = s.DB.InWorkspace(ctx, workspaceID, func(tx pgx.Tx) error {
		customer, err := s.customer(ctx, tx, workspaceID)
		if err != nil || customer == "" {
			return err
		}
		row, err := store.New(tx).LockSubscription(ctx, workspaceID)
		if err != nil {
			return fmt.Errorf("lock the subscription: %w", err)
		}
		found, err := s.Config.Provider.Current(ctx, customer)
		if gone = errors.Is(err, billing.ErrNoCustomer); gone {
			found, err = nil, nil // nobody can have a subscription without being a customer
		}
		if err != nil {
			return fmt.Errorf("ask the payment provider: %w", err)
		}
		live, err = s.apply(ctx, tx, row, customer, found)
		return err
	})
	return live, gone, err
}

// choose returns the subscription that counts: the best of those that go on, or the latest one that
// has ended. It also returns the IDs of all that go on.
func choose(found []billing.Subscription) (best *billing.Subscription, going []string) {
	rank := map[billing.Status]int{billing.Active: 3, billing.Trialing: 3, billing.PastDue: 2, billing.Ended: 1}
	for n := range found {
		one := &found[n]
		if lives(string(one.Status)) {
			going = append(going, one.ID)
		}
		if best == nil || rank[one.Status] > rank[best.Status] || rank[one.Status] == rank[best.Status] && one.StartedAt.After(best.StartedAt) {
			best = one
		}
	}
	slices.Sort(going)
	return best, going
}

func (s *Service) apply(ctx context.Context, tx pgx.Tx, row store.CloudSubscription, customer string, found []billing.Subscription) (*billing.Subscription, error) {
	q, provider := store.New(tx), s.Config.Provider.Name()
	best, going := choose(found)
	if best == nil {
		if !lives(row.Status) {
			return nil, nil // they have never paid for anything
		}
		s.Log.WarnContext(ctx, "the payment provider no longer knows the subscription of a workspace: it has the free plan now", "workspace_id", row.WorkspaceID, "customer", customer, "subscription", *row.SubscriptionID)
		now := time.Now()
		best = &billing.Subscription{ID: *row.SubscriptionID, Product: *row.Product, Status: billing.Ended, EndedAt: &now}
	}
	next := row
	next.Status, next.SubscriptionID, next.Product = string(best.Status), &best.ID, &best.Product
	next.RenewsAt, next.CancelsAt, next.TrialEndsAt, next.EndedAt, next.FailedAt = best.RenewsAt, best.CancelsAt, best.TrialEndsAt, best.EndedAt, nil
	if best.BillingEmail != "" {
		next.BillingEmail = clean(best.BillingEmail, 320)
	}
	if c := best.Card; c != nil {
		next.CardBrand, next.CardLast4, next.CardExpires = clean(c.Brand, 40), "", ""
		// Whatever else is in these fields must not be stored here.
		if last4.MatchString(c.Last4) {
			next.CardLast4 = c.Last4
		}
		if expires.MatchString(c.Expires) {
			next.CardExpires = c.Expires
		}
	}
	problem := store.SaveProblemParams{Provider: provider, CustomerID: customer}
	if len(going) > 1 {
		problem.Problem, problem.Detail = severalSubscriptions, strings.Join(going, " ")
	}
	// Whoever has subscribed since then has made up their mind, whatever became of it.
	if row.WaitingSince != nil && !best.StartedAt.Before(*row.WaitingSince) {
		next.WaitingPlan, next.WaitingSince = nil, nil
	}
	if lives(next.Status) {
		plan, ok := s.Config.Plans.byProduct(best.Product)
		switch {
		case ok:
			var err error
			if next.Plan, err = json.Marshal(plan); err != nil {
				return nil, err
			}
			for _, f := range plan.Features {
				if !slices.Contains(next.Features, string(f)) {
					next.Features = append(slices.Clip(next.Features), string(f))
				}
			}
			if next.WaitingPlan != nil && *next.WaitingPlan == plan.ID {
				next.WaitingPlan, next.WaitingSince = nil, nil
			}
		case row.Plan != nil && row.Product != nil && *row.Product == best.Product:
			// Somebody has removed the plan from the file. The workspace goes on with it as it was.
		default:
			s.Log.ErrorContext(ctx, "a workspace pays for a product that belongs to no plan", "workspace_id", row.WorkspaceID, "product", best.Product)
			problem.Problem, problem.Detail = productUnknown, best.Product
			if next.WaitingPlan == nil {
				if err := q.StopWaiting(ctx, row.WorkspaceID); err != nil {
					return nil, err
				}
			}
			return nil, q.SaveProblem(ctx, problem)
		}
	}
	if best.Status == billing.PastDue {
		switch {
		case best.FailedAt != nil:
			next.FailedAt = best.FailedAt
		case row.FailedAt != nil:
			next.FailedAt = row.FailedAt
		default:
			now := time.Now()
			next.FailedAt = &now
		}
		// As exact as the database, or it would be another failure each time.
		failedAt := next.FailedAt.UTC().Truncate(time.Microsecond)
		next.FailedAt = &failedAt
		if row.FailedAt == nil || !row.FailedAt.Equal(failedAt) {
			next.LapsedAt = nil
			// If it is over already, the plan changes now.
			if ends := failedAt.Add(grace); time.Now().Before(ends) {
				if err := s.queue(ctx, tx, graceArgs{WorkspaceID: row.WorkspaceID, FailedAt: failedAt}); err != nil {
					return nil, err
				}
			}
		}
		if row.ToldAt == nil {
			if err := s.queue(ctx, tx, failedArgs{WorkspaceID: row.WorkspaceID}); err != nil {
				return nil, err
			}
			next.ToldAt = next.FailedAt
		}
	} else {
		next.ToldAt, next.LapsedAt = nil, nil
	}
	if err := s.saveAndPublish(ctx, tx, row, next); err != nil {
		return nil, err
	}
	var err error
	if problem.Problem != "" {
		err = q.SaveProblem(ctx, problem)
	} else {
		err = q.DeleteProblem(ctx, store.DeleteProblemParams{Provider: provider, CustomerID: customer})
	}
	if !lives(next.Status) {
		best = nil
	}
	return best, err
}

// clean makes a text of the provider short enough, and leaves out what PostgreSQL refuses.
func clean(text string, most int) string {
	text = strings.TrimSpace(strings.ToValidUTF8(strings.ReplaceAll(text, "\x00", ""), ""))
	if runes := []rune(text); len(runes) > most {
		return string(runes[:most])
	}
	return text
}

func (s *Service) saveAndPublish(ctx context.Context, tx pgx.Tx, before, after store.CloudSubscription) error {
	if err := store.New(tx).SaveSubscription(ctx, store.SaveSubscriptionParams{
		WorkspaceID: after.WorkspaceID, Status: after.Status, SubscriptionID: after.SubscriptionID, Product: after.Product, Plan: after.Plan,
		RenewsAt: after.RenewsAt, CancelsAt: after.CancelsAt, TrialEndsAt: after.TrialEndsAt, FailedAt: after.FailedAt, LapsedAt: after.LapsedAt, EndedAt: after.EndedAt, ToldAt: after.ToldAt,
		BillingEmail: after.BillingEmail, CardBrand: after.CardBrand, CardLast4: after.CardLast4, CardExpires: after.CardExpires,
		WaitingPlan: after.WaitingPlan, WaitingSince: after.WaitingSince, Features: after.Features,
	}); err != nil {
		return fmt.Errorf("save the subscription: %w", err)
	}
	old, err := s.currentOf(before)
	if err != nil {
		return err
	}
	now, err := s.currentOf(after)
	if err != nil {
		return err
	}
	changes := map[string]event.Change{}
	if old.plan.Name != now.plan.Name {
		changes["plan"] = event.Change{Old: old.plan.Name, New: now.plan.Name}
	}
	if was, is := stateOf(before), stateOf(after); was != is {
		changes["status"] = event.Change{Old: was, New: is}
	}
	if len(changes) == 0 {
		return nil
	}
	return s.publish(ctx, tx, after.WorkspaceID, changes)
}

func (s *Service) publish(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, changes map[string]event.Change) error {
	return event.NewPublisher(s.Jobs()).Publish(ctx, tx, event.Event{
		WorkspaceID: workspaceID, Type: event.BillingChanged, SubjectType: "workspace", SubjectID: workspaceID, Changes: changes,
	})
}

// The states that people see. They are those of the provider, and two more.
const (
	stateFree      = "free"
	stateCancelled = "cancelled" // it goes on until the end of what is paid
)

func stateOf(row store.CloudSubscription) string {
	switch {
	case row.Status == statusNone:
		return stateFree
	case lives(row.Status) && row.CancelsAt != nil && row.FailedAt == nil:
		return stateCancelled
	}
	return row.Status
}
