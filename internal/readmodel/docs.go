package readmodel

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/readmodel/store"
)

// untitled is what a page without a title is called, as in the web app.
const untitled = "Untitled"

// maxRecent is how many pages stand above the list of all documents.
const maxRecent = 3

type listDocsInput struct {
	Slug   string `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Cursor string `query:"cursor" maxLength:"200" doc:"next_cursor of the previous page."`
	Limit  int    `query:"limit" minimum:"1" maximum:"100" default:"50"`
}

type docProjectBody struct {
	ID         uuid.UUID `json:"id"`
	Name       string    `json:"name"`
	Identifier string    `json:"identifier" example:"WEB"`
}

type docBody struct {
	ID       uuid.UUID      `json:"id"`
	Title    string         `json:"title" doc:"Empty until somebody writes one."`
	Project  docProjectBody `json:"project"`
	Author   *personBody    `json:"author,omitempty" doc:"Who created it. Missing when the account is gone."`
	EditedAt time.Time      `json:"edited_at" doc:"The last change of the title or the text."`
}

type recentDocBody struct {
	ID       uuid.UUID      `json:"id"`
	Title    string         `json:"title" doc:"Empty until somebody writes one."`
	Project  docProjectBody `json:"project"`
	OpenedAt time.Time      `json:"opened_at" doc:"To the minute."`
}

type docListBody struct {
	Recent     []recentDocBody `json:"recent" nullable:"false" doc:"What you opened last, the latest first. Nobody else sees that. Empty on all pages but the first."`
	Items      []docBody       `json:"items" nullable:"false"`
	Total      int64           `json:"total"`
	NextCursor string          `json:"next_cursor,omitempty" doc:"Missing on the last page."`
}

type docListOutput struct {
	Body docListBody
}

type listReferencesInput struct {
	Slug      string      `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	OwnerType string      `path:"owner_type" enum:"work_item,page" doc:"What the text belongs to."`
	OwnerID   uuid.UUID   `path:"owner_id" doc:"The ID of the work item or the page."`
	Users     []uuid.UUID `query:"user" maxItems:"100" doc:"The people that the text mentions."`
	Items     []uuid.UUID `query:"item" maxItems:"100" doc:"The work items that it has links to."`
}

type referredPersonBody struct {
	UserID    uuid.UUID `json:"user_id"`
	Name      string    `json:"name"`
	HasAccess bool      `json:"has_access" doc:"Whether they see the text now. If not, a mention of them is only words."`
}

type referredItemBody struct {
	WorkItemRefBody
	Assignee *personBody `json:"assignee,omitempty"`
	Archived bool        `json:"archived"`
}

type referencesBody struct {
	People []referredPersonBody `json:"people" nullable:"false" doc:"Those who are not in the workspace are missing, unless they were mentioned here before they left."`
	Items  []referredItemBody   `json:"items" nullable:"false" doc:"Those that you may not see are missing, and so are deleted ones: nobody can tell which it is."`
}

type referencesOutput struct {
	Body referencesBody
}

