package identity

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/identity/store"
	"github.com/Moccilabs/pacetion/internal/platform/event"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/platform/timezone"
)

var (
	errWrongPassword   = httpapi.NewProblem(http.StatusForbidden, "wrong_password", "This is not your current password.")
	errSessionNotFound = httpapi.NotFound()
)

// AccountChange holds the fields that change. The others are nil.
type AccountChange struct {
	Name, Title, Timezone, Theme *string
}

// UpdateUser changes the account and returns it.
func (s *Service) UpdateUser(ctx context.Context, id uuid.UUID, in AccountChange) (User, error) {
	var problems []error
	if in.Name != nil {
		name := strings.TrimSpace(*in.Name)
		in.Name = &name
		if name == "" {
			problems = append(problems, errEmptyName)
		}
	}
	if in.Title != nil {
		title := strings.TrimSpace(*in.Title)
		in.Title = &title
	}
	if in.Timezone != nil && *in.Timezone != "" && !timezone.Valid(*in.Timezone) {
		problems = append(problems, &huma.ErrorDetail{Location: "body.timezone", Message: "choose a timezone from the list"})
	}
	if len(problems) > 0 {
		return User{}, huma.Error422UnprocessableEntity("Check the highlighted fields.", problems...)
	}
	var row store.GetUserRow
	err := s.db.InGlobal(ctx, func(tx pgx.Tx) (err error) {
		q := store.New(tx)
		if _, err := q.UpdateUser(ctx, store.UpdateUserParams{
			ID: id, Name: in.Name, Title: in.Title, Timezone: in.Timezone, Theme: in.Theme,
		}); err != nil {
			return err
		}
		row, err = q.GetUser(ctx, id)
		return err
	})
	return User(row), err
}

// ChangePassword replaces the password of someone who knows the current one, and ends
// all of their sessions but this one. Wrong guesses count towards the sign-in limit:
// whoever finds an unlocked screen must not be able to try passwords here.
func (s *Service) ChangePassword(ctx context.Context, userID, sessionID uuid.UUID, current, changed string) error {
	user, err := s.GetUser(ctx, userID)
	if err != nil {
		return err
	}
	checked, err := s.checkPassword(ctx, user.Email, current)
	if err != nil {
		return err
	}
	if !checked.ok {
		if err := s.recordRefused(ctx, userID, event.PasswordRefused, methodPassword, reasonWrongPassword); err != nil {
			return err
		}
		return errWrongPassword
	}
	hash, err := s.hasher.hash(ctx, changed)
	if err != nil {
		return err
	}
	return s.db.InGlobal(ctx, func(tx pgx.Tx) error {
		q := store.New(tx)
		// Open reset links end too: someone else may have asked for one. They come before the
		// account, in the same order as in ResetPassword, so that the two never wait for each other.
		if err := q.ClosePasswordResets(ctx, user.Email); err != nil {
			return err
		}
		locked, err := q.LockPasswordForChange(ctx, userID)
		if err != nil {
			return err
		}
		if locked != checked.hash { // changed while this request checked the old one
			return errWrongPassword
		}
		if err := q.DeleteLoginAttempt(ctx, checked.attemptID); err != nil {
			return err
		}
		if err := q.SetPassword(ctx, store.SetPasswordParams{ID: userID, PasswordHash: hash}); err != nil {
			return err
		}
		if err := recordNewPassword(ctx, tx, userID, methodPassword); err != nil {
			return err
		}
		_, err = deleteOtherSessions(ctx, tx, userID, sessionID, userID, reasonNewPassword)
		return err
	})
}

// Session is a browser in which the user is signed in.
type Session struct {
	ID         uuid.UUID
	UserAgent  string
	CreatedAt  time.Time
	LastUsedAt time.Time // accurate to activityInterval
	Provider   string    // which one proved the identity, or empty for a password
}

