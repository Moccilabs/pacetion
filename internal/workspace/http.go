package workspace

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/workspace/store"
)

type workspaceBody struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
	Slug string    `json:"slug" doc:"The workspace's part of the URL."`
	Role string    `json:"role" enum:"owner,admin,member,guest" doc:"The role of the signed-in user."`
	// Clients choose by these names what to show, so they need no table of roles.
	Permissions []authz.Permission `json:"permissions" nullable:"false" doc:"What the signed-in user may do in the whole workspace. Clients ignore names they do not know."`
	Description string             `json:"description" doc:"Shown on the invite page. Can be empty."`
	Timezone    string             `json:"timezone" example:"Asia/Jakarta" doc:"An IANA name. Applies to due dates and cycles."`
	WeekStart   string             `json:"week_start" enum:"monday,sunday,saturday"`
	LogoID      *uuid.UUID         `json:"logo_id,omitempty" doc:"Of its logo, for get-workspace-logo. Missing when it has none."`
	Version     int32              `json:"version" doc:"Send it along when you change the settings."`
	CreatedAt   time.Time          `json:"created_at"`
}

func toBody(w Workspace) workspaceBody {
	return workspaceBody{
		ID: w.ID, Name: w.Name, Slug: w.Slug, Role: string(w.Role), Permissions: authz.Grants(w.Role),
		Description: w.Description, Timezone: w.Timezone, WeekStart: w.WeekStart, LogoID: w.LogoID, Version: w.Version, CreatedAt: w.CreatedAt.UTC(),
	}
}

type workspaceOutput struct {
	Body workspaceBody
}

type newWorkspaceBody struct {
	Name     string   `json:"name" minLength:"1" maxLength:"80" pattern:"^[^\\p{Cc}]*$" patternDescription:"text on one line"`
	Slug     string   `json:"slug" maxLength:"48"`
	TeamSize string   `json:"team_size,omitempty" enum:"1-5,6-20,21-50,51-200,201+"`
	UseCases []string `json:"use_cases,omitempty" nullable:"false" enum:"product,engineering,design,marketing" maxItems:"4" uniqueItems:"true"`
	Timezone string   `json:"timezone,omitempty" maxLength:"64" example:"Asia/Jakarta" doc:"An IANA name. UTC without it, and when the server does not know it."`
}

type createInput struct {
	Body newWorkspaceBody
}

type listInput struct {
	Cursor string `query:"cursor" maxLength:"100" doc:"next_cursor of the previous page."`
	Limit  int    `query:"limit" minimum:"1" maximum:"100" default:"50"`
}

type workspaceListBody struct {
	Items      []workspaceBody `json:"items" nullable:"false"`
	NextCursor string          `json:"next_cursor,omitempty" doc:"Missing on the last page."`
}

type listOutput struct {
	Body workspaceListBody
}

type availabilityInput struct {
	Slug string `query:"slug" required:"true" maxLength:"200"`
}

type slugAvailabilityBody struct {
	Slug      string `json:"slug"`
	Available bool   `json:"available"`
	Reason    string `json:"reason,omitempty" enum:"invalid,reserved,taken" doc:"Why the slug cannot be used."`
}

type availabilityOutput struct {
	Body slugAvailabilityBody
}