func (s *Service) registerDocs(members huma.API) {
	huma.Register(members, huma.Operation{
		OperationID: "list-docs", Method: http.MethodGet, Path: "/docs", Tags: []string{"Pages"},
		Summary: "List the pages of all projects", Description: "Of all projects that you may see, the latest change first. Archived pages and projects are missing.",
		Errors: []int{http.StatusBadRequest, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *listDocsInput) (*docListOutput, error) {
		body, err := s.listDocs(ctx, httpapi.CurrentActor(ctx), in)
		return &docListOutput{Body: body}, err
	})

	huma.Register(members, huma.Operation{
		OperationID: "list-references", Method: http.MethodGet, Path: "/documents/{owner_type}/{owner_id}/references", Tags: []string{"Documents"},
		Summary: "Name the people and work items in a text",
		Description: "A text only has the IDs of the people and work items in it. This says what they are called now, as far as you may know. " +
			"For everyone who sees what the text belongs to.",
		Errors: []int{http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *listReferencesInput) (*referencesOutput, error) {
		body, err := s.listReferences(ctx, httpapi.CurrentActor(ctx), in)
		return &referencesOutput{Body: body}, err
	})
}

func (s *Service) listDocs(ctx context.Context, actor authz.Actor, in *listDocsInput) (body docListBody, err error) {
	const sort = "docs"
	before, err := parsePosition(in.Cursor, sort)
	if err != nil {
		return body, err
	}
	scope := authz.Scope(actor, authz.ProjectView)
	projects := filled(scope.Projects)
	body.Recent, body.Items = []recentDocBody{}, []docBody{}
	err = s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		q := store.New(tx)
		if in.Cursor == "" {
			recent, err := q.ListRecentDocs(ctx, store.ListRecentDocsParams{WorkspaceID: actor.WorkspaceID, UserID: actor.UserID, AllProjects: scope.All, Projects: projects, MaxRows: maxRecent})
			if err != nil {
				return err
			}
			for _, row := range recent {
				body.Recent = append(body.Recent, recentDocBody{ID: row.ID, Title: row.Title, Project: docProjectBody{ID: row.ProjectID, Name: row.ProjectName, Identifier: row.Identifier}, OpenedAt: row.OpenedAt.UTC()})
			}
		}
		if body.Total, err = q.CountDocs(ctx, store.CountDocsParams{WorkspaceID: actor.WorkspaceID, AllProjects: scope.All, Projects: projects}); err != nil {
			return err
		}
		rows, err := q.ListDocs(ctx, store.ListDocsParams{
			WorkspaceID: actor.WorkspaceID, AllProjects: scope.All, Projects: projects, HasCursor: in.Cursor != "", BeforeTime: time.UnixMicro(before.Number), BeforeID: before.ID, MaxRows: int32(in.Limit + 1),
		})
		if err != nil {
			return err
		}
		if len(rows) > in.Limit {
			rows = rows[:in.Limit]
			last := rows[in.Limit-1]
			if body.NextCursor, err = (position{Sort: sort, Number: last.EditedAt.UnixMicro(), ID: last.ID}).cursor(); err != nil {
				return err
			}
		}
		for _, row := range rows {
			doc := docBody{ID: row.ID, Title: row.Title, Project: docProjectBody{ID: row.ProjectID, Name: row.ProjectName, Identifier: row.Identifier}, EditedAt: row.EditedAt.UTC()}
			if row.CreatedBy != nil {
				doc.Author = &personBody{UserID: *row.CreatedBy, Name: row.AuthorName}
			}
			body.Items = append(body.Items, doc)
		}
		return nil
	})
	return body, err
}

func (s *Service) listReferences(ctx context.Context, actor authz.Actor, in *listReferencesInput) (body referencesBody, err error) {
	scope := authz.Scope(actor, authz.ProjectView)
	projects := filled(scope.Projects)
	body.People, body.Items = []referredPersonBody{}, []referredItemBody{}
	err = s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		q := store.New(tx)
		projectID, err := q.FindTextOwner(ctx, store.FindTextOwnerParams{
			WorkspaceID: actor.WorkspaceID, OwnerType: in.OwnerType, OwnerID: in.OwnerID, AllProjects: scope.All, Projects: projects, UserID: actor.UserID,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return httpapi.NotFound()
		}
		if err != nil {
			return err
		}
		people, err := q.ListReferredPeople(ctx, store.ListReferredPeopleParams{
			WorkspaceID: actor.WorkspaceID, ProjectID: projectID, OwnerID: in.OwnerID, Ids: filled(in.Users),
			AllRoles: authz.RolesWith(authz.ProjectView), OpenRoles: authz.RolesWith(authz.ProjectViewOpen),
		})
		if err != nil {
			return err
		}
		for _, row := range people {
			body.People = append(body.People, referredPersonBody{UserID: row.ID, Name: row.Name, HasAccess: row.HasAccess})
		}
		items, err := q.ListReferredItems(ctx, store.ListReferredItemsParams{WorkspaceID: actor.WorkspaceID, Ids: filled(in.Items), AllProjects: scope.All, Projects: projects})
		if err != nil {
			return err
		}
		for _, row := range items {
			item := referredItemBody{Archived: row.ArchivedAt != nil, WorkItemRefBody: WorkItemRefBody{
				ID: row.ID, Code: code(row.Identifier, row.Number), Title: row.Title, StatusName: row.StatusName, StatusColor: row.StatusColor, StatusCategory: row.StatusCategory,
			}}
			if row.AssigneeID != nil {
				item.Assignee = &personBody{UserID: *row.AssigneeID, Name: row.AssigneeName}
			}
			body.Items = append(body.Items, item)
		}
		return nil
	})
	return body, err
}
