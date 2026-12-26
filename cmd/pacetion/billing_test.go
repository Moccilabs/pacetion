//go:build ee && devkeys

package main

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Moccilabs/pacetion/ee/billing"
	"github.com/Moccilabs/pacetion/ee/billing/fakeprovider"
	"github.com/Moccilabs/pacetion/internal/platform/config"
)

const (
	billingPath = acme + "/billing"
	reports     = "/api/v1/billing/reports"
	// asking counts the jobs that ask the payment provider.
	asking = "SELECT count(*) FROM river_job WHERE queue = 'billing' AND state NOT IN ('completed', 'scheduled')"

	freePlan = "  - id: free\n    name: Free\n    price: 0\n    limits: {seats: 4, projects: 2, storage: 1 MB}\n"
	proPlan  = "  - id: pro\n    name: Pro\n    price: 800\n    product: prod_pro\n    popular: true\n    limits: {seats: unlimited, projects: unlimited, storage: 1 GB}\n    features: [integrations]\n"
	business = "  - id: business\n    name: Business\n    price: 1600\n    billed: yearly\n    product: prod_business\n    limits: {seats: unlimited, projects: unlimited, storage: unlimited}\n    features: [integrations, audit_log]\n"
)

// paying is a cloud with plans, and the payment provider that it belongs to.
type paying struct {
	cloud
	pay  *fakeprovider.Provider
	rafi *client // who owns acme
	lost *bool   // whether no report arrives
}

func plansFile(t *testing.T, plans ...string) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "plans.yaml")
	if err := os.WriteFile(file, []byte("currency: USD\nplans:\n"+strings.Join(plans, "")), 0o600); err != nil {
		t.Fatal(err)
	}
	return file
}

func billingMode(file, provider string) func(*config.App) {
	env := map[string]string{
		"PACETION_CLOUD_PLANS_FILE": file, "PACETION_BILLING_PROVIDER": "fake", "PACETION_BILLING_API_URL": provider,
		"PACETION_BILLING_SECRET_KEY": fakeprovider.SecretKey, "PACETION_BILLING_WEBHOOK_SECRET": fakeprovider.WebhookSecret,
	}
	return func(cfg *config.App) { cfg.Getenv = func(name string) string { return env[name] } }
}

func startPaying(t *testing.T, plans ...string) paying {
	t.Helper()
	if len(plans) == 0 {
		plans = []string{freePlan, proPlan, business}
	}
	server := httptest.NewUnstartedServer(nil)
	pay := fakeprovider.New("http://"+server.Listener.Addr().String(), map[string]int64{"prod_pro": 800, "prod_business": 1600}, nil)
	server.Config.Handler = pay.Handler()
	server.Start()
	t.Cleanup(server.Close)
	fake := newClerk(t)
	i := start(t, cloudMode(fake), billingMode(plansFile(t, plans...), pay.URL))
	p := paying{cloud: cloud{i, fake}, pay: pay, lost: new(bool)}
	deliver := fakeprovider.Deliver(i.url+reports, http.DefaultClient)
	pay.Send = func(header http.Header, body []byte) {
		if !*p.lost {
			deliver(header, body)
		}
	}
	p.rafi, _ = p.signUp(t, "rafi@acme.com")
	p.rafi.post("/api/v1/workspaces", object{"name": "Acme", "slug": "acme"}).want(t, http.StatusCreated, "")
	return p
}

// join adds somebody to acme.
func (p paying) join(t *testing.T, email, role string) *client {
	t.Helper()
	c, _ := p.signUp(t, email)
	c.accept(tokenOf(t, p.rafi.invite(email, role)["url"])).want(t, http.StatusOK, "")
	return c
}

func (p paying) customer(t *testing.T) string {
	t.Helper()
	id, ok := p.pay.Find("Acme")
	if !ok {
		t.Fatal("the provider does not know Acme")
	}
	return id
}

// subscribe pays for a plan on the page of the provider, and waits until Pacetion has asked about it.
func (p paying) subscribe(t *testing.T, plan string) {
	t.Helper()
	address := p.rafi.post(billingPath+"/checkout", object{"plan": plan}).want(t, http.StatusOK, "").body["url"].(string)
	p.press(t, address, "pay")
	p.waitUntil(t, asking, 0)
}

// press uses a button on a page of the provider, and returns where people get to.
func (p paying) press(t *testing.T, address, button string) string {
	t.Helper()
	browser := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	r, err := browser.PostForm(address, url.Values{"do": {button}})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	if r.StatusCode != http.StatusSeeOther {
		t.Fatalf("the page answers %d to %s", r.StatusCode, button)
	}
	return r.Header.Get("Location")
}

func (p paying) report(t *testing.T, id, kind, customer string) response {
	t.Helper()
	header, body := fakeprovider.Report(id, kind, customer)
	return p.send(t, header, body)
}

