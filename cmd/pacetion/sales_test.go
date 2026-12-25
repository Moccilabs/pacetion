//go:build ee && devkeys

package main

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/Moccilabs/pacetion/ee/billing"
	"github.com/Moccilabs/pacetion/ee/sales"
	"github.com/Moccilabs/pacetion/internal/platform/config"
	"github.com/Moccilabs/pacetion/internal/platform/mail"
	"github.com/Moccilabs/pacetion/internal/platform/webhook"
)

const (
	reportsPath   = "/api/v1/sales/reports"
	webhookSecret = "what the provider signs with"
)

// salesEnv is the configuration of an installation that sells licenses.
func salesEnv(t *testing.T) map[string]string {
	t.Helper()
	private, err := os.ReadFile("../../ee/license/testdata/test-private-key.pem")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "private.pem")
	if err := os.WriteFile(path, private, 0o600); err != nil {
		t.Fatal(err)
	}
	return map[string]string{
		"PACETION_SALES": "true", "PACETION_SALES_PROVIDER": "fake", "PACETION_SALES_WEBHOOK_SECRET": webhookSecret,
		"PACETION_SALES_PRIVATE_KEY_FILE": path, "PACETION_SALES_PRODUCT": "pacetion-year",
		"PACETION_SALES_PRICE": "49900", "PACETION_SALES_CURRENCY": "EUR",
	}
}

func startSeller(t *testing.T) *instance { t.Helper(); return startSellerWith(t, salesEnv(t)) }

func startSellerWith(t *testing.T, env map[string]string) *instance {
	t.Helper()
	return start(t, withSMTP, func(cfg *config.App) { cfg.Getenv = func(name string) string { return env[name] } })
}

// paid is the report of a payment that gets a license key.
func paid(id string) billing.FakeReport {
	return billing.FakeReport{ID: "report-" + id, Type: "payment.succeeded", Payment: billing.FakePayment{
		ID: id, PaidAt: time.Now(), Product: "pacetion-year", Amount: 49900, Currency: "EUR", Name: "Acme Inc.", Email: "Buyer@Acme.example",
	}}
}

func refund(id string, amount int64) billing.FakeReport {
	return billing.FakeReport{ID: "refund-" + id + time.Now().String(), Type: "payment.refunded", Payment: billing.FakePayment{ID: id, Refunded: amount}}
}

func (i *instance) reportSigned(t *testing.T, body []byte, signature string) response {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, i.url+reportsPath, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if signature != "" {
		req.Header.Set(billing.FakeSignatureHeader, signature)
	}
	return i.client(t).send(req)
}

func (i *instance) report(t *testing.T, r billing.FakeReport) response {
	t.Helper()
	body, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	return i.reportSigned(t, body, webhook.Sign(webhookSecret, time.Now(), body))
}

// sell reports a payment and returns the license key from the email.
func (i *instance) sell(t *testing.T, r billing.FakeReport) (key, licenseID string) {
	t.Helper()
	i.report(t, r).want(t, http.StatusNoContent, "")
	m := &fakeMailer{}
	i.work(t, m, "sales.license_key")
	i.work(t, m, "sales.license_email")
	if len(m.sent) != 1 {
		t.Fatalf("%d emails for one payment", len(m.sent))
	}
	return keyIn(t, m.sent[0].Text), i.text(t, "SELECT license_id::text FROM sales_keys ORDER BY created_at DESC LIMIT 1")
}

func keyIn(t *testing.T, text string) string {
	t.Helper()
	keys := regexp.MustCompile(`(?m)^PACETION-1\.\S+$`).FindAllString(text, -1)
	if len(keys) != 1 {
		t.Fatalf("%d license keys in the email:\n%s", len(keys), text)
	}
	return keys[0]
}

// license runs a command of the product owner on this installation.
func (i *instance) license(t *testing.T, m *fakeMailer, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	var out, problems bytes.Buffer
	command, ok, err := sales.ParseCommand(args, &problems)
	if !ok {
		t.Fatalf("%v is no command for sales", args)
	}
	if err == nil {
		err = command.Run(t.Context(), i.app.paid.(eeParts).sales, m, &out, &problems)
	}
	return out.String(), problems.String(), err
}