// sessions returns the user's sessions, the current one first and then the newest.
func (s *Service) sessions(ctx context.Context, userID, current uuid.UUID, cursor string, limit int) (items []Session, next string, err error) {
	before, err := httpapi.DecodeCursor(cursor)
	if err != nil {
		return nil, "", err
	}
	var rows []store.ListSessionsRow
	err = s.db.InGlobal(ctx, func(tx pgx.Tx) (err error) {
		rows, err = store.New(tx).ListSessions(ctx, store.ListSessionsParams{
			UserID: userID, Current: current, Before: before, MaxRows: int32(limit + 1), // one more tells whether there is a next page
		})
		return err
	})
	if err != nil {
		return nil, "", err
	}
	if len(rows) > limit {
		rows = rows[:limit]
		last := rows[limit-1].ID
		if last == current {
			last = uuid.Max // it is not in its place, so all others are still to come
		}
		next = httpapi.EncodeCursor(last)
	}
	items = make([]Session, len(rows))
	for i, row := range rows {
		items[i] = Session(row)
	}
	return items, next, nil
}

// Logout ends the session of the request. Someone else may have ended it a moment earlier.
func (s *Service) Logout(ctx context.Context, userID, sessionID uuid.UUID) error {
	err := s.endSession(ctx, userID, sessionID, reasonSignedOut)
	if errors.Is(err, errSessionNotFound) {
		return nil
	}
	return err
}

// EndSession signs one browser of the user out. Another user's session is not found.
func (s *Service) EndSession(ctx context.Context, userID, sessionID uuid.UUID) error {
	return s.endSession(ctx, userID, sessionID, reasonRevoked)
}

func (s *Service) endSession(ctx context.Context, userID, sessionID uuid.UUID, reason string) error {
	return s.db.InGlobal(ctx, func(tx pgx.Tx) error {
		q := store.New(tx)
		if err := q.LockAccount(ctx, userID); err != nil {
			return err
		}
		ended, err := q.DeleteSession(ctx, store.DeleteSessionParams{ID: sessionID, UserID: userID})
		if err != nil {
			return err
		}
		if len(ended) == 0 {
			return errSessionNotFound
		}
		if err := s.endAtProvider(ctx, tx, ended); err != nil {
			return err
		}
		if err := recordEnded(ctx, tx, userID, userID, reason, int64(len(ended))); err != nil {
			return err
		}
		return event.AnnounceSessionEnded(ctx, tx, userID)
	})
}

// endOtherSessions signs the user out everywhere else.
func (s *Service) endOtherSessions(ctx context.Context, userID, kept uuid.UUID) error {
	return s.db.InGlobal(ctx, func(tx pgx.Tx) error {
		if err := store.New(tx).LockAccount(ctx, userID); err != nil {
			return err
		}
		ended, err := deleteOtherSessions(ctx, tx, userID, kept, userID, reasonRevoked)
		if err != nil {
			return err
		}
		return s.endAtProvider(ctx, tx, ended)
	})
}

// deleteOtherSessions ends every session of the user but one, also for the pages that are
// open in them. No session has the ID uuid.Nil. It returns what the sessions are called at the
// provider, with "" for those that have no name there.
func deleteOtherSessions(ctx context.Context, tx pgx.Tx, userID, kept, actorID uuid.UUID, reason string) ([]string, error) {
	ended, err := store.New(tx).DeleteOtherSessions(ctx, store.DeleteOtherSessionsParams{UserID: userID, Kept: kept})
	if err != nil {
		return nil, err
	}
	if err := recordEnded(ctx, tx, userID, actorID, reason, int64(len(ended))); err != nil {
		return nil, err
	}
	return ended, event.AnnounceSessionEnded(ctx, tx, userID)
}

// IsSignedIn reports whether a session that was valid still is. Unlike Authenticate it does
// not count as activity: a page that is only open keeps nobody signed in.
func (s *Service) IsSignedIn(ctx context.Context, sessionID uuid.UUID) (ok bool, err error) {
	err = s.db.InGlobal(ctx, func(tx pgx.Tx) (err error) {
		ok, err = store.New(tx).HasSession(ctx, sessionID)
		return err
	})
	return ok, err
}
