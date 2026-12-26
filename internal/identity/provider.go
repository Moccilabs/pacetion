package identity

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/Moccilabs/pacetion/internal/identity/store"
	"github.com/Moccilabs/pacetion/internal/platform/event"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/platform/mail"
)

// Provider proves who somebody is, instead of a password (AD-10). That is all it does: accounts,
// sessions, workspaces and roles stay in the core. It reports what it proved to SignIn.
type Provider interface {
	// Name is stored with identities and sessions, and is the name of the feature in
	// GET /instance. It never changes.
	Name() string
	// Offered tells whether people can sign in with it at the moment.
	Offered(ctx context.Context) (bool, error)
}

// Owners knows who owns a workspace that was created before a time. It is implemented by the
// workspace module.
type Owners interface {
	Owners(ctx context.Context, tx pgx.Tx, createdBefore time.Time) ([]uuid.UUID, error)
}

// PasswordRule decides who may use a password. That is everyone, until a Provider is required.
// Admins of the installation always may, and so may owners of a workspace that is older than the
// rule, so that somebody can still get in when the provider does not work. A newer one does not
// count: everyone can create a workspace, and would get around the rule that way.
type PasswordRule struct {
	owners   Owners
	provider Provider
}

// NewPasswordRule returns the rule. provider is nil if there is none, as in the core.
func NewPasswordRule(owners Owners, provider Provider) *PasswordRule {
	return &PasswordRule{owners: owners, provider: provider}
}

var (
	errSSORequired = httpapi.NewProblem(http.StatusForbidden, "sso_required",
		"Your organization signs in with SSO, so passwords are not accepted here. Continue with SSO. "+
			"If that is out of order, an admin of this installation can help.")
	errConnectExpired = httpapi.NewProblem(http.StatusGone, "connect_expired",
		"This took too long. Sign in with SSO again.")
	errPasswordOfAccount = httpapi.NewProblem(http.StatusForbidden, "wrong_password",
		"This is not the password of that account.")
)

// Reasons why SignIn refuses somebody whose identity is proven.
var (
	// ErrNoInvite means that there is neither an account nor an invite for the address.
	ErrNoInvite = errors.New("no account and no open invite for this address")
	// ErrNoEmail means that an unknown person came without a usable address.
	ErrNoEmail = errors.New("the identity provider named no valid email address")
	// ErrAccountTaken means that the account with this address belongs to another identity, and
	// has no password to prove that it is the same person. A reset link lets its owner set one.
	ErrAccountTaken = errors.New("the account with this address is connected to another identity")
)

// Required tells whether people have to use the provider. The answer holds until the transaction
// ends. A rule about a provider that this build does not have does not count: nobody could
// follow it.
func (r *PasswordRule) Required(ctx context.Context, tx pgx.Tx) (bool, error) {
	_, required, err := r.requiredSince(ctx, tx)
	return required, err
}

func (r *PasswordRule) requiredSince(ctx context.Context, tx pgx.Tx) (time.Time, bool, error) {
	if r.provider == nil {
		return time.Time{}, false, nil
	}
	q := store.New(tx)
	if err := q.HoldSignInRule(ctx); err != nil {
		return time.Time{}, false, err
	}
	rule, err := q.GetSignInRule(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return time.Time{}, false, nil
	}
	return rule.Since, err == nil && rule.Provider == r.provider.Name(), err
}

// refuses tells whether the user may not use a password.
func (r *PasswordRule) refuses(ctx context.Context, tx pgx.Tx, userID uuid.UUID) (bool, error) {
	since, required, err := r.requiredSince(ctx, tx)
	if err != nil || !required {
		return false, err
	}
	user, err := store.New(tx).GetUser(ctx, userID)
	if err != nil || user.IsInstanceAdmin {
		return false, err
	}
	owners, err := r.owners.Owners(ctx, tx, since)
	if err != nil {
		return false, err
	}
	for _, id := range owners {
		if id == userID {
			return false, nil
		}
	}
	return true, nil
}

// checkNewAccount refuses accounts with a password while it is no use to them.
func (r *PasswordRule) checkNewAccount(ctx context.Context, tx pgx.Tx) error {
	required, err := r.Required(ctx, tx)
	if err == nil && required {
		return errSSORequired
	}
	return err
}

// endPasswordSessions ends the sessions that the rule does not allow, if there is one.
func (r *PasswordRule) endPasswordSessions(ctx context.Context, tx pgx.Tx) error {
	since, required, err := r.requiredSince(ctx, tx)
	if err != nil || !required {
		return err
	}
	owners, err := r.owners.Owners(ctx, tx, since)
	if err != nil {
		return err
	}
	if owners == nil {
		owners = []uuid.UUID{} // not NULL, which would keep all sessions
	}
	users, err := store.New(tx).EndPasswordSessions(ctx, owners)
	if err != nil {
		return err
	}
	ended := map[uuid.UUID]int64{}
	for _, id := range users {
		ended[id]++
	}
	for id, count := range ended {
		if err := recordEnded(ctx, tx, id, uuid.Nil, reasonSSORequired, count); err != nil {
			return err
		}
		if err := event.AnnounceSessionEnded(ctx, tx, id); err != nil {
			return err
		}
	}
	return nil
}

