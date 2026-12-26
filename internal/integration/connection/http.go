package connection

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/platform/tenancy"
)

// providers are the services that can be connected, in the order of the page.
var providers = []string{"github", "slack"}

type integrationBody struct {
	Provider string `json:"provider" enum:"github,slack" doc:"Clients ignore services that they do not know."`
	State    string `json:"state" enum:"draft,connected,reconnect" doc:"draft: not connected. reconnect: it no longer works, and somebody has to connect it again."`
}

type integrationsOutput struct {
	Body struct {
		Items []integrationBody `json:"items" nullable:"false"`
	}
}

// Register adds the operation that lists what can be connected. The services add their own.
func Register(members huma.API, db *tenancy.DB, connections *Connections) {
	huma.Register(members, huma.Operation{
		OperationID: "list-integrations", Method: http.MethodGet, Path: "/integrations", Tags: []string{"Integrations"},
		Summary: "List integrations", Description: "For admins and owners. Every service that can be connected, also those that are not.",
		Errors: []int{http.StatusForbidden},
	}, func(ctx context.Context, _ *struct {
		Slug string `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	}) (*integrationsOutput, error) {
		actor := httpapi.CurrentActor(ctx)
		if err := MayManage(actor); err != nil {
			return nil, err
		}
		states, err := connections.states(ctx, db, actor)
		if err != nil {
			return nil, err
		}
		out := &integrationsOutput{}
		for _, provider := range providers {
			out.Body.Items = append(out.Body.Items, integrationBody{Provider: provider, State: states[provider]})
		}
		return out, nil
	})
}

func (c *Connections) states(ctx context.Context, db *tenancy.DB, actor authz.Actor) (map[string]string, error) {
	states := map[string]string{}
	for _, provider := range providers {
		states[provider] = StateDraft
	}
	err := db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		rows, err := c.List(ctx, tx, actor.WorkspaceID)
		if err != nil {
			return err
		}
		for _, row := range rows {
			_, err := c.Secrets(ctx, tx, row)
			problem, err := Problem(ctx, row, err)
			if err != nil {
				return err
			}
			states[row.Provider] = StateOf(row, problem)
		}
		return nil
	})
	return states, err
}
