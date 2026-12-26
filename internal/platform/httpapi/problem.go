// Package httpapi holds what every HTTP handler shares: error responses, request
// IDs, the signed-in user and the web app files.
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"reflect"
	"slices"
	"strconv"

	"github.com/danielgtaylor/huma/v2"
)

// Codes that do not belong to one module. Clients match on codes, so they never change.
const (
	CodeNotFound         = "not_found"
	CodeUnauthenticated  = "unauthenticated"
	CodeForbidden        = "forbidden"
	CodeValidationFailed = "validation_failed"
	CodeCrossOrigin      = "cross_origin_request"
	CodeInternal         = "internal_error"
)

// Problem is an RFC 9457 error response with a stable code.
type Problem struct {
	Type      string         `json:"type" example:"about:blank" doc:"Always about:blank; use code to tell errors apart."`
	Title     string         `json:"title" example:"Not Found" doc:"The name of the HTTP status."`
	Status    int            `json:"status" example:"404"`
	Detail    string         `json:"detail,omitempty" doc:"What went wrong, for people."`
	Code      string         `json:"code" example:"not_found" doc:"What went wrong, for programs. Codes never change."`
	RequestID string         `json:"request_id,omitempty" doc:"Find the request in the server log with this ID."`
	Errors    []FieldProblem `json:"errors,omitempty" nullable:"false" doc:"The fields that failed validation, or the things in a list that the problem is about."`
	Current   any            `json:"current,omitempty" doc:"With 409, for some operations: what is stored now, in the form that the operation answers with."`
	Limit     *PlanLimit     `json:"limit,omitempty" doc:"With plan_limit: the limit that is reached."`
}

// PlanLimit is a limit of the plan of a workspace, see platform/quota.
type PlanLimit struct {
	Kind string `json:"kind" enum:"seats,projects,storage"`
	Plan string `json:"plan" example:"Free" doc:"The name of the plan."`
	Max  int64  `json:"max" doc:"In bytes for storage."`
	Used int64  `json:"used" doc:"What the workspace has. It can be more than the limit when the plan was a larger one before."`
}

// FieldProblem describes one invalid input. It never repeats the value, which could be a password.
type FieldProblem struct {
	Location string `json:"location" example:"body.email"`
	Message  string `json:"message"`
}

// NewProblem builds an error that handlers can return.
func NewProblem(status int, code, detail string) *Problem {
	return &Problem{Type: "about:blank", Title: http.StatusText(status), Status: status, Code: code, Detail: detail}
}

// NotFound is the answer for everything that does not exist or that the user may not know about.
func NotFound() *Problem {
	return NewProblem(http.StatusNotFound, CodeNotFound, "Not found.")
}

// About returns a copy that says which part of the input it is about.
func (p *Problem) About(location, message string) *Problem {
	cp := *p
	cp.Errors = append(slices.Clone(p.Errors), FieldProblem{Location: location, Message: message})
	return &cp
}

// Forbidden is the answer when the user may know about something but not do this with it.
func Forbidden() *Problem {
	return NewProblem(http.StatusForbidden, CodeForbidden, "Your role in this workspace doesn't allow this.")
}

func (p *Problem) Error() string { return p.Code + ": " + p.Detail }

// GetStatus implements huma.StatusError.
func (p *Problem) GetStatus() int { return p.Status }

// ContentType implements huma.ContentTypeFilter.
func (p *Problem) ContentType(string) string { return "application/problem+json" }

// Write sends the problem from a plain net/http handler.
func (p *Problem) Write(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", p.ContentType(""))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(p.Status)
	_ = json.NewEncoder(w).Encode(p.withRequestID(r.Context())) // the client is gone; nothing left to tell it
}

// Answer sends the problem from a Huma middleware.
func (p *Problem) Answer(ctx huma.Context) {
	ctx.SetHeader("Content-Type", p.ContentType(""))
	ctx.SetStatus(p.Status)
	_ = json.NewEncoder(ctx.BodyWriter()).Encode(p.withRequestID(ctx.Context())) // the client is gone; nothing left to tell it
}

// DescribeError adds an error to the API description of an operation. Modifiers of a group need it,
// because Huma has already read op.Errors when they run.
func DescribeError(api huma.API, op *huma.Operation, status int) {
	op.Responses[strconv.Itoa(status)] = &huma.Response{
		Description: http.StatusText(status),
		Content: map[string]*huma.MediaType{(&Problem{}).ContentType(""): {
			Schema: api.OpenAPI().Components.Schemas.Schema(reflect.TypeFor[Problem](), true, "Problem"),
		}},
	}
}

var codeByStatus = map[int]string{
	http.StatusBadRequest:            "bad_request",
	http.StatusUnauthorized:          CodeUnauthenticated,
	http.StatusForbidden:             CodeForbidden,
	http.StatusNotFound:              CodeNotFound,
	http.StatusRequestEntityTooLarge: "request_too_large",
	http.StatusUnsupportedMediaType:  "unsupported_media_type",
	http.StatusUnprocessableEntity:   CodeValidationFailed,
}

// Huma keeps its error constructors in package variables, so the replacement is
// process-wide. It runs for errors that Huma creates itself: failed validation
// and errors from handlers that are not a Problem.
func init() {
	huma.NewError = func(status int, msg string, errs ...error) huma.StatusError {
		code, ok := codeByStatus[status]
		if !ok {
			code = CodeInternal
		}
		p := NewProblem(status, code, msg)
		for _, err := range errs {
			var detail huma.ErrorDetailer
			if errors.As(err, &detail) {
				d := detail.ErrorDetail()
				p.Errors = append(p.Errors, FieldProblem{Location: d.Location, Message: d.Message})
			}
		}
		return p
	}
	huma.NewErrorWithContext = func(ctx huma.Context, status int, msg string, errs ...error) huma.StatusError {
		if status < http.StatusInternalServerError {
			return huma.NewError(status, msg, errs...)
		}
		// The cause goes to the log only: it can contain internals.
		slog.ErrorContext(ctx.Context(), "request failed", "error", errors.Join(errs...))
		return NewProblem(status, CodeInternal, "Something went wrong on the server.")
	}
}

// addRequestID is a Huma transformer.
func addRequestID(ctx huma.Context, _ string, v any) (any, error) {
	if p, ok := v.(*Problem); ok {
		return p.withRequestID(ctx.Context()), nil
	}
	return v, nil
}

// withRequestID returns a copy, because modules share one Problem between requests.
func (p *Problem) withRequestID(ctx context.Context) *Problem {
	cp := *p
	cp.RequestID = RequestID(ctx)
	return &cp
}
