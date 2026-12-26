package workspace

import (
	"context"
	"errors"
	"net/http"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/event"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/workspace/store"
)

var (
	errOwnersOnly = httpapi.NewProblem(http.StatusForbidden, httpapi.CodeForbidden,
		"Only an owner can add, change or remove an owner.")
	errLastOwner = httpapi.NewProblem(http.StatusConflict, "last_owner",
		"A workspace needs at least one owner. Make someone else an owner first.")
	errClosedOwner = httpapi.NewProblem(http.StatusUnprocessableEntity, "account_closed",
		"The account of this member is closed, so they cannot be an owner. Choose someone else.")
	errMemberChanged = httpapi.NewProblem(http.StatusConflict, "version_conflict",
		"Someone else changed this role in the meantime. Check it and try again.")
)

// require returns a 403 unless the actor has the permission in their workspace.
func require(actor authz.Actor, permission authz.Permission) error {
	if !authz.Can(actor, permission, authz.Resource{WorkspaceID: actor.WorkspaceID}) {
		return httpapi.Forbidden()
	}
	return nil
}

// requireToManage returns a 403 unless the actor may give, change and take away the role.
func requireToManage(actor authz.Actor, role authz.Role) error {
	if err := require(actor, authz.MemberManage); err != nil {
		return err
	}
	if require(actor, authz.ToManage(role)) != nil {
		return errOwnersOnly
	}
	return nil
}

// change runs fn in the transaction of a change to settings, members or invites. Such
// changes take turns within a workspace. The role of the actor is read again after waiting,
// because the change before may have been about them.
func (s *Service) change(ctx context.Context, actor authz.Actor, fn func(tx pgx.Tx, q *store.Queries, actor authz.Actor) error) error {
	return s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error { return changeIn(ctx, tx, actor, fn) })
}

// changeIn does the same in a transaction that is open already and holds no locks yet.
func changeIn(ctx context.Context, tx pgx.Tx, actor authz.Actor, fn func(tx pgx.Tx, q *store.Queries, actor authz.Actor) error) error {
	q := store.New(tx)
	// The workspace may have been archived since the request started.
	if _, err := q.LockWorkspace(ctx, actor.WorkspaceID); errors.Is(err, pgx.ErrNoRows) {
		return httpapi.NotFound()
	} else if err != nil {
		return err
	}
	self, err := q.GetMember(ctx, store.GetMemberParams{WorkspaceID: actor.WorkspaceID, UserID: actor.UserID})
	if errors.Is(err, pgx.ErrNoRows) {
		return httpapi.NotFound()
	}
	if err != nil {
		return err
	}
	actor.Role = authz.Role(self.Role)
	return fn(tx, q, actor)
}

// changeRole gives a member another role. version is the one the actor has seen.
func (s *Service) changeRole(ctx context.Context, actor authz.Actor, userID uuid.UUID, role authz.Role, version int32) error {
	return s.change(ctx, actor, func(tx pgx.Tx, q *store.Queries, actor authz.Actor) error {
		member, err := managedMember(ctx, q, actor, userID)
		if err != nil {
			return err
		}
		if err := requireToManage(actor, role); err != nil {
			return err
		}
		if member.Version != version {
			return errMemberChanged
		}
		if member.Role == string(role) {
			return nil
		}
		if role == authz.Owner {
			if err := s.requireOpen(ctx, tx, userID); err != nil {
				return err
			}
		}
		seats, err := s.holdSeats(ctx, tx, actor.WorkspaceID)
		if err != nil {
			return err
		}
		lost := lostRoles(actor.WorkspaceID, authz.Role(member.Role), role)
		if slices.Contains(lost, string(joinLinkRole)) {
			if err := s.endJoinLink(ctx, tx, q, actor); err != nil {
				return err
			}
		}
		if err := s.expireInvites(ctx, tx, q, actor, lost); err != nil {
			return err
		}
		if err := s.projects.RoleChanged(ctx, tx, actor, userID, role); err != nil {
			return err
		}
		if err := q.SetMemberRole(ctx, store.SetMemberRoleParams{WorkspaceID: actor.WorkspaceID, UserID: userID, Role: string(role)}); err != nil {
			return err
		}
		if err := s.keepAnOwner(ctx, tx, q, actor.WorkspaceID); err != nil {
			return err
		}
		if !takesSeat(authz.Role(member.Role)) {
			if err := seats.Check(ctx); err != nil {
				return err
			}
		}
		return s.publishMember(ctx, tx, event.MemberRoleChanged, actor.WorkspaceID, actor.UserID, userID,
			map[string]event.Change{"role": {Old: member.Role, New: role}})
	})
}