func (i *instance) wantActive(t *testing.T, n string) string {
	t.Helper()
	out, _, err := i.license(t, nil, "list")
	if err != nil {
		t.Fatal(err)
	}
	if first, _, _ := strings.Cut(out, "\n"); first != "Active licenses: "+n {
		t.Errorf("want %s active licenses:\n%s", n, out)
	}
	return out
}

func (i *instance) wantNoSales(t *testing.T) {
	t.Helper()
	if n := i.count(t, `SELECT (SELECT count(*) FROM webhook_deliveries) + (SELECT count(*) FROM sales_orders)
		+ (SELECT count(*) FROM river_job WHERE kind LIKE 'sales.%')`); n != 0 {
		t.Errorf("%d rows were stored", n)
	}
}

// E14-REQ-07: the key from the email opens the paid features of another installation. A mail
// server that is down costs neither the key nor a second one.
func TestPaymentBecomesALicenseKey(t *testing.T) {
	t.Parallel()
	seller := startSeller(t)
	seller.report(t, paid("p1")).want(t, http.StatusNoContent, "")
	if n := seller.count(t, "SELECT count(*) FROM sales_keys"); n != 0 {
		t.Error("the provider had to wait for the key")
	}
	m := &fakeMailer{failures: 2}
	seller.work(t, m, "sales.license_key")
	stored := seller.text(t, "SELECT key FROM sales_keys")
	seller.work(t, m, "sales.license_email")
	seller.work(t, m, "sales.license_email") // nothing is left to do
	if len(m.sent) != 1 || m.failures != 0 {
		t.Fatalf("sent %d emails, want 1", len(m.sent))
	}
	email := m.sent[0]
	key := keyIn(t, email.Text)
	if email.To != "buyer@acme.example" || email.ID == "" || key != stored || !strings.Contains(email.Text, "for Acme Inc.") ||
		!strings.Contains(email.Text, seller.text(t, "SELECT id::text FROM sales_licenses")) {
		t.Errorf("sent %+v", email)
	}

	_, rafi := startWithWorkspace(t)
	saved := rafi.saveLicense(key).want(t, http.StatusOK, "").body
	if saved["state"] != "active" || saved["holder"] != "Acme Inc." || !strings.HasPrefix(saved["valid_until"].(string), time.Now().UTC().AddDate(1, 0, 0).Format(time.DateOnly)) {
		t.Errorf("the other installation has %v", saved)
	}
	rafi.put(probe, nil).want(t, http.StatusNoContent, "")
	if out := seller.wantActive(t, "1"); strings.Contains(out, "Payments to look at") {
		t.Errorf("nothing is wrong, but the list says:\n%s", out)
	}
}

// E14-REQ-07: whatever is accepted survives the end of the process, at every step.
func TestPaymentSurvivesAKilledServer(t *testing.T) {
	t.Parallel()
	seller := startSeller(t)
	restart := func() {
		t.Helper()
		a, err := newApp(t.Context(), seller.app.cfg, slog.New(slog.DiscardHandler), true)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(a.close)
		seller.app = a
	}
	seller.report(t, paid("p1")).want(t, http.StatusNoContent, "") // no worker runs yet
	restart()
	worker := seller.startWorker(t, &fakeMailer{failures: 1 << 20})
	for deadline := time.Now().Add(30 * time.Second); seller.count(t, "SELECT count(*) FROM river_job WHERE kind = 'sales.license_email' AND errors IS NOT NULL") == 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("no email was tried")
		}
	}
	if err := worker.StopAndCancel(context.Background()); err != nil {
		t.Fatal(err)
	}
	stored := seller.text(t, "SELECT key FROM sales_keys")
	restart()
	seller.exec(t, "UPDATE river_job SET state = 'available', scheduled_at = now() WHERE kind = 'sales.license_email'") // the test does not wait for the next attempt
	m := &fakeMailer{}
	seller.work(t, m, "sales.license_email")
	if len(m.sent) != 1 || keyIn(t, m.sent[0].Text) != stored {
		t.Errorf("sent %d emails after the restart, want one with the stored key", len(m.sent))
	}
}

