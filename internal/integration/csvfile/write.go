package csvfile

import (
	"bytes"
	"encoding/csv"
	"strings"
)

// formula lists what a spreadsheet may take for the start of a formula.
const formula = "=+-@\t\r"

// escape keeps a spreadsheet from running a value as a formula: after an apostrophe, it is text.
func escape(value string) string {
	if value != "" && strings.ContainsRune(formula, rune(value[0])) {
		return "'" + value
	}
	return value
}

// unescape undoes escape, so that a file from Pacetion can be imported again.
func unescape(value string) string {
	if len(value) > 1 && value[0] == '\'' && strings.ContainsRune(formula, rune(value[1])) {
		return value[1:]
	}
	return value
}

// Write returns a file that Read and spreadsheets understand. The byte order mark tells
// spreadsheets that it is UTF-8.
func Write(delimiter rune, rows [][]string) ([]byte, error) {
	var b bytes.Buffer
	b.Write(bom)
	w := csv.NewWriter(&b)
	w.Comma, w.UseCRLF = delimiter, true
	for _, row := range rows {
		safe := make([]string, len(row))
		for n, value := range row {
			safe[n] = escape(value)
		}
		if err := w.Write(safe); err != nil {
			return nil, err
		}
	}
	w.Flush()
	return b.Bytes(), w.Error()
}
