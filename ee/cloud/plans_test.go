package cloud

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Moccilabs/pacetion/internal/platform/quota"
)

// E17-REQ-05: the example in the documentation works, and says that it is only an example.
func TestExamplePlans(t *testing.T) {
	t.Parallel()
	const path = "../../docs/cloud-plans.example.yaml"
	plans, err := LoadPlans(path)
	if err != nil {
		t.Fatal(err)
	}
	if content, err := os.ReadFile(path); err != nil || !strings.Contains(string(content), "NOT FINAL") {
		t.Errorf("the example does not say that it is not final (%v)", err)
	}
	if len(plans.list) != 3 || plans.free.ID != "free" || plans.free.Limits[quota.Storage] != 5<<30 {
		t.Errorf("plans = %+v", plans)
	}
	pro, ok := plans.byProduct("prod_pro")
	if _, limited := pro.Limits[quota.Seats]; !ok || limited || pro.Limits[quota.Storage] != 100<<30 || !pro.Popular || pro.TrialDays != 0 {
		t.Errorf("pro = %+v", pro)
	}
	if business, ok := plans.byID("business"); !ok || !business.includes("audit_log") || !plans.offers("audit_log") || plans.offers("saml") {
		t.Errorf("business = %+v", business)
	}
}

const correct = `currency: USD
plans:
  - id: free
    name: Free
    price: 0
    limits: {seats: 10, projects: 3, storage: 5 GB}
  - id: pro
    name: Pro
    price: 800
    product: prod_pro
    limits: {seats: unlimited, projects: unlimited, storage: 1 TB}
    features: [integrations]
`

// E17-REQ-05: every mistake is named with its line.
func TestWrongPlans(t *testing.T) {
	t.Parallel()
	if _, err := parsePlans("plans.yaml", []byte(correct)); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct{ old, new, want string }{
		"negative limit":     {"seats: 10", "seats: -10", "plans.yaml, line 6: seats must be a whole number of at least 1"},
		"no limit":           {"seats: 10, ", "", "line 6: seats is missing"},
		"no limits":          {"    limits: {seats: 10, projects: 3, storage: 5 GB}\n", "", "line 3: limits is missing"},
		"half a member":      {"seats: 10", "seats: 1.5", "line 6: seats must be a whole number"},
		"size without unit":  {"5 GB", "5", "line 6: storage must be a size such as 5 GB"},
		"unknown limit":      {"seats: 10", "seats: 10, pages: 3", `line 6: "pages" means nothing here`},
		"unknown feature":    {"[integrations]", "[integrations, saml]", `line 12: there is no feature "saml" for plans`},
		"unknown field":      {"product:", "produkt:", `line 10: "produkt" means nothing here`},
		"no product":         {"    product: prod_pro\n", "", "line 7: a plan with a price needs its product"},
		"no free plan":       {"price: 0", "price: 100\n    product: prod_free", "line 3: one plan has to cost nothing"},
		"two free plans":     {"price: 800\n    product: prod_pro", "price: 0", "line 7: only one plan can cost nothing"},
		"the same id":        {"id: pro", "id: free", `line 7: the id "free" is already that of the plan in line 3`},
		"the same name":      {"name: Pro", "name: Free", `line 7: the name "Free" is already`},
		"twice":              {"price: 800", "price: 800\n    price: 900", "line 10: price is there twice"},
		"negative price":     {"price: 800", "price: -800", "line 9: price must be a whole number of at least 0"},
		"price with a comma": {"price: 800", "price: 8.00", "line 9: price must be a whole number"},
		"no plans":           {correct[strings.Index(correct, "plans:"):], "", "line 1: plans is missing"},
		"no currency":        {"currency: USD\n", "", "line 1: currency is missing"},
		"no yaml":            {"plans:", "plans: [", "plans.yaml: yaml: line"},
		"empty":              {correct, "", "line 1: there are no plans"},
	} {
		if !strings.Contains(correct, tc.old) {
			t.Fatalf("%s changes nothing", name)
		}
		_, err := parsePlans("plans.yaml", []byte(strings.Replace(correct, tc.old, tc.new, 1)))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want %q", name, err, tc.want)
		}
	}
}

func TestLoadConfig(t *testing.T) {
	t.Parallel()
	file := filepath.Join(t.TempDir(), "plans.yaml")
	if err := os.WriteFile(file, []byte(correct), 0o600); err != nil {
		t.Fatal(err)
	}
	free := filepath.Join(t.TempDir(), "free.yaml")
	if err := os.WriteFile(free, []byte(correct[:strings.Index(correct, "  - id: pro")]), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		env   map[string]string
		cloud bool
		want  string // empty when it is fine
	}{
		"nothing":                 {nil, true, ""},
		"an installation":         {nil, false, ""},
		"plans of one's own":      {map[string]string{envPlans: file}, false, "only for cloud mode"},
		"a provider without them": {map[string]string{envSecretKey: "sk"}, true, envSecretKey + " needs " + envPlans},
		"no such file":            {map[string]string{envPlans: file + "x"}, true, "no such file"},
		"no provider":             {map[string]string{envPlans: file}, true, envProvider + ": no payment provider is configured"},
		"no secrets":              {map[string]string{envPlans: file}, true, envWebhookSecret + " is missing"},
		"nobody pays":             {map[string]string{envPlans: free}, true, ""},
	} {
		_, err := LoadConfig(func(name string) string { return tc.env[name] }, tc.cloud)
		if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
			t.Errorf("%s: %v, want %q", name, err, tc.want)
		}
	}
}
