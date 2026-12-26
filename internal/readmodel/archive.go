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

// retention is how long something archived can be restored, as in the modules that own it.
const retention = 90 * 24 * time.Hour

const (
	kindProject  = "project"
	kindWorkItem = "work_item"
	kindPage     = "page"
)

type listArchiveInput struct {
	Slug   string `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Type   string `query:"type" enum:"project,work_item,page" doc:"Only one kind."`
	Cursor string `query:"cursor" maxLength:"200" doc:"next_cursor of the previous page."`
	Limit  int    `query:"limit" minimum:"1" maximum:"100" default:"50"`
}

type archivedItemBody struct {
	Type       string      `json:"type" enum:"project,work_item,page"`
	ID         uuid.UUID   `json:"id"`
	Code       string      `json:"code" example:"WEB-12" doc:"The code of a work item, or the identifier of a project. For a page, it is the identifier of its project."`
	Title      string      `json:"title" doc:"The title of a work item or a page, or the name of a project. That of a page can be empty."`
	ArchivedAt time.Time   `json:"archived_at"`
	ArchivedBy *personBody `json:"archived_by,omitempty" doc:"Missing when the account is gone."`
	DeletedAt  time.Time   `json:"deleted_at" doc:"When it can no longer be restored. It is deleted for good within a day after that."`
	CanRestore bool        `json:"can_restore" doc:"Whether the signed-in user may restore it."`
}

type archiveListBody struct {
	Items         []archivedItemBody `json:"items" nullable:"false"`
	ProjectTotal  int                `json:"project_total" doc:"How many archived projects the signed-in user sees, whatever the type."`
	WorkItemTotal int                `json:"work_item_total" doc:"The same for work items."`
	PageTotal     int                `json:"page_total" doc:"The same for pages. Those that were archived with another page do not count."`
	NextCursor    string             `json:"next_cursor,omitempty" doc:"Missing on the last page."`
}

type archiveListOutput struct {
	Body archiveListBody
}

func (s *Service) registerArchive(members huma.API) {
	huma.Register(members, huma.Operation{
		OperationID: "list-archive", Method: http.MethodGet, Path: "/archive", Tags: []string{"Archive"},
		Summary: "List what is archived",
		Description: "The latest first, for 90 days. These are the work items and pages of projects that the signed-in user may see, and the projects " +
			"that they may restore. Work items and pages of an archived project are missing: they come back together with it. So are pages that were archived with the one above them.",
		Errors: []int{http.StatusBadRequest, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *listArchiveInput) (*archiveListOutput, error) {
		body, err := s.listArchive(ctx, httpapi.CurrentActor(ctx), in)
		return &archiveListOutput{Body: body}, err
	})
}

func (s *Service) listArchive(ctx context.Context, actor authz.Actor, in *listArchiveInput) (body archiveListBody, err error) {
	sort := "archived" + in.Type
	before, err := parsePosition(in.Cursor, sort)
	if err != nil {
		return body, err
	}
	visible := authz.Scope(actor, authz.ProjectView)
	var rows []store.ListArchiveRow
	var total store.CountArchiveRow
	err = s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		q := store.New(tx)
		// The projects of the actor are the ones that are not archived.
		leads, err := q.ListArchivedLeads(ctx, store.ListArchivedLeadsParams{WorkspaceID: actor.WorkspaceID, UserID: actor.UserID})
		if err != nil {
			return err
		}
		former := actor
		former.Projects, former.Leads = leads, leads
		managed := authz.Scope(former, authz.ProjectManage)
		if rows, err = q.ListArchive(ctx, store.ListArchiveParams{
			WorkspaceID: actor.WorkspaceID, WithProjects: in.Type == "" || in.Type == kindProject, WithItems: in.Type == "" || in.Type == kindWorkItem,
			WithPages:  in.Type == "" || in.Type == kindPage,
			AllManaged: managed.All, Managed: managed.Projects, AllProjects: visible.All, Projects: visible.Projects,
			HasCursor: in.Cursor != "", BeforeTime: time.UnixMicro(before.Number), BeforeID: before.ID, MaxRows: int32(in.Limit + 1),
		}); err != nil {
			return err
		}
		total, err = q.CountArchive(ctx, store.CountArchiveParams{
			WorkspaceID: actor.WorkspaceID, AllManaged: managed.All, Managed: managed.Projects, AllProjects: visible.All, Projects: visible.Projects,
		})
		return err
	})
	if err != nil {
		return body, err
	}
	body.ProjectTotal, body.WorkItemTotal, body.PageTotal = int(total.Projects), int(total.WorkItems), int(total.Pages)
	if len(rows) > in.Limit {
		rows = rows[:in.Limit]
		last := rows[in.Limit-1]
		if body.NextCursor, err = (position{Sort: sort, Number: last.ArchivedAt.UnixMicro(), ID: last.ID}).cursor(); err != nil {
			return body, err
		}
	}
	body.Items = make([]archivedItemBody, len(rows))
	for n, row := range rows {
		item := archivedItemBody{
			Type: row.Kind, ID: row.ID, Code: row.Identifier, Title: row.Title,
			ArchivedAt: row.ArchivedAt.UTC(), DeletedAt: row.ArchivedAt.Add(retention).UTC(), CanRestore: true, // or a project would not be here
		}
		if row.Kind == kindWorkItem {
			where := authz.Resource{WorkspaceID: actor.WorkspaceID, ProjectID: row.ProjectID}
			if row.CreatedBy != nil {
				where.CreatorID = *row.CreatedBy
			}
			item.Code, item.CanRestore = code(row.Identifier, row.Number), authz.Can(actor, authz.WorkItemArchive, where)
		}
		if row.Kind == kindPage {
			item.CanRestore = authz.Can(actor, authz.PageEdit, authz.Resource{WorkspaceID: actor.WorkspaceID, ProjectID: row.ProjectID})
		}
		if row.ActorID != nil && row.ActorName != "" {
			item.ArchivedBy = &personBody{UserID: *row.ActorID, Name: row.ActorName}
		}
		body.Items[n] = item
	}
	return body, nil
}
