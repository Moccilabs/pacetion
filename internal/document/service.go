package document

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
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
	// maxSharedBytes is the same for the copy of a text that people edit together. The collab
	// service limits their state to 10 MB.
	maxSharedBytes = 40 << 20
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

// Shared is a module that has documents which people edit together. It decides who may see and
// change them.
type Shared interface {
	// TextAccess returns the project of the thing with this ID and whether the actor may change
	// its text at this moment, or a 404 if they may not see it.
	TextAccess(ctx context.Context, tx pgx.Tx, actor authz.Actor, id uuid.UUID) (projectID uuid.UUID, write bool, err error)
	// TextProject returns the project of the thing with this ID, whoever asks.
	TextProject(ctx context.Context, tx pgx.Tx, workspaceID, id uuid.UUID) (projectID uuid.UUID, err error)
	// TextKept is called with every new copy of the text. embeds are the people, work items and files in
	// it, and by lists who has typed since the last copy, the latest at the end.
	TextKept(ctx context.Context, tx pgx.Tx, workspaceID, id uuid.UUID, by []uuid.UUID, embeds editorschema.Embeds) error
}

// Users is what this module needs to know about accounts.
type Users interface {
	Names(ctx context.Context, tx pgx.Tx, ids []uuid.UUID) (map[uuid.UUID]string, error)
}

// Parts are what the service works with. The keys of Owners and Shared are the values of owner_type.
type Parts struct {
	Users  Users
	Owners map[string]Owner
	Shared map[string]Shared
	// Access says what somebody may do at this moment, for connections that outlive a request.
	Access Access
	// Collab is where the collab service is, and nil in an installation without it. Then nobody
	// can change what is edited together.
	Collab *url.URL
	// Secret is what both services know, and what the tokens of browsers are signed with.
	Secret string
	Log    *slog.Logger
}

// Service reads and saves documents.
type Service struct {
	db     *tenancy.DB
	events *event.Publisher
	users  Users
	owners map[string]Owner
	shared map[string]Shared
	access Access
	collab *collab // nil without the service
	log    *slog.Logger
}

// New returns the service.
func New(db *tenancy.DB, jobs *river.Client[pgx.Tx], parts Parts) (*Service, error) {
	s := &Service{db: db, events: event.NewPublisher(jobs), users: parts.Users, owners: parts.Owners, shared: parts.Shared, access: parts.Access, log: parts.Log}
	if parts.Collab == nil || parts.Secret == "" {
		return s, nil
	}
	var err error
	s.collab, err = newCollab(parts.Collab, parts.Secret)
	return s, err
}

var (
	errOutdated = httpapi.NewProblem(http.StatusConflict, "editor_outdated",
		"Pacetion has been updated since this page was opened. Copy your text and reload the page.")
	errConflict = httpapi.NewProblem(http.StatusConflict, "version_conflict",
		"Someone else has saved this text in the meantime. Look at the latest version and try again.")
	errNewer   = &huma.ErrorDetail{Location: "body.schema_version", Message: "this server does not know the version yet"}
	errBlocks  = &huma.ErrorDetail{Location: "body.content", Message: "the text has a block, a style or a link that is not allowed"}
	errDepth   = &huma.ErrorDetail{Location: "body.content", Message: "the text has too many blocks inside each other"}
	errSize    = &huma.ErrorDetail{Location: "body.content", Message: "the text is larger than 1 MB"}
	errHistory = &huma.ErrorDetail{Location: "body.content", Message: "the page with all its earlier changes would be larger than 10 MB"}
)

func invalid(problem error) error {
	return huma.Error422UnprocessableEntity("This text cannot be saved.", problem)
}

// row is a document without what only the collab service needs. The queries that return one have
// the same columns.
type row = store.GetDocumentRow

// Document is a formatted text. The version of one that nobody has written yet is 0.
type Document struct {
	row
	EditorName string // of whoever saved it last
}

func (s *Service) owner(ownerType string) (Owner, error) {
	owner, ok := s.owners[ownerType]
	if !ok {
		return nil, httpapi.NotFound()
	}
	return owner, nil
}

func (s *Service) view(ctx context.Context, tx pgx.Tx, stored row) (Document, error) {
	d := Document{row: stored}
	if stored.UpdatedBy == nil {
		return d, nil
	}
	names, err := s.users.Names(ctx, tx, []uuid.UUID{*stored.UpdatedBy})
	d.EditorName = names[*stored.UpdatedBy]
	return d, err
}

func empty() row {
	return row{Content: []byte("[]"), SchemaVersion: int32(editorschema.Version())}
}

// see returns nothing if the actor may see what the text belongs to, and a 404 otherwise.
func (s *Service) see(ctx context.Context, tx pgx.Tx, actor authz.Actor, ownerType string, ownerID uuid.UUID) error {
	if shared, ok := s.shared[ownerType]; ok {
		_, _, err := shared.TextAccess(ctx, tx, actor, ownerID)
		return err
	}
	owner, err := s.owner(ownerType)
	if err == nil {
		_, err = owner.ViewText(ctx, tx, actor, ownerID)
	}
	return err
}

