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

type listProjectsInput struct {
	Slug   string    `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Search string    `query:"search" maxLength:"80" pattern:"^[^\\p{Cc}]*$" patternDescription:"text on one line" doc:"Part of a name or identifier."`
	Lead   uuid.UUID `query:"lead" doc:"Only projects that this person leads."`
	Manage bool      `query:"manage" doc:"Only projects whose settings the signed-in user may change."`
	Cursor string    `query:"cursor" maxLength:"100" doc:"next_cursor of the previous page."`
	Limit  int       `query:"limit" minimum:"1" maximum:"100" default:"50"`
}

type personBody struct {
	UserID uuid.UUID `json:"user_id"`
	Name   string    `json:"name"`
}

type projectItemBody struct {
	ID          uuid.UUID   `json:"id"`
	Name        string      `json:"name"`
	Identifier  string      `json:"identifier" example:"WEB"`
	Visibility  string      `json:"visibility" enum:"workspace,private"`
	Lead        *personBody `json:"lead,omitempty" doc:"Missing when nobody leads the project."`
	ItemCount   int         `json:"item_count" doc:"How many work items the project has, without archived ones."`
	PercentDone int         `json:"percent_done" minimum:"0" maximum:"100"`
	UpdatedAt   time.Time   `json:"updated_at" doc:"When something in the project last changed."`
}

type projectListBody struct {
	Items      []projectItemBody `json:"items" nullable:"false"`
	Total      int               `json:"total" doc:"How many projects the signed-in user sees, whatever the search and filters."`
	Leads      []personBody      `json:"leads" nullable:"false" doc:"Everyone who leads one of these projects."`
	NextCursor string            `json:"next_cursor,omitempty" doc:"Missing on the last page."`
}

type projectListOutput struct {
	Body projectListBody
}

type listProjectMembersInput struct {
	Slug    string `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Project string `path:"project" maxLength:"200" doc:"The ID of the project, or any identifier that it has or had."`
	Role    string `query:"role" enum:"owner,admin,member,guest"`
	Cursor  string `query:"cursor" maxLength:"100" doc:"next_cursor of the previous page."`
	Limit   int    `query:"limit" minimum:"1" maximum:"100" default:"50"`
}

type projectMemberBody struct {
	UserID uuid.UUID `json:"user_id"`
	Name   string    `json:"name"`
	Email  string    `json:"email" doc:"Empty when the account is closed. That only happens in the cloud."`
	Role   string    `json:"role" enum:"owner,admin,member,guest" doc:"The role in the workspace."`
	IsLead bool      `json:"is_lead"`
}

type projectMemberListBody struct {
	Items      []projectMemberBody `json:"items" nullable:"false"`
	NextCursor string              `json:"next_cursor,omitempty" doc:"Missing on the last page."`
}

type projectMemberListOutput struct {
	Body projectMemberListBody
}