// E14-REQ-07: what was paid must be what is sold. The owner sees the rest.
func TestWrongPayments(t *testing.T) {
	t.Parallel()
	seller := startSeller(t)
	for id, tc := range map[string]struct {
		change func(p *billing.FakePayment)
		words  string
	}{
		"amount":   {func(p *billing.FakePayment) { p.Amount = 100 }, "100 EUR is not the price"},
		"nothing":  {func(p *billing.FakePayment) { p.Amount = 0 }, "0 EUR is not the price"},
		"currency": {func(p *billing.FakePayment) { p.Currency = "IDR" }, "another currency: 49900 IDR"},
		"product":  {func(p *billing.FakePayment) { p.Product = "mug" }, `the product "mug"`},
		"address":  {func(p *billing.FakePayment) { p.Email = "nobody" }, `"nobody" is no email address`},
		"license":  {func(p *billing.FakePayment) { p.License = "019b5a3e-0000-7000-8000-000000000000" }, "was not sold here"},
		"nonsense": {func(p *billing.FakePayment) { p.License = "mine" }, `"mine", which was not sold here`},
	} {
		r := paid(id)
		tc.change(&r.Payment)
		seller.report(t, r).want(t, http.StatusNoContent, "")
		seller.work(t, nil, "sales.license_key")
		out := seller.wantActive(t, "0")
		if !regexp.MustCompile(`(?m)^- ` + id + ` at fake, .*no license key, because .*` + regexp.QuoteMeta(tc.words)).MatchString(out) {
			t.Errorf("%s: the list does not say %q:\n%s", id, tc.words, out)
		}
	}
	if n := seller.count(t, "SELECT (SELECT count(*) FROM sales_keys) + (SELECT count(*) FROM sales_licenses) + (SELECT count(*) FROM river_job WHERE kind = 'sales.license_email')"); n != 0 {
		t.Error("a wrong payment led to a license")
	}
	// Paid back completely, a mistake is settled.
	seller.report(t, refund("amount", 100)).want(t, http.StatusNoContent, "")
	if out := seller.wantActive(t, "0"); strings.Contains(out, "- amount at") || !strings.Contains(out, "- product at") {
		t.Errorf("after the refund:\n%s", out)
	}
}

// A payment that got no key because of a mistake of the owner gets it after the correction.
func TestRetryAPayment(t *testing.T) {
	t.Parallel()
	env := salesEnv(t)
	env["PACETION_SALES_PRICE"] = "4990"
	seller := startSellerWith(t, env)
	seller.report(t, paid("p1")).want(t, http.StatusNoContent, "")
	seller.report(t, paid("gone")).want(t, http.StatusNoContent, "")
	seller.report(t, refund("gone", 49900)).want(t, http.StatusNoContent, "")
	seller.report(t, refund("unpaid", 100)).want(t, http.StatusNoContent, "")
	seller.work(t, nil, "sales.license_key")
	if out := seller.wantActive(t, "0"); !strings.Contains(out, "is not the price (`pacetion license retry p1`") {
		t.Errorf("the list does not say what to do:\n%s", out)
	}
	// The same payment ID at another provider is another payment.
	seller.exec(t, `INSERT INTO sales_orders (id, provider, payment_id, paid_at, product, amount, currency, buyer_name, buyer_email, renews, problem)
		SELECT gen_random_uuid(), 'another', payment_id, paid_at, product, amount, currency, buyer_name, buyer_email, renews, problem FROM sales_orders WHERE payment_id = 'p1'`)
	restart := func(name, value string) {
		t.Helper()
		env[name] = value
		a, err := newApp(t.Context(), seller.app.cfg, slog.New(slog.DiscardHandler), false)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(a.close)
		seller.app = a
	}
	refused := func(id, words string) {
		t.Helper()
		if _, _, err := seller.license(t, nil, "retry", id); err == nil || !strings.Contains(err.Error(), words) {
			t.Errorf("retry %s: %v, want %q", id, err, words)
		}
	}
	restart("PACETION_SALES", "false")
	refused("p1", "sales mode is off")
	restart("PACETION_SALES", "true")
	restart("PACETION_SALES_PRICE", "49900")
	refused("nobody", "no payment")
	refused("unpaid", "no payment")
	refused("gone", "refunded")
	if _, _, err := seller.license(t, nil, "retry"); err == nil {
		t.Error("retry needs no payment")
	}

	seller.exec(t, "DELETE FROM river_job")
	for range 2 { // the second one before the first has done anything
		if _, _, err := seller.license(t, nil, "retry", "p1"); err != nil {
			t.Fatal(err)
		}
	}
	m := &fakeMailer{}
	seller.work(t, m, "sales.license_key")
	seller.work(t, m, "sales.license_email")
	refused("p1", "has a license key already")
	if n := seller.count(t, "SELECT count(*) FROM sales_keys"); n != 1 || len(m.sent) != 1 {
		t.Errorf("%d keys and %d emails, want one", n, len(m.sent))
	}
	if n := seller.count(t, "SELECT count(*) FROM sales_orders WHERE provider = 'another' AND problem IS NOT NULL"); n != 1 {
		t.Error("the payment at the other provider was changed")
	}
	seller.wantActive(t, "1")
}

