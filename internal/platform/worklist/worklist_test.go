package worklist

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// E11-REQ-03
func TestSettingsComeBackAsTheyWere(t *testing.T) {
	t.Parallel()
	s := ViewSettings{
		Format: Format, Filters: Filters{Status: []uuid.UUID{uuid.New()}, Assignee: []string{Me, Nobody}, Due: []string{"this_week"}, Completed: Included{Not: true}},
		Order: Order{Sort: "title", Direction: "desc"}, GroupBy: "cycle", Columns: []string{"due_date", "status"},
	}
	stored, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ParseSettings(stored)
	if err != nil || !reflect.DeepEqual(got, s) {
		t.Errorf("%s comes back as %+v, %v", stored, got, err)
	}
	// What was saved before a filter existed does not have it, and shows completed work.
	if got, err := ParseSettings([]byte(`{"format": 1, "columns": []}`)); err != nil || got.Completed.Not {
		t.Errorf("short settings: %+v, %v", got, err)
	}
	if _, err := ParseSettings([]byte(`{"format": 2, "columns": []}`)); err == nil {
		t.Error("an unknown format is read as if it were known")
	}
}

func TestCheck(t *testing.T) {
	t.Parallel()
	id := uuid.NewString()
	for _, tc := range []struct {
		filters Filters
		wrong   string
	}{
		{Filters{}, ""},
		{Filters{Assignee: []string{Me, Nobody, id}, Cycle: []string{ActiveCycle, NoCycle, id}}, ""},
		{Filters{Cycle: []string{id}, Scope: AddedLate}, ""},
		{Filters{Cycle: []string{id}, Scope: id}, ""},
		{Filters{Assignee: []string{"Rafi"}}, "assignee"},
		{Filters{Cycle: []string{"next"}}, "cycle"},
		{Filters{Scope: AddedLate}, "scope"},
		{Filters{Cycle: []string{ActiveCycle}, Scope: AddedLate}, "scope"},
		{Filters{Cycle: []string{id, id}, Scope: AddedLate}, "scope"},
		{Filters{Cycle: []string{id}, Scope: "late"}, "scope"},
		{Filters{Assignee: []string{"urn:uuid:" + id}}, "assignee"},
		{Filters{Assignee: []string{"{" + id + "}"}}, "assignee"},
		{Filters{Assignee: []string{strings.ReplaceAll(id, "-", "")}}, "assignee"},
		{Filters{Cycle: []string{"x" + id + "x"}}, "cycle"},
		{Filters{Cycle: []string{id}, Scope: "urn:uuid:" + id}, "scope"},
	} {
		var invalid *Invalid
		err := tc.filters.Check()
		if got := errors.As(err, &invalid); got != (tc.wrong != "") || got && invalid.Filter != tc.wrong {
			t.Errorf("%+v: %v, want a problem with %q", tc.filters, err, tc.wrong)
		}
	}
}

func TestCheckWritesIDsInOneForm(t *testing.T) {
	t.Parallel()
	id := uuid.NewString()
	upper := strings.ToUpper(id)
	f := Filters{Assignee: []string{Me, upper, Nobody}, Cycle: []string{upper}, Scope: upper}
	if err := f.Check(); err != nil {
		t.Fatal(err)
	}
	if want := (Filters{Assignee: []string{Me, id, Nobody}, Cycle: []string{id}, Scope: id}); !reflect.DeepEqual(f, want) {
		t.Errorf("%+v, want %+v", f, want)
	}
}
