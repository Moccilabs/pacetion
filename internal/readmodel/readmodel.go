// Package readmodel answers questions that need the tables of several modules. It is
// the only place with joins between modules, and it only reads (AD-3).
package readmodel

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/platform/storage"
	"github.com/Moccilabs/pacetion/internal/platform/tenancy"
	"github.com/Moccilabs/pacetion/internal/readmodel/store"
)

// Service reads across modules.
type Service struct {
	db    *tenancy.DB
	files *storage.Store
}

// New returns the service.
func New(db *tenancy.DB, files *storage.Store) *Service { return &Service{db: db, files: files} }

type listMembersInput struct {
	Slug   string `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Search string `query:"search" maxLength:"254" pattern:"^[^\\p{Cc}]*$" patternDescription:"text on one line" doc:"Part of a name or email address."`
	Role   string `query:"role" enum:"owner,admin,member,guest"`
	Cursor string `query:"cursor" maxLength:"100" doc:"next_cursor of the previous page."`
	Limit  int    `query:"limit" minimum:"1" maximum:"100" default:"50"`
}

type memberBody struct {
	UserID       uuid.UUID  `json:"user_id"`
	Name         string     `json:"name"`
	Email        string     `json:"email" doc:"Empty when the account is closed. That only happens in the cloud."`
	Title        string     `json:"title" doc:"A job title, or empty."`
	Timezone     string     `json:"timezone" doc:"An IANA name, or empty."`
	Role         string     `json:"role" enum:"owner,admin,member,guest"`
	Version      int32      `json:"version" doc:"Send it along when you change the role."`
	JoinedAt     time.Time  `json:"joined_at"`
	LastActiveAt *time.Time `json:"last_active_at,omitempty" doc:"Accurate to 5 minutes. Missing for someone who was never here."`
}

type memberListBody struct {
	Items      []memberBody `json:"items" nullable:"false"`
	Total      int          `json:"total" doc:"How many members the workspace has, whatever the search and filter."`
	NextCursor string       `json:"next_cursor,omitempty" doc:"Missing on the last page."`
}

type memberListOutput struct {
	Body memberListBody
}

// Register adds the operations. members is a group from workspace.Service.MemberGroup.
func (s *Service) Register(members huma.API) {
	huma.Register(members, huma.Operation{
		OperationID: "list-members", Method: http.MethodGet, Path: "/members", Tags: []string{"Members"},
		Summary: "List members", Description: "In the order in which they joined.",
		Errors: []int{http.StatusBadRequest, http.StatusForbidden, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *listMembersInput) (*memberListOutput, error) {
		body, err := s.listMembers(ctx, httpapi.CurrentActor(ctx), in)
		if err != nil {
			return nil, err
		}
		return &memberListOutput{Body: body}, nil
	})
	s.registerProjects(members)
	s.registerLabels(members)
	s.registerWorkItems(members)
	s.registerDetails(members)
	s.registerSearch(members)
	s.registerFiles(members)
	s.registerImports(members)
	s.registerOverview(members)
	s.registerCycles(members)
	s.registerViews(members)
	s.registerDocs(members)
	s.registerArchive(members)
	s.registerInbox(members)
	s.registerYourWork(members)
	s.registerHome(members)
}

func (s *Service) listMembers(ctx context.Context, actor authz.Actor, in *listMembersInput) (memberListBody, error) {
	if !authz.Can(actor, authz.MemberView, authz.Resource{WorkspaceID: actor.WorkspaceID}) {
		return memberListBody{}, httpapi.Forbidden()
	}
	after, err := httpapi.DecodeCursor(in.Cursor)
	if err != nil {
		return memberListBody{}, err
	}
	var rows []store.ListMembersRow
	var total int64
	err = s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) (err error) {
		q := store.New(tx)
		if rows, err = q.ListMembers(ctx, store.ListMembersParams{
			WorkspaceID: actor.WorkspaceID, After: after, Role: in.Role, Search: in.Search, MaxRows: int32(in.Limit + 1),
		}); err != nil {
			return err
		}
		total, err = q.CountMembers(ctx, actor.WorkspaceID)
		return err
	})
	if err != nil {
		return memberListBody{}, err
	}
	body := memberListBody{Total: int(total)}
	if len(rows) > in.Limit {
		rows = rows[:in.Limit]
		body.NextCursor = httpapi.EncodeCursor(rows[in.Limit-1].MembershipID)
	}
	body.Items = make([]memberBody, len(rows))
	for i, row := range rows {
		body.Items[i] = memberBody{
			UserID: row.UserID, Name: row.Name, Email: row.Email, Title: row.Title, Timezone: row.Timezone, Role: row.Role, Version: row.Version, JoinedAt: row.JoinedAt.UTC(),
		}
		if row.LastActiveAt != nil {
			at := row.LastActiveAt.UTC()
			body.Items[i].LastActiveAt = &at
		}
	}
	return body, nil
}
