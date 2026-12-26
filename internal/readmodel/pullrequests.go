package readmodel

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/readmodel/store"
)

type pullRequestBody struct {
	ID         uuid.UUID `json:"id"`
	Repository string    `json:"repository" example:"acme-labs/web"`
	Number     int32     `json:"number" example:"412"`
	Title      string    `json:"title"`
	State      string    `json:"state" enum:"open,merged,closed"`
	Author     string    `json:"author" example:"priya" doc:"A login at GitHub. Empty when that account is gone."`
	URL        string    `json:"url" doc:"Its page at GitHub."`
	UpdatedAt  time.Time `json:"updated_at" doc:"When it changed at GitHub."`
	Completes  bool      `json:"completes" doc:"Whether merging it into the main branch completes the work item."`
}

type pullRequestsBody struct {
	Items      []pullRequestBody `json:"items" nullable:"false"`
	NextCursor string            `json:"next_cursor,omitempty" doc:"Missing on the last page."`
}

type pullRequestsOutput struct {
	Body pullRequestsBody
}

func (s *Service) pullRequests(ctx context.Context, actor authz.Actor, in *listLinksInput) (body pullRequestsBody, err error) {
	after, err := httpapi.DecodeCursor(in.Cursor)
	if err != nil {
		return body, err
	}
	err = s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		q := store.New(tx)
		item, err := findWorkItem(ctx, q, actor, in.Item)
		if err != nil {
			return err
		}
		params := store.ListPullRequestsParams{WorkspaceID: actor.WorkspaceID, WorkItemID: item.ID, MaxRows: int32(in.Limit + 1)}
		if after != uuid.Nil {
			params.After = &after
		}
		rows, err := q.ListPullRequests(ctx, params)
		if err != nil {
			return err
		}
		if len(rows) > in.Limit {
			rows = rows[:in.Limit]
			body.NextCursor = httpapi.EncodeCursor(rows[in.Limit-1].ID)
		}
		body.Items = make([]pullRequestBody, len(rows))
		for n, row := range rows {
			body.Items[n] = pullRequestBody{
				ID: row.ID, Repository: row.FullName, Number: row.Number, Title: row.Title, State: row.State, Author: row.Author, URL: row.Url,
				UpdatedAt: row.GithubUpdatedAt.UTC(), Completes: row.Completes,
			}
		}
		return nil
	})
	return body, err
}
