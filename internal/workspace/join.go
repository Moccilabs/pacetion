package workspace

import (
	"bytes"
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/event"
	"github.com/Moccilabs/pacetion/internal/workspace/store"
)

// joinLinkRole is what everyone gets who joins with the shared link.
const joinLinkRole = authz.Member

// invitation is what someone who holds a link may know before they join.
type invitation struct {
	target    linkTarget
	Workspace store.Workspace
	Role      authz.Role
	Email     string // the invited address, or "" for the join link
	InvitedBy string // or "" for the join link
	ExpiresAt time.Time
}

// lookUp returns what a link leads to.
func (s *Service) lookUp(ctx context.Context, token string) (invitation, error) {
	target, ok := s.links.parse(token)
	if !ok {
		return invitation{}, errInviteInvalid
	}
	found := invitation{target: target, Role: joinLinkRole}
	err := s.db.InWorkspace(ctx, target.workspaceID, func(tx pgx.Tx) error {
		q := store.New(tx)
		if target.kind == joinLink {
			row, err := q.GetJoinLink(ctx, target.workspaceID)
			if err != nil {
				return err
			}
			if row.ID != target.id {
				return errInviteInvalid
			}
			found.ExpiresAt = row.ExpiresAt
		} else {
			row, err := q.GetInvite(ctx, store.GetInviteParams{WorkspaceID: target.workspaceID, ID: target.id})
			if err != nil {
				return err
			}
			if row.Expired {
				return errInviteInvalid
			}
			found.Email, found.Role, found.ExpiresAt = row.Email, authz.Role(row.Role), row.ExpiresAt
			if row.InvitedBy != nil {
				names, err := s.users.Names(ctx, tx, []uuid.UUID{*row.InvitedBy})
				if err != nil {
					return err
				}
				found.InvitedBy = names[*row.InvitedBy]
			}
		}
		var err error
		found.Workspace, err = q.GetWorkspace(ctx, target.workspaceID)
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return invitation{}, errInviteInvalid
	}
	return found, err
}

// accept adds a signed-in user to the workspace of the link. Members get their
// workspace back unchanged.
func (s *Service) accept(ctx context.Context, userID uuid.UUID, token string) (w Workspace, err error) {
	target, ok := s.links.parse(token)
	if !ok {
		return Workspace{}, errInviteInvalid
	}
	err = s.db.InWorkspace(ctx, target.workspaceID, func(tx pgx.Tx) error {
		email, err := s.users.Email(ctx, tx, userID)
		if err != nil {
			return err
		}
		if err := s.join(ctx, tx, target, userID, email); err != nil {
			return err
		}
		q := store.New(tx)
		row, err := q.GetWorkspace(ctx, target.workspaceID)
		if err != nil {
			return err
		}
		member, err := q.GetMember(ctx, store.GetMemberParams{WorkspaceID: target.workspaceID, UserID: userID})
		w = fromRow(row, authz.Role(member.Role))
		return err
	})
	// The workspace was archived, or the member removed, while this was going on.
	if errors.Is(err, pgx.ErrNoRows) {
		return Workspace{}, errInviteInvalid
	}
	return w, err
}

// join uses up the invite, or checks the join link, and adds the user.
func (s *Service) join(ctx context.Context, tx pgx.Tx, target linkTarget, userID uuid.UUID, email string) error {
	q := store.New(tx)
	actor := authz.Actor{UserID: userID, WorkspaceID: target.workspaceID}
	// Links to an archived workspace do not work, and nobody can revoke them meanwhile.
	if _, err := q.GetWorkspace(ctx, target.workspaceID); errors.Is(err, pgx.ErrNoRows) {
		return errInviteInvalid
	} else if err != nil {
		return err
	}
	seats, err := s.holdSeats(ctx, tx, target.workspaceID)
	if err != nil {
		return err
	}
	role := joinLinkRole
	if target.kind == joinLink {
		locked, err := q.LockJoinLink(ctx, store.LockJoinLinkParams{WorkspaceID: target.workspaceID, ID: target.id})
		if err != nil {
			return err
		}
		if locked == 0 {
			return errInviteInvalid
		}
		// A member can neither use nor renew an invite. It goes before the member is added,
		// in the same order as everywhere else: link, invites, membership.
		if _, err := s.revokeByEmail(ctx, tx, q, actor, []string{email}); err != nil {
			return err
		}
	} else {
		taken, err := q.TakeInvite(ctx, store.TakeInviteParams{WorkspaceID: target.workspaceID, ID: target.id})
		if errors.Is(err, pgx.ErrNoRows) {
			return errInviteInvalid
		}
		if err != nil {
			return err
		}
		if taken.Email != email {
			return errOtherAddress(taken.Email) // the transaction puts the invite back
		}
		role = authz.Role(taken.Role)
	}
	id, err := uuid.NewV7()
	if err != nil {
		return err
	}
	added, err := q.AddMember(ctx, store.AddMemberParams{ID: id, WorkspaceID: target.workspaceID, UserID: userID, Role: string(role)})
	if err != nil {
		return err
	}
	if added == 0 { // already a member
		if target.kind == inviteLink {
			return s.publishRevoked(ctx, tx, actor, target.id, email, string(role))
		}
		return nil
	}
	if takesSeat(role) {
		if err := seats.Check(ctx); err != nil { // the transaction puts the invite back
			return err
		}
	}
	return s.publishMember(ctx, tx, event.MemberJoined, target.workspaceID, userID, userID,
		map[string]event.Change{"role": {New: role}, "via": {New: target.kind}})
}

// InvitedTo tells the sign-up which workspace a link leads to, and for which address
// it is. The address is empty when the link is for anyone.
func (s *Service) InvitedTo(ctx context.Context, token string) (workspaceID uuid.UUID, email string, err error) {
	found, err := s.lookUp(ctx, token)
	return found.target.workspaceID, found.Email, err
}

// Join adds an account to the workspace of the link, inside the transaction that
// creates the account. tx must be inside the workspace from InvitedTo.
func (s *Service) Join(ctx context.Context, tx pgx.Tx, token string, userID uuid.UUID, email string) error {
	target, ok := s.links.parse(token)
	if !ok {
		return errInviteInvalid
	}
	return s.join(ctx, tx, target, userID, email)
}

// FindInvite returns the token of the newest open invite for an address, or "" if there is none.
// It looks into one workspace after the other, because invites are only visible inside theirs.
func (s *Service) FindInvite(ctx context.Context, email string) (string, error) {
	var workspaces []uuid.UUID
	if err := s.db.InGlobal(ctx, func(tx pgx.Tx) (err error) {
		workspaces, err = store.New(tx).ListWorkspaceIDs(ctx)
		return err
	}); err != nil {
		return "", err
	}
	var newest linkTarget
	for _, workspaceID := range workspaces {
		err := s.db.InWorkspace(ctx, workspaceID, func(tx pgx.Tx) error {
			id, err := store.New(tx).FindInvite(ctx, store.FindInviteParams{WorkspaceID: workspaceID, Email: email})
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			if err == nil && bytes.Compare(id[:], newest.id[:]) > 0 { // the IDs begin with the time
				newest = linkTarget{kind: inviteLink, workspaceID: workspaceID, id: id}
			}
			return err
		})
		if err != nil {
			return "", err
		}
	}
	if newest.id == uuid.Nil {
		return "", nil
	}
	return s.links.token(newest), nil
}
