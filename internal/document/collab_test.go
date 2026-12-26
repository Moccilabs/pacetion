package document

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/google/uuid"

	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
)

// What the collab service answers when a text gets a new content becomes an answer for people.
func TestAnswersToReplacing(t *testing.T) {
	t.Parallel()
	status := http.StatusNoContent
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) }))
	defer server.Close()
	address, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	service, err := newCollab(address, "secret")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		answer  int
		refused bool
		status  int
		message string
	}{
		{answer: http.StatusNoContent},
		{answer: http.StatusConflict, refused: true},
		{answer: http.StatusServiceUnavailable, status: http.StatusServiceUnavailable},
		{answer: http.StatusRequestEntityTooLarge, status: http.StatusUnprocessableEntity, message: "the text with all its earlier changes would be larger than 10 MB"},
		{answer: http.StatusUnprocessableEntity, status: http.StatusConflict},
		{answer: http.StatusBadRequest, status: http.StatusUnprocessableEntity, message: "the text cannot be shown in the editor, for example because cells of a table overlap"},
	} {
		status = tc.answer
		refused, err := service.replace(t.Context(), uuid.New(), uuid.New(), replacement{})
		var problem *httpapi.Problem
		if errors.As(err, &problem) != (tc.status != 0) || refused != tc.refused {
			t.Errorf("%d: refused = %v, err = %v", tc.answer, refused, err)
			continue
		}
		if problem != nil && problem.Status != tc.status {
			t.Errorf("%d became %d, want %d", tc.answer, problem.Status, tc.status)
		}
		if tc.message != "" && (len(problem.Errors) != 1 || problem.Errors[0].Message != tc.message) {
			t.Errorf("%d says %v, want %q", tc.answer, problem.Errors, tc.message)
		}
	}
}
