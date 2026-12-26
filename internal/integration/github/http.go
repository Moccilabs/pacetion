package github

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"

	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/platform/tenancy"
	"github.com/Moccilabs/pacetion/internal/platform/webhook"
)

type integrationBody struct {
	Provider string `json:"provider" enum:"github"`
	State    string `json:"state" enum:"draft,connected,reconnect" doc:"draft: not connected. reconnect: it no longer works, and somebody has to connect it again."`
}

type integrationsOutput struct {
	Body struct {
		Items []integrationBody `json:"items" nullable:"false"`
	}
}

type connectionBody struct {
	State           string     `json:"state" enum:"draft,connected,reconnect" doc:"A draft only has an address for webhooks. reconnect: it no longer works, and problem says why."`
	Problem         string     `json:"problem,omitempty" enum:"secrets_unreadable,credentials_refused,installation_gone" doc:"secrets_unreadable: this server has another PACETION_SECRET_KEY than when they were saved. credentials_refused: GitHub no longer accepts the private key. installation_gone: the app was uninstalled or suspended."`
	Version         int32      `json:"version" doc:"Send it along when you save the app."`
	WebhookURL      string     `json:"webhook_url" doc:"Where GitHub has to send webhooks. It stays the same until the connection is deleted."`
	SetupURL        string     `json:"setup_url" doc:"Where GitHub has to send people after they installed the app."`
	AppID           string     `json:"app_id" doc:"Empty until it is saved."`
	Secrets         string     `json:"secrets" enum:"missing,saved" doc:"Whether the private key and the webhook secret are saved. Nobody can read them again."`
	Account         string     `json:"account" example:"acme-labs" doc:"The account at GitHub that shares its repositories. Empty until it is connected."`
	InstallationURL string     `json:"installation_url" doc:"The page at GitHub to share more repositories or fewer. Empty until it is connected."`
	ConnectedBy     string     `json:"connected_by" doc:"A name. Empty until it is connected, and when the account is gone."`
	ConnectedAt     *time.Time `json:"connected_at,omitempty"`
	IsLoaded        bool       `json:"is_loaded" doc:"Whether the repositories were loaded at least once."`
}

type connectionOutput struct {
	Body connectionBody
}

type savedAppOutput struct {
	Body struct {
		Connection connectionBody `json:"connection"`
		InstallURL string         `json:"install_url,omitempty" doc:"Open it next: GitHub asks which repositories to share. Missing when the app is installed already."`
	}
}

type workspaceInput struct {
	Slug string `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
}

type saveAppInput struct {
	Slug string `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Body struct {
		AppID         string `json:"app_id" pattern:"^\\s*[0-9]{1,18}\\s*$" patternDescription:"the number on the page of the app" example:"123456"`
		PrivateKey    string `json:"private_key" minLength:"1" maxLength:"20000" doc:"The content of the .pem file that GitHub makes."`
		WebhookSecret string `json:"webhook_secret" minLength:"1" maxLength:"1000"`
		Version       int32  `json:"version" doc:"The version of the connection that you have seen."`
	}
}

type installInput struct {
	Slug string `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Body struct {
		InstallationID int64  `json:"installation_id" minimum:"1"`
		State          string `json:"state,omitempty" maxLength:"500" doc:"As GitHub sent it back. Only missing when an installation that is connected already was changed."`
	}
}

type pageInput struct {
	Slug   string `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Cursor string `query:"cursor" maxLength:"100" doc:"next_cursor of the previous page."`
	Limit  int    `query:"limit" minimum:"1" maximum:"100" default:"50"`
}

type repositoryBody struct {
	ID              uuid.UUID  `json:"id"`
	FullName        string     `json:"full_name" example:"acme-labs/web"`
	DefaultBranch   string     `json:"default_branch" example:"main"`
	Shared          bool       `json:"shared" doc:"False when GitHub no longer shares it. Links that are there already stay."`
	ProjectID       *uuid.UUID `json:"project_id,omitempty" doc:"Pull requests can name the work items of this project. Missing: of none."`
	LinkedItemCount int32      `json:"linked_item_count" doc:"How many work items its pull requests have named."`
	Version         int32      `json:"version" doc:"Send it along when you choose another project."`
}