// E14-REQ-08
func TestReportsThatAreNotGenuine(t *testing.T) {
	t.Parallel()
	seller := startSeller(t)
	body, err := json.Marshal(paid("p1"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	good := webhook.Sign(webhookSecret, now, body)
	for name, tc := range map[string]struct {
		body      []byte
		signature string
	}{
		"no signature":   {body, ""},
		"nonsense":       {body, "v1=zz"},
		"another secret": {body, webhook.Sign("guessed", now, body)},
		"another body":   {bytes.Replace(body, []byte("49900"), []byte("49901"), 1), good},
		"another time":   {body, strings.Replace(good, "t=", "t=1", 1)},
		"too old":        {body, webhook.Sign(webhookSecret, now.Add(-6*time.Minute), body)},
		"in the future":  {body, webhook.Sign(webhookSecret, now.Add(6*time.Minute), body)},
	} {
		if r := seller.reportSigned(t, tc.body, tc.signature); r.status != http.StatusUnauthorized || r.code() != "webhook_refused" {
			t.Errorf("%s: %d %s", name, r.status, r.raw)
		}
	}
	seller.wantNoSales(t)

	// Genuine reports that nobody can use are no reason to sell anything, either.
	sign := func(body string) response {
		return seller.reportSigned(t, []byte(body), webhook.Sign(webhookSecret, time.Now(), []byte(body)))
	}
	sign("{").want(t, http.StatusUnprocessableEntity, "webhook_unreadable")
	sign(`{"id":"x","type":"payment.succeeded","payment":{}}`).want(t, http.StatusUnprocessableEntity, "webhook_unreadable")
	sign(strings.Repeat(" ", 1<<20)).want(t, http.StatusRequestEntityTooLarge, "request_too_large")
	seller.wantNoSales(t)
	sign(`{"id":"x","type":"customer.updated"}`).want(t, http.StatusNoContent, "")
	if n := seller.count(t, "SELECT count(*) FROM sales_orders"); n != 0 {
		t.Error("a report about something else is an order")
	}
}

// E14-REQ-08
func TestTheSameReportSeveralTimes(t *testing.T) {
	t.Parallel()
	seller := startSeller(t)
	r := paid("p1")
	send := func(r billing.FakeReport) func() response { return func() response { return seller.report(t, r) } }
	seller.report(t, r).want(t, http.StatusNoContent, "")
	// Another report about the same payment, and one about another payment at the same moment.
	again, other := r, paid("p2")
	again.ID = "another-report"
	if got := parallel(send(r), send(r), send(again), send(other), send(other), send(other)); got[http.StatusNoContent] != 6 {
		t.Errorf("statuses = %v", got)
	}
	m := &fakeMailer{}
	seller.work(t, m, "sales.license_key")
	seller.work(t, m, "sales.license_email")
	seller.report(t, r).want(t, http.StatusNoContent, "")
	if n := seller.count(t, "SELECT count(*) FROM river_job WHERE kind = 'sales.license_key'"); n != 2 {
		t.Errorf("%d jobs for 2 payments", n)
	}
	if n := seller.count(t, "SELECT count(*) FROM sales_keys"); n != 2 || len(m.sent) != 2 {
		t.Errorf("%d keys and %d emails for 2 payments", n, len(m.sent))
	}

	// Not only the code: the tables refuse a second key and a second order, too.
	for _, statement := range []string{
		"INSERT INTO sales_keys SELECT order_id, license_id, 'another', starts_at, ends_at FROM sales_keys",
		"INSERT INTO sales_orders (id, provider, payment_id) SELECT gen_random_uuid(), provider, payment_id FROM sales_orders",
	} {
		if _, err := seller.owner.Exec(t.Context(), statement); err == nil || !strings.Contains(err.Error(), "duplicate key") {
			t.Errorf("%s: %v", statement, err)
		}
	}
}

// E14-REQ-09
func TestRefunds(t *testing.T) {
	t.Parallel()
	seller := startSeller(t)
	_, first := seller.sell(t, paid("first"))
	_, second := seller.sell(t, paid("second"))
	seller.wantActive(t, "2")

	// A part of the money: the license goes on, and the owner sees it.
	seller.report(t, refund("first", 900)).want(t, http.StatusNoContent, "")
	out := seller.wantActive(t, "2")
	if !strings.Contains(out, "900 of 49900 EUR was refunded, and the license "+first+" goes on") {
		t.Errorf("the list does not mention the partial refund:\n%s", out)
	}
	// The rest. An older report that comes later changes nothing.
	seller.report(t, refund("first", 49900)).want(t, http.StatusNoContent, "")
	seller.report(t, refund("first", 5000)).want(t, http.StatusNoContent, "")
	out = seller.wantActive(t, "1")
	if !regexp.MustCompile(`(?m)^refunded .*`+first).MatchString(out) || !regexp.MustCompile(`(?m)^active .*`+second).MatchString(out) || strings.Contains(out, "Payments to look at") {
		t.Errorf("after the refund:\n%s", out)
	}
	if _, _, err := seller.license(t, &fakeMailer{}, "resend", first); err == nil || !strings.Contains(err.Error(), "refunded") {
		t.Errorf("sent the key of a refunded license: %v", err)
	}

	// The refund arrives before the payment.
	seller.report(t, refund("early", 49900)).want(t, http.StatusNoContent, "")
	if out := seller.wantActive(t, "1"); !strings.Contains(out, "never reported") {
		t.Errorf("the list does not mention a refund without a payment:\n%s", out)
	}
	seller.exec(t, "DELETE FROM river_job")
	seller.report(t, paid("early")).want(t, http.StatusNoContent, "")
	seller.work(t, nil, "sales.license_key")
	if out := seller.wantActive(t, "1"); strings.Contains(out, "early") {
		t.Errorf("a payment that is paid back needs no attention:\n%s", out)
	}
	if n := seller.count(t, "SELECT count(*) FROM sales_keys"); n != 2 {
		t.Errorf("%d keys, want none for a payment that was refunded before", n)
	}
	seller.report(t, refund("part", 100)).want(t, http.StatusNoContent, "")
	seller.sell(t, paid("part"))
	seller.wantActive(t, "2")
}

// E14-REQ-07: somebody who pays early loses nothing of the first year.
func TestExtendALicense(t *testing.T) {
	t.Parallel()
	seller := startSeller(t)
	firstKey, id := seller.sell(t, paid("year-1"))
	renewal := func(payment string) billing.FakeReport {
		r := paid(payment)
		r.Payment.License, r.Payment.Name, r.Payment.Email = id, "Accounting", "accounting@acme.example"
		return r
	}
	secondKey, sameID := seller.sell(t, renewal("year-2"))
	if sameID != id {
		t.Fatalf("the license is now %s, not %s", sameID, id)
	}
	if n := seller.count(t, `SELECT count(*) FROM sales_keys a JOIN sales_keys b ON b.license_id = a.license_id AND b.starts_at = a.ends_at
		WHERE (b.ends_at AT TIME ZONE 'UTC') = (a.ends_at AT TIME ZONE 'UTC') + interval '1 year'`); n != 1 {
		t.Error("the new key does not begin at the old end")
	}
	_, rafi := startWithWorkspace(t)
	rafi.saveLicense(firstKey).want(t, http.StatusOK, "")
	saved := rafi.saveLicense(secondKey).want(t, http.StatusOK, "").body
	if saved["id"] != id || saved["holder"] != "Acme Inc." || !strings.HasPrefix(saved["valid_until"].(string), time.Now().UTC().AddDate(1, 0, 0).AddDate(1, 0, 0).Format(time.DateOnly)) {
		t.Errorf("the extended license is %v", saved)
	}
	seller.wantActive(t, "1")

	// Without the second year, the first one still counts, and the next payment follows it.
	end := func() string {
		t.Helper()
		found := regexp.MustCompile(`(?m)^active +\d+ \w+ (\d+) `).FindStringSubmatch(seller.wantActive(t, "1"))
		if found == nil {
			t.Fatal("no active license")
		}
		return found[1]
	}
	year := func(n int) string { return time.Now().UTC().AddDate(n, 0, 0).Format("2006") }
	if end() != year(2) {
		t.Errorf("the license ends in %s", end())
	}
	seller.report(t, refund("year-2", 49900)).want(t, http.StatusNoContent, "")
	if end() != year(1) {
		t.Errorf("the license ends in %s after the refund of the second year", end())
	}

	// Two payments at once add up.
	seller.report(t, renewal("a")).want(t, http.StatusNoContent, "")
	seller.report(t, renewal("b")).want(t, http.StatusNoContent, "")
	seller.exec(t, "DELETE FROM river_job WHERE state = 'completed'")
	seller.work(t, &fakeMailer{}, "sales.license_key")
	if end() != year(3) {
		t.Errorf("the license ends in %s after two more years", end())
	}

	// Paid late, the year begins now.
	seller.exec(t, "UPDATE sales_keys SET starts_at = starts_at - interval '9 years', ends_at = ends_at - interval '9 years'")
	seller.wantActive(t, "0")
	seller.exec(t, "DELETE FROM river_job")
	seller.sell(t, renewal("late"))
	if end() != year(1) {
		t.Errorf("the license ends in %s after a late payment", end())
	}
}

// E14-REQ-09: the buyer already has the key for both years, so the owner has to know.
func TestRefundOfAnExtendedYear(t *testing.T) {
	t.Parallel()
	seller := startSeller(t)
	_, id := seller.sell(t, paid("year-1"))
	second := paid("year-2")
	second.Payment.License = id
	seller.sell(t, second)
	seller.report(t, refund("year-1", 49900)).want(t, http.StatusNoContent, "")
	until := seller.text(t, "SELECT to_char(max(ends_at) AT TIME ZONE 'UTC', 'FMDD Mon YYYY') FROM sales_keys")
	if out := seller.wantActive(t, "1"); !strings.Contains(out, "- year-1 at fake") || !strings.Contains(out, "the license "+id+" had been extended and still goes on until "+until) {
		t.Errorf("the list does not say that the license goes on until %s:\n%s", until, out)
	}
	// With the second year paid back, too, nothing is left to look at.
	seller.report(t, refund("year-2", 49900)).want(t, http.StatusNoContent, "")
	if out := seller.wantActive(t, "0"); strings.Contains(out, "Payments to look at") {
		t.Errorf("after both refunds:\n%s", out)
	}
	// Whoever then pays again gets a year from now, which has nothing to do with the refunds.
	third := paid("year-3")
	third.Payment.License = id
	seller.exec(t, "DELETE FROM river_job")
	seller.sell(t, third)
	if out := seller.wantActive(t, "1"); strings.Contains(out, "Payments to look at") {
		t.Errorf("after paying again:\n%s", out)
	}
}

// AD-4: once per change, without an actor.
func TestSalesAreRecorded(t *testing.T) {
	t.Parallel()
	seller := startSeller(t)
	seller.sell(t, paid("p1"))
	again := paid("p1")
	again.ID = "another-report"
	for _, r := range []billing.FakeReport{paid("p1"), again, refund("p1", 200), refund("p1", 100), refund("p1", 49900)} {
		seller.report(t, r).want(t, http.StatusNoContent, "")
	}
	got := seller.text(t, `SELECT string_agg(type || ' ' || n, ', ' ORDER BY type) FROM
		(SELECT type, count(*) AS n FROM instance_events WHERE actor_id IS NULL GROUP BY type) e`)
	if got != "instance.license_key_made 1, instance.payment_received 1, instance.payment_refunded 2" {
		t.Errorf("recorded %s", got)
	}
}

// stoppingMailer sends the email just before the process is told to stop.
type stoppingMailer struct {
	fakeMailer
	stop context.CancelFunc
}

func (m *stoppingMailer) Send(ctx context.Context, message mail.Message) error {
	defer m.stop()
	return m.fakeMailer.Send(ctx, message)
}

// E14-REQ-07: an email that is out is noted, even if there is no time for anything else.
func TestShutdownAfterTheEmail(t *testing.T) {
	t.Parallel()
	seller := startSeller(t)
	_, id := seller.sell(t, paid("p1"))
	seller.exec(t, "UPDATE sales_keys SET emailed_at = NULL")
	command, _, err := sales.ParseCommand([]string{"resend", id}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	if err := command.Run(ctx, seller.app.paid.(eeParts).sales, &stoppingMailer{stop: stop}, io.Discard, io.Discard); err != nil {
		t.Error(err)
	}
	if n := seller.count(t, "SELECT count(*) FROM sales_keys WHERE emailed_at IS NOT NULL"); n != 1 {
		t.Error("the email is out, but nobody knows")
	}
}

// E14-REQ-10
func TestListAndResend(t *testing.T) {
	t.Parallel()
	seller := startSeller(t)
	if out := seller.wantActive(t, "0"); strings.Contains(out, "HOLDER") || !strings.Contains(out, "licenses.jsonl") {
		t.Errorf("an empty list has a table:\n%s", out)
	}
	formula := paid("p1")
	formula.Payment.Name = "=1+1\nLtd\u202e"
	key, id := seller.sell(t, formula)
	seller.sell(t, paid("p2"))
	seller.exec(t, "UPDATE sales_keys SET starts_at = now() - interval '2 days', ends_at = now() - interval '1 day' WHERE license_id <> $1", id)
	out := seller.wantActive(t, "1")
	for _, want := range []string{`(?m)^active +\d+ \w+ \d+ +=1\+1 Ltd +buyer@acme\.example +` + id + `$`, `(?m)^ended +.*Acme Inc\.`} {
		if !regexp.MustCompile(want).MatchString(out) {
			t.Errorf("the list has no line %s:\n%s", want, out)
		}
	}

	out, words, err := seller.license(t, nil, "list", "-csv")
	if err != nil || !strings.HasPrefix(words, "Active licenses: 1\n") || !strings.Contains(words, "licenses.jsonl") || strings.Contains(out, "jsonl") {
		t.Errorf("list -csv: %v, and said %q", err, words)
	}
	rows, err := csv.NewReader(strings.NewReader(strings.TrimPrefix(out, "\uFEFF"))).ReadAll()
	if err != nil || len(rows) != 3 || strings.Join(rows[0], ",") != "license_id,holder,buyer_email,state,valid_until" {
		t.Fatalf("the CSV file is %q (%v)", rows, err)
	}
	if last := rows[2]; last[0] != id || last[1] != "'=1+1 Ltd" || last[2] != "buyer@acme.example" || last[3] != "active" || !strings.HasPrefix(last[4], time.Now().UTC().AddDate(1, 0, 0).Format("2006-01-")) {
		t.Errorf("the CSV file has %q", last)
	}

	m := &fakeMailer{}
	if _, words, err = seller.license(t, m, "resend", id); err != nil || !strings.Contains(words, "buyer@acme.example") {
		t.Fatalf("resend: %v, and said %q", err, words)
	}
	if len(m.sent) != 1 || m.sent[0].To != "buyer@acme.example" || keyIn(t, m.sent[0].Text) != key || m.sent[0].ID != "" {
		t.Errorf("sent %+v", m.sent)
	}
	if n := seller.count(t, "SELECT count(*) FROM sales_keys"); n != 2 {
		t.Errorf("sending a key again made another one: %d", n)
	}
	m.failures = 1
	for _, args := range [][]string{{"resend", id}, {"resend", "019b5a3e-0000-7000-8000-000000000000"}, {"resend", "nonsense"}, {"resend"}, {"resend", id, id}, {"list", "all"}} {
		if _, _, err := seller.license(t, m, args...); err == nil {
			t.Errorf("%v succeeded", args)
		}
	}
}

// The owner learns of a key that does not reach its buyer.
func TestListNamesKeysThatWereNotSent(t *testing.T) {
	t.Parallel()
	seller := startSeller(t)
	seller.report(t, paid("p1")).want(t, http.StatusNoContent, "")
	if out := seller.wantActive(t, "0"); strings.Contains(out, "p1") {
		t.Errorf("a payment that has just arrived is no problem:\n%s", out)
	}
	seller.exec(t, "UPDATE sales_orders SET created_at = now() - interval '1 hour'")
	if out := seller.wantActive(t, "0"); !strings.Contains(out, "is not made yet") {
		t.Errorf("the list does not mention the missing key:\n%s", out)
	}
	worker := seller.startWorker(t, &fakeMailer{failures: 1 << 20})
	for deadline := time.Now().Add(30 * time.Second); seller.count(t, "SELECT count(*) FROM sales_keys") == 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("no key was made")
		}
	}
	if err := worker.StopAndCancel(context.Background()); err != nil {
		t.Fatal(err)
	}
	seller.exec(t, "UPDATE sales_keys SET created_at = now() - interval '1 hour'")
	if out := seller.wantActive(t, "1"); !strings.Contains(out, "could not be sent yet") {
		t.Errorf("the list does not mention the email:\n%s", out)
	}
	// Sending it by hand settles it, also for the job that still tries.
	m := &fakeMailer{}
	if _, _, err := seller.license(t, m, "resend", seller.text(t, "SELECT id::text FROM sales_licenses")); err != nil {
		t.Fatal(err)
	}
	seller.exec(t, "UPDATE river_job SET state = 'available', scheduled_at = now() WHERE kind = 'sales.license_email'")
	seller.work(t, m, "sales.license_email")
	if out := seller.wantActive(t, "1"); len(m.sent) != 1 || strings.Contains(out, "p1") {
		t.Errorf("%d emails, and the list says:\n%s", len(m.sent), out)
	}
}

// Without the sales mode, there is no such address, and nobody looks at the private key.
func TestSalesModeIsOffByDefault(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"", "false"} {
		env := salesEnv(t)
		env["PACETION_SALES"], env["PACETION_SALES_PRIVATE_KEY_FILE"] = mode, "/does/not/exist"
		i := start(t, func(cfg *config.App) { cfg.Getenv = func(name string) string { return env[name] } })
		want := i.client(t).post("/api/v1/nothing", object{}).want(t, http.StatusNotFound, "not_found").body["detail"]
		if got := i.report(t, paid("p1")).want(t, http.StatusNotFound, "not_found").body["detail"]; got != want {
			t.Errorf("the answer is %v, and for an address that does not exist %v", got, want)
		}
		i.client(t).get(reportsPath).want(t, http.StatusNotFound, "not_found")
		i.wantNoSales(t)
		i.wantActive(t, "0")
	}
}

