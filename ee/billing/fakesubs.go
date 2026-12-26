//go:build devkeys

package billing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"

	"github.com/Moccilabs/pacetion/internal/platform/outbound"
)

func init() {
	subscriptions["fake"] = func(c Connection) (Subscriptions, error) {
		if c.APIURL == "" {
			return nil, errors.New("the fake payment provider needs the address of its server")
		}
		return fakeSubscriptions{Fake{Secret: c.WebhookSecret}, c, outbound.NewTrusted()}, nil
	}
}

// fakeSubscriptions talks to the server from the package fakeprovider.
type fakeSubscriptions struct {
	Fake
	connection Connection
	web        *outbound.Client
}

// FakeCustomerReport is the body of a report about a customer. Its type is there to show that it
// does not matter.
type FakeCustomerReport struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Customer string `json:"customer"`
}

func (fakeSubscriptions) About(body []byte) (CustomerReport, error) {
	var in FakeCustomerReport
	err := json.Unmarshal(body, &in)
	return CustomerReport{ID: in.ID, Customer: in.Customer}, err
}

// maxFakeAnswer is enough for 100 invoices.
const maxFakeAnswer = 1 << 20

func (f fakeSubscriptions) ask(ctx context.Context, method, path string, in, out any, notFound error) error {
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	response, err := f.web.Do(ctx, outbound.Request{
		Method: method, Address: f.connection.APIURL + "/api" + path, Body: body, MaxBytes: maxFakeAnswer,
		Header: http.Header{"Authorization": {"Bearer " + f.connection.SecretKey}},
	})
	switch {
	case err != nil:
		return err
	case response.Status == http.StatusNotFound && notFound != nil:
		return notFound
	case response.Status != http.StatusOK:
		return fmt.Errorf("the fake payment provider answered with status %d", response.Status)
	}
	if raw, ok := out.(*[]byte); ok {
		*raw = response.Body
		return nil
	}
	return json.Unmarshal(response.Body, out)
}

type fakeAddress struct{ Address string }

func (f fakeSubscriptions) Customer(ctx context.Context, c Customer) (string, error) {
	var out struct{ ID string }
	err := f.ask(ctx, http.MethodPost, "/customers", c, &out, nil)
	return out.ID, err
}

func (f fakeSubscriptions) Current(ctx context.Context, customer string) (list []Subscription, err error) {
	err = f.ask(ctx, http.MethodGet, "/customers/"+url.PathEscape(customer)+"/subscriptions", nil, &list, ErrNoCustomer)
	return list, err
}

func (f fakeSubscriptions) SetSeats(ctx context.Context, subscription string, seats int64) error {
	return f.ask(ctx, http.MethodPost, "/subscriptions/"+url.PathEscape(subscription)+"/seats", map[string]int64{"Seats": seats}, &struct{}{}, nil)
}

func (f fakeSubscriptions) Cancel(ctx context.Context, subscription string) error {
	return f.ask(ctx, http.MethodDelete, "/subscriptions/"+url.PathEscape(subscription), nil, &struct{}{}, nil)
}

func (f fakeSubscriptions) Checkout(ctx context.Context, o Order) (string, error) {
	var out fakeAddress
	err := f.ask(ctx, http.MethodPost, "/checkouts", o, &out, nil)
	return out.Address, err
}

func (f fakeSubscriptions) Manage(ctx context.Context, p ManagePage) (string, error) {
	var out fakeAddress
	err := f.ask(ctx, http.MethodPost, "/pages", p, &out, nil)
	return out.Address, err
}

func (f fakeSubscriptions) Invoices(ctx context.Context, customer, cursor string, limit int) ([]Invoice, string, error) {
	var out struct {
		Invoices []Invoice
		Next     string
	}
	query := url.Values{"cursor": {cursor}, "limit": {strconv.Itoa(limit)}}
	err := f.ask(ctx, http.MethodGet, "/customers/"+url.PathEscape(customer)+"/invoices?"+query.Encode(), nil, &out, ErrNoCustomer)
	return out.Invoices, out.Next, err
}

func (f fakeSubscriptions) InvoiceFile(ctx context.Context, customer, invoice string) (file []byte, err error) {
	err = f.ask(ctx, http.MethodGet, "/customers/"+url.PathEscape(customer)+"/invoices/"+url.PathEscape(invoice), nil, &file, ErrNoInvoice)
	return file, err
}
