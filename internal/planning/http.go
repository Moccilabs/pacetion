package planning

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"

	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
)

type cycleLeadBody struct {
	UserID uuid.UUID `json:"user_id"`
	Name   string    `json:"name"`
}

// The list in readmodel answers with the same fields.
type cycleBody struct {
	ID          uuid.UUID      `json:"id"`
	Name        string         `json:"name"`
	Description string         `json:"description" doc:"Can be empty."`
	StartsOn    httpapi.Date   `json:"starts_on" doc:"The first day, in the timezone of the workspace."`
	EndsOn      httpapi.Date   `json:"ends_on" doc:"The last day, which belongs to the cycle."`
	State       string         `json:"state" enum:"upcoming,active,completed" doc:"Upcoming until the first day. From then on active, also after the last day, until someone completes the cycle."`
	Lead        *cycleLeadBody `json:"lead,omitempty" doc:"Missing when nobody leads the cycle."`
	CompletedAt *time.Time     `json:"completed_at,omitempty"`
	CompletedBy *cycleLeadBody `json:"completed_by,omitempty" doc:"Missing until someone completes the cycle, and when their account is gone."`
	Version     int32          `json:"version" doc:"Send it along when you change the cycle."`
	CreatedAt   time.Time      `json:"created_at"`
}

func toBody(c Cycle) cycleBody {
	body := cycleBody{
		ID: c.ID, Name: c.Name, Description: c.Description, StartsOn: httpapi.Date{Time: c.StartsOn.Time}, EndsOn: httpapi.Date{Time: c.EndsOn.Time},
		State: c.State, Version: c.Version, CreatedAt: c.CreatedAt.UTC(),
	}
	if c.LeadID != nil {
		body.Lead = &cycleLeadBody{UserID: *c.LeadID, Name: c.LeadName}
	}
	if c.CompletedAt != nil {
		at := c.CompletedAt.UTC()
		body.CompletedAt = &at
	}
	if c.CompletedBy != nil {
		body.CompletedBy = &cycleLeadBody{UserID: *c.CompletedBy, Name: c.CompleterName}
	}
	return body
}

type cycleOutput struct {
	Body cycleBody
}

type newCycleBody struct {
	Name        string       `json:"name" minLength:"1" maxLength:"80" pattern:"^[^\\p{Cc}]*$" patternDescription:"text on one line"`
	Description string       `json:"description,omitempty" maxLength:"500" pattern:"^[\\n\\P{Cc}]*$" patternDescription:"text"`
	StartsOn    httpapi.Date `json:"starts_on" doc:"The first day. It can be in the past."`
	EndsOn      httpapi.Date `json:"ends_on" doc:"The last day. A cycle has up to 366 days."`
	LeadID      *uuid.UUID   `json:"lead_id,omitempty" doc:"Someone who can see the project. Without it, nobody leads the cycle."`
}

type createCycleInput struct {
	Slug    string `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Project string `path:"project" maxLength:"200" doc:"The ID of the project, or any identifier that it has or had."`
	Body    newCycleBody
}

type oneCycleInput struct {
	Slug    string    `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Project string    `path:"project" maxLength:"200" doc:"The ID of the project, or any identifier that it has or had."`
	Cycle   uuid.UUID `path:"cycle"`
}

type cycleChangeBody struct {
	Version     int32                       `json:"version" doc:"The version that the change is based on. If the cycle has changed since then, the answer is 409."`
	Name        *string                     `json:"name,omitempty" minLength:"1" maxLength:"80" pattern:"^[^\\p{Cc}]*$" patternDescription:"text on one line"`
	Description *string                     `json:"description,omitempty" maxLength:"500" pattern:"^[\\n\\P{Cc}]*$" patternDescription:"text" doc:"Empty removes it."`
	StartsOn    *httpapi.Date               `json:"starts_on,omitempty"`
	EndsOn      *httpapi.Date               `json:"ends_on,omitempty"`
	LeadID      httpapi.Optional[uuid.UUID] `json:"lead_id,omitempty" required:"false" doc:"Someone who can see the project. null removes the lead."`
}

