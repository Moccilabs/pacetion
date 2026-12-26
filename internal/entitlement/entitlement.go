// Package entitlement answers whether a workspace may use a paid feature (AD-7). It is the only
// place that does. The core has no paid features, and says no to all of them: the code in ee/
// brings a Source that knows about licenses, or in the cloud the plans that workspaces have (E17).
package entitlement

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/platform/quota"
)

// Feature is something that has to be paid for. The names are part of license keys and of the
// API, so they never change.
type Feature string

const (
	SAML     Feature = "saml"
	AuditLog Feature = "audit_log"
	// Integrations are paid for only in the cloud, where a plan can leave them out. Everybody who
	// runs Pacetion themselves has them.
	Integrations Feature = "integrations"
)

// Features lists what a license can include, in the order in which people see them.
func Features() []Feature { return []Feature{SAML, AuditLog} }

// PlanFeatures lists what a plan of the cloud can include. SAML is not one of them (OQ-2).
func PlanFeatures() []Feature { return []Feature{Integrations, AuditLog} }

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

// Plans is the Source of the cloud. There every workspace has a plan, with limits and features.
type Plans interface {
	Source
	quota.Source
	// StateIn does the same as State in a transaction that is inside the workspace.
	StateIn(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, feature Feature) (State, error)
}

// problems are what somebody is told who may not use a feature.
type problems struct{ required, expired *httpapi.Problem }

var ofLicense, ofPlan = problems{errRequired, errExpired}, problems{errNotInPlan, errPlanEnded}

var (
	errRequired = httpapi.NewProblem(http.StatusForbidden, "license_required",
		"This is a paid feature, and this installation has no license for it. The admin of the installation can add one. Everything else works without it.")
	errExpired = httpapi.NewProblem(http.StatusForbidden, "license_expired",
		"The license of this installation has ended. What is set up keeps running, but its settings are locked until the license is renewed. Your data stays and can be exported.")
	errNotInPlan = httpapi.NewProblem(http.StatusForbidden, CodePlanFeature,
		"The plan of this workspace doesn't include this. An owner can choose another plan. Everything else works without it.")
	errPlanEnded = httpapi.NewProblem(http.StatusForbidden, CodePlanFeature,
		"The plan of this workspace no longer includes this. What is set up keeps running, but this needs another plan, which an owner can choose. Your data stays and can be exported.")
)

// CodePlanFeature is the code of the problem when another plan has the feature.
const CodePlanFeature = "plan_feature"

// Service is what paid features ask.
type Service struct {
	source   Source
	plans    Plans // the same, and nil outside of the cloud
	problems problems
	// workspace finds the workspace that a request is about.
	workspace func(ctx context.Context) uuid.UUID
}

// New returns the service. Without a source, no paid feature is allowed.
func New(source Source) *Service {
	return &Service{source: source, problems: ofLicense, workspace: func(ctx context.Context) uuid.UUID { return httpapi.CurrentActor(ctx).WorkspaceID }}
}

// ForPlans returns the service of the cloud.
func ForPlans(plans Plans) *Service {
	s := New(plans)
	s.plans, s.problems = plans, ofPlan
	return s
}

// ForInstallation returns the service for features that are set up once for all workspaces. Its
// groups are based on one from httpapi.RequireInstanceAdmin instead of a workspace.
func (s *Service) ForInstallation() *Service {
	return &Service{source: s.source, problems: s.problems, workspace: func(context.Context) uuid.UUID { return uuid.Nil }}
}

// Limit returns how much of something the workspace may have, or nil when there is no limit. Only
// the plans of the cloud have limits. tx is inside the workspace.
func (s *Service) Limit(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, kind quota.Kind) (*quota.Limit, error) {
	if s.plans == nil {
		return nil, nil
	}
	return s.plans.Limit(ctx, tx, workspaceID, kind)
}

// RequireInPlan returns a problem when the plan of the workspace leaves the feature out. It is for
// what is free everywhere but in the cloud. tx is inside the workspace.
func (s *Service) RequireInPlan(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, feature Feature) error {
	if s.plans == nil {
		return nil
	}
	state, err := s.plans.StateIn(ctx, tx, workspaceID, feature)
	if err != nil {
		return err
	}
	return s.problemOf(state)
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
	if err != nil {
		return err
	}
	return s.problemOf(state)
}

func (s *Service) problemOf(state State) error {
	switch state {
	case Active:
		return nil
	case Ended:
		return s.problems.expired
	default:
		return s.problems.required
	}
}

// extension marks an operation in the API description with the feature that it belongs to.
const extension = "x-paid-feature"

// ToChange returns a group for operations that change the settings of a paid feature. They
// answer 403 without a license, and after its end. members is a group from
// workspace.Service.MemberGroup.
func (s *Service) ToChange(members huma.API, feature Feature) huma.API {
	return s.group(members, feature, s.problems.expired)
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
			s.problems.required.Answer(ctx)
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
