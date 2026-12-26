package workitem

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/event"
	"github.com/Moccilabs/pacetion/internal/workitem/store"
)

// about returns an event that names another work item, and never more than its ID.
func about(actor authz.Actor, projectID, id uuid.UUID, t event.Type, other event.Change) event.Event {
	return changed(actor, projectID, id, t, 0, map[string]event.Change{"work_item_id": other})
}

// checkParent returns a 422 unless a work item of the project may be below the parent. The ID is
// uuid.Nil for one that does not exist yet. The project has to be held alone, because two
// changes at once could close a circle together.
func checkParent(ctx context.Context, q *store.Queries, workspaceID, projectID, id uuid.UUID, parent *uuid.UUID) error {
	if parent == nil {
		return nil
	}
	rows, err := q.ListItems(ctx, store.ListItemsParams{WorkspaceID: workspaceID, Ids: []uuid.UUID{*parent}})
	if err != nil {
		return err
	}
	// One of a project that the actor does not see gives the same answer as none (INV-1).
	if len(rows) == 0 || rows[0].ProjectID != projectID || rows[0].ArchivedAt != nil {
		return invalid(errParent)
	}
	above, err := q.ListAncestors(ctx, store.ListAncestorsParams{WorkspaceID: workspaceID, ID: *parent})
	if err != nil {
		return err
	}
	for _, ancestor := range above {
		if ancestor == id {
			return invalid(errCircle)
		}
	}
	return nil
}

// subTaskMoved returns the events for the parents that a work item had and has.
func subTaskMoved(actor authz.Actor, stored store.WorkItem, parent *uuid.UUID) (events []event.Event) {
	if stored.ParentID != nil {
		events = append(events, about(actor, stored.ProjectID, *stored.ParentID, event.WorkItemSubTaskRemoved, event.Change{Old: stored.ID}))
	}
	if parent != nil {
		events = append(events, about(actor, stored.ProjectID, *parent, event.WorkItemSubTaskAdded, event.Change{New: stored.ID}))
	}
	return events
}

// name adds the names that statuses, labels, people, parents and cycles have now to changes, and the
// categories of statuses, because they can have others later, or be gone.
func (s *Service) name(ctx context.Context, c command, projectID uuid.UUID, changes map[string]event.Change) error {
	if change, ok := changes["status_id"]; ok {
		names, err := s.projects.StatusNames(ctx, c.tx, c.actor.WorkspaceID, projectID)
		if err != nil {
			return err
		}
		categories, err := s.projects.StatusCategories(ctx, c.tx, c.actor.WorkspaceID, projectID)
		if err != nil {
			return err
		}
		before, after := change.Old.(uuid.UUID), change.New.(uuid.UUID)
		change.OldName, change.NewName = names[before], names[after]
		change.OldCategory, change.NewCategory = categories[before], categories[after]
		changes["status_id"] = change
	}
	if change, ok := changes["label_ids"]; ok {
		before, after := change.Old.([]uuid.UUID), change.New.([]uuid.UUID)
		names, err := s.projects.LabelNames(ctx, c.tx, c.actor.WorkspaceID, append(append([]uuid.UUID{}, before...), after...))
		if err != nil {
			return err
		}
		change.OldName, change.NewName = namesOf(names, before), namesOf(names, after)
		changes["label_ids"] = change
	}
	for field, called := range map[string]func(ids []uuid.UUID) (map[uuid.UUID]string, error){
		"assignee_id": func(ids []uuid.UUID) (map[uuid.UUID]string, error) { return s.users.Names(ctx, c.tx, ids) },
		"cycle_id": func(ids []uuid.UUID) (map[uuid.UUID]string, error) {
			return s.cycles.CycleNames(ctx, c.tx, c.actor.WorkspaceID, ids)
		},
	} {
		change, ok := changes[field]
		if !ok {
			continue
		}
		before, after := change.Old.(*uuid.UUID), change.New.(*uuid.UUID)
		names, err := called(present(before, after))
		if err != nil {
			return err
		}
		if before != nil {
			change.OldName = names[*before]
		}
		if after != nil {
			change.NewName = names[*after]
		}
		changes[field] = change
	}
	if change, ok := changes["parent_id"]; ok {
		before, after := change.Old.(*uuid.UUID), change.New.(*uuid.UUID)
		rows, err := c.q.ListItems(ctx, store.ListItemsParams{WorkspaceID: c.actor.WorkspaceID, Ids: present(before, after)})
		if err != nil {
			return err
		}
		// A parent is always in the same project, so whoever sees the work item sees it too.
		for _, row := range rows {
			called := fmt.Sprintf("%s-%d %s", c.identifiers[projectID], row.Number, row.Title)
			if before != nil && row.ID == *before {
				change.OldName = called
			}
			if after != nil && row.ID == *after {
				change.NewName = called
			}
		}
		changes["parent_id"] = change
	}
	return nil
}

// present returns the IDs that there are.
func present(ids ...*uuid.UUID) []uuid.UUID {
	list := []uuid.UUID{}
	for _, id := range ids {
		if id != nil {
			list = append(list, *id)
		}
	}
	return list
}

func namesOf(names map[uuid.UUID]string, ids []uuid.UUID) []string {
	list := make([]string, len(ids))
	for n, id := range ids {
		list[n] = names[id]
	}
	return list
}