// removeMember ends a membership. Everyone may end their own.
func (s *Service) removeMember(ctx context.Context, actor authz.Actor, userID uuid.UUID) error {
	return s.change(ctx, actor, func(tx pgx.Tx, q *store.Queries, actor authz.Actor) error {
		role := string(actor.Role)
		if userID != actor.UserID {
			member, err := managedMember(ctx, q, actor, userID)
			if err != nil {
				return err
			}
			role = member.Role
		}
		// Close the ways back in first. Joining locks the link or invite before it adds
		// the member; the same order here keeps the two from waiting for each other.
		if err := s.endJoinLink(ctx, tx, q, actor); err != nil {
			return err
		}
		email, err := s.users.Email(ctx, tx, userID)
		if err != nil {
			return err
		}
		if _, err := s.revokeByEmail(ctx, tx, q, actor, []string{email}); err != nil {
			return err
		}
		if err := s.expireInvites(ctx, tx, q, actor, lostRoles(actor.WorkspaceID, authz.Role(role), "")); err != nil {
			return err
		}
		if err := s.projects.MemberLeaves(ctx, tx, actor, userID); err != nil {
			return err
		}
		if err := q.DeleteMembership(ctx, store.DeleteMembershipParams{WorkspaceID: actor.WorkspaceID, UserID: userID}); err != nil {
			return err
		}
		if err := s.keepAnOwner(ctx, tx, q, actor.WorkspaceID); err != nil {
			return err
		}
		return s.publishMember(ctx, tx, event.MemberRemoved, actor.WorkspaceID, actor.UserID, userID,
			map[string]event.Change{"role": {Old: role}})
	})
}

// lostRoles returns the roles that someone can no longer give when their own role changes.
// An empty new role stands for the end of the membership.
func lostRoles(workspaceID uuid.UUID, before, after authz.Role) (lost []string) {
	manages := func(own, role authz.Role) bool {
		return requireToManage(authz.Actor{WorkspaceID: workspaceID, Role: own}, role) == nil
	}
	for _, role := range authz.Roles() {
		if manages(before, role) && !manages(after, role) {
			lost = append(lost, string(role))
		}
	}
	return lost
}

// expireInvites ends the open invites for the roles from lostRoles. The person could see
// their links, and signing up with an invite does not prove who owns the address, so they
// could get the role back with one. The invites stay listed and can be renewed.
func (s *Service) expireInvites(ctx context.Context, tx pgx.Tx, q *store.Queries, actor authz.Actor, roles []string) error {
	if len(roles) == 0 {
		return nil
	}
	expired, err := q.ExpireInvites(ctx, store.ExpireInvitesParams{WorkspaceID: actor.WorkspaceID, Roles: roles})
	if err != nil {
		return err
	}
	for _, i := range expired {
		if err := s.events.Publish(ctx, tx, event.Event{
			WorkspaceID: actor.WorkspaceID, Type: event.InviteExpired, ActorID: actor.UserID, SubjectType: "invite", SubjectID: i.ID, SubjectName: i.Email,
			Changes: map[string]event.Change{"expires_at": {Old: i.OldExpiresAt.UTC(), New: i.ExpiresAt.UTC()}},
		}); err != nil {
			return err
		}
	}
	return nil
}

// endJoinLink deletes the join link if there is one.
func (s *Service) endJoinLink(ctx context.Context, tx pgx.Tx, q *store.Queries, actor authz.Actor) error {
	id, err := q.DeleteJoinLink(ctx, actor.WorkspaceID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return s.events.Publish(ctx, tx, event.Event{
		WorkspaceID: actor.WorkspaceID, Type: event.JoinLinkRevoked, ActorID: actor.UserID, SubjectType: "join_link", SubjectID: id,
	})
}

// managedMember returns a member whom the actor may change.
func managedMember(ctx context.Context, q *store.Queries, actor authz.Actor, userID uuid.UUID) (store.GetMemberRow, error) {
	if err := require(actor, authz.MemberManage); err != nil {
		return store.GetMemberRow{}, err
	}
	member, err := q.GetMember(ctx, store.GetMemberParams{WorkspaceID: actor.WorkspaceID, UserID: userID})
	if errors.Is(err, pgx.ErrNoRows) {
		return store.GetMemberRow{}, httpapi.NotFound()
	}
	if err != nil {
		return store.GetMemberRow{}, err
	}
	return member, requireToManage(actor, authz.Role(member.Role))
}

// requireOpen refuses an owner who can never sign in.
func (s *Service) requireOpen(ctx context.Context, tx pgx.Tx, userID uuid.UUID) error {
	open, err := s.users.HasOpen(ctx, tx, []uuid.UUID{userID})
	if err == nil && !open {
		return errClosedOwner
	}
	return err
}

// keepAnOwner undoes a change that leaves the workspace without an owner who can sign in.
func (s *Service) keepAnOwner(ctx context.Context, tx pgx.Tx, q *store.Queries, workspaceID uuid.UUID) error {
	owners, err := q.ListOwners(ctx, workspaceID)
	if err != nil {
		return err
	}
	open, err := s.users.HasOpen(ctx, tx, owners)
	if err == nil && !open {
		return errLastOwner
	}
	return err
}

func (s *Service) publishMember(ctx context.Context, tx pgx.Tx, t event.Type, workspaceID, actorID, userID uuid.UUID, changes map[string]event.Change) error {
	return s.events.Publish(ctx, tx, event.Event{
		WorkspaceID: workspaceID, Type: t, ActorID: actorID, SubjectType: "member", SubjectID: userID, Changes: changes,
	})
}
