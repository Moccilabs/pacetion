package github

import (
	"context"
	"errors"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/integration/connection"
	"github.com/Moccilabs/pacetion/internal/integration/github/store"
	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/event"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/platform/secret"
)

var (
	errProject = &huma.ErrorDetail{Location: "body.project_id", Message: "choose a project of this workspace that is not archived"}
	errOpened  = &huma.ErrorDetail{Location: "body.opened_status_id", Message: "choose a status of this project"}
	errMerged  = &huma.ErrorDetail{Location: "body.merged_status_id", Message: "choose a status of this project that counts as done"}
	errClosed  = &huma.ErrorDetail{Location: "body.closed_status_id", Message: "choose a status of this project"}
)

// Repository is one that the app may read, or could read before.
type Repository = store.ListRepositoriesRow

func (s *Service) repositories(ctx context.Context, actor authz.Actor, after uuid.UUID, limit int) (rows []Repository, more bool, err error) {
	if err := connection.MayManage(actor); err != nil {
		return nil, false, err
	}
	err = s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		if _, err := s.Connections.Get(ctx, tx, actor.WorkspaceID, provider); err != nil {
			return err
		}
		rows, err = store.New(tx).ListRepositories(ctx, store.ListRepositoriesParams{WorkspaceID: actor.WorkspaceID, After: pointer(after), MaxRows: int32(limit) + 1})
		return err
	})
	if len(rows) > limit {
		return rows[:limit], true, err
	}
	return rows, false, err
}

func repositoryByID(ctx context.Context, q *store.Queries, workspaceID, id uuid.UUID) (Repository, error) {
	rows, err := q.ListRepositories(ctx, store.ListRepositoriesParams{WorkspaceID: workspaceID, Only: &id, MaxRows: 1})
	if err == nil && len(rows) == 0 {
		return Repository{}, httpapi.NotFound()
	}
	if err != nil {
		return Repository{}, err
	}
	return rows[0], nil
}

// setProject says whose work items the pull requests of a repository can name. nil means nobody's.
func (s *Service) setProject(ctx context.Context, actor authz.Actor, id uuid.UUID, projectID *uuid.UUID, version int32) (row Repository, err error) {
	err = s.change(ctx, actor, func(tx pgx.Tx) error {
		if projectID != nil {
			if _, err := s.Projects.Hold(ctx, tx, actor.WorkspaceID, *projectID); connection.IsNotFound(err) {
				return connection.Invalid(errProject)
			} else if err != nil {
				return err
			}
		}
		if _, err := s.Connections.Get(ctx, tx, actor.WorkspaceID, provider); err != nil {
			return err
		}
		q := store.New(tx)
		stored, err := q.LockRepository(ctx, store.LockRepositoryParams{WorkspaceID: actor.WorkspaceID, ID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			return httpapi.NotFound()
		}
		if err != nil {
			return err
		}
		if stored.ProjectID == projectID || stored.ProjectID != nil && projectID != nil && *stored.ProjectID == *projectID {
			row, err = repositoryByID(ctx, q, actor.WorkspaceID, id)
			return err
		}
		if stored.Version != version {
			current, err := repositoryByID(ctx, q, actor.WorkspaceID, id)
			if err != nil {
				return err
			}
			conflict := *connection.ErrConflict
			conflict.Current = toRepositoryBody(current)
			return &conflict
		}
		if err := q.SetRepositoryProject(ctx, store.SetRepositoryProjectParams{WorkspaceID: actor.WorkspaceID, ID: id, ProjectID: projectID}); err != nil {
			return err
		}
		e, err := s.newMapping(ctx, tx, actor, stored, projectID)
		if err != nil {
			return err
		}
		if err := s.events.Publish(ctx, tx, e); err != nil {
			return err
		}
		if row, err = repositoryByID(ctx, q, actor.WorkspaceID, id); connection.IsNotFound(err) {
			// One that is no longer shared leaves the list together with its project.
			row, err = Repository{ID: id, FullName: stored.FullName, DefaultBranch: stored.DefaultBranch, Version: stored.Version + 1}, nil
		}
		return err
	})
	return row, err
}

// newMapping returns the event for a repository that gets another project.
func (s *Service) newMapping(ctx context.Context, tx pgx.Tx, actor authz.Actor, repository store.GithubRepository, projectID *uuid.UUID) (e event.Event, err error) {
	var ids []uuid.UUID
	for _, id := range []*uuid.UUID{projectID, repository.ProjectID} {
		if id != nil {
			ids = append(ids, *id)
		}
	}
	names, err := s.Projects.NamesOf(ctx, tx, actor.WorkspaceID, ids)
	if err != nil {
		return e, err
	}
	connected, err := s.Connections.Get(ctx, tx, actor.WorkspaceID, provider)
	if err != nil {
		return e, err
	}
	change := event.Change{}
	if repository.ProjectID != nil {
		change.Old, change.OldName = *repository.ProjectID, names[*repository.ProjectID]
	}
	if projectID != nil {
		change.New, change.NewName = *projectID, names[*projectID]
	}
	e = about(actor, connected.ID, event.IntegrationUpdated, map[string]event.Change{
		"repository": {Old: repository.FullName, New: repository.FullName}, "project_id": change,
	})
	// Only those who see both projects may learn of it.
	if e.ProjectID = ids[0]; len(ids) > 1 {
		e.OtherProjectID = ids[1]
	}
	return e, nil
}

// StatusChanges says what a pull request does to the work items of a project that it completes.
type StatusChanges struct {
	ProjectID              uuid.UUID
	Opened, Merged, Closed *uuid.UUID
	Version                int32
}

// firstDone returns the status that a work item gets by default when its pull request is merged. It is
// nil for a project that has none.
func (s *Service) firstDone(ctx context.Context, tx pgx.Tx, workspaceID, projectID uuid.UUID) (*uuid.UUID, error) {
	ids, _, err := s.Projects.Statuses(ctx, tx, workspaceID, projectID)
	if err != nil {
		return nil, err
	}
	categories, err := s.Projects.StatusCategories(ctx, tx, workspaceID, projectID)
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		if categories[id] == "done" {
			return &id, nil
		}
	}
	return nil, nil
}

