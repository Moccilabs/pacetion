package storage

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/platform/quota"
	"github.com/Moccilabs/pacetion/internal/platform/tenancy"
)

const (
	// contentFolder is the only folder that is in a backup. In it, every workspace has a folder,
	// and there is one for the pictures of people.
	contentFolder = "files"
	peopleFolder  = "people"
	// anyFile is the type of everything that browsers only save.
	anyFile = "application/octet-stream"
)

// images are the types that browsers may show. An SVG can run scripts, so it is not one of them.
var images = []string{"image/png", "image/jpeg", "image/gif", "image/webp"}

// IsImage reports whether browsers may show a file of this type.
func IsImage(contentType string) bool { return slices.Contains(images, contentType) }

// File is what the database knows about a file.
type File struct {
	ID uuid.UUID
	// WorkspaceID is uuid.Nil for the picture of a person. Its owner is the person.
	WorkspaceID uuid.UUID
	OwnerType   string
	OwnerID     uuid.UUID
	Name        string
	Size        int64
	ContentType string
	CreatedBy   *uuid.UUID
	CreatedAt   time.Time

	location string
	replaces bool
}

// NewFile is a file that somebody is about to upload.
type NewFile struct {
	WorkspaceID uuid.UUID // uuid.Nil for the picture of a person
	OwnerType   string
	OwnerID     uuid.UUID
	Name        string
	CreatedBy   uuid.UUID
	// Waits says that the owner takes the file only days later, or never. All other files are taken
	// right after Receive. It is for files of a workspace.
	Waits bool

	// Whether it takes the place of another file. That changes something that is there, so no limit
	// of a plan stops it (INV-4).
	replaces bool
}

// content is the name of the content. Nothing that people wrote is in it.
func (f File) content() string { return folderOf(f.WorkspaceID) + "/" + f.ID.String() }

func folderOf(workspaceID uuid.UUID) string {
	if workspaceID == uuid.Nil {
		return contentFolder + "/" + peopleFolder
	}
	return contentFolder + "/" + workspaceID.String()
}

// Owner says which of the files that belong to things of one type are still needed. It must know
// every file that it has taken with Take.
type Owner func(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, ids []uuid.UUID) (needed []uuid.UUID, err error)

// Config is what a Store needs.
type Config struct {
	DB   *tenancy.DB
	Disk *Disk
	// S3 receives all new files if it is set. Older ones are still read from the disk.
	S3       *S3Config
	MaxBytes int64 // of one file
	// Jobs returns the client for background jobs, which may not exist yet.
	Jobs func() *river.Client[pgx.Tx]
	// Workspaces lists all workspaces.
	Workspaces func(ctx context.Context, tx pgx.Tx) ([]uuid.UUID, error)
	// Owners has every type of owner.
	Owners map[string]Owner
	// Limits says how much a workspace may store. Without it, there is no limit.
	Limits *quota.Limits
}

// Store has the files that people upload.
type Store struct {
	Config
	drivers map[string]driver
	target  string // where new files go
}

// New returns the store.
func New(cfg Config) (*Store, error) {
	s := &Store{Config: cfg, drivers: map[string]driver{onDisk: diskDriver{cfg.Disk}}, target: onDisk}
	if cfg.S3 != nil {
		bucket, err := newS3(*cfg.S3)
		if err != nil {
			return nil, err
		}
		s.drivers[inS3], s.target = bucket, inS3
	}
	return s, nil
}

// Check returns an error when new files cannot be stored in S3 at the moment.
func (s *Store) Check(ctx context.Context) error {
	if bucket, ok := s.drivers[inS3].(*s3Driver); ok {
		return bucket.check(ctx)
	}
	return nil
}

func (s *Store) driver(location string) (driver, error) {
	if d, ok := s.drivers[location]; ok {
		return d, nil
	}
	return nil, fmt.Errorf("%w: the file is in S3, but PACETION_S3_ENDPOINT is not set", ErrUnavailable)
}

