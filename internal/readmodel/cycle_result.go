package readmodel

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/readmodel/store"
)

// resultFormat is the version of cycleResult in cycles.result. Results are never written again, so
// whoever changes what the fields mean also has to go on reading the versions before.
const resultFormat = 1

// cycleResult is what there is to say about the work in a cycle. For a cycle that goes on it is made
// from the work items each time. Completing the cycle stores it with the cycle, and from then on
// only the stored one counts.
type cycleResult struct {
	Format   int            `json:"format"`
	Lead     *namedID       `json:"lead,omitempty"`
	People   []cycleShare   `json:"people"` // adding them up gives the numbers of the cycle
	Burndown resultBurndown `json:"burndown"`
	Scope    resultScope    `json:"scope"`
	// Left is how many work items were not completed, and LeftTo the cycle that took them, if one did.
	Left   int      `json:"left"`
	LeftTo *namedID `json:"left_to,omitempty"`
}

type namedID struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

// cycleShare is what one person has in a cycle, or what nobody has if ID is nil. Those with the most
// work items come first, and nobody comes last.
type cycleShare struct {
	ID              *uuid.UUID `json:"id"`
	Name            string     `json:"name"`
	Total           int        `json:"total"`
	Completed       int        `json:"completed"`
	InProgress      int        `json:"in_progress"`
	Points          int        `json:"points"`
	PointsLeft      int        `json:"points_left"`
	WithoutEstimate int        `json:"without_estimate"`
}

type resultBurndown struct {
	Unit  string      `json:"unit"` // items or points
	Scope int         `json:"scope"`
	Days  []resultDay `json:"days"`
}

type resultDay struct {
	Day       httpapi.Date `json:"day"`
	Ideal     float64      `json:"ideal"`
	Remaining *int         `json:"remaining,omitempty"` // missing for days that had not begun
}

type resultScope struct {
	Added   int           `json:"added"`
	Carried []carriedFrom `json:"carried"`
}

type carriedFrom struct {
	namedID
	Count int `json:"count"`
}

func toShare(row store.CountCycleItemsRow) cycleShare {
	return cycleShare{
		ID: row.AssigneeID, Name: row.AssigneeName, Total: int(row.Total), Completed: int(row.Completed), InProgress: int(row.InProgress),
		Points: int(row.Points), PointsLeft: int(row.PointsLeft), WithoutEstimate: int(row.WithoutEstimate),
	}
}

// storedResult reads what a completed cycle has kept. A list leaves the burndown out.
func storedResult(cycleID uuid.UUID, stored []byte) (result cycleResult, err error) {
	if err := json.Unmarshal(stored, &result); err != nil {
		return result, fmt.Errorf("read the result of cycle %s: %w", cycleID, err)
	}
	if result.Format != resultFormat {
		return result, fmt.Errorf("the result of cycle %s has the unknown format %d", cycleID, result.Format)
	}
	return result, nil
}

// ResultLead returns who led a cycle when it was completed, or nil if nobody did.
func (Directory) ResultLead(cycleID uuid.UUID, stored []byte) (id *uuid.UUID, name string, err error) {
	result, err := storedResult(cycleID, stored)
	if err != nil || result.Lead == nil {
		return nil, "", err
	}
	return &result.Lead.ID, result.Lead.Name, nil
}

// liveResult finds out how a cycle is at this moment.
func liveResult(ctx context.Context, q *store.Queries, workspaceID, projectID uuid.UUID, calendar store.GetCalendarRow, cycle store.ListCyclesRow) (cycleResult, error) {
	result := cycleResult{Format: resultFormat}
	if cycle.LeadID != nil {
		result.Lead = &namedID{ID: *cycle.LeadID, Name: cycle.LeadName}
	}
	counts, err := q.CountCycleItems(ctx, store.CountCycleItemsParams{WorkspaceID: workspaceID, ProjectID: projectID, Cycles: []uuid.UUID{cycle.ID}})
	if err != nil {
		return result, err
	}
	result.People = make([]cycleShare, len(counts))
	for n, row := range counts {
		result.People[n] = toShare(row)
		result.Left += int(row.Total - row.Completed)
	}
	if result.Burndown, err = readBurndown(ctx, q, workspaceID, projectID, calendar, cycle, result.People); err != nil {
		return result, err
	}
	changes, err := readScopeChanges(ctx, q, workspaceID, cycle.ID, calendar.Timezone)
	if err != nil {
		return result, err
	}
	result.Scope = resultScope{Added: len(changes.added), Carried: make([]carriedFrom, len(changes.sources))}
	for n, from := range changes.sources {
		result.Scope.Carried[n] = carriedFrom{namedID: from, Count: len(changes.carried[from.ID])}
	}
	return result, nil
}

// CycleResult returns what a cycle keeps when it is completed at this moment, as JSON. to is the
// cycle that takes what is left, or nil. The caller holds the project alone, and moves nothing
// before it has this.
func (Directory) CycleResult(ctx context.Context, tx pgx.Tx, workspaceID, projectID, cycleID uuid.UUID, to *uuid.UUID, toName string) ([]byte, error) {
	q := store.New(tx)
	calendar, row, err := oneCycle(ctx, q, workspaceID, projectID, cycleID)
	if err != nil {
		return nil, err
	}
	result, err := liveResult(ctx, q, workspaceID, projectID, calendar, row)
	if err != nil {
		return nil, err
	}
	if to != nil {
		result.LeftTo = &namedID{ID: *to, Name: toName}
	}
	return json.Marshal(result)
}

// oneCycle returns a cycle and the day that it is, or a 404.
func oneCycle(ctx context.Context, q *store.Queries, workspaceID, projectID, cycleID uuid.UUID) (calendar store.GetCalendarRow, row store.ListCyclesRow, err error) {
	if calendar, err = q.GetCalendar(ctx, workspaceID); err != nil {
		return calendar, row, err
	}
	rows, err := q.ListCycles(ctx, store.ListCyclesParams{WorkspaceID: workspaceID, ProjectID: projectID, Today: calendar.Today, OnlyID: &cycleID, MaxRows: 1})
	if err != nil {
		return calendar, row, err
	}
	if len(rows) == 0 {
		return calendar, row, httpapi.NotFound()
	}
	return calendar, rows[0], nil
}
