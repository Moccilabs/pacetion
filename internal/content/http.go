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
}

func toBody(p Page) pageBody {
	return pageBody{
		ID: p.ID, Title: p.Title, Project: p.place.body(), CanEdit: p.place.canEdit, Version: p.Version, CreatedAt: p.CreatedAt.UTC(),
		CreatedBy: person(p.CreatedBy, p.authorName), EditedAt: p.editedAt.UTC(), EditedBy: person(p.editedBy, p.editorName),
	}
}

type pageOutput struct {
	Body pageBody
}

type listedPageBody struct {
	ID        uuid.UUID `json:"id"`
	Title     string    `json:"title" doc:"Empty until somebody writes one."`
	CreatedAt time.Time `json:"created_at"`
}

type pageListBody struct {
	Project    pageProjectBody  `json:"project"`
	CanCreate  bool             `json:"can_create" doc:"Whether you may add pages."`
	Items      []listedPageBody `json:"items" nullable:"false" doc:"In the order in which they were made."`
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
		Title string `json:"title,omitempty" maxLength:"255" pattern:"^[^\\p{Cc}]*$" patternDescription:"text on one line"`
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
		where, rows, err := s.list(ctx, httpapi.CurrentActor(ctx), in.Project, after, in.Limit)
		if err != nil {
			return nil, err
		}
		body := pageListBody{Project: where.body(), CanCreate: where.canCreate}
		if len(rows) > in.Limit {
			rows = rows[:in.Limit]
			body.NextCursor = httpapi.EncodeCursor(rows[in.Limit-1].ID)
		}
		body.Items = make([]listedPageBody, len(rows))
		for n, row := range rows {
			body.Items[n] = listedPageBody{ID: row.ID, Title: row.Title, CreatedAt: row.CreatedAt.UTC()}
		}
		return &pageListOutput{Body: body}, nil
	})

	huma.Register(members, huma.Operation{
		OperationID: "create-page", Method: http.MethodPost, Path: "/projects/{project}/pages", Tags: tags,
		Summary:       "Add a page",
		Description:   "For everyone who sees the project. The page has no text yet: open its document to write one. " + archived,
		DefaultStatus: http.StatusCreated, Errors: []int{http.StatusForbidden, http.StatusConflict, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *createPageInput) (*pageOutput, error) {
		page, err := s.create(ctx, httpapi.CurrentActor(ctx), in.Project, in.Body.Title)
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
}
