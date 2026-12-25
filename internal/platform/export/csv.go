package export

import (
	"encoding/csv"
	"io"
	"strconv"
	"strings"
)

// Cell is one value of a CSV file.
type Cell struct {
	text   string
	number bool
}

// Text returns a cell that a spreadsheet never runs as a formula.
func Text(value string) Cell { return Cell{text: value} }

// Number returns a cell with a number, also a negative one, or an empty cell.
func Number(value *int32) Cell {
	if value == nil {
		return Cell{}
	}
	return Cell{text: strconv.Itoa(int(*value)), number: true}
}

// CSV writes a CSV file that is safe to open in a spreadsheet.
type CSV struct {
	csv  *csv.Writer
	bom  io.Writer // until the first row
	line []string
}

// NewCSV returns a writer for a new file.
func NewCSV(w io.Writer, delimiter rune) *CSV {
	c := &CSV{csv: csv.NewWriter(w), bom: w}
	c.csv.Comma, c.csv.UseCRLF = delimiter, true
	return c
}

// Header writes the names of the columns.
func (c *CSV) Header(columns []string) error {
	cells := make([]Cell, len(columns))
	for n, name := range columns {
		cells[n] = Text(name)
	}
	return c.Write(cells...)
}

// Write writes one row.
func (c *CSV) Write(cells ...Cell) error {
	if c.bom != nil {
		// The byte order mark tells spreadsheets that the file is UTF-8.
		if _, err := io.WriteString(c.bom, "\uFEFF"); err != nil {
			return err
		}
		c.bom = nil
	}
	c.line = c.line[:0]
	for _, cell := range cells {
		if !cell.number {
			cell.text = Neutralize(cell.text)
		}
		c.line = append(c.line, cell.text)
	}
	return c.csv.Write(c.line)
}

// Flush writes what is still in memory. Call it at the end.
func (c *CSV) Flush() error {
	c.csv.Flush()
	return c.csv.Error()
}

// startsFormula reports whether a spreadsheet may take a value for a formula, apart from any
// apostrophes before it.
func startsFormula(value string) bool {
	value = strings.TrimLeft(value, "'")
	return value != "" && strings.IndexByte("=+-@\t\r\n", value[0]) >= 0
}

// Neutralize keeps a spreadsheet from running a value as a formula: after an apostrophe, it
// is text. A value that looks as if this had been done already gets another one, so that
// Original always returns what was there before.
func Neutralize(value string) string {
	if startsFormula(value) {
		return "'" + value
	}
	return value
}

// Original undoes Neutralize.
func Original(value string) string {
	if strings.HasPrefix(value, "'") && startsFormula(value) {
		return value[1:]
	}
	return value
}

const separators = ",;\n"

// JoinNames puts several names into one cell. A name that has a separator in it is in
// quotation marks.
func JoinNames(names []string) string {
	quoted := make([]string, len(names))
	for n, name := range names {
		if quoted[n] = name; strings.ContainsAny(name, separators) || strings.HasPrefix(name, `"`) {
			quoted[n] = `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
		}
	}
	return strings.Join(quoted, ", ")
}

// SplitNames undoes JoinNames. It also understands semicolons and line breaks between names.
func SplitNames(cell string) (names []string) {
	for cell != "" {
		cell = strings.TrimLeft(cell, " \t\r"+separators)
		name, rest, ok := cutQuoted(cell)
		if !ok {
			end := strings.IndexAny(cell, separators)
			if end < 0 {
				end = len(cell)
			}
			name, rest = cell[:end], cell[end:]
		}
		if name = strings.TrimSpace(name); name != "" {
			names = append(names, name)
		}
		cell = rest
	}
	return names
}

// cutQuoted returns the name in quotation marks at the start of a cell. Quotation marks that
// do not enclose a whole name belong to the name.
func cutQuoted(cell string) (name, rest string, ok bool) {
	if !strings.HasPrefix(cell, `"`) {
		return "", "", false
	}
	for end := 1; end < len(cell); end++ {
		if cell[end] != '"' {
			continue
		}
		if strings.HasPrefix(cell[end+1:], `"`) {
			end++
			continue
		}
		rest = strings.TrimLeft(cell[end+1:], " \t\r")
		if rest != "" && !strings.ContainsRune(separators, rune(rest[0])) {
			return "", "", false
		}
		return strings.ReplaceAll(cell[1:end], `""`, `"`), rest, true
	}
	return "", "", false
}