func (s *Service) get(ctx context.Context, actor authz.Actor, ownerType string, ownerID uuid.UUID) (d Document, err error) {
	err = s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		if err := s.see(ctx, tx, actor, ownerType, ownerID); err != nil {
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
func (in input) check() (encoded []byte, plain string, err error) { return in.checkUpTo(maxBytes) }

func (in input) checkUpTo(size int) (encoded []byte, plain string, err error) {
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
	if buffer.Len() > size {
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

// plainText returns the text of valid blocks with one line for each of them. Every row of a table
// is a line, with tabs between the cells.
func plainText(blocks []any) string {
	var lines []string
	var read func(blocks []any)
	read = func(blocks []any) {
		for _, block := range blocks {
			fields := block.(map[string]any)
			var line strings.Builder
			switch content := fields["content"].(type) {
			case []any:
				writeTexts(&line, content)
			case map[string]any: // a table
				for n, row := range content["rows"].([]any) {
					if n > 0 {
						line.WriteByte('\n')
					}
					for m, cell := range row.(map[string]any)["cells"].([]any) {
						if m > 0 {
							line.WriteByte('\t')
						}
						writeTexts(&line, cell.(map[string]any)["content"].([]any))
					}
				}
			}
			lines = append(lines, line.String())
			read(fields["children"].([]any))
		}
	}
	read(blocks)
	return strings.Join(lines, "\n")
}

func writeTexts(line *strings.Builder, inlines []any) {
	for _, inline := range inlines {
		part := inline.(map[string]any)
		if text, ok := part["text"].(string); ok {
			line.WriteString(text)
		} else if content, ok := part["content"].([]any); ok {
			writeTexts(line, content) // a link
		}
		// People and work items have no words of their own: who reads the text may not know them.
	}
}

// save replaces the whole text. The answer is a 409 when someone else has saved it since the
// version that the actor started from (INV-5).
func (s *Service) save(ctx context.Context, actor authz.Actor, ownerType string, ownerID uuid.UUID, in input) (d Document, err error) {
	if shared, ok := s.shared[ownerType]; ok {
		return s.replace(ctx, actor, shared, ownerType, ownerID, in)
	}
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
		locked, err := q.LockDocument(ctx, store.LockDocumentParams{WorkspaceID: actor.WorkspaceID, OwnerType: ownerType, OwnerID: ownerID})
		stored := row(locked)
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
			return conflict(current)
		}
		saved, err := s.store(ctx, tx, q, actor, owner, stored, store.CreateDocumentParams{
			WorkspaceID: actor.WorkspaceID, OwnerType: ownerType, OwnerID: ownerID,
			Blocks: encoded, PlainText: plain, SchemaVersion: in.SchemaVersion, UpdatedBy: &actor.UserID,
		})
		if err != nil {
			return err
		}
		if d, err = s.view(ctx, tx, saved); err != nil {
			return err
		}
		return s.events.Publish(ctx, tx, event.Event{
			WorkspaceID: actor.WorkspaceID, ProjectID: projectID, Type: event.DocumentUpdated, ActorID: actor.UserID, SubjectType: ownerType, SubjectID: ownerID,
			Changes: map[string]event.Change{"document_id": {New: saved.ID}, "document_version": {Old: stored.Version, New: saved.Version}},
		})
	})
	return d, err
}

// conflict says that somebody else has saved the text, and what it is now.
func conflict(current Document) error {
	problem := *errConflict
	problem.Current = toBody(current)
	return &problem
}

func (s *Service) store(ctx context.Context, tx pgx.Tx, q *store.Queries, actor authz.Actor, owner Owner, stored row, next store.CreateDocumentParams) (row, error) {
	if stored.Version > 0 {
		updated, err := q.UpdateDocument(ctx, store.UpdateDocumentParams{
			WorkspaceID: actor.WorkspaceID, ID: stored.ID, Blocks: next.Blocks, PlainText: next.PlainText, SchemaVersion: next.SchemaVersion, UpdatedBy: next.UpdatedBy,
		})
		return row(updated), err
	}
	var err error
	if next.ID, err = uuid.NewV7(); err != nil {
		return stored, err
	}
	created, err := q.CreateDocument(ctx, next)
	if err != nil {
		return stored, err
	}
	return row(created), owner.AttachText(ctx, tx, actor.WorkspaceID, next.OwnerID, created.ID)
}

func sameBlocks(stored []byte, blocks []any) (bool, error) {
	var decoded []any
	err := json.Unmarshal(stored, &decoded)
	return len(decoded) == len(blocks) && (len(blocks) == 0 || reflect.DeepEqual(decoded, blocks)), err
}
