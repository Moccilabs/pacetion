// Package worklist describes a list of work items: its filters, its order, and how a saved view
// shows it. The API reads the same types from the parameters of a list and from the settings of a
// view, so whatever the list can do, a view can keep.
package worklist

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
)

// Values of filters that are no IDs.
const (
	// Nobody stands for work items without an assignee.
	Nobody = "none"
	// Me stands for whoever looks at the list.
	Me = "me"
	// NoCycle stands for work items without a cycle.
	NoCycle = "none"
	// ActiveCycle stands for the cycle that is active now, or several if one has not been completed.
	ActiveCycle = "active"
	// AddedLate stands for work items that came into a cycle after its first day.
	AddedLate = "added"
)

// Filters say which work items a list has. Several values of one filter mean any of them.
type Filters struct {
	Status    []uuid.UUID `query:"status" json:"status,omitempty" nullable:"false" maxItems:"100" doc:"Only work items with one of these statuses."`
	Priority  []string    `query:"priority" json:"priority,omitempty" nullable:"false" enum:"none,low,medium,high,urgent" maxItems:"5"`
	Assignee  []string    `query:"assignee" json:"assignee,omitempty" nullable:"false" maxItems:"100" doc:"IDs of people, me for whoever asks, or none for work items of nobody."`
	Label     []uuid.UUID `query:"label" json:"label,omitempty" nullable:"false" maxItems:"100" doc:"Only work items with at least one of these labels."`
	Cycle     []string    `query:"cycle" json:"cycle,omitempty" nullable:"false" maxItems:"100" doc:"IDs of cycles, active for the cycle that is active now, or none for work items without a cycle."`
	Due       []string    `query:"due" json:"due,omitempty" nullable:"false" enum:"overdue,this_week,none" maxItems:"3" doc:"overdue for work items that are not completed after their due date, this_week for those due from the first to the last day of this week, or none for those without a due date. The workspace decides which day it is and when a week starts."`
	Scope     string      `query:"scope" json:"scope,omitempty" maxLength:"100" doc:"Together with the ID of one cycle in cycle: added for the work items that came into it after its first day, or the ID of the earlier cycle that they were carried over from."`
	Title     string      `query:"title" json:"title,omitempty" maxLength:"255" pattern:"^[^\\p{Cc}]*$" patternDescription:"text on one line" doc:"Part of the title."`
	Completed Included    `query:"completed" json:"completed" required:"false" doc:"Whether work items in a status that means done are listed too."`
}

// Order says in which order a list is.
type Order struct {
	Sort      string `query:"sort" json:"sort,omitempty" enum:"due_date,priority,created,updated,manual,number,title,status,assignee,estimate,cycle" default:"due_date" doc:"number is the one in the code. Work items without a value always come last."`
	Direction string `query:"order" json:"order,omitempty" enum:"asc,desc" doc:"Without it, urgent work items and those created or updated last come first, and everything else goes up."`
}

// Descending reports whether the largest value comes first.
func (o Order) Descending() bool {
	if o.Direction != "" {
		return o.Direction == "desc"
	}
	return o.Sort == "priority" || o.Sort == "created" || o.Sort == "updated"
}

// Format is the number of the form that ViewSettings have now. A form that older code could
// misunderstand gets another one.
const Format = 1

// ViewSettings are what a saved view keeps. They never hold results or names, only IDs.
type ViewSettings struct {
	Format int `json:"format" enum:"1" doc:"The form that these settings have."`
	Filters
	Order
	GroupBy string   `json:"group_by,omitempty" enum:"none,status,priority,assignee,cycle" default:"none"`
	Columns []string `json:"columns" nullable:"false" enum:"status,priority,assignee,labels,estimate,due_date,cycle,created,updated" uniqueItems:"true" maxItems:"9" doc:"The columns of the table in their order. The code and the title always come before them."`
}

// ParseSettings reads settings as they are stored.
func ParseSettings(stored []byte) (s ViewSettings, err error) {
	if err = json.Unmarshal(stored, &s); err != nil {
		return s, fmt.Errorf("read the settings of a view: %w", err)
	}
	if s.Format != Format {
		return s, fmt.Errorf("the settings of a view have the unknown format %d", s.Format)
	}
	return s, nil
}

// Invalid says what is wrong with one filter.
type Invalid struct{ Filter, Message string }

