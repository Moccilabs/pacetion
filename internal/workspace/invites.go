package workspace

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/event"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/platform/mail"
	"github.com/Moccilabs/pacetion/internal/workspace/store"
)

// linkLifetime applies to invites and to the join link.
const linkLifetime = 7 * 24 * time.Hour

var (
	// The same for every reason, so that a token tells nothing about what once existed.
	errInviteInvalid = httpapi.NewProblem(http.StatusGone, "invite_invalid",
		"This invite no longer works. It has expired, was revoked, or has already been used. Ask a workspace admin for a new one.")
	errAlreadyMember = httpapi.NewProblem(http.StatusConflict, "already_member",
		"This person is already a member of the workspace.")
)

func errOtherAddress(email string) error {
	return httpapi.NewProblem(http.StatusForbidden, "invite_for_other_address",
		fmt.Sprintf("This invite is for %s. Sign in with that address to use it.", email))
}

// newInvite is one person to invite.
type newInvite struct {
	Email string
	Role  authz.Role
}

// invite is an open invite as an actor who manages members sees it.
type invite struct {
	ID        uuid.UUID
	Email     string
	Role      authz.Role
	InvitedBy string // the name, or "" when that account is gone
	CreatedAt time.Time
	ExpiresAt time.Time
	URL       string // "" when it has expired, or when the actor may not hand out the role
}

// createInvites invites all people, or nobody if one row has a problem.
func (s *Service) createInvites(ctx context.Context, actor authz.Actor, people []newInvite) ([]invite, error) {
	// Someone without the permission gets that answer, whatever they sent.
	for _, p := range people {
		if err := requireToManage(actor, p.Role); err != nil {
			return nil, err
		}
	}
	problems := map[int]string{}
	seen := map[string]bool{}
	for i, p := range people {
		email, ok := mail.ParseAddress(p.Email)
		switch {
		case !ok:
			problems[i] = "enter a valid email address"
		case seen[email]:
			problems[i] = "this address is listed twice"
		}
		seen[email] = true
		people[i].Email = email
	}
	if len(problems) > 0 {
		return nil, rowProblems(problems)
	}

	var created []invite
	err := s.change(ctx, actor, func(tx pgx.Tx, q *store.Queries, actor authz.Actor) (err error) {
		for _, p := range people {
			if err := requireToManage(actor, p.Role); err != nil {
				return err
			}
		}
		seats, err := s.holdSeats(ctx, tx, actor.WorkspaceID)
		if err != nil {
			return err
		}
		var members map[string]bool
		if created, members, err = s.addInvites(ctx, tx, q, actor, people); err != nil {
			return err
		}
		for i, p := range people {
			if members[p.Email] {
				problems[i] = "this person is already a member"
			}
		}
		if len(problems) > 0 {
			return rowProblems(problems)
		}
		if !slices.ContainsFunc(people, func(p newInvite) bool { return takesSeat(p.Role) }) {
			return nil
		}
		return seats.Check(ctx)
	})
	return created, err
}

func rowProblems(problems map[int]string) error {
	details := make([]error, 0, len(problems))
	for i := 0; len(details) < len(problems); i++ {
		if message, ok := problems[i]; ok {
			details = append(details, &huma.ErrorDetail{Location: fmt.Sprintf("body.invites[%d].email", i), Message: message})
		}
	}
	return huma.Error422UnprocessableEntity("Check the highlighted rows. Nobody was invited yet.", details...)
}

