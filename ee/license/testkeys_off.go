//go:build !devkeys

package license

import (
	"github.com/danielgtaylor/huma/v2"

	"github.com/Moccilabs/pacetion/internal/entitlement"
)

// AcceptsTestKeys tells whether everyone can make licenses for this build.
const AcceptsTestKeys = false

var testKeys map[string]string

func registerProbe(huma.API, *entitlement.Service) {}
