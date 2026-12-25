package readmodel

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/readmodel/store"
)

// PeopleOf returns the names and email addresses of everyone who sees a project, for other
// modules inside their transactions.
func (*Service) PeopleOf(ctx context.Context, tx pgx.Tx, workspaceID, projectID uuid.UUID) (names, emails map[uuid.UUID]string, err error) {
	rows, err := store.New(tx).ListPeopleWithEmail(ctx, store.ListPeopleWithEmailParams{
		WorkspaceID: workspaceID, ProjectID: projectID, AllRoles: authz.RolesWith(authz.ProjectView), OpenRoles: authz.RolesWith(authz.ProjectViewOpen),
	})
	names, emails = make(map[uuid.UUID]string, len(rows)), make(map[uuid.UUID]string, len(rows))
	for _, row := range rows {
		names[row.ID], emails[row.ID] = row.Name, row.Email
	}
	return names, emails, err
}

type listImportsInput struct {
	Slug   string `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Cursor string `query:"cursor" maxLength:"100" doc:"next_cursor of the previous page."`
	Limit  int    `query:"limit" minimum:"1" maximum:"100" default:"50"`
}

type listedImportProject struct {
	ID         uuid.UUID `json:"id"`
	Name       string    `json:"name"`
	Identifier string    `json:"identifier" example:"WEB"`
}

type listedImportBody struct {
	ID           uuid.UUID           `json:"id"`
	Project      listedImportProject `json:"project"`
	FileName     string              `json:"file_name"`
	State        string              `json:"state" enum:"running,completed,failed"`
	RowCount     int32               `json:"row_count"`
	CreatedCount int32               `json:"created_count" doc:"How many work items it created."`
	LeftOutCount int32               `json:"left_out_count" doc:"How many rows did not become work items."`
	StartedAt    time.Time           `json:"started_at"`
	StartedBy    *personBody         `json:"started_by,omitempty" doc:"Missing when the account is gone."`
	FinishedAt   *time.Time          `json:"finished_at,omitempty" doc:"Missing while it runs."`
}

type importListBody struct {
	Items      []listedImportBody `json:"items" nullable:"false"`
	NextCursor string             `json:"next_cursor,omitempty" doc:"Missing on the last page."`
}

type importListOutput struct {
	Body importListBody
}

func (s *Service) registerImports(members huma.API) {
	huma.Register(members, huma.Operation{
		OperationID: "list-imports", Method: http.MethodGet, Path: "/imports", Tags: []string{"Imports"},
		Summary: "List earlier imports", Description: "Those of the projects that the signed-in user may manage, the last one that was started first. Drafts are not in the list.",
		Errors: []int{http.StatusBadRequest, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *listImportsInput) (*importListOutput, error) {
		body, err := s.listImports(ctx, httpapi.CurrentActor(ctx), in)
		return &importListOutput{Body: body}, err
	})
}

func (s *Service) listImports(ctx context.Context, actor authz.Actor, in *listImportsInput) (body importListBody, err error) {
	before, err := httpapi.DecodeCursor(in.Cursor)
	if err != nil {
		return body, err
	}
	scope := authz.Scope(actor, authz.ProjectManage)
	var rows []store.ListImportsRow
	err = s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) (err error) {
		rows, err = store.New(tx).ListImports(ctx, store.ListImportsParams{
			WorkspaceID: actor.WorkspaceID, AllProjects: scope.All, Projects: scope.Projects, Before: before, MaxRows: int32(in.Limit + 1),
		})
		return err
	})
	if err != nil {
		return body, err
	}
	if len(rows) > in.Limit {
		rows = rows[:in.Limit]
		body.NextCursor = httpapi.EncodeCursor(rows[in.Limit-1].ID)
	}
	body.Items = make([]listedImportBody, len(rows))
	for n, row := range rows {
		body.Items[n] = listedImportBody{
			ID: row.ID, Project: listedImportProject{ID: row.ProjectID, Name: row.ProjectName, Identifier: row.ProjectIdentifier}, FileName: row.FileName,
			State: row.State, RowCount: row.RowCount, CreatedCount: row.CreatedCount, LeftOutCount: row.LeftOutCount, StartedAt: row.StartedAt.UTC(),
		}
		if row.StartedBy != nil {
			body.Items[n].StartedBy = &personBody{UserID: *row.StartedBy, Name: row.StarterName}
		}
		if row.FinishedAt != nil {
			at := row.FinishedAt.UTC()
			body.Items[n].FinishedAt = &at
		}
	}
	return body, nil
}
