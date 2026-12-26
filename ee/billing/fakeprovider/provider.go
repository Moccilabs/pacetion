//go:build devkeys

// Package fakeprovider is a payment provider for tests (E17). It keeps customers and subscriptions in
// memory, has pages on which people "pay", and reports what happens the way real ones do. Nobody
// ever pays anything here.
package fakeprovider

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/Moccilabs/pacetion/ee/billing"
	"github.com/Moccilabs/pacetion/internal/platform/webhook"
)

const (
	// SecretKey and WebhookSecret are what an installation needs for this provider.
	SecretKey     = "fake_sk_test"
	WebhookSecret = "fake_whsec_test"

	month = 30 * 24 * time.Hour
)

type customer struct {
	billing.Customer
	id       string
	card     *billing.Card
	invoices []billing.Invoice // the latest first
}

type page struct {
	order  *billing.Order
	manage *billing.ManagePage
}

// Provider is the server.
type Provider struct {
	// URL is where people and Pacetion reach it.
	URL string
	// Prices are the prices of the products in the smallest unit of Currency.
	Prices   map[string]int64
	Currency string
	// Send delivers a report. It is called without a lock.
	Send func(header http.Header, body []byte)

	mu            sync.Mutex
	last          int
	customers     map[string]*customer
	subscriptions map[string]*subscription
	pages         map[string]page
	asked         map[string]int
	down          bool
	hangs         chan struct{} // closed when it answers again
}

type subscription struct {
	billing.Subscription
	customer string
}

// New returns a server without customers.
func New(url string, prices map[string]int64, send func(http.Header, []byte)) *Provider {
	return &Provider{
		URL: url, Prices: prices, Currency: "USD", Send: send,
		customers: map[string]*customer{}, subscriptions: map[string]*subscription{}, pages: map[string]page{}, asked: map[string]int{},
	}
}

// Report returns a report about a customer, for tests that send it themselves.
func Report(id, kind, customer string) (http.Header, []byte) {
	body, _ := json.Marshal(billing.FakeCustomerReport{ID: id, Type: kind, Customer: customer}) // only texts
	return http.Header{
		"Content-Type":              {"application/json"},
		billing.FakeSignatureHeader: {webhook.Sign(WebhookSecret, time.Now(), body)},
	}, body
}

// next must be called with the lock.
func (p *Provider) next(prefix string) string {
	p.last++
	return prefix + "_" + strconv.Itoa(p.last)
}

// change runs fn with the lock, and then reports that something about the customer has changed.
func (p *Provider) change(kind string, fn func() (customer string, err error)) error {
	p.mu.Lock()
	id, err := fn()
	report := p.next("evt")
	p.mu.Unlock()
	if err != nil {
		return err
	}
	if p.Send != nil {
		p.Send(Report(report, kind, id))
	}
	return nil
}

// SetDown makes the provider fail, or work again.
func (p *Provider) SetDown(down bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.down = down
}

// Hang makes the API accept questions and answer none of them, until resume is called.
func (p *Provider) Hang() (resume func()) {
	p.mu.Lock()
	defer p.mu.Unlock()
	hangs := make(chan struct{})
	p.hangs = hangs
	return func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.hangs = nil
		close(hangs)
	}
}

// Forget removes a customer with all they have, as somebody can at real providers. Nothing reports it.
func (p *Provider) Forget(customer string) {
	p.ForgetSubscriptions(customer)
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.customers, customer)
}

// ForgetSubscriptions removes only what the customer has subscribed to.
func (p *Provider) ForgetSubscriptions(customer string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for id, s := range p.subscriptions {
		if s.customer == customer {
			delete(p.subscriptions, id)
		}
	}
}

// Asked returns how often the API was asked for something, such as "POST /checkouts".
func (p *Provider) Asked(what string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.asked[what]
}

// Find returns the ID of the customer that stands for a workspace, by its name or ID.
func (p *Provider) Find(reference string) (string, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for id, c := range p.customers {
		if c.Reference == reference || c.Name == reference {
			return id, true
		}
	}
	return "", false
}

// Live returns the subscription of a customer that goes on.
func (p *Provider) Live(customer string) (billing.Subscription, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if s := p.live(customer); s != nil {
		return s.Subscription, true
	}
	return billing.Subscription{}, false
}

func (p *Provider) live(customer string) *subscription {
	for _, s := range p.subscriptions {
		if s.customer == customer && s.Status != billing.Ended {
			return s
		}
	}
	return nil
}

