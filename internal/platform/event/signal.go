package event

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Channel is where PostgreSQL announces a Signal for everything that happened, once its
// transaction has succeeded and in the order in which the transactions did.
const Channel = "pacetion_events"

// SessionEnded is no event of a workspace: it is only announced to running processes. UserID
// says who has fewer sessions than before.
const SessionEnded Type = "session.ended"

// LicenseChanged is no event of a workspace either: it tells running processes to read the
// license of the installation again.
const LicenseChanged Type = "license.changed"

// InboxChanged is no event of a workspace either: what somebody reads or finishes is nobody
// else's business, so it is only announced, and only to them.
const InboxChanged Type = "inbox.changed"

// SubscriptionChanged is as private as InboxChanged: somebody follows a work item, or no longer
// does. It has a name of its own because it changes more than the inbox.
const SubscriptionChanged Type = "subscription.changed"

// FavoritesChanged is as private: which pages somebody keeps at hand.
const FavoritesChanged Type = "favorites.changed"

// Signal says that something happened, with names and IDs but never with content. Whoever
// passes it on has to check first who may learn of it (INV-1).
type Signal struct {
	ID          uuid.UUID `json:"id,omitzero"`
	WorkspaceID uuid.UUID `json:"workspace_id,omitzero"`
	ProjectID   uuid.UUID `json:"project_id,omitzero"`
	// OtherProjectID is only for deciding who may learn of it. Nobody is told.
	OtherProjectID uuid.UUID `json:"other_project_id,omitzero"`
	Type           Type      `json:"type"`
	SubjectID      uuid.UUID `json:"subject_id,omitzero"`
	// UserID is set when only this person may learn of it: SessionEnded, InboxChanged,
	// SubscriptionChanged, FavoritesChanged and events with Event.PrivateTo.
	UserID uuid.UUID `json:"user_id,omitzero"`
}

// Since returns one signal for every type, projects and person of the events from the last moments. They
// have no ID and no subject. tx must be opened with tenancy.InWorkspace.
func Since(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, ago time.Duration) ([]Signal, error) {
	rows, err := tx.Query(ctx, `
		SELECT DISTINCT type, coalesce(project_id, '00000000-0000-0000-0000-000000000000'), coalesce(other_project_id, '00000000-0000-0000-0000-000000000000'),
			coalesce(private_to, '00000000-0000-0000-0000-000000000000') FROM events
		WHERE workspace_id = $1 AND created_at > now() - $2::interval`, workspaceID, ago)
	if err != nil {
		return nil, err
	}
	signals, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Signal, error) {
		s := Signal{WorkspaceID: workspaceID}
		err := row.Scan(&s.Type, &s.ProjectID, &s.OtherProjectID, &s.UserID)
		return s, err
	})
	if err != nil {
		return nil, fmt.Errorf("read the latest events: %w", err)
	}
	return signals, nil
}

// Recently reports whether somebody already did the same with a subject in the last moments, for
// things that they go on doing.
func Recently(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, t Type, actorID, subjectID uuid.UUID, ago time.Duration) (known bool, err error) {
	err = tx.QueryRow(ctx, `
		SELECT EXISTS (SELECT FROM events
			WHERE workspace_id = $1 AND subject_id = $2 AND type = $3 AND actor_id = $4 AND created_at > now() - $5::interval)`,
		workspaceID, subjectID, t, actorID, ago).Scan(&known)
	if err != nil {
		return false, fmt.Errorf("look for a recent %s: %w", t, err)
	}
	return known, nil
}

const notify = "SELECT pg_notify('" + Channel + "', $1)"

// AnnounceSessionEnded tells every process that sessions of the user end with this transaction.
func AnnounceSessionEnded(ctx context.Context, tx pgx.Tx, userID uuid.UUID) error {
	return announce(ctx, tx, Signal{Type: SessionEnded, UserID: userID})
}

// AnnounceLicenseChanged tells every process that the license changes with this transaction.
func AnnounceLicenseChanged(ctx context.Context, tx pgx.Tx) error {
	return announce(ctx, tx, Signal{Type: LicenseChanged})
}

// AnnounceInboxChanged tells the open pages of these people that something in their inbox is
// different after this transaction.
func AnnounceInboxChanged(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, userIDs ...uuid.UUID) error {
	return announceTo(ctx, tx, InboxChanged, workspaceID, userIDs...)
}

// AnnounceSubscriptionChanged tells the open pages of this person that they follow something else
// after this transaction.
func AnnounceSubscriptionChanged(ctx context.Context, tx pgx.Tx, workspaceID, userID uuid.UUID) error {
	return announceTo(ctx, tx, SubscriptionChanged, workspaceID, userID)
}

// AnnounceFavoritesChanged tells the open pages of this person that they keep other things at hand
// after this transaction.
func AnnounceFavoritesChanged(ctx context.Context, tx pgx.Tx, workspaceID, userID uuid.UUID) error {
	return announceTo(ctx, tx, FavoritesChanged, workspaceID, userID)
}

func announceTo(ctx context.Context, tx pgx.Tx, what Type, workspaceID uuid.UUID, userIDs ...uuid.UUID) error {
	for _, userID := range userIDs {
		id, err := uuid.NewV7()
		if err != nil {
			return err
		}
		if err := announce(ctx, tx, Signal{ID: id, WorkspaceID: workspaceID, Type: what, SubjectID: userID, UserID: userID}); err != nil {
			return err
		}
	}
	return nil
}

func announce(ctx context.Context, tx pgx.Tx, signal Signal) error {
	payload, err := json.Marshal(signal)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, notify, string(payload)); err != nil {
		return fmt.Errorf("announce %s: %w", signal.Type, err)
	}
	return nil
}