// in runs fn in a transaction that sees the files of one workspace, or those of people.
func (s *Store) in(ctx context.Context, workspaceID uuid.UUID, fn func(tx pgx.Tx) error) error {
	if workspaceID == uuid.Nil {
		return s.DB.InGlobal(ctx, fn)
	}
	return s.DB.InWorkspace(ctx, workspaceID, fn)
}

// scope is the part of a query that differs between the two tables. Its condition has no
// parameters: the policy on files compares the same setting.
type scope struct{ table, columns, where, waits string }

func scopeOf(workspaceID uuid.UUID) scope {
	if workspaceID == uuid.Nil {
		return scope{"user_files", "'" + Person + "', user_id, user_id", "true", "false"}
	}
	return scope{"files", "owner_type, owner_id, created_by", "workspace_id = current_setting('app.workspace_id')::uuid", "waits"}
}

// Person is the type of owner of the pictures of people.
const Person = "person"

func (s *Store) collect(rows pgx.Rows, workspaceID uuid.UUID) ([]File, error) {
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (File, error) {
		f := File{WorkspaceID: workspaceID}
		err := row.Scan(&f.ID, &f.Name, &f.Size, &f.ContentType, &f.CreatedAt, &f.location, &f.OwnerType, &f.OwnerID, &f.CreatedBy)
		return f, err
	})
}

const fileColumns = "id, name, size, content_type, created_at, location, "

// Begin records a file whose content comes next, with Receive. The caller has checked that it may
// be uploaded. When tx has ended, whatever happens to the server, the content is found again.
func (s *Store) Begin(ctx context.Context, tx pgx.Tx, in NewFile) (File, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return File{}, err
	}
	f := File{
		ID: id, WorkspaceID: in.WorkspaceID, OwnerType: in.OwnerType, OwnerID: in.OwnerID, Name: CleanName(in.Name), ContentType: anyFile,
		CreatedBy: &in.CreatedBy, location: s.target, replaces: in.replaces,
	}
	if in.WorkspaceID != uuid.Nil && !in.replaces {
		if err := s.Limits.CheckRoom(ctx, tx, in.WorkspaceID, quota.Storage); err != nil {
			return File{}, err
		}
	}
	if in.WorkspaceID == uuid.Nil {
		err = tx.QueryRow(ctx, "INSERT INTO user_files (id, user_id, name, location) VALUES ($1, $2, $3, $4) RETURNING created_at",
			f.ID, f.OwnerID, f.Name, f.location).Scan(&f.CreatedAt)
	} else {
		err = tx.QueryRow(ctx, `INSERT INTO files (id, workspace_id, owner_type, owner_id, name, location, created_by, waits)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING created_at`,
			f.ID, f.WorkspaceID, f.OwnerType, f.OwnerID, f.Name, f.location, in.CreatedBy, in.Waits).Scan(&f.CreatedAt)
	}
	return f, err
}

// Receive stores the content of a file from Begin. Nobody sees the file before Take. After an
// error, which Explain turns into an answer, nothing is left of it.
func (s *Store) Receive(ctx context.Context, f File, body io.Reader) (_ File, err error) {
	defer func() {
		if err != nil {
			s.Discard(ctx, f)
		}
	}()
	d, err := s.driver(f.location)
	if err != nil {
		return f, err
	}
	source := &source{r: body}
	content := bufio.NewReaderSize(source, 64<<10)
	start, _ := content.Peek(512) // the next read returns the error, if there is one
	if found := http.DetectContentType(start); IsImage(found) {
		f.ContentType = found
	}
	f.Size, err = d.put(ctx, f.content(), content)
	if source.err != nil {
		return f, source.err // the reason for whatever err says
	}
	if err != nil {
		return f, err
	}
	// It may be gone, when the workspace was deleted in the meantime.
	return f, s.in(ctx, f.WorkspaceID, func(tx pgx.Tx) error {
		found, err := tx.Exec(ctx, "UPDATE "+scopeOf(f.WorkspaceID).table+" SET state = 'stored', size = $2, content_type = $3 WHERE id = $1 AND state = 'pending'",
			f.ID, f.Size, f.ContentType)
		if err == nil && found.RowsAffected() == 0 {
			err = pgx.ErrNoRows
		}
		if err != nil || f.WorkspaceID == uuid.Nil {
			return err
		}
		return s.count(ctx, tx, f)
	})
}

