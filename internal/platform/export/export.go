// Package export collects what a workspace takes along when it leaves (INV-4). Every module
// registers its tables here, or says why one stays behind. A test compares that with the
// schema, so that no later table is forgotten.
package export

import (
	"archive/zip"
	"bufio"
	"context"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Table is a table that becomes json/<Name>.json, with one object per row.
type Table struct {
	Name string
	// About explains it to people, in English.
	About string
	// Columns are the ones to export, separated by spaces. workspace_id never is one of them,
	// because it is the same in every row.
	Columns string
	// Values has SQL for columns whose own value is not the whole truth.
	Values map[string]string
	// LeftOut says for every other column why it is not in the export.
	LeftOut map[string]string
	// Order has the columns that identify a row, separated by commas. Without it, that is id.
	Order string
	// Where finds the rows of the workspace $1. Without it, that is workspace_id = $1.
	Where string
	// Private says that some rows belong to one person each.
	Private *Private
	// When tells whether this installation has such data at all. Without it, it always does.
	When Condition
}

// Private is about rows that nobody but one person may see, not even an Owner. The export has those
// of the person who asked for it, and says of the others only how many there are.
type Private struct {
	// Owner is the column with the ID of the person. It is empty in rows that are not private.
	Owner string
	// About calls the rows of other people by their name in a sentence such as "3 personal views".
	About string
}

// Condition looks at the installation from inside the workspace that is exported.
type Condition func(ctx context.Context, tx pgx.Tx) (bool, error)

// View becomes json/<Name>.json too, for data that no single table of the workspace has.
type View struct {
	Name, About string
	// Query returns the rows of the workspace $1.
	Query string
}

// Sheet is a CSV file for people: csv/<Name>.csv, or csv/<project>/<Name>.csv for each project.
type Sheet struct {
	Name, About string
	PerProject  bool
	Columns     []string
	// Rows calls write once per row. projectID is only set for a sheet per project. It must
	// not keep all rows in memory.
	Rows func(ctx context.Context, tx pgx.Tx, workspaceID, projectID uuid.UUID, write func(cells ...Cell) error) error
	// When is the same as in Table.
	When Condition
}

// Files are what cannot be a row: each becomes one file in a folder of its own.
type Files struct {
	// Title says what is in the folder, in upper case.
	Folder, Title, About string
	// Text says that the files are worth compressing. What people upload mostly is compressed already.
	Text bool
	// Rows calls write for one file after the other, and returns what to say about those that are
	// not there. Names can have folders.
	Rows func(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, write func(name string, at time.Time, content io.Reader) error) (missing []string, err error)
}

// Registry knows everything that belongs to a workspace.
type Registry struct {
	tables  map[string]Table
	views   map[string]View
	sheets  []Sheet
	files   []Files
	skipped map[string]string
}

// NewRegistry returns an empty registry.
func NewRegistry() *Registry {
	return &Registry{tables: map[string]Table{}, views: map[string]View{}, skipped: map[string]string{}}
}

// Add registers tables.
func (r *Registry) Add(tables ...Table) {
	for _, t := range tables {
		r.tables[t.Name] = t
	}
}

// AddView registers a view.
func (r *Registry) AddView(v View) { r.views[v.Name] = v }

// AddSheet registers CSV files.
func (r *Registry) AddSheet(s Sheet) { r.sheets = append(r.sheets, s) }

// AddFiles registers a folder with files.
func (r *Registry) AddFiles(f Files) { r.files = append(r.files, f) }

// LeaveOut says why a table is not in the export.
func (r *Registry) LeaveOut(table, reason string) { r.skipped[table] = reason }

// Project is a project of the workspace. Its sheets are in a folder with the identifier.
type Project struct {
	ID         uuid.UUID
	Identifier string
}

// Write writes everything that requester may take along as a ZIP file and returns how many rows each table and view has.
// All numbers fit together when tx is from tenancy.InSnapshot. Rows go straight from the
// database into the file, so the size of the workspace does not matter for the memory.
func (r *Registry) Write(ctx context.Context, tx pgx.Tx, w io.Writer, workspaceID, requester uuid.UUID, projects []Project, at time.Time) (map[string]int, error) {
	if _, err := tx.Exec(ctx, "SELECT set_config('TimeZone', 'UTC', true)"); err != nil {
		return nil, err
	}
	r, err := r.applicable(ctx, tx)
	if err != nil {
		return nil, err
	}
	z := &archive{zip: zip.NewWriter(w), at: at}
	counts := map[string]int{}
	queries, args := map[string]string{}, map[string][]any{}
	var withheld []string
	for name, t := range r.tables {
		queries[name], args[name] = t.query(), []any{workspaceID}
		if t.Private == nil {
			continue
		}
		args[name] = append(args[name], requester)
		var others int
		if err := tx.QueryRow(ctx, t.countOthers(), args[name]...).Scan(&others); err != nil {
			return nil, fmt.Errorf("count the private rows of %s: %w", name, err)
		}
		withheld = append(withheld, fmt.Sprintf("%d %s", others, t.Private.About))
	}
	slices.Sort(withheld)
	for name, v := range r.views {
		queries[name], args[name] = v.Query, []any{workspaceID}
	}
	for _, name := range slices.Sorted(maps.Keys(queries)) {
		err := z.file("json/"+name+".json", func(w *bufio.Writer) (int, error) {
			n, err := writeJSON(ctx, tx, w, queries[name], args[name]...)
			counts[name] = n
			return n, err
		})
		if err != nil {
			return nil, err
		}
	}
	for _, s := range r.sheets {
		if !s.PerProject {
			if err := z.sheet(ctx, tx, "csv/", s, workspaceID, uuid.Nil); err != nil {
				return nil, err
			}
			continue
		}
		for _, p := range projects {
			if err := z.sheet(ctx, tx, "csv/"+Folder(p.Identifier)+"/", s, workspaceID, p.ID); err != nil {
				return nil, err
			}
		}
	}
	var missing []string
	for _, f := range r.files {
		some, err := z.folder(ctx, tx, f, workspaceID)
		if err != nil {
			return nil, err
		}
		missing = append(missing, some...)
	}
	files := z.files
	if err := z.file("README.txt", func(w *bufio.Writer) (int, error) { return 0, r.writeReadme(w, at, files, withheld, missing) }); err != nil {
		return nil, err
	}
	return counts, z.zip.Close()
}

// applicable returns the registry without what this installation does not have, so that the export
// does not mention it either.
func (r *Registry) applicable(ctx context.Context, tx pgx.Tx) (*Registry, error) {
	tables, sheets := map[string]Table{}, []Sheet(nil)
	for name, t := range r.tables {
		if ok, err := t.When.holds(ctx, tx); err != nil {
			return nil, fmt.Errorf("export %s: %w", name, err)
		} else if ok {
			tables[name] = t
		}
	}
	for _, s := range r.sheets {
		if ok, err := s.When.holds(ctx, tx); err != nil {
			return nil, fmt.Errorf("export %s: %w", s.Name, err)
		} else if ok {
			sheets = append(sheets, s)
		}
	}
	applicable := *r
	applicable.tables, applicable.sheets = tables, sheets
	return &applicable, nil
}

func (c Condition) holds(ctx context.Context, tx pgx.Tx) (bool, error) {
	if c == nil {
		return true, nil
	}
	return c(ctx, tx)
}

func (t Table) query() string {
	columns := strings.Fields(t.Columns)
	for n, name := range columns {
		columns[n] = pgx.Identifier{name}.Sanitize()
		if value := t.Values[name]; value != "" {
			columns[n] = "(" + value + ") AS " + columns[n]
		}
	}
	where, order := t.where(), t.Order
	if t.Private != nil {
		owner := pgx.Identifier{t.Private.Owner}.Sanitize()
		where = fmt.Sprintf("(%s) AND (%s IS NULL OR %s = $2)", where, owner, owner)
	}
	if order == "" {
		order = "id"
	}
	return fmt.Sprintf("SELECT %s FROM %s WHERE %s ORDER BY %s", strings.Join(columns, ", "), pgx.Identifier{t.Name}.Sanitize(), where, order)
}

func (t Table) where() string {
	if t.Where == "" {
		return "workspace_id = $1"
	}
	return t.Where
}

// countOthers counts the private rows of everyone but $2.
func (t Table) countOthers() string {
	owner := pgx.Identifier{t.Private.Owner}.Sanitize()
	return fmt.Sprintf("SELECT count(*) FROM %s WHERE (%s) AND %s IS NOT NULL AND %s <> $2", pgx.Identifier{t.Name}.Sanitize(), t.where(), owner, owner)
}

// writeJSON writes a list with one object per line.
func writeJSON(ctx context.Context, tx pgx.Tx, w *bufio.Writer, query string, args ...any) (count int, err error) {
	rows, err := tx.Query(ctx, "SELECT row_to_json(r)::text FROM ("+query+") r", args...)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	separator := "[\n"
	for rows.Next() {
		_, _ = w.WriteString(separator) // bufio keeps the first error for the next call
		if _, err := w.Write(rows.RawValues()[0]); err != nil {
			return count, err
		}
		separator = ",\n"
		count++
	}
	if err := rows.Err(); err != nil {
		return count, err
	}
	if count == 0 {
		_, err = w.WriteString("[]\n")
	} else {
		_, err = w.WriteString("\n]\n")
	}
	return count, err
}

// Folder returns the name of the folder of a project. Windows cannot unpack a few names.
func Folder(identifier string) string {
	switch identifier {
	case "CON", "PRN", "AUX", "NUL":
		return identifier + "_"
	}
	if port := strings.TrimLeft(identifier, "COMLPT"); len(port) == 1 && port >= "0" && port <= "9" && (identifier == "COM"+port || identifier == "LPT"+port) {
		return identifier + "_"
	}
	return identifier
}

// archive is a ZIP file that is being written.
type archive struct {
	zip   *zip.Writer
	at    time.Time
	files []file
}

type file struct {
	name string
	rows int
}

func (a *archive) file(name string, write func(w *bufio.Writer) (rows int, err error)) error {
	entry, err := a.zip.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate, Modified: a.at})
	if err != nil {
		return err
	}
	w := bufio.NewWriter(entry)
	rows, err := write(w)
	if err == nil {
		err = w.Flush()
	}
	if err != nil {
		return fmt.Errorf("export %s: %w", name, err)
	}
	a.files = append(a.files, file{name, rows})
	return nil
}

