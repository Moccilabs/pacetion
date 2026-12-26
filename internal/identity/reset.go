package identity

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/Moccilabs/pacetion/internal/identity/store"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/platform/mail"
	"github.com/Moccilabs/pacetion/internal/platform/signedid"
	"github.com/Moccilabs/pacetion/internal/platform/tenancy"
)

const (
	resetLifetime = time.Hour
	// At most this many emails go to one address within the window.
	maxResetEmails = 3
	resetWindow    = 15 * time.Minute

	// resetLink is both the purpose of a token and the first part of its web address.
	resetLink = "reset-password"
)

var (
	errResetInvalid = httpapi.NewProblem(http.StatusGone, "reset_invalid",
		"This link has expired, was already used, or was replaced by a newer one.")
	errEmailDisabled = httpapi.NewProblem(http.StatusConflict, "email_disabled",
		"This installation sends no email. Ask the person who manages it for a reset link.")
	errUnknownEmail = errors.New("no account has this email address")
)

// Links builds and reads the links that let people choose a new password.
type Links struct {
	signer  *signedid.Signer
	baseURL *url.URL
}

// NewLinks returns links to the web app at baseURL.
func NewLinks(signer *signedid.Signer, baseURL *url.URL) *Links {
	return &Links{signer: signer, baseURL: baseURL}
}

func (l *Links) url(id uuid.UUID) string {
	return l.baseURL.JoinPath(resetLink, l.signer.Token(resetLink, id)).String()
}

func (l *Links) parse(token string) (uuid.UUID, error) {
	ids, ok := l.signer.Parse(resetLink, token, 1)
	if !ok {
		return uuid.UUID{}, errResetInvalid
	}
	return ids[0], nil
}

// RequestReset emails a link for a new password. The caller learns nothing about whether
// the account exists or the limit is reached: for an unknown address, this does the same
// work up to and including the job, which then finds nobody to write to.
func (s *Service) RequestReset(ctx context.Context, address string) error {
	if !s.sendsEmail {
		return errEmailDisabled
	}
	email, ok := mail.ParseAddress(address)
	if !ok {
		return huma.Error422UnprocessableEntity("Check the highlighted fields.", errInvalidEmail)
	}
	return s.db.InGlobal(ctx, func(tx pgx.Tx) error {
		q := store.New(tx)
		if err := q.LockPasswordResets(ctx, email); err != nil {
			return err
		}
		sent, err := q.CountEmailedResets(ctx, store.CountEmailedResetsParams{Email: email, TimeWindow: resetWindow})
		if err != nil {
			return err
		}
		if sent >= maxResetEmails {
			return nil // the link from the last email keeps working
		}
		var userID *uuid.UUID
		user, err := q.GetUserByEmail(ctx, email)
		if err == nil {
			userID = &user.ID
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		id, err := newReset(ctx, q, email, userID, true)
		if err != nil {
			return err
		}
		_, err = s.jobs.InsertTx(ctx, tx, resetEmailArgs{ResetID: id}, nil)
		return err
	})
}

// IssueResetLink returns a link for a new password, for the admin of the installation to
// pass on.
func (s *Service) IssueResetLink(ctx context.Context, address string) (string, error) {
	email := mail.NormalizeAddress(address)
	var id uuid.UUID
	err := s.db.InGlobal(ctx, func(tx pgx.Tx) error {
		q := store.New(tx)
		if err := q.LockPasswordResets(ctx, email); err != nil {
			return err
		}
		user, err := q.GetUserByEmail(ctx, email)
		if errors.Is(err, pgx.ErrNoRows) {
			return errUnknownEmail
		}
		if err != nil {
			return err
		}
		id, err = newReset(ctx, q, email, &user.ID, false)
		return err
	})
	if err != nil {
		return "", err
	}
	return s.links.url(id), nil
}

// newReset replaces the open link for the address, if there is one.
func newReset(ctx context.Context, q *store.Queries, email string, userID *uuid.UUID, emailed bool) (uuid.UUID, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return id, err
	}
	if err := q.ClosePasswordResets(ctx, email); err != nil {
		return id, err
	}
	return id, q.CreatePasswordReset(ctx, store.CreatePasswordResetParams{
		ID: id, Email: email, UserID: userID, Emailed: emailed, Lifetime: resetLifetime,
	})
}

