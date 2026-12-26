package planning

import "github.com/Moccilabs/pacetion/internal/platform/export"

// RegisterExport adds the tables of this module to the export of a workspace.
func RegisterExport(r *export.Registry) {
	r.Add(export.Table{
		Name: "cycles", About: "The cycles of all projects, from starts_on to ends_on. Work items say in cycle_id which one they belong to. A completed one has in result the numbers, people and chart that it had at that moment, which later changes do not touch: what was left over, and where it went, is in there too.",
		Columns: "id project_id name description starts_on ends_on lead_id completed_at completed_by result version created_at updated_at",
		// The column is empty once whoever led a completed cycle has left.
		Values: map[string]string{"lead_id": "CASE WHEN completed_at IS NULL THEN lead_id ELSE (result #>> '{lead,id}')::uuid END"},
	})
	r.Add(export.Table{
		Name: "views", About: "The saved views of all projects. settings has their filters, columns and order, with IDs of statuses, labels, people and cycles. They hold no results. The ones with an owner_id are personal views of whoever asked for the export.",
		Columns: "id project_id name owner_id settings created_by updated_by version created_at updated_at",
		Private: &export.Private{Owner: "owner_id", About: "personal views of other people"},
	})
}
