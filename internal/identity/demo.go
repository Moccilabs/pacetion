package identity

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/identity/store"
)

// What a demo does with accounts. None of these has a password, so nobody can sign in with one.

// withDemo stands in sessions for the name of a Provider, and says that nobody proved anything.
const withDemo = "demo"

// Account is an account of a demo.
type Account struct {
	ID          uuid.UUID
	Name, Email string
	Title       string // a job title, or empty
}

// AddAccounts creates accounts in the transaction of the caller.
func (*Service) AddAccounts(ctx context.Context, tx pgx.Tx, accounts []Account) error {
	var in store.CreateDemoUsersParams
	for _, a := range accounts {
		in.Ids, in.Names, in.Emails, in.Titles = append(in.Ids, a.ID), append(in.Names, a.Name), append(in.Emails, a.Email), append(in.Titles, a.Title)
	}
	return store.New(tx).CreateDemoUsers(ctx, in)
}

// RemoveAccounts deletes accounts for good, with their sessions.
func (*Service) RemoveAccounts(ctx context.Context, tx pgx.Tx, ids []uuid.UUID) error {
	return store.New(tx).DeleteDemoUsers(ctx, ids)
}

// HasAccountsOutside reports whether there is an account whose address is not below a domain.
func (*Service) HasAccountsOutside(ctx context.Context, tx pgx.Tx, domain string) (bool, error) {
	return store.New(tx).HasUsersOutside(ctx, "."+domain)
}

// StartSession signs somebody in who has proved nothing: only the visitor of a demo is. It returns
// the token for their cookie.
func (*Service) StartSession(ctx context.Context, tx pgx.Tx, userID uuid.UUID, userAgent string, lifetime time.Duration) (string, error) {
	session, err := createSession(ctx, tx, userID, origin{provider: withDemo}, userAgent, lifetime)
	return session.Token, err
}
