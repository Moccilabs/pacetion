// Package identity owns users, sessions and sign-in.
package identity

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/riverqueue/river"

	"github.com/Moccilabs/pacetion/internal/identity/store"
	"github.com/Moccilabs/pacetion/internal/platform/event"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/platform/mail"
	"github.com/Moccilabs/pacetion/internal/platform/storage"
	"github.com/Moccilabs/pacetion/internal/platform/tenancy"
)

const (
	maxLoginFailures = 10
	loginWindow      = 15 * time.Minute

	rememberedSession = 30 * 24 * time.Hour
	shortSession      = 24 * time.Hour

	maxUserAgentLength = 255

	// activityInterval limits how often a user's last activity is written.
	// The same goes for the last use of a session.
	activityInterval = 5 * time.Minute
)

// Invites lets people without an account in. It is implemented by the workspace module.
type Invites interface {
	// InvitedTo returns the workspace a link leads to, and the invited address, which is
	// empty when the link is for anyone. The error is a Problem if the link is not valid.
	InvitedTo(ctx context.Context, token string) (workspaceID uuid.UUID, email string, err error)
	// Join uses the link for a new account. tx is inside the workspace from InvitedTo.
	Join(ctx context.Context, tx pgx.Tx, token string, userID uuid.UUID, email string) error
	// FindInvite returns the token of an open invite for the address, or "".
	FindInvite(ctx context.Context, email string) (token string, err error)
}

// Service manages accounts, and signs users in and out.
type Service struct {
	db      *tenancy.DB
	jobs    *river.Client[pgx.Tx]
	hasher  *hasher
	invites Invites
	rule    *PasswordRule
	links   *Links
	// sendsEmail tells whether reset links go out by email. Without it, the admin of the
	// installation makes them with a command.
	sendsEmail bool
	files      *storage.Store
}

// New returns the service. jobs must know the jobs from AddJobs.
func New(db *tenancy.DB, jobs *river.Client[pgx.Tx], invites Invites, rule *PasswordRule, links *Links, sendsEmail bool, files *storage.Store) (*Service, error) {
	h, err := newHasher()
	if err != nil {
		return nil, err
	}
	return &Service{db: db, jobs: jobs, hasher: h, invites: invites, rule: rule, links: links, sendsEmail: sendsEmail, files: files}, nil
}

// User is an account.
type User struct {
	ID                uuid.UUID
	Name              string
	Email             string
	IsInstanceAdmin   bool
	Title             string // a job title, or empty
	Timezone          string // an IANA name, or empty while the user has not chosen one
	Theme             string
	PasswordChangedAt time.Time
	PictureID         *uuid.UUID
	// HasPassword is false for somebody who has only signed in with a Provider.
	HasPassword bool
	// Closed means that nobody can sign in to it any more. Only an OpenProvider closes accounts.
	Closed bool
}

// NewSession is a session that was just created. The token exists only here and
// in the user's cookie; the database keeps its hash.
type NewSession struct {
	Token string
	User  User
	// Lifetime is how long the session is valid.
	Lifetime time.Duration
}

var (
	errSetupTokenInvalid = httpapi.NewProblem(http.StatusForbidden, "setup_token_invalid",
		"This setup token is not valid. Copy the latest one from the server log.")
	errSetupCompleted = httpapi.NewProblem(http.StatusForbidden, "setup_completed",
		"Pacetion is already set up. Sign in instead.")
	errInvalidCredentials = httpapi.NewProblem(http.StatusUnauthorized, "invalid_credentials",
		"Wrong email or password.")
	errRegistrationClosed = httpapi.NewProblem(http.StatusForbidden, "registration_closed",
		"Sign-up is closed. Ask an admin for an invite.")
	errEmailTaken = httpapi.NewProblem(http.StatusConflict, "email_taken",
		"This address already has an account. Sign in to join.")
	errInvalidEmail = &huma.ErrorDetail{Location: "body.email", Message: "enter a valid email address"}
	errEmptyName    = &huma.ErrorDetail{Location: "body.name", Message: "enter a name"}
)

