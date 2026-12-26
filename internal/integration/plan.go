package integration

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"

	"github.com/Moccilabs/pacetion/internal/integration/csvfile"
	"github.com/Moccilabs/pacetion/internal/platform/export"
)

const (
	maxTitle       = 255
	maxDescription = 20_000
	maxName        = 255
	maxLabel       = 40
	maxLabels      = 30
	maxEstimate    = 100
	// maxStatusValues is far more than a project has statuses. A column with more is no status.
	maxStatusValues = 100
	// shownValue is how much of a value people see next to its problem.
	shownValue = 200
)

// mapping is what people decided about a file. The keys are made with key.
type mapping struct {
	// Fields has the field for each column.
	Fields []string `json:"fields"`
	// Statuses and People only have the values that somebody decided about. Nobody is chosen
	// for a name that stays a text.
	Statuses  map[string]uuid.UUID  `json:"statuses"`
	People    map[string]*uuid.UUID `json:"people"`
	DateOrder csvfile.Order         `json:"date_order"`
	// Cycles is only in a settled mapping: nobody decides about them. Names of no cycle are missing.
	Cycles map[string]uuid.UUID `json:"cycles,omitempty"`
}

// check returns a 422 unless every column has a field or none, and no two have the same one.
func (m *mapping) check(columns int) error {
	if len(m.Fields) != columns {
		return invalid(&huma.ErrorDetail{Location: "body.fields", Message: "list one field for every column of the file"})
	}
	var problems []error
	for n, field := range m.Fields {
		if field != "" && field != fieldLabels && slices.Contains(m.Fields[:n], field) {
			problems = append(problems, &huma.ErrorDetail{Location: fmt.Sprintf("body.fields[%d]", n), Message: "another column has this field"})
		}
	}
	if len(problems) > 0 {
		return invalid(problems...)
	}
	return nil
}

func invalid(problems ...error) error {
	return huma.Error422UnprocessableEntity("Check the highlighted columns.", problems...)
}

// prune takes back decisions for a status or person that the project no longer has. Somebody
// has to decide again.
func (m *mapping) prune(p *surroundings) {
	maps.DeleteFunc(m.Statuses, func(_ string, id uuid.UUID) bool { _, ok := p.statuses[id]; return !ok })
	maps.DeleteFunc(m.People, func(_ string, id *uuid.UUID) bool {
		if id == nil {
			return false
		}
		_, ok := p.names[*id]
		return !ok
	})
}

// surroundings is what an import needs to know about its project as it is now.
type surroundings struct {
	statuses map[uuid.UUID]string
	// initial is the status of work items without one in the file.
	initial uuid.UUID
	// names and emails of everyone who sees the project.
	names, emails map[uuid.UUID]string
	// The same the other way around, by key.
	statusNamed  map[string]uuid.UUID
	personAt     map[string]uuid.UUID
	peopleCalled map[string][]uuid.UUID
	// labels has every label whose name is in the file, by its name in lower case. Two groups can
	// have the same name. types has the ones of which a work item can only have one.
	labels map[string][]uuid.UUID
	types  map[uuid.UUID]bool
	// cycles are those that are not completed. Of several with the same name, cycleNamed has the
	// first one.
	cycles     map[uuid.UUID]string
	cycleNamed map[string]uuid.UUID
}

// index fills the maps by key.
func (p *surroundings) index() {
	p.statusNamed, p.personAt, p.peopleCalled = map[string]uuid.UUID{}, map[string]uuid.UUID{}, map[string][]uuid.UUID{}
	for id, name := range p.statuses {
		p.statusNamed[key(name)] = id
	}
	for id, email := range p.emails {
		if email != "" { // a closed account has none
			p.personAt[key(email)] = id
		}
	}
	for id, name := range p.names {
		p.peopleCalled[key(name)] = append(p.peopleCalled[key(name)], id)
	}
	for _, ids := range p.peopleCalled {
		slices.SortFunc(ids, func(a, b uuid.UUID) int { return strings.Compare(p.emails[a], p.emails[b]) })
	}
}

