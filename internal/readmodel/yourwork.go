package readmodel

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/readmodel/store"
)

// The lists of work items that somebody has something to do with.
const (
	listAssigned   = "assigned"
	listCreated    = "created"
	listSubscribed = "subscribed"
)

// The values of the filter within. The last days include today.
const (
	withinToday    = "today"
	withinThisWeek = "this_week"
	withinAllTime  = "all_time"
)

// lastDays says how many days the other values of within are.
var lastDays = map[string]int{"last_7_days": 7, "last_30_days": 30, "last_90_days": 90}

// dueToday is the group of what has to be done today.
const dueToday = "today"

const yourWorkSort = "your_work"

// YourWorkFilters are the same for the list, its groups and the numbers of the home page.
type YourWorkFilters struct {
	List      string `query:"list" enum:"assigned,created,subscribed" default:"assigned" doc:"The work items that the signed-in user has, created, or follows."`
	Within    string `query:"within" enum:"today,this_week,last_7_days,last_30_days,last_90_days,all_time" default:"all_time" doc:"Only those that the user has got, created or followed since the first of these days. They end today, where the reader is."`
	Due       string `query:"due" enum:"overdue,today,this_week,later,none,completed" doc:"Only one group of the list."`
	Category  string `query:"category" enum:"open,in_progress,done" doc:"Only those with a status of this category."`
	Completed bool   `query:"completed" default:"true" doc:"Whether work items in a status that means done are listed too."`
}

