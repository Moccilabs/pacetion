package entitlement

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
)

type fixed struct {
	state State
	err   error
}

func (f fixed) State(context.Context, uuid.UUID, Feature) (State, error) { return f.state, f.err }

// E14-REQ-05, E14-REQ-06
func TestWhatEachStateAllows(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		source      Source
		allows      bool
		change, use int
		code        string // of the refused change
	}{
		"core":        {nil, false, http.StatusForbidden, http.StatusForbidden, "license_required"},
		"no license":  {fixed{state: None}, false, http.StatusForbidden, http.StatusForbidden, "license_required"},
		"active":      {fixed{state: Active}, true, http.StatusNoContent, http.StatusNoContent, ""},
		"ended":       {fixed{state: Ended}, false, http.StatusForbidden, http.StatusNoContent, "license_expired"},
		"no database": {fixed{state: Active, err: errors.New("gone")}, false, http.StatusInternalServerError, http.StatusInternalServerError, "internal_error"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := New(tc.source)
			if allows, _ := s.Allows(t.Context(), uuid.New(), SAML); allows != tc.allows {
				t.Errorf("Allows = %t", allows)
			}
			router := chi.NewRouter()
			httpapi.NewAPI(router, func(api huma.API) {
				member := huma.NewGroup(api)
				member.UseMiddleware(func(ctx huma.Context, next func(huma.Context)) {
					next(httpapi.WithActor(ctx, authz.Actor{WorkspaceID: uuid.New()}))
				})
				nothing := func(context.Context, *struct{}) (*struct{}, error) { return nil, nil }
				huma.Register(s.ToChange(member, SAML), huma.Operation{OperationID: "change", Method: http.MethodPut, Path: "/saml"}, nothing)
				huma.Register(s.ToUse(member, SAML), huma.Operation{OperationID: "use", Method: http.MethodGet, Path: "/saml"}, nothing)
			})
			for method, want := range map[string]int{http.MethodPut: tc.change, http.MethodGet: tc.use} {
				w := httptest.NewRecorder()
				router.ServeHTTP(w, httptest.NewRequestWithContext(t.Context(), method, httpapi.Prefix+"/saml", nil))
				var problem httpapi.Problem
				_ = json.Unmarshal(w.Body.Bytes(), &problem) // empty when it is allowed
				if w.Code != want || method == http.MethodPut && problem.Code != tc.code {
					t.Errorf("%s: %d %s, want %d %s", method, w.Code, w.Body, want, tc.code)
				}
				if w.Code == http.StatusForbidden && (problem.Detail == "" || w.Header().Get("Content-Type") != "application/problem+json") {
					t.Errorf("%s explains nothing: %s", method, w.Body)
				}
			}
		})
	}
}
