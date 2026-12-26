package readmodel

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/platform/export"
	"github.com/Moccilabs/pacetion/internal/platform/storage"
	"github.com/Moccilabs/pacetion/internal/readmodel/store"
	editorschema "github.com/Moccilabs/pacetion/packages/editor-schema"
)

// exportedPage is the JSON file of a page.
type exportedPage struct {
	ID            uuid.UUID       `json:"id"`
	ProjectID     uuid.UUID       `json:"project_id"`
	Project       string          `json:"project"`
	ParentID      *uuid.UUID      `json:"parent_id"`
	Title         string          `json:"title"`
	Author        string          `json:"author"`
	CreatedAt     time.Time       `json:"created_at"`
	EditedAt      time.Time       `json:"edited_at"`
	SchemaVersion int32           `json:"schema_version"`
	Blocks        json.RawMessage `json:"blocks"`
}

// pageRows writes every page that is not archived, from the copies in the database, so that an export
// works while the collab service is down.
func pageRows(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, write func(name string, at time.Time, content io.Reader) error) ([]string, error) {
	q := store.New(tx)
	pages, err := q.ListPagesToExport(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	names := pageNames{}
	for _, p := range pages {
		text, err := q.GetText(ctx, store.GetTextParams{WorkspaceID: workspaceID, ID: p.DocumentID})
		if err != nil {
			return nil, fmt.Errorf("page %s: %w", p.ID, err)
		}
		readable, err := pageInMarkdown(ctx, q, workspaceID, p.Title, text)
		if err != nil {
			return nil, fmt.Errorf("page %s: %w", p.ID, err)
		}
		var complete bytes.Buffer
		out := json.NewEncoder(&complete)
		out.SetEscapeHTML(false)
		out.SetIndent("", "  ")
		if err := out.Encode(exportedPage{
			ID: p.ID, ProjectID: p.ProjectID, Project: p.ProjectName, ParentID: p.ParentID, Title: p.Title, Author: p.AuthorName,
			CreatedAt: p.CreatedAt.UTC(), EditedAt: p.EditedAt.UTC(), SchemaVersion: p.SchemaVersion, Blocks: text,
		}); err != nil {
			return nil, fmt.Errorf("page %s: %w", p.ID, err)
		}
		name := names.of(export.Folder(p.Identifier), p.Title)
		if err := errors.Join(write(name+".md", p.EditedAt.UTC(), strings.NewReader(readable)), write(name+".json", p.EditedAt.UTC(), &complete)); err != nil {
			return nil, err
		}
	}
	return nil, nil
}

func pageInMarkdown(ctx context.Context, q *store.Queries, workspaceID uuid.UUID, title string, text []byte) (string, error) {
	var blocks []any
	if err := json.Unmarshal(text, &blocks); err != nil {
		return "", err
	}
	embeds := editorschema.EmbedsOf(blocks)
	people, items, files := map[uuid.UUID]string{}, map[uuid.UUID]string{}, map[uuid.UUID]string{}
	if len(embeds.Mentions) > 0 {
		var ids []uuid.UUID
		for _, m := range embeds.Mentions {
			ids = append(ids, m.UserID)
		}
		found, err := q.ListPersonNames(ctx, store.ListPersonNamesParams{WorkspaceID: workspaceID, Ids: ids})
		if err != nil {
			return "", err
		}
		for _, p := range found {
			people[p.ID] = p.Name
		}
	}
	if len(embeds.Items) > 0 {
		found, err := q.ListItemNames(ctx, store.ListItemNamesParams{WorkspaceID: workspaceID, Ids: embeds.Items})
		if err != nil {
			return "", err
		}
		for _, i := range found {
			items[i.ID] = fmt.Sprintf("%s-%d %s", i.Identifier, i.Number, i.Title)
		}
	}
	if len(embeds.Files) > 0 {
		found, err := q.ListFileNames(ctx, store.ListFileNamesParams{WorkspaceID: workspaceID, Ids: embeds.Files})
		if err != nil {
			return "", err
		}
		for _, f := range found {
			// Two folders up, from pages/<project>/.
			files[f.ID] = "../../" + (&url.URL{Path: storage.PathInExport(f.ID, f.Name)}).EscapedPath()
		}
	}
	or := func(names map[uuid.UUID]string, instead string) func(uuid.UUID) string {
		return func(id uuid.UUID) string {
			if name := names[id]; name != "" {
				return name
			}
			return instead
		}
	}
	return editorschema.Markdown(append([]any{map[string]any{
		"type": "heading", "props": map[string]any{"level": float64(1)}, "content": []any{map[string]any{"type": "text", "text": titleOf(title)}},
	}}, blocks...), editorschema.Names{Person: or(people, "Unknown person"), Item: or(items, "Deleted work item"), File: or(files, "")}), nil
}

func titleOf(title string) string {
	if title == "" {
		return untitled
	}
	return title
}

// pageNames has the names in use. Windows and macOS do not tell large letters from small ones.
type pageNames map[string]bool

// maxPageName leaves room for the folders that somebody unpacks an export into.
const maxPageName = 80

// of returns a name in the folder that no page has yet, without its ending.
func (n pageNames) of(folder, title string) string {
	// What stands after a slash is not the name of a file here.
	name := []rune(storage.NameInFolder(strings.NewReplacer("/", "-", `\`, "-").Replace(titleOf(title))))
	name = name[:min(len(name), maxPageName)]
	base := strings.TrimRight(string(name), ". ")
	for number, candidate := 2, base; ; number++ {
		if key := strings.ToLower(folder + "/" + candidate); !n[key] {
			n[key] = true
			return folder + "/" + candidate
		}
		candidate = fmt.Sprintf("%s (%d)", base, number)
	}
}
