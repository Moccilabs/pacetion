package project

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"

	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
)

type leadBody struct {
	UserID uuid.UUID `json:"user_id"`
	Name   string    `json:"name"`
}

type projectBody struct {
	ID          uuid.UUID          `json:"id"`
	Name        string             `json:"name"`
	Identifier  string             `json:"identifier" example:"WEB" doc:"The start of the codes of work items, and the project's part of the URL."`
	Description string             `json:"description" doc:"Can be empty."`
	Lead        *leadBody          `json:"lead,omitempty" doc:"Missing when nobody leads the project."`
	Visibility  string             `json:"visibility" enum:"workspace,private" doc:"private: only for people in the project, owners and admins. Guests only see projects shared with them either way."`
	Permissions []authz.Permission `json:"permissions" nullable:"false" doc:"What the signed-in user may do in this project. Clients ignore names they do not know."`
	Version     int32              `json:"version" doc:"Send it along when you change the settings."`
	CreatedAt   time.Time          `json:"created_at"`
}

func toBody(p Project) projectBody {
	body := projectBody{
		ID: p.ID, Name: p.Name, Identifier: p.Identifier, Description: p.Description, Visibility: p.Visibility,
		Permissions: p.Permissions, Version: p.Version, CreatedAt: p.CreatedAt.UTC(),
	}
	if p.LeadID != nil {
		body.Lead = &leadBody{UserID: *p.LeadID, Name: p.LeadName}
	}
	return body
}

type projectOutput struct {
	Body projectBody
}

type newProjectBody struct {
	Name        string     `json:"name" minLength:"1" maxLength:"80" pattern:"^[^\\p{Cc}]*$" patternDescription:"text on one line"`
	Identifier  string     `json:"identifier" maxLength:"20" example:"WEB" doc:"2 to 6 letters and digits, starting with a letter. Stored in capitals."`
	Description string     `json:"description,omitempty" maxLength:"500" pattern:"^[\\n\\P{Cc}]*$" patternDescription:"text"`
	LeadID      *uuid.UUID `json:"lead_id,omitempty" doc:"A member who is not a guest. Without it, nobody leads the project."`
	Visibility  string     `json:"visibility,omitempty" enum:"workspace,private" default:"workspace"`
}

type createProjectInput struct {
	Slug string `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Body newProjectBody
}

type oneProjectInput struct {
	Slug    string `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Project string `path:"project" maxLength:"200" doc:"The ID of the project, or any identifier that it has or had."`
}

type projectChangeBody struct {
	Version     int32                       `json:"version" doc:"The version that the change is based on. If the settings have changed since then, the answer is 409."`
	Name        *string                     `json:"name,omitempty" minLength:"1" maxLength:"80" pattern:"^[^\\p{Cc}]*$" patternDescription:"text on one line"`
	Identifier  *string                     `json:"identifier,omitempty" maxLength:"20" doc:"Links with the old one still lead to the project, and no other project can take it."`
	Description *string                     `json:"description,omitempty" maxLength:"500" pattern:"^[\\n\\P{Cc}]*$" patternDescription:"text" doc:"Empty removes it."`
	LeadID      httpapi.Optional[uuid.UUID] `json:"lead_id,omitempty" required:"false" doc:"A member who is not a guest. null removes the lead."`
	Visibility  *string                     `json:"visibility,omitempty" enum:"workspace,private" doc:"A project that becomes private keeps its lead and the people in it."`
}

type changeProjectInput struct {
	Slug    string `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Project string `path:"project" maxLength:"200" doc:"The ID of the project, or any identifier that it has or had."`
	Body    projectChangeBody
}

type personInput struct {
	Slug    string    `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Project string    `path:"project" maxLength:"200" doc:"The ID of the project, or any identifier that it has or had."`
	UserID  uuid.UUID `path:"user_id"`
}

