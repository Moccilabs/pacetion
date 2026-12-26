package planning

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/Moccilabs/pacetion/internal/planning/store"
	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/event"
)

// Directory answers questions of other modules about cycles, inside their transactions.
type Directory struct{}

// TakesItems reports whether work items of a project can come into a cycle: it has to be one of
// this project that is not completed. It stays like this as long as the caller holds the project.
func (Directory) TakesItems(ctx context.Context, tx pgx.Tx, workspaceID, projectID, cycleID uuid.UUID) (bool, error) {
	row, err := store.New(tx).GetCycle(ctx, store.GetCycleParams{WorkspaceID: workspaceID, ProjectID: projectID, ID: cycleID})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return err == nil && row.CompletedAt == nil, err
}

// CycleNames returns the names of cycles.
func (Directory) CycleNames(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, ids []uuid.UUID) (map[uuid.UUID]string, error) {
	rows, err := store.New(tx).ListCycleNames(ctx, store.ListCycleNamesParams{WorkspaceID: workspaceID, Ids: ids})
	names := make(map[uuid.UUID]string, len(rows))
	for _, row := range rows {
		names[row.ID] = row.Name
	}
	return names, err
}

// OpenCycles returns the cycles of a project that work items can come into, the first one first.
func (Directory) OpenCycles(ctx context.Context, tx pgx.Tx, workspaceID, projectID uuid.UUID) (ids []uuid.UUID, names []string, err error) {
	rows, err := store.New(tx).ListOpenCycles(ctx, store.ListOpenCyclesParams{WorkspaceID: workspaceID, ProjectID: projectID})
	for _, row := range rows {
		ids, names = append(ids, row.ID), append(names, row.Name)
	}
	return ids, names, err
}

// Upkeep keeps cycles right when the people of their project change. It works inside the
// transactions of the project module, which holds the lock on the project or on the whole
// workspace. Cycles of archived projects change too, because those can come back.
type Upkeep struct {
	events *event.Publisher
}

// NewUpkeep returns it.
func NewUpkeep(jobs *river.Client[pgx.Tx]) *Upkeep { return &Upkeep{events: event.NewPublisher(jobs)} }

// CycleLeads returns everyone who leads a cycle of the project.
func (*Upkeep) CycleLeads(ctx context.Context, tx pgx.Tx, workspaceID, projectID uuid.UUID) ([]uuid.UUID, error) {
	return store.New(tx).ListLeads(ctx, store.ListLeadsParams{WorkspaceID: workspaceID, ProjectID: projectID})
}

// ClearCycleLead leaves the cycles that someone leads without a lead, except completed ones and those
// in some projects.
func (u *Upkeep) ClearCycleLead(ctx context.Context, tx pgx.Tx, actor authz.Actor, userID uuid.UUID, except authz.ProjectScope) error {
	if except.All {
		return nil
	}
	projects := except.Projects
	if projects == nil {
		projects = []uuid.UUID{} // NULL would match nothing
	}
	rows, err := store.New(tx).ClearLead(ctx, store.ClearLeadParams{WorkspaceID: actor.WorkspaceID, UserID: userID, ExceptProjects: projects})
	if err != nil {
		return err
	}
	events := make([]event.Event, len(rows))
	for n, row := range rows {
		events[n] = about(actor, store.Cycle{ID: row.ID, WorkspaceID: actor.WorkspaceID, ProjectID: row.ProjectID}, event.CycleUpdated,
			map[string]event.Change{"lead_id": {Old: userID}})
	}
	return u.events.Publish(ctx, tx, events...)
}