// SetupRequired reports whether the first account still has to be created.
func (s *Service) SetupRequired(ctx context.Context) (bool, error) {
	var hasUsers bool
	err := s.db.InGlobal(ctx, func(tx pgx.Tx) (err error) {
		hasUsers, err = store.New(tx).HasUsers(ctx)
		return err
	})
	return !hasUsers, err
}

// IssueSetupToken returns a new setup token and makes earlier ones invalid. It
// returns "" when the first account already exists.
func (s *Service) IssueSetupToken(ctx context.Context) (string, error) {
	token := newToken()
	err := s.db.InGlobal(ctx, func(tx pgx.Tx) error {
		q := store.New(tx)
		if err := q.LockSetup(ctx); err != nil {
			return err
		}
		hasUsers, err := q.HasUsers(ctx)
		if err != nil {
			return err
		}
		if hasUsers {
			token = ""
			return nil
		}
		return q.SetSetupToken(ctx, hashToken(token))
	})
	if err != nil {
		return "", fmt.Errorf("issue setup token: %w", err)
	}
	return token, nil
}

// SetupInput describes the first account.
type SetupInput struct {
	Token, Name, Email, Password, UserAgent string
}

// Setup creates the first account as admin of the installation and signs it in.
func (s *Service) Setup(ctx context.Context, in SetupInput) (NewSession, error) {
	// Check the token before hashing the password, which is expensive on purpose.
	if err := s.db.InGlobal(ctx, func(tx pgx.Tx) error { return checkSetup(ctx, store.New(tx), in.Token) }); err != nil {
		return NewSession{}, err
	}
	user, err := s.newUser(ctx, in.Name, in.Email, in.Password)
	if err != nil {
		return NewSession{}, err
	}
	user.IsInstanceAdmin = true

	var session NewSession
	err = s.db.InGlobal(ctx, func(tx pgx.Tx) error {
		q := store.New(tx)
		if err := q.LockSetup(ctx); err != nil {
			return err
		}
		// Another setup may have finished while the password was hashed.
		if err := checkSetup(ctx, q, in.Token); err != nil {
			return err
		}
		if err := q.CreateUser(ctx, user); err != nil {
			return err
		}
		if err := q.DeleteSetupToken(ctx); err != nil {
			return err
		}
		if err := event.RecordFirst(ctx, tx, event.FirstAccountCreated, user.ID); err != nil {
			return err
		}
		session, err = createSession(ctx, tx, user.ID, origin{}, in.UserAgent, shortSession)
		return err
	})
	return session, err
}

// newUser checks the input of a new account and hashes its password, which takes too
// long to do inside a transaction.
func (s *Service) newUser(ctx context.Context, name, email, password string) (user store.CreateUserParams, err error) {
	user.Name = strings.TrimSpace(name)
	var problems []error
	if user.Name == "" {
		problems = append(problems, errEmptyName)
	}
	var ok bool
	if user.Email, ok = mail.ParseAddress(email); !ok {
		problems = append(problems, errInvalidEmail)
	}
	if len(problems) > 0 {
		return user, huma.Error422UnprocessableEntity("Check the highlighted fields.", problems...)
	}
	if user.PasswordHash, err = s.hasher.hash(ctx, password); err != nil {
		return user, err
	}
	user.ID, err = uuid.NewV7()
	return user, err
}

// SignUpInput describes the account of someone who was invited.
type SignUpInput struct {
	Token, Name, Email, Password, UserAgent string
}