// checkReset returns a 410 unless the link still works.
func (s *Service) checkReset(ctx context.Context, token string) error {
	id, err := s.links.parse(token)
	if err != nil {
		return err
	}
	err = s.db.InGlobal(ctx, func(tx pgx.Tx) error {
		_, err := s.openReset(ctx, tx, id)
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return errResetInvalid
	}
	return err
}

// openReset checks that a link still works, and tells whether its owner has to use a Provider. Then
// a link from an email only works for an account without a password: it needs one to be connected to
// another identity. Signing in with that password is refused as before.
func (s *Service) openReset(ctx context.Context, tx pgx.Tx, id uuid.UUID) (ssoRequired bool, err error) {
	reset, err := store.New(tx).GetOpenPasswordReset(ctx, id)
	if err != nil {
		return false, err
	}
	refused, err := s.rule.refuses(ctx, tx, reset.UserID)
	if err == nil && refused && reset.Emailed && reset.HasPassword {
		err = errSSORequired
	}
	return refused, err
}

// ResetPassword uses up the link, sets the password and ends every session of the account.
// It also lifts the sign-in limit, which may be why the person asked for a link. ssoRequired tells
// that the password only serves to connect the account, and not to sign in.
func (s *Service) ResetPassword(ctx context.Context, token, password string) (ssoRequired bool, err error) {
	// Check the link before hashing the password, which is expensive on purpose.
	if err := s.checkReset(ctx, token); err != nil {
		return false, err
	}
	id, err := s.links.parse(token)
	if err != nil {
		return false, err
	}
	hash, err := s.hasher.hash(ctx, password)
	if err != nil {
		return false, err
	}
	err = s.db.InGlobal(ctx, func(tx pgx.Tx) (err error) {
		if ssoRequired, err = s.openReset(ctx, tx, id); errors.Is(err, pgx.ErrNoRows) {
			return errResetInvalid
		} else if err != nil {
			return err
		}
		q := store.New(tx)
		taken, err := q.TakePasswordReset(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return errResetInvalid
		}
		if err != nil {
			return err
		}
		if _, err := q.LockPasswordForChange(ctx, *taken.UserID); err != nil {
			return err
		}
		if err := q.SetPassword(ctx, store.SetPasswordParams{ID: *taken.UserID, PasswordHash: hash}); err != nil {
			return err
		}
		if err := q.DeleteLoginAttemptsOf(ctx, taken.Email); err != nil {
			return err
		}
		if err := recordNewPassword(ctx, tx, *taken.UserID, methodResetLink); err != nil {
			return err
		}
		_, err = deleteOtherSessions(ctx, tx, *taken.UserID, uuid.Nil, *taken.UserID, reasonNewPassword)
		return err
	})
	return ssoRequired, err
}

// Mailer sends one email.
type Mailer interface {
	Send(ctx context.Context, m mail.Message) error
}

// resetEmailArgs has no link: jobs stay in the database after they ran.
type resetEmailArgs struct {
	ResetID uuid.UUID `json:"reset_id"`
}

func (resetEmailArgs) Kind() string { return "identity.reset_email" }

type resetEmailWorker struct {
	river.WorkerDefaults[resetEmailArgs]
	db     *tenancy.DB
	rule   *PasswordRule
	links  *Links
	mailer Mailer
}

func (w *resetEmailWorker) Work(ctx context.Context, job *river.Job[resetEmailArgs]) error {
	if w.mailer == nil {
		return river.JobCancel(errors.New("SMTP is no longer configured"))
	}
	var reset store.GetOpenPasswordResetRow
	var refused bool
	err := w.db.InGlobal(ctx, func(tx pgx.Tx) (err error) {
		if reset, err = store.New(tx).GetOpenPasswordReset(ctx, job.Args.ResetID); err != nil {
			return err
		}
		refused, err = w.rule.refuses(ctx, tx, reset.UserID)
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil // nobody has the address, or the link expired or was replaced before the email went out
	}
	if err != nil {
		return fmt.Errorf("load reset link: %w", err)
	}
	if refused && reset.HasPassword {
		return w.mailer.Send(ctx, mail.Message{
			To:      reset.Email,
			Subject: "Sign in to Pacetion with SSO",
			Text: fmt.Sprintf(`Someone asked for a new password for your Pacetion account.

You do not need one: your organization signs in with SSO. Open this page and choose "Continue with SSO":

%s

If you did not ask for a password, you can ignore this email.
`, w.links.baseURL.JoinPath("sign-in")),
		})
	}
	return w.mailer.Send(ctx, mail.Message{
		To:      reset.Email,
		Subject: "Choose a new password for Pacetion",
		Text: fmt.Sprintf(`Someone asked for a new password for your Pacetion account.

Open this link to choose one:

%s

The link works once, for 1 hour. If you did not ask for it, you can ignore this email. Your password stays as it is.
`, w.links.url(job.Args.ResetID)),
	})
}
