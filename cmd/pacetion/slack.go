package main

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/identity"
	"github.com/Moccilabs/pacetion/internal/integration/connection"
	"github.com/Moccilabs/pacetion/internal/integration/slack"
	"github.com/Moccilabs/pacetion/internal/notify"
	"github.com/Moccilabs/pacetion/internal/readmodel"
	"github.com/Moccilabs/pacetion/internal/workspace"
)

// newSlack returns the integration with Slack.
func (a *app) newSlack(connections *connection.Connections) *slack.Service {
	return slack.New(a.db, a.jobs, slack.Parts{
		Connections: connections, Workspaces: workspace.Directory{}, Users: identity.Directory{}, People: slackPeople{}, Drop: notify.DropSlack,
		BaseURL: a.cfg.BaseURL, TestServer: a.cfg.SlackAPI,
	})
}

// slackPeople lets the integration with Slack read across modules.
type slackPeople struct{ readmodel.Directory }

func (p slackPeople) SlackPeople(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, after *uuid.UUID, limit int) ([]slack.Person, error) {
	found, err := p.Directory.SlackPeople(ctx, tx, workspaceID, after, limit)
	people := make([]slack.Person, len(found))
	for n, one := range found {
		people[n] = slack.Person(one)
	}
	return people, err
}

// slackConnections lets notifications know where Slack is connected.
type slackConnections struct{ connections *connection.Connections }

func (s slackConnections) Slack(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID) (notify.SlackConnection, error) {
	account, works, err := slack.Directory{Connections: s.connections}.Slack(ctx, tx, workspaceID)
	return notify.SlackConnection{Account: account, Works: works}, err
}

// slackMessages also sends direct messages. The service only has to exist when the jobs start.
type slackMessages struct {
	slackConnections
	service func() *slack.Service
}

func (s slackMessages) Send(ctx context.Context, workspaceID, userID uuid.UUID, write notify.WriteSlack) notify.SlackResult {
	return notify.SlackResult(s.service().Send(ctx, workspaceID, userID, func(ctx context.Context) (*slack.Message, error) {
		m, err := write(ctx)
		return (*slack.Message)(m), err
	}))
}
