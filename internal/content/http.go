package content

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"

	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
)

type authorBody struct {
	UserID uuid.UUID `json:"user_id"`
	Name   string    `json:"name"`
}

func person(id *uuid.UUID, name string) *authorBody {
	if id == nil {
		return nil
	}
	return &authorBody{UserID: *id, Name: name}
}

type pageProjectBody struct {
	ID         uuid.UUID  `json:"id"`
	Name       string     `json:"name"`
	Identifier string     `json:"identifier" example:"WEB"`
	ArchivedAt *time.Time `json:"archived_at,omitempty" doc:"Set while the project is archived. Then its pages can only be read."`
}

func (p place) body() pageProjectBody {
	body := pageProjectBody{ID: p.id, Name: p.name, Identifier: p.identifier}
	if p.archivedAt != nil {
		at := p.archivedAt.UTC()
		body.ArchivedAt = &at
	}
	return body
}

type pageBody struct {
	ID        uuid.UUID       `json:"id"`
	Title     string          `json:"title" doc:"Empty until somebody writes one. Clients then show Untitled."`
	Project   pageProjectBody `json:"project"`
	CanEdit   bool            `json:"can_edit" doc:"Whether you may change the title and the text."`
	Version   int32           `json:"version" doc:"Counts the changes of the title. Send it along when you change that."`
	CreatedAt time.Time       `json:"created_at"`
	CreatedBy *authorBody     `json:"created_by,omitempty" doc:"Missing when the account is gone."`
	EditedAt  time.Time       `json:"edited_at" doc:"The last change of the title or the text."`
	EditedBy  *authorBody     `json:"edited_by,omitempty" doc:"Missing when the account is gone."`
	ParentID  *uuid.UUID      `json:"parent_id,omitempty" doc:"The page that this one is below. Missing at the top of the project."`
	Favorite  bool            `json:"favorite" doc:"Whether you keep it at hand. Nobody else sees that."`
}

func toBody(p Page) pageBody {
	return pageBody{
		ID: p.ID, Title: p.Title, Project: p.place.body(), CanEdit: p.place.canEdit, Version: p.Version, CreatedAt: p.CreatedAt.UTC(),
		CreatedBy: person(p.CreatedBy, p.authorName), EditedAt: p.editedAt.UTC(), EditedBy: person(p.editedBy, p.editorName),
		ParentID: p.ParentID, Favorite: p.isFavorite,
	}
}

type pageOutput struct {
	Body pageBody
}

type listedPageBody struct {
	ID        uuid.UUID  `json:"id"`
	Title     string     `json:"title" doc:"Empty until somebody writes one."`
	CreatedAt time.Time  `json:"created_at"`
	ParentID  *uuid.UUID `json:"parent_id,omitempty" doc:"The page that this one is below. Missing at the top of the project."`
	Position  string     `json:"position" example:"a0" doc:"The order among the pages below the same one. Compare it byte by byte, and then the IDs."`
	Favorite  bool       `json:"favorite" doc:"Whether you keep it at hand. Nobody else sees that."`
}

type pageListBody struct {
	Project    pageProjectBody  `json:"project"`
	CanCreate  bool             `json:"can_create" doc:"Whether you may add pages."`
	Items      []listedPageBody `json:"items" nullable:"false" doc:"In the order in which they were made. parent_id and position say where they are, so load all of them for the tree."`
	Tree       int64            `json:"tree_version" doc:"Grows with every move. Send the one of the first page along when you move something."`
	Archived   int64            `json:"archived" doc:"How many pages can be restored, each with what is below it."`
	NextCursor string           `json:"next_cursor,omitempty" doc:"Missing on the last page."`
}

type pageListOutput struct {
	Body pageListBody
}

type listPagesInput struct {
	Slug    string `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Project string `path:"project" maxLength:"200" doc:"The ID of the project, or any identifier that it has or had."`
	Cursor  string `query:"cursor" maxLength:"2000" doc:"next_cursor of the previous page."`
	Limit   int    `query:"limit" minimum:"1" maximum:"100" default:"50"`
}

type createPageInput struct {
	Slug    string `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Project string `path:"project" maxLength:"200" doc:"The ID of the project, or any identifier that it has or had."`
	Body    struct {
		Title    string     `json:"title,omitempty" maxLength:"255" pattern:"^[^\\p{Cc}]*$" patternDescription:"text on one line"`
		ParentID *uuid.UUID `json:"parent_id,omitempty" doc:"The page that the new one is below. It comes after those that are there already."`
	}
}

