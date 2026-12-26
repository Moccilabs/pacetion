package storage

import (
	"context"
	"path"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Missing calls report for every file in the database whose content is not in the storage, and returns
// how many files there are. That is for the time after a restore, when the database and the contents
// come from two backups. A file that somebody deletes in the meantime can be among them.
func (s *Store) Missing(ctx context.Context, report func(File)) (total int, err error) {
	workspaces := []uuid.UUID{uuid.Nil} // the pictures of people
	if err := s.DB.InGlobal(ctx, func(tx pgx.Tx) error {
		ids, err := s.Workspaces(ctx, tx)
		workspaces = append(workspaces, ids...)
		return err
	}); err != nil {
		return 0, err
	}
	for _, id := range workspaces {
		found, err := s.missingIn(ctx, id, report)
		if total += found; err != nil {
			return total, err
		}
	}
	return total, nil
}

func (s *Store) missingIn(ctx context.Context, workspaceID uuid.UUID, report func(File)) (total int, err error) {
	present := map[string]map[string]bool{} // by location and name
	for after, more := uuid.Nil, true; more; {
		var files []File
		if err := s.in(ctx, workspaceID, func(tx pgx.Tx) (err error) {
			files, err = s.find(ctx, tx, workspaceID, "state <> 'pending' AND id > $1 ORDER BY id LIMIT $2", after, batchSize)
			return err
		}); err != nil {
			return total, err
		}
		for _, f := range files {
			if present[f.location] == nil {
				if present[f.location], err = s.present(ctx, f.location, folderOf(workspaceID)); err != nil {
					return total, err
				}
			}
			if !present[f.location][f.ID.String()] {
				report(f)
			}
		}
		total += len(files)
		if more = len(files) == batchSize; more {
			after = files[len(files)-1].ID
		}
	}
	return total, nil
}

// present lists a folder at once, because asking for every file alone takes hours in a large bucket.
func (s *Store) present(ctx context.Context, location, folder string) (map[string]bool, error) {
	d, err := s.driver(location)
	if err != nil {
		return nil, err
	}
	names := map[string]bool{}
	return names, d.each(ctx, folder, func(batch []string) error {
		for _, name := range batch {
			names[path.Base(name)] = true
		}
		return nil
	})
}