// complete replaces what stands for the default, and a status that no longer counts as done.
func (s *Service) complete(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, c *StatusChanges) error {
	if c.Merged != nil {
		categories, err := s.Projects.StatusCategories(ctx, tx, workspaceID, c.ProjectID)
		if err != nil {
			return err
		}
		if categories[*c.Merged] == "done" {
			return nil
		}
	}
	first, err := s.firstDone(ctx, tx, workspaceID, c.ProjectID)
	c.Merged = first
	return err
}

// statusChanges returns those of every project that has a repository.
func (s *Service) statusChanges(ctx context.Context, actor authz.Actor) (all []StatusChanges, err error) {
	if err := connection.MayManage(actor); err != nil {
		return nil, err
	}
	err = s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		if _, err := s.Connections.Get(ctx, tx, actor.WorkspaceID, provider); err != nil {
			return err
		}
		rows, err := store.New(tx).ListStatusChanges(ctx, actor.WorkspaceID)
		if err != nil {
			return err
		}
		all = make([]StatusChanges, len(rows))
		for n, row := range rows {
			all[n] = StatusChanges{ProjectID: row.ProjectID, Opened: row.OpenedID, Merged: row.MergedID, Closed: row.ClosedID, Version: row.Version}
			if err := s.complete(ctx, tx, actor.WorkspaceID, &all[n]); err != nil {
				return err
			}
		}
		return nil
	})
	return all, err
}

func (s *Service) changesOf(ctx context.Context, tx pgx.Tx, workspaceID, projectID uuid.UUID) (StatusChanges, error) {
	c, err := chosenChanges(ctx, tx, workspaceID, projectID)
	if err == nil {
		err = s.complete(ctx, tx, workspaceID, &c)
	}
	return c, err
}