// status returns the status for a value: the chosen one, or one with the same name.
func (m *mapping) status(p *surroundings, value string) (uuid.UUID, bool) {
	k := key(value)
	if id, chosen := m.Statuses[k]; chosen {
		_, ok := p.statuses[id]
		return id, ok
	}
	id, ok := p.statusNamed[k]
	return id, ok
}

// match returns the people that a value can mean: the one with this email address, or
// everyone with this name.
func (p *surroundings) match(value string) []uuid.UUID {
	k := key(value)
	if id, ok := p.personAt[k]; ok {
		return []uuid.UUID{id}
	}
	return p.peopleCalled[k]
}

// person returns the assignee for a value, or nil when it stays a text. ok is false when
// several people have the name and nobody has decided which one it is.
func (m *mapping) person(p *surroundings, value string) (id *uuid.UUID, ok bool) {
	if chosen, decided := m.People[key(value)]; decided {
		if chosen == nil {
			return nil, true
		}
		if _, ok := p.names[*chosen]; !ok {
			return nil, true // no longer there; never someone else with the same name
		}
		return chosen, true
	}
	switch found := p.match(value); len(found) {
	case 0:
		return nil, true
	case 1:
		return &found[0], true
	}
	return nil, false
}

// cycle returns the cycle for a value, or nil when there is none, or it was completed or deleted
// after the preview.
func (m *mapping) cycle(p *surroundings, value string) *uuid.UUID {
	id, ok := m.Cycles[key(value)]
	if _, open := p.cycles[id]; !ok || !open {
		return nil
	}
	return &id
}

// labelName returns the name of the label that a value stands for: as it is written if there
// is one, and without extra spaces otherwise.
func (p *surroundings) labelName(value string) string {
	if _, ok := p.labels[strings.ToLower(value)]; ok {
		return value
	}
	return collapse(value)
}

// labelIDs returns the label for every name. A name that is there a second time stands for the
// label of the other group.
func (p *surroundings) labelIDs(names []string) []uuid.UUID {
	seen := map[string]int{}
	ids := make([]uuid.UUID, len(names))
	for n, name := range names {
		k := strings.ToLower(name)
		if found := p.labels[k]; seen[k] < len(found) {
			ids[n] = found[seen[k]]
		}
		seen[k]++
	}
	return ids
}

// problem is why a row is left out.
type problem struct {
	Message string `json:"message"`
	Value   string `json:"value"` // the start of it
}

// Item is a work item that a row becomes. An existing label is named as the file writes it.
type Item struct {
	Title, Description string
	StatusID           uuid.UUID
	Priority           string
	AssigneeID         *uuid.UUID
	AssigneeText       string // the name of someone without an account
	LabelIDs           []uuid.UUID
	DueDate            *time.Time
	Estimate           *int32
	CycleID            *uuid.UUID

	labels []string
	// unknownCycle is what the row calls its cycle when the project has none with this name.
	unknownCycle string
}