// addInvites replaces the invites these addresses have. It creates nothing if some of
// them belong to members, which it returns; the caller then has to fail.
func (s *Service) addInvites(ctx context.Context, tx pgx.Tx, q *store.Queries, actor authz.Actor, people []newInvite) (created []invite, members map[string]bool, err error) {
	emails := make([]string, len(people))
	for i, p := range people {
		emails[i] = p.Email
	}
	// Deleting first waits for someone who is just accepting one of the old invites.
	// The check for members after it then sees them.
	replaced, err := s.revokeByEmail(ctx, tx, q, actor, emails)
	if err != nil {
		return nil, nil, err
	}
	for _, old := range replaced {
		if err := requireToManage(actor, authz.Role(old.Role)); err != nil {
			return nil, nil, err
		}
	}
	if members, err = s.membersByEmail(ctx, tx, q, actor.WorkspaceID, emails); err != nil || len(members) > 0 {
		return nil, members, err
	}
	names, err := s.users.Names(ctx, tx, []uuid.UUID{actor.UserID})
	if err != nil {
		return nil, nil, err
	}

	created = make([]invite, len(people))
	for i, p := range people {
		id, err := uuid.NewV7()
		if err != nil {
			return nil, nil, err
		}
		row, err := q.CreateInvite(ctx, store.CreateInviteParams{
			ID: id, WorkspaceID: actor.WorkspaceID, Email: p.Email, Role: string(p.Role), InvitedBy: actor.UserID, Lifetime: linkLifetime,
		})
		if err != nil {
			return nil, nil, err
		}
		if err := s.events.Publish(ctx, tx, event.Event{
			WorkspaceID: actor.WorkspaceID, Type: event.InviteCreated, ActorID: actor.UserID, SubjectType: "invite", SubjectID: id,
			Changes: map[string]event.Change{"email": {New: p.Email}, "role": {New: p.Role}},
		}); err != nil {
			return nil, nil, err
		}
		if s.sendsEmail {
			if _, err := s.jobs.InsertTx(ctx, tx, inviteEmailArgs{WorkspaceID: actor.WorkspaceID, InviteID: id}, nil); err != nil {
				return nil, nil, fmt.Errorf("queue invite email: %w", err)
			}
		}
		created[i] = invite{
			ID: id, Email: p.Email, Role: p.Role, InvitedBy: names[actor.UserID], CreatedAt: row.CreatedAt, ExpiresAt: row.ExpiresAt,
			URL: s.links.url(linkTarget{inviteLink, actor.WorkspaceID, id}),
		}
	}
	return created, nil, nil
}

// revokeByEmail deletes the open invites of these addresses.
func (s *Service) revokeByEmail(ctx context.Context, tx pgx.Tx, q *store.Queries, actor authz.Actor, emails []string) ([]store.DeleteInvitesByEmailRow, error) {
	revoked, err := q.DeleteInvitesByEmail(ctx, store.DeleteInvitesByEmailParams{WorkspaceID: actor.WorkspaceID, Emails: emails})
	if err != nil {
		return nil, err
	}
	for _, old := range revoked {
		if err := s.publishRevoked(ctx, tx, actor, old.ID, old.Email, old.Role); err != nil {
			return nil, err
		}
	}
	return revoked, nil
}

func (s *Service) publishRevoked(ctx context.Context, tx pgx.Tx, actor authz.Actor, id uuid.UUID, email, role string) error {
	return s.events.Publish(ctx, tx, event.Event{
		WorkspaceID: actor.WorkspaceID, Type: event.InviteRevoked, ActorID: actor.UserID, SubjectType: "invite", SubjectID: id,
		Changes: map[string]event.Change{"email": {Old: email}, "role": {Old: role}},
	})
}

// membersByEmail returns which of the addresses belong to members.
func (s *Service) membersByEmail(ctx context.Context, tx pgx.Tx, q *store.Queries, workspaceID uuid.UUID, emails []string) (map[string]bool, error) {
	accounts, err := s.users.IDsByEmail(ctx, tx, emails)
	if err != nil {
		return nil, err
	}
	ids, err := q.ListMemberIDs(ctx, store.ListMemberIDsParams{
		WorkspaceID: workspaceID, UserIds: slices.Collect(maps.Values(accounts)),
	})
	members := map[string]bool{}
	for email, id := range accounts {
		if slices.Contains(ids, id) {
			members[email] = true
		}
	}
	return members, err
}

// renewInvite replaces an invite with a new one for the same address and role.
func (s *Service) renewInvite(ctx context.Context, actor authz.Actor, id uuid.UUID) (renewed invite, err error) {
	err = s.change(ctx, actor, func(tx pgx.Tx, q *store.Queries, actor authz.Actor) error {
		old, err := managedInvite(ctx, q, actor, id)
		if err != nil {
			return err
		}
		seats, err := s.holdSeats(ctx, tx, actor.WorkspaceID)
		if err != nil {
			return err
		}
		created, members, err := s.addInvites(ctx, tx, q, actor, []newInvite{{Email: old.Email, Role: authz.Role(old.Role)}})
		if err != nil {
			return err
		}
		if len(members) > 0 {
			return errAlreadyMember
		}
		renewed = created[0]
		if !takesSeat(renewed.Role) {
			return nil
		}
		return seats.Check(ctx)
	})
	return renewed, err
}

func (s *Service) revokeInvite(ctx context.Context, actor authz.Actor, id uuid.UUID) error {
	return s.change(ctx, actor, func(tx pgx.Tx, q *store.Queries, actor authz.Actor) error {
		old, err := managedInvite(ctx, q, actor, id)
		if err != nil {
			return err
		}
		deleted, err := q.DeleteInvite(ctx, store.DeleteInviteParams{WorkspaceID: actor.WorkspaceID, ID: id})
		if err != nil {
			return err
		}
		if deleted == 0 { // accepted just now
			return httpapi.NotFound()
		}
		return s.publishRevoked(ctx, tx, actor, id, old.Email, old.Role)
	})
}