type onePageInput struct {
	Slug string    `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Page uuid.UUID `path:"page"`
}

type changePageInput struct {
	Slug string    `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Page uuid.UUID `path:"page"`
	Body struct {
		Version int32  `json:"version" doc:"The version that the change is based on. If the title has changed since then, the answer is 409."`
		Title   string `json:"title" maxLength:"255" pattern:"^[^\\p{Cc}]*$" patternDescription:"text on one line" doc:"Can be empty."`
	}
}

type movePageInput struct {
	Slug string    `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Page uuid.UUID `path:"page"`
	Body struct {
		ParentID *uuid.UUID `json:"parent_id,omitempty" doc:"The page that this one goes below. Without it, it goes to the top of the project."`
		AfterID  *uuid.UUID `json:"after_id,omitempty" doc:"The page below the same one that it comes after. Without it, it goes to the end."`
		First    bool       `json:"first,omitempty" doc:"Puts it before all others there."`
		Tree     int64      `json:"tree_version" doc:"The one of list-pages that the move is based on."`
	}
}

type archivedPagesOutput struct {
	Body struct {
		Count int `json:"count" doc:"How many pages are archived now: this one and those below it."`
	}
}

// Register adds the operations. members is a group from workspace.Service.MemberGroup.
func (s *Service) Register(members huma.API) {
	tags := []string{"Pages"}
	const archived = "In an archived project the answer is 409 with the code `project_archived`."
	huma.Register(members, huma.Operation{
		OperationID: "list-pages", Method: http.MethodGet, Path: "/projects/{project}/pages", Tags: tags,
		Summary: "List the pages of a project", Description: "For everyone who sees the project, also while it is archived.",
		Errors: []int{http.StatusBadRequest, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *listPagesInput) (*pageListOutput, error) {
		after, err := httpapi.DecodeCursor(in.Cursor)
		if err != nil {
			return nil, err
		}
		found, err := s.list(ctx, httpapi.CurrentActor(ctx), in.Project, after, in.Limit)
		if err != nil {
			return nil, err
		}
		rows := found.rows
		body := pageListBody{Project: found.place.body(), CanCreate: found.place.canCreate, Tree: found.tree, Archived: found.archived}
		if len(rows) > in.Limit {
			rows = rows[:in.Limit]
			body.NextCursor = httpapi.EncodeCursor(rows[in.Limit-1].ID)
		}
		body.Items = make([]listedPageBody, len(rows))
		for n, row := range rows {
			body.Items[n] = listedPageBody{ID: row.ID, Title: row.Title, CreatedAt: row.CreatedAt.UTC(), ParentID: row.ParentID, Position: row.Rank, Favorite: row.IsFavorite}
		}
		return &pageListOutput{Body: body}, nil
	})

	huma.Register(members, huma.Operation{
		OperationID: "create-page", Method: http.MethodPost, Path: "/projects/{project}/pages", Tags: tags,
		Summary:       "Add a page",
		Description:   "For everyone who sees the project. The page has no text yet: open its document to write one. Pages can be 8 levels deep. " + archived,
		DefaultStatus: http.StatusCreated, Errors: []int{http.StatusForbidden, http.StatusConflict, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *createPageInput) (*pageOutput, error) {
		page, err := s.create(ctx, httpapi.CurrentActor(ctx), in.Project, in.Body.Title, in.Body.ParentID)
		if err != nil {
			return nil, err
		}
		return &pageOutput{Body: toBody(page)}, nil
	})

	huma.Register(members, huma.Operation{
		OperationID: "get-page", Method: http.MethodGet, Path: "/pages/{page}", Tags: tags,
		Summary: "Get a page", Description: "Its text is the document with the owner type `page` and the ID of the page.",
		Errors: []int{http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *onePageInput) (*pageOutput, error) {
		page, err := s.get(ctx, httpapi.CurrentActor(ctx), in.Page)
		if err != nil {
			return nil, err
		}
		return &pageOutput{Body: toBody(page)}, nil
	})

	huma.Register(members, huma.Operation{
		OperationID: "update-page", Method: http.MethodPatch, Path: "/pages/{page}", Tags: tags,
		Summary: "Change the title of a page",
		Description: "For everyone who sees the project. An outdated version gets 409 with the code `version_conflict`, unless the title is the same already; " +
			"`current` is the page as it is now. " + archived,
		Errors: []int{http.StatusForbidden, http.StatusConflict, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *changePageInput) (*pageOutput, error) {
		page, err := s.rename(ctx, httpapi.CurrentActor(ctx), in.Page, in.Body.Title, in.Body.Version)
		if err != nil {
			return nil, err
		}
		return &pageOutput{Body: toBody(page)}, nil
	})
	huma.Register(members, huma.Operation{
		OperationID: "move-page", Method: http.MethodPost, Path: "/pages/{page}/move", Tags: tags,
		Summary: "Move a page in its project",
		Description: "For everyone who sees the project. The pages below it go along. It cannot go below itself, below a page inside it, into another project or deeper than 8 levels: that is a 422. " +
			"If somebody else has moved it since `tree_version`, or something else so that it would now be inside itself, the answer is 409 with the code `version_conflict`; " +
			"with the code `place_gone`, the page at the new place is not there any more. " + archived,
		Errors: []int{http.StatusForbidden, http.StatusConflict, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *movePageInput) (*pageOutput, error) {
		page, err := s.move(ctx, httpapi.CurrentActor(ctx), in.Page, spot{Parent: in.Body.ParentID, After: in.Body.AfterID, First: in.Body.First, Tree: in.Body.Tree})
		if err != nil {
			return nil, err
		}
		return &pageOutput{Body: toBody(page)}, nil
	})

	huma.Register(members, huma.Operation{
		OperationID: "archive-page", Method: http.MethodPost, Path: "/pages/{page}/archive", Tags: tags,
		Summary: "Archive a page and everything below it",
		Description: "For everyone who sees the project. All these pages are out of reach at once, also for people who have one open. For 90 days, restore-page brings them back " +
			"together. After that they are deleted for good. " + archived,
		Errors: []int{http.StatusForbidden, http.StatusConflict, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *onePageInput) (*archivedPagesOutput, error) {
		count, err := s.archive(ctx, httpapi.CurrentActor(ctx), in.Page)
		if err != nil {
			return nil, err
		}
		out := &archivedPagesOutput{}
		out.Body.Count = count
		return out, nil
	})

	huma.Register(members, huma.Operation{
		OperationID: "restore-page", Method: http.MethodPost, Path: "/pages/{page}/restore", Tags: tags,
		Summary: "Bring an archived page back",
		Description: "For everyone who sees the project, and only for a page that somebody archived themselves: everything that was archived together with it comes back, too. " +
			"It goes to the top of the project when the page that it was below is gone or still archived. " + archived,
		Errors: []int{http.StatusForbidden, http.StatusConflict, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *onePageInput) (*pageOutput, error) {
		page, err := s.restore(ctx, httpapi.CurrentActor(ctx), in.Page)
		if err != nil {
			return nil, err
		}
		return &pageOutput{Body: toBody(page)}, nil
	})

	for _, favorite := range []bool{true, false} {
		op := huma.Operation{
			OperationID: "add-page-favorite", Method: http.MethodPut, Path: "/pages/{page}/favorite", Tags: tags,
			Summary: "Keep a page at hand", Description: "It stands on top of your own list. Nobody else sees that.",
			DefaultStatus: http.StatusNoContent, Errors: []int{http.StatusUnprocessableEntity},
		}
		if !favorite {
			op.OperationID, op.Method, op.Summary, op.Description = "remove-page-favorite", http.MethodDelete, "Stop keeping a page at hand", "It stays where it is in the project."
		}
		huma.Register(members, op, func(ctx context.Context, in *onePageInput) (*struct{}, error) {
			return nil, s.setFavorite(ctx, httpapi.CurrentActor(ctx), in.Page, favorite)
		})
	}

	huma.Register(members, huma.Operation{
		OperationID: "visit-page", Method: http.MethodPost, Path: "/pages/{page}/visit", Tags: tags,
		Summary: "Say that you have opened a page", Description: "list-docs has the pages that you opened last on top. Nobody else sees that. It is kept to the minute.",
		DefaultStatus: http.StatusNoContent, Errors: []int{http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *onePageInput) (*struct{}, error) {
		return nil, s.visit(ctx, httpapi.CurrentActor(ctx), in.Page)
	})

	s.registerFiles(members)
}