// read turns a row into a work item, or says why that is impossible. The preview and the
// import both use it, so they never disagree.
func (m *mapping) read(p *surroundings, cells []string) (Item, []problem) {
	item := Item{StatusID: p.initial, Priority: "none"}
	var problems []problem
	refuse := func(value, message string, args ...any) {
		problems = append(problems, problem{fmt.Sprintf(message, args...), shorten(oneLine(value), shownValue)})
	}
	for n, field := range m.Fields {
		value := strings.TrimSpace(cells[n])
		if value == "" && field != fieldTitle {
			continue
		}
		switch field {
		case fieldTitle:
			item.Title = oneLine(value)
			switch {
			case item.Title == "":
				refuse("", "The title is empty")
			case utf8.RuneCountInString(item.Title) > maxTitle:
				refuse(value, "The title is longer than %d characters", maxTitle)
			}
		case fieldDescription:
			if item.Description = lines(value); utf8.RuneCountInString(item.Description) > maxDescription {
				refuse(value, "The description is longer than 20,000 characters")
			}
		case fieldStatus:
			id, ok := m.status(p, value)
			if !ok {
				refuse(value, "The status has no counterpart in the project")
			}
			item.StatusID = id
		case fieldPriority:
			word, ok := priority(value)
			if !ok {
				refuse(value, "The priority is not known")
			}
			item.Priority = word
		case fieldAssignee:
			name := oneLine(value)
			if name == "" {
				continue
			}
			id, ok := m.person(p, value)
			switch {
			case !ok:
				refuse(value, "Several people have this name")
			case id != nil:
				item.AssigneeID = id
			case utf8.RuneCountInString(name) > maxName:
				refuse(value, "The assignee is longer than %d characters", maxName)
			default:
				item.AssigneeText = name
			}
		case fieldLabels:
			for _, name := range splitLabels(value) {
				item.labels = append(item.labels, p.labelName(name))
			}
		case fieldDueDate:
			day, ok := csvfile.ParseDate(value, m.DateOrder)
			if !ok {
				refuse(value, "The due date is not a date")
			}
			item.DueDate = &day
		case fieldEstimate:
			points, ok := estimate(value)
			if !ok {
				refuse(value, "The estimate is not a whole number from 0 to %d", maxEstimate)
			}
			item.Estimate = &points
		case fieldCycle:
			if item.CycleID = m.cycle(p, value); item.CycleID == nil {
				item.unknownCycle = oneLine(value) // no reason to leave the row out
			}
		}
	}
	problems = append(problems, checkLabels(p, &item)...)
	for _, extra := range cells[len(m.Fields):] {
		if strings.TrimSpace(extra) != "" {
			refuse(extra, "The row has more values than there are columns")
			break
		}
	}
	return item, problems
}

// checkLabels drops names that a row has more often than there are labels with it, and refuses
// what no work item can have.
func checkLabels(p *surroundings, item *Item) (problems []problem) {
	seen := map[string]int{}
	var kind string
	item.labels = slices.DeleteFunc(item.labels, func(name string) bool {
		k := strings.ToLower(name)
		n, found := seen[k], p.labels[k]
		if n > 0 && n >= len(found) {
			return true
		}
		seen[k]++
		if n < len(found) && p.types[found[n]] {
			if kind != "" {
				problems = append(problems, problem{"A work item has only one label of the group Type", shorten(kind+", "+name, shownValue)})
			}
			kind = name
		}
		if utf8.RuneCountInString(name) > maxLabel {
			problems = append(problems, problem{fmt.Sprintf("A label is longer than %d characters", maxLabel), shorten(name, shownValue)})
		}
		return false
	})
	if len(item.labels) > maxLabels {
		problems = append(problems, problem{fmt.Sprintf("The row has more than %d labels", maxLabels), shorten(strings.Join(item.labels, ", "), shownValue)})
	}
	return problems
}

// splitLabels returns the names in a cell as they are written.
func splitLabels(value string) (names []string) {
	for _, name := range export.SplitNames(value) {
		if name = oneLine(name); name != "" {
			names = append(names, name)
		}
	}
	return names
}

// wholeNumber has one or two zeros at most after the comma or dot. With three, it is 1,000.
var wholeNumber = regexp.MustCompile(`^([0-9]+)(?:[.,]0{1,2})?$`)

// estimate reads a whole number, also one that a spreadsheet wrote as 5.0 or 5,00.
func estimate(value string) (int32, bool) {
	found := wholeNumber.FindStringSubmatch(value)
	if found == nil {
		return 0, false
	}
	points, err := strconv.ParseInt(found[1], 10, 32)
	return int32(points), err == nil && points <= maxEstimate
}

// labelNames returns the names of all labels in the rows, each one once: as they are written,
// and without extra spaces.
func (m *mapping) labelNames(rows []row) []string {
	names := map[string]string{}
	for _, value := range m.values(rows, fieldLabels) {
		for _, written := range splitLabels(value) {
			for _, name := range []string{written, collapse(written)} {
				if utf8.RuneCountInString(name) <= maxLabel {
					names[strings.ToLower(name)] = name
				}
			}
		}
	}
	return slices.Sorted(maps.Values(names))
}

