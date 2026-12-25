package workitem

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/event"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/platform/rank"
	"github.com/Moccilabs/pacetion/internal/workitem/store"
)

// fields holds the fields of a new work item, or the ones that change. The others are nil.
type fields struct {
	Title    *string
	StatusID *uuid.UUID
	Priority *string
	Assignee httpapi.Optional[uuid.UUID]
	LabelIDs *[]uuid.UUID // all labels that the work item has afterwards
	DueDate  httpapi.Optional[httpapi.Date]
	Estimate httpapi.Optional[int32]
}

// people returns the new assignee, if there is one.
func (in *fields) people() []uuid.UUID {
	if in.Assignee.Value == nil {
		return nil
	}
	return []uuid.UUID{*in.Assignee.Value}
}

// check brings the fields into the form in which they are stored, and returns a 422 if they
// are wrong for a work item of one of the projects.
func (s *Service) check(ctx context.Context, tx pgx.Tx, actor authz.Actor, roles map[uuid.UUID]authz.Role, projects []uuid.UUID, in *fields) error {
	var problems []error
	if in.Title != nil {
		trimmed := strings.TrimSpace(*in.Title)
		in.Title = &trimmed
		if trimmed == "" {
			problems = append(problems, errTitle)
		}
	}
	if in.StatusID != nil {
		for _, project := range projects {
			statuses, _, err := s.projects.Statuses(ctx, tx, actor.WorkspaceID, project)
			if err != nil {
				return err
			}
			if !slices.Contains(statuses, *in.StatusID) {
				problems = append(problems, errStatus)
				break
			}
		}
	}
	if id := in.Assignee.Value; id != nil {
		// The zero role of someone who is not in the workspace sees nothing.
		person, err := s.projects.WithAccess(ctx, tx, authz.Actor{UserID: *id, WorkspaceID: actor.WorkspaceID, Role: roles[*id]})
		if err != nil {
			return err
		}
		if slices.ContainsFunc(projects, func(p uuid.UUID) bool { return !authz.Scope(person, authz.ProjectView).Includes(p) }) {
			problems = append(problems, errAssignee)
		}
	}
	if in.LabelIDs != nil {
		ids := append([]uuid.UUID{}, *in.LabelIDs...) // never nil, which would be NULL
		slices.SortFunc(ids, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
		ids = slices.Compact(ids)
		in.LabelIDs = &ids
		groups, err := s.projects.LabelGroups(ctx, tx, actor.WorkspaceID, ids)
		if err != nil {
			return err
		}
		types := 0
		for _, group := range groups {
			if group == oneOnly {
				types++
			}
		}
		switch {
		case len(groups) != len(ids):
			problems = append(problems, errLabel)
		case types > 1:
			problems = append(problems, errLabels)
		}
	}
	if len(problems) > 0 {
		return invalid(problems...)
	}
	return nil
}

// create adds a work item to the end of a project. Without a status it gets the first open
// one. The description is plain text and can be empty.
func (s *Service) create(ctx context.Context, actor authz.Actor, project string, in fields, description string) (item Item, err error) {
	id, err := uuid.NewV7()
	if err != nil {
		return Item{}, err
	}
	err = s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		actor, roles, err := s.hold(ctx, tx, actor, in.people())
		if err != nil {
			return err
		}
		projectID, err := s.projects.Find(ctx, tx, actor.WorkspaceID, project)
		if err != nil {
			return err
		}
		number, identifier, err := s.projects.TakeNumber(ctx, tx, actor.WorkspaceID, projectID)
		if err != nil {
			return err
		}
		if actor, err = s.projects.WithAccess(ctx, tx, actor); err != nil {
			return err
		}
		where := authz.Resource{WorkspaceID: actor.WorkspaceID, ProjectID: projectID}
		if !authz.Can(actor, authz.ProjectView, where) {
			return httpapi.NotFound()
		}
		if !authz.Can(actor, authz.WorkItemCreate, where) {
			return httpapi.Forbidden()
		}
		if in.StatusID == nil {
			_, first, err := s.projects.Statuses(ctx, tx, actor.WorkspaceID, projectID)
			if err != nil {
				return err
			}
			in.StatusID = &first
		}
		if err := s.check(ctx, tx, actor, roles, []uuid.UUID{projectID}, &in); err != nil {
			return err
		}
		q := store.New(tx)
		row := store.CreateItemParams{
			ID: id, WorkspaceID: actor.WorkspaceID, ProjectID: projectID, Number: number, Title: *in.Title, StatusID: *in.StatusID,
			Priority: *in.Priority, AssigneeID: in.Assignee.Value, DueDate: in.DueDate.Value.Stored(), Estimate: in.Estimate.Value, CreatedBy: &actor.UserID,
		}
		if description = strings.TrimSpace(description); description != "" {
			document, err := s.texts.CreatePlain(ctx, tx, actor.WorkspaceID, subject, id, description)
			if err != nil {
				return err
			}
			row.DocumentID = &document
		}
		// Creations and moves in one project take turns since TakeNumber, so nobody else uses this rank.
		last, err := q.LastRank(ctx, store.LastRankParams{WorkspaceID: actor.WorkspaceID, ProjectID: projectID, Except: id})
		if err != nil {
			return err
		}
		if row.Rank, err = rank.Between(last, ""); err != nil {
			return err
		}
		created, err := q.CreateItem(ctx, row)
		if err != nil {
			return err
		}
		if err := q.AddLabels(ctx, store.AddLabelsParams{WorkspaceID: actor.WorkspaceID, WorkItemID: id, LabelIds: *in.LabelIDs}); err != nil {
			return err
		}
		if err := s.events.Publish(ctx, tx, changed(actor, projectID, id, event.WorkItemCreated, created.Version, map[string]event.Change{
			"title": {New: row.Title}, "status_id": {New: row.StatusID}, "priority": {New: row.Priority}, "assignee_id": {New: row.AssigneeID},
			"label_ids": {New: *in.LabelIDs}, "due_date": {New: in.DueDate.Value}, "estimate": {New: row.Estimate}, "document_id": {New: row.DocumentID},
		})); err != nil {
			return err
		}
		items, err := s.view(ctx, tx, actor, map[uuid.UUID]string{projectID: identifier}, []store.WorkItem{created})
		if err != nil {
			return err
		}
		item = items[0]
		return nil
	})
	return item, err
}

