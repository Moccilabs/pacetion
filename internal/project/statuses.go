package project

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/event"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/project/store"
)

// maxStatuses keeps a board usable, and the list of statuses on one page.
const maxStatuses = 50

const statusNameKey = "project_statuses_name_key"

var (
	errStatusNameTaken = httpapi.NewProblem(http.StatusConflict, "status_name_taken", "This project already has a status with this name.")
	errStatusChanged   = versionConflict("this status")
	errOrderChanged    = versionConflict("the statuses")
	errLastStatus      = httpapi.NewProblem(http.StatusConflict, "last_status", "A project needs at least one open status and one that is done.")
	errTooManyStatuses = httpapi.NewProblem(http.StatusConflict, "too_many_statuses", fmt.Sprintf("A project can have up to %d statuses.", maxStatuses))
	errReplacement     = &huma.ErrorDetail{Location: "query.replacement", Message: "choose another status of this project"}
)

func errStatusInUse(items int) error {
	what := fmt.Sprintf("%d work items have", items)
	if items == 1 {
		what = "1 work item has"
	}
	return httpapi.NewProblem(http.StatusConflict, "status_in_use", what+" this status. Choose the status they get instead.")
}

// statusFields is what people decide about a status.
type statusFields struct{ Name, Category, Color string }

// statusChange holds the fields that change. The others are nil.
type statusChange struct{ Name, Category, Color *string }

// statusList is the statuses of a project in their order.
type statusList struct {
	Items        []store.ProjectStatus
	OrderVersion int32
}

func (s *Service) listStatuses(ctx context.Context, actor authz.Actor, ref string) (list statusList, err error) {
	err = s.read(ctx, actor, ref, func(_ pgx.Tx, q *store.Queries, p store.Project) (err error) {
		list, err = statusesOf(ctx, q, p)
		return err
	})
	return list, err
}

func statusesOf(ctx context.Context, q *store.Queries, p store.Project) (statusList, error) {
	items, err := q.ListStatuses(ctx, store.ListStatusesParams{WorkspaceID: p.WorkspaceID, ProjectID: p.ID})
	return statusList{Items: items, OrderVersion: p.StatusOrderVersion}, err
}

func addStatus(ctx context.Context, q *store.Queries, p store.Project, in statusFields, position int) (store.ProjectStatus, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return store.ProjectStatus{}, err
	}
	return q.CreateStatus(ctx, store.CreateStatusParams{
		ID: id, WorkspaceID: p.WorkspaceID, ProjectID: p.ID, Name: in.Name, Category: in.Category, Color: in.Color, Position: int32(position),
	})
}

// createStatus adds a status after all others.
func (s *Service) createStatus(ctx context.Context, actor authz.Actor, ref string, in statusFields) (created store.ProjectStatus, err error) {
	in.Name = strings.TrimSpace(in.Name)
	err = s.changeProject(ctx, actor, ref, nil, false, func(c change, p store.Project) error {
		if in.Name == "" {
			return invalid(errEmptyName)
		}
		list, err := statusesOf(ctx, c.q, p)
		if err != nil {
			return err
		}
		if len(list.Items) >= maxStatuses {
			return errTooManyStatuses
		}
		if created, err = addStatus(ctx, c.q, p, in, int(list.Items[len(list.Items)-1].Position)+1); err != nil {
			return err
		}
		return s.publishStatus(ctx, c, p, event.ProjectStatusCreated, created.ID, map[string]event.Change{
			"name": {New: created.Name}, "category": {New: created.Category}, "color": {New: created.Color},
		})
	})
	return created, explainTaken(err, statusNameKey, errStatusNameTaken)
}

// updateStatus changes a status. version is the one the actor has seen.
func (s *Service) updateStatus(ctx context.Context, actor authz.Actor, ref string, id uuid.UUID, in statusChange, version int32) (status store.ProjectStatus, err error) {
	err = s.changeProject(ctx, actor, ref, nil, false, func(c change, p store.Project) error {
		list, err := statusesOf(ctx, c.q, p)
		if err != nil {
			return err
		}
		n := indexOf(list.Items, id)
		if n < 0 {
			return httpapi.NotFound()
		}
		if in.Name != nil {
			trimmed := strings.TrimSpace(*in.Name)
			in.Name = &trimmed
			if trimmed == "" {
				return invalid(errEmptyName)
			}
		}
		status = list.Items[n]
		if status.Version != version {
			return errStatusChanged
		}
		changed := changes{}
		if in.Category != nil && *in.Category != status.Category && isLast(list.Items, status) {
			return errLastStatus
		}
		set(changed, "name", &status.Name, in.Name)
		set(changed, "category", &status.Category, in.Category)
		set(changed, "color", &status.Color, in.Color)
		if len(changed) == 0 {
			return nil
		}
		if status, err = c.q.UpdateStatus(ctx, store.UpdateStatusParams{
			WorkspaceID: p.WorkspaceID, ID: id, Name: status.Name, Category: status.Category, Color: status.Color,
		}); err != nil {
			return err
		}
		return s.publishStatus(ctx, c, p, event.ProjectStatusUpdated, id, changed)
	})
	return status, explainTaken(err, statusNameKey, errStatusNameTaken)
}

