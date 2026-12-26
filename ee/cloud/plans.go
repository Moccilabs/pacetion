package cloud

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/Moccilabs/pacetion/internal/entitlement"
	"github.com/Moccilabs/pacetion/internal/platform/quota"
)

// Plan is what a workspace can have. All of it comes from a file: no price and no limit is in the
// code. The names of the fields are stored with subscriptions, so they never change.
type Plan struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	// Price is for one seat and one month, in the smallest unit of Currency. The free plan has 0.
	Price     int64  `json:"price"`
	Currency  string `json:"currency"`
	Billed    string `json:"billed"`  // monthly or yearly
	Product   string `json:"product"` // the ID at the payment provider, empty for the free plan
	Popular   bool   `json:"popular"`
	TrialDays int    `json:"trial_days"`
	// Limits has no entry for what is unlimited.
	Limits   map[quota.Kind]int64  `json:"limits"`
	Features []entitlement.Feature `json:"features"`
}

func (p Plan) includes(f entitlement.Feature) bool { return slices.Contains(p.Features, f) }

// Plans are those of the file, in its order.
type Plans struct {
	list []Plan
	free Plan
}

func (p Plans) byID(id string) (Plan, bool) {
	return p.find(func(plan Plan) bool { return plan.ID == id })
}
func (p Plans) byProduct(product string) (Plan, bool) {
	return p.find(func(plan Plan) bool { return plan.Product == product && product != "" })
}

func (p Plans) find(is func(Plan) bool) (Plan, bool) {
	n := slices.IndexFunc(p.list, is)
	if n < 0 {
		return Plan{}, false
	}
	return p.list[n], true
}

// offers tells whether any plan includes the feature.
func (p Plans) offers(f entitlement.Feature) bool {
	return slices.ContainsFunc(p.list, func(plan Plan) bool { return plan.includes(f) })
}

// charges tells whether any plan costs something.
func (p Plans) charges() bool {
	return slices.ContainsFunc(p.list, func(plan Plan) bool { return plan.Price > 0 })
}

const maxPlansFile = 64 << 10

// LoadPlans reads the plans from a file. The error names the file and the line of every mistake.
func LoadPlans(path string) (Plans, error) {
	file, err := os.Open(path)
	if err != nil {
		return Plans{}, fmt.Errorf("read the plans: %w", err)
	}
	defer func() { _ = file.Close() }()
	content, err := io.ReadAll(io.LimitReader(file, maxPlansFile+1))
	if err != nil {
		return Plans{}, fmt.Errorf("read the plans: %w", err)
	}
	if len(content) > maxPlansFile {
		return Plans{}, fmt.Errorf("%s is larger than %d KB", path, maxPlansFile>>10)
	}
	return parsePlans(filepath.Base(path), content)
}

// parser collects mistakes.
type parser struct {
	file     string
	currency string
	problems []error
}

func (p *parser) fail(at *yaml.Node, format string, args ...any) {
	p.problems = append(p.problems, fmt.Errorf("%s, line %d: %s", p.file, max(at.Line, 1), fmt.Sprintf(format, args...)))
}

func parsePlans(file string, content []byte) (Plans, error) {
	p := &parser{file: file}
	var document yaml.Node
	if err := yaml.Unmarshal(content, &document); err != nil {
		return Plans{}, fmt.Errorf("%s: %w", file, err)
	}
	if len(document.Content) == 0 {
		return Plans{}, fmt.Errorf("%s, line 1: there are no plans", file)
	}
	root := document.Content[0]
	fields := p.fields(root, "the file", "currency", "plans")
	if node := p.required(root, fields, "currency"); node != nil {
		if p.currency = node.Value; !currencyCode.MatchString(p.currency) {
			p.fail(node, "currency must be a code such as USD")
		}
	}
	var plans Plans
	if list := p.required(root, fields, "plans"); list != nil {
		if list.Kind != yaml.SequenceNode {
			p.fail(list, "plans must be a list")
		} else {
			plans = p.plans(list)
		}
	}
	return plans, errors.Join(p.problems...)
}

var (
	currencyCode = regexp.MustCompile(`^[A-Z]{3}$`)
	planID       = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)
)

func (p *parser) plans(list *yaml.Node) (plans Plans) {
	free := 0
	names := map[string]int{}
	unique := func(node *yaml.Node, what, value string) {
		if value == "" {
			return
		}
		key := what + " " + value
		if line, taken := names[key]; taken {
			p.fail(node, "the %s %q is already that of the plan in line %d", what, value, line)
		}
		names[key] = node.Line
	}
	for _, node := range list.Content {
		plan := p.plan(node)
		unique(node, "id", plan.ID)
		unique(node, "name", plan.Name)
		unique(node, "product", plan.Product)
		if plan.Price == 0 {
			free++
			plans.free = plan
			if free == 2 {
				p.fail(node, "only one plan can cost nothing")
			}
		}
		plans.list = append(plans.list, plan)
	}
	if free == 0 {
		p.fail(list, "one plan has to cost nothing: every workspace begins with it, and gets it back when its subscription ends")
	}
	return plans
}

var planFields = []string{"id", "name", "description", "price", "billed", "product", "popular", "trial_days", "limits", "features"}

