// Package document owns the formatted texts of other things: the descriptions of work items, and
// pages. They are BlockNote blocks (AD-6), of the kinds in packages/editor-schema. People edit them
// together: the collab service keeps what they type and reaches this module through the internal API,
// and never the database. Every change of a text that is there already goes through that service. This
// module only writes what editing starts from, once, when the thing is made.
package document

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/document/store"
	editorschema "github.com/Moccilabs/pacetion/packages/editor-schema"
)

// Texts creates and deletes documents for other modules, inside their transactions.
type Texts struct{}

// block is the part of a BlockNote block that a paragraph uses, with the editor's defaults.
type block struct {
	ID       uuid.UUID         `json:"id"`
	Type     string            `json:"type"`
	Props    map[string]string `json:"props"`
	Content  []inline          `json:"content"`
	Children []block           `json:"children"`
}

type inline struct {
	Type   string          `json:"type"`
	Text   string          `json:"text"`
	Styles map[string]bool `json:"styles"`
}

// paragraphs turns every line into a paragraph.
func paragraphs(text string) ([]block, error) {
	lines := strings.Split(text, "\n")
	blocks := make([]block, len(lines))
	for n, line := range lines {
		id, err := uuid.NewV7()
		if err != nil {
			return nil, err
		}
		blocks[n] = block{
			ID: id, Type: "paragraph", Content: []inline{}, Children: []block{},
			Props: map[string]string{"textColor": "default", "backgroundColor": "default", "textAlignment": "left"},
		}
		if line != "" {
			blocks[n].Content = append(blocks[n].Content, inline{Type: "text", Text: line, Styles: map[string]bool{}})
		}
	}
	return blocks, nil
}

// CreatePlain stores a text without formatting and returns the ID of its document.
func (Texts) CreatePlain(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, ownerType string, ownerID uuid.UUID, text string) (uuid.UUID, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return uuid.Nil, err
	}
	blocks, err := paragraphs(text)
	if err != nil {
		return uuid.Nil, err
	}
	encoded, err := json.Marshal(blocks)
	if err != nil {
		return uuid.Nil, err
	}
	_, err = store.New(tx).CreateDocument(ctx, store.CreateDocumentParams{
		ID: id, WorkspaceID: workspaceID, OwnerType: ownerType, OwnerID: ownerID, Blocks: encoded, PlainText: text, SchemaVersion: int32(editorschema.Version()),
	})
	return id, err
}

// CreateEmpty stores a text without any words and returns the ID of its document.
func (Texts) CreateEmpty(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, ownerType string, ownerID uuid.UUID) (uuid.UUID, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return uuid.Nil, err
	}
	_, err = store.New(tx).CreateDocument(ctx, store.CreateDocumentParams{
		ID: id, WorkspaceID: workspaceID, OwnerType: ownerType, OwnerID: ownerID, Blocks: []byte("[]"), SchemaVersion: int32(editorschema.Version()),
	})
	return id, err
}

// LastEdit says who changed a text last, and when. by is nil until somebody has.
func (Texts) LastEdit(ctx context.Context, tx pgx.Tx, workspaceID, id uuid.UUID) (at time.Time, by *uuid.UUID, err error) {
	row, err := store.New(tx).GetEdit(ctx, store.GetEditParams{WorkspaceID: workspaceID, ID: id})
	return row.UpdatedAt, row.UpdatedBy, err
}

// Delete deletes the documents of owners that are deleted for good.
func (Texts) Delete(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, ownerType string, ownerIDs []uuid.UUID) error {
	return store.New(tx).DeleteDocuments(ctx, store.DeleteDocumentsParams{WorkspaceID: workspaceID, OwnerType: ownerType, OwnerIds: ownerIDs})
}