// Set makes everyone use the provider, or lets everyone use a password again. The provider calls
// it in the transaction that changes its settings. It ends the sessions that are not allowed
// any more, and no sign-in slips through meanwhile.
func (r *PasswordRule) Set(ctx context.Context, tx pgx.Tx, required bool) error {
	q := store.New(tx)
	if err := q.LockSignInRule(ctx); err != nil {
		return err
	}
	if !required {
		return q.DeleteSignInRule(ctx, r.provider.Name())
	}
	if err := q.SetSignInRule(ctx, r.provider.Name()); err != nil {
		return err
	}
	return r.endPasswordSessions(ctx, tx)
}

// CountConnected returns how many accounts are connected to an identity of the provider.
func (Directory) CountConnected(ctx context.Context, tx pgx.Tx, provider string) (int, error) {
	n, err := store.New(tx).CountIdentityUsers(ctx, provider)
	return int(n), err
}

// Features returns the names for GET /instance: the provider when it can be used, and whether it
// has to be.
func (s *Service) Features(ctx context.Context) ([]string, error) {
	if s.rule.provider == nil {
		return nil, nil
	}
	var features []string
	offered, err := s.rule.provider.Offered(ctx)
	if err != nil {
		return nil, err
	}
	if offered {
		features = append(features, s.rule.provider.Name())
	}
	var required bool
	err = s.db.InGlobal(ctx, func(tx pgx.Tx) (err error) {
		required, err = s.rule.Required(ctx, tx)
		return err
	})
	if required {
		features = append(features, s.rule.provider.Name()+"_required")
	}
	return features, err
}

// Proof is what a Provider has made sure of.
type Proof struct {
	// Issuer and Subject name the identity. The subject never moves to somebody else. An issuer
	// that has several lists of subjects needs a name for each.
	Issuer, Subject string
	// Email and Name are what the issuer says about the person. They only count the first time.
	Email, Name string
	// Lifetime is how long the session lasts, used or not.
	Lifetime time.Duration
	// Target is the page to open afterwards.
	Target    string
	UserAgent string
}

// SignedIn is the result of a sign-in with a Provider.
type SignedIn struct {
	Session NewSession // empty if there is a ConnectToken
	// ConnectToken is set when there is an account with this address that is not connected yet.
	// Connect takes it, with the password of that account.
	ConnectToken string
	// Created tells that the account is new, and that an invite was used up for it.
	Created bool
}

// ConnectLifetime is how long somebody has to enter the password of an existing account.
const ConnectLifetime = 10 * time.Minute

// SignIn makes a session for the account that belongs to the identity. Somebody new needs an
// invite for their address. An address alone never leads to an account that exists: whoever can
// set it at the identity provider could otherwise take over any account.
func (s *Service) SignIn(ctx context.Context, proof Proof) (SignedIn, error) {
	var result SignedIn
	var err error
	// Somebody else can create the same account in between. Then the next round finds it.
	for range 3 {
		result, err = s.signIn(ctx, proof)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.ConstraintName != "users_email_key" && pgErr.ConstraintName != "external_identities_subject_key" {
			break
		}
	}
	return result, err
}

