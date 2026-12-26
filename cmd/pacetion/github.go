package main

import (
	"github.com/Moccilabs/pacetion/internal/identity"
	"github.com/Moccilabs/pacetion/internal/integration/connection"
	"github.com/Moccilabs/pacetion/internal/integration/github"
	"github.com/Moccilabs/pacetion/internal/platform/signedid"
	"github.com/Moccilabs/pacetion/internal/project"
	"github.com/Moccilabs/pacetion/internal/workitem"
	"github.com/Moccilabs/pacetion/internal/workspace"
)

// followedItems are the work items that GitHub can move.
type followedItems struct {
	workitem.Directory
	*workitem.Service
}

// newGitHub returns the integration with GitHub. It needs the work items.
func (a *app) newGitHub(signer *signedid.Signer, connections *connection.Connections) *github.Service {
	return github.New(a.db, a.jobs, github.Parts{
		Connections: connections, Signer: signer, Workspaces: workspace.Directory{}, Users: identity.Directory{}, Projects: project.Directory{},
		Items: followedItems{Service: a.workItems}, BaseURL: a.cfg.BaseURL, TestServer: a.cfg.GitHubAPI,
	})
}