// deleteStatus removes a status. Its work items get the replacement, which is only needed
// if there are any.
func (s *Service) deleteStatus(ctx context.Context, actor authz.Actor, ref string, id, replacement uuid.UUID) error {
	return s.changeProject(ctx, actor, ref, nil, false, func(c change, p store.Project) error {
		list, err := statusesOf(ctx, c.q, p)
		if err != nil {
			return err
		}
		n := indexOf(list.Items, id)
		if n < 0 {
			return httpapi.NotFound()
		}
		status := list.Items[n]
		if replacement != uuid.Nil && (replacement == id || indexOf(list.Items, replacement) < 0) {
			return invalid(errReplacement)
		}
		if isLast(list.Items, status) {
			return errLastStatus
		}
		items, err := s.items.CountInStatus(ctx, c.tx, p.WorkspaceID, p.ID, id)
		if err != nil {
			return err
		}
		changed := map[string]event.Change{"name": {Old: status.Name}, "category": {Old: status.Category}, "color": {Old: status.Color}}
		if items > 0 {
			if replacement == uuid.Nil {
				return errStatusInUse(items)
			}
			if err := s.items.ChangeStatus(ctx, c.tx, c.actor, p.ID, id, replacement); err != nil {
				return err
			}
			changed["replacement_id"] = event.Change{New: replacement}
		}
		if err := c.q.DeleteStatus(ctx, store.DeleteStatusParams{WorkspaceID: p.WorkspaceID, ID: id}); err != nil {
			return err
		}
		return s.publishStatus(ctx, c, p, event.ProjectStatusDeleted, id, changed)
	})
}

// reorderStatuses puts the statuses into the order of the IDs. An order that was made
// without knowing all statuses, or on top of an older order, is refused.
func (s *Service) reorderStatuses(ctx context.Context, actor authz.Actor, ref string, ids []uuid.UUID, version int32) (list statusList, err error) {
	err = s.changeProject(ctx, actor, ref, nil, false, func(c change, p store.Project) error {
		if list, err = statusesOf(ctx, c.q, p); err != nil {
			return err
		}
		before := make([]uuid.UUID, len(list.Items))
		for n, status := range list.Items {
			before[n] = status.ID
		}
		if version != p.StatusOrderVersion || !sameSet(before, ids) {
			return errOrderChanged
		}
		if slices.Equal(before, ids) {
			return nil
		}
		if err := c.q.SetStatusOrder(ctx, store.SetStatusOrderParams{WorkspaceID: p.WorkspaceID, ProjectID: p.ID, Ids: ids}); err != nil {
			return err
		}
		if err := c.q.RaiseStatusOrderVersion(ctx, store.RaiseStatusOrderVersionParams{WorkspaceID: p.WorkspaceID, ID: p.ID}); err != nil {
			return err
		}
		p.StatusOrderVersion++
		if list, err = statusesOf(ctx, c.q, p); err != nil {
			return err
		}
		return s.publish(ctx, c.tx, c.actor, p.ID, event.ProjectStatusesReordered, "project", p.ID,
			map[string]event.Change{"status_ids": {Old: before, New: ids}})
	})
	return list, err
}

func (s *Service) publishStatus(ctx context.Context, c change, p store.Project, t event.Type, id uuid.UUID, changes map[string]event.Change) error {
	return s.publish(ctx, c.tx, c.actor, p.ID, t, "project_status", id, changes)
}

func indexOf(statuses []store.ProjectStatus, id uuid.UUID) int {
	return slices.IndexFunc(statuses, func(s store.ProjectStatus) bool { return s.ID == id })
}

// isLast reports whether the project cannot do without the status: new work items need an
// open one, and finished ones need one that is done.
func isLast(statuses []store.ProjectStatus, status store.ProjectStatus) bool {
	if status.Category == "in_progress" {
		return false
	}
	return !slices.ContainsFunc(statuses, func(other store.ProjectStatus) bool {
		return other.ID != status.ID && other.Category == status.Category
	})
}

// sameSet reports whether both contain the same IDs, each of them once.
func sameSet(a, b []uuid.UUID) bool {
	if len(a) != len(b) {
		return false
	}
	seen := make(map[uuid.UUID]bool, len(b))
	for _, id := range b {
		seen[id] = true
	}
	return len(seen) == len(a) && !slices.ContainsFunc(a, func(id uuid.UUID) bool { return !seen[id] })
}
