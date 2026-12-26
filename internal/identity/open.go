package identity

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/Moccilabs/pacetion/internal/identity/store"
	"github.com/Moccilabs/pacetion/internal/platform/event"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/platform/mail"
)

// OpenProvider is a Provider where everybody can sign up by themselves, as in the cloud (E17). It has
// the last word about who has an account and which address is theirs, and there are no passwords next
// to it. What the account may do is only known here, as with every other provider.
type OpenProvider interface {
	Provider
	// AccountCreated is called in the transaction that creates an account. The person may have been
	// deleted at the provider since it was asked about them, so it has to look again.
	AccountCreated(ctx context.Context, tx pgx.Tx, subject string) error
	// SessionsEnded is called in the transaction that ends sessions, with what the provider calls them.
	SessionsEnded(ctx context.Context, tx pgx.Tx, sessions []string) error
}

const (
	// endedSessionsKept is much longer than anything that a provider has signed for a session is valid.
	endedSessionsKept = 30 * 24 * time.Hour

	reasonDeleted = "deleted"
	reasonBanned  = "banned"
)

var (
	errSessionEnded = httpapi.NewProblem(http.StatusUnauthorized, "session_ended",
		"You signed out of this session. Sign in again.")
	errAccountClosed = httpapi.NewProblem(http.StatusForbidden, "account_closed",
		"This account is closed. Contact support if you think that this is a mistake.")
	errNoAddress = errors.New("an open provider confirmed an address that is not valid")
)

// OpenProof is what an OpenProvider has made sure of.
type OpenProof struct {
	Issuer, Subject string // as in Proof
	// Session is what the provider calls the session. It ends together with the one that is made here.
	Session   string
	UserAgent string
	Lifetime  time.Duration
}

// Profile is what an OpenProvider knows about somebody new.
type Profile struct {
	Email string // belongs to the person, the provider has checked that
	Name  string
}

// SignInOpen makes a session for the account of the identity. found is false when there is none yet.
func (s *Service) SignInOpen(ctx context.Context, proof OpenProof) (session NewSession, found bool, err error) {
	err = s.db.InGlobal(ctx, func(tx pgx.Tx) (err error) {
		session, found, err = s.signInOpen(ctx, tx, proof)
		return err
	})
	return session, found, err
}

func (s *Service) signInOpen(ctx context.Context, tx pgx.Tx, proof OpenProof) (NewSession, bool, error) {
	q := store.New(tx)
	account, err := q.GetIdentityAccount(ctx, store.GetIdentityAccountParams{Issuer: proof.Issuer, Subject: proof.Subject})
	if errors.Is(err, pgx.ErrNoRows) {
		return NewSession{}, false, nil
	}
	if err != nil {
		return NewSession{}, false, err
	}
	if account.Closed {
		return NewSession{}, false, errAccountClosed
	}
	from := origin{provider: s.rule.provider.Name(), session: proof.Session}
	ended, err := q.HasEndedProviderSession(ctx, store.HasEndedProviderSessionParams{Provider: from.provider, Session: from.session})
	if err != nil {
		return NewSession{}, false, err
	}
	if ended {
		return NewSession{}, false, errSessionEnded
	}
	if err := q.DeleteSessionsFrom(ctx, store.DeleteSessionsFromParams{UserID: account.ID, Provider: from.provider, ProviderSession: from.session}); err != nil {
		return NewSession{}, false, err
	}
	session, err := createSession(ctx, tx, account.ID, from, proof.UserAgent, proof.Lifetime)
	return session, err == nil, err
}

// SignUpOpen creates the account of somebody new and signs them in. If another request has done that in
// the meantime, it only signs them in, and created is false. An address that has an account already
// never leads to that account: it gets 409.
func (s *Service) SignUpOpen(ctx context.Context, proof OpenProof, profile Profile) (session NewSession, created bool, err error) {
	email, ok := mail.ParseAddress(profile.Email)
	if !ok {
		return NewSession{}, false, errNoAddress
	}
	user := store.CreateUserParams{Name: personName(profile.Name, email), Email: email} // without a password
	if user.ID, err = uuid.NewV7(); err != nil {
		return NewSession{}, false, err
	}
	provider := s.rule.provider.(OpenProvider)
	err = s.db.InGlobal(ctx, func(tx pgx.Tx) error {
		q := store.New(tx)
		if err := q.LockIdentity(ctx, store.LockIdentityParams{Issuer: proof.Issuer, Subject: proof.Subject}); err != nil {
			return err
		}
		var found bool
		if session, found, err = s.signInOpen(ctx, tx, proof); err != nil || found {
			return err
		}
		if err := q.CreateUser(ctx, user); err != nil {
			return err
		}
		id, err := uuid.NewV7()
		if err != nil {
			return err
		}
		if err := q.SaveIdentity(ctx, store.SaveIdentityParams{
			ID: id, UserID: user.ID, Provider: provider.Name(), Issuer: proof.Issuer, Subject: proof.Subject,
		}); err != nil {
			return err
		}
		if err := provider.AccountCreated(ctx, tx, proof.Subject); err != nil {
			return err
		}
		created = true
		// Goes through the same checks as every other sign-in.
		session, _, err = s.signInOpen(ctx, tx, proof)
		return err
	})
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.ConstraintName == "users_email_key" {
		return NewSession{}, false, httpapi.NewProblem(http.StatusConflict, "email_in_use",
			email+" belongs to another way of signing in. Sign in the way you did before, or use another email.")
	}
	return session, created && err == nil, err
}

