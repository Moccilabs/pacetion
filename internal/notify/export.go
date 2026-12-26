package notify

import "github.com/Moccilabs/pacetion/internal/platform/export"

// RegisterExport adds the tables of this module to the export of a workspace.
func RegisterExport(r *export.Registry) {
	r.Add(export.Table{
		Name: "notifications", About: "What is in the inbox of each person, also what they have finished. reason says why they were told, and email_reason what an email about it says instead, if there is one. in_app is false for what somebody only wants by email, awaits_email says whether an email is still to come, slack_reason and slack_state say the same about a direct message in Slack, and due_date is the date that a reminder is about. A reminder that a cycle ends has a cycle_id and no work_item_id, and a mention in a page a page_id. event_id and last_event_id are the first and the last change that it stands for; for a reminder there is none. shown_at is when it arrived, or comes back.",
		Columns: "id user_id project_id work_item_id cycle_id page_id comment_id actor_id reason event_id last_event_id created_at shown_at read_at first_read_at done_at snoozed_until due_date in_app email_reason awaits_email emailed_at slack_reason slack_state slack_job",
	}, export.Table{
		Name: "notification_settings", About: "What people have chosen to be notified of, by kind and channel. A missing row stands for the default, and the kind all for the whole channel.",
		Columns: "user_id kind channel enabled updated_at", Order: "user_id, kind, channel",
	}, export.Table{
		Name: "subscriptions", About: "Who follows which work item. muted stands for people who chose not to.",
		Columns: "work_item_id user_id state created_at", Order: "work_item_id, user_id",
	})
}
