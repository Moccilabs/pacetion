package document

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/google/uuid"

	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
)

const (
	internalPrefix = "/internal/v1"
	// maxInternalBytes has room for a state of 10 MB in base64 and for its blocks.
	maxInternalBytes = 80 << 20
)

type stateBody struct {
	State         []byte          `json:"state"` // null as long as nobody has opened the text
	Seed          json.RawMessage `json:"seed"`
	Version       int32           `json:"version"`
	SchemaVersion int32           `json:"schema_version"`
}

// Internal is the API for the collab service (AD-8). It belongs on a port that is not reachable from
// outside, needs the secret, and every call names the workspace. It is nil without the service.
func (s *Service) Internal() http.Handler {
	if s.collab == nil {
		return nil
	}
	mux := http.NewServeMux()
	const one = internalPrefix + "/workspaces/{workspace}/documents/{document}"

	// Who opens the text with this token, or a 403.
	mux.HandleFunc("POST "+one+"/connect", s.aboutDocument(func(r *http.Request, workspaceID, id uuid.UUID) (any, error) {
		var in struct {
			Token string `json:"token"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			return nil, errBadRequest
		}
		v, ok, err := s.admit(r.Context(), workspaceID, id, in.Token)
		if err == nil && !ok {
			err = errToken
		}
		return v, err
	}))

	mux.HandleFunc("GET "+one, s.aboutDocument(func(r *http.Request, workspaceID, id uuid.UUID) (any, error) {
		stored, err := s.load(r.Context(), workspaceID, id)
		return stateBody{State: stored.State, Seed: stored.Seed, Version: stored.Version, SchemaVersion: stored.SchemaVersion}, err
	}))

	mux.HandleFunc("PUT "+one, s.aboutDocument(func(r *http.Request, workspaceID, id uuid.UUID) (any, error) {
		var in change
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			return nil, errBadRequest
		}
		version, err := s.keep(r.Context(), workspaceID, id, in)
		return map[string]int32{"version": version}, err
	}))

	// The places in the list of the connections that have to end.
	mux.HandleFunc("POST "+internalPrefix+"/access", s.answer(func(r *http.Request) (any, error) {
		var in struct {
			Connections []connection `json:"connections"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			return nil, errBadRequest
		}
		places, err := s.ended(r.Context(), in.Connections)
		return map[string][]int{"ended": places}, err
	}))

	want := sha256.Sum256([]byte("Bearer " + s.collab.secret))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got := sha256.Sum256([]byte(r.Header.Get("Authorization")))
		if subtle.ConstantTimeCompare(got[:], want[:]) != 1 {
			httpapi.NewProblem(http.StatusUnauthorized, httpapi.CodeUnauthenticated, "This needs the internal secret.").Write(w, r)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxInternalBytes)
		mux.ServeHTTP(w, r)
	})
}

var (
	errBadRequest = httpapi.NewProblem(http.StatusBadRequest, "bad_request", "The body is not what this call takes.")
	errToken      = httpapi.NewProblem(http.StatusForbidden, "token_refused", "The token is not valid, or its user may no longer do this.")
)

func (s *Service) aboutDocument(fn func(r *http.Request, workspaceID, id uuid.UUID) (any, error)) http.HandlerFunc {
	return s.answer(func(r *http.Request) (any, error) {
		workspaceID, err := uuid.Parse(r.PathValue("workspace"))
		if err != nil {
			return nil, httpapi.NotFound()
		}
		id, err := uuid.Parse(r.PathValue("document"))
		if err != nil {
			return nil, httpapi.NotFound()
		}
		return fn(r, workspaceID, id)
	})
}

func (s *Service) answer(fn func(r *http.Request) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body, err := fn(r)
		var problem *httpapi.Problem
		switch {
		case errors.As(err, &problem):
			problem.Write(w, r)
		case err != nil:
			s.log.ErrorContext(r.Context(), "a call of the collab service failed", "path", r.URL.Path, "error", err)
			httpapi.NewProblem(http.StatusInternalServerError, httpapi.CodeInternal, "Something went wrong on the server.").Write(w, r)
		default:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(body) // the service is gone; nothing left to tell it
		}
	}
}
