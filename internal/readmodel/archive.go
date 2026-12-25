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
)

type listArchiveInput struct {
	Slug   string `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Type   string `query:"type" enum:"project,work_item" doc:"Only one kind."`
	Cursor string `query:"cursor" maxLength:"200" doc:"next_cursor of the previous page."`
	Limit  int    `query:"limit" minimum:"1" maximum:"100" default:"50"`
}

type archivedItemBody struct {
	Type       string      `json:"type" enum:"project,work_item"`
	ID         uuid.UUID   `json:"id"`
	Code       string      `json:"code" example:"WEB-12" doc:"The code of a work item, or the identifier of a project."`
	Title      string      `json:"title" doc:"The title of a work item, or the name of a project."`
	ArchivedAt time.Time   `json:"archived_at"`
	ArchivedBy *personBody `json:"archived_by,omitempty" doc:"Missing when the account is gone."`
	DeletedAt  time.Time   `json:"deleted_at" doc:"When it can no longer be restored. It is deleted for good within a day after that."`
	CanRestore bool        `json:"can_restore" doc:"Whether the signed-in user may restore it."`
}

type archiveListBody struct {
	Items         []archivedItemBody `json:"items" nullable:"false"`
	ProjectTotal  int                `json:"project_total" doc:"How many archived projects the signed-in user sees, whatever the type."`
	WorkItemTotal int                `json:"work_item_total" doc:"The same for work items."`
	NextCursor    string             `json:"next_cursor,omitempty" doc:"Missing on the last page."`
}

type archiveListOutput struct {
	Body archiveListBody
}

func (s *Service) registerArchive(members huma.API) {
	huma.Register(members, huma.Operation{
		OperationID: "list-archive", Method: http.MethodGet, Path: "/archive", Tags: []string{"Archive"},
		Summary: "List what is archived",
		Description: "The latest first, for 90 days. These are the work items of projects that the signed-in user may see, and the projects " +
			"that they may restore. Work items of an archived project are missing: they come back together with it.",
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
			WorkspaceID: actor.WorkspaceID, WithProjects: in.Type != kindWorkItem, WithItems: in.Type != kindProject,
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
	body.ProjectTotal, body.WorkItemTotal = int(total.Projects), int(total.WorkItems)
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
		if row.ActorID != nil && row.ActorName != "" {
			item.ArchivedBy = &personBody{UserID: *row.ActorID, Name: row.ActorName}
		}
		body.Items[n] = item
	}
	return body, nil
}
