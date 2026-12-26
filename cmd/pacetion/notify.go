package main

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/identity"
	"github.com/Moccilabs/pacetion/internal/notify"
	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/tenancy"
	"github.com/Moccilabs/pacetion/internal/project"
	"github.com/Moccilabs/pacetion/internal/readmodel"
	"github.com/Moccilabs/pacetion/internal/workspace"
)

// notifyJobs is what the jobs for notifications need. mailer is nil without SMTP.
func notifyJobs(db *tenancy.DB, links *notify.Links, mailer notify.Mailer, slack notify.Slack) notify.Jobs {
	return notify.Jobs{
		DB: db, Members: workspace.Directory{}, Users: identity.Directory{}, Projects: project.Directory{}, Reader: notificationReader{}, Links: links, Mailer: mailer, Slack: slack,
	}
}

// notificationReader lets emails and reminders read across modules.
type notificationReader struct{ directory readmodel.Directory }

func (r notificationReader) Unread(ctx context.Context, tx pgx.Tx, actor authz.Actor, kinds []string, limit int) ([]notify.Waiting, []notify.Unread, error) {
	all, first, err := r.directory.Unread(ctx, tx, actor, kinds, limit)
	waiting, unread := make([]notify.Waiting, len(all)), make([]notify.Unread, len(first))
	for n, item := range all {
		waiting[n] = notify.Waiting(item)
	}
	for n, item := range first {
		unread[n] = notify.Unread(item)
	}
	return waiting, unread, err
}

func (r notificationReader) ToSlack(ctx context.Context, tx pgx.Tx, actor authz.Actor, kinds []string, id uuid.UUID) (*notify.Unread, error) {
	found, err := r.directory.ToSlack(ctx, tx, actor, kinds, id)
	return (*notify.Unread)(found), err
}

func (r notificationReader) DueItems(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, first, last time.Time) ([]notify.DueItem, error) {
	found, err := r.directory.DueItems(ctx, tx, workspaceID, first, last)
	items := make([]notify.DueItem, len(found))
	for n, item := range found {
		items[n] = notify.DueItem(item)
	}
	return items, err
}

func (r notificationReader) EndingCycles(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, first, last time.Time) ([]notify.EndingCycle, error) {
	found, err := r.directory.EndingCycles(ctx, tx, workspaceID, first, last)
	cycles := make([]notify.EndingCycle, len(found))
	for n, cycle := range found {
		cycles[n] = notify.EndingCycle(cycle)
	}
	return cycles, err
}