type repositoryOutput struct {
	Body repositoryBody
}

type repositoriesOutput struct {
	Body struct {
		Items      []repositoryBody `json:"items" nullable:"false"`
		NextCursor string           `json:"next_cursor,omitempty" doc:"Missing on the last page."`
	}
}

type setProjectInput struct {
	Slug       string    `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Repository uuid.UUID `path:"repository"`
	Body       struct {
		ProjectID httpapi.Optional[uuid.UUID] `json:"project_id" doc:"null for no project."`
		Version   int32                       `json:"version" doc:"The version that you have seen."`
	}
}

type statusChangesBody struct {
	ProjectID      uuid.UUID  `json:"project_id"`
	OpenedStatusID *uuid.UUID `json:"opened_status_id,omitempty" doc:"The status when a pull request is opened. Missing: no change."`
	MergedStatusID *uuid.UUID `json:"merged_status_id,omitempty" doc:"The status when a pull request is merged into the main branch: the first one that counts as done, unless somebody has chosen another one. Only missing in a project that has none."`
	ClosedStatusID *uuid.UUID `json:"closed_status_id,omitempty" doc:"The status when a pull request is closed without merging. Missing: no change."`
	Version        int32      `json:"version" doc:"Send it along with a change. 0 until the first one."`
}

type statusChangesOutput struct {
	Body statusChangesBody
}

type allStatusChangesOutput struct {
	Body struct {
		Items []statusChangesBody `json:"items" nullable:"false"`
	}
}

type setStatusChangesInput struct {
	Slug    string    `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Project uuid.UUID `path:"project"`
	Body    struct {
		OpenedStatusID httpapi.Optional[uuid.UUID] `json:"opened_status_id" required:"false" doc:"null for no change."`
		MergedStatusID httpapi.Optional[uuid.UUID] `json:"merged_status_id" required:"false" doc:"One that counts as done, or null for the first of these."`
		ClosedStatusID httpapi.Optional[uuid.UUID] `json:"closed_status_id" required:"false" doc:"null for no change."`
		Version        int32                       `json:"version" doc:"The version that you have seen."`
	}
}

type deliveryBody struct {
	ID         uuid.UUID `json:"id"`
	ReceivedAt time.Time `json:"received_at"`
	Event      string    `json:"event" example:"pull_request.closed"`
	Repository string    `json:"repository,omitempty" example:"acme-labs/web" doc:"Only for a pull request."`
	Number     int32     `json:"number,omitempty" doc:"The number of the pull request."`
	State      string    `json:"state" enum:"waiting,done,failed"`
	Outcome    string    `json:"outcome,omitempty" enum:"completed,moved,linked,none,no_project,outdated,repositories" doc:"What became of it, once it is done. none: no work item is named. no_project: the repository belongs to no project. outdated: something newer had arrived before."`
	Codes      []string  `json:"codes" nullable:"false" doc:"The work items that the outcome is about, with their codes at that time."`
}

type deliveriesOutput struct {
	Body struct {
		Items      []deliveryBody `json:"items" nullable:"false"`
		NextCursor string         `json:"next_cursor,omitempty" doc:"Missing on the last page."`
	}
}

