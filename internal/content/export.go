package content

import "github.com/Moccilabs/pacetion/internal/platform/export"

// RegisterExport adds the tables of this module to the export of a workspace.
func RegisterExport(r *export.Registry) {
	r.Add(export.Table{
		Name: "pages", About: "The pages of all projects. document_id leads to the text in documents. An empty title is shown as Untitled. parent_id is the page that it is below, and rank the order there. archived_with is the page that was archived and took this one along.",
		Columns: "id project_id title document_id created_by updated_by version created_at updated_at parent_id rank moved_at archived_at archived_by archived_with",
	}, export.Table{
		Name: "page_files", About: "The images in the texts of pages. The content is in files/<file_id>/.",
		Columns: "file_id page_id", Order: "page_id, file_id",
	}, export.Table{
		Name: "page_favorites", About: "The pages that you keep at hand.",
		Columns: "page_id user_id created_at", Order: "page_id, user_id",
		Private: &export.Private{Owner: "user_id", About: "favorite pages of other people"},
	})
	r.LeaveOut("page_visits", "When people opened a page last. It is only kept for the list of recent documents that each of them sees.")
	r.LeaveOut("page_mentions", "Which mentions in a page somebody was already notified of. The mentions themselves are in the texts.")
}
