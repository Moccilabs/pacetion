package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/integration/connection"
	"github.com/Moccilabs/pacetion/internal/integration/github/store"
	"github.com/Moccilabs/pacetion/internal/platform/secret"
	"github.com/Moccilabs/pacetion/internal/platform/tenancy"
	"github.com/Moccilabs/pacetion/internal/platform/webhook"
)

const (
	// webhookPath is where GitHub sends webhooks, below /api/v1.
	webhookPath = "/hooks/github/{connection}"
	// maxWebhook is far more than a pull request needs. It is held in memory before the signature can be
	// checked, so it is less than the 25 MB that GitHub may send: only a list of very many repositories is
	// that large, and it is loaded from the API in any case.
	maxWebhook = 1 << 20

	eventPull          = "pull_request"
	eventInstallation  = "installation"
	eventRepositories  = "installation_repositories"
	maxName, maxTitle  = 255, 1000
	maxBody, maxBranch = 100_000, 1000
)

// The states of a pull request.
const (
	stateOpen   = "open"
	stateMerged = "merged"
	stateClosed = "closed"
)

// payload has the few parts of a webhook that matter here.
type payload struct {
	Action       string `json:"action"`
	Installation struct {
		ID int64 `json:"id"`
	} `json:"installation"`
	Repository  *repository `json:"repository"`
	PullRequest *struct {
		Number    int32     `json:"number"`
		Title     string    `json:"title"`
		Body      string    `json:"body"`
		State     string    `json:"state"`
		Merged    bool      `json:"merged"`
		URL       string    `json:"html_url"`
		UpdatedAt time.Time `json:"updated_at"`
		User      struct {
			Login string `json:"login"`
		} `json:"user"`
		Head struct {
			Ref string `json:"ref"`
		} `json:"head"`
		Base struct {
			Ref string `json:"ref"`
		} `json:"base"`
	} `json:"pull_request"`
}

// report is what is stored of a webhook.
type report struct {
	Repository  *repository `json:"repository,omitempty"`
	PullRequest *pull       `json:"pull_request,omitempty"`
}

// pull is a pull request as a webhook describes it.
type pull struct {
	Number int32  `json:"number"`
	Title  string `json:"title"`
	Body   string `json:"body"`
	Branch string `json:"branch"`
	State  string `json:"state"`
	// IntoMain says whether it goes into the main branch of the repository.
	IntoMain  bool      `json:"into_main"`
	Author    string    `json:"author"`
	URL       string    `json:"url"`
	UpdatedAt time.Time `json:"updated_at"`
}

// delivery is a webhook that is genuine.
type delivery struct {
	workspaceID, connectionID uuid.UUID
	event                     string // empty for one that means nothing here
	report                    report
}

// receive checks a webhook with the secret of the connection that its address names. An address that
// leads nowhere, and a connection without a secret, get the same answer as a wrong signature.
func (s *Service) receive(ctx context.Context, r webhook.Request) (id string, d delivery, err error) {
	if d.connectionID, err = uuid.Parse(r.Param("connection")); err != nil {
		return "", d, fmt.Errorf("%w: its address is wrong", webhook.ErrRefused)
	}
	var o opened
	err = s.db.InGlobal(ctx, func(tx pgx.Tx) error {
		workspaceID, ok, err := s.Connections.Workspace(ctx, tx, d.connectionID)
		if err != nil || !ok {
			return err
		}
		return tenancy.Visit(ctx, tx, []uuid.UUID{workspaceID}, func(workspaceID uuid.UUID) error {
			row, err := s.Connections.Get(ctx, tx, workspaceID, provider)
			if err != nil {
				return err
			}
			d.workspaceID = workspaceID
			o, err = s.open(ctx, tx, row)
			return err
		})
	})
	switch {
	case errors.Is(err, secret.ErrUnreadable), connection.IsNotFound(err), err == nil && o.ID != d.connectionID:
		return "", d, fmt.Errorf("%w: there is no connection for it", webhook.ErrRefused)
	case err != nil:
		return "", d, fmt.Errorf("%w: %w", webhook.ErrUnchecked, err)
	}
	if err := webhook.CheckBodySignature(o.secrets[secretWebhook], r.Header.Get("X-Hub-Signature-256"), r.Body); err != nil {
		return "", d, err
	}
	name := r.Header.Get("X-GitHub-Delivery")
	if name == "" {
		return "", d, errors.New("it has no X-GitHub-Delivery")
	}
	// The connection is part of the ID, so that no workspace can use up the IDs of another one.
	id = d.connectionID.String() + "/" + name
	return id, d, d.read(r.Header.Get("X-GitHub-Event"), r.Body, o.settings.InstallationID)
}

