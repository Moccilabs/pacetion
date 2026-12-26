package workitem

import (
	"context"
	"io"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/event"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/platform/storage"
	"github.com/Moccilabs/pacetion/internal/workitem/store"
)

// Attachment is a file on a work item or in a comment as someone who may see it sees it.
type Attachment struct {
	storage.File
	UploaderName string
	CanDelete    bool
}

// FileOwner is the type of owner of files on work items.
const FileOwner = subject

// NeededFiles is the storage.Owner of files on work items.
func NeededFiles(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, ids []uuid.UUID) ([]uuid.UUID, error) {
	return store.New(tx).ListNeededFiles(ctx, store.ListNeededFilesParams{WorkspaceID: workspaceID, Ids: ids})
}

func (s *Service) viewFiles(ctx context.Context, c command, files []storage.File) ([]Attachment, error) {
	var people []uuid.UUID
	for _, f := range files {
		if f.CreatedBy != nil {
			people = append(people, *f.CreatedBy)
		}
	}
	names, err := s.users.Names(ctx, c.tx, people)
	list := make([]Attachment, len(files))
	for n, f := range files {
		list[n] = Attachment{File: f, CanDelete: authz.Can(c.actor, authz.AttachmentDelete, fileResource(c.rows[0], f))}
		if f.CreatedBy != nil {
			list[n].UploaderName = names[*f.CreatedBy]
		}
	}
	return list, err
}

func fileResource(item store.WorkItem, f storage.File) authz.Resource {
	r := authz.Resource{WorkspaceID: item.WorkspaceID, ProjectID: item.ProjectID}
	if f.CreatedBy != nil {
		r.CreatorID = *f.CreatedBy
	}
	return r
}

func (s *Service) commentFiles(ctx context.Context, c command, commentID uuid.UUID) ([]Attachment, error) {
	ids, err := c.q.ListCommentFiles(ctx, store.ListCommentFilesParams{WorkspaceID: c.actor.WorkspaceID, CommentID: &commentID})
	if err != nil {
		return nil, err
	}
	files, err := s.files.Get(ctx, c.tx, c.actor.WorkspaceID, ids...)
	if err != nil {
		return nil, err
	}
	return s.viewFiles(ctx, c, files)
}

func newFile(c command, name string) storage.NewFile {
	return storage.NewFile{WorkspaceID: c.actor.WorkspaceID, OwnerType: subject, OwnerID: c.rows[0].ID, Name: name, CreatedBy: c.actor.UserID}
}

// takeForComment adds files to a new comment that the actor has uploaded for it.
func (s *Service) takeForComment(ctx context.Context, c command, commentID uuid.UUID, ids []uuid.UUID) error {
	files, err := s.files.Take(ctx, c.tx, newFile(c, ""), ids...)
	if err != nil {
		return err
	}
	if len(files) != len(ids) {
		return invalid(errFiles)
	}
	return c.q.Attach(ctx, store.AttachParams{FileIds: ids, WorkspaceID: c.actor.WorkspaceID, WorkItemID: c.rows[0].ID, CommentID: &commentID})
}

// attach stores a file for a work item. open returns the content, once it is clear that the actor
// may add it. No transaction is open while the content arrives, so everything is checked again
// after that. A draft stays hidden until a comment takes it.
func (s *Service) attach(ctx context.Context, actor authz.Actor, ref, name string, draft bool, open func() (io.Reader, error)) (a Attachment, err error) {
	t := target{Ref: ref}
	var content io.Reader
	var f storage.File
	if err := s.change(ctx, actor, []target{t}, authz.AttachmentCreate, nil, s.projects.Hold, func(c command) error {
		if err := c.open(t); err != nil {
			return err
		}
		if content, err = open(); err != nil {
			return err
		}
		file := newFile(c, name)
		file.Waits = draft
		f, err = s.files.Begin(ctx, c.tx, file)
		return err
	}); err != nil {
		return a, err
	}
	if f, err = s.files.Receive(ctx, f, content); err != nil {
		return a, storage.Explain(ctx, err)
	}
	t.Ref = f.OwnerID.String() // the code may lead elsewhere by now
	err = s.change(ctx, actor, []target{t}, authz.AttachmentCreate, nil, s.projects.Hold, func(c command) error {
		if err := c.open(t); err != nil {
			return err
		}
		files := []storage.File{f}
		if !draft {
			if files, err = s.files.Take(ctx, c.tx, newFile(c, name), f.ID); err != nil {
				return err
			}
			if len(files) == 0 {
				return httpapi.NotFound()
			}
			if err := c.q.Attach(ctx, store.AttachParams{FileIds: []uuid.UUID{f.ID}, WorkspaceID: c.actor.WorkspaceID, WorkItemID: f.OwnerID}); err != nil {
				return err
			}
			if err := s.events.Publish(ctx, c.tx, commented(c, event.AttachmentAdded, map[string]event.Change{"attachment_id": {New: f.ID}, "file_name": {New: f.Name}})); err != nil {
				return err
			}
		}
		list, err := s.viewFiles(ctx, c, files)
		if err == nil {
			a = list[0]
		}
		return err
	})
	if err != nil {
		s.files.Discard(ctx, f)
	}
	return a, err
}

