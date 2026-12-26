package workspace

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/event"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/platform/tenancy"
	"github.com/Moccilabs/pacetion/internal/platform/timezone"
	"github.com/Moccilabs/pacetion/internal/workspace/store"
)

// retention is how long an archived workspace can be restored. After that, it is purged.
const retention = 90 * 24 * time.Hour

// purgeTimeout is longer than that of other jobs, because one statement deletes everything.
const purgeTimeout = 15 * time.Minute

var errSettingsChanged = httpapi.NewProblem(http.StatusConflict, "version_conflict",
	"Someone else changed these settings in the meantime. Load the latest version and try again.")

// settingsChange holds the fields that change. The others are nil.
type settingsChange struct {
	Name, Slug, Description, Timezone, WeekStart *string
}

// updateSettings changes the workspace and returns it. version is the one the actor has seen.
func (s *Service) updateSettings(ctx context.Context, actor authz.Actor, in settingsChange, version int32) (w Workspace, err error) {
	// Someone without the permission gets that answer, whatever they sent.
	if err := require(actor, authz.WorkspaceManage); err != nil {
		return Workspace{}, err
	}
	var problems []error
	if in.Name != nil {
		name := strings.TrimSpace(*in.Name)
		in.Name = &name
		if name == "" {
			problems = append(problems, errEmptyName)
		}
	}
	if in.Description != nil {
		description := strings.TrimSpace(*in.Description)
		in.Description = &description
	}
	if in.Timezone != nil && !timezone.Valid(*in.Timezone) {
		problems = append(problems, errTimezone)
	}
	if len(problems) > 0 {
		return Workspace{}, huma.Error422UnprocessableEntity("Check the highlighted fields.", problems...)
	}

	err = s.change(ctx, actor, func(tx pgx.Tx, q *store.Queries, actor authz.Actor) error {
		if err := require(actor, authz.WorkspaceManage); err != nil {
			return err
		}
		row, err := q.GetWorkspace(ctx, actor.WorkspaceID)
		if err != nil {
			return err
		}
		if row.Version != version {
			return errSettingsChanged
		}
		changes := map[string]event.Change{}
		set := func(field string, target, value *string) {
			if value != nil && *value != *target {
				changes[field] = event.Change{Old: *target, New: *value}
				*target = *value
			}
		}
		set("name", &row.Name, in.Name)
		set("slug", &row.Slug, in.Slug)
		set("description", &row.Description, in.Description)
		set("timezone", &row.Timezone, in.Timezone)
		set("week_start", &row.WeekStart, in.WeekStart)
		if len(changes) == 0 {
			w = fromRow(row, actor.Role)
			return nil
		}
		// A later release may reserve the name that a workspace already has. It can keep that.
		if _, changed := changes["slug"]; changed {
			if err := slugProblem(row.Slug); err != nil {
				return huma.Error422UnprocessableEntity("Check the highlighted fields.", err)
			}
		}
		row, err = q.UpdateWorkspace(ctx, store.UpdateWorkspaceParams{
			ID: row.ID, Name: row.Name, Slug: row.Slug, Description: row.Description, Timezone: row.Timezone, WeekStart: row.WeekStart,
		})
		if err != nil {
			return err
		}
		w = fromRow(row, actor.Role)
		return s.publishWorkspace(ctx, tx, event.WorkspaceUpdated, row.ID, row.Name, actor.UserID, changes)
	})
	return w, explainSlugTaken(err)
}

func (s *Service) publishWorkspace(ctx context.Context, tx pgx.Tx, t event.Type, id uuid.UUID, name string, actorID uuid.UUID, changes map[string]event.Change) error {
	return s.events.Publish(ctx, tx, event.Event{
		WorkspaceID: id, Type: t, ActorID: actorID, SubjectType: "workspace", SubjectID: id, SubjectName: name, Changes: changes,
	})
}

// transferOwnership makes a member the owner, and the actor an admin.
func (s *Service) transferOwnership(ctx context.Context, actor authz.Actor, userID uuid.UUID) error {
	return s.change(ctx, actor, func(tx pgx.Tx, q *store.Queries, actor authz.Actor) error {
		if err := require(actor, authz.OwnerManage); err != nil {
			return err
		}
		if userID == actor.UserID {
			return huma.Error422UnprocessableEntity("Check the highlighted fields.",
				&huma.ErrorDetail{Location: "body.user_id", Message: "choose someone else"})
		}
		member, err := managedMember(ctx, q, actor, userID)
		if err != nil {
			return err
		}
		if err := s.requireOpen(ctx, tx, userID); err != nil {
			return err
		}
		seats, err := s.holdSeats(ctx, tx, actor.WorkspaceID)
		if err != nil {
			return err
		}
		if err := s.expireInvites(ctx, tx, q, actor, lostRoles(actor.WorkspaceID, actor.Role, authz.Admin)); err != nil {
			return err
		}
		for _, change := range []struct {
			userID        uuid.UUID
			before, after authz.Role
		}{
			{userID, authz.Role(member.Role), authz.Owner},
			{actor.UserID, actor.Role, authz.Admin},
		} {
			if change.before == change.after {
				continue // the workspace had several owners
			}
			if err := q.SetMemberRole(ctx, store.SetMemberRoleParams{
				WorkspaceID: actor.WorkspaceID, UserID: change.userID, Role: string(change.after),
			}); err != nil {
				return err
			}
			if err := s.publishMember(ctx, tx, event.MemberRoleChanged, actor.WorkspaceID, actor.UserID, change.userID,
				map[string]event.Change{"role": {Old: change.before, New: change.after}}); err != nil {
				return err
			}
		}
		if takesSeat(authz.Role(member.Role)) {
			return nil
		}
		return seats.Check(ctx)
	})
}

