package readmodel

import (
	"context"
	"io"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/platform/picture"
	"github.com/Moccilabs/pacetion/internal/platform/storage"
	"github.com/Moccilabs/pacetion/internal/readmodel/store"
)

// listedAttachmentBody has the same fields as the answers of the module workitem.
type listedAttachmentBody struct {
	ID         uuid.UUID   `json:"id"`
	Name       string      `json:"name" example:"report.pdf"`
	Size       int64       `json:"size" doc:"In bytes."`
	IsImage    bool        `json:"is_image" doc:"Whether browsers show it. They only save all other files."`
	UploadedBy *personBody `json:"uploaded_by,omitempty" doc:"Missing when the account is gone."`
	CreatedAt  time.Time   `json:"created_at"`
	CanDelete  bool        `json:"can_delete" doc:"Whether the signed-in user may delete it."`
}

func toAttachment(actor authz.Actor, item store.FindWorkItemRow, row store.ListAttachmentsRow) listedAttachmentBody {
	body := listedAttachmentBody{ID: row.ID, Name: row.Name, Size: row.Size, IsImage: storage.IsImage(row.ContentType), CreatedAt: row.CreatedAt.UTC()}
	where := authz.Resource{WorkspaceID: actor.WorkspaceID, ProjectID: item.ProjectID}
	if row.CreatedBy != nil {
		body.UploadedBy = &personBody{UserID: *row.CreatedBy, Name: row.UploaderName}
		where.CreatorID = *row.CreatedBy
	}
	body.CanDelete = item.ArchivedAt == nil && authz.Can(actor, authz.AttachmentDelete, where)
	return body
}

func listCommentFiles(ctx context.Context, q *store.Queries, actor authz.Actor, item store.FindWorkItemRow, comments []uuid.UUID) (map[uuid.UUID][]listedAttachmentBody, error) {
	rows, err := q.ListCommentAttachments(ctx, store.ListCommentAttachmentsParams{WorkspaceID: actor.WorkspaceID, CommentIds: filled(comments)})
	files := map[uuid.UUID][]listedAttachmentBody{}
	for _, row := range rows {
		files[row.CommentID] = append(files[row.CommentID], toAttachment(actor, item, store.ListAttachmentsRow{
			ID: row.ID, Name: row.Name, Size: row.Size, ContentType: row.ContentType, CreatedBy: row.CreatedBy, UploaderName: row.UploaderName, CreatedAt: row.CreatedAt,
		}))
	}
	return files, err
}

type listAttachmentsInput struct {
	WorkItemPath
	Cursor string `query:"cursor" maxLength:"100" doc:"next_cursor of the previous page."`
	Limit  int    `query:"limit" minimum:"1" maximum:"100" default:"50"`
}

type attachmentListBody struct {
	Items      []listedAttachmentBody `json:"items" nullable:"false"`
	NextCursor string                 `json:"next_cursor,omitempty" doc:"Missing on the last page."`
}

type attachmentListOutput struct {
	Body attachmentListBody
}

func (s *Service) listAttachments(ctx context.Context, actor authz.Actor, in *listAttachmentsInput) (body attachmentListBody, err error) {
	after, err := httpapi.DecodeCursor(in.Cursor)
	if err != nil {
		return body, err
	}
	err = s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		q := store.New(tx)
		item, err := findWorkItem(ctx, q, actor, in.Item)
		if err != nil {
			return err
		}
		rows, err := q.ListAttachments(ctx, store.ListAttachmentsParams{WorkspaceID: actor.WorkspaceID, WorkItemID: item.ID, After: after, MaxRows: int32(in.Limit + 1)})
		if err != nil {
			return err
		}
		if len(rows) > in.Limit {
			rows = rows[:in.Limit]
			body.NextCursor = httpapi.EncodeCursor(rows[in.Limit-1].ID)
		}
		body.Items = make([]listedAttachmentBody, len(rows))
		for n, row := range rows {
			body.Items[n] = toAttachment(actor, item, row)
		}
		return nil
	})
	return body, err
}

type listPicturesInput struct {
	Slug   string `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Cursor string `query:"cursor" maxLength:"100" doc:"next_cursor of the previous page."`
	Limit  int    `query:"limit" minimum:"1" maximum:"100" default:"100"`
}

type pictureBody struct {
	UserID    uuid.UUID `json:"user_id"`
	PictureID uuid.UUID `json:"picture_id"`
}

type pictureListBody struct {
	Items      []pictureBody `json:"items" nullable:"false"`
	NextCursor string        `json:"next_cursor,omitempty" doc:"Missing on the last page."`
}

type pictureListOutput struct {
	Body pictureListBody
}

type getPictureInput struct {
	Slug    string    `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Picture uuid.UUID `path:"picture"`
}

