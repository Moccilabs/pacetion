package export

import (
	"bufio"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
)

// writeReadme explains the files to whoever opens the ZIP file.
func (r *Registry) writeReadme(w *bufio.Writer, at time.Time, files []file, withheld, missing []string) error {
	line := func(format string, args ...any) { fmt.Fprintf(w, format+"\r\n", args...) } // some editors on Windows need both
	line("PACETION WORKSPACE EXPORT")
	line("")
	line("Made on %s UTC. Everything in it is from this one moment.", at.UTC().Format("2 January 2006 at 15:04"))
	line("It contains private projects, archived work, names and email addresses, also of people who")
	line("were invited or have left. Keep it private.")
	line("")
	line("")
	line("csv/ - FOR PEOPLE AND SPREADSHEETS")
	line("")
	for _, s := range r.sheets {
		folder := ""
		if s.PerProject {
			folder = "<project>/"
		}
		line("csv/%s%s.csv", folder, s.Name)
		line("    %s", s.About)
	}
	line("")
	line("The files are UTF-8, with commas between the values. Dates are written as year-month-day.")
	line("A value that a spreadsheet would run as a formula starts with an apostrophe (').")
	line("To bring the work items of a project back into Pacetion, import its work-items.csv under")
	line("Settings > Import & export. First remove the rows with a date in the column Archived: they")
	line("would come back as open work. Export, above the list of a project, leaves them out for you.")
	line("Pacetion takes away the apostrophes, and reads up to 10,000 rows and 10 MB at once. Split a")
	line("larger file first.")
	line("")
	line("")
	line("json/ - EVERYTHING, FOR PROGRAMS")
	line("")
	about := map[string]string{}
	for name, t := range r.tables {
		about[name] = t.About
	}
	for name, v := range r.views {
		about[name] = v.About
	}
	for _, name := range slices.Sorted(maps.Keys(about)) {
		line("json/%s.json", name)
		line("    %s", about[name])
	}
	line("")
	line("Each file is a list with one object per line. IDs connect them: the project_id of a work item")
	line("is the id of a project. Values are exactly as they are stored, and times are in UTC.")
	line("")
	line("")
	for _, f := range r.files {
		line("%s/ - WHAT PEOPLE HAVE UPLOADED", f.Folder)
		line("")
		line("%s", f.About)
		line("")
		line("")
	}
	line("NOT IN THE EXPORT")
	line("")
	line("Passwords, sessions and anything else that lets someone sign in.")
	for _, text := range withheld {
		line("%s, which only these people can see.", text)
	}
	for _, name := range slices.Sorted(maps.Keys(r.skipped)) {
		line("%s: %s", name, r.skipped[name])
	}
	for _, name := range slices.Sorted(maps.Keys(r.tables)) {
		for _, column := range slices.Sorted(maps.Keys(r.tables[name].LeftOut)) {
			line("%s in %s: %s", column, name, r.tables[name].LeftOut[column])
		}
	}
	for _, text := range missing {
		line("%s", text)
	}
	line("")
	line("")
	line("ROWS IN EACH FILE, AND FILES IN EACH FOLDER")
	line("")
	for _, f := range files {
		line("%s%s %d", f.name, strings.Repeat(" ", max(0, 40-len(f.name))), f.rows)
	}
	return nil // bufio keeps an error until the file is finished
}
