package workspace

import (
	"context"
	"errors"
	"io"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/event"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/platform/picture"
	"github.com/Moccilabs/pacetion/internal/platform/storage"
	"github.com/Moccilabs/pacetion/internal/workspace/store"
)

// FileOwner is the type of owner of a logo.
const FileOwner = "workspace"

// NeededFiles is the storage.Owner of logos.
func NeededFiles(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, ids []uuid.UUID) ([]uuid.UUID, error) {
	logo, err := store.New(tx).GetLogo(ctx, workspaceID)
	if err != nil || logo == nil {
		return nil, err
	}
	return []uuid.UUID{*logo}, nil
}

// setLogo replaces the logo and returns the workspace. version is the one the actor has seen.
func (s *Service) setLogo(ctx context.Context, actor authz.Actor, version int32, upload *storage.Upload) (w Workspace, err error) {
	if err := require(actor, authz.WorkspaceManage); err != nil {
		return w, err
	}
	image, err := picture.Receive(ctx, upload)
	if err != nil {
		return w, err
	}
	in := storage.NewFile{WorkspaceID: actor.WorkspaceID, OwnerType: FileOwner, OwnerID: actor.WorkspaceID, Name: picture.Name("logo", image), CreatedBy: actor.UserID}
	err = s.files.Replace(ctx, in, image, func(tx pgx.Tx) error {
		return s.logoIn(ctx, tx, actor, version, func(*store.Queries, store.Workspace, authz.Actor) error { return nil })
	}, func(tx pgx.Tx, f storage.File) (before *uuid.UUID, err error) {
		err = s.logoIn(ctx, tx, actor, version, func(q *store.Queries, row store.Workspace, actor authz.Actor) error {
			before = row.LogoID
			w, err = s.saveLogo(ctx, tx, q, actor, row, &f.ID)
			return err
		})
		return before, err
	})
	return w, err
}

// removeLogo gives the workspace back the logo that is made of its name.
func (s *Service) removeLogo(ctx context.Context, actor authz.Actor, version int32) (w Workspace, err error) {
	err = s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		return s.logoIn(ctx, tx, actor, version, func(q *store.Queries, row store.Workspace, actor authz.Actor) error {
			if row.LogoID == nil {
				w = fromRow(row, actor.Role)
				return nil
			}
			if w, err = s.saveLogo(ctx, tx, q, actor, row, nil); err != nil {
				return err
			}
			return s.files.Remove(ctx, tx, actor.WorkspaceID, *row.LogoID)
		})
	})
	return w, err
}

// logoIn runs fn if the actor may change the settings and has seen the latest version of them.
func (s *Service) logoIn(ctx context.Context, tx pgx.Tx, actor authz.Actor, version int32, fn func(q *store.Queries, row store.Workspace, actor authz.Actor) error) error {
	return changeIn(ctx, tx, actor, func(tx pgx.Tx, q *store.Queries, actor authz.Actor) error {
		if err := require(actor, authz.WorkspaceManage); err != nil {
			return err
		}
		row, err := q.GetWorkspace(ctx, actor.WorkspaceID)
		if err != nil {
			return err
		}
		if row.Version != version {
			return errSettingsChanged
		}
		return fn(q, row, actor)
	})
}

func (s *Service) saveLogo(ctx context.Context, tx pgx.Tx, q *store.Queries, actor authz.Actor, row store.Workspace, logo *uuid.UUID) (Workspace, error) {
	saved, err := q.SetLogo(ctx, store.SetLogoParams{ID: row.ID, LogoID: logo})
	if err != nil {
		return Workspace{}, err
	}
	return fromRow(saved, actor.Role), s.publishWorkspace(ctx, tx, event.WorkspaceUpdated, row.ID, row.Name, actor.UserID,
		map[string]event.Change{"logo_id": {Old: row.LogoID, New: logo}})
}

// openLogo returns the logo of a workspace in which the actor is.
func (s *Service) openLogo(ctx context.Context, actor authz.Actor, id uuid.UUID) (f storage.File, content io.ReadSeekCloser, err error) {
	err = s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		logo, err := store.New(tx).GetLogo(ctx, actor.WorkspaceID)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && (logo == nil || *logo != id) {
			return httpapi.NotFound()
		}
		if err != nil {
			return err
		}
		files, err := s.files.Get(ctx, tx, actor.WorkspaceID, id)
		if err == nil && len(files) == 0 {
			err = httpapi.NotFound()
		}
		if err == nil {
			f = files[0]
		}
		return err
	})
	if err != nil {
		return f, nil, err
	}
	content, err = s.files.Open(ctx, f)
	return f, content, storage.Explain(ctx, err)
}

type setLogoInput struct {
	Slug    string `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Version int32  `query:"version" required:"true" doc:"The version of the settings that the change is based on."`
	storage.Upload
}

type removeLogoInput struct {
	Slug    string `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Version int32  `query:"version" required:"true" doc:"The version of the settings that the change is based on."`
}

type getLogoInput struct {
	Slug string    `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Logo uuid.UUID `path:"logo" doc:"logo_id of the workspace."`
}

func (s *Service) registerLogo(members huma.API) {
	tags := []string{"Workspaces"}
	huma.Register(members, huma.Operation{
		OperationID: "set-workspace-logo", Method: http.MethodPut, Path: "/logo", Tags: tags,
		Summary: "Change the logo of a workspace",
		Description: "The body is a PNG, JPEG or WebP image of up to 5 MB and 40 megapixels. The server keeps a square from its middle, " +
			"at most 256 pixels wide, without metadata. An outdated version gets 409 with the code `version_conflict`.",
		RequestBody: storage.UploadBody(), Errors: append([]int{http.StatusForbidden, http.StatusConflict, http.StatusUnprocessableEntity}, storage.UploadErrors...),
	}, func(ctx context.Context, in *setLogoInput) (*workspaceOutput, error) {
		w, err := s.setLogo(ctx, httpapi.CurrentActor(ctx), in.Version, &in.Upload)
		if err != nil {
			return nil, err
		}
		return &workspaceOutput{Body: toBody(w)}, nil
	})

	huma.Register(members, huma.Operation{
		OperationID: "remove-workspace-logo", Method: http.MethodDelete, Path: "/logo", Tags: tags,
		Summary: "Remove the logo of a workspace", Description: "An outdated version gets 409 with the code `version_conflict`.",
		Errors: []int{http.StatusForbidden, http.StatusConflict, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *removeLogoInput) (*workspaceOutput, error) {
		w, err := s.removeLogo(ctx, httpapi.CurrentActor(ctx), in.Version)
		if err != nil {
			return nil, err
		}
		return &workspaceOutput{Body: toBody(w)}, nil
	})

	huma.Register(members, huma.Operation{
		OperationID: "get-workspace-logo", Method: http.MethodGet, Path: "/logo/{logo}", Tags: tags,
		Summary: "Get the logo of a workspace", Description: "A new logo has a new address, so browsers may keep this one.",
		Responses: storage.FileResponse(), Errors: append([]int{http.StatusUnprocessableEntity}, storage.DownloadErrors...),
	}, func(ctx context.Context, in *getLogoInput) (*huma.StreamResponse, error) {
		f, content, err := s.openLogo(ctx, httpapi.CurrentActor(ctx), in.Logo)
		if err != nil {
			return nil, err
		}
		return storage.Send(f, content, picture.Keep), nil
	})
}