// attachment returns the file of an attachment, and where it is. The error is a 404 if there is none.
func (s *Service) attachment(ctx context.Context, tx pgx.Tx, actor authz.Actor, id uuid.UUID) (f storage.File, place store.WorkItemAttachment, err error) {
	if place, err = store.New(tx).GetAttachment(ctx, store.GetAttachmentParams{WorkspaceID: actor.WorkspaceID, FileID: id}); err != nil {
		return f, place, orNotFound(err)
	}
	files, err := s.files.Get(ctx, tx, actor.WorkspaceID, id)
	if err != nil {
		return f, place, err
	}
	if len(files) == 0 {
		return f, place, httpapi.NotFound()
	}
	return files[0], place, nil
}

// openAttachment returns a file and its content to everyone who sees a work item that has it, also in the
// description and also an archived one as long as it can be restored. For all others there is no such file (INV-1).
func (s *Service) openAttachment(ctx context.Context, actor authz.Actor, id uuid.UUID) (f storage.File, content io.ReadSeekCloser, err error) {
	if err := s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		places, err := store.New(tx).ListFilePlaces(ctx, store.ListFilePlacesParams{WorkspaceID: actor.WorkspaceID, FileIds: []uuid.UUID{id}, Retention: retention})
		if err != nil {
			return err
		}
		for _, p := range places {
			if !authz.Can(actor, authz.ProjectView, authz.Resource{WorkspaceID: actor.WorkspaceID, ProjectID: p.ProjectID}) {
				continue
			}
			// Nobody sees the work items of an archived project.
			if _, err := s.projects.Identifier(ctx, tx, actor.WorkspaceID, p.ProjectID); isNotFound(err) {
				continue
			} else if err != nil {
				return err
			}
			files, err := s.files.Get(ctx, tx, actor.WorkspaceID, id)
			if err == nil && len(files) > 0 {
				f = files[0]
				return nil
			}
			if err != nil {
				return err
			}
		}
		return httpapi.NotFound()
	}); err != nil {
		return f, nil, err
	}
	content, err = s.files.Open(ctx, f)
	return f, content, storage.Explain(ctx, err)
}

// removeAttachment takes a file away from a work item. It is gone for good, unless somebody has copied it
// into another text as an image.
func (s *Service) removeAttachment(ctx context.Context, actor authz.Actor, id uuid.UUID) error {
	return s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		_, place, err := s.attachment(ctx, tx, actor, id)
		if isNotFound(err) {
			return s.removeDraft(ctx, tx, actor, id)
		}
		if err != nil {
			return err
		}
		t := target{Ref: place.WorkItemID.String()}
		return s.changeIn(ctx, tx, actor, []target{t}, authz.ProjectView, nil, s.projects.Hold, func(c command) error {
			if err := c.open(t); err != nil {
				return err
			}
			// With the work item locked, nobody else deletes it at the same time.
			f, _, err := s.attachment(ctx, tx, actor, id)
			if err != nil {
				return err
			}
			if !authz.Can(c.actor, authz.AttachmentDelete, fileResource(c.rows[0], f)) {
				return httpapi.Forbidden()
			}
			if err := c.q.Detach(ctx, store.DetachParams{WorkspaceID: actor.WorkspaceID, FileID: id}); err != nil {
				return err
			}
			if err := s.files.Release(ctx, tx, actor.WorkspaceID, id); err != nil {
				return err
			}
			changes := map[string]event.Change{"attachment_id": {Old: id}, "file_name": {Old: f.Name}}
			if place.CommentID != nil {
				changes["comment_id"] = event.Change{Old: *place.CommentID}
			}
			return s.events.Publish(ctx, tx, commented(c, event.AttachmentRemoved, changes))
		})
	})
}

// removeDraft deletes a file that waits for a comment. Only whoever uploaded it knows about it.
func (s *Service) removeDraft(ctx context.Context, tx pgx.Tx, actor authz.Actor, id uuid.UUID) error {
	f, found, err := s.files.Waiting(ctx, tx, actor.WorkspaceID, id)
	if err != nil {
		return err
	}
	if !found || f.OwnerType != subject || f.CreatedBy == nil || *f.CreatedBy != actor.UserID {
		return httpapi.NotFound()
	}
	return s.files.Remove(ctx, tx, actor.WorkspaceID, id)
}

