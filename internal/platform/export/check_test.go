package export

import (
	"slices"
	"testing"
)

func TestColumnProblems(t *testing.T) {
	table := Table{Name: "x", Columns: "id name key_hash gone", LeftOut: map[string]string{"token": "It opens the door.", "seed": ""}}
	got := table.problems([]string{"id", "workspace_id", "name", "key_hash", "token", "seed", "new"})
	want := []string{
		"column key_hash of table x looks like a secret, which is never exported",
		"column seed of table x is left out without a reason",
		"column new of table x has to be exported, or left out with a reason, in the export.go of its module",
		"table x has no column gone",
	}
	if !slices.Equal(got, want) {
		t.Errorf("problems %q", got)
	}
}
