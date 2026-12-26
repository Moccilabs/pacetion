package workitem

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"

	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
)

type itemPersonBody struct {
	UserID uuid.UUID `json:"user_id"`
	Name   string    `json:"name"`
}

// The list in readmodel answers with the same fields.
type workItemBody struct {
	ID           uuid.UUID       `json:"id"`
	Code         string          `json:"code" example:"WEB-12" doc:"Stays the same until the project gets another identifier. Codes from before still lead here."`
	Title        string          `json:"title"`
	StatusID     uuid.UUID       `json:"status_id"`
	Priority     string          `json:"priority" enum:"none,low,medium,high,urgent"`
	Assignee     *itemPersonBody `json:"assignee,omitempty" doc:"Missing when it is nobody's."`
	AssigneeText *string         `json:"assignee_text,omitempty" doc:"The name of someone without an account, from an import. Changing the assignee removes it."`
	LabelIDs     []uuid.UUID     `json:"label_ids" nullable:"false"`
	DueDate      *httpapi.Date   `json:"due_date,omitempty"`
	Estimate     *int32          `json:"estimate,omitempty" minimum:"0" maximum:"100" doc:"In points."`
	ParentID     *uuid.UUID      `json:"parent_id,omitempty" doc:"The work item that this one is a sub-task of. That one may be archived."`
	CycleID      *uuid.UUID      `json:"cycle_id,omitempty" doc:"The cycle that it belongs to. Missing when it is in none."`
	CreatedBy    *itemPersonBody `json:"created_by,omitempty" doc:"Missing when the account is gone."`
	Version      int32           `json:"version" doc:"Send it along when you change the work item."`
	CreatedAt    time.Time       `json:"created_at"`
	UpdatedAt    time.Time       `json:"updated_at"`
	CanArchive   bool            `json:"can_archive" doc:"Whether the signed-in user may archive it."`
}

func toBody(i Item) workItemBody {
	body := workItemBody{
		ID: i.ID, Code: i.Code, Title: i.Title, StatusID: i.StatusID, Priority: i.Priority, AssigneeText: i.AssigneeText, LabelIDs: i.LabelIDs,
		DueDate: httpapi.NewDate(i.DueDate), Estimate: i.Estimate, ParentID: i.ParentID, CycleID: i.CycleID, Version: i.Version,
		CreatedAt: i.CreatedAt.UTC(), UpdatedAt: i.UpdatedAt.UTC(), CanArchive: i.CanArchive,
	}
	if body.LabelIDs == nil {
		body.LabelIDs = []uuid.UUID{}
	}
	if i.AssigneeID != nil {
		body.Assignee = &itemPersonBody{UserID: *i.AssigneeID, Name: i.AssigneeName}
	}
	if i.CreatedBy != nil {
		body.CreatedBy = &itemPersonBody{UserID: *i.CreatedBy, Name: i.CreatorName}
	}
	return body
}

func toBodies(items []Item) []workItemBody {
	bodies := make([]workItemBody, len(items))
	for n, item := range items {
		bodies[n] = toBody(item)
	}
	return bodies
}

type itemOutput struct {
	Body workItemBody
}

type newWorkItemBody struct {
	Title       string        `json:"title" minLength:"1" maxLength:"255" pattern:"^[^\\p{Cc}]*$" patternDescription:"text on one line"`
	Description string        `json:"description,omitempty" maxLength:"20000" pattern:"^[\\n\\t\\P{Cc}]*$" patternDescription:"text" doc:"Plain text. Every line becomes a paragraph."`
	StatusID    *uuid.UUID    `json:"status_id,omitempty" doc:"A status of the project. Without it, the first open one."`
	Priority    string        `json:"priority,omitempty" enum:"none,low,medium,high,urgent" default:"none"`
	AssigneeID  *uuid.UUID    `json:"assignee_id,omitempty" doc:"Someone who can see the project."`
	LabelIDs    []uuid.UUID   `json:"label_ids,omitempty" nullable:"false" maxItems:"30" doc:"Only one of the group type."`
	DueDate     *httpapi.Date `json:"due_date,omitempty"`
	Estimate    *int32        `json:"estimate,omitempty" minimum:"0" maximum:"100"`
	ParentID    *uuid.UUID    `json:"parent_id,omitempty" doc:"The ID of a work item of the same project. The new one becomes its sub-task."`
	CycleID     *uuid.UUID    `json:"cycle_id,omitempty" doc:"A cycle of the project that is not completed."`
}

type createItemInput struct {
	Slug    string `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Project string `path:"project" maxLength:"200" doc:"The ID of the project, or any identifier that it has or had."`
	Body    newWorkItemBody
}

type oneItemInput struct {
	Slug string `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Item string `path:"item" maxLength:"200" example:"WEB-12" doc:"The ID of the work item, or its code."`
}

