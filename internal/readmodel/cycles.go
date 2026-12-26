package readmodel

import (
	"context"
	"math"
	"net/http"
	"slices"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/event"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/readmodel/store"
)

const (
	// maxFaces is how many people a list of cycles names for each of them.
	maxFaces = 3
	// maxCyclePeople is how many people the progress of one cycle lists.
	maxCyclePeople = 100
	cycleSort      = "cycles"
)

type listCyclesInput struct {
	Slug    string `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Project string `path:"project" maxLength:"200" doc:"The ID of the project, or any identifier that it has or had."`
	State   string `query:"state" enum:"active,upcoming,completed"`
	Search  string `query:"search" maxLength:"80" pattern:"^[^\\p{Cc}]*$" patternDescription:"text on one line" doc:"Part of a name."`
	Cursor  string `query:"cursor" maxLength:"2000" doc:"next_cursor of the previous page."`
	Limit   int    `query:"limit" minimum:"1" maximum:"100" default:"50"`
}

type cyclePath struct {
	Slug    string    `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Project string    `path:"project" maxLength:"200" doc:"The ID of the project, or any identifier that it has or had."`
	Cycle   uuid.UUID `path:"cycle"`
}

// listedCycleBody has the same fields as the answers of the module planning, and says how far the
// work items are.
type listedCycleBody struct {
	ID            uuid.UUID    `json:"id"`
	Name          string       `json:"name"`
	Description   string       `json:"description" doc:"Can be empty."`
	StartsOn      httpapi.Date `json:"starts_on" doc:"The first day, in the timezone of the workspace."`
	EndsOn        httpapi.Date `json:"ends_on" doc:"The last day, which belongs to the cycle."`
	State         string       `json:"state" enum:"upcoming,active,completed" doc:"Upcoming until the first day. From then on active, also after the last day, until someone completes the cycle."`
	Lead          *personBody  `json:"lead,omitempty" doc:"Missing when nobody leads the cycle."`
	CompletedAt   *time.Time   `json:"completed_at,omitempty" doc:"From then on, all numbers and people here stay as they were."`
	CompletedBy   *personBody  `json:"completed_by,omitempty" doc:"Missing until someone completes the cycle, and when their account is gone."`
	Version       int32        `json:"version" doc:"Send it along when you change the cycle."`
	CreatedAt     time.Time    `json:"created_at"`
	Total         int          `json:"total" doc:"How many work items the cycle has, without archived ones. Each of them counts in exactly one of the three parts, and unless there are none, the percentages add up to 100."`
	Completed     shareBody    `json:"completed" doc:"Those with a status of the category done."`
	InProgress    shareBody    `json:"in_progress"`
	NotStarted    shareBody    `json:"not_started"`
	Assignees     []personBody `json:"assignees" nullable:"false" doc:"The people with the most work items in the cycle, at most 3."`
	AssigneeCount int          `json:"assignee_count" doc:"How many people have work items in the cycle."`
}

type cycleListBody struct {
	Items  []listedCycleBody `json:"items" nullable:"false"`
	Counts struct {
		Active    int32 `json:"active"`
		Upcoming  int32 `json:"upcoming"`
		Completed int32 `json:"completed"`
	} `json:"counts" doc:"How many cycles the project has, whatever the search."`
	Today      httpapi.Date `json:"today" doc:"The day that it is in the timezone of the workspace."`
	NextCursor string       `json:"next_cursor,omitempty" doc:"Missing on the last page."`
}

type cycleListOutput struct {
	Body cycleListBody
}

type cycleShareBody struct {
	Person    *personBody `json:"person,omitempty" doc:"Missing for the work items of nobody."`
	Total     int         `json:"total"`
	Completed int         `json:"completed"`
}

type burndownDayBody struct {
	Day       httpapi.Date `json:"day"`
	Ideal     float64      `json:"ideal" doc:"What would remain at the end of the day if every day did the same amount of work: everything on the first day, nothing on the last one."`
	Remaining *int         `json:"remaining,omitempty" doc:"What remained at the end of the day, and for today what remains now. Missing for days that are still to come."`
}