func (s *Service) registerProjects(members huma.API) {
	huma.Register(members, huma.Operation{
		OperationID: "list-projects", Method: http.MethodGet, Path: "/projects", Tags: []string{"Projects"},
		Summary: "List projects", Description: "Only those that the signed-in user may see, in the order in which they were created.",
		Errors: []int{http.StatusBadRequest, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *listProjectsInput) (*projectListOutput, error) {
		body, err := s.listProjects(ctx, httpapi.CurrentActor(ctx), in)
		return &projectListOutput{Body: body}, err
	})

	huma.Register(members, huma.Operation{
		OperationID: "list-project-members", Method: http.MethodGet, Path: "/projects/{project}/members", Tags: []string{"Projects"},
		Summary: "List the people in a project",
		Description: "For owners, admins and the lead. These are the guests that the project is shared with, and the people of a private " +
			"project. Others can see the project because of their role.",
		Errors: []int{http.StatusBadRequest, http.StatusForbidden, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *listProjectMembersInput) (*projectMemberListOutput, error) {
		body, err := s.listProjectMembers(ctx, httpapi.CurrentActor(ctx), in)
		return &projectMemberListOutput{Body: body}, err
	})
}

func (s *Service) listProjects(ctx context.Context, actor authz.Actor, in *listProjectsInput) (projectListBody, error) {
	after, err := httpapi.DecodeCursor(in.Cursor)
	if err != nil {
		return projectListBody{}, err
	}
	scope := authz.Scope(actor, authz.ProjectView)
	if in.Manage {
		scope = authz.Scope(actor, authz.ProjectManage)
	}
	var lead *uuid.UUID
	if in.Lead != uuid.Nil {
		lead = &in.Lead
	}
	var rows []store.ListProjectsRow
	var leads []store.ListProjectLeadsRow
	var total int64
	err = s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) (err error) {
		q := store.New(tx)
		if rows, err = q.ListProjects(ctx, store.ListProjectsParams{
			WorkspaceID: actor.WorkspaceID, AllProjects: scope.All, Projects: scope.Projects,
			After: after, LeadID: lead, Search: in.Search, MaxRows: int32(in.Limit + 1),
		}); err != nil {
			return err
		}
		if leads, err = q.ListProjectLeads(ctx, store.ListProjectLeadsParams{WorkspaceID: actor.WorkspaceID, AllProjects: scope.All, Projects: scope.Projects}); err != nil {
			return err
		}
		total, err = q.CountProjects(ctx, store.CountProjectsParams{WorkspaceID: actor.WorkspaceID, AllProjects: scope.All, Projects: scope.Projects})
		return err
	})
	if err != nil {
		return projectListBody{}, err
	}
	body := projectListBody{Total: int(total), Leads: make([]personBody, len(leads))}
	for n, l := range leads {
		body.Leads[n] = personBody{UserID: l.ID, Name: l.Name}
	}
	if len(rows) > in.Limit {
		rows = rows[:in.Limit]
		body.NextCursor = httpapi.EncodeCursor(rows[in.Limit-1].ID)
	}
	body.Items = make([]projectItemBody, len(rows))
	for n, row := range rows {
		body.Items[n] = projectItemBody{
			ID: row.ID, Name: row.Name, Identifier: row.Identifier, Visibility: row.Visibility, UpdatedAt: row.UpdatedAt.UTC(), ItemCount: int(row.ItemCount),
		}
		if row.ItemCount > 0 {
			body.Items[n].PercentDone = int(100 * row.DoneCount / row.ItemCount) // rounded down, so 100 means all
		}
		if row.LeadID != nil {
			body.Items[n].Lead = &personBody{UserID: *row.LeadID, Name: row.LeadName}
		}
	}
	return body, nil
}

// findProject returns a project that the actor may see. For any other the answer is the same
// as if it did not exist (INV-1).
func findProject(ctx context.Context, q *store.Queries, actor authz.Actor, ref string) (store.FindProjectRow, error) {
	scope := authz.Scope(actor, authz.ProjectView)
	p, err := q.FindProject(ctx, store.FindProjectParams{WorkspaceID: actor.WorkspaceID, AllProjects: scope.All, Projects: scope.Projects, Ref: ref})
	if errors.Is(err, pgx.ErrNoRows) {
		return p, httpapi.NotFound()
	}
	return p, err
}

func (s *Service) listProjectMembers(ctx context.Context, actor authz.Actor, in *listProjectMembersInput) (projectMemberListBody, error) {
	after, err := httpapi.DecodeCursor(in.Cursor)
	if err != nil {
		return projectMemberListBody{}, err
	}
	var rows []store.ListProjectMembersRow
	err = s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) (err error) {
		q := store.New(tx)
		p, err := findProject(ctx, q, actor, in.Project)
		if err != nil {
			return err
		}
		if !authz.Can(actor, authz.ProjectManage, authz.Resource{WorkspaceID: actor.WorkspaceID, ProjectID: p.ID}) {
			return httpapi.Forbidden()
		}
		rows, err = q.ListProjectMembers(ctx, store.ListProjectMembersParams{
			WorkspaceID: actor.WorkspaceID, ProjectID: p.ID, Role: in.Role, After: after, MaxRows: int32(in.Limit + 1),
		})
		return err
	})
	if err != nil {
		return projectMemberListBody{}, err
	}
	var body projectMemberListBody
	if len(rows) > in.Limit {
		rows = rows[:in.Limit]
		body.NextCursor = httpapi.EncodeCursor(rows[in.Limit-1].ProjectMemberID)
	}
	body.Items = make([]projectMemberBody, len(rows))
	for n, row := range rows {
		body.Items[n] = projectMemberBody{UserID: row.UserID, Name: row.Name, Email: row.Email, Role: row.Role, IsLead: row.Leads}
	}
	return body, nil
}