// Change holds the fields that can change, for one work item or several. Fields that are missing stay as they are.
type Change struct {
	StatusID   *uuid.UUID                     `json:"status_id,omitempty" doc:"A status of the project."`
	Priority   *string                        `json:"priority,omitempty" enum:"none,low,medium,high,urgent"`
	AssigneeID httpapi.Optional[uuid.UUID]    `json:"assignee_id,omitempty" required:"false" doc:"Someone who can see the project. null leaves it to nobody. Both replace assignee_text."`
	LabelIDs   *[]uuid.UUID                   `json:"label_ids,omitempty" nullable:"false" maxItems:"30" doc:"All labels that it has afterwards. Only one of the group type."`
	DueDate    httpapi.Optional[httpapi.Date] `json:"due_date,omitempty" required:"false" doc:"null removes it."`
	Estimate   httpapi.Optional[int32]        `json:"estimate,omitempty" required:"false" minimum:"0" maximum:"100" doc:"null removes it."`
	CycleID    httpapi.Optional[uuid.UUID]    `json:"cycle_id,omitempty" required:"false" doc:"A cycle of the project that is not completed. It replaces the one that the work item is in. null takes it out."`
}

func (b Change) fields() fields {
	return fields{
		StatusID: b.StatusID, Priority: b.Priority, Assignee: b.AssigneeID, LabelIDs: b.LabelIDs, DueDate: b.DueDate, Estimate: b.Estimate, CycleID: b.CycleID,
	}
}

type workItemChangeBody struct {
	Version  int32                       `json:"version" doc:"The version that the change is based on."`
	Title    *string                     `json:"title,omitempty" minLength:"1" maxLength:"255" pattern:"^[^\\p{Cc}]*$" patternDescription:"text on one line"`
	ParentID httpapi.Optional[uuid.UUID] `json:"parent_id,omitempty" required:"false" doc:"The ID of a work item of the same project that is not below this one. null makes it no sub-task any more."`
	Change
}

type changeItemInput struct {
	Slug string `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Item string `path:"item" maxLength:"200" example:"WEB-12" doc:"The ID of the work item, or its code."`
	Body workItemChangeBody
}

type moveBody struct {
	Version  int32      `json:"version" doc:"The version that the move is based on."`
	StatusID uuid.UUID  `json:"status_id" doc:"The status that it has afterwards, which can be the same."`
	After    *uuid.UUID `json:"after,omitempty" doc:"The ID of the work item that it goes right after. It has to have the status."`
	Before   *uuid.UUID `json:"before,omitempty" doc:"The same for the one that it goes right before. Only one of the two."`
}

type moveItemInput struct {
	Slug string `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Item string `path:"item" maxLength:"200" example:"WEB-12" doc:"The ID of the work item, or its code."`
	Body moveBody
}

type workItemVersionBody struct {
	ID      uuid.UUID `json:"id"`
	Version int32     `json:"version" doc:"The version that the change is based on."`
}

type workItemsChangeBody struct {
	Items []workItemVersionBody `json:"items" nullable:"false" minItems:"1" maxItems:"100"`
	Change
}

type changeItemsInput struct {
	Slug string `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Body workItemsChangeBody
}

type workItemsBody struct {
	Items []workItemBody `json:"items" nullable:"false" doc:"In the order of the request."`
}

type itemsOutput struct {
	Body workItemsBody
}

type itemIDsInput struct {
	Slug string `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Body struct {
		IDs []uuid.UUID `json:"ids" nullable:"false" minItems:"1" maxItems:"100"`
	}
}

func (in *itemIDsInput) targets() []target {
	targets := make([]target, len(in.Body.IDs))
	for n, id := range in.Body.IDs {
		targets[n] = target{Ref: id.String(), Location: fmt.Sprintf("body.ids[%d]", n)}
	}
	return targets
}

