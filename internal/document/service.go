package document

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/Moccilabs/pacetion/internal/document/store"
	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/event"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/platform/tenancy"
	editorschema "github.com/Moccilabs/pacetion/packages/editor-schema"
)

const (
	// maxBytes is how large the blocks may get as JSON.
	maxBytes = 1 << 20
	// maxDepth is how deep blocks may be inside each other. Nobody writes that, and the page
	// that shows the text goes through all of them.
	maxDepth = 50
)

// Owner is a module that has documents. It decides who may read and change them.
type Owner interface {
	// ViewText returns the project of the thing with this ID, or a 404 if the actor may not see it.
	ViewText(ctx context.Context, tx pgx.Tx, actor authz.Actor, id uuid.UUID) (projectID uuid.UUID, err error)
	// HoldText does the same for a change. Nobody else changes the text of the same thing
	// until the transaction ends.
	HoldText(ctx context.Context, tx pgx.Tx, actor authz.Actor, id uuid.UUID) (projectID uuid.UUID, err error)
	// AttachText stores the ID of the first document.
	AttachText(ctx context.Context, tx pgx.Tx, workspaceID, id, documentID uuid.UUID) error
}

// Users is what this module needs to know about accounts.
type Users interface {
	Names(ctx context.Context, tx pgx.Tx, ids []uuid.UUID) (map[uuid.UUID]string, error)
}

// Service reads and saves documents.
type Service struct {
	db     *tenancy.DB
	events *event.Publisher
	users  Users
	owners map[string]Owner
}

// New returns the service. The keys of owners are the values of owner_type.
func New(db *tenancy.DB, jobs *river.Client[pgx.Tx], users Users, owners map[string]Owner) *Service {
	return &Service{db: db, events: event.NewPublisher(jobs), users: users, owners: owners}
}

var (
	errOutdated = httpapi.NewProblem(http.StatusConflict, "editor_outdated",
		"Pacetion has been updated since this page was opened. Copy your text and reload the page.")
	errConflict = httpapi.NewProblem(http.StatusConflict, "version_conflict",
		"Someone else has saved this text in the meantime. Look at the latest version and try again.")
	errNewer  = &huma.ErrorDetail{Location: "body.schema_version", Message: "this server does not know the version yet"}
	errBlocks = &huma.ErrorDetail{Location: "body.content", Message: "the text has a block, a style or a link that is not allowed"}
	errDepth  = &huma.ErrorDetail{Location: "body.content", Message: "the text has too many blocks inside each other"}
	errSize   = &huma.ErrorDetail{Location: "body.content", Message: "the text is larger than 1 MB"}
)

func invalid(problem error) error {
	return huma.Error422UnprocessableEntity("This text cannot be saved.", problem)
}

// Document is a formatted text. The version of one that nobody has written yet is 0.
type Document struct {
	store.Document
	EditorName string // of whoever saved it last
}

func (s *Service) owner(ownerType string) (Owner, error) {
	owner, ok := s.owners[ownerType]
	if !ok {
		return nil, httpapi.NotFound()
	}
	return owner, nil
}

func (s *Service) view(ctx context.Context, tx pgx.Tx, row store.Document) (Document, error) {
	d := Document{Document: row}
	if row.UpdatedBy == nil {
		return d, nil
	}
	names, err := s.users.Names(ctx, tx, []uuid.UUID{*row.UpdatedBy})
	d.EditorName = names[*row.UpdatedBy]
	return d, err
}

func empty() store.Document {
	return store.Document{Content: []byte("[]"), SchemaVersion: int32(editorschema.Version())}
}

func (s *Service) get(ctx context.Context, actor authz.Actor, ownerType string, ownerID uuid.UUID) (d Document, err error) {
	owner, err := s.owner(ownerType)
	if err != nil {
		return d, err
	}
	err = s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		if _, err := owner.ViewText(ctx, tx, actor, ownerID); err != nil {
			return err
		}
		row, err := store.New(tx).GetDocument(ctx, store.GetDocumentParams{WorkspaceID: actor.WorkspaceID, OwnerType: ownerType, OwnerID: ownerID})
		if errors.Is(err, pgx.ErrNoRows) {
			row, err = empty(), nil
		}
		if err != nil {
			return err
		}
		d, err = s.view(ctx, tx, row)
		return err
	})
	return d, err
}

// input is a text that someone wants to save.
type input struct {
	Version       int32 // the one that the actor started from
	SchemaVersion int32
	Blocks        []any
}

