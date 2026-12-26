package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/platform/export"
)

// RegisterExport adds the files of a workspace to its export, with their contents.
func (s *Store) RegisterExport(r *export.Registry) {
	r.Add(export.Table{
		Name: "files", About: "What people have uploaded. The content is in files/<id>/. owner_type and owner_id say what it belongs to.",
		Columns: "id owner_type owner_id name size content_type created_by created_at",
		LeftOut: map[string]string{
			"state":    "Only files that were uploaded completely, and are in use, are in the export.",
			"waits":    "It is only for files that are not in use yet.",
			"location": "It says where this server keeps the content.",
		},
		Where: "workspace_id = $1 AND state = 'ready'",
	})
	r.LeaveOut("user_files", "The pictures of people belong to their accounts, not to the workspace.")
	r.LeaveOut("workspace_usage", "How much there is of what the other files list. It is counted again from those.")
	r.AddFiles(export.Files{
		Folder: contentFolder, Title: "WHAT PEOPLE HAVE UPLOADED",
		About: "files/<id>/ has one file each. json/files.json says what it belongs to and what it was called.",
		Rows:  s.exportContents,
	})
}

// PathInExport returns where an export has the content of a file.
func PathInExport(id uuid.UUID, name string) string {
	return contentFolder + "/" + id.String() + "/" + NameInFolder(name)
}

func (s *Store) exportContents(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, write func(name string, at time.Time, content io.Reader) error) (missing []string, err error) {
	for after, more := uuid.Nil, true; more; {
		files, err := s.find(ctx, tx, workspaceID, "state = 'ready' AND id > $1 ORDER BY id LIMIT $2", after, batchSize)
		if err != nil {
			return nil, err
		}
		if more = len(files) == batchSize; more {
			after = files[len(files)-1].ID
		}
		for _, f := range files {
			name := f.ID.String() + "/" + NameInFolder(f.Name)
			content, err := s.Open(ctx, f)
			if errors.Is(err, fs.ErrNotExist) {
				missing = append(missing, fmt.Sprintf("%s/%s: The content was deleted while the export was made, or is lost.", contentFolder, name))
				continue
			}
			if err != nil {
				return nil, err
			}
			err = write(name, f.CreatedAt.UTC(), content)
			if err := errors.Join(err, content.Close()); err != nil {
				return nil, fmt.Errorf("%s: %w", name, err)
			}
		}
	}
	return missing, nil
}