func (p paying) send(t *testing.T, header http.Header, body []byte) response {
	t.Helper()
	request, err := http.NewRequestWithContext(t.Context(), http.MethodPost, p.url+reports, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	request.Header = header
	return p.client(t).send(request)
}

// has checks the plan of acme, its state, and the plan that it waits for.
func (p paying) has(t *testing.T, plan, state, waitsFor string) map[string]any {
	t.Helper()
	body := p.rafi.get(billingPath).want(t, http.StatusOK, "").body
	waiting := ""
	if w, ok := body["waiting"].(map[string]any); ok {
		waiting = w["plan"].(string)
	}
	if got := body["plan"].(map[string]any)["id"]; got != plan || body["state"] != state || waiting != waitsFor {
		t.Fatalf("the plan is %v %v and waits for %q, want %s %s %q", got, body["state"], waiting, plan, state, waitsFor)
	}
	return body
}

// usageOf returns what acme uses of what it may, such as "seats 1/4".
func usageOf(body map[string]any) string {
	var list []string
	for _, u := range body["usage"].([]any) {
		u := u.(map[string]any)
		most := "unlimited"
		if m, limited := u["max"]; limited {
			most = fmt.Sprint(m)
		}
		list = append(list, fmt.Sprintf("%s %v/%s", u["kind"], u["used"], most))
	}
	return strings.Join(list, ", ")
}

// wantLimit checks that a plan refuses something, and that the answer says which.
func (r response) wantLimit(t *testing.T, kind string, most, used float64) {
	t.Helper()
	r.want(t, http.StatusForbidden, "plan_limit")
	limit, _ := r.body["limit"].(map[string]any)
	if limit["kind"] != kind || limit["max"] != most || limit["used"] != used || limit["plan"] != "Free" || !strings.Contains(r.raw, "The Free plan has no room") {
		t.Errorf("the answer explains %s", r.raw)
	}
}

// E17-REQ-05: owners see the plan, others get 403, strangers and other installations 404.
func TestBillingIsForOwners(t *testing.T) {
	t.Parallel()
	p := startPaying(t)
	p.join(t, "ben@agency.co", "guest")
	p.rafi.createProject("ENG")
	p.rafi.attach(p.rafi.createItem("ENG", "Look at this"), "a.txt", "12345").want(t, http.StatusCreated, "")
	body := p.has(t, "free", "free", "")
	if got := usageOf(body); got != "seats 1/4, projects 1/2, storage 5/1.048576e+06" {
		t.Errorf("usage = %s", got)
	}
	plans := body["plans"].([]any)
	pro := plans[1].(map[string]any)
	if len(plans) != 3 || pro["name"] != "Pro" || pro["price"] != 800.0 || pro["currency"] != "USD" || pro["popular"] != true || fmt.Sprint(pro["features"]) != "[integrations]" || body["can_pay"] != true {
		t.Errorf("plans = %v", plans)
	}
	instance := p.rafi.get("/api/v1/instance").want(t, http.StatusOK, "").raw
	if !strings.Contains(instance, `"billing"`) || !strings.Contains(instance, `"audit_log"`) {
		t.Errorf("the web app does not learn that there are plans: %s", instance)
	}
	if n := len(p.rafi.get(billingPath+"/invoices").want(t, http.StatusOK, "").items(t)); n != 0 {
		t.Errorf("%d invoices before the first payment", n)
	}

	priya := p.join(t, "priya@acme.com", "admin")
	eve, _ := p.signUp(t, "eve@beta.com")
	requests := []struct{ method, path string }{
		{"GET", ""}, {"POST", "/checkout"}, {"DELETE", "/checkout"}, {"POST", "/portal"}, {"GET", "/invoices"}, {"GET", "/invoices/all"}, {"GET", "/invoices/in_1/file"},
	}
	own := startTeam(t)
	for _, r := range requests {
		var in any
		if r.path == "/checkout" && r.method == "POST" {
			in = object{"plan": "pro"}
		}
		priya.do(r.method, billingPath+r.path, in).want(t, http.StatusForbidden, "forbidden")
		eve.do(r.method, billingPath+r.path, in).want(t, http.StatusNotFound, "not_found")
		own.rafi.do(r.method, billingPath+r.path, in).want(t, http.StatusNotFound, "not_found")
	}
	if raw := own.rafi.get("/api/v1/instance").raw; strings.Contains(raw, "billing") {
		t.Errorf("an installation of one's own has plans: %s", raw)
	}
	own.rafi.post(reports, object{}).want(t, http.StatusNotFound, "not_found")
}

// E17-REQ-05: with mistakes in the file, the cloud does not start.
func TestWrongPlansStopTheStart(t *testing.T) {
	t.Parallel()
	i := startCloud(t)
	cfg := i.app.cfg
	billingMode(plansFile(t, freePlan, strings.Replace(proPlan, "integrations", "teleport", 1)), "http://127.0.0.1:1")(&cfg)
	_, err := newApp(t.Context(), cfg, slog.New(slog.DiscardHandler), false)
	if err == nil || !strings.Contains(err.Error(), `plans.yaml, line 13: there is no feature "teleport"`) {
		t.Errorf("err = %v", err)
	}
	// Without the file, there are no plans and no limits.
	maya, _ := i.signUp(t, "maya@acme.com")
	maya.post("/api/v1/workspaces", object{"name": "Acme", "slug": "acme"}).want(t, http.StatusCreated, "")
	for _, path := range []string{billingPath, auditLog} {
		maya.get(path).want(t, http.StatusNotFound, "not_found")
	}
	for n := range 5 {
		maya.createProject(fmt.Sprintf("P%d", n+1))
	}
}

// E17-REQ-06: nothing changes before the provider reports the payment, and nobody has to help then.
func TestUpgrade(t *testing.T) {
	t.Parallel()
	p := startPaying(t)
	p.startWorker(t, nil)
	checkout := func(plan string) string {
		t.Helper()
		return p.rafi.post(billingPath+"/checkout", object{"plan": plan}).want(t, http.StatusOK, "").body["url"].(string)
	}
	p.rafi.post(billingPath+"/checkout", object{"plan": "gold"}).want(t, http.StatusUnprocessableEntity, "validation_failed")
	p.rafi.post(billingPath+"/checkout", object{"plan": "free"}).want(t, http.StatusConflict, "plan_current")

	// Somebody goes there and comes back without paying.
	back := p.press(t, checkout("pro"), "cancel")
	if !strings.HasSuffix(back, "/acme/settings/billing?checkout=back") {
		t.Errorf("without paying, people get to %s", back)
	}
	p.has(t, "free", "free", "pro")
	p.rafi.do(http.MethodDelete, billingPath+"/checkout", nil).want(t, http.StatusNoContent, "")
	p.has(t, "free", "free", "")

	// The report takes its time.
	*p.lost = true
	events := p.rafi.follow()
	if back := p.press(t, checkout("pro"), "pay"); !strings.HasSuffix(back, "/acme/settings/billing?checkout=done") {
		t.Errorf("after paying, people get to %s", back)
	}
	p.has(t, "free", "free", "pro")
	p.report(t, "evt_paid", "subscription.created", p.customer(t)).want(t, http.StatusNoContent, "")
	p.waitUntil(t, asking, 0)
	body := p.has(t, "pro", "active", "")
	if got := usageOf(body); got != "seats 1/unlimited, projects 0/unlimited, storage 0/1.073741824e+09" {
		t.Errorf("usage = %s", got)
	}
	payment, _ := json.Marshal(body["payment"])
	if !strings.Contains(string(payment), `"last4":"4242"`) || !strings.Contains(string(payment), `"billing_email":"rafi@acme.com"`) {
		t.Errorf("payment = %s", payment)
	}
	p.wantEvent(t, "billing.changed", p.text(t, "SELECT id FROM workspaces"))
	for m := range events {
		if strings.Contains(fmt.Sprint(m), "billing.changed") {
			break // the page changes by itself
		}
	}
	p.rafi.post(billingPath+"/checkout", object{"plan": "pro"}).want(t, http.StatusConflict, "plan_current")

	// From one plan to another one, on a page about the subscription that is there.
	*p.lost = false
	page := checkout("business")
	p.has(t, "pro", "active", "business")
	p.press(t, page, "change")
	p.waitUntil(t, asking, 0)
	p.has(t, "business", "active", "")
	if n := p.count(t, "SELECT count(*) FROM cloud_subscriptions"); n != 1 {
		t.Errorf("%d subscriptions", n)
	}

	// Back to nothing: what is paid goes on.
	p.press(t, checkout("free"), "later")
	p.waitUntil(t, asking, 0)
	if body := p.has(t, "business", "cancelled", ""); body["ends_at"] == nil || body["renews_at"] != nil {
		t.Errorf("a cancelled subscription is %v", body)
	}
	if err := p.pay.End(p.customer(t)); err != nil {
		t.Fatal(err)
	}
	p.waitUntil(t, asking, 0)
	p.has(t, "free", "ended", "")

	// The invoices come from the provider.
	list := p.rafi.get(billingPath+"/invoices?limit=1").want(t, http.StatusOK, "")
	first := list.items(t)
	if len(first) != 1 || first[0]["amount"] != 1600.0 || first[0]["status"] != "paid" || list.body["next_cursor"] == nil {
		t.Errorf("invoices = %s", list.raw)
	}
	rest := p.rafi.get(billingPath+"/invoices?cursor="+list.body["next_cursor"].(string)).want(t, http.StatusOK, "").items(t)
	if len(rest) != 1 || rest[0]["amount"] != 800.0 {
		t.Errorf("the next page has %v", rest)
	}
	file := p.rafi.get(billingPath+"/invoices/"+first[0]["id"].(string)+"/file").want(t, http.StatusOK, "")
	if !strings.HasPrefix(file.raw, "%PDF-") || !strings.Contains(file.header.Get("Content-Disposition"), "attachment") {
		t.Errorf("the invoice is %q %v", file.raw, file.header)
	}
	p.rafi.get(billingPath+"/invoices/in_999/file").want(t, http.StatusNotFound, "not_found")
	if files := unzip(t, p.rafi.get(billingPath+"/invoices/all").want(t, http.StatusOK, "").raw); len(files) != 2 {
		t.Errorf("all invoices are %v", files)
	}
	// The provider has the secrets.
	p.wantStoredNowhere(t, fakeprovider.SecretKey, fakeprovider.WebhookSecret)
}

// While the provider is away, nothing changes and everything else works.
func TestProviderIsDown(t *testing.T) {
	t.Parallel()
	p := startPaying(t)
	p.startWorker(t, nil)
	p.pay.SetDown(true)
	p.rafi.post(billingPath+"/checkout", object{"plan": "pro"}).want(t, http.StatusServiceUnavailable, "billing_unavailable")
	p.rafi.post(billingPath+"/portal", nil).want(t, http.StatusServiceUnavailable, "billing_unavailable")
	p.has(t, "free", "free", "")
	p.pay.SetDown(false)
	p.subscribe(t, "pro")
	p.pay.SetDown(true)
	p.has(t, "pro", "active", "")
	p.rafi.get(billingPath+"/invoices").want(t, http.StatusServiceUnavailable, "billing_unavailable")
	for n := range 3 {
		p.rafi.createProject(fmt.Sprintf("P%d", n+1)) // more than for free
	}
	p.pay.SetDown(false)
	if address := p.rafi.post(billingPath+"/portal", nil).want(t, http.StatusOK, "").body["url"].(string); p.press(t, address, "back") != p.app.cfg.BaseURL.String()+"/acme/settings/billing" {
		t.Error("the page of the provider does not lead back")
	}
}

// E17-REQ-07, INV-4: ten people take the last seat, and one gets it.
func TestTheLastSeat(t *testing.T) {
	t.Parallel()
	p := startPaying(t)
	p.join(t, "maya@acme.com", "member")
	p.rafi.invite("jon@acme.com", "member")
	for n := range 3 {
		p.rafi.invite(fmt.Sprintf("guest%d@agency.co", n), "guest") // they take none
	}
	var wg sync.WaitGroup
	results := make([]response, 10)
	for n := range results {
		wg.Go(func() {
			results[n] = p.rafi.post(acme+"/invites", invitesBody(fmt.Sprintf("new%d@acme.com", n), "member"))
		})
	}
	wg.Wait()
	created := 0
	for _, r := range results {
		if r.status == http.StatusCreated {
			created++
			continue
		}
		r.wantLimit(t, "seats", 4, 4)
	}
	if created != 1 {
		t.Errorf("%d of ten got the last seat", created)
	}
	if n := p.count(t, "SELECT count(*) FROM invites WHERE role <> 'guest'"); n != 2 {
		t.Errorf("%d open invites", n)
	}
}

// E17-REQ-07: ten people hold the join link for the last seat.
func TestTheLastSeatByLink(t *testing.T) {
	t.Parallel()
	p := startPaying(t)
	p.join(t, "maya@acme.com", "member")
	p.join(t, "jon@acme.com", "member")
	token := p.rafi.joinToken()
	var people []*client
	for n := range 10 {
		c, _ := p.signUp(t, fmt.Sprintf("new%d@acme.com", n))
		people = append(people, c)
	}
	results := make([]response, len(people))
	var wg sync.WaitGroup
	for n, c := range people {
		wg.Go(func() { results[n] = c.accept(token) })
	}
	wg.Wait()
	joined := 0
	for _, r := range results {
		if r.status == http.StatusOK {
			joined++
			continue
		}
		r.wantLimit(t, "seats", 4, 4)
	}
	if members := p.count(t, "SELECT count(*) FROM memberships"); joined != 1 || members != 4 {
		t.Errorf("%d joined, and there are %d members", joined, members)
	}
}

// E17-REQ-07: every way to add a member counts.
func TestEveryWayToASeat(t *testing.T) {
	t.Parallel()
	p := startPaying(t)
	maya, _ := p.signUp(t, "maya@acme.com")
	invite := p.rafi.invite("maya@acme.com", "member")
	p.rafi.invite("jon@acme.com", "member")
	late := p.rafi.invite("late@acme.com", "member")
	ben := p.join(t, "ben@agency.co", "guest")
	// The seat is hers since the invite, so the plan does not stop her now.
	p.rafi.post(acme+"/invites", invitesBody("one@acme.com", "member")).wantLimit(t, "seats", 4, 4)
	p.rafi.post(acme+"/invites", invitesBody("jon@acme.com", "admin")).want(t, http.StatusCreated, "") // instead of the one from before
	maya.accept(tokenOf(t, invite["url"])).want(t, http.StatusOK, "")

	p.rafi.setRole(p.rafi.member("ben@agency.co"), "member").wantLimit(t, "seats", 4, 4)
	p.rafi.post(acme+"/transfer", object{"user_id": p.rafi.member("ben@agency.co")["user_id"]}).wantLimit(t, "seats", 4, 4)
	if role := p.roleOf(t, "ben@agency.co"); role != "guest" {
		t.Errorf("Ben is %s", role)
	}
	p.rafi.setRole(p.rafi.member("maya@acme.com"), "admin").want(t, http.StatusNoContent, "")

	// An invite that has expired takes no seat, until somebody renews it.
	p.exec(t, "UPDATE invites SET expires_at = now() WHERE id = $1", late["id"])
	p.rafi.invite("one@acme.com", "member")
	p.rafi.post(acme+"/invites/"+late["id"].(string)+"/renew", nil).wantLimit(t, "seats", 4, 4)
	if n := p.count(t, "SELECT count(*) FROM invites WHERE id = $1", late["id"]); n != 1 {
		t.Error("the refused renewal deleted the invite")
	}
	p.rafi.post(acme+"/invites", invitesBody("two@agency.co", "guest")).want(t, http.StatusCreated, "")
	ben.get(acme).want(t, http.StatusOK, "")

	// With a seat that is free again, it works.
	p.rafi.remove(p.rafi.member("maya@acme.com")).want(t, http.StatusNoContent, "")
	p.rafi.post(acme+"/invites/"+late["id"].(string)+"/renew", nil).want(t, http.StatusCreated, "")
}

// E17-REQ-07: projects have a limit, those in the archive do not count, and work goes on.
func TestProjectLimit(t *testing.T) {
	t.Parallel()
	p := startPaying(t)
	p.rafi.createProject("OLD")
	p.rafi.post(projects+"/OLD/archive", nil).want(t, http.StatusNoContent, "")
	p.rafi.createProject("ENG")
	results := make([]response, 5)
	var wg sync.WaitGroup
	for n := range results {
		wg.Go(func() {
			results[n] = p.rafi.post(projects, object{"name": "Next", "identifier": fmt.Sprintf("N%d", n+1)})
		})
	}
	wg.Wait()
	created := 0
	for _, r := range results {
		if r.status == http.StatusCreated {
			created++
			continue
		}
		r.wantLimit(t, "projects", 2, 2)
	}
	if created != 1 {
		t.Errorf("%d of five got the last place", created)
	}
	p.rafi.post(projects+"/OLD/restore", nil).wantLimit(t, "projects", 2, 2)
	if n := p.count(t, "SELECT count(*) FROM projects WHERE archived_at IS NOT NULL"); n != 1 {
		t.Error("the refused project came back")
	}
	p.rafi.createItem("ENG", "Still works")
	p.rafi.post(projects+"/ENG/archive", nil).want(t, http.StatusNoContent, "")
	p.rafi.post(projects+"/OLD/restore", nil).want(t, http.StatusOK, "")
}

// E17-REQ-07: the size of all files has a limit. Deleting makes room again, and a new logo is no new
// file.
func TestStorageLimit(t *testing.T) {
	t.Parallel()
	p := startPaying(t)
	p.rafi.createProject("ENG")
	item := p.rafi.createItem("ENG", "Files")
	half := strings.Repeat("x", 1<<19)
	first := p.rafi.attach(item, "a.bin", half).want(t, http.StatusCreated, "").body
	var wg sync.WaitGroup
	results := make([]response, 4)
	for n := range results {
		wg.Go(func() { results[n] = p.rafi.attach(item, fmt.Sprintf("b%d.bin", n), half) })
	}
	wg.Wait()
	created := 0
	for _, r := range results {
		if r.status == http.StatusCreated {
			created++
			continue
		}
		r.wantLimit(t, "storage", 1<<20, 1<<20)
	}
	if created != 1 {
		t.Errorf("%d of four got the last place", created)
	}
	sum := func() int { return p.count(t, "SELECT sum(amount) FROM workspace_usage WHERE kind = 'storage'") }
	files := func() int { return p.count(t, "SELECT sum(size) FROM files") }
	if sum() != 1<<20 || files() != sum() {
		t.Errorf("the sum is %d, and the files have %d", sum(), files())
	}
	p.rafi.sendFile(http.MethodPost, attachPath(item, "c.bin")+"&draft=true", strings.NewReader("x")).wantLimit(t, "storage", 1<<20, 1<<20)
	p.startWorker(t, nil) // it deletes what was uploaded and then refused
	wantStored(t, p.onDisk, 2)

	// The logo takes the place of another one, or of none. That is a setting.
	logo := p.rafi.sendFile(http.MethodPut, acme+"/logo?version="+fmt.Sprint(p.rafi.get(acme).body["version"]), bytes.NewReader(pngOf(20, 20)))
	if logo.status >= 300 {
		t.Errorf("a logo gets %d %s", logo.status, logo.raw)
	}
	if sum() <= 1<<20 || files() != sum() {
		t.Errorf("with a logo, the sum is %d, and the files have %d", sum(), files())
	}
	p.rafi.download(first).want(t, http.StatusOK, "")
	p.rafi.do(http.MethodDelete, attachmentPath(first), nil).want(t, http.StatusNoContent, "")
	if files() != sum() {
		t.Errorf("after deleting, the sum is %d, and the files have %d", sum(), files())
	}
	p.rafi.attach(item, "c.bin", "small").want(t, http.StatusCreated, "")
}

// E17-REQ-07: a feature that the plan leaves out.
func TestPaidFeaturesOfPlans(t *testing.T) {
	t.Parallel()
	p := startPaying(t)
	p.startWorker(t, nil)
	p.waitUntil(t, "SELECT count(*) FROM audit_recording", 1)
	p.rafi.get(auditLog).want(t, http.StatusForbidden, "plan_feature")
	refused := p.rafi.do(http.MethodPut, acme+"/integrations/github", nil).want(t, http.StatusForbidden, "plan_feature")
	if !strings.Contains(refused.raw, "another plan") {
		t.Errorf("the answer names no way out: %s", refused.raw)
	}
	if n := p.count(t, "SELECT count(*) FROM integration_connections"); n != 0 {
		t.Errorf("%d connections", n)
	}
	p.subscribe(t, "business")
	log := p.rafi.get(auditLog).want(t, http.StatusOK, "")
	if !strings.Contains(log.raw, "billing.changed") || !strings.Contains(log.raw, `"state":"active"`) {
		t.Errorf("the log is %s", log.raw)
	}
	p.rafi.do(http.MethodPut, acme+"/integrations/github", nil).want(t, http.StatusOK, "")

	// What is there can still be read, and what is connected stays.
	if err := p.pay.End(p.customer(t)); err != nil {
		t.Fatal(err)
	}
	p.waitUntil(t, asking, 0)
	if log := p.rafi.get(auditLog).want(t, http.StatusOK, ""); !strings.Contains(log.raw, `"state":"ended","ended_at":"`) {
		t.Errorf("after the plan, the log is %s", log.raw)
	}
	p.rafi.do(http.MethodPut, acme+"/integrations/github", nil).want(t, http.StatusOK, "")
	p.rafi.do(http.MethodPut, acme+"/integrations/slack", object{"bot_token": "xoxb-1", "version": 0})
	if n := p.count(t, "SELECT count(*) FROM integration_connections"); n != 1 {
		t.Errorf("%d connections", n)
	}
	// Another workspace never had it.
	eve, _ := p.signUp(t, "eve@beta.com")
	eve.post("/api/v1/workspaces", object{"name": "Beta", "slug": "beta"}).want(t, http.StatusCreated, "")
	eve.get("/api/v1/workspaces/beta/audit-log").want(t, http.StatusForbidden, "plan_feature")
}

// E17-REQ-08, INV-4: after a subscription everything is still there, and only adding stops.
func TestSubscriptionEnds(t *testing.T) {
	t.Parallel()
	p := startPaying(t)
	p.startWorker(t, nil)
	p.subscribe(t, "pro")
	members := []*client{}
	for n := range 5 {
		members = append(members, p.join(t, fmt.Sprintf("member%d@acme.com", n), "member"))
	}
	open := p.rafi.invite("open@acme.com", "member")
	for _, identifier := range []string{"ONE", "TWO", "THREE"} {
		p.rafi.createProject(identifier)
	}
	item := members[0].createItem("ONE", "Files")
	attached := members[0].attach(item, "a.bin", strings.Repeat("x", 1<<20)).want(t, http.StatusCreated, "").body
	members[0].attach(item, "b.bin", "more").want(t, http.StatusCreated, "")
	p.waitUntil(t, "SELECT count(*) FROM audit_recording", 1) // an export has the audit log from then on
	before := p.export(t)

	if err := p.pay.End(p.customer(t)); err != nil {
		t.Fatal(err)
	}
	p.waitUntil(t, asking, 0)
	if got := usageOf(p.has(t, "free", "ended", "")); got != "seats 7/4, projects 3/2, storage 1.04858e+06/1.048576e+06" {
		t.Errorf("usage = %s", got)
	}
	after := p.export(t)
	for name, content := range before {
		// The export says when it was made, and the histories have the export from before and the end.
		if slices.Contains([]string{"README.txt", "json/events.json", "json/audit_entries.json", "csv/audit-log.csv"}, name) {
			continue
		}
		if after[name] != content {
			t.Errorf("%s is another one after the end:\n%s\n%s", name, content, after[name])
		}
	}
	if len(before) != len(after) || len(before) < 20 {
		t.Errorf("the export had %d files, and has %d", len(before), len(after))
	}
	for _, history := range []string{"events", "audit_entries"} {
		still := map[any]bool{}
		for _, e := range rowsOf(t, after, history) {
			still[e["id"]] = true
		}
		for _, e := range rowsOf(t, before, history) {
			if !still[e["id"]] {
				t.Errorf("%v is gone from the %s", e, history)
			}
		}
	}

	// Reading and changing go on.
	for n, c := range members {
		c.createItem("TWO", fmt.Sprintf("Still working %d", n))
	}
	members[1].download(attached).want(t, http.StatusOK, "")
	members[1].patch(itemPath(item), object{"title": "Renamed", "version": members[1].item(item["code"].(string))["version"]}).want(t, http.StatusOK, "")
	// Adding does not, on any way.
	p.rafi.post(acme+"/invites", invitesBody("new@acme.com", "member")).wantLimit(t, "seats", 4, 7)
	opened, _ := p.signUp(t, "open@acme.com")
	opened.accept(tokenOf(t, open["url"])).wantLimit(t, "seats", 4, 7)
	p.rafi.post(projects, object{"name": "Four", "identifier": "FOUR"}).wantLimit(t, "projects", 2, 3)
	members[0].attach(item, "c.bin", "x").wantLimit(t, "storage", 1<<20, 1<<20+4)
	// Less is always possible.
	p.rafi.do(http.MethodDelete, acme+"/invites/"+open["id"].(string), nil).want(t, http.StatusNoContent, "")
	p.rafi.setRole(p.rafi.member("member0@acme.com"), "guest").want(t, http.StatusNoContent, "")
}

func (p paying) export(t *testing.T) map[string]string {
	t.Helper()
	id := p.rafi.post(exports, nil).want(t, http.StatusAccepted, "").body["id"]
	p.waitUntil(t, "SELECT count(*) FROM river_job WHERE kind = 'integration.export' AND state <> 'completed'", 0)
	list := p.rafi.get(exports).want(t, http.StatusOK, "").items(t)
	if list[0]["id"] != id || list[0]["state"] != "completed" {
		t.Fatalf("the export is %v", list[0])
	}
	return unzip(t, p.rafi.get(filePath(list[0])).want(t, http.StatusOK, "").raw)
}

// E17-REQ-08: a payment that fails leaves seven days, and the owners get one email.
func TestPaymentFails(t *testing.T) {
	t.Parallel()
	p := startPaying(t)
	mailer := &fakeMailer{}
	p.startWorker(t, mailer)
	p.subscribe(t, "pro")
	p.join(t, "maya@acme.com", "owner")
	p.join(t, "priya@acme.com", "admin")
	for n := range 3 {
		p.rafi.createProject(fmt.Sprintf("P%d", n+1))
	}
	customer := p.customer(t)
	sent := func() (to []string) {
		p.waitUntil(t, "SELECT count(*) FROM river_job WHERE state NOT IN ('completed', 'scheduled')", 0)
		mailer.mu.Lock()
		defer mailer.mu.Unlock()
		for _, m := range mailer.sent {
			if strings.Contains(m.Subject, "payment") {
				to = append(to, m.To)
				if !strings.Contains(m.Text, "/acme/settings/billing") || !strings.Contains(m.Text, "Nothing is deleted") {
					t.Errorf("the email says %s", m.Text)
				}
			}
		}
		slices.Sort(to)
		return to
	}
	if err := p.pay.Fail(customer); err != nil {
		t.Fatal(err)
	}
	p.report(t, "evt_again", "payment.failed", customer).want(t, http.StatusNoContent, "")
	p.waitUntil(t, asking, 0)
	if body := p.has(t, "pro", "past_due", ""); body["ends_at"] == nil {
		t.Errorf("nobody says until when to pay: %v", body)
	}
	if got := fmt.Sprint(sent()); got != "[maya@acme.com rafi@acme.com]" {
		t.Errorf("emails went to %s", got)
	}
	p.rafi.createProject("P4") // the plan goes on

	p.exec(t, "UPDATE cloud_subscriptions SET failed_at = failed_at - interval '7 days'")
	p.has(t, "free", "past_due", "")
	p.rafi.post(projects, object{"name": "Five", "identifier": "P5"}).wantLimit(t, "projects", 2, 4)

	if err := p.pay.Recover(customer); err != nil {
		t.Fatal(err)
	}
	p.waitUntil(t, asking, 0)
	p.has(t, "pro", "active", "")
	if got := len(sent()); got != 2 {
		t.Errorf("%d emails", got)
	}
}

// E17-REQ-08: when the seven days are over, the page changes by itself and the audit log says so. It
// does so once, and only if that payment is still open.
func TestGraceEnds(t *testing.T) {
	t.Parallel()
	p := startPaying(t)
	p.startWorker(t, nil)
	p.subscribe(t, "pro")
	customer := p.customer(t)
	const graceJobs = "SELECT count(*) FROM river_job WHERE kind = 'billing.grace_over' AND state = 'scheduled'"
	fallsBack := func() int {
		t.Helper()
		return p.count(t, `SELECT count(*) FROM events WHERE type = 'billing.changed' AND changes = '{"plan": {"old": "Pro", "new": "Free"}}'`)
	}
	fail := func() {
		t.Helper()
		if err := p.pay.Fail(customer); err != nil {
			t.Fatal(err)
		}
		p.waitUntil(t, asking, 0)
		p.has(t, "pro", "past_due", "")
	}
	// later lets seven days pass for the job, and for the payment too if that is the one it is about.
	later := func(alsoThePayment bool) {
		t.Helper()
		if alsoThePayment {
			p.exec(t, "UPDATE cloud_subscriptions SET failed_at = failed_at - interval '7 days'")
		}
		p.exec(t, `UPDATE river_job SET scheduled_at = now(), args = jsonb_set(args, '{failed_at}', to_jsonb((args->>'failed_at')::timestamptz - interval '7 days'))
			WHERE kind = 'billing.grace_over' AND state = 'scheduled'`)
		p.waitUntil(t, graceJobs, 0)
		p.waitUntil(t, asking, 0)
	}

	fail()
	p.report(t, "evt_again", "payment.failed", customer).want(t, http.StatusNoContent, "")
	p.waitUntil(t, asking, 0)
	if n := p.count(t, graceJobs+" AND scheduled_at BETWEEN now() + interval '6 days 23 hours' AND now() + interval '7 days'"); n != 1 {
		t.Fatalf("%d jobs wait for the end, want 1", n)
	}
	// Too early, it waits on.
	p.exec(t, "UPDATE river_job SET scheduled_at = now() WHERE kind = 'billing.grace_over'")
	p.waitUntil(t, graceJobs+" AND scheduled_at > now() + interval '6 days'", 1)
	if n := fallsBack(); n != 0 {
		t.Fatalf("the plan ended %d times before the seven days were over", n)
	}
	later(true)
	if body := p.has(t, "free", "past_due", ""); body["ends_at"] != nil || body["renews_at"] != nil {
		t.Errorf("the page names a day that is over: %v", body)
	}
	if n := fallsBack(); n != 1 {
		t.Errorf("%d events say that the plan ended, want 1", n)
	}
	// The same job once more.
	p.exec(t, "INSERT INTO river_job (args, kind, queue, max_attempts, state) SELECT args, kind, queue, 25, 'available' FROM river_job WHERE kind = 'billing.grace_over' LIMIT 1")
	p.waitUntil(t, "SELECT count(*) FROM river_job WHERE kind = 'billing.grace_over' AND state = 'completed'", 2)
	if n := fallsBack(); n != 1 {
		t.Errorf("%d events after the second run, want 1", n)
	}

	// Paid in time: nothing ends.
	repay := func() {
		t.Helper()
		if err := p.pay.Recover(customer); err != nil {
			t.Fatal(err)
		}
		p.waitUntil(t, asking, 0)
		p.has(t, "pro", "active", "")
	}
	repay()
	fail()
	repay()
	later(false)
	p.has(t, "pro", "active", "")
	// Paid, and failed anew: the seven days begin again, and the job of the first failure does nothing.
	fail()
	repay()
	p.exec(t, "UPDATE river_job SET priority = 2 WHERE kind = 'billing.grace_over' AND state = 'scheduled'")
	fail()
	p.exec(t, `UPDATE river_job SET scheduled_at = now(), args = jsonb_set(args, '{failed_at}', to_jsonb((args->>'failed_at')::timestamptz - interval '7 days'))
		WHERE kind = 'billing.grace_over' AND state = 'scheduled' AND priority = 2`)
	p.waitUntil(t, graceJobs, 1)
	p.waitUntil(t, asking, 0)
	p.has(t, "pro", "past_due", "")
	if n := fallsBack(); n != 1 {
		t.Errorf("%d events after the payments were made, want 1", n)
	}
	// It is another end when that one is over, too.
	later(true)
	if n := fallsBack(); n != 2 {
		t.Errorf("%d events after the second end, want 2", n)
	}
}

// Whoever the provider no longer knows has the free plan, and can begin anew.
func TestProviderForgets(t *testing.T) {
	t.Parallel()
	p := startPaying(t, freePlan, strings.Replace(proPlan, "    popular: true\n", "    trial_days: 14\n", 1), business)
	worker := p.startWorker(t, nil)
	p.subscribe(t, "pro")
	if err := worker.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	old := p.customer(t)
	subscription := p.text(t, "SELECT subscription_id FROM cloud_subscriptions")

	// Another error changes nothing.
	p.pay.SetDown(true)
	p.rafi.post(billingPath+"/checkout", object{"plan": "business"}).want(t, http.StatusServiceUnavailable, "billing_unavailable")
	p.has(t, "pro", "trialing", "")
	p.pay.SetDown(false)

	p.pay.Forget(old)
	p.exec(t, "DELETE FROM river_job WHERE kind = 'billing.check'")
	p.work(t, nil, "billing.check")
	if body := p.has(t, "free", "ended", ""); body["ends_at"] != nil {
		t.Errorf("after the end: %v", body)
	}
	if got := p.text(t, "SELECT subscription_id FROM cloud_subscriptions"); got != subscription {
		t.Errorf("the subscription is now %q, want %q", got, subscription)
	}
	if n := p.count(t, `SELECT count(*) FROM events WHERE type = 'billing.changed' AND changes->'plan' = '{"old": "Pro", "new": "Free"}'`); n != 1 {
		t.Errorf("%d events say that the plan ended, want 1", n)
	}
	if n := len(p.rafi.get(billingPath+"/invoices").want(t, http.StatusOK, "").items(t)); n != 0 {
		t.Errorf("%d invoices of nobody", n)
	}
	p.startWorker(t, nil)
	p.subscribe(t, "pro") // there is no second trial
	p.has(t, "pro", "active", "")
	if now := p.customer(t); now == old || now != p.text(t, "SELECT customer_id FROM cloud_customers") {
		t.Errorf("the customer is %s after %s", now, old)
	}

	// One checkout is enough, also when no check has noticed anything yet.
	customer := p.customer(t)
	p.pay.Forget(customer)
	p.subscribe(t, "business")
	p.has(t, "business", "active", "")

	// The customer is still there, but the subscription is not.
	p.pay.ForgetSubscriptions(p.customer(t))
	p.report(t, "evt_lost", "subscription.updated", p.customer(t)).want(t, http.StatusNoContent, "")
	p.waitUntil(t, asking, 0)
	p.has(t, "free", "ended", "")
}

// E17-REQ-09: a provider that hangs keeps people from paying, and from nothing else.
func TestProviderHangs(t *testing.T) {
	t.Parallel()
	p := startPaying(t)
	p.startWorker(t, nil)
	p.subscribe(t, "pro")
	resume := sync.OnceFunc(p.pay.Hang())
	t.Cleanup(resume)
	many := int(p.app.pool.Config().MaxConns) * 3
	answers := make(chan response, many)
	for range many {
		go func() { answers <- p.rafi.post(billingPath+"/checkout", object{"plan": "business"}) }()
	}
	// One asks the provider, and one waits for the first to let go of the subscription. The others hold no connection.
	const held = "SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND (state = 'idle in transaction' OR wait_event_type = 'Lock')"
	p.waitUntil(t, held, 2)
	for n := range 10 {
		began := time.Now()
		p.rafi.createProject(fmt.Sprintf("P%d", n+1))
		if took := time.Since(began); took > 2*time.Second {
			t.Errorf("a project took %s while the provider hangs", took)
		}
	}
	if len(answers) == many {
		t.Error("nobody waits for the provider any more, so this shows nothing")
	}
	for range many {
		r := <-answers
		r.want(t, http.StatusServiceUnavailable, "billing_unavailable")
	}
	resume()
	p.rafi.post(billingPath+"/checkout", object{"plan": "business"}).want(t, http.StatusOK, "")
}

// E17-REQ-09: forged reports, the same one twice, and "ended" before "paid".
func TestBillingReports(t *testing.T) {
	t.Parallel()
	p := startPaying(t)
	p.startWorker(t, nil)
	// The check at the start would ask the provider, too.
	p.waitUntil(t, "SELECT count(*) FROM river_job WHERE kind = 'billing.check' AND state = 'completed'", 1)
	*p.lost = true
	// The report about a new customer can be faster than the answer that makes them one.
	p.report(t, "evt_early", "customer.created", "cus_1").want(t, http.StatusNoContent, "")
	if out := p.stats(t, false); !strings.Contains(out, "customer cus_1 at fake") {
		t.Errorf("the unknown customer is not listed:\n%s", out)
	}
	p.press(t, p.rafi.post(billingPath+"/checkout", object{"plan": "pro"}).want(t, http.StatusOK, "").body["url"].(string), "pay")
	customer := p.customer(t)
	if out := p.stats(t, false); customer != "cus_1" || strings.Contains(out, "customer cus_1") {
		t.Errorf("%s is still listed as unknown:\n%s", customer, out)
	}

	header, body := fakeprovider.Report("evt_forged", "subscription.created", customer)
	header.Set(billing.FakeSignatureHeader, "t=1,v1=00")
	p.send(t, header, body).want(t, http.StatusUnauthorized, "webhook_refused")
	header, body = fakeprovider.Report("evt_forged", "subscription.created", customer)
	p.send(t, header, bytes.Replace(body, []byte(customer), []byte("cus_9"), 1)).want(t, http.StatusUnauthorized, "webhook_refused")
	p.has(t, "free", "free", "pro")

	// The end arrives first, and only then that somebody has paid.
	if err := p.pay.End(customer); err != nil {
		t.Fatal(err)
	}
	asked := p.pay.Asked("GET /customers/{id}/subscriptions")
	for range 3 {
		p.report(t, "evt_ended", "subscription.deleted", customer).want(t, http.StatusNoContent, "")
	}
	p.waitUntil(t, asking, 0)
	if n := p.pay.Asked("GET /customers/{id}/subscriptions") - asked; n != 1 {
		t.Errorf("one report, sent three times, asked the provider %d times", n)
	}
	p.report(t, "evt_paid", "subscription.created", customer).want(t, http.StatusNoContent, "")
	p.waitUntil(t, asking, 0)
	p.has(t, "free", "ended", "") // it is over, but they did go through with it

	// Many at once end where the provider is.
	if err := p.pay.Subscribe(customer, "prod_pro", 1, 0); err != nil {
		t.Fatal(err)
	}
	if err := p.pay.Change(customer, "prod_business"); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for n := range 10 {
		wg.Go(func() { p.report(t, fmt.Sprintf("evt_%d", n), "subscription.updated", customer) })
	}
	wg.Wait()
	p.waitUntil(t, asking, 0)
	p.has(t, "business", "active", "")

	// Somebody whom Pacetion does not know, and a product that belongs to no plan.
	p.report(t, "evt_stranger", "subscription.created", "cus_stranger").want(t, http.StatusNoContent, "")
	p.report(t, "evt_nobody", "price.updated", "").want(t, http.StatusNoContent, "")
	if out := p.stats(t, false); !strings.Contains(out, "customer cus_stranger at fake") || !strings.Contains(out, "no workspace belongs to them") {
		t.Errorf("the unknown customer is not listed:\n%s", out)
	}
	if err := p.pay.Change(customer, "prod_gold"); err != nil {
		t.Fatal(err)
	}
	p.report(t, "evt_gold", "subscription.updated", customer).want(t, http.StatusNoContent, "")
	p.waitUntil(t, asking, 0)
	p.has(t, "business", "active", "")
	if out := p.stats(t, false); !strings.Contains(out, `they pay for the product "prod_gold"`) {
		t.Errorf("the unknown product is not listed:\n%s", out)
	}
}

// E17-REQ-09: a report that never arrives is found out by the daily check, which also tells the
// provider how many people it charges for, and lets nobody pay for a deleted workspace.
func TestDailyBillingCheck(t *testing.T) {
	t.Parallel()
	p := startPaying(t)
	*p.lost = true
	p.press(t, p.rafi.post(billingPath+"/checkout", object{"plan": "pro"}).want(t, http.StatusOK, "").body["url"].(string), "pay")
	customer := p.customer(t)
	check := func() {
		t.Helper()
		p.exec(t, "DELETE FROM river_job WHERE kind = 'billing.check'")
		p.work(t, nil, "billing.check")
	}
	p.has(t, "free", "free", "pro")
	check()
	p.has(t, "pro", "active", "")
	for n := range 4 {
		p.join(t, fmt.Sprintf("member%d@acme.com", n), "member")
	}
	check()
	if s, _ := p.pay.Live(customer); s.Seats != 5 {
		t.Errorf("the provider charges for %d people, want 5", s.Seats)
	}
	if err := p.pay.End(customer); err != nil {
		t.Fatal(err)
	}
	p.has(t, "pro", "active", "")
	check()
	p.has(t, "free", "ended", "")

	if err := p.pay.Subscribe(customer, "prod_pro", 5, 0); err != nil {
		t.Fatal(err)
	}
	p.rafi.post(acme+"/archive", object{"name": "Acme"}).want(t, http.StatusNoContent, "")
	check()
	if s, ok := p.pay.Live(customer); ok {
		t.Errorf("a deleted workspace still pays: %v", s)
	}
}

// E17-REQ-05: whoever has a plan that is no longer in the file goes on with it as it was.
func TestRemovedPlan(t *testing.T) {
	t.Parallel()
	p := startPaying(t)
	worker := p.startWorker(t, nil)
	p.subscribe(t, "business")
	if err := worker.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}

	// restart returns the app with another file, after the check that it makes at the start.
	restart := func(change func(*config.App)) *app {
		t.Helper()
		var log bytes.Buffer
		cfg := p.app.cfg
		change(&cfg)
		a, err := newApp(t.Context(), cfg, slog.New(slog.NewTextHandler(&log, nil)), false)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(a.pool.Close)
		old := p.app
		p.app = a
		p.exec(t, "DELETE FROM river_job WHERE kind LIKE 'billing.%'")
		p.work(t, nil, "billing.check_plans")
		p.app = old
		if !strings.Contains(log.String(), "a plan is no longer in the file") || !strings.Contains(log.String(), "plan=business workspaces=1") {
			t.Errorf("the log has no warning: %s", log.String())
		}
		return a
	}
	// With nothing left to pay for, there is no provider either.
	onlyFree := plansFile(t, freePlan)
	restart(func(cfg *config.App) {
		cfg.Getenv = func(name string) string { return map[string]string{"PACETION_CLOUD_PLANS_FILE": onlyFree}[name] }
	})
	server := httptest.NewServer(restart(billingMode(plansFile(t, freePlan, proPlan), p.pay.URL)).handler())
	t.Cleanup(server.Close)
	rafi := &client{t: t, url: server.URL, http: p.rafi.http, owner: p.owner}
	body := rafi.get(billingPath).want(t, http.StatusOK, "").body
	if plan := body["plan"].(map[string]any); plan["name"] != "Business" || len(body["plans"].([]any)) != 2 || usageOf(body) != "seats 1/unlimited, projects 0/unlimited, storage 0/unlimited" {
		t.Errorf("after the change of the file: %v", body)
	}
	rafi.get(auditLog).want(t, http.StatusOK, "")
}

