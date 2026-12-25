package billing

import (
	"strings"
	"testing"
	"time"
)

func TestValidate(t *testing.T) {
	t.Parallel()
	paid := Report{ID: "r", Kind: Paid, PaymentID: "p", At: time.Now()}
	with := func(r Report, change func(*Report)) Report { change(&r); return r }
	for name, tc := range map[string]struct {
		report Report
		valid  bool
	}{
		"paid":                  {paid, true},
		"refunded":              {Report{ID: "r", Kind: Refunded, PaymentID: "p", Refunded: 1}, true},
		"something else":        {Report{ID: "r", Kind: Other}, true},
		"no ID":                 {with(paid, func(r *Report) { r.ID = "" }), false},
		"no payment":            {with(paid, func(r *Report) { r.PaymentID = "" }), false},
		"long payment":          {with(paid, func(r *Report) { r.PaymentID = strings.Repeat("p", 256) }), false},
		"no time":               {with(paid, func(r *Report) { r.At = time.Time{} }), false},
		"negative":              {with(paid, func(r *Report) { r.Amount = -1 }), false},
		"refund without amount": {Report{ID: "r", Kind: Refunded, PaymentID: "p"}, false},
		"no kind":               {with(paid, func(r *Report) { r.Kind = "" }), false},
	} {
		if err := tc.report.Validate(); (err == nil) != tc.valid {
			t.Errorf("%s: %v", name, err)
		}
	}
}
