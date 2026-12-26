package workspace

import "github.com/Moccilabs/pacetion/internal/platform/export"

// RegisterExport adds the tables of this module to the export of a workspace.
func RegisterExport(r *export.Registry) {
	r.Add(export.Table{
		Name: "workspaces", About: "The workspace itself, with its settings. logo_id is the ID of a file.",
		Columns: "id name slug description timezone week_start logo_id team_size use_cases version created_at updated_at archived_at",
		LeftOut: map[string]string{"is_demo": "Nobody can export a workspace of a demo."},
		Where:   "id = $1",
	}, export.Table{
		Name: "memberships", About: "Who belongs to the workspace, and with which role. people.json has their names.",
		Columns: "id user_id role version created_at",
	}, export.Table{
		Name: "invites", About: "Invites that nobody has accepted yet. The links are not included.",
		Columns: "id email role invited_by created_at expires_at",
	})
	r.LeaveOut("join_links", "It only holds the link with which anyone can join.")
}