// check returns the blocks as JSON and as plain text, or says why they cannot be saved.
func (in input) check() (encoded []byte, plain string, err error) {
	switch version := int32(editorschema.Version()); {
	case in.SchemaVersion < version:
		return nil, "", errOutdated // an old page would drop the blocks that it does not know (AD-14)
	case in.SchemaVersion > version:
		return nil, "", invalid(errNewer)
	}
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false) // it would make every < count as six bytes
	if err := encoder.Encode(in.Blocks); err != nil {
		return nil, "", err
	}
	if buffer.Len() > maxBytes {
		return nil, "", invalid(errSize)
	}
	if deeper(in.Blocks, maxDepth) {
		return nil, "", invalid(errDepth)
	}
	if editorschema.Validate(in.Blocks) != nil {
		return nil, "", invalid(errBlocks)
	}
	return buffer.Bytes(), plainText(in.Blocks), nil
}

// deeper reports whether blocks are inside each other on more than so many levels.
func deeper(blocks any, levels int) bool {
	list, _ := blocks.([]any)
	for _, block := range list {
		if fields, ok := block.(map[string]any); ok && (levels == 0 || deeper(fields["children"], levels-1)) {
			return true
		}
	}
	return false
}

// plainText returns the text of valid blocks with one line for each of them.
func plainText(blocks []any) string {
	var lines []string
	var read func(blocks []any)
	read = func(blocks []any) {
		for _, block := range blocks {
			fields := block.(map[string]any)
			var line strings.Builder
			for _, inline := range fields["content"].([]any) {
				writeText(&line, inline.(map[string]any))
			}
			lines = append(lines, line.String())
			read(fields["children"].([]any))
		}
	}
	read(blocks)
	return strings.Join(lines, "\n")
}

func writeText(line *strings.Builder, inline map[string]any) {
	if text, ok := inline["text"].(string); ok {
		line.WriteString(text)
		return
	}
	for _, part := range inline["content"].([]any) { // a link
		writeText(line, part.(map[string]any))
	}
}

// save replaces the whole text. The answer is a 409 when someone else has saved it since the
// version that the actor started from (INV-5).
func (s *Service) save(ctx context.Context, actor authz.Actor, ownerType string, ownerID uuid.UUID, in input) (d Document, err error) {
	owner, err := s.owner(ownerType)
	if err != nil {
		return d, err
	}
	encoded, plain, err := in.check()
	if err != nil {
		return d, err
	}
	err = s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		q := store.New(tx)
		projectID, err := owner.HoldText(ctx, tx, actor, ownerID)
		if err != nil {
			return err
		}
		stored, err := q.LockDocument(ctx, store.LockDocumentParams{WorkspaceID: actor.WorkspaceID, OwnerType: ownerType, OwnerID: ownerID})
		if errors.Is(err, pgx.ErrNoRows) {
			stored, err = empty(), nil
		}
		if err != nil {
			return err
		}
		if same, err := sameBlocks(stored.Content, in.Blocks); err != nil || same {
			if err == nil {
				d, err = s.view(ctx, tx, stored)
			}
			return err
		}
		if stored.Version != in.Version {
			current, err := s.view(ctx, tx, stored)
			if err != nil {
				return err
			}
			problem := *errConflict
			problem.Current = toBody(current)
			return &problem
		}
		row, err := s.store(ctx, tx, q, actor, owner, stored, store.CreateDocumentParams{
			WorkspaceID: actor.WorkspaceID, OwnerType: ownerType, OwnerID: ownerID,
			Blocks: encoded, PlainText: plain, SchemaVersion: in.SchemaVersion, UpdatedBy: &actor.UserID,
		})
		if err != nil {
			return err
		}
		if d, err = s.view(ctx, tx, row); err != nil {
			return err
		}
		return s.events.Publish(ctx, tx, event.Event{
			WorkspaceID: actor.WorkspaceID, ProjectID: projectID, Type: event.DocumentUpdated, ActorID: actor.UserID, SubjectType: ownerType, SubjectID: ownerID,
			Changes: map[string]event.Change{"document_id": {New: row.ID}, "document_version": {Old: stored.Version, New: row.Version}},
		})
	})
	return d, err
}

func (s *Service) store(ctx context.Context, tx pgx.Tx, q *store.Queries, actor authz.Actor, owner Owner, stored store.Document, next store.CreateDocumentParams) (store.Document, error) {
	if stored.Version > 0 {
		return q.UpdateDocument(ctx, store.UpdateDocumentParams{
			WorkspaceID: actor.WorkspaceID, ID: stored.ID, Blocks: next.Blocks, PlainText: next.PlainText, SchemaVersion: next.SchemaVersion, UpdatedBy: next.UpdatedBy,
		})
	}
	var err error
	if next.ID, err = uuid.NewV7(); err != nil {
		return stored, err
	}
	row, err := q.CreateDocument(ctx, next)
	if err != nil {
		return stored, err
	}
	return row, owner.AttachText(ctx, tx, actor.WorkspaceID, next.OwnerID, row.ID)
}

func sameBlocks(stored []byte, blocks []any) (bool, error) {
	var decoded []any
	err := json.Unmarshal(stored, &decoded)
	return len(decoded) == len(blocks) && (len(blocks) == 0 || reflect.DeepEqual(decoded, blocks)), err
}