type burndownBody struct {
	Unit  string            `json:"unit" enum:"items,points" doc:"points when every work item of the cycle has an estimate, otherwise items. It holds for all days."`
	Scope int               `json:"scope" doc:"Everything that is in the cycle now, in this unit."`
	Days  []burndownDayBody `json:"days" nullable:"false" doc:"Every day of the cycle."`
}

type cycleRefBody struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

type carriedOverBody struct {
	From  cycleRefBody `json:"from" doc:"The earlier cycle."`
	Count int          `json:"count"`
}

type unfinishedBody struct {
	Count   int           `json:"count" doc:"How many work items were not completed."`
	MovedTo *cycleRefBody `json:"moved_to,omitempty" doc:"The cycle that took them, with its name from then. Missing when they left the cycle without going to another one."`
}

type scopeChangesBody struct {
	Added       int               `json:"added" doc:"How many of the work items came into the cycle after its first day. Those that were carried over are not among them."`
	CarriedOver []carriedOverBody `json:"carried_over" nullable:"false" doc:"How many came directly from earlier cycles of the project that had started already."`
	Leftovers   *unfinishedBody   `json:"leftovers,omitempty" doc:"What became of the rest. Only for a completed cycle."`
}

type cycleProgressBody struct {
	Cycle        listedCycleBody  `json:"cycle"`
	Today        httpapi.Date     `json:"today" doc:"The day that it is in the timezone of the workspace."`
	Assignees    []cycleShareBody `json:"assignees" nullable:"false" doc:"Those with the most work items first, and what is nobody's last. At most 100 people."`
	Burndown     burndownBody     `json:"burndown"`
	ScopeChanges scopeChangesBody `json:"scope_changes"`
}

type cycleProgressOutput struct {
	Body cycleProgressBody
}

