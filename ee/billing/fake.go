//go:build devkeys

package billing

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/Moccilabs/pacetion/internal/platform/webhook"
)

func init() { providers["fake"] = func(secret string) Provider { return Fake{Secret: secret} } }

// Fake stands for a payment provider in tests. It signs its reports the way real ones do.
type Fake struct{ Secret string }

// FakeSignatureHeader is the header with the signature.
const FakeSignatureHeader = "Fake-Signature"

// FakeReport is the body of a report.
type FakeReport struct {
	ID      string      `json:"id"`
	Type    string      `json:"type"` // payment.succeeded, payment.refunded or something else
	Payment FakePayment `json:"payment"`
}

// FakePayment is the payment as it is at the time of the report.
type FakePayment struct {
	ID       string    `json:"id"`
	PaidAt   time.Time `json:"paid_at"`
	Product  string    `json:"product"`
	Amount   int64     `json:"amount"`
	Currency string    `json:"currency"`
	Refunded int64     `json:"refunded"`
	Name     string    `json:"name"`
	Email    string    `json:"email"`
	License  string    `json:"license"`
}

// Name implements Provider.
func (Fake) Name() string { return "fake" }

// Check implements Provider.
func (f Fake) Check(header http.Header, body []byte) error {
	return webhook.CheckSignature(f.Secret, header.Get(FakeSignatureHeader), time.Now(), body)
}

// Describe implements Provider.
func (Fake) Describe(body []byte) (Report, error) {
	var in FakeReport
	if err := json.Unmarshal(body, &in); err != nil {
		return Report{}, err
	}
	r := Report{
		ID: in.ID, Kind: Other, PaymentID: in.Payment.ID, At: in.Payment.PaidAt, Product: in.Payment.Product, Amount: in.Payment.Amount,
		Currency: in.Payment.Currency, Buyer: Buyer{Name: in.Payment.Name, Email: in.Payment.Email}, Renews: in.Payment.License, Refunded: in.Payment.Refunded,
	}
	switch in.Type {
	case "payment.succeeded":
		r.Kind = Paid
	case "payment.refunded":
		r.Kind = Refunded
	}
	return r, nil
}
