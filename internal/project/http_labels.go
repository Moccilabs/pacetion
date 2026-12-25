package project

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"

	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/project/store"
)

type labelBody struct {
	ID          uuid.UUID `json:"id"`
	Group       string    `json:"group" enum:"type,area" doc:"A work item has at most one label of the group type, and any number of the group area."`
	Name        string    `json:"name"`
	Description string    `json:"description" doc:"Can be empty."`
	Color       string    `json:"color" enum:"chart-1,chart-2,chart-3,chart-5,destructive,muted-foreground" doc:"The name of a design token, so that it fits every theme."`
	Version     int32     `json:"version" doc:"Send it along when you change the label."`
}

type labelOutput struct {
	Body labelBody
}

func toLabelOutput(l store.Label) *labelOutput {
	return &labelOutput{Body: labelBody{ID: l.ID, Group: l.LabelGroup, Name: l.Name, Description: l.Description, Color: l.Color, Version: l.Version}}
}

type newLabelBody struct {
	Group       string `json:"group" enum:"type,area" doc:"It cannot change later."`
	Name        string `json:"name" minLength:"1" maxLength:"40" pattern:"^[^\\p{Cc}]*$" patternDescription:"text on one line"`
	Description string `json:"description,omitempty" maxLength:"160" pattern:"^[^\\p{Cc}]*$" patternDescription:"text on one line"`
	Color       string `json:"color" enum:"chart-1,chart-2,chart-3,chart-5,destructive,muted-foreground"`
}

type createLabelInput struct {
	Slug string `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Body newLabelBody
}

type labelChangeBody struct {
	Version     int32   `json:"version" doc:"The version that the change is based on. If the label has changed since then, the answer is 409."`
	Name        *string `json:"name,omitempty" minLength:"1" maxLength:"40" pattern:"^[^\\p{Cc}]*$" patternDescription:"text on one line"`
	Description *string `json:"description,omitempty" maxLength:"160" pattern:"^[^\\p{Cc}]*$" patternDescription:"text on one line" doc:"Empty removes it."`
	Color       *string `json:"color,omitempty" enum:"chart-1,chart-2,chart-3,chart-5,destructive,muted-foreground"`
}

type changeLabelInput struct {
	Slug    string    `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	LabelID uuid.UUID `path:"label_id"`
	Body    labelChangeBody
}

type oneLabelInput struct {
	Slug    string    `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	LabelID uuid.UUID `path:"label_id"`
}

func (s *Service) registerLabels(members huma.API) {
	tags := []string{"Labels"}
	huma.Register(members, huma.Operation{
		OperationID: "create-label", Method: http.MethodPost, Path: "/labels", Tags: tags,
		Summary: "Create a label for all projects", Description: "For owners and admins. A name that is taken in the group gets 409 with the code `label_name_taken`.",
		DefaultStatus: http.StatusCreated, Errors: []int{http.StatusForbidden, http.StatusConflict, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *createLabelInput) (*labelOutput, error) {
		label, err := s.createLabel(ctx, httpapi.CurrentActor(ctx), labelFields(in.Body))
		return toLabelOutput(label), err
	})

	huma.Register(members, huma.Operation{
		OperationID: "update-label", Method: http.MethodPatch, Path: "/labels/{label_id}", Tags: tags,
		Summary: "Change a label",
		Description: "For owners and admins. It changes in all projects. A name that is taken in the group gets 409 with the code " +
			"`label_name_taken`, an outdated version `version_conflict`.",
		Errors: []int{http.StatusForbidden, http.StatusConflict, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *changeLabelInput) (*labelOutput, error) {
		label, err := s.updateLabel(ctx, httpapi.CurrentActor(ctx), in.LabelID,
			labelChange{Name: in.Body.Name, Description: in.Body.Description, Color: in.Body.Color}, in.Body.Version)
		return toLabelOutput(label), err
	})

	huma.Register(members, huma.Operation{
		OperationID: "delete-label", Method: http.MethodDelete, Path: "/labels/{label_id}", Tags: tags,
		Summary: "Delete a label", Description: "For owners and admins. It disappears from all projects.",
		DefaultStatus: http.StatusNoContent, Errors: []int{http.StatusForbidden, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *oneLabelInput) (*struct{}, error) {
		return nil, s.deleteLabel(ctx, httpapi.CurrentActor(ctx), in.LabelID)
	})
}
