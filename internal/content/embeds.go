package content

import (
	"context"
	"io"
	"net/http"
	"slices"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/content/store"
	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/event"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/platform/storage"
	editorschema "github.com/Moccilabs/pacetion/packages/editor-schema"
)

// TextKept looks for what is new in the text of a page: whoever is mentioned for the first time hears of
// it, and images that were copied from another page belong to this one, too.
func (s *Service) TextKept(ctx context.Context, tx pgx.Tx, workspaceID, id uuid.UUID, by []uuid.UUID, embeds editorschema.Embeds) error {
	row, err := store.New(tx).GetEvenArchived(ctx, store.GetEvenArchivedParams{WorkspaceID: workspaceID, ID: id})
	if err != nil {
		return orNotFound(err)
	}
	if row.ArchivedAt != nil {
		return nil // these are the last words before it was archived. What is new in them waits for the next ones
	}
	if err := s.keepMentions(ctx, tx, row, by, embeds.Mentions); err != nil {
		return err
	}
	return s.keepFiles(ctx, tx, row, by, embeds.Files)
}

func (s *Service) keepMentions(ctx context.Context, tx pgx.Tx, row store.Page, by []uuid.UUID, mentions []editorschema.Mention) error {
	if len(mentions) == 0 {
		return nil
	}
	q := store.New(tx)
	known, err := q.ListKnownMentions(ctx, store.ListKnownMentionsParams{WorkspaceID: row.WorkspaceID, PageID: row.ID})
	if err != nil {
		return err
	}
	seen := map[uuid.UUID]bool{}
	for _, id := range known {
		seen[id] = true
	}
	mentions = slices.DeleteFunc(slices.Clone(mentions), func(m editorschema.Mention) bool { return seen[m.ID] })
	if len(mentions) == 0 {
		return nil
	}
	people := make([]uuid.UUID, len(mentions))
	for n, m := range mentions {
		people[n] = m.UserID
	}
	visible, err := s.whoSees(ctx, tx, row, people)
	if err != nil {
		return err
	}
	told := store.AddMentionsParams{WorkspaceID: row.WorkspaceID, PageID: row.ID}
	strangers := store.AddStrangersParams{WorkspaceID: row.WorkspaceID, PageID: row.ID}
	for _, m := range mentions {
		if visible[m.UserID] {
			told.Ids, told.UserIds = append(told.Ids, m.ID), append(told.UserIds, m.UserID)
		} else {
			strangers.Ids = append(strangers.Ids, m.ID)
		}
	}
	if len(strangers.Ids) > 0 {
		if err := q.AddStrangers(ctx, strangers); err != nil {
			return err
		}
	}
	if len(told.Ids) == 0 {
		return nil
	}
	if err := q.AddMentions(ctx, told); err != nil {
		return err
	}
	// Several people may have typed since the last copy, and nobody knows who of them it was. Nobody
	// mentions themselves, so it was somebody else then.
	mentioned := map[uuid.UUID][]uuid.UUID{}
	for _, id := range told.UserIds {
		actor := uuid.Nil
		for _, typed := range by {
			if typed != id || actor == uuid.Nil {
				actor = typed
			}
		}
		if !slices.Contains(mentioned[actor], id) {
			mentioned[actor] = append(mentioned[actor], id)
		}
	}
	for actor, ids := range mentioned {
		if err := s.events.Publish(ctx, tx, about(authz.Actor{UserID: actor}, row, event.PageMentioned, map[string]event.Change{"mentioned_ids": {New: ids}})); err != nil {
			return err
		}
	}
	return nil
}

// whoSees returns those of the people who may see a page now.
func (s *Service) whoSees(ctx context.Context, tx pgx.Tx, row store.Page, people []uuid.UUID) (map[uuid.UUID]bool, error) {
	roles, err := s.workspaces.Roles(ctx, tx, row.WorkspaceID, people...)
	if err != nil {
		return nil, err
	}
	visible := map[uuid.UUID]bool{}
	for id, role := range roles {
		actor, err := s.projects.WithAccess(ctx, tx, authz.Actor{UserID: id, WorkspaceID: row.WorkspaceID, Role: role})
		if err != nil {
			return nil, err
		}
		visible[id] = authz.Can(actor, authz.ProjectView, authz.Resource{WorkspaceID: row.WorkspaceID, ProjectID: row.ProjectID})
	}
	return visible, nil
}

// keepFiles gives a page the images that somebody has copied there from a page that they see.
func (s *Service) keepFiles(ctx context.Context, tx pgx.Tx, row store.Page, by []uuid.UUID, files []uuid.UUID) error {
	if len(files) == 0 || len(by) == 0 {
		return nil
	}
	q := store.New(tx)
	places, err := q.ListFilePages(ctx, store.ListFilePagesParams{WorkspaceID: row.WorkspaceID, FileIds: files})
	if err != nil {
		return err
	}
	here := map[uuid.UUID]bool{}
	for _, p := range places {
		here[p.FileID] = here[p.FileID] || p.PageID == row.ID
	}
	var copied []uuid.UUID
	for _, p := range places {
		if here[p.FileID] {
			continue
		}
		for _, id := range by {
			visible, err := s.whoSees(ctx, tx, store.Page{WorkspaceID: row.WorkspaceID, ProjectID: p.ProjectID}, []uuid.UUID{id})
			if err != nil {
				return err
			}
			if visible[id] {
				here[p.FileID], copied = true, append(copied, p.FileID)
				break
			}
		}
	}
	if len(copied) == 0 {
		return nil
	}
	return q.AddFiles(ctx, store.AddFilesParams{WorkspaceID: row.WorkspaceID, PageID: row.ID, FileIds: copied})
}

