package workspace

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"

	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
)

type settingsChangeBody struct {
	Version     int32   `json:"version" doc:"The version that the change is based on. If the settings have changed since then, the answer is 409."`
	Name        *string `json:"name,omitempty" minLength:"1" maxLength:"80" pattern:"^[^\\p{Cc}]*$" patternDescription:"text on one line"`
	Slug        *string `json:"slug,omitempty" maxLength:"48" doc:"The old URL stops working."`
	Description *string `json:"description,omitempty" maxLength:"160" pattern:"^[\\n\\P{Cc}]*$" patternDescription:"text" doc:"Empty removes it."`
	Timezone    *string `json:"timezone,omitempty" maxLength:"64" example:"Asia/Jakarta" doc:"An IANA name."`
	WeekStart   *string `json:"week_start,omitempty" enum:"monday,sunday,saturday"`
}

type settingsChangeInput struct {
	Slug string `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Body settingsChangeBody
}

type transferBody struct {
	UserID uuid.UUID `json:"user_id" doc:"The member who becomes the owner."`
}

type transferInput struct {
	Slug string `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Body transferBody
}

type archiveBody struct {
	Name string `json:"name" maxLength:"200" doc:"The name of the workspace, as confirmation."`
}

type archiveInput struct {
	Slug string `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Body archiveBody
}

func (s *Service) registerSettings(members huma.API) {
	tags := []string{"Workspaces"}
	huma.Register(members, huma.Operation{
		OperationID: "update-workspace", Method: http.MethodPatch, Path: "", Tags: tags,
		Summary: "Change the settings of a workspace",
		Description: "Fields that are missing stay as they are. A URL that is taken gets 409 with the code `slug_taken`, " +
			"an outdated version 409 with the code `version_conflict`.",
		Errors: []int{http.StatusForbidden, http.StatusConflict, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *settingsChangeInput) (*workspaceOutput, error) {
		w, err := s.updateSettings(ctx, httpapi.CurrentActor(ctx), settingsChange{
			Name: in.Body.Name, Slug: in.Body.Slug, Description: in.Body.Description, Timezone: in.Body.Timezone, WeekStart: in.Body.WeekStart,
		}, in.Body.Version)
		if err != nil {
			return nil, err
		}
		return &workspaceOutput{Body: toBody(w)}, nil
	})

	s.registerLogo(members)

	huma.Register(members, huma.Operation{
		OperationID: "transfer-workspace", Method: http.MethodPost, Path: "/transfer", Tags: tags,
		Summary:       "Make another member the owner",
		Description:   "For owners. The signed-in user becomes an admin in the same step.",
		DefaultStatus: http.StatusNoContent, Errors: []int{http.StatusForbidden, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *transferInput) (*struct{}, error) {
		return nil, s.transferOwnership(ctx, httpapi.CurrentActor(ctx), in.Body.UserID)
	})

	huma.Register(members, huma.Operation{
		OperationID: "archive-workspace", Method: http.MethodPost, Path: "/archive", Tags: tags,
		Summary: "Delete a workspace",
		Description: "For owners. Everyone gets 404 from now on. For 90 days, the person who manages the installation can bring " +
			"the workspace back. After that, it is deleted with all of its data. Its URL stays taken until then.",
		DefaultStatus: http.StatusNoContent, Errors: []int{http.StatusForbidden, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *archiveInput) (*struct{}, error) {
		return nil, s.archive(ctx, httpapi.CurrentActor(ctx), in.Body.Name)
	})
}