func (p *parser) plan(node *yaml.Node) (plan Plan) {
	fields := p.fields(node, "a plan", planFields...)
	if fields == nil {
		return plan
	}
	plan.Currency, plan.Billed, plan.Limits = p.currency, "monthly", map[quota.Kind]int64{}
	if id := p.required(node, fields, "id"); id != nil {
		if plan.ID = id.Value; !planID.MatchString(plan.ID) {
			p.fail(id, "id must begin with a letter and have only a-z, 0-9, - and _, at most 32")
		}
	}
	if name := p.required(node, fields, "name"); name != nil {
		if plan.Name = strings.TrimSpace(name.Value); plan.Name == "" || len(plan.Name) > 40 {
			p.fail(name, "name must have 1 to 40 characters")
		}
	}
	if description := fields["description"]; description != nil {
		plan.Description = strings.TrimSpace(description.Value)
	}
	if price := p.required(node, fields, "price"); price != nil {
		plan.Price = p.number(price, "price", 0)
	}
	if billed := fields["billed"]; billed != nil {
		if plan.Billed = billed.Value; plan.Billed != "monthly" && plan.Billed != "yearly" {
			p.fail(billed, "billed must be monthly or yearly")
		}
	}
	if popular := fields["popular"]; popular != nil {
		if popular.Decode(&plan.Popular) != nil {
			p.fail(popular, "popular must be true or false")
		}
	}
	if product := fields["product"]; product != nil {
		plan.Product = strings.TrimSpace(product.Value)
	}
	if trial := fields["trial_days"]; trial != nil {
		plan.TrialDays = int(min(p.number(trial, "trial_days", 0), 365))
	}
	if plan.Price > 0 && plan.Product == "" {
		p.fail(node, "a plan with a price needs its product, the ID that it has at the payment provider")
	}
	if plan.Price == 0 && (plan.Product != "" || plan.TrialDays != 0) {
		p.fail(node, "a plan that costs nothing has no product and no trial")
	}
	if limits := p.required(node, fields, "limits"); limits != nil {
		p.limits(limits, plan.Limits)
	}
	if features := fields["features"]; features != nil {
		plan.Features = p.features(features)
	}
	return plan
}

func (p *parser) limits(node *yaml.Node, limits map[quota.Kind]int64) {
	var names []string
	for _, kind := range quota.Kinds() {
		names = append(names, string(kind))
	}
	fields := p.fields(node, "limits", names...)
	if fields == nil {
		return
	}
	for _, kind := range quota.Kinds() {
		value := p.required(node, fields, string(kind))
		if value == nil || value.Value == "unlimited" {
			continue
		}
		if kind == quota.Storage {
			limits[kind] = p.size(value)
		} else {
			limits[kind] = p.number(value, string(kind), 1)
		}
	}
}

func (p *parser) number(node *yaml.Node, name string, least int64) int64 {
	n, err := strconv.ParseInt(node.Value, 10, 64)
	if err != nil || n < least {
		p.fail(node, "%s must be a whole number of at least %d, not %q", name, least, node.Value)
		return least
	}
	return n
}

var sizePattern = regexp.MustCompile(`^([1-9][0-9]{0,5}) ?(MB|GB|TB)$`)

func (p *parser) size(node *yaml.Node) int64 {
	match := sizePattern.FindStringSubmatch(node.Value)
	if match == nil {
		p.fail(node, "storage must be a size such as 5 GB, or unlimited, not %q", node.Value)
		return 1
	}
	n, _ := strconv.ParseInt(match[1], 10, 64) // at most six digits
	return n << map[string]int{"MB": 20, "GB": 30, "TB": 40}[match[2]]
}

func (p *parser) features(node *yaml.Node) (features []entitlement.Feature) {
	if node.Kind != yaml.SequenceNode {
		p.fail(node, "features must be a list")
		return nil
	}
	var known []string
	for _, f := range entitlement.PlanFeatures() {
		known = append(known, string(f))
	}
	for _, item := range node.Content {
		f := entitlement.Feature(item.Value)
		switch {
		case !slices.Contains(known, item.Value):
			p.fail(item, "there is no feature %q for plans, only %s", item.Value, strings.Join(known, " and "))
		case !slices.Contains(features, f):
			features = append(features, f)
		}
	}
	// In the order in which people see them.
	slices.SortFunc(features, func(a, b entitlement.Feature) int {
		return cmp.Compare(slices.Index(known, string(a)), slices.Index(known, string(b)))
	})
	return features
}

// fields returns the values of a mapping by their names, and refuses names that mean nothing here.
func (p *parser) fields(node *yaml.Node, what string, known ...string) map[string]*yaml.Node {
	if node.Kind != yaml.MappingNode {
		p.fail(node, "%s must have the fields %s", what, strings.Join(known, ", "))
		return nil
	}
	fields := map[string]*yaml.Node{}
	for n := 0; n+1 < len(node.Content); n += 2 {
		name, value := node.Content[n], node.Content[n+1]
		if value.Kind == yaml.AliasNode {
			value = value.Alias
		}
		switch {
		case !slices.Contains(known, name.Value):
			p.fail(name, "%q means nothing here: %s can have %s", name.Value, what, strings.Join(known, ", "))
		case fields[name.Value] != nil:
			p.fail(name, "%s is there twice", name.Value)
		default:
			fields[name.Value] = value
		}
	}
	return fields
}

func (p *parser) required(node *yaml.Node, fields map[string]*yaml.Node, name string) *yaml.Node {
	value := fields[name]
	if fields != nil && value == nil {
		p.fail(node, "%s is missing", name)
	}
	return value
}
