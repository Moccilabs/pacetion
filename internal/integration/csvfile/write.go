package csvfile

import (
	"bytes"

	"github.com/Moccilabs/pacetion/internal/platform/export"
)

// Write returns a file that Read and spreadsheets understand.
func Write(delimiter rune, rows [][]string) ([]byte, error) {
	var b bytes.Buffer
	w := export.NewCSV(&b, delimiter)
	for _, row := range rows {
		cells := make([]export.Cell, len(row))
		for n, value := range row {
			cells[n] = export.Text(value)
		}
		if err := w.Write(cells...); err != nil {
			return nil, err
		}
	}
	err := w.Flush()
	return b.Bytes(), err
}