// endAtProvider ends the sessions that somebody has ended here also where they came from. The browser
// could sign in again without asking anybody otherwise, also for the next person who uses it.
func (s *Service) endAtProvider(ctx context.Context, tx pgx.Tx, ended []string) error {
	provider, open := s.rule.provider.(OpenProvider)
	if !open {
		return nil
	}
	named := make([]string, 0, len(ended))
	for _, session := range ended {
		if session != "" {
			named = append(named, session)
		}
	}
	if len(named) == 0 {
		return nil
	}
	fresh, err := store.New(tx).SaveEndedProviderSessions(ctx, store.SaveEndedProviderSessionsParams{Provider: provider.Name(), Sessions: named})
	if err != nil || len(fresh) == 0 {
		return err
	}
	return provider.SessionsEnded(ctx, tx, fresh)
}

// OpenAccount is what an OpenProvider says about somebody now.
type OpenAccount struct {
	Deleted bool
	Banned  bool
	Email   string // empty if none is confirmed
}

// SyncOpen makes the account of an identity follow the provider. ask is only called when there is an
// account, and nothing else about the identity happens until it has answered: the state from a slow
// answer never replaces a newer one.
func (s *Service) SyncOpen(ctx context.Context, issuer, subject string, ask func(context.Context) (OpenAccount, error)) error {
	return s.db.InGlobal(ctx, func(tx pgx.Tx) error {
		q := store.New(tx)
		if err := q.LockIdentity(ctx, store.LockIdentityParams{Issuer: issuer, Subject: subject}); err != nil {
			return err
		}
		exists, err := q.HasIdentity(ctx, store.HasIdentityParams{Issuer: issuer, Subject: subject})
		if err != nil || !exists {
			return err
		}
		now, err := ask(ctx)
		if err != nil {
			return err
		}
		account, err := q.LockIdentityAccount(ctx, store.LockIdentityAccountParams{Issuer: issuer, Subject: subject})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		switch {
		case now.Deleted:
			if err := closeAccount(ctx, tx, account, reasonDeleted); err != nil {
				return err
			}
			// Nobody can come back to this account. The person can sign up again with their address, and
			// gets a new one.
			if err := q.SetEmail(ctx, store.SetEmailParams{ID: account.ID, Email: account.ID.String() + "@closed.invalid"}); err != nil {
				return err
			}
			return q.DeleteIdentity(ctx, store.DeleteIdentityParams{Issuer: issuer, Subject: subject})
		case now.Banned:
			return closeAccount(ctx, tx, account, reasonBanned)
		case account.Closed:
			if err := q.ReopenUser(ctx, account.ID); err != nil {
				return err
			}
			if err := recordSystem(ctx, tx, event.AccountReopened, account.ID, nil); err != nil {
				return err
			}
		}
		return followEmail(ctx, tx, account, now.Email)
	})
}

func closeAccount(ctx context.Context, tx pgx.Tx, account store.LockIdentityAccountRow, reason string) error {
	if account.Closed && reason == reasonBanned {
		return nil
	}
	if err := recordSystem(ctx, tx, event.AccountClosed, account.ID, map[string]event.Change{"reason": {New: reason}}); err != nil {
		return err
	}
	// The provider has ended them itself.
	if _, err := deleteOtherSessions(ctx, tx, account.ID, uuid.Nil, uuid.Nil, reasonAccountClosed); err != nil {
		return err
	}
	return store.New(tx).CloseUser(ctx, account.ID)
}

// followEmail takes over an address that the provider has confirmed, unless another account has it.
func followEmail(ctx context.Context, tx pgx.Tx, account store.LockIdentityAccountRow, address string) error {
	email, ok := mail.ParseAddress(address)
	if !ok || email == account.Email {
		return nil
	}
	q := store.New(tx)
	taken, err := q.HasUserWithEmail(ctx, email)
	if err != nil {
		return err
	}
	if taken {
		slog.WarnContext(ctx, "an account keeps its old address, because another account has the new one", "user_id", account.ID)
		return nil
	}
	if err := q.SetEmail(ctx, store.SetEmailParams{ID: account.ID, Email: email}); err != nil {
		return err
	}
	return recordSystem(ctx, tx, event.EmailChanged, account.ID, map[string]event.Change{"email": {Old: account.Email, New: email}})
}

// recordSystem passes on something that happened to an account without its owner doing it here.
func recordSystem(ctx context.Context, tx pgx.Tx, t event.AccountType, userID uuid.UUID, changes map[string]event.Change) error {
	return event.RecordAccount(ctx, tx, event.AccountEvent{Type: t, UserID: userID, Changes: changes})
}

// OpenIdentity is somebody of an OpenProvider who has an account here.
type OpenIdentity struct {
	ID      uuid.UUID // only for the next page
	Subject string
	Email   string
	Closed  bool
}

// OpenIdentities lists who has an account, some at a time. after is the ID of the last one before.
func (s *Service) OpenIdentities(ctx context.Context, issuer string, after uuid.UUID, limit int) ([]OpenIdentity, error) {
	var people []OpenIdentity
	err := s.db.InGlobal(ctx, func(tx pgx.Tx) error {
		rows, err := store.New(tx).ListIdentities(ctx, store.ListIdentitiesParams{Issuer: issuer, After: after, MaxRows: int32(limit)})
		for _, row := range rows {
			people = append(people, OpenIdentity(row))
		}
		return err
	})
	return people, err
}

// HasAccountsNotFrom reports whether somebody has an account that did not come from the issuer: one
// with a password, one that manages the installation, or one of another issuer.
func (s *Service) HasAccountsNotFrom(ctx context.Context, issuer string) (found bool, err error) {
	err = s.db.InGlobal(ctx, func(tx pgx.Tx) (err error) {
		found, err = store.New(tx).HasUsersNotFrom(ctx, issuer)
		return err
	})
	return found, err
}