// picturesFor returns the parameters with which ListPictures finds what the actor may see.
func picturesFor(actor authz.Actor) store.ListPicturesParams {
	return store.ListPicturesParams{
		WorkspaceID: actor.WorkspaceID, Self: actor.UserID, Everyone: authz.Can(actor, authz.MemberView, authz.Resource{WorkspaceID: actor.WorkspaceID}),
		Projects: filled(authz.Scope(actor, authz.ProjectView).Projects), AllRoles: authz.RolesWith(authz.ProjectView), OpenRoles: authz.RolesWith(authz.ProjectViewOpen),
	}
}

func (s *Service) listPictures(ctx context.Context, actor authz.Actor, in *listPicturesInput) (body pictureListBody, err error) {
	after, err := httpapi.DecodeCursor(in.Cursor)
	if err != nil {
		return body, err
	}
	params := picturesFor(actor)
	params.After, params.MaxRows = after, int32(in.Limit+1)
	err = s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		rows, err := store.New(tx).ListPictures(ctx, params)
		if len(rows) > in.Limit {
			rows = rows[:in.Limit]
			body.NextCursor = httpapi.EncodeCursor(rows[in.Limit-1].UserID)
		}
		body.Items = make([]pictureBody, len(rows))
		for n, row := range rows {
			body.Items[n] = pictureBody(row)
		}
		return err
	})
	return body, err
}

func (s *Service) openPicture(ctx context.Context, actor authz.Actor, id uuid.UUID) (f storage.File, content io.ReadSeekCloser, err error) {
	params := picturesFor(actor)
	params.Only, params.MaxRows = &id, 1
	if err := s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		rows, err := store.New(tx).ListPictures(ctx, params)
		if err != nil {
			return err
		}
		files, err := s.files.Get(ctx, tx, uuid.Nil, id)
		if err != nil {
			return err
		}
		if len(rows) == 0 || len(files) == 0 {
			return httpapi.NotFound()
		}
		f = files[0]
		return nil
	}); err != nil {
		return f, nil, err
	}
	content, err = s.files.Open(ctx, f)
	return f, content, storage.Explain(ctx, err)
}

func (s *Service) registerFiles(members huma.API) {
	huma.Register(members, huma.Operation{
		OperationID: "list-attachments", Method: http.MethodGet, Path: "/work-items/{item}/attachments", Tags: []string{"Attachments"},
		Summary: "List the files of a work item", Description: "In the order in which they were added. Files in comments are not in it: they come with the activity.",
		Errors: []int{http.StatusBadRequest, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *listAttachmentsInput) (*attachmentListOutput, error) {
		body, err := s.listAttachments(ctx, httpapi.CurrentActor(ctx), in)
		return &attachmentListOutput{Body: body}, err
	})

	tags := []string{"Members"}
	huma.Register(members, huma.Operation{
		OperationID: "list-pictures", Method: http.MethodGet, Path: "/pictures", Tags: tags,
		Summary: "List who has a picture", Description: "Guests find the people of the projects that they see. Everyone who is missing has no picture.",
		Errors: []int{http.StatusBadRequest, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *listPicturesInput) (*pictureListOutput, error) {
		body, err := s.listPictures(ctx, httpapi.CurrentActor(ctx), in)
		return &pictureListOutput{Body: body}, err
	})

	huma.Register(members, huma.Operation{
		OperationID: "get-picture", Method: http.MethodGet, Path: "/pictures/{picture}", Tags: tags,
		Summary: "Get the picture of someone", Description: "For those who find it in list-pictures. A new picture has a new address, so browsers may keep this one.",
		Responses: storage.FileResponse(), Errors: append([]int{http.StatusUnprocessableEntity}, storage.DownloadErrors...),
	}, func(ctx context.Context, in *getPictureInput) (*huma.StreamResponse, error) {
		f, content, err := s.openPicture(ctx, httpapi.CurrentActor(ctx), in.Picture)
		if err != nil {
			return nil, err
		}
		return storage.Send(f, content, picture.Keep), nil
	})
}
