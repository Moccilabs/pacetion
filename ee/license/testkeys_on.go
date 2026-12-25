//go:build devkeys

package license

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/Moccilabs/pacetion/internal/entitlement"
)

// AcceptsTestKeys tells whether everyone can make licenses for this build.
const AcceptsTestKeys = true

// testKeys has the public half of testdata/test-private-key.pem, which everyone knows. An
// official build must never have it.
var testKeys = map[string]string{
	"ca525820b88a": "S6qgXEbfwXYnx/0qrVto5PdokSwRj28eif1P9xf2hrg=",
}

type probeInput struct {
	Slug string `path:"slug" maxLength:"200"`
}

// registerProbe adds two operations that behave like the settings of a paid feature, so that
// tests can see what a license does before there is a feature.
func registerProbe(members huma.API, entitlements *entitlement.Service) {
	nothing := func(context.Context, *probeInput) (*struct{}, error) { return nil, nil }
	huma.Register(entitlements.ToUse(members, entitlement.AuditLog), huma.Operation{
		OperationID: "probe-paid-feature", Method: http.MethodGet, Path: "/paid-feature-probe", Hidden: true, DefaultStatus: http.StatusNoContent,
	}, nothing)
	huma.Register(entitlements.ToChange(members, entitlement.AuditLog), huma.Operation{
		OperationID: "probe-paid-settings", Method: http.MethodPut, Path: "/paid-feature-probe", Hidden: true, DefaultStatus: http.StatusNoContent,
	}, nothing)
}
