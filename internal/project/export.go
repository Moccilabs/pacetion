package project

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/platform/export"
	"github.com/Moccilabs/pacetion/internal/project/store"
)

// RegisterExport adds the tables of this module to the export of a workspace.
func RegisterExport(r *export.Registry) {
	r.Add(export.Table{
		Name: "projects", About: "All projects, also private and archived ones.",
		Columns: "id name identifier description lead_id visibility next_number version status_order_version created_at updated_at archived_at",
	}, export.Table{
		Name: "project_identifiers", About: "Every identifier that a project has or had, because old links keep working.",
		Columns: "identifier project_id", Order: "identifier",
	}, export.Table{
		Name: "project_members", About: "Guests and the people of private projects. Others see a project because of their role.",
		Columns: "id project_id user_id created_at",
	}, export.Table{
		Name: "project_statuses", About: "The statuses of each project. position is their order.",
		Columns: "id project_id name category color position version created_at updated_at",
	}, export.Table{
		Name: "labels", About: "The labels that all projects share.",
		Columns: "id label_group name description color version created_at updated_at",
	})
}

// Everything returns all projects, also private and archived ones, for a copy of the workspace.
func (Directory) Everything(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID) ([]export.Project, error) {
	rows, err := store.New(tx).ListEveryProject(ctx, workspaceID)
	projects := make([]export.Project, len(rows))
	for n, row := range rows {
		projects[n] = export.Project(row)
	}
	return projects, err
}