type changeCycleInput struct {
	Slug    string    `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Project string    `path:"project" maxLength:"200" doc:"The ID of the project, or any identifier that it has or had."`
	Cycle   uuid.UUID `path:"cycle"`
	Body    cycleChangeBody
}

type leftoversBody struct {
	To       string         `json:"to" enum:"cycle,new_cycle,none,nothing" doc:"cycle moves them to cycle_id, new_cycle creates that cycle first, and none leaves them in the project without a cycle. nothing says that you expect no such work items: if there are any, apart from archived ones, the answer is 409."`
	CycleID  *uuid.UUID     `json:"cycle_id,omitempty" doc:"Another cycle of the project that is not completed."`
	NewCycle *nextCycleBody `json:"new_cycle,omitempty"`
}

type nextCycleBody struct {
	Name     string       `json:"name" minLength:"1" maxLength:"80" pattern:"^[^\\p{Cc}]*$" patternDescription:"text on one line"`
	StartsOn httpapi.Date `json:"starts_on" doc:"The first day."`
	EndsOn   httpapi.Date `json:"ends_on" doc:"The last day. A cycle has up to 366 days."`
}

type completeCycleInput struct {
	Slug    string    `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Project string    `path:"project" maxLength:"200" doc:"The ID of the project, or any identifier that it has or had."`
	Cycle   uuid.UUID `path:"cycle"`
	Body    struct {
		Version   int32         `json:"version" doc:"The version of the cycle that you have seen. If it has changed since then, the answer is 409."`
		Leftovers leftoversBody `json:"leftovers" doc:"Where the work items go that do not have a status of the category done."`
	}
}

// destination reads the choice, or says what is missing.
func (b leftoversBody) destination() (rest destination, err error) {
	switch {
	case b.To == "cycle" && b.CycleID == nil:
		return rest, huma.Error422UnprocessableEntity(checkFields, &huma.ErrorDetail{Location: "body.leftovers.cycle_id", Message: "choose a cycle"})
	case b.To == "cycle":
		rest.Cycle = b.CycleID
	case b.To == "new_cycle" && b.NewCycle == nil:
		return rest, huma.Error422UnprocessableEntity(checkFields, &huma.ErrorDetail{Location: "body.leftovers.new_cycle", Message: "describe the new cycle"})
	case b.To == "new_cycle":
		rest.New = &fields{Name: &b.NewCycle.Name, StartsOn: &b.NewCycle.StartsOn, EndsOn: &b.NewCycle.EndsOn}
	case b.To == "nothing":
		rest.Nothing = true
	}
	return rest, nil
}

type cycleTargetBody struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

type completedCycleOutput struct {
	Body struct {
		Cycle   cycleBody        `json:"cycle"`
		Moved   int              `json:"moved" doc:"How many work items were not completed at that moment, without archived ones."`
		MovedTo *cycleTargetBody `json:"moved_to,omitempty" doc:"The cycle that they are in now. Missing when they are in none."`
	}
}