// Subscribe starts a subscription as if the customer had paid on the page.
func (p *Provider) Subscribe(customerID, product string, seats int64, trialDays int) error {
	return p.change("subscription.created", func() (string, error) {
		c, ok := p.customers[customerID]
		if !ok {
			return "", fmt.Errorf("there is no customer %q", customerID)
		}
		now := time.Now().UTC()
		c.card = &billing.Card{Brand: "Visa", Last4: "4242", Expires: now.AddDate(3, 0, 0).Format("01/06")}
		renews := now.Add(month)
		s := &subscription{customer: customerID, Subscription: billing.Subscription{
			ID: p.next("sub"), Product: product, Status: billing.Active, Seats: seats, StartedAt: now, RenewsAt: &renews,
		}}
		if trialDays > 0 {
			ends := now.AddDate(0, 0, trialDays)
			s.Status, s.TrialEndsAt, s.RenewsAt = billing.Trialing, &ends, &ends
		} else {
			p.bill(c, s)
		}
		p.subscriptions[s.ID] = s
		return customerID, nil
	})
}

func (p *Provider) bill(c *customer, s *subscription) {
	id := p.next("in")
	c.invoices = append([]billing.Invoice{{
		ID: id, Number: "FAKE-" + id[len("in_"):], Description: "Subscription", At: time.Now().UTC(), Amount: p.Prices[s.Product] * s.Seats,
		Currency: p.Currency, Status: billing.InvoicePaid,
	}}, c.invoices...)
}

// Change gives the subscription of a customer another product.
func (p *Provider) Change(customer, product string) error {
	return p.update(customer, "subscription.updated", func(s *subscription) {
		s.Product = product
		p.bill(p.customers[customer], s)
	})
}

// Fail makes a payment fail, after which the provider tries again.
func (p *Provider) Fail(customer string) error {
	return p.update(customer, "payment.failed", func(s *subscription) {
		now := time.Now().UTC()
		s.Status, s.FailedAt = billing.PastDue, &now
	})
}

// Recover makes the open payment succeed.
func (p *Provider) Recover(customer string) error {
	return p.update(customer, "payment.succeeded", func(s *subscription) {
		s.Status, s.FailedAt = billing.Active, nil
		p.bill(p.customers[customer], s)
	})
}

// CancelLater ends the subscription when the month is over that is paid for.
func (p *Provider) CancelLater(customer string) error {
	return p.update(customer, "subscription.updated", func(s *subscription) { s.CancelsAt, s.RenewsAt = s.RenewsAt, nil })
}

// End ends the subscription now.
func (p *Provider) End(customer string) error {
	return p.update(customer, "subscription.deleted", func(s *subscription) { s.end() })
}

func (s *subscription) end() {
	now := time.Now().UTC()
	s.Status, s.EndedAt, s.RenewsAt, s.FailedAt = billing.Ended, &now, nil, nil
}

func (p *Provider) update(customer, kind string, fn func(*subscription)) error {
	return p.change(kind, func() (string, error) {
		s := p.live(customer)
		if s == nil {
			return "", fmt.Errorf("the customer %q has no subscription", customer)
		}
		fn(s)
		return customer, nil
	})
}

// Handler serves the API for Pacetion and the pages for people.
func (p *Provider) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/api/", http.StripPrefix("/api", p.api()))
	mux.HandleFunc("GET /pay/{id}", p.show)
	mux.HandleFunc("POST /pay/{id}", p.press)
	// What only happens at the provider, such as POST /fake/fail?workspace=Acme.
	mux.HandleFunc("POST /fake/{what}", func(w http.ResponseWriter, r *http.Request) {
		id, ok := p.Find(r.URL.Query().Get("workspace"))
		if !ok {
			http.Error(w, "no such customer", http.StatusNotFound)
			return
		}
		do := map[string]func(string) error{"fail": p.Fail, "recover": p.Recover, "end": p.End}[r.PathValue("what")]
		if do == nil {
			http.NotFound(w, r)
			return
		}
		if err := do(id); err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
		}
	})
	return mux
}