// NeededFiles is the storage.Owner of the images in pages.
func NeededFiles(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, ids []uuid.UUID) ([]uuid.UUID, error) {
	return store.New(tx).ListNeededFiles(ctx, store.ListNeededFilesParams{WorkspaceID: workspaceID, Ids: ids})
}

var errImage = huma.Error422UnprocessableEntity("This file is no image.", &huma.ErrorDetail{Location: "body", Message: "choose a PNG, JPEG, GIF or WebP image"})

// upload stores an image for the text of a page. open returns the content, once it is clear that the
// actor may add it. No transaction is open while the content arrives, so everything is checked again
// after that.
func (s *Service) upload(ctx context.Context, actor authz.Actor, id uuid.UUID, name string, open func() (io.Reader, error)) (f storage.File, err error) {
	image := storage.NewFile{WorkspaceID: actor.WorkspaceID, OwnerType: Subject, OwnerID: id, Name: name, CreatedBy: actor.UserID}
	var content io.Reader
	if err := s.changePage(ctx, actor, id, s.projects.Hold, func(c command, _ store.Page) error {
		if content, err = open(); err != nil {
			return err
		}
		f, err = s.files.Begin(ctx, c.tx, image)
		return err
	}); err != nil {
		return f, err
	}
	if f, err = s.files.Receive(ctx, f, content); err != nil {
		return f, storage.Explain(ctx, err)
	}
	err = errImage
	if storage.IsImage(f.ContentType) {
		err = s.changePage(ctx, actor, id, s.projects.Hold, func(c command, _ store.Page) error {
			files, err := s.files.Take(ctx, c.tx, image, f.ID)
			if err != nil {
				return err
			}
			if len(files) == 0 {
				return httpapi.NotFound()
			}
			// The text says nothing about it yet. Whoever puts it there causes an event with that.
			return c.q.AddFiles(ctx, store.AddFilesParams{WorkspaceID: actor.WorkspaceID, PageID: id, FileIds: []uuid.UUID{f.ID}})
		})
	}
	if err != nil {
		s.files.Discard(ctx, f)
	}
	return f, err
}

// openFile returns an image to everyone who sees a page that has it. For all others there is no such
// file (INV-1).
func (s *Service) openFile(ctx context.Context, actor authz.Actor, id uuid.UUID) (f storage.File, content io.ReadSeekCloser, err error) {
	if err := s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		places, err := store.New(tx).ListFilePages(ctx, store.ListFilePagesParams{WorkspaceID: actor.WorkspaceID, FileIds: []uuid.UUID{id}})
		if err != nil {
			return err
		}
		if actor, err = s.projects.WithArchivedAccess(ctx, tx, actor); err != nil {
			return err
		}
		if !slices.ContainsFunc(places, func(p store.ListFilePagesRow) bool {
			return authz.Can(actor, authz.ProjectView, authz.Resource{WorkspaceID: actor.WorkspaceID, ProjectID: p.ProjectID})
		}) {
			return httpapi.NotFound()
		}
		files, err := s.files.Get(ctx, tx, actor.WorkspaceID, id)
		if err != nil {
			return err
		}
		if len(files) == 0 {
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

type uploadInput struct {
	Slug string    `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Page uuid.UUID `path:"page"`
	Name string    `query:"name" required:"true" maxLength:"1000" example:"empty-state.png" doc:"What the file is called. Folders and characters that nobody can see are left out, and very long names are shortened."`
	storage.Upload
}

type pageFileBody struct {
	ID   uuid.UUID `json:"id" doc:"What the block of the image in the text has as its file."`
	Name string    `json:"name" example:"empty-state.png"`
	Size int64     `json:"size" doc:"In bytes."`
}

type pageFileOutput struct {
	Body pageFileBody
}

type oneFileInput struct {
	Slug string    `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	File uuid.UUID `path:"file"`
}

func (s *Service) registerFiles(members huma.API) {
	tags := []string{"Pages"}
	huma.Register(members, huma.Operation{
		OperationID: "create-page-file", Method: http.MethodPost, Path: "/pages/{page}/files", Tags: tags,
		Summary: "Upload an image for the text of a page",
		Description: "For everyone who sees the project. The body is the PNG, JPEG, GIF or WebP image itself; for anything else the answer is 422. Nobody sees it before the text " +
			"has a block with its ID. get-instance says how large it may be; a larger one gets 413 with the code `file_too_large`. " +
			"Other codes are `disk_full`, `storage_unavailable` and `upload_interrupted`.",
		DefaultStatus: http.StatusCreated, RequestBody: storage.UploadBody(),
		Errors: append([]int{http.StatusForbidden, http.StatusConflict, http.StatusUnprocessableEntity}, storage.UploadErrors...),
	}, func(ctx context.Context, in *uploadInput) (*pageFileOutput, error) {
		f, err := s.upload(ctx, httpapi.CurrentActor(ctx), in.Page, in.Name, func() (io.Reader, error) { return in.Body(s.files.MaxBytes) })
		if err != nil {
			return nil, err
		}
		return &pageFileOutput{Body: pageFileBody{ID: f.ID, Name: f.Name, Size: f.Size}}, nil
	})

	huma.Register(members, huma.Operation{
		OperationID: "download-page-file", Method: http.MethodGet, Path: "/page-files/{file}", Tags: tags,
		Summary: "Get an image of a page", Description: "For everyone who sees a page that has it.",
		Responses: storage.FileResponse(), Errors: append([]int{http.StatusUnprocessableEntity}, storage.DownloadErrors...),
	}, func(ctx context.Context, in *oneFileInput) (*huma.StreamResponse, error) {
		f, content, err := s.openFile(ctx, httpapi.CurrentActor(ctx), in.File)
		if err != nil {
			return nil, err
		}
		return storage.Send(f, content, 0), nil
	})
}
