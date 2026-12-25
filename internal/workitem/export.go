package workitem

import "github.com/Moccilabs/pacetion/internal/platform/export"

// RegisterExport adds the tables of this module to the export of a workspace.
func RegisterExport(r *export.Registry) {
	r.Add(export.Table{
		Name: "work_items", About: "All work items, also archived ones. assignee_text is the name of someone without an account. rank is the order that people chose.",
		Columns: "id project_id number title status_id priority assignee_id assignee_text due_date estimate document_id rank created_by version created_at updated_at archived_at",
	}, export.Table{
		Name: "work_item_labels", About: "Which work item has which label.",
		Columns: "work_item_id label_id", Order: "work_item_id, label_id",
	})
}
