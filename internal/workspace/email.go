package workspace

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/mail"
	"github.com/Moccilabs/pacetion/internal/platform/tenancy"
	"github.com/Moccilabs/pacetion/internal/workspace/store"
)

// Mailer sends one email.
type Mailer interface {
	Send(ctx context.Context, m mail.Message) error
}

// Files deletes what people have uploaded to a workspace.
type Files interface {
	RemoveWorkspace(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID) error
}

// inviteEmailArgs has no link: jobs stay in the database after they ran.
type inviteEmailArgs struct {
	WorkspaceID uuid.UUID `json:"workspace_id"`
	InviteID    uuid.UUID `json:"invite_id"`
}

func (inviteEmailArgs) Kind() string { return "workspace.invite_email" }

type inviteEmailWorker struct {
	river.WorkerDefaults[inviteEmailArgs]
	db     *tenancy.DB
	users  Users
	links  *Links
	mailer Mailer
}

// AddJobs registers the job that sends invites, and the daily one that deletes workspaces
// which were archived long enough ago. mailer is nil when the installation sends no email.
func AddJobs(cfg *river.Config, db *tenancy.DB, users Users, links *Links, mailer Mailer, files Files) error {
	// Without the check at the start, an installation that restarts every day would never purge.
	cfg.PeriodicJobs = append(cfg.PeriodicJobs, river.NewPeriodicJob(river.PeriodicInterval(24*time.Hour),
		func() (river.JobArgs, *river.InsertOpts) { return findPurgeableArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: true}))
	return errors.Join(
		river.AddWorkerSafely(cfg.Workers, &inviteEmailWorker{db: db, users: users, links: links, mailer: mailer}),
		river.AddWorkerSafely(cfg.Workers, &findPurgeableWorker{db: db}),
		river.AddWorkerSafely(cfg.Workers, &purgeWorker{db: db, files: files}),
	)
}

func (w *inviteEmailWorker) Work(ctx context.Context, job *river.Job[inviteEmailArgs]) error {
	if w.mailer == nil {
		return river.JobCancel(errors.New("SMTP is no longer configured"))
	}
	message, open, err := w.compose(ctx, job.Args)
	if err != nil {
		return err
	}
	if !open {
		return nil // expired, revoked, replaced or accepted before the email went out
	}
	return w.mailer.Send(ctx, message)
}

func (w *inviteEmailWorker) compose(ctx context.Context, args inviteEmailArgs) (m mail.Message, open bool, err error) {
	var row store.GetInviteRow
	var workspaceName, inviter string
	err = w.db.InWorkspace(ctx, args.WorkspaceID, func(tx pgx.Tx) (err error) {
		q := store.New(tx)
		if row, err = q.GetInvite(ctx, store.GetInviteParams{WorkspaceID: args.WorkspaceID, ID: args.InviteID}); err != nil {
			return err
		}
		ws, err := q.GetWorkspace(ctx, args.WorkspaceID)
		if err != nil {
			return err
		}
		workspaceName = ws.Name
		if row.InvitedBy != nil {
			names, err := w.users.Names(ctx, tx, []uuid.UUID{*row.InvitedBy})
			if err != nil {
				return err
			}
			inviter = names[*row.InvitedBy]
		}
		return nil
	})
	if errors.Is(err, pgx.ErrNoRows) || row.Expired {
		return mail.Message{}, false, nil
	}
	if err != nil {
		return mail.Message{}, false, fmt.Errorf("load invite: %w", err)
	}
	invited := "You are invited"
	if inviter != "" {
		invited = inviter + " invited you"
	}
	return mail.Message{
		To:      row.Email,
		Subject: fmt.Sprintf("%s to join %s on Pacetion", invited, workspaceName),
		Text: fmt.Sprintf(`%s to join %s on Pacetion as %s.

Open this link to join:

%s

The link works once, until %s. If you did not expect this email, you can ignore it.
`, invited, workspaceName, roleWithArticle[authz.Role(row.Role)],
			w.links.url(linkTarget{inviteLink, args.WorkspaceID, args.InviteID}), row.ExpiresAt.UTC().Format("2 January 2006, 15:04 UTC")),
	}, true, nil
}

var roleWithArticle = map[authz.Role]string{
	authz.Owner: "an Owner", authz.Admin: "an Admin", authz.Member: "a Member", authz.Guest: "a Guest",
}
