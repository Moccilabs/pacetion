package readmodel

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/readmodel/store"
)

// latestSort is the order of the latest activity.
const latestSort = "latest"

// HomePeriod is the period that the numbers of the home page are about.
type HomePeriod struct {
	Within string `query:"within" enum:"last_7_days,last_30_days,last_90_days,all_time" default:"last_7_days" doc:"The days that the numbers are about. They end today, where the reader is."`
}

type getHomeInput struct {
	YourWorkPlace
	HomePeriod
}

type createdNumberBody struct {
	Count    int `json:"count" doc:"What list-your-work finds with list=created and the same within."`
	ThisWeek int `json:"this_week" doc:"The same with within=this_week."`
}

type assignedNumberBody struct {
	Count    int `json:"count" doc:"What list-your-work finds with list=assigned and the same within."`
	DueToday int `json:"due_today" doc:"The same with due=today."`
}

type subscribedNumberBody struct {
	Count int `json:"count" doc:"What list-your-work finds with list=subscribed and the same within."`
	Today int `json:"today" doc:"The same with within=today."`
}

type workloadPartBody struct {
	Category string        `json:"category" enum:"open,in_progress,done"`
	Count    int           `json:"count" doc:"What list-your-work finds with list=assigned and this category."`
	NextDue  *httpapi.Date `json:"next_due,omitempty" doc:"The earliest due date, which may have passed. Missing for completed ones, and when none has one."`
	Creators []personBody  `json:"creators" nullable:"false" doc:"The two people who created most of them."`
}

type workloadBody struct {
	Open  int                `json:"open" doc:"How many work items the user has that are not completed."`
	Parts []workloadPartBody `json:"parts" nullable:"false" doc:"One for each category, in the order of the work, also without work items."`
}

type yourCycleBody struct {
	ID        uuid.UUID       `json:"id"`
	Name      string          `json:"name"`
	EndsOn    httpapi.Date    `json:"ends_on"`
	Project   itemProjectBody `json:"project"`
	Total     int             `json:"total" doc:"How many work items the cycle has, of everyone."`
	Completed shareBody       `json:"completed"`
}

type homeBody struct {
	JoinedAt   time.Time            `json:"joined_at" doc:"When the user came into the workspace."`
	Empty      bool                 `json:"empty" doc:"Whether the user never had anything to do with a work item that they see."`
	Created    createdNumberBody    `json:"created"`
	Assigned   assignedNumberBody   `json:"assigned"`
	Subscribed subscribedNumberBody `json:"subscribed"`
	Workload   workloadBody         `json:"workload"`
	Cycles     []yourCycleBody      `json:"cycles" nullable:"false" doc:"The active cycles in which the user has work items, those that end first at the top. At most 20."`
}

type homeOutput struct {
	Body homeBody
}

type teamPerformanceInput struct {
	YourWorkPlace
	HomePeriod
	Project string `query:"project" maxLength:"200" doc:"The ID of the project, or any identifier that it has or had. Without it, it is the one in which the user has the most work items."`
}

type personPerformanceBody struct {
	Person    personBody `json:"person"`
	Assigned  int        `json:"assigned" doc:"How many work items the person got in these days and still has."`
	Completed shareBody  `json:"completed" doc:"How many of them have a status that means done."`
}

type teamPerformanceBody struct {
	Project *itemProjectBody        `json:"project,omitempty" doc:"Missing when the user sees no project."`
	People  []personPerformanceBody `json:"people" nullable:"false" doc:"Those with the most work items first. At most 100."`
	Total   int                     `json:"total" doc:"How many people there are."`
}

type teamPerformanceOutput struct {
	Body teamPerformanceBody
}

