package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/integration/connection"
	"github.com/Moccilabs/pacetion/internal/integration/github/store"
	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/event"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
)

// What became of a webhook. They are part of the API, so they never change.
const (
	outcomeCompleted    = "completed"    // work items are done now
	outcomeMoved        = "moved"        // work items have another status now
	outcomeLinked       = "linked"       // it names work items, and nothing had to move
	outcomeNone         = "none"         // it names no work item of the project
	outcomeNoProject    = "no_project"   // the repository belongs to no project
	outcomeOutdated     = "outdated"     // something newer about the pull request is known already
	outcomeRepositories = "repositories" // the list of repositories is loaded again
)

const (
	deliveryWaiting = "waiting"
	deliveryDone    = "done"
	deliveryFailed  = "failed"
)

var (
	errNotFailed = httpapi.NewProblem(http.StatusConflict, "delivery_not_failed", "Only a webhook that failed can be processed again.")
	// errMoved means that the repository got another project while the job started. It is tried again.
	errMoved = errors.New("github: the repository has another project now")
)

// Delivery is a line in the log of webhooks.
type Delivery = store.ListDeliveriesRow

func (s *Service) deliveries(ctx context.Context, actor authz.Actor, before uuid.UUID, limit int) (rows []Delivery, more bool, err error) {
	if err := connection.MayManage(actor); err != nil {
		return nil, false, err
	}
	err = s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		row, err := s.Connections.Get(ctx, tx, actor.WorkspaceID, provider)
		if err != nil {
			return err
		}
		rows, err = store.New(tx).ListDeliveries(ctx, store.ListDeliveriesParams{
			WorkspaceID: actor.WorkspaceID, ConnectionID: row.ID, Before: pointer(before), MaxRows: int32(limit) + 1,
		})
		return err
	})
	if len(rows) > limit {
		return rows[:limit], true, err
	}
	return rows, false, err
}

