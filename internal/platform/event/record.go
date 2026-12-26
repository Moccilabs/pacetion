package event

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Recorder keeps a record of its own of audited events. It works in the transaction of the change,
// so that there is never one without the other: its error undoes the change. The core has none. It
// never gets the value of a secret.
type Recorder interface {
	// Workspace gets the audited events of one workspace. tx is inside it.
	Workspace(ctx context.Context, tx pgx.Tx, events []Event) error
	// Instance gets what changed for the whole installation.
	Instance(ctx context.Context, tx pgx.Tx, e InstanceEvent) error
	// Account gets what happened to an account. It belongs to no workspace.
	Account(ctx context.Context, tx pgx.Tx, e AccountEvent) error
}

var recorder Recorder

// SetRecorder is for the init function of a build that has one. All apps of a process share it, so
// it must not hold a connection or anything else that belongs to one of them.
func SetRecorder(r Recorder) { recorder = r }

// InstanceEvent is what RecordChanges stores.
type InstanceEvent struct {
	Type    InstanceType
	ActorID uuid.UUID // empty when the system acted
	Changes map[string]Change
}

// AccountType names something that happened to an account.
type AccountType string

const (
	// SignedIn is published for every new session. The method is password or the name of a provider.
	SignedIn AccountType = "account.signed_in"
	// SignInFailed is only for accounts that exist. Attempts that are refused without looking at the
	// password, because there were too many, are left out.
	SignInFailed AccountType = "account.sign_in_failed"
	// PasswordChanged says with method whether it was with the old password or with a reset link.
	PasswordChanged AccountType = "account.password_changed"
	// PasswordRefused is a wrong password from somebody who is signed in and wants a new one.
	PasswordRefused AccountType = "account.password_refused"
	// SessionsEnded is about sessions that somebody or a rule has ended, and not about time running out.
	SessionsEnded AccountType = "account.session_ended"
	// IdentityConnected means that a provider can sign the account in from now on.
	IdentityConnected AccountType = "account.identity_connected"
	// AccountClosed says with reason whether the person was deleted or banned at the provider that has
	// the last word about accounts. Their sessions have ended, and their work stays.
	AccountClosed AccountType = "account.closed"
	// AccountReopened means that the person is not banned any more.
	AccountReopened AccountType = "account.reopened"
	// EmailChanged means that the provider has confirmed another address.
	EmailChanged AccountType = "account.email_changed"
)

// AccountEvent is something that happened to an account.
type AccountEvent struct {
	Type    AccountType
	UserID  uuid.UUID
	ActorID uuid.UUID // empty when the system acted
	Changes map[string]Change
	At      time.Time // when it happened, or empty for now
}

// HasRecorder tells whether RecordAccount does anything.
func HasRecorder() bool { return recorder != nil }

// RecordAccount passes on what happened to an account. The core itself keeps no history of that.
func RecordAccount(ctx context.Context, tx pgx.Tx, e AccountEvent) error {
	kind := accountKinds[e.Type]
	if recorder == nil || !kind.Audited {
		return nil
	}
	e.Changes = kind.recorded(e.Changes)
	if err := recorder.Account(ctx, tx, e); err != nil {
		return fmt.Errorf("keep a record of %s: %w", e.Type, err)
	}
	return nil
}

// recordInstance passes on what changed for the whole installation.
func recordInstance(ctx context.Context, tx pgx.Tx, e InstanceEvent) error {
	kind := instanceKinds[e.Type]
	if recorder == nil || !kind.Audited {
		return nil
	}
	e.Changes = kind.recorded(e.Changes)
	if err := recorder.Instance(ctx, tx, e); err != nil {
		return fmt.Errorf("keep a record of %s: %w", e.Type, err)
	}
	return nil
}

// recordWorkspace passes on those of the events that are audited.
func recordWorkspace(ctx context.Context, tx pgx.Tx, events []Event) error {
	if recorder == nil {
		return nil
	}
	var audited []Event
	for _, e := range events {
		if kind := workspaceKinds[e.Type]; kind.Audited {
			e.Changes = kind.recorded(e.Changes)
			audited = append(audited, e)
		}
	}
	if len(audited) == 0 {
		return nil
	}
	if err := recorder.Workspace(ctx, tx, audited); err != nil {
		return fmt.Errorf("keep a record of %s: %w", audited[0].Type, err)
	}
	return nil
}