func (a *archive) folder(ctx context.Context, tx pgx.Tx, f Files, workspaceID uuid.UUID) ([]string, error) {
	count, method := 0, zip.Store
	if f.Text {
		method = zip.Deflate
	}
	missing, err := f.Rows(ctx, tx, workspaceID, func(name string, at time.Time, content io.Reader) error {
		entry, err := a.zip.CreateHeader(&zip.FileHeader{Name: f.Folder + "/" + name, Method: method, Modified: at})
		if err != nil {
			return err
		}
		count++
		_, err = io.Copy(entry, content)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("export %s: %w", f.Folder, err)
	}
	a.files = append(a.files, file{f.Folder + "/", count})
	return missing, nil
}

func (a *archive) sheet(ctx context.Context, tx pgx.Tx, folder string, s Sheet, workspaceID, projectID uuid.UUID) error {
	return a.file(folder+s.Name+".csv", func(w *bufio.Writer) (rows int, err error) {
		out := NewCSV(w, ',')
		if err := out.Header(s.Columns); err != nil {
			return 0, err
		}
		err = s.Rows(ctx, tx, workspaceID, projectID, func(cells ...Cell) error {
			rows++
			return out.Write(cells...)
		})
		if err != nil {
			return rows, err
		}
		return rows, out.Flush()
	})
}