// processAgain queues a webhook that failed. It is no change of a setting, so nothing is audited.
func (s *Service) processAgain(ctx context.Context, actor authz.Actor, id uuid.UUID) error {
	return s.change(ctx, actor, func(tx pgx.Tx) error {
		q := store.New(tx)
		d, err := q.LockDelivery(ctx, store.LockDeliveryParams{WorkspaceID: actor.WorkspaceID, ID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			return httpapi.NotFound()
		}
		if err != nil {
			return err
		}
		if d.State != deliveryFailed {
			return errNotFailed
		}
		if err := q.WaitAgain(ctx, store.WaitAgainParams{WorkspaceID: actor.WorkspaceID, ID: id}); err != nil {
			return err
		}
		_, err = s.jobs.InsertTx(ctx, tx, processArgs{WorkspaceID: actor.WorkspaceID, DeliveryID: id}, nil)
		return err
	})
}

// process does what a webhook says. Everything happens in one transaction, together with the line in
// the log, so doing it again changes nothing twice.
func (s *Service) process(ctx context.Context, tx pgx.Tx, workspaceID, deliveryID uuid.UUID) error {
	if _, err := s.Workspaces.HoldRoles(ctx, tx, workspaceID); err != nil {
		return err
	}
	q := store.New(tx)
	d, err := q.LockDelivery(ctx, store.LockDeliveryParams{WorkspaceID: workspaceID, ID: deliveryID})
	if errors.Is(err, pgx.ErrNoRows) || err == nil && d.State != deliveryWaiting {
		return nil // disconnected, or done by another worker
	}
	if err != nil {
		return err
	}
	var r report
	if err := json.Unmarshal(d.Report, &r); err != nil {
		return err
	}
	done := result{outcome: outcomeRepositories}
	if r.PullRequest != nil && r.Repository != nil {
		if done, err = s.apply(ctx, tx, workspaceID, r); err != nil {
			return err
		}
	} else {
		row, err := s.Connections.Get(ctx, tx, workspaceID, provider)
		if err != nil {
			return err
		}
		if err := s.syncLater(ctx, tx, row); err != nil {
			return err
		}
	}
	if done.codes == nil {
		done.codes = []string{}
	}
	return q.FinishDelivery(ctx, store.FinishDeliveryParams{WorkspaceID: workspaceID, ID: deliveryID, State: deliveryDone, Outcome: &done.outcome, Codes: done.codes})
}

// fail says in the log that a webhook could not be processed.
func (s *Service) fail(ctx context.Context, workspaceID, deliveryID uuid.UUID) error {
	return s.db.InWorkspace(ctx, workspaceID, func(tx pgx.Tx) error {
		q := store.New(tx)
		d, err := q.LockDelivery(ctx, store.LockDeliveryParams{WorkspaceID: workspaceID, ID: deliveryID})
		if errors.Is(err, pgx.ErrNoRows) || err == nil && d.State != deliveryWaiting {
			return nil
		}
		if err != nil {
			return err
		}
		return q.FinishDelivery(ctx, store.FinishDeliveryParams{WorkspaceID: workspaceID, ID: deliveryID, State: deliveryFailed, Codes: []string{}})
	})
}

type result struct {
	outcome string
	codes   []string
}

// rank tells which state counts when GitHub gives two of them the same second.
var rank = map[string]int{stateOpen: 0, stateClosed: 1, stateMerged: 2}

// apply brings a pull request, its links and the work items that it completes up to date.
func (s *Service) apply(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, r report) (result, error) {
	q, pr := store.New(tx), r.PullRequest
	repo, err := q.FindRepository(ctx, store.FindRepositoryParams{WorkspaceID: workspaceID, GithubID: r.Repository.ID})
	if errors.Is(err, pgx.ErrNoRows) {
		return result{outcome: outcomeNoProject}, nil
	}
	if err != nil {
		return result{}, err
	}
	// The project is held first, as everywhere, and only then the repository.
	var identifier string
	project := repo.ProjectID
	if project != nil {
		if identifier, err = s.Projects.Hold(ctx, tx, workspaceID, *project); connection.IsNotFound(err) {
			project = nil // archived: nobody sees its work items
		} else if err != nil {
			return result{}, err
		}
	}
	held := repo.ProjectID
	if repo, err = q.LockRepository(ctx, store.LockRepositoryParams{WorkspaceID: workspaceID, ID: repo.ID}); err != nil {
		return result{}, err
	}
	if (held == nil) != (repo.ProjectID == nil) || held != nil && *held != *repo.ProjectID {
		return result{}, errMoved
	}
	stored, err := q.FindPullRequest(ctx, store.FindPullRequestParams{WorkspaceID: workspaceID, RepositoryID: repo.ID, Number: pr.Number})
	isNew := errors.Is(err, pgx.ErrNoRows)
	if err != nil && !isNew {
		return result{}, err
	}
	if !isNew && (pr.UpdatedAt.Before(stored.GithubUpdatedAt) || pr.UpdatedAt.Equal(stored.GithubUpdatedAt) && rank[pr.State] < rank[stored.State]) {
		return result{outcome: outcomeOutdated}, nil
	}
	if project == nil && isNew {
		return result{outcome: outcomeNoProject}, nil
	}
	if repo.FullName != r.Repository.FullName || repo.DefaultBranch != r.Repository.DefaultBranch {
		if err := q.SetRepositoryNames(ctx, store.SetRepositoryNamesParams{
			WorkspaceID: workspaceID, ID: repo.ID, FullName: r.Repository.FullName, DefaultBranch: r.Repository.DefaultBranch,
		}); err != nil {
			return result{}, err
		}
		repo.FullName, repo.DefaultBranch = r.Repository.FullName, r.Repository.DefaultBranch
	}
	id, err := uuid.NewV7()
	if err != nil {
		return result{}, err
	}
	saved, err := q.SavePullRequest(ctx, store.SavePullRequestParams{
		ID: id, WorkspaceID: workspaceID, RepositoryID: repo.ID, Number: pr.Number, Title: pr.Title, State: pr.State, Author: pr.Author, Url: pr.URL, GithubUpdatedAt: pr.UpdatedAt,
	})
	if err != nil {
		return result{}, err
	}
	u := update{s: s, tx: tx, q: q, repo: repo, pr: saved, intoMain: pr.IntoMain, isSame: !isNew && isSame(stored, saved)}
	links, err := q.ListLinks(ctx, store.ListLinksParams{WorkspaceID: workspaceID, PullRequestID: saved.ID})
	if err != nil {
		return result{}, err
	}
	if project == nil {
		// Links stay, and show what became of the pull request. Its work items are left alone.
		return result{outcome: outcomeNoProject}, u.leave(ctx, links)
	}
	u.projectID, u.identifier = *project, identifier
	return u.links(ctx, links, *pr)
}

func isSame(a, b store.GithubPullRequest) bool {
	return a.Title == b.Title && a.State == b.State && a.Author == b.Author && a.Url == b.Url
}

// update is about one pull request and the project of its repository, which is held.
type update struct {
	s          *Service
	tx         pgx.Tx
	q          *store.Queries
	repo       store.GithubRepository
	pr         store.GithubPullRequest
	intoMain   bool
	isSame     bool // whether nothing that people see has changed
	projectID  uuid.UUID
	identifier string
}

// links makes the links fit what the pull request names now, and moves the work items that it completes.
func (u *update) links(ctx context.Context, before []store.GithubPullRequestLink, pr pull) (result, error) {
	workspaceID := u.pr.WorkspaceID
	identifiers, err := u.s.Projects.Identifiers(ctx, u.tx, workspaceID, u.projectID)
	if err != nil {
		return result{}, err
	}
	named := mentions(identifiers, pr.Title, pr.Body, pr.Branch)
	numbers := make([]int32, len(named))
	for n, m := range named {
		numbers[n] = m.Number
	}
	ids, err := u.s.Items.Numbered(ctx, u.tx, workspaceID, u.projectID, numbers)
	if err != nil {
		return result{}, err
	}
	known := make(map[uuid.UUID]store.GithubPullRequestLink, len(before))
	for _, link := range before {
		known[link.WorkItemID] = link
	}
	states, err := u.q.ListAppliedStates(ctx, store.ListAppliedStatesParams{WorkspaceID: workspaceID, PullRequestID: u.pr.ID})
	if err != nil {
		return result{}, err
	}
	applied := make(map[uuid.UUID]string, len(states))
	for _, row := range states {
		applied[row.WorkItemID] = row.State
	}
	target, err := u.target(ctx)
	if err != nil {
		return result{}, err
	}
	type wanted struct {
		mention
		id uuid.UUID
	}
	var links []wanted
	for _, m := range named {
		if id, ok := ids[m.Number]; ok {
			links = append(links, wanted{m, id})
		}
	}
	// In the order in which every command locks work items.
	slices.SortFunc(links, func(a, b wanted) int { return strings.Compare(a.id.String(), b.id.String()) })
	moved := map[int32]bool{}
	for _, link := range links {
		stored, exists := known[link.id]
		delete(known, link.id)
		// Merging into another branch finishes nothing yet, so it does not count as a state here.
		applies := link.Completes && (u.pr.State != stateMerged || u.intoMain) && applied[link.id] != u.pr.State
		if exists && u.isSame && stored.Completes == link.Completes && !applies {
			continue
		}
		if err := u.q.SaveLink(ctx, store.SaveLinkParams{WorkspaceID: workspaceID, PullRequestID: u.pr.ID, WorkItemID: link.id, Completes: link.Completes}); err != nil {
			return result{}, err
		}
		if applies {
			if err := u.q.SaveAppliedState(ctx, store.SaveAppliedStateParams{WorkspaceID: workspaceID, PullRequestID: u.pr.ID, WorkItemID: link.id, State: u.pr.State}); err != nil {
				return result{}, err
			}
		}
		kind := event.PullRequestLinked
		if exists {
			kind = event.PullRequestUpdated
		}
		cause, err := u.publish(ctx, kind, link.id, u.projectID)
		if err != nil {
			return result{}, err
		}
		if applies && target != nil {
			if moved[link.Number], err = u.s.Items.MoveByIntegration(ctx, u.tx, link.id, *target, cause); err != nil {
				return result{}, fmt.Errorf("move %s-%d: %w", u.identifier, link.Number, err)
			}
		}
	}
	if err := u.leave(ctx, slices.DeleteFunc(before, func(link store.GithubPullRequestLink) bool {
		_, isLeft := known[link.WorkItemID]
		return !isLeft
	})); err != nil {
		return result{}, err
	}
	// The log names the work items in the order of the pull request.
	var all, changed []string
	for _, m := range named {
		if _, ok := ids[m.Number]; !ok {
			continue
		}
		code := fmt.Sprintf("%s-%d", u.identifier, m.Number)
		all = append(all, code)
		if moved[m.Number] {
			changed = append(changed, code)
		}
	}
	switch {
	case len(changed) > 0 && u.pr.State == stateMerged:
		return result{outcomeCompleted, changed}, nil
	case len(changed) > 0:
		return result{outcomeMoved, changed}, nil
	case len(all) > 0:
		return result{outcomeLinked, all}, nil
	}
	return result{outcome: outcomeNone}, nil
}

// leave is about links that the pull request does not name now. Those to work items of the project are
// removed. Those of another project come from a time when the repository belonged to that one, and stay.
func (u *update) leave(ctx context.Context, links []store.GithubPullRequestLink) error {
	if len(links) == 0 {
		return nil
	}
	ids := make([]uuid.UUID, len(links))
	for n, link := range links {
		ids[n] = link.WorkItemID
	}
	projects, err := u.s.Items.ProjectsOf(ctx, u.tx, u.pr.WorkspaceID, ids)
	if err != nil {
		return err
	}
	for _, id := range ids {
		kind := event.PullRequestUpdated
		if projects[id] == u.projectID {
			kind = event.PullRequestUnlinked
			if err := u.q.DeleteLink(ctx, store.DeleteLinkParams{WorkspaceID: u.pr.WorkspaceID, PullRequestID: u.pr.ID, WorkItemID: id}); err != nil {
				return err
			}
		} else if u.isSame {
			continue
		}
		if _, err := u.publish(ctx, kind, id, projects[id]); err != nil {
			return err
		}
	}
	return nil
}

// target returns the status that the pull request gives to work items now, or nil for none.
func (u *update) target(ctx context.Context) (*uuid.UUID, error) {
	changes, err := u.s.changesOf(ctx, u.tx, u.pr.WorkspaceID, u.projectID)
	if err != nil {
		return nil, err
	}
	switch u.pr.State {
	case stateMerged:
		return changes.Merged, nil
	case stateClosed:
		return changes.Closed, nil
	}
	return changes.Opened, nil
}

// publish announces a change of the pull requests of a work item, and returns the event.
func (u *update) publish(ctx context.Context, t event.Type, itemID, projectID uuid.UUID) (event.Event, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return event.Event{}, err
	}
	change := func(value any) event.Change {
		if t == event.PullRequestUnlinked {
			return event.Change{Old: value}
		}
		return event.Change{New: value}
	}
	e := event.Event{
		ID: id, WorkspaceID: u.pr.WorkspaceID, ProjectID: projectID, Type: t, SubjectType: "work_item", SubjectID: itemID, Integration: provider,
		Changes: map[string]event.Change{
			"pull_request_id": change(u.pr.ID), "repository": change(u.repo.FullName), "number": change(u.pr.Number), "state": change(u.pr.State),
		},
	}
	return e, u.s.events.Publish(ctx, u.tx, e)
}
