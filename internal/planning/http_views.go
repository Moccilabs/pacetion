package planning

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"

	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/platform/worklist"
)

type viewPersonBody struct {
	UserID uuid.UUID `json:"user_id"`
	Name   string    `json:"name"`
}

// The list in readmodel answers with the same fields.
type viewBody struct {
	ID              uuid.UUID             `json:"id"`
	Name            string                `json:"name"`
	Visibility      string                `json:"visibility" enum:"personal,shared" doc:"A personal view is only there for whoever made it, a shared one for everyone who sees the project."`
	Settings        worklist.ViewSettings `json:"settings"`
	Author          *viewPersonBody       `json:"author,omitempty" doc:"Missing when the account is gone."`
	UpdatedBy       *viewPersonBody       `json:"updated_by,omitempty" doc:"Who saved the view last. Missing when the account is gone."`
	CanEdit         bool                  `json:"can_edit" doc:"Whether the signed-in user may change and delete it."`
	CanMakePersonal bool                  `json:"can_make_personal" doc:"Whether the signed-in user may make it personal, or keep it so. It belongs to its author then, who has to see the project."`
	Version         int32                 `json:"version" doc:"Send it along when you change the view."`
	CreatedAt       time.Time             `json:"created_at"`
	UpdatedAt       time.Time             `json:"updated_at"`
}

func toViewBody(v View) viewBody {
	body := viewBody{
		ID: v.ID, Name: v.Name, Visibility: visibility(v.View), Settings: v.Settings, CanEdit: v.CanEdit, CanMakePersonal: v.CanMakePersonal,
		Version: v.Version, CreatedAt: v.CreatedAt.UTC(), UpdatedAt: v.UpdatedAt.UTC(),
	}
	if v.CreatedBy != nil {
		body.Author = &viewPersonBody{UserID: *v.CreatedBy, Name: v.AuthorName}
	}
	if v.UpdatedBy != nil {
		body.UpdatedBy = &viewPersonBody{UserID: *v.UpdatedBy, Name: v.EditorName}
	}
	return body
}

type viewOutput struct {
	Body viewBody
}

type createViewInput struct {
	Slug    string `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Project string `path:"project" maxLength:"200" doc:"The ID of the project, or any identifier that it has or had."`
	Body    struct {
		Name       string                `json:"name" minLength:"1" maxLength:"80" pattern:"^[^\\p{Cc}]*$" patternDescription:"text on one line"`
		Visibility string                `json:"visibility,omitempty" enum:"personal,shared" default:"personal" doc:"shared is for everyone who sees the project. Guests cannot share."`
		Settings   worklist.ViewSettings `json:"settings"`
	}
}

type oneViewInput struct {
	Slug    string    `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Project string    `path:"project" maxLength:"200" doc:"The ID of the project, or any identifier that it has or had."`
	View    uuid.UUID `path:"view"`
}

type changeViewInput struct {
	Slug    string    `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Project string    `path:"project" maxLength:"200" doc:"The ID of the project, or any identifier that it has or had."`
	View    uuid.UUID `path:"view"`
	Body    struct {
		Version    int32                  `json:"version" doc:"The version that the change is based on. If the view has changed since then, the answer is 409."`
		Name       *string                `json:"name,omitempty" minLength:"1" maxLength:"80" pattern:"^[^\\p{Cc}]*$" patternDescription:"text on one line"`
		Visibility *string                `json:"visibility,omitempty" enum:"personal,shared" doc:"personal gives the view back to whoever made it, so nobody else can see it any more."`
		Settings   *worklist.ViewSettings `json:"settings,omitempty" doc:"All of them: a filter that is missing here is removed."`
	}
}

// registerViews adds the operations for saved views.
func (s *Service) registerViews(members huma.API) {
	tags := []string{"Views"}
	const who = "For whoever made the view, the lead of the project, owners and admins. The personal view of somebody else does not exist for them either. "
	huma.Register(members, huma.Operation{
		OperationID: "create-view", Method: http.MethodPost, Path: "/projects/{project}/views", Tags: tags,
		Summary: "Save a view",
		Description: "It keeps filters, columns and an order, and never results: everyone sees the work items that they may see. " +
			"Everyone who sees the project can save personal views, and everyone but guests shared ones.",
		DefaultStatus: http.StatusCreated, Errors: []int{http.StatusForbidden, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *createViewInput) (*viewOutput, error) {
		b := &in.Body
		view, err := s.createView(ctx, httpapi.CurrentActor(ctx), in.Project, viewFields{Name: &b.Name, Visibility: &b.Visibility, Settings: &b.Settings})
		return &viewOutput{Body: toViewBody(view)}, err
	})

	huma.Register(members, huma.Operation{
		OperationID: "update-view", Method: http.MethodPatch, Path: "/projects/{project}/views/{view}", Tags: tags,
		Summary: "Change a view",
		Description: who + "Fields that are missing stay as they are. An outdated version gets 409 with the code `version_conflict`, and changes nothing: " +
			"`current` is the view as it is now.",
		Errors: []int{http.StatusForbidden, http.StatusConflict, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *changeViewInput) (*viewOutput, error) {
		b := &in.Body
		view, err := s.updateView(ctx, httpapi.CurrentActor(ctx), in.Project, in.View, viewFields{Name: b.Name, Visibility: b.Visibility, Settings: b.Settings}, b.Version)
		return &viewOutput{Body: toViewBody(view)}, err
	})

	huma.Register(members, huma.Operation{
		OperationID: "delete-view", Method: http.MethodDelete, Path: "/projects/{project}/views/{view}", Tags: tags,
		Summary: "Delete a view", Description: who + "No work item changes.",
		DefaultStatus: http.StatusNoContent, Errors: []int{http.StatusForbidden, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *oneViewInput) (*struct{}, error) {
		return nil, s.deleteView(ctx, httpapi.CurrentActor(ctx), in.Project, in.View)
	})
}