type latestActivityInput struct {
	Slug   string `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Show   string `query:"show" enum:"all,mentions,comments" default:"all" doc:"mentions are the comments that mention the signed-in user."`
	Cursor string `query:"cursor" maxLength:"2000" doc:"next_cursor of the previous page."`
	Limit  int    `query:"limit" minimum:"1" maximum:"100" default:"50"`
}

type latestActivityBody struct {
	ID          uuid.UUID          `json:"id"`
	Type        string             `json:"type" example:"work_item.updated" doc:"comment, or the type of an event. Clients leave out types they do not know."`
	At          time.Time          `json:"at"`
	Actor       *personBody        `json:"actor,omitempty" doc:"Missing when the account is gone, or when the system did it."`
	Integration string             `json:"integration,omitempty" enum:"github" doc:"The service that did it, when no person did."`
	WorkItem    namedWorkItemBody  `json:"work_item"`
	Project     itemProjectBody    `json:"project"`
	Excerpt     string             `json:"excerpt,omitempty" doc:"The beginning of the comment. Only for the type comment."`
	Changes     []fieldChangeBody  `json:"changes,omitempty" nullable:"false" doc:"Only for work_item.updated."`
	Completed   bool               `json:"completed,omitempty" doc:"Whether the change gave the work item a status that means done."`
	Other       *namedWorkItemBody `json:"other,omitempty" doc:"The sub-task or the linked work item that it is about."`
	FileName    string             `json:"file_name,omitempty" doc:"Only for attachment.added and attachment.removed: what the file is or was called."`
}

type latestActivityListBody struct {
	Items      []latestActivityBody `json:"items" nullable:"false"`
	NextCursor string               `json:"next_cursor,omitempty" doc:"Missing on the last page."`
}

type latestActivityOutput struct {
	Body latestActivityListBody
}

func (s *Service) registerHome(members huma.API) {
	tags := []string{"Home"}
	huma.Register(members, huma.Operation{
		OperationID: "get-home", Method: http.MethodGet, Path: "/home", Tags: tags,
		Summary: "Get the numbers of the home page", Description: "All of them are from one moment, and only about projects that the user sees.",
		Errors: []int{http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *getHomeInput) (*homeOutput, error) {
		body, err := s.home(ctx, httpapi.CurrentActor(ctx), in)
		return &homeOutput{Body: body}, err
	})

	huma.Register(members, huma.Operation{
		OperationID: "get-team-performance", Method: http.MethodGet, Path: "/home/team", Tags: tags,
		Summary: "Compare what the people in a project completed", Description: "Of the work items that they got in a period.",
		Errors: []int{http.StatusNotFound, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *teamPerformanceInput) (*teamPerformanceOutput, error) {
		body, err := s.teamPerformance(ctx, httpapi.CurrentActor(ctx), in)
		return &teamPerformanceOutput{Body: body}, err
	})

	huma.Register(members, huma.Operation{
		OperationID: "list-latest-activity", Method: http.MethodGet, Path: "/home/activity", Tags: tags,
		Summary:     "List the latest activity in all projects",
		Description: "Comments on work items and changes of them, the latest first. What an import created is not in it.",
		Errors:      []int{http.StatusBadRequest, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *latestActivityInput) (*latestActivityOutput, error) {
		body, err := s.latestActivity(ctx, httpapi.CurrentActor(ctx), in)
		return &latestActivityOutput{Body: body}, err
	})
}

func (s *Service) home(ctx context.Context, actor authz.Actor, in *getHomeInput) (body homeBody, err error) {
	err = s.db.InSnapshot(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		q := store.New(tx)
		r, err := findReader(ctx, q, actor, in.Timezone)
		if err != nil {
			return err
		}
		body.JoinedAt = r.joinedAt
		// Each list is looked through once. No week or day begins before the period.
		created, err := r.countSince(ctx, q, YourWorkFilters{List: listCreated, Within: in.Within, Completed: true}, withinThisWeek)
		if err != nil {
			return err
		}
		body.Created = createdNumberBody{Count: totalOf(created), ThisWeek: recentOf(created)}
		assigned, err := r.countSince(ctx, q, YourWorkFilters{List: listAssigned, Within: withinAllTime, Completed: true}, in.Within)
		if err != nil {
			return err
		}
		body.Assigned.Count = recentOf(assigned)
		for _, row := range assigned {
			if row.Due == dueToday {
				body.Assigned.DueToday += int(row.Recent)
			}
		}
		subscribed, err := r.countSince(ctx, q, YourWorkFilters{List: listSubscribed, Within: in.Within, Completed: true}, withinToday)
		if err != nil {
			return err
		}
		body.Subscribed = subscribedNumberBody{Count: totalOf(subscribed), Today: recentOf(subscribed)}
		if body.Workload, err = r.workload(ctx, q, assigned); err != nil {
			return err
		}
		if body.Empty, err = r.neverHadWork(ctx, q, body); err != nil {
			return err
		}
		body.Cycles, err = r.cycles(ctx, q)
		return err
	})
	return body, err
}

// workload sorts what somebody has, whenever they got it.
func (r reader) workload(ctx context.Context, q *store.Queries, rows []store.CountYourWorkRow) (body workloadBody, err error) {
	people, err := q.ListWorkloadPeople(ctx, store.ListWorkloadPeopleParams{
		WorkspaceID: r.actor.WorkspaceID, UserID: r.actor.UserID, AllProjects: r.scope.All, Projects: filled(r.scope.Projects),
	})
	if err != nil {
		return body, err
	}
	for _, category := range []string{"open", "in_progress", "done"} {
		part := workloadPartBody{Category: category, Creators: []personBody{}}
		for _, row := range rows {
			if row.Category != category {
				continue
			}
			part.Count += int(row.Items)
			if category != "done" && row.NearestDue.Valid && (part.NextDue == nil || row.NearestDue.Time.Before(part.NextDue.Time)) {
				part.NextDue = &httpapi.Date{Time: row.NearestDue.Time}
			}
		}
		for _, person := range people {
			if person.Category == category {
				part.Creators = append(part.Creators, personBody{UserID: person.UserID, Name: person.Name})
			}
		}
		if category != "done" {
			body.Open += part.Count
		}
		body.Parts = append(body.Parts, part)
	}
	return body, nil
}

// neverHadWork looks beyond the days that the numbers are about only when these say nothing.
func (r reader) neverHadWork(ctx context.Context, q *store.Queries, body homeBody) (bool, error) {
	if body.Created.Count+body.Assigned.Count+body.Subscribed.Count > 0 {
		return false, nil
	}
	for _, list := range []string{listAssigned, listCreated, listSubscribed} {
		rows, err := r.count(ctx, q, YourWorkFilters{List: list, Within: withinAllTime, Completed: true})
		if err != nil || len(rows) > 0 {
			return false, err
		}
	}
	return true, nil
}

func (r reader) cycles(ctx context.Context, q *store.Queries) ([]yourCycleBody, error) {
	// The days of a cycle are those of the workspace, wherever the reader is.
	calendar, err := q.GetCalendar(ctx, r.actor.WorkspaceID)
	if err != nil {
		return nil, err
	}
	rows, err := q.ListYourCycles(ctx, store.ListYourCyclesParams{
		WorkspaceID: r.actor.WorkspaceID, UserID: r.actor.UserID, Today: calendar.Today, AllProjects: r.scope.All, Projects: filled(r.scope.Projects),
	})
	cycles := make([]yourCycleBody, len(rows))
	for n, row := range rows {
		cycles[n] = yourCycleBody{
			ID: row.ID, Name: row.Name, EndsOn: httpapi.Date{Time: row.EndsOn.Time}, Project: itemProjectBody{ID: row.ProjectID, Identifier: row.Identifier, Name: row.ProjectName},
			Total: int(row.Total), Completed: completedShare(row.Completed, row.Total),
		}
	}
	return cycles, err
}

// completedShare is rounded down, so that 100 means all.
func completedShare(completed, total int32) shareBody {
	return shareBody{Count: int(completed), Percent: percentages([]int{int(completed), int(total - completed)})[0]}
}

func (s *Service) teamPerformance(ctx context.Context, actor authz.Actor, in *teamPerformanceInput) (body teamPerformanceBody, err error) {
	body.People = []personPerformanceBody{}
	err = s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		q := store.New(tx)
		r, err := findReader(ctx, q, actor, in.Timezone)
		if err != nil {
			return err
		}
		if in.Project != "" {
			p, err := findProject(ctx, q, actor, in.Project)
			if err != nil {
				return err
			}
			body.Project = &itemProjectBody{ID: p.ID, Identifier: p.Identifier, Name: p.Name}
		} else {
			p, err := q.FindMainProject(ctx, store.FindMainProjectParams{
				WorkspaceID: actor.WorkspaceID, UserID: actor.UserID, AllProjects: r.scope.All, Projects: filled(r.scope.Projects),
			})
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			if err != nil {
				return err
			}
			body.Project = &itemProjectBody{ID: p.ID, Identifier: p.Identifier, Name: p.Name}
		}
		rows, err := q.CountTeamWork(ctx, store.CountTeamWorkParams{WorkspaceID: actor.WorkspaceID, ProjectID: body.Project.ID, Since: r.since(in.Within), MaxRows: maxTeam})
		for _, row := range rows {
			body.Total = int(row.People)
			body.People = append(body.People, personPerformanceBody{
				Person: personBody{UserID: row.UserID, Name: row.Name}, Assigned: int(row.Assigned), Completed: completedShare(row.Completed, row.Assigned),
			})
		}
		return err
	})
	return body, err
}

func (s *Service) latestActivity(ctx context.Context, actor authz.Actor, in *latestActivityInput) (body latestActivityListBody, err error) {
	sort := latestSort + in.Show
	before, err := parsePosition(in.Cursor, sort)
	if err != nil {
		return body, err
	}
	scope := authz.Scope(actor, authz.ProjectView)
	params := store.ListLatestActivityParams{
		WorkspaceID: actor.WorkspaceID, AllProjects: scope.All, Projects: filled(scope.Projects), History: in.Show == "all", Types: history,
		HasCursor: in.Cursor != "", BeforeTime: time.UnixMicro(before.Number), BeforeID: before.ID, MaxRows: int32(in.Limit + 1),
	}
	if in.Show == "mentions" {
		params.Mentioned = &actor.UserID
	}
	err = s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		q := store.New(tx)
		if err := q.PlanForValues(ctx); err != nil {
			return err
		}
		rows, err := q.ListLatestActivity(ctx, params)
		if err != nil {
			return err
		}
		if len(rows) > in.Limit {
			rows = rows[:in.Limit]
			last := rows[in.Limit-1]
			if body.NextCursor, err = (position{Sort: sort, Number: last.CreatedAt.UnixMicro(), ID: last.ID}).cursor(); err != nil {
				return err
			}
		}
		body.Items, err = toLatestActivity(ctx, q, actor, rows)
		return err
	})
	return body, err
}

// toLatestActivity says the same about each entry as the page of its work item.
func toLatestActivity(ctx context.Context, q *store.Queries, actor authz.Actor, rows []store.ListLatestActivityRow) ([]latestActivityBody, error) {
	entries := make([]store.ListActivityRow, len(rows))
	for n, row := range rows {
		entries[n] = store.ListActivityRow{ID: row.ID, Type: row.Type, CreatedAt: row.CreatedAt, ActorID: row.ActorID, ActorName: row.ActorName, Changes: row.Changes, Body: row.Body}
	}
	explained, mentions, err := explain(ctx, q, actor, entries)
	if err != nil {
		return nil, err
	}
	bodies := make([]latestActivityBody, len(rows))
	for n, row := range rows {
		entry := explained[n]
		bodies[n] = latestActivityBody{
			ID: entry.ID, Type: entry.Type, At: entry.At, Actor: entry.Actor, Integration: row.Integration, Changes: entry.Changes, Other: entry.WorkItem, FileName: entry.FileName,
			WorkItem:  namedWorkItemBody{ID: row.WorkItemID, Code: code(row.Identifier, row.Number), Title: row.Title},
			Project:   itemProjectBody{ID: row.ProjectID, Identifier: row.Identifier, Name: row.ProjectName},
			Completed: row.Completed,
		}
		if row.Type == "comment" {
			names := map[string]string{}
			for _, person := range mentions[row.ID] {
				names[person.UserID.String()] = person.Name
			}
			bodies[n].Excerpt = excerpt(row.Body, names)
		}
	}
	return bodies, nil
}
