package notify

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// channel is a way to tell somebody of a notification outside of the inbox. This module alone
// decides who hears of what: a channel only takes it there, in a job of its own, so the inbox never
// waits for one.
type channel interface {
	// isOpen reports whether anything can go there now in this workspace.
	isOpen(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID) (bool, error)
	// queue makes sure that a notification goes there. It needs the LockInbox of the person.
	queue(ctx context.Context, tx pgx.Tx, workspaceID, userID, notificationID uuid.UUID) error
}

// byEmail collects what somebody has not read, and sends one email about it.
type byEmail struct{ sends bool }

func (c byEmail) isOpen(context.Context, pgx.Tx, uuid.UUID) (bool, error) { return c.sends, nil }

func (byEmail) queue(ctx context.Context, tx pgx.Tx, workspaceID, userID, _ uuid.UUID) error {
	return queueEmail(ctx, tx, workspaceID, userID)
}

// bySlack sends one direct message for each notification.
type bySlack struct{ connections SlackConnections }

func (c bySlack) isOpen(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID) (bool, error) {
	connected, err := c.connections.Slack(ctx, tx, workspaceID)
	return connected.Works, err
}

func (bySlack) queue(ctx context.Context, tx pgx.Tx, workspaceID, _, notificationID uuid.UUID) error {
	return queueSlack(ctx, tx, workspaceID, notificationID)
}
