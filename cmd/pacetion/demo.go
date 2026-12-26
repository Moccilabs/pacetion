package main

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/demo"
	"github.com/Moccilabs/pacetion/internal/identity"
	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/workitem"
	"github.com/Moccilabs/pacetion/internal/workspace"
)

// featureDemo is listed by GET /instance when this installation is a public demo.
const featureDemo = "demo"

// newDemo connects the demo to the modules that it consists of. It returns an error when people work
// in this installation.
func (a *app) newDemo(ctx context.Context) (*demo.Service, error) {
	service, err := demo.New(a.db, *a.cfg.Demo, a.cfg.SecretKey, demo.Modules{
		Accounts: demoAccounts{a.identity}, Workspaces: demoWorkspaces{a.workspaces}, Projects: a.projects, Cycles: a.planning, Items: demoItems{a.workItems},
	}, a.log)
	if err != nil {
		return nil, err
	}
	return service, service.CheckInstallation(ctx)
}

type demoAccounts struct{ *identity.Service }

func (d demoAccounts) AddAccounts(ctx context.Context, tx pgx.Tx, people []demo.Person) error {
	accounts := make([]identity.Account, len(people))
	for n, p := range people {
		accounts[n] = identity.Account{ID: p.ID, Name: p.Name, Email: p.Email, Title: p.Title}
	}
	return d.Service.AddAccounts(ctx, tx, accounts)
}

type demoWorkspaces struct{ *workspace.Service }

func (d demoWorkspaces) AddDemo(ctx context.Context, tx pgx.Tx, w demo.Workspace) error {
	in := workspace.DemoInput{ID: w.ID, Name: w.Name, Slug: w.Slug, Timezone: w.Timezone, Members: map[uuid.UUID]authz.Role{}}
	for _, p := range w.People {
		if p.Role == authz.Owner {
			in.OwnerID = p.ID
		} else {
			in.Members[p.ID] = p.Role
		}
	}
	return d.Service.AddDemo(ctx, tx, in)
}

type demoItems struct{ *workitem.Service }

func (d demoItems) AddItems(ctx context.Context, actor authz.Actor, projectID uuid.UUID, items []demo.Item) ([]uuid.UUID, error) {
	created := make([]workitem.NewItem, len(items))
	for n, item := range items {
		created[n] = workitem.NewItem{
			Title: item.Title, Description: item.Description, StatusID: item.StatusID, Priority: item.Priority, AssigneeID: item.AssigneeID,
			LabelIDs: item.LabelIDs, DueDate: item.DueDate, Estimate: item.Estimate, ParentID: item.ParentID, CycleID: item.CycleID,
		}
	}
	return d.Service.AddItems(ctx, actor, projectID, created)
}