// chosenChanges returns only what somebody has chosen. What is empty stands for the default.
func chosenChanges(ctx context.Context, tx pgx.Tx, workspaceID, projectID uuid.UUID) (StatusChanges, error) {
	c := StatusChanges{ProjectID: projectID}
	row, err := store.New(tx).GetStatusChanges(ctx, store.GetStatusChangesParams{WorkspaceID: workspaceID, ProjectID: projectID})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return c, err
	}
	c.Opened, c.Merged, c.Closed, c.Version = row.OpenedID, row.MergedID, row.ClosedID, row.Version
	return c, nil
}

// statusChoice is a change of StatusChanges. What was not sent stays, so that a default stays one.
type statusChoice struct {
	ProjectID              uuid.UUID
	Opened, Merged, Closed httpapi.Optional[uuid.UUID]
	Version                int32
}

func (s *Service) setStatusChanges(ctx context.Context, actor authz.Actor, in statusChoice) (saved StatusChanges, err error) {
	err = s.change(ctx, actor, func(tx pgx.Tx) error {
		if _, err := s.Projects.Hold(ctx, tx, actor.WorkspaceID, in.ProjectID); err != nil {
			return err
		}
		// Whoever has the connection is alone here, so the version cannot change after the check.
		connected, err := s.Connections.Lock(ctx, tx, actor.WorkspaceID, provider)
		if err != nil {
			return err
		}
		if saved, err = s.changesOf(ctx, tx, actor.WorkspaceID, in.ProjectID); err != nil {
			return err
		}
		if saved.Version != in.Version {
			conflict := *connection.ErrConflict
			conflict.Current = toStatusChangesBody(saved)
			return &conflict
		}
		categories, err := s.Projects.StatusCategories(ctx, tx, actor.WorkspaceID, in.ProjectID)
		if err != nil {
			return err
		}
		names, err := s.Projects.StatusNames(ctx, tx, actor.WorkspaceID, in.ProjectID)
		if err != nil {
			return err
		}
		next, err := chosenChanges(ctx, tx, actor.WorkspaceID, in.ProjectID)
		if err != nil {
			return err
		}
		var problems []error
		changes := map[string]event.Change{}
		for _, field := range []struct {
			name    string
			chosen  **uuid.UUID
			in      httpapi.Optional[uuid.UUID]
			problem error
			ok      func(category string) bool
		}{
			{"opened_status_id", &next.Opened, in.Opened, errOpened, func(c string) bool { return c != "" }},
			{"merged_status_id", &next.Merged, in.Merged, errMerged, func(c string) bool { return c == "done" }},
			{"closed_status_id", &next.Closed, in.Closed, errClosed, func(c string) bool { return c != "" }},
		} {
			if !field.in.Sent {
				continue
			}
			before, after := *field.chosen, field.in.Value
			*field.chosen = after
			change := event.Change{}
			if before != nil {
				change.Old, change.OldName = *before, names[*before]
			}
			if after != nil {
				change.New, change.NewName = *after, names[*after]
				if !field.ok(categories[*after]) {
					problems = append(problems, field.problem)
				}
			}
			if change.Old != change.New {
				changes[field.name] = change
			}
		}
		if len(problems) > 0 {
			return connection.Invalid(problems...)
		}
		if len(changes) == 0 {
			return nil
		}
		if _, err := store.New(tx).SaveStatusChanges(ctx, store.SaveStatusChangesParams{
			WorkspaceID: actor.WorkspaceID, ProjectID: in.ProjectID, OpenedID: next.Opened, MergedID: next.Merged, ClosedID: next.Closed,
		}); err != nil {
			return err
		}
		e := about(actor, connected.ID, event.IntegrationUpdated, changes)
		e.ProjectID = in.ProjectID
		if err := s.events.Publish(ctx, tx, e); err != nil {
			return err
		}
		saved, err = s.changesOf(ctx, tx, actor.WorkspaceID, in.ProjectID)
		return err
	})
	return saved, err
}

// syncLater queues a job that asks GitHub what the installation shares.
func (s *Service) syncLater(ctx context.Context, tx pgx.Tx, row connection.Connection) error {
	_, err := s.jobs.InsertTx(ctx, tx, syncArgs{WorkspaceID: row.WorkspaceID, ConnectionID: row.ID}, nil)
	return err
}

