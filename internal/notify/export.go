package notify

import "github.com/Moccilabs/pacetion/internal/platform/export"

// RegisterExport adds the tables of this module to the export of a workspace.
func RegisterExport(r *export.Registry) {
	r.Add(export.Table{
		Name: "notifications", About: "What is in the inbox of each person, also what they have finished. reason says why they were told. event_id and last_event_id are the first and the last change that it stands for. shown_at is when it arrived, or comes back.",
		Columns: "id user_id project_id work_item_id comment_id actor_id reason event_id last_event_id created_at shown_at read_at first_read_at done_at snoozed_until",
	}, export.Table{
		Name: "subscriptions", About: "Who follows which work item. muted stands for people who chose not to.",
		Columns: "work_item_id user_id state created_at", Order: "work_item_id, user_id",
	})
}