// The list in readmodel answers with the same fields.
type attachmentBody struct {
	ID         uuid.UUID       `json:"id"`
	Name       string          `json:"name" example:"report.pdf"`
	Size       int64           `json:"size" doc:"In bytes."`
	IsImage    bool            `json:"is_image" doc:"Whether browsers show it. They only save all other files."`
	UploadedBy *itemPersonBody `json:"uploaded_by,omitempty" doc:"Missing when the account is gone."`
	CreatedAt  time.Time       `json:"created_at"`
	CanDelete  bool            `json:"can_delete" doc:"Whether the signed-in user may delete it."`
}

func toAttachmentBodies(list []Attachment) []attachmentBody {
	bodies := make([]attachmentBody, len(list))
	for n, a := range list {
		bodies[n] = attachmentBody{ID: a.ID, Name: a.Name, Size: a.Size, IsImage: storage.IsImage(a.ContentType), CreatedAt: a.CreatedAt.UTC(), CanDelete: a.CanDelete}
		if a.CreatedBy != nil {
			bodies[n].UploadedBy = &itemPersonBody{UserID: *a.CreatedBy, Name: a.UploaderName}
		}
	}
	return bodies
}

type attachInput struct {
	Slug  string `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Item  string `path:"item" maxLength:"200" example:"WEB-12" doc:"The ID of the work item, or its code."`
	Name  string `query:"name" required:"true" maxLength:"1000" example:"report.pdf" doc:"What the file is called. Folders and characters that nobody can see are left out, and very long names are shortened."`
	Draft bool   `query:"draft" doc:"Keep it for a comment: nobody sees it before create-comment gets its ID. It is deleted after 7 days without one."`
	storage.Upload
}

type attachmentOutput struct {
	Body attachmentBody
}

type oneAttachmentInput struct {
	Slug       string    `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Attachment uuid.UUID `path:"attachment"`
}

func (s *Service) registerAttachments(members huma.API) {
	tags := []string{"Attachments"}
	huma.Register(members, huma.Operation{
		OperationID: "create-attachment", Method: http.MethodPost, Path: "/work-items/{item}/attachments", Tags: tags,
		Summary: "Attach a file to a work item",
		Description: "For everyone who sees the project. The body is the file itself. get-instance says how large it may be; a larger one gets 413 " +
			"with the code `file_too_large` as soon as that is known. Other codes are `disk_full`, `storage_unavailable` and `upload_interrupted`.",
		DefaultStatus: http.StatusCreated, RequestBody: storage.UploadBody(),
		Errors: append([]int{http.StatusForbidden, http.StatusUnprocessableEntity}, storage.UploadErrors...),
	}, func(ctx context.Context, in *attachInput) (*attachmentOutput, error) {
		a, err := s.attach(ctx, httpapi.CurrentActor(ctx), in.Item, in.Name, in.Draft, func() (io.Reader, error) { return in.Body(s.files.MaxBytes) })
		if err != nil {
			return nil, err
		}
		return &attachmentOutput{Body: toAttachmentBodies([]Attachment{a})[0]}, nil
	})

	huma.Register(members, huma.Operation{
		OperationID: "download-attachment", Method: http.MethodGet, Path: "/attachments/{attachment}/file", Tags: tags,
		Summary: "Get the content of an attachment",
		Description: "For everyone who sees a work item that has it, also as an image in the description. Browsers show PNG, JPEG, GIF and WebP images, and save everything else. " +
			"Ranges work, so that a download can go on after a break.",
		Responses: storage.FileResponse(), Errors: append([]int{http.StatusUnprocessableEntity}, storage.DownloadErrors...),
	}, func(ctx context.Context, in *oneAttachmentInput) (*huma.StreamResponse, error) {
		f, content, err := s.openAttachment(ctx, httpapi.CurrentActor(ctx), in.Attachment)
		if err != nil {
			return nil, err
		}
		return storage.Send(f, content, 0), nil
	})

	huma.Register(members, huma.Operation{
		OperationID: "delete-attachment", Method: http.MethodDelete, Path: "/attachments/{attachment}", Tags: tags,
		Summary:       "Delete an attachment",
		Description:   "For whoever uploaded it, the lead of the project, admins and owners. It is gone for good, except where somebody has copied it into another text as an image. Also deletes a file that still waits for its comment.",
		DefaultStatus: http.StatusNoContent, Errors: []int{http.StatusForbidden, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *oneAttachmentInput) (*struct{}, error) {
		return nil, s.removeAttachment(ctx, httpapi.CurrentActor(ctx), in.Attachment)
	})
}
