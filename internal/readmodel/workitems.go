package readmodel

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"slices"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/platform/worklist"
	"github.com/Moccilabs/pacetion/internal/readmodel/store"
)

const (
	// nobody stands for work items without an assignee, as the key of a group.
	nobody = worklist.Nobody
	// noCycle does the same for work items without a cycle.
	noCycle = worklist.NoCycle
)

// checkFilters returns a 422 for filters that no list understands.
func checkFilters(in *worklist.Filters) error {
	var invalid *worklist.Invalid
	if err := in.Check(); errors.As(err, &invalid) {
		return invalidQuery(invalid.Filter, invalid.Message)
	} else if err != nil {
		return err
	}
	return nil
}

// foundFilters is what filters stand for right now, in the form that the queries need.
type foundFilters struct {
	people []uuid.UUID
	// nobody also lets work items without an assignee through, and noCycle those without a cycle.
	nobody, noCycle bool
	cycles          []uuid.UUID
	// only are the work items that the filter scope leaves. nil means all.
	only     []uuid.UUID
	calendar store.GetCalendarRow
}

// findFilters looks up what the filters stand for when this actor asks.
func findFilters(ctx context.Context, q *store.Queries, actor authz.Actor, projectID uuid.UUID, in *worklist.Filters) (f foundFilters, err error) {
	if f.people, f.nobody, err = in.People(actor.UserID); err != nil {
		return f, err
	}
	cycles, err := in.Cycles()
	if err != nil {
		return f, err
	}
	f.cycles, f.noCycle = cycles.IDs, cycles.None
	if f.calendar, err = q.GetCalendar(ctx, actor.WorkspaceID); err != nil {
		return f, err
	}
	if cycles.Active {
		active, err := q.ListActiveCycleIDs(ctx, store.ListActiveCycleIDsParams{WorkspaceID: actor.WorkspaceID, ProjectID: projectID, Today: f.calendar.Today})
		if err != nil {
			return f, err
		}
		// The empty ID finds nothing when there is no active cycle. No ID at all would find everything.
		f.cycles = append(append(f.cycles, uuid.Nil), active...)
	}
	if in.Scope == "" {
		return f, nil
	}
	from, err := in.CarriedFrom()
	if err != nil {
		return f, err
	}
	changes, err := readScopeChanges(ctx, q, actor.WorkspaceID, cycles.IDs[0], f.calendar.Timezone)
	if f.only = changes.added; in.Scope != worklist.AddedLate {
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
	worklist.Filters
	worklist.Order
	GroupBy string `query:"group_by" enum:"status,priority,assignee,cycle" doc:"Together with group: only one group of the list."`
	Group   string `query:"group" maxLength:"100" doc:"The key of a group from list-work-item-groups."`
	Parent  string `query:"parent" format:"uuid" doc:"Only the sub-tasks of the work item with this ID."`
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
	worklist.Filters
	GroupBy string `query:"group_by" enum:"status,priority,assignee,cycle,label" default:"status" doc:"A work item with several labels counts for each of them."`
}

type workItemGroupBody struct {
	Key      string `json:"key" doc:"The ID of the status, person, cycle or label, the priority, or none for work items of nobody and those without a cycle."`
	Name     string `json:"name" doc:"Empty for nobody and for no cycle."`
	Count    int    `json:"count"`
	Estimate int    `json:"estimate" doc:"The sum of the estimates, in points."`
}

type missingFilterBody struct {
	Filter string `json:"filter" enum:"status,assignee,label,cycle,scope" doc:"The name of the filter."`
	Value  string `json:"value" doc:"The ID that stands for nothing any more, or for nothing that the signed-in user may know about."`
}

type workItemGroupsBody struct {
	Groups []workItemGroupBody `json:"groups" nullable:"false" doc:"Only those with work items, in the order in which to show them."`
	Total  int                 `json:"total" doc:"How many work items the project has, whatever the filters."`
	// The page of a view explains with it why nothing matches.
	Missing []missingFilterBody `json:"missing" nullable:"false" doc:"The values of the filters that find nothing, because what they stand for was deleted or is hidden from the signed-in user."`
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
	// A cursor belongs to one order in one direction.
	sort := in.Sort
	if in.Descending() {
		sort += " desc"
	}
	after, err := parsePosition(in.Cursor, sort)
	if err != nil {
		return body, err
	}
	params := store.ListWorkItemsParams{
		WorkspaceID: actor.WorkspaceID, Sort: in.Sort, Descending: in.Descending(), Due: filled(in.Due), Statuses: filled(in.Status), Priorities: filled(in.Priority), Labels: filled(in.Label),
		Title: in.Title, Completed: !in.Completed.Not, MaxRows: int32(in.Limit + 1),
		HasCursor: in.Cursor != "", AfterNumber: after.Number, AfterText: after.Text, AfterID: after.ID,
	}
	if err := checkFilters(&in.Filters); err != nil {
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
	err = s.db.InSnapshot(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		q := store.New(tx)
		p, err := findProject(ctx, q, actor, in.Project)
		if err != nil {
			return err
		}
		params.ProjectID = p.ID
		f, err := findFilters(ctx, q, actor, p.ID, &in.Filters)
		if err != nil {
			return err
		}
		params.Assignees, params.Unassigned, params.Cycles, params.NoCycle, params.OnlyIds = f.people, f.nobody, f.cycles, f.noCycle, f.only
		params.Today, params.WeekStart = f.calendar.Today, f.calendar.WeekStart
		if err := q.PlanForValues(ctx); err != nil {
			return err
		}
		rows, err := q.ListWorkItems(ctx, params)
		if err != nil {
			return err
		}
		if len(rows) > in.Limit {
			rows = rows[:in.Limit]
			last := rows[in.Limit-1]
			if body.NextCursor, err = (position{Sort: sort, Number: last.NumberKey, Text: last.TextKey, ID: last.ID}).cursor(); err != nil {
				return err
			}
		}
		ids := make([]uuid.UUID, len(rows))
		for n, row := range rows {
			ids[n] = row.ID
		}
		if err := q.PlanOnce(ctx); err != nil {
			return err
		}
		found, err := describeItems(ctx, q, actor, ids)
		body.Items = make([]ListedWorkItemBody, len(found))
		for n, row := range found {
			body.Items[n] = toWorkItem(actor, row)
		}
		return err
	})
	return body, err
}

// describeItems says what a page of a list shows of its work items. It has to be in the snapshot in which
// the IDs were found, after PlanOnce.
func describeItems(ctx context.Context, q *store.Queries, actor authz.Actor, ids []uuid.UUID) ([]store.DescribeWorkItemsRow, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	return q.DescribeWorkItems(ctx, store.DescribeWorkItemsParams{WorkspaceID: actor.WorkspaceID, Ids: ids})
}

func toWorkItem(actor authz.Actor, row store.DescribeWorkItemsRow) ListedWorkItemBody {
	resource := authz.Resource{WorkspaceID: actor.WorkspaceID, ProjectID: row.ProjectID}
	body := ListedWorkItemBody{
		ID: row.ID, Code: code(row.Identifier, row.Number), Title: row.Title, StatusID: row.StatusID, Priority: row.Priority,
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
		WorkspaceID: actor.WorkspaceID, GroupBy: in.GroupBy, Due: filled(in.Due), Statuses: filled(in.Status), Priorities: filled(in.Priority), Labels: filled(in.Label),
		Title: in.Title, Completed: !in.Completed.Not,
	}
	if err := checkFilters(&in.Filters); err != nil {
		return body, err
	}
	err = s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		q := store.New(tx)
		p, err := findProject(ctx, q, actor, in.Project)
		if err != nil {
			return err
		}
		params.ProjectID = p.ID
		f, err := findFilters(ctx, q, actor, p.ID, &in.Filters)
		if err != nil {
			return err
		}
		params.Assignees, params.Unassigned, params.Cycles, params.NoCycle, params.OnlyIds = f.people, f.nobody, f.cycles, f.noCycle, f.only
		params.Today, params.WeekStart = f.calendar.Today, f.calendar.WeekStart
		if err := q.PlanForValues(ctx); err != nil {
			return err
		}
		rows, err := q.GroupWorkItems(ctx, params)
		if err != nil {
			return err
		}
		body.Groups = make([]workItemGroupBody, len(rows))
		for n, row := range rows {
			body.Groups[n] = workItemGroupBody{Key: row.Key, Name: row.Name, Count: int(row.Items), Estimate: int(row.Points)}
		}
		if reflect.ValueOf(in.Filters).IsZero() && in.GroupBy != "label" {
			for _, group := range body.Groups { // every work item is in one of them
				body.Total += group.Count
			}
		} else {
			total, err := q.CountWorkItems(ctx, store.CountWorkItemsParams{WorkspaceID: actor.WorkspaceID, ProjectID: p.ID})
			if err != nil {
				return err
			}
			body.Total = int(total)
		}
		body.Missing, err = missingFilters(ctx, q, actor, p.ID, &in.Filters)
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