func (s *Service) registerCycles(members huma.API) {
	tags := []string{"Cycles"}
	huma.Register(members, huma.Operation{
		OperationID: "list-cycles", Method: http.MethodGet, Path: "/projects/{project}/cycles", Tags: tags,
		Summary: "List the cycles of a project", Description: "The active one first, then the next ones, then the completed ones, the last one first.",
		Errors: []int{http.StatusBadRequest, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *listCyclesInput) (*cycleListOutput, error) {
		body, err := s.listCycles(ctx, httpapi.CurrentActor(ctx), in)
		return &cycleListOutput{Body: body}, err
	})

	huma.Register(members, huma.Operation{
		OperationID: "get-cycle-progress", Method: http.MethodGet, Path: "/projects/{project}/cycles/{cycle}/progress", Tags: tags,
		Summary:     "Get the progress of a cycle",
		Description: "How far its work items are, for everyone and day by day, and how the cycle has grown. All numbers are from one moment, which for a completed cycle is the one when it was completed.",
		Errors:      []int{http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *cyclePath) (*cycleProgressOutput, error) {
		body, err := s.cycleProgress(ctx, httpapi.CurrentActor(ctx), in)
		return &cycleProgressOutput{Body: body}, err
	})
}

func toCycle(row store.ListCyclesRow, result cycleResult) listedCycleBody {
	body := listedCycleBody{
		ID: row.ID, Name: row.Name, Description: row.Description, StartsOn: httpapi.Date{Time: row.StartsOn.Time}, EndsOn: httpapi.Date{Time: row.EndsOn.Time},
		State: row.State, Version: row.Version, CreatedAt: row.CreatedAt.UTC(), Assignees: []personBody{},
	}
	if result.Lead != nil {
		body.Lead = &personBody{UserID: result.Lead.ID, Name: result.Lead.Name}
	}
	if row.CompletedAt != nil {
		at := row.CompletedAt.UTC()
		body.CompletedAt = &at
	}
	if row.CompletedBy != nil {
		body.CompletedBy = &personBody{UserID: *row.CompletedBy, Name: row.CompleterName}
	}
	parts := make([]int, 3)
	for _, share := range result.People {
		body.Total += share.Total
		parts[0] += share.Completed
		parts[1] += share.InProgress
		parts[2] += share.Total - share.Completed - share.InProgress
		if share.ID == nil {
			continue
		}
		body.AssigneeCount++
		if len(body.Assignees) < maxFaces {
			body.Assignees = append(body.Assignees, personBody{UserID: *share.ID, Name: share.Name})
		}
	}
	percent := percentages(parts)
	for n, part := range []*shareBody{&body.Completed, &body.InProgress, &body.NotStarted} {
		*part = shareBody{Count: parts[n], Percent: percent[n]}
	}
	return body
}

func (s *Service) listCycles(ctx context.Context, actor authz.Actor, in *listCyclesInput) (body cycleListBody, err error) {
	after, err := parsePosition(in.Cursor, cycleSort)
	if err != nil {
		return body, err
	}
	err = s.db.InSnapshot(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		q := store.New(tx)
		p, err := findProject(ctx, q, actor, in.Project)
		if err != nil {
			return err
		}
		calendar, err := q.GetCalendar(ctx, actor.WorkspaceID)
		if err != nil {
			return err
		}
		body.Today = httpapi.Date{Time: calendar.Today.Time}
		rows, err := q.ListCycles(ctx, store.ListCyclesParams{
			WorkspaceID: actor.WorkspaceID, ProjectID: p.ID, Today: calendar.Today, State: in.State, Search: in.Search,
			HasCursor: in.Cursor != "", AfterPlace: after.Number, AfterID: after.ID, MaxRows: int32(in.Limit + 1),
		})
		if err != nil {
			return err
		}
		if len(rows) > in.Limit {
			rows = rows[:in.Limit]
			last := rows[in.Limit-1]
			if body.NextCursor, err = (position{Sort: cycleSort, Number: last.Place, ID: last.ID}).cursor(); err != nil {
				return err
			}
		}
		live := []uuid.UUID{}
		for _, row := range rows {
			if row.CompletedAt == nil {
				live = append(live, row.ID)
			}
		}
		found, err := q.CountCycleItems(ctx, store.CountCycleItemsParams{WorkspaceID: actor.WorkspaceID, ProjectID: p.ID, Cycles: live})
		if err != nil {
			return err
		}
		people := map[uuid.UUID][]cycleShare{}
		for _, row := range found {
			people[row.CycleID] = append(people[row.CycleID], toShare(row))
		}
		body.Items = make([]listedCycleBody, len(rows))
		for n, row := range rows {
			result := cycleResult{People: people[row.ID]}
			if row.LeadID != nil {
				result.Lead = &namedID{ID: *row.LeadID, Name: row.LeadName}
			}
			if row.CompletedAt != nil {
				if result, err = storedResult(row.ID, row.Result); err != nil {
					return err
				}
			}
			body.Items[n] = toCycle(row, result)
		}
		all, err := q.CountCycles(ctx, store.CountCyclesParams{WorkspaceID: actor.WorkspaceID, ProjectID: p.ID, Today: calendar.Today})
		body.Counts.Active, body.Counts.Upcoming, body.Counts.Completed = all.Active, all.Upcoming, all.Completed
		return err
	})
	return body, err
}

func (s *Service) cycleProgress(ctx context.Context, actor authz.Actor, in *cyclePath) (body cycleProgressBody, err error) {
	err = s.db.InSnapshot(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		q := store.New(tx)
		p, err := findProject(ctx, q, actor, in.Project)
		if err != nil {
			return err
		}
		calendar, row, err := oneCycle(ctx, q, actor.WorkspaceID, p.ID, in.Cycle)
		if err != nil {
			return err
		}
		var result cycleResult
		if row.CompletedAt != nil {
			result, err = storedResult(row.ID, row.Result)
		} else {
			result, err = liveResult(ctx, q, actor.WorkspaceID, p.ID, calendar, row)
		}
		if err != nil {
			return err
		}
		body = toProgress(row, result)
		body.Today = httpapi.Date{Time: calendar.Today.Time}
		return nil
	})
	return body, err
}