// Register adds the operations. members is a group from workspace.Service.MemberGroup.
func (s *Service) Register(members huma.API) {
	s.registerViews(members)
	tags := []string{"Cycles"}
	const overlap = "Days that another cycle of the project has already get 409 with the code `cycle_overlap`."
	huma.Register(members, huma.Operation{
		OperationID: "create-cycle", Method: http.MethodPost, Path: "/projects/{project}/cycles", Tags: tags,
		Summary: "Plan a cycle", Description: "For everyone who sees the project but guests. " + overlap,
		DefaultStatus: http.StatusCreated, Errors: []int{http.StatusForbidden, http.StatusConflict, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *createCycleInput) (*cycleOutput, error) {
		cycle, err := s.create(ctx, httpapi.CurrentActor(ctx), in.Project, fields{
			Name: &in.Body.Name, Description: &in.Body.Description, StartsOn: &in.Body.StartsOn, EndsOn: &in.Body.EndsOn,
			Lead: httpapi.Optional[uuid.UUID]{Sent: true, Value: in.Body.LeadID},
		})
		return &cycleOutput{Body: toBody(cycle)}, err
	})

	huma.Register(members, huma.Operation{
		OperationID: "get-cycle", Method: http.MethodGet, Path: "/projects/{project}/cycles/{cycle}", Tags: tags,
		Summary: "Get a cycle", Errors: []int{http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *oneCycleInput) (*cycleOutput, error) {
		cycle, err := s.get(ctx, httpapi.CurrentActor(ctx), in.Project, in.Cycle)
		return &cycleOutput{Body: toBody(cycle)}, err
	})

	huma.Register(members, huma.Operation{
		OperationID: "update-cycle", Method: http.MethodPatch, Path: "/projects/{project}/cycles/{cycle}", Tags: tags,
		Summary: "Change a cycle",
		Description: "For everyone who sees the project but guests. Fields that are missing stay as they are. " + overlap +
			" An outdated version gets 409 with the code `version_conflict`, and a completed cycle 409 with the code `cycle_completed`.",
		Errors: []int{http.StatusForbidden, http.StatusConflict, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *changeCycleInput) (*cycleOutput, error) {
		b := in.Body
		cycle, err := s.update(ctx, httpapi.CurrentActor(ctx), in.Project, in.Cycle,
			fields{Name: b.Name, Description: b.Description, StartsOn: b.StartsOn, EndsOn: b.EndsOn, Lead: b.LeadID}, b.Version)
		return &cycleOutput{Body: toBody(cycle)}, err
	})

	huma.Register(members, huma.Operation{
		OperationID: "delete-cycle", Method: http.MethodDelete, Path: "/projects/{project}/cycles/{cycle}", Tags: tags,
		Summary:       "Delete a cycle",
		Description:   "For everyone who sees the project but guests. Its work items stay, without a cycle. A completed cycle gets 409 with the code `cycle_completed`.",
		DefaultStatus: http.StatusNoContent, Errors: []int{http.StatusForbidden, http.StatusConflict, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *oneCycleInput) (*struct{}, error) {
		return nil, s.delete(ctx, httpapi.CurrentActor(ctx), in.Project, in.Cycle)
	})

	huma.Register(members, huma.Operation{
		OperationID: "complete-cycle", Method: http.MethodPost, Path: "/projects/{project}/cycles/{cycle}/complete", Tags: tags,
		Summary: "Complete a cycle",
		Description: "For everyone who sees the project but guests. The cycle keeps the work items that are completed, and its numbers stay as they are now. The others go " +
			"where you choose, all of them or, with any error, none. If someone else was faster, the answer is 409 with the code `already_completed` and says who. " +
			"A cycle that has not started gets 409 with the code `cycle_not_started`, an outdated version 409 with the code `version_conflict`, and a cycle in " +
			"leftovers that was deleted or completed 409 with the code `target_gone`. If you expect that nothing is left and something is, the answer is 409 with the code `something_left`. " + overlap,
		DefaultStatus: http.StatusOK, Errors: []int{http.StatusForbidden, http.StatusConflict, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *completeCycleInput) (*completedCycleOutput, error) {
		rest, err := in.Body.Leftovers.destination()
		if err != nil {
			return nil, err
		}
		done, err := s.complete(ctx, httpapi.CurrentActor(ctx), in.Project, in.Cycle, in.Body.Version, rest)
		if err != nil {
			return nil, err
		}
		out := &completedCycleOutput{}
		out.Body.Cycle, out.Body.Moved = toBody(done.Cycle), done.Moved
		if done.To != nil {
			out.Body.MovedTo = &cycleTargetBody{ID: done.To.ID, Name: done.To.Name}
		}
		return out, nil
	})
}
