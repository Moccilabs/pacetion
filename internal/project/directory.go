package project

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/project/store"
)

// Directory answers questions of other modules about projects, inside their transactions.
// It never says who may see a project: callers check that with WithAccess.
type Directory struct{}

// Find returns the ID that ref stands for: an ID, or any identifier the project has or had.
func (Directory) Find(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, ref string) (uuid.UUID, error) {
	return find(ctx, store.New(tx), workspaceID, ref)
}

// Identifier returns the identifier of a project, or a 404 if it is archived.
func (Directory) Identifier(ctx context.Context, tx pgx.Tx, workspaceID, projectID uuid.UUID) (string, error) {
	p, err := store.New(tx).GetProject(ctx, store.GetProjectParams{WorkspaceID: workspaceID, ID: projectID, AllProjects: true})
	return p.Identifier, orNotFound(err)
}

// Hold does the same for a command: the project, its statuses and who sees it stay as they
// are until the transaction ends. Others can hold it at the same time. Call it after
// HoldRoles, and for several projects in the order of their IDs.
func (Directory) Hold(ctx context.Context, tx pgx.Tx, workspaceID, projectID uuid.UUID) (string, error) {
	identifier, err := store.New(tx).ShareProject(ctx, store.ShareProjectParams{WorkspaceID: workspaceID, ID: projectID})
	return identifier, orNotFound(err)
}

// HoldAlone does the same as Hold, but nobody else holds the project at the same time.
func (Directory) HoldAlone(ctx context.Context, tx pgx.Tx, workspaceID, projectID uuid.UUID) (string, error) {
	identifier, err := store.New(tx).LockOpenProject(ctx, store.LockOpenProjectParams{WorkspaceID: workspaceID, ID: projectID})
	return identifier, orNotFound(err)
}

// TakeNumber does the same as HoldAlone for a new work item, and returns its number. New items of
// one project take turns, so that a number is only used up when the transaction succeeds.
func (Directory) TakeNumber(ctx context.Context, tx pgx.Tx, workspaceID, projectID uuid.UUID) (number int32, identifier string, err error) {
	row, err := store.New(tx).TakeNumber(ctx, store.TakeNumberParams{WorkspaceID: workspaceID, ID: projectID})
	return row.Number, row.Identifier, orNotFound(err)
}

// WithAccess returns the actor with the projects they may see and lead.
func (Directory) WithAccess(ctx context.Context, tx pgx.Tx, actor authz.Actor) (authz.Actor, error) {
	return withAccess(ctx, store.New(tx), actor, false)
}

// Statuses returns the statuses of a project in their order, and the one that new work items get.
func (Directory) Statuses(ctx context.Context, tx pgx.Tx, workspaceID, projectID uuid.UUID) (ids []uuid.UUID, first uuid.UUID, err error) {
	rows, err := store.New(tx).ListStatuses(ctx, store.ListStatusesParams{WorkspaceID: workspaceID, ProjectID: projectID})
	for _, row := range rows {
		ids = append(ids, row.ID)
		if first == uuid.Nil && row.Category == "open" {
			first = row.ID
		}
	}
	return ids, first, err
}

// LabelGroups returns the group of every label, without those that do not exist. The labels
// cannot be deleted until the transaction ends.
func (Directory) LabelGroups(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, ids []uuid.UUID) (map[uuid.UUID]string, error) {
	rows, err := store.New(tx).ShareLabels(ctx, store.ShareLabelsParams{WorkspaceID: workspaceID, Ids: ids})
	groups := make(map[uuid.UUID]string, len(rows))
	for _, row := range rows {
		groups[row.ID] = row.LabelGroup
	}
	return groups, err
}
