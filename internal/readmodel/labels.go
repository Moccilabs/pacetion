package readmodel

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/readmodel/store"
)

type listLabelsInput struct {
	Slug   string `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Search string `query:"search" maxLength:"80" pattern:"^[^\\p{Cc}]*$" patternDescription:"text on one line" doc:"Part of a name or description."`
	Group  string `query:"group" enum:"type,area"`
	Cursor string `query:"cursor" maxLength:"100" doc:"next_cursor of the previous page."`
	Limit  int    `query:"limit" minimum:"1" maximum:"100" default:"50"`
}

type labelItemBody struct {
	ID          uuid.UUID `json:"id"`
	Group       string    `json:"group" enum:"type,area"`
	Name        string    `json:"name"`
	Description string    `json:"description" doc:"Can be empty."`
	Color       string    `json:"color" enum:"chart-1,chart-2,chart-3,chart-5,destructive,muted-foreground" doc:"The name of a design token."`
	Version     int32     `json:"version" doc:"Send it along when you change the label."`
	ItemCount   int       `json:"item_count" doc:"How many work items with the label the signed-in user sees."`
}

type labelListBody struct {
	Items      []labelItemBody `json:"items" nullable:"false"`
	Total      int             `json:"total" doc:"How many labels there are in the group, or in both, whatever the search."`
	NextCursor string          `json:"next_cursor,omitempty" doc:"Missing on the last page."`
}

type labelListOutput struct {
	Body labelListBody
}

func (s *Service) registerLabels(members huma.API) {
	huma.Register(members, huma.Operation{
		OperationID: "list-labels", Method: http.MethodGet, Path: "/labels", Tags: []string{"Labels"},
		Summary: "List the labels for all projects", Description: "In the order in which they were created.",
		Errors: []int{http.StatusBadRequest, http.StatusForbidden, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *listLabelsInput) (*labelListOutput, error) {
		body, err := s.listLabels(ctx, httpapi.CurrentActor(ctx), in)
		return &labelListOutput{Body: body}, err
	})
}

func (s *Service) listLabels(ctx context.Context, actor authz.Actor, in *listLabelsInput) (labelListBody, error) {
	if !authz.Can(actor, authz.WorkspaceView, authz.Resource{WorkspaceID: actor.WorkspaceID}) {
		return labelListBody{}, httpapi.Forbidden()
	}
	after, err := httpapi.DecodeCursor(in.Cursor)
	if err != nil {
		return labelListBody{}, err
	}
	scope := authz.Scope(actor, authz.ProjectView)
	var rows []store.ListLabelsRow
	var total int64
	err = s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) (err error) {
		q := store.New(tx)
		if rows, err = q.ListLabels(ctx, store.ListLabelsParams{
			WorkspaceID: actor.WorkspaceID, After: after, LabelGroup: in.Group, Search: in.Search, MaxRows: int32(in.Limit + 1),
			AllProjects: scope.All, Projects: scope.Projects,
		}); err != nil {
			return err
		}
		total, err = q.CountLabels(ctx, store.CountLabelsParams{WorkspaceID: actor.WorkspaceID, LabelGroup: in.Group})
		return err
	})
	if err != nil {
		return labelListBody{}, err
	}
	body := labelListBody{Total: int(total)}
	if len(rows) > in.Limit {
		rows = rows[:in.Limit]
		body.NextCursor = httpapi.EncodeCursor(rows[in.Limit-1].ID)
	}
	body.Items = make([]labelItemBody, len(rows))
	for n, row := range rows {
		body.Items[n] = labelItemBody{
			ID: row.ID, Group: row.LabelGroup, Name: row.Name, Description: row.Description, Color: row.Color, Version: row.Version, ItemCount: int(row.ItemCount),
		}
	}
	return body, nil
}
