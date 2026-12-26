package identity

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/identity/store"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/platform/picture"
	"github.com/Moccilabs/pacetion/internal/platform/storage"
)

// NeededFiles is the storage.Owner of the pictures of people. They belong to no workspace.
func NeededFiles(ctx context.Context, tx pgx.Tx, _ uuid.UUID, ids []uuid.UUID) ([]uuid.UUID, error) {
	return store.New(tx).ListNeededPictures(ctx, ids)
}

// setPicture replaces the picture of an account.
func (s *Service) setPicture(ctx context.Context, userID uuid.UUID, upload *storage.Upload) (User, error) {
	image, err := picture.Receive(ctx, upload)
	if err != nil {
		return User{}, err
	}
	in := storage.NewFile{OwnerType: storage.Person, OwnerID: userID, Name: picture.Name("photo", image), CreatedBy: userID}
	if err := s.files.Replace(ctx, in, image, func(pgx.Tx) error { return nil }, func(tx pgx.Tx, f storage.File) (*uuid.UUID, error) {
		q := store.New(tx)
		before, err := q.LockPicture(ctx, userID)
		if err != nil {
			return nil, err
		}
		return before, q.SetPicture(ctx, store.SetPictureParams{ID: userID, PictureID: &f.ID})
	}); err != nil {
		return User{}, err
	}
	return s.GetUser(ctx, userID)
}

func (s *Service) removePicture(ctx context.Context, userID uuid.UUID) (User, error) {
	if err := s.db.InGlobal(ctx, func(tx pgx.Tx) error {
		q := store.New(tx)
		before, err := q.LockPicture(ctx, userID)
		if err != nil || before == nil {
			return err
		}
		if err := q.SetPicture(ctx, store.SetPictureParams{ID: userID}); err != nil {
			return err
		}
		return s.files.Remove(ctx, tx, uuid.Nil, *before)
	}); err != nil {
		return User{}, err
	}
	return s.GetUser(ctx, userID)
}

type setPictureInput struct {
	storage.Upload
}

func (s *Service) registerPicture(authed huma.API) {
	tags := []string{"Account"}
	huma.Register(authed, huma.Operation{
		OperationID: "set-my-picture", Method: http.MethodPut, Path: "/me/picture", Tags: tags,
		Summary: "Change the picture of the signed-in user",
		Description: "The body is a PNG, JPEG or WebP image of up to 5 MB and 40 megapixels. The server keeps a square from its middle, " +
			"at most 256 pixels wide, without metadata.",
		RequestBody: storage.UploadBody(), Errors: append([]int{http.StatusUnprocessableEntity}, storage.UploadErrors...),
	}, func(ctx context.Context, in *setPictureInput) (*userOutput, error) {
		user, err := s.setPicture(ctx, httpapi.CurrentUser(ctx).ID, &in.Upload)
		if err != nil {
			return nil, err
		}
		return &userOutput{Body: toBody(user)}, nil
	})

	huma.Register(authed, huma.Operation{
		OperationID: "remove-my-picture", Method: http.MethodDelete, Path: "/me/picture", Tags: tags,
		Summary: "Remove the picture of the signed-in user",
	}, func(ctx context.Context, _ *struct{}) (*userOutput, error) {
		user, err := s.removePicture(ctx, httpapi.CurrentUser(ctx).ID)
		if err != nil {
			return nil, err
		}
		return &userOutput{Body: toBody(user)}, nil
	})
}