// row is a row of the file.
type row struct {
	Number int32
	Cells  []string
}

// values returns what the rows have in the columns of a field, without empty ones.
func (m *mapping) values(rows []row, field string) (values []string) {
	for n, f := range m.Fields {
		if f != field {
			continue
		}
		for _, r := range rows {
			if value := strings.TrimSpace(r.Cells[n]); value != "" {
				values = append(values, value)
			}
		}
	}
	return values
}

// counted is a value of the file, as its first row writes it, and how many rows have it.
type counted struct {
	Value string
	Rows  int
}

// count returns every value once, in the order of the file.
func count(values []string) (list []*counted) {
	byKey := map[string]*counted{}
	for _, value := range values {
		k := key(value)
		if byKey[k] == nil {
			byKey[k] = &counted{Value: oneLine(value)}
			list = append(list, byKey[k])
		}
		byKey[k].Rows++
	}
	return list
}

// What someone still has to decide before the import can go on.
const (
	missingTitle    = "title"        // no column is the title
	missingColumn   = "status_value" // too many values for a status
	missingStatuses = "statuses"
	missingPeople   = "people"
	missingOrder    = "date_order"
)

// review is what the values of the file mean with a mapping.
type review struct {
	statuses []statusValue
	people   []personValue
	// askOrder is true when only a person can say what comes first in the dates.
	askOrder bool
	missing  []string
	// settled is the mapping with every decision that follows from the project written down,
	// so that later changes of the project do not change what somebody has confirmed.
	settled mapping
}

type statusValue struct {
	*counted
	id *uuid.UUID
}

type personValue struct {
	*counted
	// candidates are those the value can mean. Exactly one needs no decision.
	candidates []uuid.UUID
	id         *uuid.UUID
	decided    bool
}

// review checks the mapping against the file and the project.
func (m *mapping) review(p *surroundings, rows []row) review {
	r := review{settled: mapping{Fields: m.Fields, Statuses: map[string]uuid.UUID{}, People: map[string]*uuid.UUID{}, Cycles: map[string]uuid.UUID{}}}
	miss := func(what string) {
		if !slices.Contains(r.missing, what) {
			r.missing = append(r.missing, what)
		}
	}
	if !slices.Contains(m.Fields, fieldTitle) {
		miss(missingTitle)
	}
	statuses := count(m.values(rows, fieldStatus))
	if len(statuses) > maxStatusValues {
		miss(missingColumn)
		statuses = nil
	}
	for _, value := range statuses {
		found := statusValue{counted: value}
		if id, ok := m.status(p, value.Value); ok {
			found.id, r.settled.Statuses[key(value.Value)] = &id, id
		} else {
			miss(missingStatuses)
		}
		r.statuses = append(r.statuses, found)
	}
	for _, value := range count(m.values(rows, fieldAssignee)) {
		found := personValue{counted: value, candidates: p.match(value.Value)}
		if found.id, found.decided = m.person(p, value.Value); found.decided {
			r.settled.People[key(value.Value)] = found.id
		} else {
			miss(missingPeople)
		}
		r.people = append(r.people, found)
	}
	for _, value := range m.values(rows, fieldCycle) {
		if id, ok := p.cycleNamed[key(value)]; ok {
			r.settled.Cycles[key(value)] = id
		}
	}
	// What the dates say themselves counts more than a decision about another column.
	if r.settled.DateOrder, r.askOrder = csvfile.FindOrder(m.values(rows, fieldDueDate)); r.askOrder {
		if r.settled.DateOrder = m.DateOrder; m.DateOrder == csvfile.Unknown {
			miss(missingOrder)
		}
	}
	return r
}

// basis identifies what someone saw in the preview. It changes when the project has changed
// in a way that gives the rows another status, assignee or cycle.
func (r *review) basis(p *surroundings) (string, error) {
	b, err := json.Marshal([]any{r.settled, p.initial, r.missing})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), err
}
