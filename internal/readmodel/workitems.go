package readmodel

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/readmodel/store"
)

const (
	// nobody stands for work items without an assignee, in filters and as the key of a group.
	nobody = "none"
	// noCycle does the same for work items without a cycle.
	noCycle = "none"
	// activeCycle stands for the cycle that is active now, or several if one has not been completed.
	activeCycle = "active"
	// addedLate stands for work items that came into a cycle after its first day.
	addedLate = "added"
)

// WorkItemFilters are the same for the list and its groups.
type WorkItemFilters struct {
	Status    []uuid.UUID `query:"status" nullable:"false" maxItems:"100" doc:"Only work items with one of these statuses."`
	Priority  []string    `query:"priority" nullable:"false" enum:"none,low,medium,high,urgent" maxItems:"5"`
	Assignee  []string    `query:"assignee" nullable:"false" maxItems:"100" doc:"IDs of people, or none for work items of nobody."`
	Label     []uuid.UUID `query:"label" nullable:"false" maxItems:"100" doc:"Only work items with at least one of these labels."`
	Cycle     []string    `query:"cycle" nullable:"false" maxItems:"100" doc:"IDs of cycles, active for the cycle that is active now, or none for work items without a cycle."`
	Scope     string      `query:"scope" maxLength:"100" doc:"Together with the ID of one cycle in cycle: added for the work items that came into it after its first day, or the ID of the earlier cycle that they were carried over from."`
	Title     string      `query:"title" maxLength:"255" pattern:"^[^\\p{Cc}]*$" patternDescription:"text on one line" doc:"Part of the title."`
	Completed bool        `query:"completed" default:"true" doc:"Whether work items in a status that means done are listed too."`
}

// assignees splits the filter into people and nobody.
func (in *WorkItemFilters) assignees() (ids []uuid.UUID, unassigned bool, err error) {
	ids = []uuid.UUID{}
	for _, value := range in.Assignee {
		if value == nobody {
			unassigned = true
			continue
		}
		id, err := uuid.Parse(value)
		if err != nil {
			return nil, false, invalidQuery("assignee", "expected the ID of a person or none")
		}
		ids = append(ids, id)
	}
	return ids, unassigned, nil
}

// cycleFilter is the filters about cycles in the form that the queries need.
type cycleFilter struct {
	ids []uuid.UUID
	// none also lets work items without a cycle through.
	none bool
	// only are the work items that the filter scope leaves. nil means all.
	only []uuid.UUID
}

// cycles looks up what the filters about cycles stand for right now.
func (in *WorkItemFilters) cycles(ctx context.Context, q *store.Queries, workspaceID, projectID uuid.UUID) (f cycleFilter, err error) {
	f.ids = []uuid.UUID{}
	for _, value := range in.Cycle {
		switch value {
		case noCycle:
			f.none = true
		case activeCycle:
			calendar, err := q.GetCalendar(ctx, workspaceID)
			if err != nil {
				return f, err
			}
			active, err := q.ListActiveCycleIDs(ctx, store.ListActiveCycleIDsParams{WorkspaceID: workspaceID, ProjectID: projectID, Today: calendar.Today})
			if err != nil {
				return f, err
			}
			// The empty ID finds nothing when there is no active cycle. No ID at all would find everything.
			f.ids = append(append(f.ids, uuid.Nil), active...)
		default:
			id, err := uuid.Parse(value)
			if err != nil {
				return f, invalidQuery("cycle", "expected the ID of a cycle, active or none")
			}
			f.ids = append(f.ids, id)
		}
	}
	if in.Scope == "" {
		return f, nil
	}
	if len(in.Cycle) != 1 || len(f.ids) != 1 {
		return f, invalidQuery("scope", "send the ID of one cycle with it")
	}
	from, err := uuid.Parse(in.Scope)
	if err != nil && in.Scope != addedLate {
		return f, invalidQuery("scope", "expected added or the ID of a cycle")
	}
	calendar, err := q.GetCalendar(ctx, workspaceID)
	if err != nil {
		return f, err
	}
	changes, err := readScopeChanges(ctx, q, workspaceID, f.ids[0], calendar.Timezone)
	if f.only = changes.added; in.Scope != addedLate {
		f.only = filled(changes.carried[from])
	}
	return f, err
}