func (p *Provider) api() http.Handler {
	mux := http.NewServeMux()
	handle := func(pattern string, fn func(r *http.Request) (any, int)) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			p.mu.Lock()
			hangs := p.hangs
			p.mu.Unlock()
			if hangs != nil {
				// The server only notices that a client is gone once the body has been read.
				body, err := io.ReadAll(r.Body)
				if err != nil {
					return
				}
				r.Body = io.NopCloser(bytes.NewReader(body))
				select {
				case <-hangs:
				case <-r.Context().Done():
					return
				}
			}
			p.mu.Lock()
			defer p.mu.Unlock()
			p.asked[r.Method+" "+r.URL.Path]++
			p.asked[pattern]++
			if r.Header.Get("Authorization") != "Bearer "+SecretKey {
				http.Error(w, "wrong key", http.StatusUnauthorized)
				return
			}
			if p.down {
				http.Error(w, "down", http.StatusServiceUnavailable)
				return
			}
			out, status := fn(r)
			if status != 0 {
				http.Error(w, "refused", status)
				return
			}
			if file, ok := out.([]byte); ok {
				_, _ = w.Write(file) // the client is gone
				return
			}
			_ = json.NewEncoder(w).Encode(out)
		})
	}
	handle("POST /customers", func(r *http.Request) (any, int) {
		var in billing.Customer
		if json.NewDecoder(r.Body).Decode(&in) != nil {
			return nil, http.StatusBadRequest
		}
		for id, c := range p.customers {
			if c.Reference == in.Reference {
				return map[string]string{"ID": id}, 0
			}
		}
		id := p.next("cus")
		p.customers[id] = &customer{Customer: in, id: id}
		return map[string]string{"ID": id}, 0
	})
	handle("GET /customers/{id}/subscriptions", func(r *http.Request) (any, int) {
		c, ok := p.customers[r.PathValue("id")]
		if !ok {
			return nil, http.StatusNotFound
		}
		list := []billing.Subscription{}
		var ended *billing.Subscription
		for _, s := range p.subscriptions {
			if s.customer != c.id {
				continue
			}
			s := s.Subscription
			s.BillingEmail, s.Card = c.Email, c.card
			if s.Status != billing.Ended {
				list = append(list, s)
			} else if ended == nil || s.EndedAt.After(*ended.EndedAt) {
				ended = &s
			}
		}
		if ended != nil {
			list = append(list, *ended)
		}
		return list, 0
	})
	handle("POST /subscriptions/{id}/seats", func(r *http.Request) (any, int) {
		var in struct{ Seats int64 }
		s, ok := p.subscriptions[r.PathValue("id")]
		if !ok || json.NewDecoder(r.Body).Decode(&in) != nil {
			return nil, http.StatusNotFound
		}
		s.Seats = in.Seats
		return struct{}{}, 0
	})
	handle("DELETE /subscriptions/{id}", func(r *http.Request) (any, int) {
		s, ok := p.subscriptions[r.PathValue("id")]
		if !ok {
			return nil, http.StatusNotFound
		}
		if s.Status != billing.Ended {
			s.end()
		}
		return struct{}{}, 0
	})
	handle("POST /checkouts", func(r *http.Request) (any, int) {
		var in billing.Order
		if json.NewDecoder(r.Body).Decode(&in) != nil || p.customers[in.Customer] == nil || p.Prices[in.Product] == 0 {
			return nil, http.StatusBadRequest
		}
		return p.add(page{order: &in}), 0
	})
	handle("POST /pages", func(r *http.Request) (any, int) {
		var in billing.ManagePage
		if json.NewDecoder(r.Body).Decode(&in) != nil || p.customers[in.Customer] == nil {
			return nil, http.StatusBadRequest
		}
		return p.add(page{manage: &in}), 0
	})
	handle("GET /customers/{id}/invoices", func(r *http.Request) (any, int) {
		c, ok := p.customers[r.PathValue("id")]
		limit, err := strconv.Atoi(r.URL.Query().Get("limit"))
		if !ok || err != nil {
			return nil, http.StatusNotFound
		}
		start := 0
		if cursor := r.URL.Query().Get("cursor"); cursor != "" {
			start = 1 + slices.IndexFunc(c.invoices, func(i billing.Invoice) bool { return i.ID == cursor })
		}
		list, next := c.invoices[start:], ""
		if len(list) > limit {
			list = list[:limit]
			next = list[limit-1].ID
		}
		return map[string]any{"Invoices": append([]billing.Invoice{}, list...), "Next": next}, 0
	})
	handle("GET /customers/{id}/invoices/{invoice}", func(r *http.Request) (any, int) {
		c, ok := p.customers[r.PathValue("id")]
		if !ok || !slices.ContainsFunc(c.invoices, func(i billing.Invoice) bool { return i.ID == r.PathValue("invoice") }) {
			return nil, http.StatusNotFound
		}
		return []byte("%PDF-1.4\n% " + r.PathValue("invoice") + ", which nobody has to pay\n"), 0
	})
	return mux
}

func (p *Provider) add(shown page) map[string]string {
	id := p.next("page")
	p.pages[id] = shown
	return map[string]string{"Address": p.URL + "/pay/" + id}
}

// Deliver returns a function for Send that posts reports to an address.
func Deliver(address string, client *http.Client) func(http.Header, []byte) {
	return func(header http.Header, body []byte) {
		request, err := http.NewRequest(http.MethodPost, address, bytes.NewReader(body))
		if err != nil {
			return
		}
		request.Header = header
		response, err := client.Do(request)
		if err != nil {
			return // it is lost, as it can be with real ones
		}
		_, _ = io.Copy(io.Discard, response.Body)
		_ = response.Body.Close()
	}
}
