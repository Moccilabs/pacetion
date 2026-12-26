package identity

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/identity/store"
)

// Directory answers questions of other modules about accounts, inside their transactions.
type Directory struct{}

// Email returns the address of one account.
func (Directory) Email(ctx context.Context, tx pgx.Tx, id uuid.UUID) (string, error) {
	user, err := store.New(tx).GetUser(ctx, id)
	return user.Email, err
}

// HasOpen tells whether somebody can still use one of the accounts.
func (Directory) HasOpen(ctx context.Context, tx pgx.Tx, ids []uuid.UUID) (bool, error) {
	return store.New(tx).HasOpenAccount(ctx, ids)
}

// CountOpen counts the accounts that somebody can still use.
func (Directory) CountOpen(ctx context.Context, tx pgx.Tx, ids []uuid.UUID) (int64, error) {
	return store.New(tx).CountOpenAccounts(ctx, ids)
}

// Contact returns the address of one account, and the timezone that its owner has chosen, or "".
// Both are empty without the account, and also when it is closed: nobody writes to its owner.
func (Directory) Contact(ctx context.Context, tx pgx.Tx, id uuid.UUID) (email, timezone string, err error) {
	user, err := store.New(tx).GetUser(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && user.Closed {
		return "", "", nil
	}
	return user.Email, user.Timezone, err
}

// IDsByEmail finds accounts by normalized address. Addresses without an account are missing.
func (Directory) IDsByEmail(ctx context.Context, tx pgx.Tx, emails []string) (map[string]uuid.UUID, error) {
	rows, err := store.New(tx).ListUserIDsByEmail(ctx, emails)
	ids := make(map[string]uuid.UUID, len(rows))
	for _, row := range rows {
		ids[row.Email] = row.ID
	}
	return ids, err
}

// Names returns the names of accounts.
func (Directory) Names(ctx context.Context, tx pgx.Tx, ids []uuid.UUID) (map[uuid.UUID]string, error) {
	rows, err := store.New(tx).ListUserNames(ctx, ids)
	names := make(map[uuid.UUID]string, len(rows))
	for _, row := range rows {
		names[row.ID] = row.Name
	}
	return names, err
}

// Person is an account as others know it.
type Person struct{ Name, Email string }

// People returns accounts with their name and address. Unknown ones are missing.
func (Directory) People(ctx context.Context, tx pgx.Tx, ids []uuid.UUID) (map[uuid.UUID]Person, error) {
	rows, err := store.New(tx).ListAccounts(ctx, ids)
	people := make(map[uuid.UUID]Person, len(rows))
	for _, row := range rows {
		people[row.ID] = Person{Name: row.Name, Email: row.Email}
	}
	return people, err
}

// InstanceAdmins returns the addresses of the accounts that manage the installation.
func (Directory) InstanceAdmins(ctx context.Context, tx pgx.Tx) (map[uuid.UUID]string, error) {
	rows, err := store.New(tx).ListInstanceAdmins(ctx)
	emails := make(map[uuid.UUID]string, len(rows))
	for _, row := range rows {
		emails[row.ID] = row.Email
	}
	return emails, err
}
