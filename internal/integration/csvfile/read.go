// Package csvfile reads the CSV files that spreadsheets and other tools write, and writes
// files that are safe to open in a spreadsheet.
package csvfile

import (
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/Moccilabs/pacetion/internal/platform/export"
)

const (
	// MaxBytes and MaxRows limit a file. The row with the names of the columns does not count.
	MaxBytes = 10 << 20
	MaxRows  = 10_000

	maxColumns = 200
	// sampleRows is how many rows decide what separates the values.
	sampleRows = 50
)

// Error says why a file cannot be read. Code never changes; Message is for people.
type Error struct{ Code, Message string }

func (e *Error) Error() string { return e.Message }

// File is what a CSV file holds.
type File struct {
	Delimiter rune
	Columns   []string // never empty, and no two are the same
	Rows      []Row
}

// Row is one row below the names of the columns.
type Row struct {
	// Number is the one that a spreadsheet shows next to the row. The first row has the names of the columns.
	Number int
	// Cells has a text for every column. It is longer when the row has values without a column.
	Cells []string
}

var bom = []byte("\uFEFF")

// Read reads a whole file. The values may be separated by commas, semicolons or tabs. The
// error is an *Error.
func Read(data []byte) (*File, error) {
	if len(data) > MaxBytes {
		return nil, &Error{"import_file_too_large", "This file is larger than 10 MB. Split it into smaller files."}
	}
	if err := checkText(data); err != nil {
		return nil, err
	}
	data = bytes.TrimPrefix(data, bom)
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, &Error{"import_file_empty", "This file is empty."}
	}
	file := &File{Delimiter: detectDelimiter(data)}
	r := newReader(data, file.Delimiter)
	header, err := r.next()
	if err != nil {
		return nil, explain(err)
	}
	if file.Columns, err = columns(header.Cells); err != nil {
		return nil, err
	}
	for {
		row, err := r.next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, explain(err)
		}
		if len(file.Rows) == MaxRows {
			return nil, &Error{"import_too_many_rows", "This file has more than 10,000 rows. Split it into smaller files."}
		}
		row.Cells = fit(row.Cells, len(file.Columns))
		file.Rows = append(file.Rows, row)
	}
	if len(file.Rows) == 0 {
		return nil, &Error{"import_no_rows", "This file has only the names of the columns, and no rows."}
	}
	return file, nil
}

func checkText(data []byte) error {
	notUTF8 := &Error{"import_not_utf8", "This file is not encoded as UTF-8. Save it as “CSV UTF-8” and try again."}
	switch {
	case bytes.HasPrefix(data, []byte{0xFF, 0xFE}), bytes.HasPrefix(data, []byte{0xFE, 0xFF}):
		return notUTF8 // UTF-16, which some spreadsheets call Unicode text
	case bytes.IndexByte(data, 0) >= 0, bytes.HasPrefix(data, []byte("PK\x03\x04")), bytes.HasPrefix(data, []byte("%PDF-")):
		return &Error{"import_not_csv", "This is not a CSV file. Save or download your spreadsheet as CSV and try again."}
	case !utf8.Valid(data):
		return notUTF8
	}
	return nil
}

func columns(cells []string) ([]string, error) {
	if len(cells) > maxColumns {
		return nil, &Error{"import_too_many_columns", fmt.Sprintf("This file has more than %d columns.", maxColumns)}
	}
	seen := map[string]bool{}
	names := make([]string, len(cells))
	for n, cell := range cells {
		name := strings.Join(strings.Fields(export.Original(cell)), " ")
		if name == "" {
			return nil, &Error{"import_column_without_name", fmt.Sprintf("Column %d has no name. The first row has to hold a name for every column.", n+1)}
		}
		if key := strings.ToLower(name); seen[key] {
			return nil, &Error{"import_column_twice", fmt.Sprintf("Two columns have the name “%s”. Give every column its own name.", name)}
		} else {
			seen[key] = true
		}
		names[n] = name
	}
	return names, nil
}

// fit adds the values that are missing at the end of a row, and drops empty ones that belong to no column.
func fit(cells []string, columns int) []string {
	for n, cell := range cells {
		cells[n] = export.Original(cell)
	}
	for len(cells) > columns && strings.TrimSpace(cells[len(cells)-1]) == "" {
		cells = cells[:len(cells)-1]
	}
	for len(cells) < columns {
		cells = append(cells, "")
	}
	return cells
}

// reader numbers the rows as a spreadsheet does: a value with line breaks takes one row, and
// an empty line takes one too.
type reader struct {
	csv    *csv.Reader
	data   []byte
	offset int64 // where the row before ended
	line   int   // how many lines that were
	number int
}

func newReader(data []byte, delimiter rune) *reader {
	r := csv.NewReader(bytes.NewReader(data))
	r.Comma, r.FieldsPerRecord = delimiter, -1
	return &reader{csv: r, data: data}
}

func (r *reader) next() (Row, error) {
	cells, err := r.csv.Read()
	if err != nil {
		return Row{}, err
	}
	start, _ := r.csv.FieldPos(0)
	r.number += start - r.line // the lines in between are empty
	end := r.csv.InputOffset()
	r.line += bytes.Count(r.data[r.offset:end], []byte("\n"))
	r.offset = end
	return Row{Number: r.number, Cells: cells}, nil
}

// explain turns an error of encoding/csv into one for people.
func explain(err error) error {
	var syntax *csv.ParseError
	if errors.As(err, &syntax) {
		return &Error{"import_quotes", fmt.Sprintf("Line %d has a quotation mark in the wrong place, or one that is never closed. "+
			"Values with quotation marks have to be in quotation marks themselves, with the inner ones doubled.", syntax.StartLine)}
	}
	return err
}

// detectDelimiter chooses the separator that gives most rows as many values as there are columns.
func detectDelimiter(data []byte) rune {
	best, bestShare, bestColumns := ',', -1.0, 1
	for _, delimiter := range []rune{',', ';', '\t'} {
		r := newReader(data, delimiter)
		header, err := r.next()
		if err != nil || len(header.Cells) < 2 {
			continue
		}
		rows, fitting := 1, 1
		for range sampleRows {
			row, err := r.next()
			if errors.Is(err, io.EOF) {
				break
			}
			rows++
			if err != nil {
				break
			}
			if len(row.Cells) == len(header.Cells) {
				fitting++
			}
		}
		share := float64(fitting) / float64(rows)
		if share > bestShare || share == bestShare && len(header.Cells) > bestColumns {
			best, bestShare, bestColumns = delimiter, share, len(header.Cells)
		}
	}
	return best
}
