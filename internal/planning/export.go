package planning

import "github.com/Moccilabs/pacetion/internal/platform/export"

// RegisterExport adds the tables of this module to the export of a workspace.
func RegisterExport(r *export.Registry) {
	r.Add(export.Table{
		Name: "cycles", About: "The cycles of all projects, from starts_on to ends_on. Work items say in cycle_id which one they belong to.",
		Columns: "id project_id name description starts_on ends_on lead_id completed_at version created_at updated_at",
	})
}