// apply gives the row and its labels their new values and returns what changed. A field that
// has the value already is no change.
func (in *fields) apply(row *store.WorkItem, labels *[]uuid.UUID) map[string]event.Change {
	changes := map[string]event.Change{}
	set(changes, "title", &row.Title, in.Title)
	set(changes, "status_id", &row.StatusID, in.StatusID)
	set(changes, "priority", &row.Priority, in.Priority)
	setOptional(changes, "assignee_id", &row.AssigneeID, in.Assignee)
	setOptional(changes, "estimate", &row.Estimate, in.Estimate)
	if in.DueDate.Sent && !sameDay(row.DueDate, in.DueDate.Value.Stored()) {
		changes["due_date"] = event.Change{Old: httpapi.NewDate(row.DueDate), New: in.DueDate.Value}
		row.DueDate = in.DueDate.Value.Stored()
	}
	if in.LabelIDs != nil && !slices.Equal(*labels, *in.LabelIDs) {
		changes["label_ids"] = event.Change{Old: append([]uuid.UUID{}, *labels...), New: *in.LabelIDs}
		*labels = *in.LabelIDs
	}
	return changes
}

func set[T comparable](changes map[string]event.Change, name string, field, value *T) {
	if value != nil && *value != *field {
		changes[name] = event.Change{Old: *field, New: *value}
		*field = *value
	}
}

func setOptional[T comparable](changes map[string]event.Change, name string, field **T, value httpapi.Optional[T]) {
	same := *field == value.Value || *field != nil && value.Value != nil && **field == *value.Value
	if value.Sent && !same {
		changes[name] = event.Change{Old: *field, New: value.Value}
		*field = value.Value
	}
}

func sameDay(a, b *time.Time) bool {
	return a == b || a != nil && b != nil && a.Equal(*b)
}

// edit changes the same fields of several work items, all or none, and returns them.
func (s *Service) edit(ctx context.Context, actor authz.Actor, targets []target, in fields) (items []Item, err error) {
	err = s.change(ctx, actor, targets, authz.WorkItemEdit, in.people(), s.projects.Hold, func(c command) error {
		var projects []uuid.UUID
		for n, row := range c.rows {
			if row.ArchivedAt != nil {
				return targets[n].explain(httpapi.NotFound(), "there is no such work item")
			}
			if !slices.Contains(projects, row.ProjectID) {
				projects = append(projects, row.ProjectID)
			}
		}
		if err := s.check(ctx, c.tx, c.actor, c.roles, projects, &in); err != nil {
			return err
		}
		labels, err := labelsOf(ctx, c.q, c.actor.WorkspaceID, c.rows)
		if err != nil {
			return err
		}
		var conflicts []store.WorkItem
		var events []event.Event
		for n, stored := range c.rows {
			row, set := stored, labels[stored.ID]
			changes := in.apply(&row, &set)
			if len(changes) == 0 {
				continue
			}
			free, err := unchangedSince(ctx, c.tx, stored, targets[n].Version, changes)
			if err != nil {
				return err
			}
			if !free {
				conflicts = append(conflicts, stored)
				continue
			}
			if c.rows[n], err = s.save(ctx, c, row, set, changes); err != nil {
				return err
			}
			events = append(events, changed(c.actor, row.ProjectID, row.ID, event.WorkItemUpdated, c.rows[n].Version, changes))
		}
		if len(conflicts) > 0 {
			// Returning an error also undoes what was saved until here.
			return s.conflict(ctx, c, errConflict, conflicts, targets[0].Location != "")
		}
		if err := s.events.Publish(ctx, c.tx, events...); err != nil {
			return err
		}
		items, err = s.view(ctx, c.tx, c.actor, c.identifiers, c.rows)
		return err
	})
	return items, err
}

