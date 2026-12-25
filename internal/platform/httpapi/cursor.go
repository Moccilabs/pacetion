package httpapi

import (
	"encoding/base64"
	"net/http"

	"github.com/google/uuid"
)

// InvalidCursor is the answer to a cursor that did not come from the page before.
func InvalidCursor() *Problem {
	return NewProblem(http.StatusBadRequest, "invalid_cursor", "This cursor is not valid.")
}

// EncodeCursor returns the cursor for the page after the row with this ID.
func EncodeCursor(id uuid.UUID) string { return base64.RawURLEncoding.EncodeToString(id[:]) }

// DecodeCursor returns the ID in a cursor. No cursor, which means the first page,
// gives uuid.Nil. The error is a Problem that handlers can return.
func DecodeCursor(cursor string) (uuid.UUID, error) {
	if cursor == "" {
		return uuid.Nil, nil
	}
	b, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return uuid.Nil, InvalidCursor()
	}
	id, err := uuid.FromBytes(b)
	if err != nil {
		return uuid.Nil, InvalidCursor()
	}
	return id, nil
}
