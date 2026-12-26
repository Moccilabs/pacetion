package project

import (
	"context"
	"time"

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

// Identifiers returns every identifier that a project has or had.
func (Directory) Identifiers(ctx context.Context, tx pgx.Tx, workspaceID, projectID uuid.UUID) ([]string, error) {
	return store.New(tx).ListIdentifiers(ctx, store.ListIdentifiersParams{WorkspaceID: workspaceID, ProjectID: projectID})
}

// Names returns the name and the identifier of a project, or a 404 if it is archived.
func (Directory) Names(ctx context.Context, tx pgx.Tx, workspaceID, projectID uuid.UUID) (name, identifier string, err error) {
	p, err := store.New(tx).GetProject(ctx, store.GetProjectParams{WorkspaceID: workspaceID, ID: projectID, AllProjects: true})
	return p.Name, p.Identifier, orNotFound(err)
}

// EvenArchived returns the name and the identifier of a project, and when it was archived if it was.
// After the 90 days in which it can come back it is a 404.
func (Directory) EvenArchived(ctx context.Context, tx pgx.Tx, workspaceID, projectID uuid.UUID) (name, identifier string, archivedAt *time.Time, err error) {
	p, err := store.New(tx).GetAnyProject(ctx, store.GetAnyProjectParams{WorkspaceID: workspaceID, ID: projectID})
	if err == nil && p.ArchivedAt != nil && time.Since(*p.ArchivedAt) > retention {
		err = pgx.ErrNoRows
	}
	return p.Name, p.Identifier, p.ArchivedAt, orNotFound(err)
}

// NamesOf returns the names of several projects, also of archived ones.
func (Directory) NamesOf(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, ids []uuid.UUID) (map[uuid.UUID]string, error) {
	rows, err := store.New(tx).ListProjectNames(ctx, store.ListProjectNamesParams{WorkspaceID: workspaceID, Ids: ids})
	names := make(map[uuid.UUID]string, len(rows))
	for _, row := range rows {
		names[row.ID] = row.Name
	}
	return names, err
}

// Hold does the same as Identifier for a command: the project, its statuses and who sees it stay as they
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

// HoldArchived does the same as HoldAlone, also for an archived project, and says whether it is one.
func (Directory) HoldArchived(ctx context.Context, tx pgx.Tx, workspaceID, projectID uuid.UUID) (identifier string, archived bool, err error) {
	p, err := store.New(tx).LockProject(ctx, store.LockProjectParams{WorkspaceID: workspaceID, ID: projectID})
	return p.Identifier, p.ArchivedAt != nil, orNotFound(err)
}

// TakeNumbers does the same as HoldAlone for new work items, and returns the number of the first
// one. New items of one project take turns, so that numbers are only used up when the
// transaction succeeds.
func (Directory) TakeNumbers(ctx context.Context, tx pgx.Tx, workspaceID, projectID uuid.UUID, count int) (first int32, identifier string, err error) {
	row, err := store.New(tx).TakeNumbers(ctx, store.TakeNumbersParams{WorkspaceID: workspaceID, ID: projectID, Count: int32(count)})
	return row.Number, row.Identifier, orNotFound(err)
}

// WithAccess returns the actor with the projects they may see and lead.
func (Directory) WithAccess(ctx context.Context, tx pgx.Tx, actor authz.Actor) (authz.Actor, error) {
	return withAccess(ctx, store.New(tx), actor, false)
}

// WithArchivedAccess does the same and covers archived projects too. The caller decides which of
// them count.
func (Directory) WithArchivedAccess(ctx context.Context, tx pgx.Tx, actor authz.Actor) (authz.Actor, error) {
	return withAccess(ctx, store.New(tx), actor, true)
}

// Archived returns the archived projects of a workspace. The scope of someone who may see all
// projects covers them too.
func (Directory) Archived(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID) ([]uuid.UUID, error) {
	return store.New(tx).ListArchivedProjects(ctx, workspaceID)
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

// StatusCategories returns the category of each status of a project: open, in_progress or done.
func (Directory) StatusCategories(ctx context.Context, tx pgx.Tx, workspaceID, projectID uuid.UUID) (map[uuid.UUID]string, error) {
	rows, err := store.New(tx).ListStatuses(ctx, store.ListStatusesParams{WorkspaceID: workspaceID, ProjectID: projectID})
	categories := make(map[uuid.UUID]string, len(rows))
	for _, row := range rows {
		categories[row.ID] = row.Category
	}
	return categories, err
}

// StatusNames returns the names of the statuses of a project.
func (Directory) StatusNames(ctx context.Context, tx pgx.Tx, workspaceID, projectID uuid.UUID) (map[uuid.UUID]string, error) {
	rows, err := store.New(tx).ListStatuses(ctx, store.ListStatusesParams{WorkspaceID: workspaceID, ProjectID: projectID})
	names := make(map[uuid.UUID]string, len(rows))
	for _, row := range rows {
		names[row.ID] = row.Name
	}
	return names, err
}

// LabelNames returns the names of labels.
func (Directory) LabelNames(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, ids []uuid.UUID) (map[uuid.UUID]string, error) {
	rows, err := store.New(tx).ListLabelNames(ctx, store.ListLabelNamesParams{WorkspaceID: workspaceID, Ids: ids})
	names := make(map[uuid.UUID]string, len(rows))
	for _, row := range rows {
		names[row.ID] = row.Name
	}
	return names, err
}

// LabelsByName finds labels, whatever the case of the names. Names without a label are
// missing in ids. For a name that both groups have, the label of the group area comes first,
// because a work item can have several of those. groups has the group of every label in ids.
func (Directory) LabelsByName(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, names []string) (ids map[string][]uuid.UUID, groups map[uuid.UUID]string, err error) {
	rows, err := store.New(tx).ListLabelsByName(ctx, store.ListLabelsByNameParams{WorkspaceID: workspaceID, Names: names})
	ids, groups = make(map[string][]uuid.UUID, len(rows)), make(map[uuid.UUID]string, len(rows))
	for _, row := range rows {
		ids[row.Wanted] = append(ids[row.Wanted], row.ID)
		groups[row.ID] = row.LabelGroup
	}
	return ids, groups, err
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