// A trial is off unless the file has one, and nobody gets two.
func TestTrial(t *testing.T) {
	t.Parallel()
	p := startPaying(t, freePlan, strings.Replace(proPlan, "    popular: true\n", "    trial_days: 14\n", 1))
	p.startWorker(t, nil)
	p.subscribe(t, "pro")
	if body := p.has(t, "pro", "trialing", ""); body["trial_ends_at"] == nil {
		t.Errorf("a trial without an end: %v", body)
	}
	if err := p.pay.End(p.customer(t)); err != nil {
		t.Fatal(err)
	}
	p.waitUntil(t, asking, 0)
	p.subscribe(t, "pro")
	p.has(t, "pro", "active", "")
}

func (p paying) stats(t *testing.T, asCSV bool) string {
	t.Helper()
	var out, problems bytes.Buffer
	if err := p.app.cloudStats(t.Context(), asCSV, &out, &problems); err != nil {
		t.Fatal(err)
	}
	if asCSV {
		return out.String()
	}
	return out.String() + problems.String()
}

// E17-REQ-14, OKR-4, OKR-6: active subscriptions, and teams that still work in their fourth week.
func TestCloudStats(t *testing.T) {
	t.Parallel()
	p := startPaying(t)
	p.startWorker(t, nil)
	p.subscribe(t, "pro")
	slugs := []string{"used", "early", "late", "fresh"}
	for _, slug := range slugs {
		p.rafi.post("/api/v1/workspaces", object{"name": slug, "slug": slug}).want(t, http.StatusCreated, "")
		p.rafi.post("/api/v1/workspaces/"+slug+"/projects", object{"name": "Work", "identifier": "WORK"}).want(t, http.StatusCreated, "")
		p.rafi.post("/api/v1/workspaces/"+slug+"/projects/WORK/work-items", object{"title": "Work"}).want(t, http.StatusCreated, "")
	}
	// Three signed up in the week of 4 May 2026. They worked on the 23rd day, the 20th and the 29th.
	for slug, day := range map[string]int{"used": 23, "early": 20, "late": 29} {
		p.exec(t, "UPDATE workspaces SET created_at = '2026-05-05T10:00:00Z' WHERE slug = $1", slug)
		p.exec(t, "UPDATE events SET created_at = '2026-05-05T10:00:00Z'::timestamptz + make_interval(days => $2 - 1, hours => 1) WHERE workspace_id = (SELECT id FROM workspaces WHERE slug = $1) AND subject_type = 'work_item'", slug, day)
	}
	// One more is cancelled, and one has an open payment.
	for slug, then := range map[string]func(string) error{"used": p.pay.CancelLater, "early": p.pay.Fail} {
		address := p.rafi.post("/api/v1/workspaces/"+slug+"/billing/checkout", object{"plan": "pro"}).want(t, http.StatusOK, "").body["url"].(string)
		p.press(t, address, "pay")
		customer, _ := p.pay.Find(slug)
		if err := then(customer); err != nil {
			t.Fatal(err)
		}
	}
	p.waitUntil(t, asking, 0)
	out := p.stats(t, false)
	if !regexp.MustCompile(`(?m)^PLAN +FREE +ACTIVE +CANCELLED +PAYMENT OPEN +TRIAL\nFree +2 +0 +0 +0 +0\nPro +0 +1 +1 +1 +0$`).MatchString(out) {
		t.Errorf("the plans are\n%s", out)
	}
	for _, want := range []string{"Active subscriptions: 3, and 0 on trial, of 5 workspaces", "Teams active in their 4th week: 1 of 3 (33.3%)", "2026-05-04"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in\n%s", want, out)
		}
	}
	rows, err := csv.NewReader(strings.NewReader(strings.TrimPrefix(p.stats(t, true), "\ufeff"))).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	got := fmt.Sprint(rows)
	for _, want := range []string{"[figure group count]", "[workspaces_free free 2]", "[subscriptions_active pro 1]", "[subscriptions_cancelled pro 1]", "[subscriptions_payment_open pro 1]", "[subscriptions_trial pro 0]", "[teams 2026-05-04 3]", "[teams_active_in_week_4 2026-05-04 1]"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %s in %s", want, got)
		}
	}
	for _, args := range [][]string{{"cloud"}, {"cloud", "plans"}, {"cloud", "stats", "now"}} {
		if err := run(t.Context(), args, io.Discard, io.Discard); err != errUsage {
			t.Errorf("%v: %v", args, err)
		}
	}
}