// archive hides the workspace from everyone. The name guards against deleting the wrong one.
func (s *Service) archive(ctx context.Context, actor authz.Actor, name string) error {
	return s.change(ctx, actor, func(tx pgx.Tx, q *store.Queries, actor authz.Actor) error {
		if err := require(actor, authz.WorkspaceDelete); err != nil {
			return err
		}
		row, err := q.GetWorkspace(ctx, actor.WorkspaceID)
		if err != nil {
			return err
		}
		if strings.TrimSpace(name) != row.Name {
			return huma.Error422UnprocessableEntity("Check the highlighted fields.",
				&huma.ErrorDetail{Location: "body.name", Message: "this is not the name of the workspace"})
		}
		archivedAt, err := q.ArchiveWorkspace(ctx, row.ID)
		if err != nil {
			return err
		}
		return s.publishWorkspace(ctx, tx, event.WorkspaceArchived, row.ID, row.Name, actor.UserID,
			map[string]event.Change{"archived_at": {New: archivedAt.UTC()}})
	})
}

// Restore brings an archived workspace back, with its members, and returns its name.
func (s *Service) Restore(ctx context.Context, slug string) (name string, err error) {
	var row store.GetArchivedWorkspaceRow
	err = s.db.InGlobal(ctx, func(tx pgx.Tx) (err error) {
		row, err = store.New(tx).GetArchivedWorkspace(ctx, store.GetArchivedWorkspaceParams{Slug: slug, Retention: retention})
		return err
	})
	expired := fmt.Errorf("%q was deleted more than 90 days ago, and can no longer be restored", slug)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return "", fmt.Errorf("no workspace has the URL %q", slug)
	case err != nil:
		return "", err
	case row.ArchivedAt == nil:
		return "", fmt.Errorf("%q is not deleted", slug)
	case row.Expired:
		return "", expired
	}
	return row.Name, s.db.InWorkspace(ctx, row.ID, func(tx pgx.Tx) error {
		restored, err := store.New(tx).RestoreWorkspace(ctx, store.RestoreWorkspaceParams{ID: row.ID, Retention: retention})
		if err != nil {
			return err
		}
		if restored == 0 {
			return expired
		}
		return s.publishWorkspace(ctx, tx, event.WorkspaceRestored, row.ID, row.Name, uuid.Nil,
			map[string]event.Change{"archived_at": {Old: row.ArchivedAt.UTC()}})
	})
}

type findPurgeableArgs struct{}

func (findPurgeableArgs) Kind() string { return "workspace.find_purgeable" }

// findPurgeableWorker queues one job per workspace, so that one failure does not stop the others.
type findPurgeableWorker struct {
	river.WorkerDefaults[findPurgeableArgs]
	db *tenancy.DB
}

func (w *findPurgeableWorker) Work(ctx context.Context, _ *river.Job[findPurgeableArgs]) error {
	jobs := river.ClientFromContext[pgx.Tx](ctx)
	return w.db.InGlobal(ctx, func(tx pgx.Tx) error {
		ids, err := store.New(tx).ListWorkspacesToPurge(ctx, retention)
		if err != nil {
			return err
		}
		for _, id := range ids {
			// A job that is still waiting or retrying is enough.
			if _, err := jobs.InsertTx(ctx, tx, purgeArgs{WorkspaceID: id}, &river.InsertOpts{UniqueOpts: river.UniqueOpts{ByArgs: true}}); err != nil {
				return err
			}
		}
		return nil
	})
}

type purgeArgs struct {
	WorkspaceID uuid.UUID `json:"workspace_id"`
}

func (purgeArgs) Kind() string { return "workspace.purge" }

type purgeWorker struct {
	river.WorkerDefaults[purgeArgs]
	db    *tenancy.DB
	files Files
}

func (w *purgeWorker) Timeout(*river.Job[purgeArgs]) time.Duration { return purgeTimeout }

func (w *purgeWorker) Work(ctx context.Context, job *river.Job[purgeArgs]) error {
	id := job.Args.WorkspaceID
	var purged int64
	err := w.db.InWorkspace(ctx, id, func(tx pgx.Tx) (err error) {
		purged, err = store.New(tx).PurgeWorkspace(ctx, store.PurgeWorkspaceParams{ID: id, Retention: retention})
		if err != nil || purged == 0 {
			return err
		}
		return w.files.RemoveWorkspace(ctx, tx, id)
	})
	if err != nil {
		return fmt.Errorf("purge workspace: %w", err)
	}
	if purged > 0 {
		slog.InfoContext(ctx, "purged an archived workspace", "workspace_id", id)
	}
	return nil
}