// SignUp creates an account for someone who holds an invite or a join link, adds it
// to that workspace and signs it in.
func (s *Service) SignUp(ctx context.Context, in SignUpInput) (NewSession, error) {
	if in.Token == "" {
		return NewSession{}, errRegistrationClosed
	}
	workspaceID, invited, err := s.invites.InvitedTo(ctx, in.Token)
	if err != nil {
		return NewSession{}, err
	}
	if invited != "" {
		if in.Email != "" && mail.NormalizeAddress(in.Email) != invited {
			return NewSession{}, huma.Error422UnprocessableEntity("Check the highlighted fields.",
				&huma.ErrorDetail{Location: "body.email", Message: "this invite is for " + invited})
		}
		in.Email = invited
	}
	if err := s.db.InGlobal(ctx, func(tx pgx.Tx) error { return s.rule.checkNewAccount(ctx, tx) }); err != nil {
		return NewSession{}, err
	}
	user, err := s.newUser(ctx, in.Name, in.Email, in.Password)
	if err != nil {
		return NewSession{}, err
	}

	var session NewSession
	err = s.db.InWorkspace(ctx, workspaceID, func(tx pgx.Tx) error {
		q := store.New(tx)
		if err := s.rule.checkNewAccount(ctx, tx); err != nil {
			return err
		}
		if err := q.CreateUser(ctx, user); err != nil {
			return err
		}
		// The link may have been used or revoked while the password was hashed. This
		// checks it again, and an error takes the account back.
		if err := s.invites.Join(ctx, tx, in.Token, user.ID, user.Email); err != nil {
			return err
		}
		session, err = createSession(ctx, tx, user.ID, origin{}, in.UserAgent, shortSession)
		return err
	})
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.ConstraintName == "users_email_key" {
		return NewSession{}, errEmailTaken
	}
	return session, err
}

func checkSetup(ctx context.Context, q *store.Queries, token string) error {
	hasUsers, err := q.HasUsers(ctx)
	if err != nil {
		return err
	}
	if hasUsers {
		return errSetupCompleted
	}
	want, err := q.GetSetupToken(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return errSetupTokenInvalid
	}
	if err != nil {
		return err
	}
	if subtle.ConstantTimeCompare(want, hashToken(strings.TrimSpace(token))) != 1 {
		return errSetupTokenInvalid
	}
	return nil
}

// LoginInput holds what a user typed to sign in.
type LoginInput struct {
	Email, Password, UserAgent string
	// Remember keeps the session after the browser closes.
	Remember bool
}

// Login checks the password and creates a session. An unknown email and a wrong
// password give the same error after the same amount of work.
func (s *Service) Login(ctx context.Context, in LoginInput) (NewSession, error) {
	checked, err := s.checkPassword(ctx, mail.NormalizeAddress(in.Email), in.Password)
	if err != nil {
		return NewSession{}, err
	}
	refuse := func() error {
		if err := s.recordRefused(ctx, checked.userID, event.SignInFailed, methodPassword, reasonWrongPassword); err != nil {
			return err
		}
		return errInvalidCredentials
	}
	if !checked.ok {
		return NewSession{}, refuse()
	}
	lifetime := shortSession
	if in.Remember {
		lifetime = rememberedSession
	}
	var session NewSession
	refused := false
	err = s.db.InGlobal(ctx, func(tx pgx.Tx) error {
		q := store.New(tx)
		// A new password ends every session. Without this check, a sign-in that started
		// before the change could still open one with the old password.
		current, err := q.LockPassword(ctx, checked.userID)
		if err != nil {
			return err
		}
		if current != checked.hash {
			return errInvalidCredentials
		}
		if err := q.DeleteLoginAttempt(ctx, checked.attemptID); err != nil {
			return err
		}
		// Only somebody with the right password learns this. It is not a failed attempt.
		if refused, err = s.rule.refuses(ctx, tx, checked.userID); err != nil {
			return err
		}
		if refused {
			return record(ctx, tx, event.SignInFailed, checked.userID,
				map[string]event.Change{"method": {New: methodPassword}, "reason": {New: reasonSSORequired}})
		}
		session, err = createSession(ctx, tx, checked.userID, origin{}, in.UserAgent, lifetime)
		return err
	})
	switch {
	case errors.Is(err, errInvalidCredentials):
		err = refuse()
	case err == nil && refused:
		err = errSSORequired
	}
	return session, err
}

// checkedPassword is the result of one guess, which counts as failed until the caller
// deletes the attempt.
type checkedPassword struct {
	ok        bool
	userID    uuid.UUID
	hash      string // the one that the password was compared with
	attemptID uuid.UUID
}

