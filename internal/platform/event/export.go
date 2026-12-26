package event

import "github.com/Moccilabs/pacetion/internal/platform/export"

// RegisterExport adds the events to the export of a workspace.
func RegisterExport(r *export.Registry) {
	r.Add(export.Table{
		Name: "events", About: "The history: every change, who made it, and the values before and after. subject_id is what changed. cycle_id is the cycle that a work item came into. integration is the service that made the change, if no person did.",
		Columns: "id type actor_id project_id other_project_id subject_type subject_id subject_version changes cause_id depth import_id cycle_id integration created_at",
	})
}
