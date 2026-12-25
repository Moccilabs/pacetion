package httpapi

import (
	"encoding/json"
	"time"

	"github.com/danielgtaylor/huma/v2"
)

// Date is a day without a time, such as a due date. It means the same day in every timezone.
type Date struct{ time.Time }

// NewDate returns the day of a column of the type date.
func NewDate(t *time.Time) *Date {
	if t == nil {
		return nil
	}
	return &Date{*t}
}

// Stored returns what a column of the type date gets.
func (d *Date) Stored() *time.Time {
	if d == nil {
		return nil
	}
	return &d.Time
}

// MarshalJSON implements json.Marshaler.
func (d Date) MarshalJSON() ([]byte, error) { return json.Marshal(d.Format(time.DateOnly)) }

// UnmarshalJSON implements json.Unmarshaler.
func (d *Date) UnmarshalJSON(b []byte) error {
	var text string
	if err := json.Unmarshal(b, &text); err != nil {
		return err
	}
	var err error
	d.Time, err = time.Parse(time.DateOnly, text)
	return err
}

// Schema implements huma.SchemaProvider.
func (Date) Schema(huma.Registry) *huma.Schema {
	return &huma.Schema{Type: huma.TypeString, Format: "date", Examples: []any{"2026-11-12"}}
}
