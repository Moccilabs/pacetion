// Package entitlement answers whether a workspace may use a paid feature (AD-7). It is the only
// place that does. The core has no paid features, and says no to all of them: the code in ee/
// brings a Source that knows about licenses.
package entitlement

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"

	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
)

// Feature is something that has to be paid for. The names are part of license keys and of the
// API, so they never change.
type Feature string

const (
	SAML     Feature = "saml"
	AuditLog Feature = "audit_log"
)

// Features lists all of them, in the order in which people see them.
func Features() []Feature { return []Feature{SAML, AuditLog} }

// State says what is allowed with a feature.
type State string

const (
	// None means that nobody ever paid for the feature.
	None State = "none"
	// Active allows everything.
	Active State = "active"
	// Ended keeps what is set up running, but locks its settings.
	Ended State = "ended"
)

// Source knows who paid for what.
type Source interface {
	State(ctx context.Context, workspaceID uuid.UUID, feature Feature) (State, error)
}

var (
	errRequired = httpapi.NewProblem(http.StatusForbidden, "license_required",
		"This is a paid feature, and this installation has no license for it. The admin of the installation can add one. Everything else works without it.")
	errExpired = httpapi.NewProblem(http.StatusForbidden, "license_expired",
		"The license of this installation has ended. What is set up keeps running, but its settings are locked until the license is renewed. Your data stays and can be exported.")
)

// Service is what paid features ask.
type Service struct {
	source Source
	// workspace finds the workspace that a request is about.
	workspace func(ctx context.Context) uuid.UUID
}

// New returns the service. Without a source, no paid feature is allowed.
func New(source Source) *Service {
	return &Service{source: source, workspace: func(ctx context.Context) uuid.UUID { return httpapi.CurrentActor(ctx).WorkspaceID }}
}

// ForInstallation returns the service for features that are set up once for all workspaces. Its
// groups are based on one from httpapi.RequireInstanceAdmin instead of a workspace.
func (s *Service) ForInstallation() *Service {
	return &Service{source: s.source, workspace: func(context.Context) uuid.UUID { return uuid.Nil }}
}

// State tells more than Allows: features that are set up go on after the end (AD-7).
func (s *Service) State(ctx context.Context, workspaceID uuid.UUID, feature Feature) (State, error) {
	if s.source == nil {
		return None, nil
	}
	return s.source.State(ctx, workspaceID, feature)
}

// Allows tells whether the workspace may set up the feature and change its settings.
func (s *Service) Allows(ctx context.Context, workspaceID uuid.UUID, feature Feature) (bool, error) {
	state, err := s.State(ctx, workspaceID, feature)
	return state == Active && err == nil, err
}

// RequireActive returns the problem that ToChange answers with, or nil. It is for operations that
// may do some things after the end of a license, but not others.
func (s *Service) RequireActive(ctx context.Context, workspaceID uuid.UUID, feature Feature) error {
	state, err := s.State(ctx, workspaceID, feature)
	switch {
	case err != nil:
		return err
	case state == Ended:
		return errExpired
	case state != Active:
		return errRequired
	}
	return nil
}

// extension marks an operation in the API description with the feature that it belongs to.
const extension = "x-paid-feature"

// ToChange returns a group for operations that change the settings of a paid feature. They
// answer 403 without a license, and after its end. members is a group from
// workspace.Service.MemberGroup.
func (s *Service) ToChange(members huma.API, feature Feature) huma.API {
	return s.group(members, feature, errExpired)
}

// ToUse returns a group for operations of a paid feature that go on after the end of the
// license, such as showing its settings. They answer 403 when there never was one.
func (s *Service) ToUse(members huma.API, feature Feature) huma.API {
	return s.group(members, feature, nil)
}

func (s *Service) group(members huma.API, feature Feature, ended *httpapi.Problem) huma.API {
	group := huma.NewGroup(members)
	group.UseSimpleModifier(func(op *huma.Operation) {
		httpapi.DescribeError(group, op, http.StatusForbidden)
		if op.Extensions == nil {
			op.Extensions = map[string]any{}
		}
		op.Extensions[extension] = string(feature)
	})
	group.UseMiddleware(func(ctx huma.Context, next func(huma.Context)) {
		state, err := s.State(ctx.Context(), s.workspace(ctx.Context()), feature)
		switch {
		case err != nil:
			_ = huma.WriteErr(members, ctx, http.StatusInternalServerError, "", err)
		case state == Active, state == Ended && ended == nil:
			next(ctx)
		case state == Ended:
			ended.Answer(ctx)
		default:
			errRequired.Answer(ctx)
		}
	})
	return group
}

// PaidOperations returns the operations of an API that need a license, by their ID.
func PaidOperations(api *huma.OpenAPI) map[string]Feature {
	paid := map[string]Feature{}
	for _, path := range api.Paths {
		for _, op := range []*huma.Operation{path.Get, path.Put, path.Post, path.Patch, path.Delete, path.Head, path.Options} {
			if op == nil {
				continue
			}
			if feature, ok := op.Extensions[extension].(string); ok {
				paid[op.OperationID] = Feature(feature)
			}
		}
	}
	return paid
}