// Register adds the operations. members is a group from workspace.Service.MemberGroup.
func (s *Service) Register(members huma.API) {
	tags := []string{"Work items"}
	const allOrNone = " Either all of them change or none. When one is not there or not allowed, `errors` says which."
	huma.Register(members, huma.Operation{
		OperationID: "create-work-item", Method: http.MethodPost, Path: "/projects/{project}/work-items", Tags: tags,
		Summary: "Create a work item", Description: "For everyone who sees the project. It gets the next number of the project, and goes to the end of the list.",
		DefaultStatus: http.StatusCreated, Errors: []int{http.StatusForbidden, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *createItemInput) (*itemOutput, error) {
		b := in.Body
		item, err := s.create(ctx, httpapi.CurrentActor(ctx), in.Project, newItem{Description: b.Description, fields: fields{
			Title: &b.Title, StatusID: b.StatusID, Priority: &b.Priority, LabelIDs: &b.LabelIDs,
			Assignee: httpapi.Optional[uuid.UUID]{Sent: true, Value: b.AssigneeID},
			DueDate:  httpapi.Optional[httpapi.Date]{Sent: true, Value: b.DueDate},
			Estimate: httpapi.Optional[int32]{Sent: true, Value: b.Estimate},
			ParentID: httpapi.Optional[uuid.UUID]{Sent: true, Value: b.ParentID},
			CycleID:  httpapi.Optional[uuid.UUID]{Sent: true, Value: b.CycleID},
		}})
		return &itemOutput{Body: toBody(item)}, err
	})

	huma.Register(members, huma.Operation{
		OperationID: "get-work-item", Method: http.MethodGet, Path: "/work-items/{item}", Tags: tags,
		Summary: "Get a work item", Errors: []int{http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *oneItemInput) (*itemOutput, error) {
		item, err := s.get(ctx, httpapi.CurrentActor(ctx), in.Item)
		return &itemOutput{Body: toBody(item)}, err
	})

	huma.Register(members, huma.Operation{
		OperationID: "update-work-item", Method: http.MethodPatch, Path: "/work-items/{item}", Tags: tags,
		Summary: "Change a work item",
		Description: "For everyone who sees the project. Fields that are missing stay as they are. If someone else has changed one of the same " +
			"fields since `version`, the answer is 409 with the code `version_conflict`, and `current` is the work item as it is now. " +
			"Changes of other fields are no conflict.",
		Errors: []int{http.StatusForbidden, http.StatusConflict, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *changeItemInput) (*itemOutput, error) {
		change := in.Body.fields()
		change.Title, change.ParentID = in.Body.Title, in.Body.ParentID
		items, err := s.edit(ctx, httpapi.CurrentActor(ctx), []target{{Ref: in.Item, Version: in.Body.Version}}, change)
		if err != nil {
			return nil, err
		}
		return &itemOutput{Body: toBody(items[0])}, nil
	})

	huma.Register(members, huma.Operation{
		OperationID: "move-work-item", Method: http.MethodPost, Path: "/work-items/{item}/move", Tags: tags,
		Summary: "Move a work item to another place",
		Description: "For everyone who sees the project. Sets the status and the place in the order that people choose, which is one for the " +
			"whole project: also work items that a filter hides keep their place in it. Without `after` and `before` it goes to the end. " +
			"The answer is 409, with the work item as it is now in `current`, if someone else has moved it or changed its status since " +
			"`version` (`version_conflict`), or if the other work item is gone or has another status (`place_gone`).",
		Errors: []int{http.StatusForbidden, http.StatusConflict, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *moveItemInput) (*itemOutput, error) {
		item, err := s.move(ctx, httpapi.CurrentActor(ctx), target{Ref: in.Item, Version: in.Body.Version}, place{
			StatusID: in.Body.StatusID, After: in.Body.After, Before: in.Body.Before,
		})
		if err != nil {
			return nil, err
		}
		return &itemOutput{Body: toBody(item)}, nil
	})

	s.registerLinks(members)
	s.registerComments(members)
	s.registerAttachments(members)

	huma.Register(members, huma.Operation{
		OperationID: "update-work-items", Method: http.MethodPatch, Path: "/work-items", Tags: tags,
		Summary: "Change up to 100 work items at once",
		Description: "They all get the same values." + allOrNone + " Conflicts work as for one work item; `current` is then the list of " +
			"the work items that were changed by someone else.",
		Errors: []int{http.StatusForbidden, http.StatusConflict, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *changeItemsInput) (*itemsOutput, error) {
		targets := make([]target, len(in.Body.Items))
		for n, item := range in.Body.Items {
			targets[n] = target{Ref: item.ID.String(), Version: item.Version, Location: fmt.Sprintf("body.items[%d]", n)}
		}
		items, err := s.edit(ctx, httpapi.CurrentActor(ctx), targets, in.Body.fields())
		return &itemsOutput{Body: workItemsBody{Items: toBodies(items)}}, err
	})

	huma.Register(members, huma.Operation{
		OperationID: "archive-work-items", Method: http.MethodPost, Path: "/work-items/archive", Tags: tags,
		Summary: "Archive up to 100 work items",
		Description: "For owners, admins, the lead of the project and whoever created the work item." + allOrNone +
			" They disappear from lists and counts, and can be restored for 90 days.",
		DefaultStatus: http.StatusNoContent, Errors: []int{http.StatusForbidden, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *itemIDsInput) (*struct{}, error) {
		return nil, s.archive(ctx, httpapi.CurrentActor(ctx), in.targets())
	})

	huma.Register(members, huma.Operation{
		OperationID: "restore-work-items", Method: http.MethodPost, Path: "/work-items/restore", Tags: tags,
		Summary: "Bring archived work items back", Description: "For those who may archive them. They come back as they were." + allOrNone,
		DefaultStatus: http.StatusNoContent, Errors: []int{http.StatusForbidden, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *itemIDsInput) (*struct{}, error) {
		return nil, s.restore(ctx, httpapi.CurrentActor(ctx), in.targets())
	})
}
