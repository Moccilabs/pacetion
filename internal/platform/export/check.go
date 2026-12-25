package export

import (
	"context"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
)

// secret matches the names of columns that must never be exported.
var secret = regexp.MustCompile(`(^|_)(hash|token|secret|password|key|link)s?(_|$)`)

// Problems compares the registry with the schema: every table with a workspace_id, and every
// column of those that are exported, is registered or left out with a reason.
func (r *Registry) Problems(ctx context.Context, db interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}) (problems []string, err error) {
	rows, err := db.Query(ctx, `
		SELECT c.relname, array_agg(a.attname::text ORDER BY a.attnum)
		FROM pg_class c JOIN pg_attribute a ON a.attrelid = c.oid AND a.attnum > 0 AND NOT a.attisdropped
		WHERE c.relnamespace = 'public'::regnamespace AND c.relkind IN ('r', 'p')
		GROUP BY c.relname`)
	if err != nil {
		return nil, err
	}
	schema := map[string][]string{}
	var name string
	var columns []string
	if _, err := pgx.ForEachRow(rows, []any{&name, &columns}, func() error {
		schema[name] = slices.Clone(columns)
		return nil
	}); err != nil {
		return nil, err
	}

	report := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }
	for _, name := range slices.Sorted(maps.Keys(schema)) {
		t, exported := r.tables[name]
		_, skipped := r.skipped[name]
		switch {
		case exported && skipped:
			report("table %s is both exported and left out", name)
		case exported:
			problems = append(problems, t.problems(schema[name])...)
		case !skipped && slices.Contains(schema[name], "workspace_id"):
			report("table %s is not in the export of a workspace (INV-4): the module that owns it has to add it, "+
				"or leave it out with a reason, in its export.go", name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(r.tables)) {
		if schema[name] == nil {
			report("table %s is exported, but does not exist", name)
		}
		if r.tables[name].About == "" {
			report("table %s has no explanation for people", name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(r.skipped)) {
		if schema[name] == nil {
			report("table %s is left out, but does not exist", name)
		}
		if r.skipped[name] == "" {
			report("table %s is left out without a reason", name)
		}
	}
	return problems, nil
}

func (t Table) problems(columns []string) (problems []string) {
	exported := strings.Fields(t.Columns)
	for _, name := range columns {
		reason, leftOut := t.LeftOut[name]
		switch {
		case name == "workspace_id":
		case slices.Contains(exported, name) == leftOut:
			problems = append(problems, fmt.Sprintf("column %s of table %s has to be exported, or left out with a reason, in the export.go of its module", name, t.Name))
		case leftOut && reason == "":
			problems = append(problems, fmt.Sprintf("column %s of table %s is left out without a reason", name, t.Name))
		case !leftOut && secret.MatchString(name):
			problems = append(problems, fmt.Sprintf("column %s of table %s looks like a secret, which is never exported", name, t.Name))
		}
	}
	for _, name := range slices.Concat(exported, slices.Collect(maps.Keys(t.LeftOut))) {
		if !slices.Contains(columns, name) {
			problems = append(problems, fmt.Sprintf("table %s has no column %s", t.Name, name))
		}
	}
	return problems
}
