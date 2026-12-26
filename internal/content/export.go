package content

import "github.com/Moccilabs/pacetion/internal/platform/export"

// RegisterExport adds the tables of this module to the export of a workspace.
func RegisterExport(r *export.Registry) {
	r.Add(export.Table{
		Name: "pages", About: "The pages of all projects. document_id leads to the text in documents. An empty title is shown as Untitled.",
		Columns: "id project_id title document_id created_by updated_by version created_at updated_at",
	})
}