type deliveryInput struct {
	Slug     string    `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Delivery uuid.UUID `path:"delivery"`
}

func (s *Service) toConnectionBody(slug string, v View) connectionBody {
	body := connectionBody{
		State: v.state(), Problem: v.Problem, Version: v.Version, AppID: v.settings.AppID, Secrets: "missing", InstallationURL: v.settings.InstallationURL,
		WebhookURL: s.BaseURL.JoinPath("api/v1/hooks/github", v.ID.String()).String(),
		SetupURL:   s.BaseURL.JoinPath(slug, "settings/integrations/github").String(),
		IsLoaded:   v.settings.SyncedAt != nil, ConnectedBy: v.ConnectedBy,
	}
	if v.HasSecrets {
		body.Secrets = "saved"
	}
	if v.Account != nil {
		body.Account = *v.Account
	}
	if v.ConnectedAt != nil {
		at := v.ConnectedAt.UTC()
		body.ConnectedAt = &at
	}
	return body
}

func toRepositoryBody(r Repository) repositoryBody {
	return repositoryBody{
		ID: r.ID, FullName: r.FullName, DefaultBranch: r.DefaultBranch, Shared: r.Shared, ProjectID: r.ProjectID, LinkedItemCount: r.LinkedCount, Version: r.Version,
	}
}

func toStatusChangesBody(c StatusChanges) statusChangesBody {
	return statusChangesBody{ProjectID: c.ProjectID, OpenedStatusID: c.Opened, MergedStatusID: c.Merged, ClosedStatusID: c.Closed, Version: c.Version}
}

func toDeliveryBody(d Delivery) deliveryBody {
	body := deliveryBody{ID: d.ID, ReceivedAt: d.ReceivedAt.UTC(), Event: d.Event, State: d.State, Codes: d.Codes}
	if d.Repository != nil {
		body.Repository = *d.Repository
	}
	if d.Number != nil {
		body.Number = *d.Number
	}
	if d.Outcome != nil {
		body.Outcome = *d.Outcome
	}
	return body
}

// Register adds the operations. All but the address for webhooks are for those who manage the
// workspace.
func (s *Service) Register(api, members huma.API) {
	var db *tenancy.DB // without a service, only the description of the API is made
	if s != nil {
		db = s.db
	}
	webhook.Register(api, db, huma.Operation{OperationID: "receive-github-webhook", Path: webhookPath, MaxBodyBytes: maxWebhook}, webhook.Receiver[delivery]{
		Source: provider, Open: s.receive, Store: s.store,
	})

	tags := []string{"Integrations"}
	const base = "/integrations/github"
	forbidden := []int{http.StatusForbidden, http.StatusUnprocessableEntity}

	huma.Register(members, huma.Operation{
		OperationID: "list-integrations", Method: http.MethodGet, Path: "/integrations", Tags: tags,
		Summary: "List integrations", Description: "For admins and owners. Every service that can be connected, also those that are not.",
		Errors: []int{http.StatusForbidden},
	}, func(ctx context.Context, _ *workspaceInput) (*integrationsOutput, error) {
		state, err := s.list(ctx, httpapi.CurrentActor(ctx))
		if err != nil {
			return nil, err
		}
		out := &integrationsOutput{}
		out.Body.Items = []integrationBody{{Provider: provider, State: state}}
		return out, nil
	})

	huma.Register(members, huma.Operation{
		OperationID: "prepare-github", Method: http.MethodPut, Path: base, Tags: tags,
		Summary: "Prepare the connection with GitHub",
		Description: "For admins and owners. Returns the addresses that the GitHub App needs, before there is one. Doing it again changes nothing, " +
			"also when GitHub is connected.",
		Errors: []int{http.StatusForbidden},
	}, func(ctx context.Context, in *workspaceInput) (*connectionOutput, error) {
		v, err := s.prepare(ctx, httpapi.CurrentActor(ctx))
		if err != nil {
			return nil, err
		}
		return &connectionOutput{Body: s.toConnectionBody(in.Slug, v)}, nil
	})

	huma.Register(members, huma.Operation{
		OperationID: "get-github", Method: http.MethodGet, Path: base, Tags: tags,
		Summary: "Get the connection with GitHub", Description: "For admins and owners. The answer is 404 until somebody has prepared it. It never has a secret in it.",
		Errors: []int{http.StatusForbidden},
	}, func(ctx context.Context, in *workspaceInput) (*connectionOutput, error) {
		v, err := s.get(ctx, httpapi.CurrentActor(ctx))
		if err != nil {
			return nil, err
		}
		return &connectionOutput{Body: s.toConnectionBody(in.Slug, v)}, nil
	})

	huma.Register(members, huma.Operation{
		OperationID: "save-github-app", Method: http.MethodPut, Path: base + "/app", Tags: tags,
		Summary: "Save the GitHub App",
		Description: "For admins and owners. The app ID and the private key are checked at GitHub first. If GitHub doesn't answer, nothing is saved, and the answer " +
			"is 503 with the code `github_unreachable`. Both secrets are stored encrypted. It also replaces the secrets of an app that is connected.",
		Errors: append([]int{http.StatusConflict, http.StatusServiceUnavailable}, forbidden...),
	}, func(ctx context.Context, in *saveAppInput) (*savedAppOutput, error) {
		v, installURL, err := s.saveApp(ctx, httpapi.CurrentUser(ctx), httpapi.CurrentActor(ctx), credentials{
			AppID: in.Body.AppID, PrivateKey: in.Body.PrivateKey, WebhookSecret: in.Body.WebhookSecret, Version: in.Body.Version,
		})
		if err != nil {
			return nil, err
		}
		out := &savedAppOutput{}
		out.Body.Connection, out.Body.InstallURL = s.toConnectionBody(in.Slug, v), installURL
		return out, nil
	})

	huma.Register(members, huma.Operation{
		OperationID: "finish-github-installation", Method: http.MethodPost, Path: base + "/installation", Tags: tags,
		Summary: "Finish the connection with GitHub",
		Description: "For the person who saved the app, within an hour, when GitHub has sent them back. A state from another session or workspace is refused with 403. " +
			"The repositories are loaded in the background.",
		DefaultStatus: http.StatusOK, Errors: append([]int{http.StatusConflict, http.StatusServiceUnavailable}, forbidden...),
	}, func(ctx context.Context, in *installInput) (*connectionOutput, error) {
		v, err := s.install(ctx, httpapi.CurrentUser(ctx), httpapi.CurrentActor(ctx), in.Body.InstallationID, in.Body.State)
		if err != nil {
			return nil, err
		}
		return &connectionOutput{Body: s.toConnectionBody(in.Slug, v)}, nil
	})

	huma.Register(members, huma.Operation{
		OperationID: "disconnect-github", Method: http.MethodDelete, Path: base, Tags: tags,
		Summary: "Disconnect GitHub",
		Description: "For admins and owners. Deletes the secrets, the log of webhooks and what was decided about the projects. The address for webhooks never works again. " +
			"Pull requests that are linked already stay on their work items.",
		DefaultStatus: http.StatusNoContent, Errors: []int{http.StatusForbidden},
	}, func(ctx context.Context, _ *workspaceInput) (*struct{}, error) {
		return nil, s.disconnect(ctx, httpapi.CurrentActor(ctx))
	})

	huma.Register(members, huma.Operation{
		OperationID: "list-github-repositories", Method: http.MethodGet, Path: base + "/repositories", Tags: tags,
		Summary: "List the repositories of the GitHub App", Description: "For admins and owners. In the order of their names.",
		Errors: append([]int{http.StatusBadRequest}, forbidden...),
	}, func(ctx context.Context, in *pageInput) (*repositoriesOutput, error) {
		after, err := httpapi.DecodeCursor(in.Cursor)
		if err != nil {
			return nil, err
		}
		rows, more, err := s.repositories(ctx, httpapi.CurrentActor(ctx), after, in.Limit)
		if err != nil {
			return nil, err
		}
		out := &repositoriesOutput{}
		out.Body.Items = make([]repositoryBody, len(rows))
		for n, row := range rows {
			out.Body.Items[n] = toRepositoryBody(row)
		}
		if more {
			out.Body.NextCursor = httpapi.EncodeCursor(rows[len(rows)-1].ID)
		}
		return out, nil
	})

	huma.Register(members, huma.Operation{
		OperationID: "set-github-repository-project", Method: http.MethodPatch, Path: base + "/repositories/{repository}", Tags: tags,
		Summary:     "Choose the project of a repository",
		Description: "For admins and owners. From now on, pull requests of the repository can name the work items of this project, and of no other one. Links that are there already stay.",
		Errors:      append([]int{http.StatusConflict}, forbidden...),
	}, func(ctx context.Context, in *setProjectInput) (*repositoryOutput, error) {
		row, err := s.setProject(ctx, httpapi.CurrentActor(ctx), in.Repository, in.Body.ProjectID.Value, in.Body.Version)
		if err != nil {
			return nil, err
		}
		return &repositoryOutput{Body: toRepositoryBody(row)}, nil
	})

	huma.Register(members, huma.Operation{
		OperationID: "list-github-status-changes", Method: http.MethodGet, Path: base + "/status-changes", Tags: tags,
		Summary: "List what pull requests do to work items", Description: "For admins and owners. One entry for each project that a repository belongs to.",
		Errors: []int{http.StatusForbidden},
	}, func(ctx context.Context, _ *workspaceInput) (*allStatusChangesOutput, error) {
		all, err := s.statusChanges(ctx, httpapi.CurrentActor(ctx))
		if err != nil {
			return nil, err
		}
		out := &allStatusChangesOutput{}
		out.Body.Items = make([]statusChangesBody, len(all))
		for n, c := range all {
			out.Body.Items[n] = toStatusChangesBody(c)
		}
		return out, nil
	})

	huma.Register(members, huma.Operation{
		OperationID: "set-github-status-changes", Method: http.MethodPatch, Path: base + "/status-changes/{project}", Tags: tags,
		Summary: "Choose what pull requests do to work items",
		Description: "For admins and owners. Only for work items that a pull request completes with Fixes, Closes or Resolves. A work item whose status counts as done " +
			"never gets another one. What is missing in the request stays as it is.",
		Errors: append([]int{http.StatusConflict}, forbidden...),
	}, func(ctx context.Context, in *setStatusChangesInput) (*statusChangesOutput, error) {
		saved, err := s.setStatusChanges(ctx, httpapi.CurrentActor(ctx), statusChoice{
			ProjectID: in.Project, Opened: in.Body.OpenedStatusID, Merged: in.Body.MergedStatusID, Closed: in.Body.ClosedStatusID, Version: in.Body.Version,
		})
		if err != nil {
			return nil, err
		}
		return &statusChangesOutput{Body: toStatusChangesBody(saved)}, nil
	})

	huma.Register(members, huma.Operation{
		OperationID: "list-github-deliveries", Method: http.MethodGet, Path: base + "/deliveries", Tags: tags,
		Summary: "List the webhooks from GitHub", Description: "For admins and owners. Those of the last 30 days, the newest first.",
		Errors: append([]int{http.StatusBadRequest}, forbidden...),
	}, func(ctx context.Context, in *pageInput) (*deliveriesOutput, error) {
		before, err := httpapi.DecodeCursor(in.Cursor)
		if err != nil {
			return nil, err
		}
		rows, more, err := s.deliveries(ctx, httpapi.CurrentActor(ctx), before, in.Limit)
		if err != nil {
			return nil, err
		}
		out := &deliveriesOutput{}
		out.Body.Items = make([]deliveryBody, len(rows))
		for n, row := range rows {
			out.Body.Items[n] = toDeliveryBody(row)
		}
		if more {
			out.Body.NextCursor = httpapi.EncodeCursor(rows[len(rows)-1].ID)
		}
		return out, nil
	})

	huma.Register(members, huma.Operation{
		OperationID: "process-github-delivery", Method: http.MethodPost, Path: base + "/deliveries/{delivery}/process", Tags: tags,
		Summary: "Process a webhook again", Description: "For admins and owners. Only for one that failed. What it has changed already does not change twice.",
		DefaultStatus: http.StatusAccepted, Errors: append([]int{http.StatusConflict}, forbidden...),
	}, func(ctx context.Context, in *deliveryInput) (*struct{}, error) {
		return nil, s.processAgain(ctx, httpapi.CurrentActor(ctx), in.Delivery)
	})
}