// Register adds the operations. authed is a group from httpapi.RequireUser.
func (s *Service) Register(api, authed huma.API) {
	huma.Register(authed, huma.Operation{
		OperationID: "list-workspaces", Method: http.MethodGet, Path: "/workspaces", Tags: []string{"Workspaces"},
		Summary: "List the user's workspaces", Errors: []int{http.StatusBadRequest, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *listInput) (*listOutput, error) {
		items, next, err := s.list(ctx, httpapi.CurrentUser(ctx).ID, in.Cursor, in.Limit)
		if err != nil {
			return nil, err
		}
		out := &listOutput{Body: workspaceListBody{Items: make([]workspaceBody, len(items)), NextCursor: next}}
		for i, w := range items {
			out.Body.Items[i] = toBody(w)
		}
		return out, nil
	})

	huma.Register(authed, huma.Operation{
		OperationID: "create-workspace", Method: http.MethodPost, Path: "/workspaces", Tags: []string{"Workspaces"},
		Summary: "Create a workspace", Description: "The signed-in user becomes its owner.",
		DefaultStatus: http.StatusCreated, Errors: []int{http.StatusConflict, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *createInput) (*workspaceOutput, error) {
		w, err := s.Create(ctx, httpapi.CurrentUser(ctx).ID, CreateInput{
			Name: in.Body.Name, Slug: in.Body.Slug, TeamSize: in.Body.TeamSize, UseCases: in.Body.UseCases, Timezone: in.Body.Timezone,
		})
		if err != nil {
			return nil, err
		}
		return &workspaceOutput{Body: toBody(w)}, nil
	})

	huma.Register(authed, huma.Operation{
		OperationID: "check-workspace-slug", Method: http.MethodGet, Path: "/workspace-slug-availability", Tags: []string{"Workspaces"},
		Summary: "Check whether a workspace URL is free", Errors: []int{http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *availabilityInput) (*availabilityOutput, error) {
		reason, available, err := s.slugAvailability(ctx, in.Slug)
		if err != nil {
			return nil, err
		}
		return &availabilityOutput{Body: slugAvailabilityBody{Slug: in.Slug, Available: available, Reason: string(reason)}}, nil
	})

	members := s.MemberGroup(authed)
	huma.Register(members, huma.Operation{
		OperationID: "get-workspace", Method: http.MethodGet, Path: "", Tags: []string{"Workspaces"},
		Summary: "Get a workspace",
	}, func(ctx context.Context, _ *memberInput) (*workspaceOutput, error) {
		w := Current(ctx)
		if !authz.Can(httpapi.CurrentActor(ctx), authz.WorkspaceView, authz.Resource{WorkspaceID: w.ID}) {
			return nil, httpapi.NotFound()
		}
		return &workspaceOutput{Body: toBody(w)}, nil
	})

	s.registerSettings(members)
	s.registerMembers(members)
	s.registerInvites(members)
	s.registerJoin(api, authed)
}

// memberInput documents the path parameter. MemberGroup has already used it.
type memberInput struct {
	Slug string `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
}

type workspaceKey struct{}

// Current returns the workspace of an operation registered on MemberGroup.
func Current(ctx context.Context) Workspace {
	w, ok := ctx.Value(workspaceKey{}).(Workspace)
	if !ok {
		panic("workspace: Current called by an operation outside MemberGroup")
	}
	return w
}

// MemberGroup returns the group for everything inside a workspace. It answers 404
// unless the user is a member, and makes httpapi.CurrentActor available.
func (s *Service) MemberGroup(authed huma.API) huma.API {
	group := huma.NewGroup(authed, "/workspaces/{slug}")
	group.UseSimpleModifier(func(op *huma.Operation) { op.Errors = append(op.Errors, http.StatusNotFound) })
	group.UseMiddleware(func(ctx huma.Context, next func(huma.Context)) {
		user := httpapi.CurrentUser(ctx.Context())
		w, ok, err := s.forMember(ctx.Context(), user.ID, ctx.Param("slug"))
		if err != nil {
			_ = huma.WriteErr(authed, ctx, http.StatusInternalServerError, "", err)
			return
		}
		if !ok {
			_ = huma.WriteErr(authed, ctx, http.StatusNotFound, httpapi.NotFound().Detail)
			return
		}
		ctx = huma.WithValue(ctx, workspaceKey{}, w)
		actor, err := s.withAccess(ctx.Context(), authz.Actor{UserID: user.ID, WorkspaceID: w.ID, Role: w.Role})
		if err != nil {
			_ = huma.WriteErr(authed, ctx, http.StatusInternalServerError, "", err)
			return
		}
		ctx = httpapi.WithActor(ctx, actor)
		next(ctx)
	})
	return group
}

// Actor returns the user with the role and the projects that they have at this moment, for
// connections that outlive a request. ok is false once they are out of the workspace.
func (s *Service) Actor(ctx context.Context, userID, workspaceID uuid.UUID) (actor authz.Actor, ok bool, err error) {
	var role string
	err = s.db.InWorkspace(ctx, workspaceID, func(tx pgx.Tx) (err error) {
		role, err = store.New(tx).GetRole(ctx, store.GetRoleParams{WorkspaceID: workspaceID, UserID: userID})
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return authz.Actor{}, false, nil
	}
	if err != nil {
		return authz.Actor{}, false, err
	}
	actor, err = s.withAccess(ctx, authz.Actor{UserID: userID, WorkspaceID: workspaceID, Role: authz.Role(role)})
	return actor, err == nil, err
}

// withAccess adds the projects that the actor may see and lead. Reading them once per
// request keeps every answer in it consistent.
func (s *Service) withAccess(ctx context.Context, actor authz.Actor) (_ authz.Actor, err error) {
	if authz.Scope(actor, authz.ProjectView).All && authz.Scope(actor, authz.ProjectManage).All {
		return actor, nil
	}
	err = s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) (err error) {
		actor, err = s.projects.WithAccess(ctx, tx, actor)
		return err
	})
	return actor, err
}