// checkPassword compares a password with the one of an account. It returns a 429 when there
// were too many wrong guesses, and takes equally long whether the account exists or not.
func (s *Service) checkPassword(ctx context.Context, email, password string) (checkedPassword, error) {
	attemptID, err := uuid.NewV7()
	if err != nil {
		return checkedPassword{}, err
	}

	// Count the attempt before checking it. Parallel guesses would otherwise all
	// pass the limit while the first ones are still being checked.
	var user store.GetUserByEmailRow
	found := true
	err = s.db.InGlobal(ctx, func(tx pgx.Tx) error {
		q := store.New(tx)
		if err := q.LockLoginAttempts(ctx, email); err != nil {
			return err
		}
		seconds, err := q.LoginRetryAfter(ctx, store.LoginRetryAfterParams{
			Email: email, TimeWindow: loginWindow, MaxAttempts: maxLoginFailures,
		})
		if err != nil {
			return err
		}
		if seconds > 0 {
			return tooManyAttempts(int(seconds))
		}
		if err := q.AddLoginAttempt(ctx, store.AddLoginAttemptParams{ID: attemptID, Email: email}); err != nil {
			return err
		}
		user, err = q.GetUserByEmail(ctx, email)
		if errors.Is(err, pgx.ErrNoRows) {
			found = false
			return nil
		}
		return err
	})
	if err != nil {
		return checkedPassword{}, err
	}

	hash := user.PasswordHash
	if hash == "" { // no password fits an account without one
		found = false
	}
	if !found {
		hash = s.hasher.dummy
	}
	matches, err := s.hasher.verify(ctx, password, hash)
	return checkedPassword{ok: found && matches, userID: user.ID, hash: hash, attemptID: attemptID}, err
}

func tooManyAttempts(retryAfterSeconds int) error {
	minutes := (retryAfterSeconds + 59) / 60
	unit := "minutes"
	if minutes == 1 {
		unit = "minute"
	}
	problem := httpapi.NewProblem(http.StatusTooManyRequests, "too_many_attempts",
		fmt.Sprintf("Too many failed attempts. Try again in %d %s.", minutes, unit))
	return huma.ErrorWithHeaders(problem, http.Header{"Retry-After": {strconv.Itoa(retryAfterSeconds)}})
}

// Authenticate implements httpapi.Authenticate.
func (s *Service) Authenticate(ctx context.Context, token string) (httpapi.User, bool, error) {
	var user store.GetSessionUserRow
	err := s.db.ReadGlobal(func(q tenancy.Querier) (err error) {
		user, err = store.New(q).GetSessionUser(ctx, store.GetSessionUserParams{ActivityInterval: activityInterval, TokenHash: hashToken(token)})
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return httpapi.User{}, false, nil
	}
	if err != nil {
		return httpapi.User{}, false, fmt.Errorf("look up session: %w", err)
	}
	if user.ActivityDue || user.SessionDue {
		if err := s.recordUse(ctx, user); err != nil {
			return httpapi.User{}, false, fmt.Errorf("record the use of a session: %w", err)
		}
	}
	return httpapi.User{ID: user.ID, SessionID: user.SessionID, IsInstanceAdmin: user.IsInstanceAdmin}, true, nil
}

func (s *Service) recordUse(ctx context.Context, user store.GetSessionUserRow) error {
	return s.db.InGlobal(ctx, func(tx pgx.Tx) error {
		q := store.New(tx)
		if user.ActivityDue {
			if err := q.RecordActivity(ctx, store.RecordActivityParams{ID: user.ID, ActivityInterval: activityInterval}); err != nil {
				return err
			}
		}
		if user.SessionDue {
			return q.RecordSessionUse(ctx, store.RecordSessionUseParams{ID: user.SessionID, ActivityInterval: activityInterval})
		}
		return nil
	})
}

// GetUser returns one account.
func (s *Service) GetUser(ctx context.Context, id uuid.UUID) (User, error) {
	var row store.GetUserRow
	err := s.db.InGlobal(ctx, func(tx pgx.Tx) (err error) {
		row, err = store.New(tx).GetUser(ctx, id)
		return err
	})
	return User(row), err
}

// origin says who proved the identity at the start of a session. It is empty for a password.
type origin struct {
	provider string // the name of a Provider
	session  string // the one at the provider that ends together with this one, if any
}

func createSession(ctx context.Context, tx pgx.Tx, userID uuid.UUID, from origin, userAgent string, lifetime time.Duration) (NewSession, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return NewSession{}, err
	}
	q, token := store.New(tx), newToken()
	if err := q.CreateSession(ctx, store.CreateSessionParams{
		ID: id, UserID: userID, TokenHash: hashToken(token), UserAgent: cleanUserAgent(userAgent),
		Provider: from.provider, ProviderSession: from.session, Lifetime: lifetime,
	}); err != nil {
		return NewSession{}, err
	}
	if err := record(ctx, tx, event.SignedIn, userID, map[string]event.Change{"method": {New: method(from.provider)}}); err != nil {
		return NewSession{}, err
	}
	user, err := q.GetUser(ctx, userID)
	return NewSession{Token: token, User: User(user), Lifetime: lifetime}, err
}

