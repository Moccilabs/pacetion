package workspace

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"

	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
)

type roleBody struct {
	Role        string             `json:"role" enum:"owner,admin,member,guest"`
	Permissions []authz.Permission `json:"permissions" nullable:"false" doc:"Clients ignore names they do not know."`
}

type roleListBody struct {
	Items []roleBody `json:"items" nullable:"false" doc:"The most powerful role first."`
}

type roleListOutput struct {
	Body roleListBody
}

// Huma ignores the fields of embedded structs that are not exported, so these inputs
// repeat the slug instead of embedding memberInput.

type oneMemberInput struct {
	Slug   string    `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	UserID uuid.UUID `path:"user_id"`
}

type memberChangeBody struct {
	Role    string `json:"role" enum:"owner,admin,member,guest"`
	Version int32  `json:"version" doc:"The version from the member list. If the role has changed since then, the answer is 409."`
}

type changeMemberInput struct {
	Slug   string    `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	UserID uuid.UUID `path:"user_id"`
	Body   memberChangeBody
}

func (s *Service) registerMembers(members huma.API) {
	tags := []string{"Members"}
	huma.Register(members, huma.Operation{
		OperationID: "list-roles", Method: http.MethodGet, Path: "/roles", Tags: tags,
		Summary: "List what each role may do", Errors: []int{http.StatusForbidden},
	}, func(ctx context.Context, _ *memberInput) (*roleListOutput, error) {
		if err := require(httpapi.CurrentActor(ctx), authz.MemberView); err != nil {
			return nil, err
		}
		out := &roleListOutput{}
		for _, role := range authz.Roles() {
			out.Body.Items = append(out.Body.Items, roleBody{Role: string(role), Permissions: authz.Grants(role)})
		}
		return out, nil
	})

	huma.Register(members, huma.Operation{
		OperationID: "change-member-role", Method: http.MethodPatch, Path: "/members/{user_id}", Tags: tags,
		Summary: "Change a member's role",
		Description: "The new role counts from the member's next request. Open invites for roles that the member can no longer give " +
			"stop working, and can be renewed. The join link ends when the member can no longer invite members.",
		DefaultStatus: http.StatusNoContent,
		Errors:        []int{http.StatusForbidden, http.StatusConflict, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *changeMemberInput) (*struct{}, error) {
		return nil, s.changeRole(ctx, httpapi.CurrentActor(ctx), in.UserID, authz.Role(in.Body.Role), in.Body.Version)
	})

	huma.Register(members, huma.Operation{
		OperationID: "remove-member", Method: http.MethodDelete, Path: "/members/{user_id}", Tags: tags,
		Summary: "Remove a member, or leave the workspace",
		Description: "Everyone may remove themselves. The join link and open invites for the person's address stop working, " +
			"so that they cannot come back with them. If the person could manage members, this also goes for all open invites they could " +
			"see. Those stay listed and can be renewed.",
		DefaultStatus: http.StatusNoContent, Errors: []int{http.StatusForbidden, http.StatusConflict, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *oneMemberInput) (*struct{}, error) {
		return nil, s.removeMember(ctx, httpapi.CurrentActor(ctx), in.UserID)
	})
}

type inviteBody struct {
	ID        uuid.UUID `json:"id"`
	Email     string    `json:"email"`
	Role      string    `json:"role" enum:"owner,admin,member,guest"`
	InvitedBy string    `json:"invited_by,omitempty" doc:"The name of the person who sent it. Missing when that account is gone."`
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
	URL       string    `json:"url,omitempty" doc:"The link to pass on. Missing when the invite has expired, and on an owner's invite unless you may add owners."`
}

func toInviteBody(i invite) inviteBody {
	return inviteBody{
		ID: i.ID, Email: i.Email, Role: string(i.Role), InvitedBy: i.InvitedBy,
		CreatedAt: i.CreatedAt.UTC(), ExpiresAt: i.ExpiresAt.UTC(), URL: i.URL,
	}
}

type inviteOutput struct {
	Body inviteBody
}

type newInviteBody struct {
	Email string `json:"email" maxLength:"254"`
	Role  string `json:"role" enum:"owner,admin,member,guest"`
}

type createInvitesInput struct {
	Slug string `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Body newInvitesBody
}

type newInvitesBody struct {
	Invites []newInviteBody `json:"invites" nullable:"false" minItems:"1" maxItems:"20"`
}

type createdInvitesBody struct {
	Items []inviteBody `json:"items" nullable:"false" doc:"In the order of the request."`
}

type createInvitesOutput struct {
	Body createdInvitesBody
}

type listInvitesInput struct {
	Slug   string `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Search string `query:"search" maxLength:"254" pattern:"^[^\\p{Cc}]*$" patternDescription:"text on one line" doc:"Part of an email address."`
	Role   string `query:"role" enum:"owner,admin,member,guest"`
	Cursor string `query:"cursor" maxLength:"100" doc:"next_cursor of the previous page."`
	Limit  int    `query:"limit" minimum:"1" maximum:"100" default:"50"`
}

type inviteListBody struct {
	Items      []inviteBody `json:"items" nullable:"false"`
	Total      int          `json:"total" doc:"How many open and expired invites the workspace has, whatever the search and filter."`
	NextCursor string       `json:"next_cursor,omitempty" doc:"Missing on the last page."`
}

type inviteListOutput struct {
	Body inviteListBody
}

type oneInviteInput struct {
	Slug     string    `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	InviteID uuid.UUID `path:"invite_id"`
}

type joinLinkBody struct {
	URL       string    `json:"url" doc:"Anyone with this link can join as a member."`
	ExpiresAt time.Time `json:"expires_at"`
}

type joinLinkOutput struct {
	Body joinLinkBody
}

func (s *Service) registerInvites(members huma.API) {
	tags := []string{"Invites"}
	huma.Register(members, huma.Operation{
		OperationID: "create-invites", Method: http.MethodPost, Path: "/invites", Tags: tags,
		Summary: "Invite people by email address",
		Description: "Creates all invites or none. An invite is valid for 7 days, works once, and replaces an earlier one for the same address. " +
			"It is only emailed if the installation lists the feature `email`; otherwise pass on the links yourself.",
		DefaultStatus: http.StatusCreated, Errors: []int{http.StatusForbidden, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *createInvitesInput) (*createInvitesOutput, error) {
		people := make([]newInvite, len(in.Body.Invites))
		for i, p := range in.Body.Invites {
			people[i] = newInvite{Email: p.Email, Role: authz.Role(p.Role)}
		}
		created, err := s.createInvites(ctx, httpapi.CurrentActor(ctx), people)
		if err != nil {
			return nil, err
		}
		return &createInvitesOutput{Body: createdInvitesBody{Items: inviteBodies(created)}}, nil
	})

	huma.Register(members, huma.Operation{
		OperationID: "list-invites", Method: http.MethodGet, Path: "/invites", Tags: tags,
		Summary: "List pending invites", Description: "The newest first. Expired invites stay until they are renewed or revoked.",
		Errors: []int{http.StatusBadRequest, http.StatusForbidden, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *listInvitesInput) (*inviteListOutput, error) {
		items, next, total, err := s.listInvites(ctx, httpapi.CurrentActor(ctx), in.Search, in.Role, in.Cursor, in.Limit)
		if err != nil {
			return nil, err
		}
		return &inviteListOutput{Body: inviteListBody{Items: inviteBodies(items), Total: total, NextCursor: next}}, nil
	})

	huma.Register(members, huma.Operation{
		OperationID: "renew-invite", Method: http.MethodPost, Path: "/invites/{invite_id}/renew", Tags: tags,
		Summary: "Replace an invite with a new one", Description: "For the same address and role. The old link stops working.",
		DefaultStatus: http.StatusCreated,
		Errors:        []int{http.StatusForbidden, http.StatusConflict, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *oneInviteInput) (*inviteOutput, error) {
		renewed, err := s.renewInvite(ctx, httpapi.CurrentActor(ctx), in.InviteID)
		if err != nil {
			return nil, err
		}
		return &inviteOutput{Body: toInviteBody(renewed)}, nil
	})

	huma.Register(members, huma.Operation{
		OperationID: "revoke-invite", Method: http.MethodDelete, Path: "/invites/{invite_id}", Tags: tags,
		Summary: "Revoke an invite", DefaultStatus: http.StatusNoContent,
		Errors: []int{http.StatusForbidden, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *oneInviteInput) (*struct{}, error) {
		return nil, s.revokeInvite(ctx, httpapi.CurrentActor(ctx), in.InviteID)
	})

	joinLinkOperation := func(id, method, path, summary, description string, reset bool) {
		huma.Register(members, huma.Operation{
			OperationID: id, Method: method, Path: path, Tags: tags, Summary: summary, Description: description,
			DefaultStatus: http.StatusOK, Errors: []int{http.StatusForbidden},
		}, func(ctx context.Context, _ *memberInput) (*joinLinkOutput, error) {
			link, err := s.getJoinLink(ctx, httpapi.CurrentActor(ctx), reset)
			if err != nil {
				return nil, err
			}
			return &joinLinkOutput{Body: joinLinkBody{URL: link.URL, ExpiresAt: link.ExpiresAt.UTC()}}, nil
		})
	}
	joinLinkOperation("ensure-join-link", http.MethodPut, "/join-link", "Get the join link",
		"Creates a link if there is none or it has expired. Anyone with the link can join as a member for 7 days.", false)
	joinLinkOperation("reset-join-link", http.MethodPost, "/join-link/reset", "Replace the join link",
		"The old link stops working.", true)
}

func inviteBodies(invites []invite) []inviteBody {
	bodies := make([]inviteBody, len(invites))
	for i, item := range invites {
		bodies[i] = toInviteBody(item)
	}
	return bodies
}

type tokenInput struct {
	Body inviteTokenBody
}

// inviteTokenBody carries the token, which must not be part of a path: paths are logged.
type inviteTokenBody struct {
	Token string `json:"token" maxLength:"200" doc:"The last part of an invite or join link."`
}

type invitationBody struct {
	Kind                 string    `json:"kind" enum:"invite,join" doc:"An invite is for one address and works once. A join link is for anyone."`
	WorkspaceName        string    `json:"workspace_name"`
	WorkspaceDescription string    `json:"workspace_description" doc:"Can be empty."`
	WorkspaceSlug        string    `json:"workspace_slug"`
	Role                 string    `json:"role" enum:"owner,admin,member,guest"`
	Email                string    `json:"email,omitempty" doc:"The invited address. Missing for a join link."`
	InvitedBy            string    `json:"invited_by,omitempty" doc:"The name of the person who sent the invite."`
	ExpiresAt            time.Time `json:"expires_at"`
}

type invitationOutput struct {
	Body invitationBody
}

// registerJoin adds what people outside the workspace can do with a link.
func (s *Service) registerJoin(api, authed huma.API) {
	tags := []string{"Invites"}
	huma.Register(api, huma.Operation{
		OperationID: "look-up-invite", Method: http.MethodPost, Path: "/invites/lookup", Tags: tags,
		Summary:     "See where an invite or join link leads",
		Description: "Needs no account. An expired, revoked, used or unknown link gets 410, always with the same code.",
		Errors:      []int{http.StatusGone, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *tokenInput) (*invitationOutput, error) {
		found, err := s.lookUp(ctx, in.Body.Token)
		if err != nil {
			return nil, err
		}
		return &invitationOutput{Body: invitationBody{
			Kind: string(found.target.kind), WorkspaceName: found.Workspace.Name, WorkspaceDescription: found.Workspace.Description, WorkspaceSlug: found.Workspace.Slug, Role: string(found.Role),
			Email: found.Email, InvitedBy: found.InvitedBy, ExpiresAt: found.ExpiresAt.UTC(),
		}}, nil
	})

	huma.Register(authed, huma.Operation{
		OperationID: "accept-invite", Method: http.MethodPost, Path: "/invites/accept", Tags: tags,
		Summary: "Join a workspace with the signed-in account",
		Description: "Returns the workspace. Someone who is already a member keeps their role. " +
			"An invite for another address gets 403 with the code `invite_for_other_address`.",
		Errors: []int{http.StatusForbidden, http.StatusGone, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *tokenInput) (*workspaceOutput, error) {
		w, err := s.accept(ctx, httpapi.CurrentUser(ctx).ID, in.Body.Token)
		if err != nil {
			return nil, err
		}
		return &workspaceOutput{Body: toBody(w)}, nil
	})
}
