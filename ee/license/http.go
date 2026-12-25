package license

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"

	"github.com/Moccilabs/pacetion/internal/entitlement"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
)

// maxBody lets a pasted text of 1 MB reach the check, which explains what is wrong with it.
const maxBody = 4 << 20

type licenseBody struct {
	State    string               `json:"state" enum:"none,active,ended" doc:"none: there is no valid key. ended: paid features that are set up keep running, but their settings are locked."`
	Version  int32                `json:"version" doc:"Send it along with a new key."`
	ID       *uuid.UUID           `json:"id,omitempty" doc:"Names the license when you write to the seller."`
	Holder   string               `json:"holder,omitempty"`
	IssuedAt *time.Time           `json:"issued_at,omitempty"`
	ValidTo  *time.Time           `json:"valid_until,omitempty" doc:"The last moment of the license."`
	EndsSoon bool                 `json:"ends_soon" doc:"Whether 30 days or less are left."`
	DaysLeft int                  `json:"days_left" doc:"How many days have begun or are still to come, 0 without an active license."`
	Features []licenseFeatureBody `json:"features" nullable:"false" doc:"All paid features, also those that the license does not include. Clients ignore names they do not know."`
}

type licenseFeatureBody struct {
	Name  string `json:"name" example:"audit_log"`
	State string `json:"state" enum:"none,active,ended" doc:"none: the license does not include it. ended: it keeps running if it is set up, but its settings are locked."`
}

func toBody(i *installed) licenseBody {
	b := licenseBody{State: string(i.state()), Version: i.version, EndsSoon: i.endsSoon(), Features: []licenseFeatureBody{}}
	for _, f := range entitlement.Features() {
		b.Features = append(b.Features, licenseFeatureBody{Name: string(f), State: string(i.featureState(f))})
	}
	if i.valid {
		issued, ends := i.Issued.UTC(), i.Ends.UTC()
		b.ID, b.Holder, b.IssuedAt, b.ValidTo = &i.ID, i.Holder, &issued, &ends
	}
	if i.state() == entitlement.Active {
		b.DaysLeft = daysLeft(i)
	}
	return b
}

func daysLeft(i *installed) int {
	const day = 24 * time.Hour
	return int((i.Ends.Sub(i.now()) + day - 1) / day)
}

type licenseOutput struct {
	Body licenseBody
}

type licenseKeyBody struct {
	Key         string `json:"key" doc:"The whole key. White space in it does not matter."`
	Version     int32  `json:"version" doc:"The version of the license that the user saw. If it has changed since then, the answer is 409."`
	AcceptOlder bool   `json:"accept_older,omitempty" doc:"Also replace a license that ends later than the new one."`
}

type licenseKeyInput struct {
	Body licenseKeyBody
}

// Register adds the operations. authed is a group from httpapi.RequireUser, and members one from
// workspace.Service.MemberGroup.
func (s *Service) Register(authed, members huma.API) {
	admins := httpapi.RequireInstanceAdmin(authed)
	tags := []string{"Installation"}
	huma.Register(admins, huma.Operation{
		OperationID: "get-license", Method: http.MethodGet, Path: "/instance/license", Tags: tags,
		Summary:     "Get the license of the installation",
		Description: "For admins of the installation. The key itself is never returned.",
	}, func(ctx context.Context, _ *struct{}) (*licenseOutput, error) {
		s.Forget() // whoever looks wants to see what is stored now
		i, err := s.current(ctx)
		if err != nil {
			return nil, err
		}
		return &licenseOutput{Body: toBody(i)}, nil
	})

	huma.Register(admins, huma.Operation{
		OperationID: "save-license", Method: http.MethodPut, Path: "/instance/license", Tags: tags,
		Summary: "Save a license key",
		Description: "For admins of the installation. The server checks the key by itself, without the internet, and paid features open at once. " +
			"A key that is refused gets 422 and leaves the present license as it is. The code says why: `license_key_unreadable`, `license_key_version`, " +
			"`license_key_unknown_signer`, `license_key_signature`, `license_key_product` or `license_key_ended`. A key that ends before the present one gets 409 with " +
			"the code `license_key_older` until `accept_older` is set, and an outdated version 409 with the code `version_conflict`.",
		MaxBodyBytes: maxBody,
		Errors:       []int{http.StatusConflict, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *licenseKeyInput) (*licenseOutput, error) {
		i, err := s.install(ctx, httpapi.CurrentUser(ctx).ID, newKey{Text: in.Body.Key, Version: in.Body.Version, AcceptOlder: in.Body.AcceptOlder})
		if err != nil {
			return nil, err
		}
		return &licenseOutput{Body: toBody(i)}, nil
	})
	registerProbe(members, entitlement.New(s))
}
