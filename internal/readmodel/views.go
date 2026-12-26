package readmodel

import (
	"context"
	"net/http"
	"slices"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/platform/worklist"
	"github.com/Moccilabs/pacetion/internal/readmodel/store"
)

type listViewsInput struct {
	Slug    string `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Project string `path:"project" maxLength:"200" doc:"The ID of the project, or any identifier that it has or had."`
	Cursor  string `query:"cursor" maxLength:"100" doc:"next_cursor of the previous page."`
	Limit   int    `query:"limit" minimum:"1" maximum:"100" default:"50"`
}

type getViewInput struct {
	Slug    string    `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Project string    `path:"project" maxLength:"200" doc:"The ID of the project, or any identifier that it has or had."`
	View    uuid.UUID `path:"view"`
}

// listedViewBody has the same fields as the answers of the module planning.
type listedViewBody struct {
	ID              uuid.UUID             `json:"id"`
	Name            string                `json:"name"`
	Visibility      string                `json:"visibility" enum:"personal,shared" doc:"A personal view is only there for whoever made it, a shared one for everyone who sees the project."`
	Settings        worklist.ViewSettings `json:"settings"`
	Author          *personBody           `json:"author,omitempty" doc:"Missing when the account is gone."`
	UpdatedBy       *personBody           `json:"updated_by,omitempty" doc:"Who saved the view last. Missing when the account is gone."`
	CanEdit         bool                  `json:"can_edit" doc:"Whether the signed-in user may change and delete it."`
	CanMakePersonal bool                  `json:"can_make_personal" doc:"Whether the signed-in user may make it personal, or keep it so. It belongs to its author then, who has to see the project."`
	Version         int32                 `json:"version" doc:"Send it along when you change the view."`
	CreatedAt       time.Time             `json:"created_at"`
	UpdatedAt       time.Time             `json:"updated_at"`
}

type viewListOutput struct {
	Body struct {
		Items      []listedViewBody `json:"items" nullable:"false"`
		NextCursor string           `json:"next_cursor,omitempty" doc:"Missing on the last page."`
	}
}

type viewDetailsOutput struct {
	Body struct {
		View    listedViewBody      `json:"view"`
		Missing []missingFilterBody `json:"missing" nullable:"false" doc:"The values of its filters that find nothing, because what they stand for was deleted or is hidden from the signed-in user. The filters stay, so that the view never shows more than it says."`
	}
}

func (s *Service) registerViews(members huma.API) {
	const results = " A view holds settings and no results: list the work items with its filters, and you get what you may see."
	huma.Register(members, huma.Operation{
		OperationID: "list-views", Method: http.MethodGet, Path: "/projects/{project}/views", Tags: []string{"Views"},
		Summary: "List the saved views of a project", Description: "The shared ones and your own, the oldest first." + results,
		Errors: []int{http.StatusBadRequest, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *listViewsInput) (*viewListOutput, error) {
		return s.listViews(ctx, httpapi.CurrentActor(ctx), in)
	})

	huma.Register(members, huma.Operation{
		OperationID: "get-view", Method: http.MethodGet, Path: "/projects/{project}/views/{view}", Tags: []string{"Views"},
		Summary: "Get a saved view", Description: "The personal view of somebody else does not exist for you, whatever your role." + results,
		Errors: []int{http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *getViewInput) (*viewDetailsOutput, error) {
		return s.getView(ctx, httpapi.CurrentActor(ctx), in)
	})
}

func (s *Service) listViews(ctx context.Context, actor authz.Actor, in *listViewsInput) (*viewListOutput, error) {
	after, err := httpapi.DecodeCursor(in.Cursor)
	if err != nil {
		return nil, err
	}
	out := &viewListOutput{}
	err = s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		q := store.New(tx)
		p, err := findProject(ctx, q, actor, in.Project)
		if err != nil {
			return err
		}
		rows, err := q.ListViews(ctx, store.ListViewsParams{WorkspaceID: actor.WorkspaceID, ProjectID: p.ID, UserID: actor.UserID, After: after, MaxRows: int32(in.Limit + 1)})
		if err != nil {
			return err
		}
		if len(rows) > in.Limit {
			rows = rows[:in.Limit]
			out.Body.NextCursor = httpapi.EncodeCursor(rows[in.Limit-1].ID)
		}
		out.Body.Items, err = toViews(ctx, q, actor, p.ID, rows)
		return err
	})
	return out, err
}

func (s *Service) getView(ctx context.Context, actor authz.Actor, in *getViewInput) (*viewDetailsOutput, error) {
	out := &viewDetailsOutput{}
	err := s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		q := store.New(tx)
		p, err := findProject(ctx, q, actor, in.Project)
		if err != nil {
			return err
		}
		rows, err := q.ListViews(ctx, store.ListViewsParams{WorkspaceID: actor.WorkspaceID, ProjectID: p.ID, UserID: actor.UserID, OnlyID: &in.View, MaxRows: 1})
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			return httpapi.NotFound()
		}
		found, err := toViews(ctx, q, actor, p.ID, rows)
		if err != nil {
			return err
		}
		out.Body.View = found[0]
		out.Body.Missing, err = missingFilters(ctx, q, actor, p.ID, &out.Body.View.Settings.Filters)
		return err
	})
	return out, err
}

