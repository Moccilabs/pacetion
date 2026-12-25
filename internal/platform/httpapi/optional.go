package httpapi

import (
	"bytes"
	"encoding/json"
	"reflect"

	"github.com/danielgtaylor/huma/v2"
)

// Optional is a field of a change that can be missing, null or a value. Missing leaves
// what is there, null removes it. Tag it with `required:"false"`.
type Optional[T any] struct {
	Sent  bool
	Value *T // nil for null
}

// UnmarshalJSON implements json.Unmarshaler. It only runs for a field that was sent.
func (o *Optional[T]) UnmarshalJSON(b []byte) error {
	o.Sent, o.Value = true, nil
	if bytes.Equal(b, []byte("null")) {
		return nil
	}
	return json.Unmarshal(b, &o.Value)
}

// Schema implements huma.SchemaProvider.
func (Optional[T]) Schema(r huma.Registry) *huma.Schema {
	s := *r.Schema(reflect.TypeFor[T](), true, "")
	s.Nullable = true
	return &s
}
