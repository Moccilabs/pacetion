package project

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"

	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/project/store"
)

type statusBody struct {
	ID       uuid.UUID `json:"id"`
	Name     string    `json:"name"`
	Category string    `json:"category" enum:"open,in_progress,done" doc:"What the status means for progress."`
	Color    string    `json:"color" enum:"chart-1,chart-2,chart-3,chart-5,destructive,muted-foreground" doc:"The name of a design token, so that it fits every theme."`
	Version  int32     `json:"version" doc:"Send it along when you change the status."`
}

func toStatusBody(s store.ProjectStatus) statusBody {
	return statusBody{ID: s.ID, Name: s.Name, Category: s.Category, Color: s.Color, Version: s.Version}
}

type statusOutput struct {
	Body statusBody
}

type statusListBody struct {
	Items        []statusBody `json:"items" nullable:"false" doc:"All statuses of the project in their order."`
	OrderVersion int32        `json:"order_version" doc:"Send it along when you change the order."`
}

type statusListOutput struct {
	Body statusListBody
}

func toStatusList(list statusList) *statusListOutput {
	out := &statusListOutput{Body: statusListBody{Items: make([]statusBody, len(list.Items)), OrderVersion: list.OrderVersion}}
	for n, status := range list.Items {
		out.Body.Items[n] = toStatusBody(status)
	}
	return out
}

type newStatusBody struct {
	Name     string `json:"name" minLength:"1" maxLength:"40" pattern:"^[^\\p{Cc}]*$" patternDescription:"text on one line"`
	Category string `json:"category" enum:"open,in_progress,done"`
	Color    string `json:"color" enum:"chart-1,chart-2,chart-3,chart-5,destructive,muted-foreground"`
}

type createStatusInput struct {
	Slug    string `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Project string `path:"project" maxLength:"200" doc:"The ID of the project, or any identifier that it has or had."`
	Body    newStatusBody
}

type statusChangeBody struct {
	Version  int32   `json:"version" doc:"The version that the change is based on. If the status has changed since then, the answer is 409."`
	Name     *string `json:"name,omitempty" minLength:"1" maxLength:"40" pattern:"^[^\\p{Cc}]*$" patternDescription:"text on one line"`
	Category *string `json:"category,omitempty" enum:"open,in_progress,done"`
	Color    *string `json:"color,omitempty" enum:"chart-1,chart-2,chart-3,chart-5,destructive,muted-foreground"`
}

type changeStatusInput struct {
	Slug     string    `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Project  string    `path:"project" maxLength:"200" doc:"The ID of the project, or any identifier that it has or had."`
	StatusID uuid.UUID `path:"status_id"`
	Body     statusChangeBody
}

type deleteStatusInput struct {
	Slug        string    `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Project     string    `path:"project" maxLength:"200" doc:"The ID of the project, or any identifier that it has or had."`
	StatusID    uuid.UUID `path:"status_id"`
	Replacement uuid.UUID `query:"replacement" doc:"The status that work items with the deleted one get. Only needed if there are any."`
}

type statusOrderBody struct {
	StatusIDs    []uuid.UUID `json:"status_ids" nullable:"false" maxItems:"100" doc:"All statuses of the project in their new order."`
	OrderVersion int32       `json:"order_version" doc:"The version from the list. If the order has changed since then, the answer is 409."`
}

type statusOrderInput struct {
	Slug    string `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Project string `path:"project" maxLength:"200" doc:"The ID of the project, or any identifier that it has or had."`
	Body    statusOrderBody
}

func (s *Service) registerStatuses(members huma.API) {
	tags := []string{"Statuses"}
	huma.Register(members, huma.Operation{
		OperationID: "list-statuses", Method: http.MethodGet, Path: "/projects/{project}/statuses", Tags: tags,
		Summary: "List the statuses of a project", Errors: []int{http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *oneProjectInput) (*statusListOutput, error) {
		list, err := s.listStatuses(ctx, httpapi.CurrentActor(ctx), in.Project)
		return toStatusList(list), err
	})

	huma.Register(members, huma.Operation{
		OperationID: "create-status", Method: http.MethodPost, Path: "/projects/{project}/statuses", Tags: tags,
		Summary: "Add a status", Description: "For owners, admins and the lead. It becomes the last one. A name that is taken gets 409 with the code `status_name_taken`.",
		DefaultStatus: http.StatusCreated, Errors: []int{http.StatusForbidden, http.StatusConflict, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *createStatusInput) (*statusOutput, error) {
		status, err := s.createStatus(ctx, httpapi.CurrentActor(ctx), in.Project, statusFields(in.Body))
		return &statusOutput{Body: toStatusBody(status)}, err
	})

	huma.Register(members, huma.Operation{
		OperationID: "reorder-statuses", Method: http.MethodPut, Path: "/projects/{project}/status-order", Tags: tags,
		Summary: "Change the order of the statuses", Description: "For owners, admins and the lead. A list that misses a status gets 409 with the code `version_conflict`.",
		Errors: []int{http.StatusForbidden, http.StatusConflict, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *statusOrderInput) (*statusListOutput, error) {
		list, err := s.reorderStatuses(ctx, httpapi.CurrentActor(ctx), in.Project, in.Body.StatusIDs, in.Body.OrderVersion)
		return toStatusList(list), err
	})

	huma.Register(members, huma.Operation{
		OperationID: "update-status", Method: http.MethodPatch, Path: "/projects/{project}/statuses/{status_id}", Tags: tags,
		Summary: "Change a status",
		Description: "For owners, admins and the lead. A name that is taken gets 409 with the code `status_name_taken`, an outdated version " +
			"`version_conflict`, and the last status that is open or done cannot change its category: `last_status`.",
		Errors: []int{http.StatusForbidden, http.StatusConflict, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *changeStatusInput) (*statusOutput, error) {
		status, err := s.updateStatus(ctx, httpapi.CurrentActor(ctx), in.Project, in.StatusID,
			statusChange{Name: in.Body.Name, Category: in.Body.Category, Color: in.Body.Color}, in.Body.Version)
		return &statusOutput{Body: toStatusBody(status)}, err
	})

	huma.Register(members, huma.Operation{
		OperationID: "delete-status", Method: http.MethodDelete, Path: "/projects/{project}/statuses/{status_id}", Tags: tags,
		Summary: "Delete a status",
		Description: "For owners, admins and the lead. While work items have the status, a missing replacement gets 409 with the code " +
			"`status_in_use`. The last status that is open or done gets 409 with the code `last_status`.",
		DefaultStatus: http.StatusNoContent, Errors: []int{http.StatusForbidden, http.StatusConflict, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *deleteStatusInput) (*struct{}, error) {
		return nil, s.deleteStatus(ctx, httpapi.CurrentActor(ctx), in.Project, in.StatusID, in.Replacement)
	})
}
