package readmodel

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/platform/export"
	"github.com/Moccilabs/pacetion/internal/readmodel/store"
)

// RegisterExport adds what needs the tables of several modules to the export of a workspace.
func RegisterExport(r *export.Registry) {
	r.AddView(export.View{
		Name: "people", About: "Everyone whose ID is in the other files. Of those who have left the workspace, it has only the name. The address that they were invited with is still in events.json.",
		Query: `SELECT u.id, u.name, CASE WHEN m.id IS NOT NULL THEN u.email END AS email, CASE WHEN m.id IS NOT NULL THEN u.title END AS title,
				CASE WHEN m.id IS NOT NULL THEN u.timezone END AS timezone, m.id IS NOT NULL AS is_member
			FROM users u LEFT JOIN memberships m ON m.workspace_id = $1 AND m.user_id = u.id
			WHERE u.id IN (SELECT user_id FROM memberships WHERE workspace_id = $1
				UNION SELECT actor_id FROM events WHERE workspace_id = $1 UNION SELECT subject_id FROM events WHERE workspace_id = $1
				UNION SELECT created_by FROM work_items WHERE workspace_id = $1 UNION SELECT invited_by FROM invites WHERE workspace_id = $1
				UNION SELECT created_by FROM imports WHERE workspace_id = $1 UNION SELECT started_by FROM imports WHERE workspace_id = $1)
			ORDER BY u.id`,
	})
	r.AddSheet(export.Sheet{
		Name: "members", About: "The people in the workspace, with their email addresses and roles.",
		Columns: []string{"Name", "Email", "Role", "Title", "Timezone", "Joined"}, Rows: memberRows,
	})
	r.AddSheet(export.Sheet{
		Name: "labels", About: "The labels that all projects share.",
		Columns: []string{"Name", "Group", "Description", "Color"}, Rows: labelRows,
	})
	r.AddSheet(export.Sheet{
		Name: "work-items", About: "The work items of one project. Archived ones have a date in the last column.", PerProject: true,
		Columns: append(itemColumns(), "Archived"),
		Rows: func(ctx context.Context, tx pgx.Tx, workspaceID, projectID uuid.UUID, write func(cells ...export.Cell) error) error {
			return itemRows(ctx, tx, store.ListWorkItemsToExportParams{WorkspaceID: workspaceID, ProjectID: projectID, WithEmails: true, WithArchived: true},
				func(row store.ListWorkItemsToExportRow) error {
					return write(append(itemCells(row), day(row.ArchivedAt))...)
				})
		},
	})
}

func memberRows(ctx context.Context, tx pgx.Tx, workspaceID, _ uuid.UUID, write func(cells ...export.Cell) error) error {
	rows, err := store.New(tx).ListMembersToExport(ctx, workspaceID)
	if err != nil {
		return err
	}
	for _, m := range rows {
		if err := write(export.Text(m.Name), export.Text(m.Email), export.Text(m.Role), export.Text(m.Title), export.Text(m.Timezone), day(&m.JoinedAt)); err != nil {
			return err
		}
	}
	return nil
}

func labelRows(ctx context.Context, tx pgx.Tx, workspaceID, _ uuid.UUID, write func(cells ...export.Cell) error) error {
	rows, err := store.New(tx).ListLabelsToExport(ctx, workspaceID)
	if err != nil {
		return err
	}
	for _, l := range rows {
		if err := write(export.Text(l.Name), export.Text(l.LabelGroup), export.Text(l.Description), export.Text(l.Color)); err != nil {
			return err
		}
	}
	return nil
}

// exportedAtOnce is how many work items are in memory at the same time.
const exportedAtOnce = 500

// itemColumns names the columns so that an import knows what they are. It ignores the code.
func itemColumns() []string {
	return []string{"Code", "Title", "Status", "Priority", "Assignee", "Labels", "Due date", "Estimate", "Description"}
}

// priorityNames are what the list of work items shows. No priority is an empty cell.
var priorityNames = map[string]string{"low": "Low", "medium": "Medium", "high": "High", "urgent": "Urgent"}

func itemCells(row store.ListWorkItemsToExportRow) []export.Cell {
	return []export.Cell{
		export.Text(fmt.Sprintf("%s-%d", row.Identifier, row.Number)), export.Text(row.Title), export.Text(row.Status), export.Text(priorityNames[row.Priority]),
		export.Text(row.Assignee), export.Text(export.JoinNames(row.Labels)), day(row.DueDate), export.Number(row.Estimate), export.Text(row.Description),
	}
}

func day(t *time.Time) export.Cell {
	if t == nil {
		return export.Text("")
	}
	return export.Text(t.UTC().Format(time.DateOnly))
}

func itemRows(ctx context.Context, tx pgx.Tx, page store.ListWorkItemsToExportParams, each func(store.ListWorkItemsToExportRow) error) error {
	page.MaxRows = exportedAtOnce
	for {
		rows, err := store.New(tx).ListWorkItemsToExport(ctx, page)
		if err != nil {
			return err
		}
		for _, row := range rows {
			if err := each(row); err != nil {
				return err
			}
		}
		if len(rows) < exportedAtOnce {
			return nil
		}
		last := rows[len(rows)-1]
		page.AfterRank, page.AfterID = last.Rank, last.ID
	}
}

// WriteItems writes the work items of a project that are not archived, in a form that can be
// imported. withEmails names assignees by their email address, which is never ambiguous.
func (*Service) WriteItems(ctx context.Context, tx pgx.Tx, workspaceID, projectID uuid.UUID, withEmails bool, w *export.CSV) error {
	if err := w.Header(itemColumns()); err != nil {
		return err
	}
	return itemRows(ctx, tx, store.ListWorkItemsToExportParams{WorkspaceID: workspaceID, ProjectID: projectID, WithEmails: withEmails},
		func(row store.ListWorkItemsToExportRow) error { return w.Write(itemCells(row)...) })
}