func toViews(ctx context.Context, q *store.Queries, actor authz.Actor, projectID uuid.UUID, rows []store.ListViewsRow) ([]listedViewBody, error) {
	views := make([]listedViewBody, len(rows))
	authors := []uuid.UUID{}
	for n, row := range rows {
		var err error
		if views[n], err = toView(actor, projectID, row); err != nil {
			return nil, err
		}
		if row.CreatedBy != nil && views[n].CanEdit {
			authors = append(authors, *row.CreatedBy)
		}
	}
	if len(authors) == 0 {
		return views, nil
	}
	seeing, err := q.ListKnownFilterValues(ctx, store.ListKnownFilterValuesParams{
		WorkspaceID: actor.WorkspaceID, ProjectID: projectID, Statuses: []uuid.UUID{}, Labels: []uuid.UUID{}, People: authors, Cycles: []uuid.UUID{},
		AllRoles: authz.RolesWith(authz.ProjectView), OpenRoles: authz.RolesWith(authz.ProjectViewOpen),
	})
	if err != nil {
		return nil, err
	}
	for n := range views {
		v := &views[n]
		v.CanMakePersonal = v.CanEdit && v.Author != nil && slices.ContainsFunc(seeing, func(row store.ListKnownFilterValuesRow) bool { return row.ID == v.Author.UserID })
	}
	return views, nil
}

func toView(actor authz.Actor, projectID uuid.UUID, row store.ListViewsRow) (body listedViewBody, err error) {
	body = listedViewBody{ID: row.ID, Name: row.Name, Visibility: "shared", Version: row.Version, CreatedAt: row.CreatedAt.UTC(), UpdatedAt: row.UpdatedAt.UTC()}
	resource := authz.Resource{WorkspaceID: actor.WorkspaceID, ProjectID: projectID}
	if row.OwnerID != nil {
		body.Visibility, resource.OwnerID = "personal", *row.OwnerID
	}
	if row.CreatedBy != nil {
		body.Author, resource.CreatorID = &personBody{UserID: *row.CreatedBy, Name: row.AuthorName}, *row.CreatedBy
	}
	if row.UpdatedBy != nil {
		body.UpdatedBy = &personBody{UserID: *row.UpdatedBy, Name: row.EditorName}
	}
	body.CanEdit = authz.Can(actor, authz.ViewManage, resource)
	body.Settings, err = worklist.ParseSettings(row.Settings)
	return body, err
}

// missingFilters returns the IDs in filters that stand for nothing, as far as the actor may know:
// a person who does not see the project counts as gone, and their name is never said.
func missingFilters(ctx context.Context, q *store.Queries, actor authz.Actor, projectID uuid.UUID, f *worklist.Filters) ([]missingFilterBody, error) {
	missing := []missingFilterBody{}
	people, _, err := f.People(uuid.Nil)
	if err != nil {
		return missing, err
	}
	people = slices.DeleteFunc(people, func(id uuid.UUID) bool { return id == uuid.Nil }) // me
	cycles, err := f.Cycles()
	if err != nil {
		return missing, err
	}
	var scope []uuid.UUID
	if from, err := f.CarriedFrom(); err != nil {
		return missing, err
	} else if from != uuid.Nil {
		scope = append(scope, from)
	}
	if len(f.Status)+len(f.Label)+len(people)+len(cycles.IDs)+len(scope) == 0 {
		return missing, nil
	}
	rows, err := q.ListKnownFilterValues(ctx, store.ListKnownFilterValuesParams{
		WorkspaceID: actor.WorkspaceID, ProjectID: projectID, Statuses: filled(f.Status), Labels: filled(f.Label), People: filled(people),
		Cycles: slices.Concat(cycles.IDs, scope), AllRoles: authz.RolesWith(authz.ProjectView), OpenRoles: authz.RolesWith(authz.ProjectViewOpen),
	})
	if err != nil {
		return missing, err
	}
	known := make(map[missingFilterBody]bool, len(rows))
	for _, row := range rows {
		known[missingFilterBody{row.Filter, row.ID.String()}] = true
	}
	for _, filter := range []struct {
		name, kind string
		ids        []uuid.UUID
	}{{"status", "status", f.Status}, {"assignee", "assignee", people}, {"label", "label", f.Label}, {"cycle", "cycle", cycles.IDs}, {"scope", "cycle", scope}} {
		for _, id := range filter.ids {
			if !known[missingFilterBody{filter.kind, id.String()}] {
				missing = append(missing, missingFilterBody{filter.name, id.String()})
			}
		}
	}
	return missing, nil
}