func (s *Service) save(ctx context.Context, c command, row store.WorkItem, labels []uuid.UUID, changes map[string]event.Change) (store.WorkItem, error) {
	if _, ok := changes["label_ids"]; ok {
		if err := c.q.RemoveLabelsExcept(ctx, store.RemoveLabelsExceptParams{WorkspaceID: row.WorkspaceID, WorkItemID: row.ID, LabelIds: labels}); err != nil {
			return row, err
		}
		if err := c.q.AddLabels(ctx, store.AddLabelsParams{WorkspaceID: row.WorkspaceID, WorkItemID: row.ID, LabelIds: labels}); err != nil {
			return row, err
		}
	}
	return c.q.UpdateItem(ctx, store.UpdateItemParams{
		WorkspaceID: row.WorkspaceID, ID: row.ID, Title: row.Title, StatusID: row.StatusID, Priority: row.Priority,
		AssigneeID: row.AssigneeID, DueDate: row.DueDate, Estimate: row.Estimate, Rank: row.Rank,
	})
}

// unchangedSince reports whether nobody else changed one of the same fields after the version
// that the actor has seen (INV-5). Two people who change different fields both win.
func unchangedSince(ctx context.Context, tx pgx.Tx, stored store.WorkItem, seen int32, changes map[string]event.Change) (bool, error) {
	if seen == stored.Version {
		return true, nil
	}
	if seen > stored.Version {
		return false, nil
	}
	since, complete, err := event.ChangedSince(ctx, tx, stored.WorkspaceID, stored.ID, seen, stored.Version)
	if err != nil || !complete {
		return false, err
	}
	for field := range changes {
		if since[field] {
			return false, nil
		}
	}
	return true, nil
}

// conflict returns the 409 with what is stored now: a list for a command about several.
func (s *Service) conflict(ctx context.Context, c command, reason *httpapi.Problem, rows []store.WorkItem, list bool) error {
	items, err := s.view(ctx, c.tx, c.actor, c.identifiers, rows)
	if err != nil {
		return err
	}
	problem := *reason
	if list {
		problem.Current = toBodies(items)
	} else {
		problem.Current = toBody(items[0])
	}
	return &problem
}

// archive hides work items. Doing it twice is fine.
func (s *Service) archive(ctx context.Context, actor authz.Actor, targets []target) error {
	return s.change(ctx, actor, targets, authz.WorkItemArchive, nil, s.projects.Hold, func(c command) error {
		ids := make([]uuid.UUID, len(c.rows))
		for n, row := range c.rows {
			ids[n] = row.ID
		}
		rows, err := c.q.ArchiveItems(ctx, store.ArchiveItemsParams{WorkspaceID: actor.WorkspaceID, Ids: ids})
		if err != nil {
			return err
		}
		events := make([]event.Event, len(rows))
		for n, row := range rows {
			events[n] = changed(c.actor, row.ProjectID, row.ID, event.WorkItemArchived, 0, map[string]event.Change{"archived_at": {New: row.ArchivedAt.UTC()}})
		}
		return s.events.Publish(ctx, c.tx, events...)
	})
}

// restore brings archived work items back as they were. Doing it twice is fine.
func (s *Service) restore(ctx context.Context, actor authz.Actor, targets []target) error {
	return s.change(ctx, actor, targets, authz.WorkItemArchive, nil, s.projects.Hold, func(c command) error {
		var events []event.Event
		for n, row := range c.rows {
			if row.ArchivedAt == nil {
				continue
			}
			if time.Since(*row.ArchivedAt) > retention {
				return targets[n].explain(httpapi.NotFound(), "there is no such work item")
			}
			if err := c.q.RestoreItem(ctx, store.RestoreItemParams{WorkspaceID: row.WorkspaceID, ID: row.ID}); err != nil {
				return err
			}
			events = append(events, changed(c.actor, row.ProjectID, row.ID, event.WorkItemRestored, 0, map[string]event.Change{"archived_at": {Old: row.ArchivedAt.UTC()}}))
		}
		return s.events.Publish(ctx, c.tx, events...)
	})
}
