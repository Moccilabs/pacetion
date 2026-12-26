package audit

import (
	"context"
	"encoding/json"
	"io"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/ee/audit/store"
	"github.com/Moccilabs/pacetion/internal/platform/export"
)

// pageSize is how many entries a download has in memory at once.
const pageSize = 500

var columns = []string{
	"Time", "Person", "Event", "Details", "Person ID", "Event type", "Subject", "Subject email", "Subject ID", "Project", "Project ID", "Changes",
}

// cells is one line of a CSV file: first what the page shows, then the same as values.
func cells(e auditEntry) ([]export.Cell, error) {
	person, personID, subjectID, project, projectID := System, "", "", "", ""
	if e.Actor != nil {
		person, personID = e.Actor.Name, e.Actor.ID.String()
	}
	if e.Subject.ID != nil {
		subjectID = e.Subject.ID.String()
	}
	if e.Project != nil {
		project, projectID = e.Project.Name, e.Project.ID.String()
	}
	changes, err := json.Marshal(e.Changes)
	if err != nil {
		return nil, err
	}
	line := []string{
		e.CreatedAt.UTC().Format(time.RFC3339), person, titleOf(e.Event), detailsOf(e),
		personID, e.Event, e.Subject.Name, e.Subject.Email, subjectID, project, projectID, string(changes),
	}
	row := make([]export.Cell, len(line))
	for n, value := range line {
		row[n] = export.Text(value)
	}
	return row, nil
}

func (s *Service) readPage(ctx context.Context, workspaceID uuid.UUID, f filter, after position) (entries []auditEntry, err error) {
	err = s.db.InWorkspace(ctx, workspaceID, func(tx pgx.Tx) error {
		entries, err = f.read(ctx, tx, workspaceID, after, pageSize)
		return err
	})
	return entries, err
}

// writeCSV writes all entries page by page, however many there are. No transaction stays open while
// a slow connection takes them.
func (s *Service) writeCSV(ctx context.Context, w io.Writer, workspaceID uuid.UUID, f filter, page []auditEntry) error {
	out := export.NewCSV(w, ',')
	if err := out.Header(columns); err != nil {
		return err
	}
	for {
		for _, e := range page {
			row, err := cells(e)
			if err != nil {
				return err
			}
			if err := out.Write(row...); err != nil {
				return err
			}
		}
		if err := out.Flush(); err != nil || len(page) < pageSize {
			return err
		}
		var err error
		if page, err = s.readPage(ctx, workspaceID, f, page[len(page)-1].position()); err != nil {
			return err
		}
	}
}

// RegisterExport adds the log to the export of a workspace, but only where one is kept.
func RegisterExport(r *export.Registry) {
	recording := func(ctx context.Context, tx pgx.Tx) (bool, error) {
		_, recording, err := since(ctx, store.New(tx))
		return recording, err
	}
	r.Add(export.Table{
		Name: "audit_entries", About: "The audit log: who changed access, settings and security, with the names from that time",
		Columns: "id created_at event actor_id actor_name subject_type subject_id subject_name subject_email project_id project_name changes",
		Order:   "created_at, id", When: recording,
	})
	r.AddSheet(export.Sheet{
		Name: "audit-log", About: "The audit log: who changed access, settings and security. The newest first, with times in UTC.",
		Columns: columns, When: recording,
		Rows: func(ctx context.Context, tx pgx.Tx, workspaceID, _ uuid.UUID, write func(cells ...export.Cell) error) error {
			var after position
			for {
				entries, err := filter{}.read(ctx, tx, workspaceID, after, pageSize)
				if err != nil {
					return err
				}
				for _, e := range entries {
					row, err := cells(e)
					if err != nil {
						return err
					}
					if err := write(row...); err != nil {
						return err
					}
				}
				if len(entries) < pageSize {
					return nil
				}
				after = entries[len(entries)-1].position()
			}
		},
	})
}
