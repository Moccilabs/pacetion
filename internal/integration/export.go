package integration

import "github.com/Moccilabs/pacetion/internal/platform/export"

// RegisterExport adds the tables of this module to the export of a workspace.
func RegisterExport(r *export.Registry) {
	r.Add(export.Table{
		Name: "imports", About: "Files that were imported, with the numbers of the result.",
		Columns: "id project_id file_name delimiter columns row_count state mapping version created_by created_at updated_at started_by started_at finished_at " +
			"created_count left_out_count label_count text_name_count failure",
	})
	r.LeaveOut("import_rows", "Copies of the rows of imported files, which are deleted after 7 days. The work items have what became of them.")
	r.LeaveOut("exports", "It lists copies of the workspace like this one. events.json says who asked for them.")
}