func invalidQuery(name, message string) error {
	return huma.Error422UnprocessableEntity("Check the filters.", &huma.ErrorDetail{Location: "query." + name, Message: message})
}

// filled turns nil into an empty list: to the database nil would be NULL.
func filled[T any](list []T) []T {
	if list == nil {
		return []T{}
	}
	return list
}

type listWorkItemsInput struct {
	Slug    string `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Project string `path:"project" maxLength:"200" doc:"The ID of the project, or any identifier that it has or had."`
	WorkItemFilters
	GroupBy string `query:"group_by" enum:"status,priority,assignee,cycle" doc:"Together with group: only one group of the list."`
	Group   string `query:"group" maxLength:"100" doc:"The key of a group from list-work-item-groups."`
	Parent  string `query:"parent" format:"uuid" doc:"Only the sub-tasks of the work item with this ID."`
	Sort    string `query:"sort" enum:"due_date,priority,created,updated,manual" default:"due_date" doc:"Work items without a due date come last, urgent ones and those created or updated last come first."`
	Cursor  string `query:"cursor" maxLength:"2000" doc:"next_cursor of the previous page. It belongs to one order."`
	Limit   int    `query:"limit" minimum:"1" maximum:"100" default:"50"`
}

// ListedWorkItemBody has the same fields as the answers of the module workitem, and counts what
// belongs to it.
type ListedWorkItemBody struct {
	ID           uuid.UUID     `json:"id"`
	Code         string        `json:"code" example:"WEB-12"`
	Title        string        `json:"title"`
	StatusID     uuid.UUID     `json:"status_id"`
	Priority     string        `json:"priority" enum:"none,low,medium,high,urgent"`
	Assignee     *personBody   `json:"assignee,omitempty" doc:"Missing when it is nobody's."`
	AssigneeText *string       `json:"assignee_text,omitempty" doc:"The name of someone without an account, from an import. Changing the assignee removes it."`
	LabelIDs     []uuid.UUID   `json:"label_ids" nullable:"false"`
	DueDate      *httpapi.Date `json:"due_date,omitempty"`
	Estimate     *int32        `json:"estimate,omitempty" minimum:"0" maximum:"100" doc:"In points."`
	ParentID     *uuid.UUID    `json:"parent_id,omitempty" doc:"The work item that this one is a sub-task of. That one may be archived."`
	CycleID      *uuid.UUID    `json:"cycle_id,omitempty" doc:"The cycle that it belongs to. Missing when it is in none."`
	CreatedBy    *personBody   `json:"created_by,omitempty" doc:"Missing when the account is gone."`
	Version      int32         `json:"version" doc:"Send it along when you change the work item."`
	CreatedAt    time.Time     `json:"created_at"`
	UpdatedAt    time.Time     `json:"updated_at"`
	CanArchive   bool          `json:"can_archive" doc:"Whether the signed-in user may archive it."`
	WorkItemCounts
}

// WorkItemCounts says how much belongs to a work item.
type WorkItemCounts struct {
	CommentCount     int32 `json:"comment_count"`
	SubTaskCount     int32 `json:"sub_task_count"`
	DoneSubTaskCount int32 `json:"done_sub_task_count" doc:"How many of the sub-tasks have a status that means done."`
}

type workItemListBody struct {
	Items      []ListedWorkItemBody `json:"items" nullable:"false"`
	NextCursor string               `json:"next_cursor,omitempty" doc:"Missing on the last page."`
}

type workItemListOutput struct {
	Body workItemListBody
}

type groupWorkItemsInput struct {
	Slug    string `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Project string `path:"project" maxLength:"200" doc:"The ID of the project, or any identifier that it has or had."`
	WorkItemFilters
	GroupBy string `query:"group_by" enum:"status,priority,assignee,cycle,label" default:"status" doc:"A work item with several labels counts for each of them."`
}