// A sales mode that cannot work says why at the start, not when somebody has paid.
func TestSalesModeRefusesToStart(t *testing.T) {
	t.Parallel()
	i := start(t, withSMTP)
	readable := filepath.Join(t.TempDir(), "readable.pem")
	if err := os.WriteFile(readable, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	unknown := filepath.Join(t.TempDir(), "unknown.pem")
	if err := run(t.Context(), []string{"license", "keygen", "-private-key", unknown}, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct{ variable, value, words string }{
		"nothing chosen":   {"PACETION_SALES_PROVIDER", "", "no payment provider is configured"},
		"unknown provider": {"PACETION_SALES_PROVIDER", "nobody", `no payment provider "nobody"`},
		"no secret":        {"PACETION_SALES_WEBHOOK_SECRET", "", "PACETION_SALES_WEBHOOK_SECRET is missing"},
		"no price":         {"PACETION_SALES_PRICE", "499.00", "PACETION_SALES_PRICE must be"},
		"free":             {"PACETION_SALES_PRICE", "0", "PACETION_SALES_PRICE must be"},
		"no currency":      {"PACETION_SALES_CURRENCY", "€", "PACETION_SALES_CURRENCY must be"},
		"nonsense":         {"PACETION_SALES", "maybe", "PACETION_SALES must be true or false"},
		"no private key":   {"PACETION_SALES_PRIVATE_KEY_FILE", "/does/not/exist", "no such file"},
		"readable key":     {"PACETION_SALES_PRIVATE_KEY_FILE", readable, "other users can read"},
		"another key":      {"PACETION_SALES_PRIVATE_KEY_FILE", unknown, "officialKeys"},
	} {
		env := salesEnv(t)
		env[tc.variable] = tc.value
		cfg := i.app.cfg
		cfg.Getenv = func(name string) string { return env[name] }
		if a, err := newApp(t.Context(), cfg, slog.New(slog.DiscardHandler), true); err == nil {
			a.close()
			t.Errorf("%s: it started", name)
		} else if !strings.Contains(err.Error(), tc.words) || strings.Contains(err.Error(), webhookSecret) {
			t.Errorf("%s: %v", name, err)
		}
	}
	env, cfg := salesEnv(t), i.app.cfg
	cfg.SMTP, cfg.Getenv = nil, func(name string) string { return env[name] }
	if _, err := newApp(t.Context(), cfg, slog.New(slog.DiscardHandler), true); err == nil || !strings.Contains(err.Error(), "PACETION_SMTP_URL") {
		t.Errorf("without a mail server: %v", err)
	}
}