// sync asks GitHub what the installation shares, and stores it. An error means that it can be tried
// again; what only a person can solve is stored as a problem instead.
func (s *Service) sync(ctx context.Context, workspaceID, connectionID uuid.UUID) error {
	var o opened
	err := s.db.InWorkspace(ctx, workspaceID, func(tx pgx.Tx) error {
		row, err := s.Connections.Get(ctx, tx, workspaceID, provider)
		if err != nil {
			return err
		}
		o, err = s.open(ctx, tx, row)
		return err
	})
	if connection.IsNotFound(err) || errors.Is(err, secret.ErrUnreadable) || err == nil && (o.ID != connectionID || o.ConnectedAt == nil) {
		return nil // disconnected meanwhile, or the page says that it has to be connected again
	}
	if err != nil {
		return err
	}
	started := time.Now()
	shared, info, problem, err := s.ask(ctx, o)
	if err != nil {
		return err
	}
	return s.db.InWorkspace(ctx, workspaceID, func(tx pgx.Tx) error {
		row, err := s.Connections.Lock(ctx, tx, workspaceID, provider)
		if connection.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		now, err := settingsOf(row)
		if err != nil {
			return err
		}
		if row.ID != o.ID || row.Version != o.Version || now.SyncedAt != nil && now.SyncedAt.After(started) {
			return nil // somebody has changed it, or a later answer is stored already
		}
		q := store.New(tx)
		var changed int64
		if problem == "" {
			if changed, err = saveRepositories(ctx, q, workspaceID, shared); err != nil {
				return err
			}
			row.Account, now.InstallationURL = pointer(info.Account.Login), info.URL
		}
		isNews := changed > 0 || now.SyncedAt == nil || (row.Problem == nil) != (problem == "")
		now.SyncedAt, row.Problem = &started, pointer(problem)
		if err := now.saveIn(&row); err != nil {
			return err
		}
		if _, err := s.Connections.Save(ctx, tx, row); err != nil {
			return err
		}
		if !isNews {
			return nil
		}
		return s.events.Publish(ctx, tx, about(authz.Actor{WorkspaceID: workspaceID}, row.ID, event.IntegrationSynced, map[string]event.Change{"provider": {New: provider}}))
	})
}

// ask returns what the installation shares, or why it no longer works.
func (s *Service) ask(ctx context.Context, o opened) (shared []repository, info installation, problem string, err error) {
	a, err := openApp(o.settings.AppID, o.secrets[secretKey])
	if err != nil {
		return nil, info, problemCredentials, nil
	}
	if info, err = s.github.installation(ctx, a, o.settings.InstallationID); err == nil {
		if info.SuspendedAt != nil {
			return nil, info, problemInstallation, nil
		}
		shared, err = s.github.repositories(ctx, a, o.settings.InstallationID)
	}
	switch {
	case errors.Is(err, errCredentials):
		return nil, info, problemCredentials, nil
	case errors.Is(err, errGone):
		return nil, info, problemInstallation, nil
	}
	return shared, info, "", err
}

func saveRepositories(ctx context.Context, q *store.Queries, workspaceID uuid.UUID, shared []repository) (changed int64, err error) {
	params := store.SaveRepositoriesParams{WorkspaceID: workspaceID, GithubIds: []int64{}} // NULL would unshare nothing
	seen := map[int64]bool{}
	for _, r := range shared {
		if seen[r.ID] {
			continue // it moved to the next page while we were asking
		}
		seen[r.ID] = true
		id, err := uuid.NewV7()
		if err != nil {
			return 0, err
		}
		params.Ids, params.GithubIds = append(params.Ids, id), append(params.GithubIds, r.ID)
		params.FullNames, params.DefaultBranches = append(params.FullNames, clean(r.FullName, maxName)), append(params.DefaultBranches, clean(r.DefaultBranch, maxName))
	}
	saved, err := q.SaveRepositories(ctx, params)
	if err != nil {
		return 0, err
	}
	unshared, err := q.UnshareOthers(ctx, store.UnshareOthersParams{WorkspaceID: workspaceID, GithubIds: params.GithubIds})
	return saved + unshared, err
}