// managedInvite returns an invite that the actor may replace or revoke.
func managedInvite(ctx context.Context, q *store.Queries, actor authz.Actor, id uuid.UUID) (store.GetInviteRow, error) {
	if err := require(actor, authz.MemberManage); err != nil {
		return store.GetInviteRow{}, err
	}
	row, err := q.GetInvite(ctx, store.GetInviteParams{WorkspaceID: actor.WorkspaceID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return store.GetInviteRow{}, httpapi.NotFound()
	}
	if err != nil {
		return store.GetInviteRow{}, err
	}
	return row, requireToManage(actor, authz.Role(row.Role))
}

// listInvites returns open and expired invites, the newest first, and how many there are
// without the search and role filter.
func (s *Service) listInvites(ctx context.Context, actor authz.Actor, search, role, cursor string, limit int) (items []invite, next string, total int, err error) {
	if err := require(actor, authz.MemberManage); err != nil {
		return nil, "", 0, err
	}
	before, err := httpapi.DecodeCursor(cursor)
	if err != nil {
		return nil, "", 0, err
	}
	err = s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		q := store.New(tx)
		rows, err := q.ListInvites(ctx, store.ListInvitesParams{
			WorkspaceID: actor.WorkspaceID, Before: before, Role: role, Search: search, MaxRows: int32(limit + 1),
		})
		if err != nil {
			return err
		}
		if len(rows) > limit {
			rows = rows[:limit]
			next = httpapi.EncodeCursor(rows[limit-1].ID)
		}
		count, err := q.CountInvites(ctx, actor.WorkspaceID)
		if err != nil {
			return err
		}
		total = int(count)
		var inviters []uuid.UUID
		for _, row := range rows {
			if row.InvitedBy != nil {
				inviters = append(inviters, *row.InvitedBy)
			}
		}
		names, err := s.users.Names(ctx, tx, inviters)
		if err != nil {
			return err
		}
		items = make([]invite, len(rows))
		for i, row := range rows {
			items[i] = invite{ID: row.ID, Email: row.Email, Role: authz.Role(row.Role), CreatedAt: row.CreatedAt, ExpiresAt: row.ExpiresAt}
			if row.InvitedBy != nil {
				items[i].InvitedBy = names[*row.InvitedBy]
			}
			// An invite for a new address proves nothing about who opens it. With the link
			// of an owner's invite, an admin could make themselves an owner.
			if !row.Expired && requireToManage(actor, items[i].Role) == nil {
				items[i].URL = s.links.url(linkTarget{inviteLink, actor.WorkspaceID, row.ID})
			}
		}
		return nil
	})
	return items, next, total, err
}

// joinLinkInfo is the link that lets anyone join as a member.
type joinLinkInfo struct {
	URL       string
	ExpiresAt time.Time
}

// getJoinLink returns the current link. It makes a new one if there is none, or
// always with reset, which ends the old one.
func (s *Service) getJoinLink(ctx context.Context, actor authz.Actor, reset bool) (link joinLinkInfo, err error) {
	err = s.change(ctx, actor, func(tx pgx.Tx, q *store.Queries, actor authz.Actor) error {
		if err := requireToManage(actor, joinLinkRole); err != nil {
			return err
		}
		if !reset {
			row, err := q.GetJoinLink(ctx, actor.WorkspaceID)
			if err == nil {
				link = joinLinkInfo{URL: s.links.url(linkTarget{joinLink, actor.WorkspaceID, row.ID}), ExpiresAt: row.ExpiresAt}
				return nil
			}
			if !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
		}
		id, err := uuid.NewV7()
		if err != nil {
			return err
		}
		link.URL = s.links.url(linkTarget{joinLink, actor.WorkspaceID, id})
		link.ExpiresAt, err = q.SetJoinLink(ctx, store.SetJoinLinkParams{WorkspaceID: actor.WorkspaceID, ID: id, Lifetime: linkLifetime})
		if err != nil {
			return err
		}
		return s.events.Publish(ctx, tx, event.Event{
			WorkspaceID: actor.WorkspaceID, Type: event.JoinLinkCreated, ActorID: actor.UserID, SubjectType: "join_link", SubjectID: id,
			Changes: map[string]event.Change{"expires_at": {New: link.ExpiresAt.UTC()}},
		})
	})
	return link, err
}