type workItemGroupBody struct {
	Key   string `json:"key" doc:"The ID of the status, person, cycle or label, the priority, or none for work items of nobody and those without a cycle."`
	Name  string `json:"name" doc:"Empty for nobody and for no cycle."`
	Count int    `json:"count"`
}

type workItemGroupsBody struct {
	Groups []workItemGroupBody `json:"groups" nullable:"false" doc:"Only those with work items, in the order in which to show them."`
	Total  int                 `json:"total" doc:"How many work items the project has, whatever the filters."`
}

type workItemGroupsOutput struct {
	Body workItemGroupsBody
}

type listProjectPeopleInput struct {
	Slug    string `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Project string `path:"project" maxLength:"200" doc:"The ID of the project, or any identifier that it has or had."`
	Search  string `query:"search" maxLength:"80" pattern:"^[^\\p{Cc}]*$" patternDescription:"text on one line" doc:"Part of a name."`
	Cursor  string `query:"cursor" maxLength:"100" doc:"next_cursor of the previous page."`
	Limit   int    `query:"limit" minimum:"1" maximum:"100" default:"50"`
}

type peopleListBody struct {
	Items      []personBody `json:"items" nullable:"false"`
	NextCursor string       `json:"next_cursor,omitempty" doc:"Missing on the last page."`
}

type peopleListOutput struct {
	Body peopleListBody
}

func (s *Service) registerWorkItems(members huma.API) {
	huma.Register(members, huma.Operation{
		OperationID: "list-work-items", Method: http.MethodGet, Path: "/projects/{project}/work-items", Tags: []string{"Work items"},
		Summary: "List the work items of a project",
		Description: "Several values of one filter mean any of them; different filters have to match all. IDs that do not exist, or that the " +
			"signed-in user may not know about, find nothing.",
		Errors: []int{http.StatusBadRequest, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *listWorkItemsInput) (*workItemListOutput, error) {
		body, err := s.listWorkItems(ctx, httpapi.CurrentActor(ctx), in)
		return &workItemListOutput{Body: body}, err
	})

	huma.Register(members, huma.Operation{
		OperationID: "list-work-item-groups", Method: http.MethodGet, Path: "/projects/{project}/work-item-groups", Tags: []string{"Work items"},
		Summary: "Count the work items of a project", Description: "By the value of one field, with the same filters as the list.",
		Errors: []int{http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *groupWorkItemsInput) (*workItemGroupsOutput, error) {
		body, err := s.groupWorkItems(ctx, httpapi.CurrentActor(ctx), in)
		return &workItemGroupsOutput{Body: body}, err
	})

	huma.Register(members, huma.Operation{
		OperationID: "list-project-people", Method: http.MethodGet, Path: "/projects/{project}/people", Tags: []string{"Projects"},
		Summary: "List everyone who sees a project", Description: "These are the people that a work item can be assigned to.",
		Errors: []int{http.StatusBadRequest, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *listProjectPeopleInput) (*peopleListOutput, error) {
		body, err := s.listProjectPeople(ctx, httpapi.CurrentActor(ctx), in)
		return &peopleListOutput{Body: body}, err
	})
}

// position is where a page of work items ends. It holds the keys of the last row instead of
// only its ID, so that the next page also starts in the right place after the row has changed.
type position struct {
	Sort   string    `json:"s"`
	Number int64     `json:"n"`
	Text   string    `json:"t,omitempty"`
	ID     uuid.UUID `json:"i"`
}

func (p position) cursor() (string, error) {
	b, err := json.Marshal(p)
	return base64.RawURLEncoding.EncodeToString(b), err
}

func parsePosition(cursor, sort string) (p position, err error) {
	if cursor == "" {
		return position{}, nil
	}
	b, err := base64.RawURLEncoding.DecodeString(cursor)
	if err == nil {
		err = json.Unmarshal(b, &p)
	}
	if err != nil || p.Sort != sort || p.ID == uuid.Nil {
		return position{}, httpapi.InvalidCursor()
	}
	return p, nil
}

// only adds the group that the actor asked for to the query.
func (in *listWorkItemsInput) only(q *store.ListWorkItemsParams) error {
	if in.Group == "" && in.GroupBy == "" {
		return nil
	}
	if in.Group == "" || in.GroupBy == "" {
		return invalidQuery("group", "send group and group_by together")
	}
	if in.GroupBy == "priority" {
		if !slices.Contains([]string{"none", "low", "medium", "high", "urgent"}, in.Group) {
			return invalidQuery("group", "expected the key of a group")
		}
		q.OnlyPriority = &in.Group
		return nil
	}
	if in.GroupBy == "assignee" && in.Group == nobody {
		q.OnlyUnassigned = true
		return nil
	}
	if in.GroupBy == "cycle" && in.Group == noCycle {
		q.OnlyNoCycle = true
		return nil
	}
	id, err := uuid.Parse(in.Group)
	if err != nil {
		return invalidQuery("group", "expected the key of a group")
	}
	switch in.GroupBy {
	case "status":
		q.OnlyStatus = &id
	case "cycle":
		q.OnlyCycle = &id
	default:
		q.OnlyAssignee = &id
	}
	return nil
}

func (s *Service) listWorkItems(ctx context.Context, actor authz.Actor, in *listWorkItemsInput) (body workItemListBody, err error) {
	after, err := parsePosition(in.Cursor, in.Sort)
	if err != nil {
		return body, err
	}
	params := store.ListWorkItemsParams{
		WorkspaceID: actor.WorkspaceID, Sort: in.Sort, Statuses: filled(in.Status), Priorities: filled(in.Priority), Labels: filled(in.Label),
		Title: in.Title, Completed: in.Completed, MaxRows: int32(in.Limit + 1),
		HasCursor: in.Cursor != "", AfterNumber: after.Number, AfterText: after.Text, AfterID: after.ID,
	}
	if params.Assignees, params.Unassigned, err = in.assignees(); err != nil {
		return body, err
	}
	if err := in.only(&params); err != nil {
		return body, err
	}
	if in.Parent != "" {
		parent, err := uuid.Parse(in.Parent)
		if err != nil {
			return body, invalidQuery("parent", "expected the ID of a work item")
		}
		params.OnlyParent = &parent
	}
	err = s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		q := store.New(tx)
		p, err := findProject(ctx, q, actor, in.Project)
		if err != nil {
			return err
		}
		params.ProjectID = p.ID
		cycles, err := in.cycles(ctx, q, actor.WorkspaceID, p.ID)
		if err != nil {
			return err
		}
		params.Cycles, params.NoCycle, params.OnlyIds = cycles.ids, cycles.none, cycles.only
		rows, err := q.ListWorkItems(ctx, params)
		if err != nil {
			return err
		}
		if len(rows) > in.Limit {
			rows = rows[:in.Limit]
			last := rows[in.Limit-1]
			if body.NextCursor, err = (position{Sort: in.Sort, Number: last.NumberKey, Text: last.TextKey, ID: last.ID}).cursor(); err != nil {
				return err
			}
		}
		body.Items = make([]ListedWorkItemBody, len(rows))
		for n, row := range rows {
			body.Items[n] = toWorkItem(actor, p, row)
		}
		return nil
	})
	return body, err
}

func toWorkItem(actor authz.Actor, p store.FindProjectRow, row store.ListWorkItemsRow) ListedWorkItemBody {
	resource := authz.Resource{WorkspaceID: actor.WorkspaceID, ProjectID: p.ID}
	body := ListedWorkItemBody{
		ID: row.ID, Code: fmt.Sprintf("%s-%d", p.Identifier, row.Number), Title: row.Title, StatusID: row.StatusID, Priority: row.Priority,
		AssigneeText: row.AssigneeText, LabelIDs: filled(row.LabelIds), DueDate: httpapi.NewDate(row.DueDate), Estimate: row.Estimate, ParentID: row.ParentID, CycleID: row.CycleID, Version: row.Version,
		CreatedAt: row.CreatedAt.UTC(), UpdatedAt: row.UpdatedAt.UTC(),
		WorkItemCounts: WorkItemCounts{CommentCount: row.CommentCount, SubTaskCount: row.SubTaskCount, DoneSubTaskCount: row.DoneSubTaskCount},
	}
	if row.AssigneeID != nil {
		body.Assignee = &personBody{UserID: *row.AssigneeID, Name: row.AssigneeName}
	}
	if row.CreatedBy != nil {
		body.CreatedBy = &personBody{UserID: *row.CreatedBy, Name: row.CreatorName}
		resource.CreatorID = *row.CreatedBy
	}
	body.CanArchive = authz.Can(actor, authz.WorkItemArchive, resource)
	return body
}

func (s *Service) groupWorkItems(ctx context.Context, actor authz.Actor, in *groupWorkItemsInput) (body workItemGroupsBody, err error) {
	params := store.GroupWorkItemsParams{
		WorkspaceID: actor.WorkspaceID, GroupBy: in.GroupBy, Statuses: filled(in.Status), Priorities: filled(in.Priority), Labels: filled(in.Label),
		Title: in.Title, Completed: in.Completed,
	}
	if params.Assignees, params.Unassigned, err = in.assignees(); err != nil {
		return body, err
	}
	err = s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		q := store.New(tx)
		p, err := findProject(ctx, q, actor, in.Project)
		if err != nil {
			return err
		}
		params.ProjectID = p.ID
		cycles, err := in.cycles(ctx, q, actor.WorkspaceID, p.ID)
		if err != nil {
			return err
		}
		params.Cycles, params.NoCycle, params.OnlyIds = cycles.ids, cycles.none, cycles.only
		calendar, err := q.GetCalendar(ctx, actor.WorkspaceID)
		if err != nil {
			return err
		}
		params.Today = calendar.Today
		rows, err := q.GroupWorkItems(ctx, params)
		if err != nil {
			return err
		}
		body.Groups = make([]workItemGroupBody, len(rows))
		for n, row := range rows {
			body.Groups[n] = workItemGroupBody{Key: row.Key, Name: row.Name, Count: int(row.Items)}
		}
		total, err := q.CountWorkItems(ctx, store.CountWorkItemsParams{WorkspaceID: actor.WorkspaceID, ProjectID: p.ID})
		body.Total = int(total)
		return err
	})
	return body, err
}

func (s *Service) listProjectPeople(ctx context.Context, actor authz.Actor, in *listProjectPeopleInput) (body peopleListBody, err error) {
	after, err := httpapi.DecodeCursor(in.Cursor)
	if err != nil {
		return body, err
	}
	var rows []store.ListProjectPeopleRow
	err = s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		q := store.New(tx)
		p, err := findProject(ctx, q, actor, in.Project)
		if err != nil {
			return err
		}
		rows, err = q.ListProjectPeople(ctx, store.ListProjectPeopleParams{
			WorkspaceID: actor.WorkspaceID, ProjectID: p.ID, After: after, Search: in.Search, MaxRows: int32(in.Limit + 1),
			AllRoles: authz.RolesWith(authz.ProjectView), OpenRoles: authz.RolesWith(authz.ProjectViewOpen),
		})
		return err
	})
	if err != nil {
		return body, err
	}
	if len(rows) > in.Limit {
		rows = rows[:in.Limit]
		body.NextCursor = httpapi.EncodeCursor(rows[in.Limit-1].MembershipID)
	}
	body.Items = make([]personBody, len(rows))
	for n, row := range rows {
		body.Items[n] = personBody{UserID: row.UserID, Name: row.Name}
	}
	return body, nil
}