// YourWorkPlace says in which workspace the reader is, and where on earth.
type YourWorkPlace struct {
	Slug     string `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Timezone string `query:"timezone" maxLength:"100" example:"Asia/Jakarta" doc:"Where the reader is, an IANA name. It only counts for people who have not chosen a timezone in their profile; without it, that of the workspace applies."`
}

type listYourWorkInput struct {
	YourWorkPlace
	YourWorkFilters
	Cursor string `query:"cursor" maxLength:"2000" doc:"next_cursor of the previous page."`
	Limit  int    `query:"limit" minimum:"1" maximum:"100" default:"50"`
}

type namedStatusBody struct {
	ID       uuid.UUID `json:"id"`
	Name     string    `json:"name"`
	Category string    `json:"category" enum:"open,in_progress,done"`
	Color    string    `json:"color" enum:"chart-1,chart-2,chart-3,chart-5,destructive,muted-foreground"`
}

type yourWorkItemBody struct {
	ListedWorkItemBody
	Project itemProjectBody `json:"project"`
	Status  namedStatusBody `json:"status"`
	Due     string          `json:"due" enum:"overdue,today,this_week,later,none,completed" doc:"The group that it is in."`
}

type yourWorkListBody struct {
	Items      []yourWorkItemBody `json:"items" nullable:"false"`
	NextCursor string             `json:"next_cursor,omitempty" doc:"Missing on the last page."`
}

type yourWorkListOutput struct {
	Body yourWorkListBody
}

type groupYourWorkInput struct {
	YourWorkPlace
	YourWorkFilters
}

type yourWorkGroupBody struct {
	Due   string `json:"due" enum:"overdue,today,this_week,later,none,completed" doc:"When they are due. Completed ones are in a group of their own, whatever their due date."`
	Count int    `json:"count"`
}

type yourWorkGroupsBody struct {
	Groups []yourWorkGroupBody `json:"groups" nullable:"false" doc:"Only those with work items, in the order in which to show them."`
	Total  int                 `json:"total" doc:"How many work items match the filters."`
}

type yourWorkGroupsOutput struct {
	Body yourWorkGroupsBody
}

func (s *Service) registerYourWork(members huma.API) {
	tags := []string{"Your work"}
	huma.Register(members, huma.Operation{
		OperationID: "list-your-work", Method: http.MethodGet, Path: "/your-work", Tags: tags,
		Summary:     "List your work items in all projects",
		Description: "The group that is due first comes first. In a group, the most urgent work items are at the top.",
		Errors:      []int{http.StatusBadRequest, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *listYourWorkInput) (*yourWorkListOutput, error) {
		body, err := s.listYourWork(ctx, httpapi.CurrentActor(ctx), in)
		return &yourWorkListOutput{Body: body}, err
	})

	huma.Register(members, huma.Operation{
		OperationID: "list-your-work-groups", Method: http.MethodGet, Path: "/your-work/groups", Tags: tags,
		Summary: "Count your work items in all projects", Description: "By when they are due, with the same filters as the list.",
		Errors: []int{http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *groupYourWorkInput) (*yourWorkGroupsOutput, error) {
		body, err := s.groupYourWork(ctx, httpapi.CurrentActor(ctx), in)
		return &yourWorkGroupsOutput{Body: body}, err
	})
}

// reader is who looks at their work, and the days around them.
type reader struct {
	actor    authz.Actor
	scope    authz.ProjectScope
	joinedAt time.Time
	// zone is where the reader is. today, weekStart and weekEnd are days there, as the start of the day in UTC.
	zone                      *time.Location
	today, weekStart, weekEnd time.Time
}

func findReader(ctx context.Context, q *store.Queries, actor authz.Actor, zone string) (r reader, err error) {
	if err := q.PlanForValues(ctx); err != nil {
		return r, err
	}
	row, err := q.GetReader(ctx, store.GetReaderParams{WorkspaceID: actor.WorkspaceID, UserID: actor.UserID})
	if err != nil {
		return r, err
	}
	r = reader{actor: actor, scope: authz.Scope(actor, authz.ProjectView), joinedAt: row.JoinedAt.UTC(), zone: firstZone(row.OfUser, zone, row.OfWorkspace)}
	r.today = dayIn(time.Now(), r.zone)
	r.weekStart = weekStart(r.today, row.WeekStart)
	r.weekEnd = r.weekStart.AddDate(0, 0, 6)
	return r, nil
}

// weekStart returns the first day of the week that the day is in.
func weekStart(day time.Time, startsOn string) time.Time {
	first := map[string]time.Weekday{"monday": time.Monday, "sunday": time.Sunday, "saturday": time.Saturday}[startsOn]
	return day.AddDate(0, 0, -int(day.Weekday()-first+7)%7)
}

// since returns when the days of a filter began, or nil for all time.
func (r reader) since(within string) *time.Time {
	day := r.today
	switch days, ok := lastDays[within]; {
	case ok:
		day = day.AddDate(0, 0, 1-days)
	case within == withinThisWeek:
		day = r.weekStart
	case within == withinAllTime:
		return nil
	}
	start := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, r.zone)
	return &start
}

func date(day time.Time) pgtype.Date { return pgtype.Date{Time: day, Valid: true} }

// count returns how many work items the list with these filters has. Every number about the work of
// the reader comes from here.
func (r reader) count(ctx context.Context, q *store.Queries, f YourWorkFilters) ([]store.CountYourWorkRow, error) {
	return r.countSince(ctx, q, f, withinAllTime)
}

// countSince also counts those of a later period, for recentOf.
func (r reader) countSince(ctx context.Context, q *store.Queries, f YourWorkFilters, recent string) ([]store.CountYourWorkRow, error) {
	return q.CountYourWork(ctx, store.CountYourWorkParams{
		List: f.List, WorkspaceID: r.actor.WorkspaceID, UserID: r.actor.UserID, Today: date(r.today), WeekEnd: date(r.weekEnd),
		AllProjects: r.scope.All, Projects: filled(r.scope.Projects), Since: r.since(f.Within), Category: f.Category, Completed: f.Completed, Due: f.Due,
		Recent: r.since(recent),
	})
}

func totalOf(rows []store.CountYourWorkRow) (total int) {
	for _, row := range rows {
		total += int(row.Items)
	}
	return total
}

func recentOf(rows []store.CountYourWorkRow) (total int) {
	for _, row := range rows {
		total += int(row.Recent)
	}
	return total
}

func (s *Service) listYourWork(ctx context.Context, actor authz.Actor, in *listYourWorkInput) (body yourWorkListBody, err error) {
	after, err := parsePosition(in.Cursor, yourWorkSort)
	if err != nil {
		return body, err
	}
	err = s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		q := store.New(tx)
		r, err := findReader(ctx, q, actor, in.Timezone)
		if err != nil {
			return err
		}
		rows, err := q.ListYourWork(ctx, store.ListYourWorkParams{
			List: in.List, WorkspaceID: actor.WorkspaceID, UserID: actor.UserID, Today: date(r.today), WeekEnd: date(r.weekEnd),
			AllProjects: r.scope.All, Projects: filled(r.scope.Projects), Since: r.since(in.Within), Category: in.Category, Completed: in.Completed, Due: in.Due,
			HasCursor: in.Cursor != "", AfterNumber: after.Number, AfterID: after.ID, MaxRows: int32(in.Limit + 1),
		})
		if err != nil {
			return err
		}
		if len(rows) > in.Limit {
			rows = rows[:in.Limit]
			last := rows[in.Limit-1]
			if body.NextCursor, err = (position{Sort: yourWorkSort, Number: last.NumberKey, ID: last.ID}).cursor(); err != nil {
				return err
			}
		}
		body.Items = make([]yourWorkItemBody, len(rows))
		for n, row := range rows {
			body.Items[n] = toYourWorkItem(actor, row)
		}
		return nil
	})
	return body, err
}

func toYourWorkItem(actor authz.Actor, row store.ListYourWorkRow) yourWorkItemBody {
	return yourWorkItemBody{
		ListedWorkItemBody: toWorkItem(actor, store.FindProjectRow{ID: row.ProjectID, Identifier: row.Identifier}, store.ListWorkItemsRow{
			ID: row.ID, Number: row.Number, Title: row.Title, StatusID: row.StatusID, Priority: row.Priority, AssigneeID: row.AssigneeID, AssigneeText: row.AssigneeText,
			DueDate: row.DueDate, Estimate: row.Estimate, ParentID: row.ParentID, CycleID: row.CycleID, CreatedBy: row.CreatedBy, Version: row.Version,
			CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt, AssigneeName: row.AssigneeName, CreatorName: row.CreatorName, LabelIds: row.LabelIds,
			CommentCount: row.CommentCount, SubTaskCount: row.SubTaskCount, DoneSubTaskCount: row.DoneSubTaskCount,
		}),
		Project: itemProjectBody{ID: row.ProjectID, Identifier: row.Identifier, Name: row.ProjectName},
		Status:  namedStatusBody{ID: row.StatusID, Name: row.StatusName, Category: row.Category, Color: row.Color},
		Due:     row.Due,
	}
}

func (s *Service) groupYourWork(ctx context.Context, actor authz.Actor, in *groupYourWorkInput) (body yourWorkGroupsBody, err error) {
	err = s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		q := store.New(tx)
		r, err := findReader(ctx, q, actor, in.Timezone)
		if err != nil {
			return err
		}
		rows, err := r.count(ctx, q, in.YourWorkFilters)
		body.Groups = []yourWorkGroupBody{}
		for _, row := range rows {
			// A group has a row for each category, one after the other.
			if last := len(body.Groups) - 1; last >= 0 && body.Groups[last].Due == row.Due {
				body.Groups[last].Count += int(row.Items)
				continue
			}
			body.Groups = append(body.Groups, yourWorkGroupBody{Due: row.Due, Count: int(row.Items)})
		}
		body.Total = totalOf(rows)
		return err
	})
	return body, err
}
