// Package migrations embeds the database schema.
package migrations

import (
	"embed"
	"strings"
)

//go:embed *.sql
var FS embed.FS

//go:embed global_tables.txt
var globalTables string

// GlobalTables lists the tables that intentionally have no Row-Level Security policy.
func GlobalTables() []string {
	var names []string
	for line := range strings.Lines(globalTables) {
		line = strings.TrimSpace(line)
		if line != "" && !strings.HasPrefix(line, "#") {
			names = append(names, line)
		}
	}
	return names
}