// read keeps what matters. A webhook about something else stays without an event: GitHub gets a good
// answer, and nothing happens. The same goes for one of an installation that is not connected, but
// that one can be sent again once it is.
func (d *delivery) read(kind string, body []byte, installationID int64) error {
	if kind != eventPull && kind != eventInstallation && kind != eventRepositories {
		return nil
	}
	var p payload
	if err := json.Unmarshal(body, &p); err != nil {
		return errors.New("it is no JSON of the expected form") // the reason could quote it
	}
	if installationID == 0 || p.Installation.ID != installationID {
		return webhook.ErrIgnored
	}
	d.event = kind
	if p.Action != "" {
		d.event += "." + clean(p.Action, 100)
	}
	if kind != eventPull {
		return nil
	}
	pr, repo := p.PullRequest, p.Repository
	if pr == nil || repo == nil || pr.Number < 1 || pr.UpdatedAt.IsZero() {
		return errors.New("it names no pull request")
	}
	d.report.Repository = &repository{ID: repo.ID, FullName: clean(repo.FullName, maxName), DefaultBranch: clean(repo.DefaultBranch, maxName)}
	d.report.PullRequest = &pull{
		Number: pr.Number, Title: clean(pr.Title, maxTitle), Body: clean(pr.Body, maxBody), Branch: clean(pr.Head.Ref, maxBranch),
		State: stateOpen, IntoMain: pr.Base.Ref == repo.DefaultBranch, Author: clean(pr.User.Login, maxName), UpdatedAt: pr.UpdatedAt.UTC(),
	}
	if strings.HasPrefix(pr.URL, "https://") {
		d.report.PullRequest.URL = clean(pr.URL, 2*maxTitle)
	}
	switch {
	case pr.Merged:
		d.report.PullRequest.State = stateMerged
	case pr.State == stateClosed:
		d.report.PullRequest.State = stateClosed
	}
	return nil
}

// clean cuts a text off, and removes what PostgreSQL cannot store.
func clean(text string, maxRunes int) string {
	text = strings.ReplaceAll(text, "\x00", "")
	if len(text) <= maxRunes {
		return text
	}
	if runes := []rune(text); len(runes) > maxRunes {
		return string(runes[:maxRunes])
	}
	return text
}

// store saves a webhook and queues the job for it. It waits for no lock that a job holds.
func (s *Service) store(ctx context.Context, tx pgx.Tx, d delivery) error {
	if d.event == "" {
		return nil
	}
	id, err := uuid.NewV7()
	if err != nil {
		return err
	}
	encoded, err := json.Marshal(d.report)
	if err != nil {
		return err
	}
	row := store.AddDeliveryParams{ID: id, WorkspaceID: d.workspaceID, ConnectionID: d.connectionID, Event: d.event, Report: encoded}
	if d.report.PullRequest != nil {
		row.Repository, row.Number = &d.report.Repository.FullName, &d.report.PullRequest.Number
	}
	return tenancy.Visit(ctx, tx, []uuid.UUID{d.workspaceID}, func(workspaceID uuid.UUID) error {
		added, err := store.New(tx).AddDelivery(ctx, row)
		if err != nil || added == 0 {
			return err
		}
		_, err = s.jobs.InsertTx(ctx, tx, processArgs{WorkspaceID: workspaceID, DeliveryID: id}, nil)
		return err
	})
}