func (i *Invalid) Error() string { return i.Filter + ": " + i.Message }

// Check returns an *Invalid for a filter that no list understands. What a value stands for may
// still be gone, or hidden from whoever asks: then it finds nothing. It also writes all IDs in the
// one form that the API answers with, so that the same ID is always the same text.
func (f *Filters) Check() error {
	if _, _, err := f.People(uuid.Nil); err != nil {
		return err
	}
	if _, err := f.Cycles(); err != nil {
		return err
	}
	if _, err := f.CarriedFrom(); err != nil {
		return err
	}
	for _, values := range [][]string{f.Assignee, f.Cycle} {
		for n, value := range values {
			values[n] = canonical(value)
		}
	}
	f.Scope = canonical(f.Scope)
	return nil
}

// parseID reads an ID as the API writes it, in lower or upper case. uuid.Parse alone also takes
// forms that PostgreSQL does not know, such as urn:uuid:.
func parseID(value string) (uuid.UUID, error) {
	if len(value) != 36 {
		return uuid.Nil, errors.New("not 36 characters")
	}
	return uuid.Parse(value)
}

// canonical returns an ID in lower case, and any other value as it is.
func canonical(value string) string {
	if id, err := parseID(value); err == nil {
		return id.String()
	}
	return value
}

// People splits the filter by assignee into people and nobody. me is whoever asks.
func (f *Filters) People(me uuid.UUID) (ids []uuid.UUID, unassigned bool, err error) {
	ids = []uuid.UUID{}
	for _, value := range f.Assignee {
		switch value {
		case Nobody:
			unassigned = true
		case Me:
			ids = append(ids, me)
		default:
			id, err := parseID(value)
			if err != nil {
				return nil, false, &Invalid{"assignee", "expected the ID of a person, me or none"}
			}
			ids = append(ids, id)
		}
	}
	return ids, unassigned, nil
}

// CycleChoice is the filter by cycle.
type CycleChoice struct {
	IDs          []uuid.UUID
	None, Active bool
}

// Cycles splits the filter by cycle.
func (f *Filters) Cycles() (c CycleChoice, err error) {
	c.IDs = []uuid.UUID{}
	for _, value := range f.Cycle {
		switch value {
		case NoCycle:
			c.None = true
		case ActiveCycle:
			c.Active = true
		default:
			id, err := parseID(value)
			if err != nil {
				return c, &Invalid{"cycle", "expected the ID of a cycle, active or none"}
			}
			c.IDs = append(c.IDs, id)
		}
	}
	return c, nil
}

// CarriedFrom returns the earlier cycle in the filter scope, or an empty ID if there is none.
func (f *Filters) CarriedFrom() (from uuid.UUID, err error) {
	if f.Scope == "" {
		return from, nil
	}
	cycles, err := f.Cycles()
	if err != nil {
		return from, err
	}
	if len(f.Cycle) != 1 || len(cycles.IDs) != 1 {
		return from, &Invalid{"scope", "send the ID of one cycle with it"}
	}
	if f.Scope == AddedLate {
		return from, nil
	}
	if from, err = parseID(f.Scope); err != nil {
		return from, &Invalid{"scope", "expected added or the ID of a cycle"}
	}
	return from, nil
}

// Included is a bool that is true until somebody says otherwise. A plain bool with a default cannot
// be false in the body of a request: Huma takes that for a missing value.
type Included struct {
	Not   bool
	param bool
}

// MarshalJSON implements json.Marshaler.
func (i Included) MarshalJSON() ([]byte, error) { return json.Marshal(!i.Not) }

// UnmarshalJSON implements json.Unmarshaler.
func (i *Included) UnmarshalJSON(b []byte) error {
	included := true
	if err := json.Unmarshal(b, &included); err != nil {
		return err
	}
	i.Not = !included
	return nil
}

// Schema implements huma.SchemaProvider.
func (Included) Schema(huma.Registry) *huma.Schema {
	return &huma.Schema{Type: huma.TypeBoolean, Default: true}
}

// Receiver implements huma.ParamWrapper.
func (i *Included) Receiver() reflect.Value { return reflect.ValueOf(&i.param).Elem() }

// OnParamSet implements huma.ParamReactor.
func (i *Included) OnParamSet(isSet bool, _ any) { i.Not = isSet && !i.param }
