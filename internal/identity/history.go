package identity

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"

	"github.com/Moccilabs/pacetion/internal/platform/event"
	"github.com/Moccilabs/pacetion/internal/platform/tenancy"
)

// What happens to accounts, for an event.Recorder. None of it has a password, a token or the
// address of a computer.

const (
	// methodPassword is what a password is called next to the names of providers.
	methodPassword = "password"
	// methodResetLink is how somebody gets a new password without the old one.
	methodResetLink = "reset_link"
)

// Reasons why somebody could not sign in, or why sessions ended.
const (
	reasonWrongPassword = "wrong_password"
	reasonSSORequired   = "sso_required"
	// reasonOtherIdentity means that a provider named the address of an account that belongs to
	// another identity.
	reasonOtherIdentity = "other_identity"

	reasonSignedOut   = "signed_out"
	reasonRevoked     = "revoked" // from another session, under Settings > Security
	reasonNewPassword = "new_password"
	// reasonAccountClosed comes with event.AccountClosed, which says more.
	reasonAccountClosed = "account_closed"
)

func method(provider string) string {
	if provider == "" {
		return methodPassword
	}
	return provider
}

// record passes on something that a person did with their own account.
func record(ctx context.Context, tx pgx.Tx, t event.AccountType, userID uuid.UUID, changes map[string]event.Change) error {
	return event.RecordAccount(ctx, tx, event.AccountEvent{Type: t, UserID: userID, ActorID: userID, Changes: changes})
}

// recordNewPassword says that there is a new password, and how the person proved who they are.
func recordNewPassword(ctx context.Context, tx pgx.Tx, userID uuid.UUID, method string) error {
	return record(ctx, tx, event.PasswordChanged, userID, map[string]event.Change{"password": {}, "method": {New: method}})
}

// recordEnded says how many sessions ended. actorID is empty when a rule ended them.
func recordEnded(ctx context.Context, tx pgx.Tx, userID, actorID uuid.UUID, reason string, count int64) error {
	if count == 0 {
		return nil
	}
	return event.RecordAccount(ctx, tx, event.AccountEvent{
		Type: event.SessionsEnded, UserID: userID, ActorID: actorID, Changes: map[string]event.Change{"reason": {New: reason}, "count": {New: count}},
	})
}

// refusedArgs has the ID of the account, and none when there is no account with the address.
type refusedArgs struct {
	UserID uuid.UUID         `json:"user_id"`
	Type   event.AccountType `json:"type"`
	Method string            `json:"method"`
	Reason string            `json:"reason"`
	At     time.Time         `json:"at"`
}

func (refusedArgs) Kind() string { return "identity.refused" }

// recordRefused makes sure that an attempt that failed is recorded. A job does it: looking up the
// workspaces of an account takes time, which would tell whether the account exists. So this does the
// same work for an unknown address, where userID is empty.
func (s *Service) recordRefused(ctx context.Context, userID uuid.UUID, t event.AccountType, method, reason string) error {
	if !event.HasRecorder() {
		return nil
	}
	err := s.db.InGlobal(ctx, func(tx pgx.Tx) error {
		_, err := s.jobs.InsertTx(ctx, tx, refusedArgs{UserID: userID, Type: t, Method: method, Reason: reason, At: time.Now()}, nil)
		return err
	})
	if err != nil {
		return fmt.Errorf("queue the record of a failed sign-in: %w", err)
	}
	return nil
}

type refusedWorker struct {
	river.WorkerDefaults[refusedArgs]
	db *tenancy.DB
}

func (w *refusedWorker) Work(ctx context.Context, job *river.Job[refusedArgs]) error {
	args := job.Args
	if args.UserID == uuid.Nil {
		return nil
	}
	return w.db.InGlobal(ctx, func(tx pgx.Tx) error {
		if err := event.RecordAccount(ctx, tx, event.AccountEvent{
			Type: args.Type, UserID: args.UserID, ActorID: args.UserID, At: args.At,
			Changes: map[string]event.Change{"method": {New: args.Method}, "reason": {New: args.Reason}},
		}); err != nil {
			return err
		}
		// Completing in the same transaction means that a retry never records it twice.
		_, err := river.JobCompleteTx[*riverpgxv5.Driver](ctx, tx, job)
		return err
	})
}
