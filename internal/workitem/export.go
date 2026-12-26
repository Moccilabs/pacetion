package workitem

import "github.com/Moccilabs/pacetion/internal/platform/export"

// RegisterExport adds the tables of this module to the export of a workspace.
func RegisterExport(r *export.Registry) {
	r.Add(export.Table{
		Name: "work_items", About: "All work items, also archived ones. assignee_text is the name of someone without an account. rank is the order that people chose. parent_id is set for a sub-task. cycle_id is the cycle it belongs to. assigned_at is since when the assignee has it.",
		Columns: "id project_id number title status_id priority assignee_id assignee_text assigned_at due_date estimate parent_id cycle_id document_id rank created_by version created_at updated_at archived_at",
		LeftOut: map[string]string{"search": "The words of title, for the search."},
	}, export.Table{
		Name: "work_item_labels", About: "Which work item has which label.",
		Columns: "work_item_id label_id", Order: "work_item_id, label_id",
	}, export.Table{
		Name: "work_item_links", About: "Work items that belong together. One row stands for both directions.",
		Columns: "first_id second_id created_by created_at", Order: "first_id, second_id",
	}, export.Table{
		Name: "work_item_comments", About: "What people wrote about work items. <@ID of a person> in body stands for a mention.",
		Columns: "id work_item_id body created_by version created_at edited_at",
		LeftOut: map[string]string{"search": "The words of body, for the search."},
	}, export.Table{
		Name: "work_item_attachments", About: "Which file is on which work item. comment_id is set for a file in a comment.",
		Columns: "file_id work_item_id comment_id created_at", Order: "file_id",
	}, export.Table{
		Name: "work_item_comment_mentions", About: "Which comment mentions whom.",
		Columns: "comment_id user_id", Order: "comment_id, user_id",
	}, export.Table{
		Name: "work_item_images", About: "The images in descriptions that were copied there from elsewhere. The content is in files/<file_id>/.",
		Columns: "file_id work_item_id", Order: "work_item_id, file_id",
	})
	r.LeaveOut("work_item_mentions", "Which mentions in a description somebody was already notified of. The mentions themselves are in the texts.")
}