type cleanupArgs struct{}

func (cleanupArgs) Kind() string { return "identity.cleanup" }

type cleanupWorker struct {
	river.WorkerDefaults[cleanupArgs]
	db   *tenancy.DB
	rule *PasswordRule
}

func (w *cleanupWorker) Work(ctx context.Context, _ *river.Job[cleanupArgs]) error {
	return w.db.InGlobal(ctx, func(tx pgx.Tx) error {
		// This finds people who were an owner when they signed in, and are not any more. It comes
		// first, because it locks the rule before any session, like Set. In another order, the two
		// could wait for each other.
		if err := w.rule.endPasswordSessions(ctx, tx); err != nil {
			return err
		}
		q := store.New(tx)
		if _, err := q.DeleteExpiredSessions(ctx); err != nil {
			return err
		}
		if _, err := q.DeleteExpiredPasswordResets(ctx); err != nil {
			return err
		}
		if _, err := q.DeleteExpiredPendingIdentities(ctx); err != nil {
			return err
		}
		if _, err := q.DeleteOldEndedProviderSessions(ctx, endedSessionsKept); err != nil {
			return err
		}
		_, err := q.DeleteOldLoginAttempts(ctx, loginWindow)
		return err
	})
}

// AddJobs registers the jobs that send reset links and record failed sign-ins, and the hourly
// removal of expired sessions, reset links, old sign-in attempts, and sessions that go against the
// rule. mailer is nil when the installation sends no email.
func AddJobs(cfg *river.Config, db *tenancy.DB, rule *PasswordRule, links *Links, mailer Mailer) error {
	cfg.PeriodicJobs = append(cfg.PeriodicJobs, river.NewPeriodicJob(river.PeriodicInterval(time.Hour),
		func() (river.JobArgs, *river.InsertOpts) { return cleanupArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: true}))
	return errors.Join(
		river.AddWorkerSafely(cfg.Workers, &cleanupWorker{db: db, rule: rule}),
		river.AddWorkerSafely(cfg.Workers, &refusedWorker{db: db}),
		river.AddWorkerSafely(cfg.Workers, &resetEmailWorker{db: db, rule: rule, links: links, mailer: mailer}),
	)
}

func newToken() string {
	b := make([]byte, 32)
	rand.Read(b) // never fails: crypto/rand aborts the program instead
	return base64.RawURLEncoding.EncodeToString(b)
}

// hashToken needs no salt or slow hash, because tokens are 256 random bits.
func hashToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

func cleanUserAgent(s string) string {
	s = strings.ToValidUTF8(s, "")
	if runes := []rune(s); len(runes) > maxUserAgentLength {
		s = string(runes[:maxUserAgentLength])
	}
	return s
}