func toProgress(row store.ListCyclesRow, result cycleResult) cycleProgressBody {
	body := cycleProgressBody{Cycle: toCycle(row, result), Assignees: make([]cycleShareBody, 0, len(result.People))}
	for _, person := range result.People {
		share := cycleShareBody{Total: person.Total, Completed: person.Completed}
		if person.ID != nil {
			if len(body.Assignees) == maxCyclePeople {
				continue
			}
			share.Person = &personBody{UserID: *person.ID, Name: person.Name}
		}
		body.Assignees = append(body.Assignees, share)
	}
	body.Burndown = burndownBody{Unit: result.Burndown.Unit, Scope: result.Burndown.Scope, Days: make([]burndownDayBody, len(result.Burndown.Days))}
	for n, day := range result.Burndown.Days {
		body.Burndown.Days[n] = burndownDayBody(day)
	}
	body.ScopeChanges = scopeChangesBody{Added: result.Scope.Added, CarriedOver: make([]carriedOverBody, len(result.Scope.Carried))}
	for n, from := range result.Scope.Carried {
		body.ScopeChanges.CarriedOver[n] = carriedOverBody{From: cycleRefBody(from.namedID), Count: from.Count}
	}
	if row.CompletedAt != nil {
		body.ScopeChanges.Leftovers = &unfinishedBody{Count: result.Left, MovedTo: (*cycleRefBody)(result.LeftTo)}
	}
	return body
}

// scopeChanges are the work items of a cycle that were not planned in it from the beginning.
type scopeChanges struct {
	added   []uuid.UUID               // after the first day
	carried map[uuid.UUID][]uuid.UUID // from earlier cycles
	sources []namedID                 // these cycles, the first one first
}

func readScopeChanges(ctx context.Context, q *store.Queries, workspaceID, cycleID uuid.UUID, timezone string) (scopeChanges, error) {
	changes := scopeChanges{added: []uuid.UUID{}, carried: map[uuid.UUID][]uuid.UUID{}}
	rows, err := q.ListCycleEntries(ctx, store.ListCycleEntriesParams{WorkspaceID: workspaceID, CycleID: cycleID, Timezone: timezone})
	for _, row := range rows {
		if row.FromID == nil {
			changes.added = append(changes.added, row.WorkItemID)
			continue
		}
		from := *row.FromID
		if changes.carried[from] == nil {
			changes.sources = append(changes.sources, namedID{ID: from, Name: row.FromName})
		}
		changes.carried[from] = append(changes.carried[from], row.WorkItemID)
	}
	return changes, err
}

func readBurndown(ctx context.Context, q *store.Queries, workspaceID, projectID uuid.UUID, calendar store.GetCalendarRow, cycle store.ListCyclesRow, people []cycleShare) (resultBurndown, error) {
	var items, left, points, pointsLeft, withoutEstimate int
	for _, share := range people {
		items += share.Total
		left += share.Total - share.Completed
		points += share.Points
		pointsLeft += share.PointsLeft
		withoutEstimate += share.WithoutEstimate
	}
	body := resultBurndown{Unit: "items", Scope: items}
	inPoints := items > 0 && withoutEstimate == 0
	if inPoints {
		body.Unit, body.Scope, left = "points", points, pointsLeft
	}
	first, last, today := cycle.StartsOn.Time, cycle.EndsOn.Time, calendar.Today.Time
	ideal := idealLine(body.Scope, int(last.Sub(first).Hours()/24)+1)
	body.Days = make([]resultDay, len(ideal))
	for n := range body.Days {
		body.Days[n] = resultDay{Day: httpapi.Date{Time: first.AddDate(0, 0, n)}, Ideal: ideal[n]}
	}
	if first.After(today) {
		return body, nil
	}
	if last.After(today) {
		last = today
	}
	ends, err := q.ListDayEnds(ctx, store.ListDayEndsParams{Timezone: calendar.Timezone, FirstDay: cycle.StartsOn, LastDay: pgtype.Date{Time: last, Valid: true}})
	if err != nil {
		return body, err
	}
	history, err := q.ListCycleHistory(ctx, store.ListCycleHistoryParams{WorkspaceID: workspaceID, CycleID: cycle.ID})
	if err != nil {
		return body, err
	}
	statuses, err := q.ListStatusCategories(ctx, store.ListStatusCategoriesParams{WorkspaceID: workspaceID, ProjectID: projectID})
	if err != nil {
		return body, err
	}
	categories := make(map[uuid.UUID]string, len(statuses))
	for _, status := range statuses {
		categories[status.ID] = status.Category
	}
	for n, remaining := range replay(history, categories, ends, inPoints) {
		if body.Days[n].Day.Equal(today) {
			remaining = left // the same as in the other numbers
		}
		body.Days[n].Remaining = &remaining
	}
	return body, nil
}