// count adds a new file to the sum of its workspace. The lock on the sum comes after all others, here
// and in Remove.
func (s *Store) count(ctx context.Context, tx pgx.Tx, f File) error {
	if f.replaces {
		return quota.Add(ctx, tx, f.WorkspaceID, quota.Storage, f.Size)
	}
	held, err := s.Limits.Hold(ctx, tx, f.WorkspaceID, quota.Storage)
	if err != nil {
		return err
	}
	if err := quota.Add(ctx, tx, f.WorkspaceID, quota.Storage, f.Size); err != nil {
		return err
	}
	return held.Check(ctx)
}

// Discard deletes a file that its owner does not take after all. It works when ctx has ended, and
// has no error to return: the hourly job does what it cannot do.
func (s *Store) Discard(ctx context.Context, f File) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if err := s.in(ctx, f.WorkspaceID, func(tx pgx.Tx) error { return s.Remove(ctx, tx, f.WorkspaceID, f.ID) }); err != nil {
		slog.ErrorContext(ctx, "cannot delete a file that was not uploaded completely", "file_id", f.ID, "error", err)
	}
}

// Take makes stored files ready, in the transaction in which their owner remembers them. It returns
// only those that this person uploaded for this owner, in the order of ids.
func (s *Store) Take(ctx context.Context, tx pgx.Tx, from NewFile, ids ...uuid.UUID) ([]File, error) {
	sc := scopeOf(from.WorkspaceID)
	owner := "user_id = $2"
	args := []any{ids, from.OwnerID}
	if from.WorkspaceID != uuid.Nil {
		owner += " AND owner_type = $3 AND created_by = $4"
		owner = "owner_id" + owner[len("user_id"):]
		args = append(args, from.OwnerType, from.CreatedBy)
	}
	rows, err := tx.Query(ctx, "UPDATE "+sc.table+" SET state = 'ready' WHERE "+sc.where+" AND id = ANY ($1) AND state = 'stored' AND "+owner+
		" RETURNING "+fileColumns+sc.columns, args...)
	if err != nil {
		return nil, err
	}
	files, err := s.collect(rows, from.WorkspaceID)
	slices.SortFunc(files, func(a, b File) int { return slices.Index(ids, a.ID) - slices.Index(ids, b.ID) })
	return files, err
}

// Replace stores a small file that takes the place of another one, such as a new picture for the
// old one. begin and take run in transactions of the owner: begin checks that it may be
// uploaded, and take remembers the new file and returns the ID of the one from before, if any.
func (s *Store) Replace(ctx context.Context, in NewFile, content []byte, begin func(tx pgx.Tx) error, take func(tx pgx.Tx, f File) (before *uuid.UUID, err error)) (err error) {
	in.replaces = true
	var f File
	if err := s.in(ctx, in.WorkspaceID, func(tx pgx.Tx) (err error) {
		if err := begin(tx); err != nil {
			return err
		}
		f, err = s.Begin(ctx, tx, in)
		return err
	}); err != nil {
		return err
	}
	if f, err = s.Receive(ctx, f, bytes.NewReader(content)); err != nil {
		return Explain(ctx, err)
	}
	err = s.in(ctx, in.WorkspaceID, func(tx pgx.Tx) error {
		taken, err := s.Take(ctx, tx, in, f.ID)
		if err != nil {
			return err
		}
		if len(taken) == 0 {
			return httpapi.NotFound()
		}
		before, err := take(tx, f)
		if err != nil || before == nil {
			return err
		}
		return s.Remove(ctx, tx, in.WorkspaceID, *before)
	})
	if err != nil {
		s.Discard(ctx, f)
	}
	return err
}

// Get returns the files with these IDs that are ready, in the order of their IDs.
func (s *Store) Get(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, ids ...uuid.UUID) ([]File, error) {
	return s.find(ctx, tx, workspaceID, "state = 'ready' AND id = ANY ($1) ORDER BY id", ids)
}