func (s *Service) signIn(ctx context.Context, proof Proof) (SignedIn, error) {
	var result SignedIn
	provider := s.rule.provider.Name()
	email, validEmail := mail.ParseAddress(proof.Email)
	unknown := false
	var taken uuid.UUID
	err := s.db.InGlobal(ctx, func(tx pgx.Tx) error {
		q := store.New(tx)
		userID, err := q.GetIdentityUser(ctx, store.GetIdentityUserParams{Issuer: proof.Issuer, Subject: proof.Subject})
		if err == nil {
			result.Session, err = createSession(ctx, tx, userID, origin{provider: provider}, proof.UserAgent, proof.Lifetime)
			return err
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if !validEmail {
			return ErrNoEmail
		}
		user, err := q.GetUserByEmail(ctx, email)
		if errors.Is(err, pgx.ErrNoRows) {
			unknown = true
			return nil
		}
		if err != nil {
			return err
		}
		if user.PasswordHash == "" {
			taken = user.ID
			return ErrAccountTaken
		}
		result.ConnectToken = newToken()
		return q.CreatePendingIdentity(ctx, store.CreatePendingIdentityParams{
			TokenHash: hashToken(result.ConnectToken), UserID: user.ID, Provider: provider, Issuer: proof.Issuer, Subject: proof.Subject,
			Lifetime: proof.Lifetime, Target: proof.Target, ValidFor: ConnectLifetime,
		})
	})
	if errors.Is(err, ErrAccountTaken) {
		if err := s.recordRefused(ctx, taken, event.SignInFailed, provider, reasonOtherIdentity); err != nil {
			return result, err
		}
	}
	if err != nil || !unknown {
		return result, err
	}

	token, err := s.invites.FindInvite(ctx, email)
	if err != nil {
		return SignedIn{}, err
	}
	if token == "" {
		return SignedIn{}, ErrNoInvite
	}
	workspaceID, _, err := s.invites.InvitedTo(ctx, token)
	if err != nil {
		return SignedIn{}, inviteGone(err)
	}
	user := store.CreateUserParams{Name: personName(proof.Name, email), Email: email} // without a password
	if user.ID, err = uuid.NewV7(); err != nil {
		return SignedIn{}, err
	}
	err = s.db.InWorkspace(ctx, workspaceID, func(tx pgx.Tx) error {
		q := store.New(tx)
		if err := q.CreateUser(ctx, user); err != nil {
			return err
		}
		if err := s.invites.Join(ctx, tx, token, user.ID, email); err != nil {
			return inviteGone(err)
		}
		if err := saveIdentity(ctx, tx, user.ID, provider, proof.Issuer, proof.Subject); err != nil {
			return err
		}
		result.Created = true
		result.Session, err = createSession(ctx, tx, user.ID, origin{provider: provider}, proof.UserAgent, proof.Lifetime)
		return err
	})
	if err != nil {
		return SignedIn{}, err
	}
	return result, nil
}

// inviteGone is for an invite that was used or revoked a moment ago.
func inviteGone(err error) error {
	var problem *httpapi.Problem
	if errors.As(err, &problem) {
		return ErrNoInvite
	}
	return err
}

func saveIdentity(ctx context.Context, tx pgx.Tx, userID uuid.UUID, provider, issuer, subject string) error {
	id, err := uuid.NewV7()
	if err != nil {
		return err
	}
	if err := store.New(tx).SaveIdentity(ctx, store.SaveIdentityParams{ID: id, UserID: userID, Provider: provider, Issuer: issuer, Subject: subject}); err != nil {
		return err
	}
	return record(ctx, tx, event.IdentityConnected, userID, map[string]event.Change{"method": {New: provider}})
}

// maxNameLength is the same as in the API.
const maxNameLength = 100

// personName makes the name for a new account out of what the provider sent.
func personName(name, email string) string {
	name = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, strings.ToValidUTF8(name, "")))
	if runes := []rune(name); len(runes) > maxNameLength {
		name = strings.TrimSpace(string(runes[:maxNameLength]))
	}
	if name == "" {
		name, _, _ = strings.Cut(email, "@")
	}
	return name
}

// Connect finishes a sign-in that returned a ConnectToken: with the password of the account, the
// identity belongs to it from now on. The password may be used for this also while everyone has
// to sign in with the provider. It returns the target of the Proof.
func (s *Service) Connect(ctx context.Context, token, password, userAgent string) (NewSession, string, error) {
	pending := store.GetPendingIdentityParams{TokenHash: hashToken(token), Provider: s.rule.provider.Name()}
	var email string
	err := s.db.InGlobal(ctx, func(tx pgx.Tx) (err error) {
		email, err = store.New(tx).GetPendingIdentity(ctx, pending)
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return NewSession{}, "", errConnectExpired
	}
	if err != nil {
		return NewSession{}, "", err
	}
	checked, err := s.checkPassword(ctx, email, password)
	if err != nil {
		return NewSession{}, "", err
	}
	refuse := func() error {
		if err := s.recordRefused(ctx, checked.userID, event.SignInFailed, pending.Provider, reasonWrongPassword); err != nil {
			return err
		}
		return errPasswordOfAccount
	}
	if !checked.ok {
		return NewSession{}, "", refuse()
	}
	var session NewSession
	var target string
	err = s.db.InGlobal(ctx, func(tx pgx.Tx) error {
		q := store.New(tx)
		current, err := q.LockPassword(ctx, checked.userID) // as in Login
		if err != nil {
			return err
		}
		if current != checked.hash {
			return errPasswordOfAccount
		}
		taken, err := q.TakePendingIdentity(ctx, store.TakePendingIdentityParams(pending))
		if errors.Is(err, pgx.ErrNoRows) || err == nil && taken.UserID != checked.userID {
			return errConnectExpired
		}
		if err != nil {
			return err
		}
		if err := q.DeleteLoginAttempt(ctx, checked.attemptID); err != nil {
			return err
		}
		if err := saveIdentity(ctx, tx, taken.UserID, pending.Provider, taken.Issuer, taken.Subject); err != nil {
			return err
		}
		target = taken.Target
		session, err = createSession(ctx, tx, taken.UserID, origin{provider: pending.Provider}, userAgent, taken.Lifetime)
		return err
	})
	if errors.Is(err, errPasswordOfAccount) {
		err = refuse()
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.ConstraintName == "external_identities_subject_key" {
		return NewSession{}, "", errConnectExpired // connected to another account in the meantime
	}
	return session, target, err
}