// idealLine goes from the scope on the first day to nothing on the last one.
func idealLine(scope, days int) []float64 {
	line := make([]float64, days)
	for n := range days - 1 {
		line[n] = math.Round(10*float64(scope)*float64(days-1-n)/float64(days-1)) / 10
	}
	return line
}

// progressOfItem is what a work item is while the history goes on.
type progressOfItem struct {
	in, archived bool
	status       uuid.UUID
	category     string
	estimate     int32
}

// noEstimate stands for none in ListCycleHistory.
const noEstimate = -1

// replay goes through the history of everything that was ever in a cycle, and returns what
// remained to do at each of the moments: work items, or their points. The history is in the order
// of the IDs of its events. categories are those that the statuses have now.
func replay(history []store.ListCycleHistoryRow, categories map[uuid.UUID]string, moments []time.Time, inPoints bool) []int {
	history = slices.Clone(history)
	// Each event has the time at which its transaction began. When transactions overlapped, only
	// the IDs, in whose order the history is, know what came first. So the time never goes back.
	for n := 1; n < len(history); n++ {
		if history[n].CreatedAt.Before(history[n-1].CreatedAt) {
			history[n].CreatedAt = history[n-1].CreatedAt
		}
	}

	// Events from before categories were stored in them get the one that the status had then,
	// which is found by going back from now.
	then := make(map[uuid.UUID]string, len(categories))
	for id, category := range categories {
		then[id] = category
	}
	// Whoever estimates a work item later did not add work, so its first estimate counts from the
	// beginning.
	guess := map[uuid.UUID]int32{}
	for n, row := range slices.Backward(history) {
		switch {
		case row.Type == string(event.ProjectStatusUpdated), row.Type == string(event.ProjectStatusDeleted):
			then[row.SubjectID] = row.OldCategory
		case row.StatusID != uuid.Nil && row.StatusCategory == "":
			history[n].StatusCategory = then[row.StatusID]
		}
		if row.SetsEstimate && row.Estimate != noEstimate {
			guess[row.SubjectID] = row.Estimate
		}
	}

	items := map[uuid.UUID]*progressOfItem{}
	remaining := make([]int, len(moments))
	next := 0
	for n, moment := range moments {
		for ; next < len(history) && history[next].CreatedAt.Before(moment); next++ {
			row := history[next]
			if row.Type == string(event.ProjectStatusDeleted) {
				continue // its work items got another one before
			}
			if row.Type == string(event.ProjectStatusUpdated) {
				for _, item := range items {
					if item.status == row.SubjectID {
						item.category = row.NewCategory
					}
				}
				continue
			}
			item := items[row.SubjectID]
			if item == nil {
				item = &progressOfItem{estimate: noEstimate}
				items[row.SubjectID] = item
			}
			item.apply(row)
		}
		for id, item := range items {
			if !item.in || item.archived || item.category == "done" {
				continue
			}
			switch {
			case !inPoints:
				remaining[n]++
			case item.estimate == noEstimate:
				remaining[n] += int(guess[id])
			default:
				remaining[n] += int(item.estimate)
			}
		}
	}
	return remaining
}

func (i *progressOfItem) apply(row store.ListCycleHistoryRow) {
	switch row.Type {
	case string(event.WorkItemArchived):
		i.archived = true
	case string(event.WorkItemRestored):
		i.archived = false
	}
	if row.SetsCycle {
		i.in = row.InCycle
	}
	if row.StatusID != uuid.Nil {
		i.status, i.category = row.StatusID, row.StatusCategory
	}
	if row.SetsEstimate {
		i.estimate = row.Estimate
	}
}