// Register adds the operations. members is a group from workspace.Service.MemberGroup.
func (s *Service) Register(members huma.API) {
	tags := []string{"Projects"}
	huma.Register(members, huma.Operation{
		OperationID: "create-project", Method: http.MethodPost, Path: "/projects", Tags: tags,
		Summary: "Create a project",
		Description: "For everyone but guests. It starts with the statuses Backlog, Not started, Working on and Completed. An identifier " +
			"that another project has or had gets 409 with the code `identifier_taken`.",
		DefaultStatus: http.StatusCreated, Errors: []int{http.StatusForbidden, http.StatusConflict, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *createProjectInput) (*projectOutput, error) {
		visibility := Visibility(in.Body.Visibility)
		p, err := s.create(ctx, httpapi.CurrentActor(ctx), settings{
			Name: &in.Body.Name, Identifier: &in.Body.Identifier, Description: &in.Body.Description, Visibility: &visibility,
			Lead: httpapi.Optional[uuid.UUID]{Sent: true, Value: in.Body.LeadID},
		})
		return &projectOutput{Body: toBody(p)}, err
	})

	huma.Register(members, huma.Operation{
		OperationID: "get-project", Method: http.MethodGet, Path: "/projects/{project}", Tags: tags,
		Summary: "Get a project", Description: "Also under an identifier from before. The answer has the current one.",
		Errors: []int{http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *oneProjectInput) (*projectOutput, error) {
		p, err := s.get(ctx, httpapi.CurrentActor(ctx), in.Project)
		return &projectOutput{Body: toBody(p)}, err
	})

	huma.Register(members, huma.Operation{
		OperationID: "update-project", Method: http.MethodPatch, Path: "/projects/{project}", Tags: tags,
		Summary: "Change the settings of a project",
		Description: "For owners, admins and the lead. Fields that are missing stay as they are. An identifier that is taken gets 409 with the " +
			"code `identifier_taken`, an outdated version 409 with the code `version_conflict`.",
		Errors: []int{http.StatusForbidden, http.StatusConflict, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *changeProjectInput) (*projectOutput, error) {
		p, err := s.update(ctx, httpapi.CurrentActor(ctx), in.Project, settings{
			Name: in.Body.Name, Identifier: in.Body.Identifier, Description: in.Body.Description,
			Visibility: (*Visibility)(in.Body.Visibility), Lead: in.Body.LeadID,
		}, in.Body.Version)
		return &projectOutput{Body: toBody(p)}, err
	})

	huma.Register(members, huma.Operation{
		OperationID: "archive-project", Method: http.MethodPost, Path: "/projects/{project}/archive", Tags: tags,
		Summary:       "Archive a project",
		Description:   "For owners, admins and the lead. The project disappears for everyone, with everything in it. It can be restored for 90 days.",
		DefaultStatus: http.StatusNoContent, Errors: []int{http.StatusForbidden, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *oneProjectInput) (*struct{}, error) {
		return nil, s.archive(ctx, httpapi.CurrentActor(ctx), in.Project)
	})

	huma.Register(members, huma.Operation{
		OperationID: "restore-project", Method: http.MethodPost, Path: "/projects/{project}/restore", Tags: tags,
		Summary: "Bring an archived project back", Description: "For those who may archive it. It comes back as it was.",
		Errors: []int{http.StatusForbidden, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *oneProjectInput) (*projectOutput, error) {
		p, err := s.restore(ctx, httpapi.CurrentActor(ctx), in.Project)
		return &projectOutput{Body: toBody(p)}, err
	})

	huma.Register(members, huma.Operation{
		OperationID: "add-project-member", Method: http.MethodPut, Path: "/projects/{project}/members/{user_id}", Tags: tags,
		Summary: "Share a project with a guest, or add a member to a private one",
		Description: "For owners, admins and the lead. It counts from the person's next request. Anyone who sees the project already " +
			"because of their role gets 422.",
		DefaultStatus: http.StatusNoContent, Errors: []int{http.StatusForbidden, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *personInput) (*struct{}, error) {
		return nil, s.addPerson(ctx, httpapi.CurrentActor(ctx), in.Project, in.UserID)
	})

	huma.Register(members, huma.Operation{
		OperationID: "remove-project-member", Method: http.MethodDelete, Path: "/projects/{project}/members/{user_id}", Tags: tags,
		Summary:       "Stop sharing a project with a guest, or remove a member from a private one",
		Description:   "For owners, admins and the lead. It counts from the person's next request. The lead gets 409 with the code `project_lead`.",
		DefaultStatus: http.StatusNoContent, Errors: []int{http.StatusForbidden, http.StatusConflict, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *personInput) (*struct{}, error) {
		return nil, s.removePerson(ctx, httpapi.CurrentActor(ctx), in.Project, in.UserID)
	})

	s.registerStatuses(members)
	s.registerLabels(members)
}