// Waiting returns a file that is stored and that its owner has not taken yet.
func (s *Store) Waiting(ctx context.Context, tx pgx.Tx, workspaceID, id uuid.UUID) (File, bool, error) {
	files, err := s.find(ctx, tx, workspaceID, "state = 'stored' AND id = $1", id)
	if err != nil || len(files) == 0 {
		return File{}, false, err
	}
	return files[0], true, nil
}

func (s *Store) find(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, where string, args ...any) ([]File, error) {
	sc := scopeOf(workspaceID)
	rows, err := tx.Query(ctx, "SELECT "+fileColumns+sc.columns+" FROM "+sc.table+" WHERE "+sc.where+" AND "+where, args...)
	if err != nil {
		return nil, err
	}
	return s.collect(rows, workspaceID)
}

// Open returns the content of a file. The caller has checked that it may be read.
func (s *Store) Open(ctx context.Context, f File) (io.ReadSeekCloser, error) {
	d, err := s.driver(f.location)
	if err != nil {
		return nil, err
	}
	return d.open(ctx, f.content())
}

// Remove deletes files. They are gone when tx has ended, and their contents soon after. IDs
// without a file do no harm.
func (s *Store) Remove(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, ids ...uuid.UUID) error {
	if len(ids) == 0 {
		return nil
	}
	sc := scopeOf(workspaceID)
	rows, err := tx.Query(ctx, "DELETE FROM "+sc.table+" WHERE "+sc.where+" AND id = ANY ($1) RETURNING id, location, size", ids)
	if err != nil {
		return err
	}
	var id uuid.UUID
	var location string
	var size, removed int64
	contents := map[string][]string{}
	if _, err := pgx.ForEachRow(rows, []any{&id, &location, &size}, func() error {
		removed += size
		contents[location] = append(contents[location], File{ID: id, WorkspaceID: workspaceID}.content())
		return nil
	}); err != nil {
		return err
	}
	for location, names := range contents {
		if _, err := s.Jobs().InsertTx(ctx, tx, removeArgs{WorkspaceID: known(workspaceID), Location: location, Names: names}, nil); err != nil {
			return err
		}
	}
	if workspaceID == uuid.Nil || removed == 0 {
		return nil
	}
	return quota.Add(ctx, tx, workspaceID, quota.Storage, -removed)
}

// Release removes those of the files that no owner needs any more. Whoever had them has forgotten them in
// this transaction, but other things may have the same file, such as a text that somebody copied an image into.
func (s *Store) Release(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, ids ...uuid.UUID) error {
	if len(ids) == 0 {
		return nil
	}
	// Nobody else begins to need one of them from here on.
	files, err := s.find(ctx, tx, workspaceID, "id = ANY ($1) ORDER BY id FOR UPDATE", ids)
	if err != nil {
		return err
	}
	byType := map[string][]uuid.UUID{}
	for _, f := range files {
		byType[f.OwnerType] = append(byType[f.OwnerType], f.ID)
	}
	var unneeded []uuid.UUID
	for ownerType, ids := range byType {
		needed, err := s.Owners[ownerType](ctx, tx, workspaceID, ids)
		if err != nil {
			return err
		}
		for _, id := range ids {
			if !slices.Contains(needed, id) {
				unneeded = append(unneeded, id)
			}
		}
	}
	return s.Remove(ctx, tx, workspaceID, unneeded...)
}

func known(id uuid.UUID) *uuid.UUID {
	if id == uuid.Nil {
		return nil
	}
	return &id
}

// source tells an upload that broke off apart from a storage that fails.
type source struct {
	r   io.Reader
	err error
}

func (s *source) Read(p []byte) (int, error) {
	n, err := s.r.Read(p)
	if err != nil && err != io.EOF {
		// Without the wrapping, a connection that broke would look like the end of the file.
		s.err = &sourceError{err}
		return n, s.err
	}
	return n, err
}

type sourceError struct{ error }

// As finds the error of a body that is too large. There is no Unwrap on purpose, see source.
func (e *sourceError) As(target any) bool { return errors.As(e.error, target) }
