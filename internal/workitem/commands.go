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
	ParentID httpapi.Optional[uuid.UUID] // needs the project to be held alone
	CycleID  httpapi.Optional[uuid.UUID]
	// category is the one of StatusID, once check has found the status.
	category string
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
			categories, err := s.projects.StatusCategories(ctx, tx, actor.WorkspaceID, project)
			if err != nil {
				return err
			}
			if in.category = categories[*in.StatusID]; in.category == "" {
				problems = append(problems, errStatus)
				break
			}
		}
	}
	if id := in.CycleID.Value; id != nil {
		for _, project := range projects {
			ok, err := s.cycles.TakesItems(ctx, tx, actor.WorkspaceID, project, *id)
			if err != nil {
				return err
			}
			if !ok {
				problems = append(problems, errCycle)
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

// newItem is a work item that does not exist yet.
type newItem struct {
	fields
	// AssigneeText is the name of someone without an account. It only counts without an assignee.
	AssigneeText *string
	// Description is plain text and can be empty.
	Description string
}

// create adds a work item to the end of a project. Without a status it gets the first open one.
func (s *Service) create(ctx context.Context, actor authz.Actor, project string, in newItem) (item Item, err error) {
	err = s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		actor, roles, err := s.hold(ctx, tx, actor, in.people())
		if err != nil {
			return err
		}
		projectID, err := s.projects.Find(ctx, tx, actor.WorkspaceID, project)
		if err != nil {
			return err
		}
		c := command{tx: tx, q: store.New(tx), actor: actor, roles: roles, identifiers: map[uuid.UUID]string{}}
		if err := s.add(ctx, &c, projectID, uuid.Nil, []newItem{in}); err != nil {
			return err
		}
		items, err := s.view(ctx, tx, c.actor, c.identifiers, c.rows)
		if err != nil {
			return err
		}
		item = items[0]
		return nil
	})
	return item, err
}

// NewItem is a work item that an import or a demo creates.
type NewItem struct {
	Title, Description string
	StatusID           uuid.UUID
	Priority           string
	AssigneeID         *uuid.UUID
	AssigneeText       string // the name of someone without an account, or empty
	LabelIDs           []uuid.UUID
	DueDate            *time.Time
	Estimate           *int32
	ParentID, CycleID  *uuid.UUID // imports have no parents
}

// Import adds work items to the end of a project, in their order, in the transaction of an
// import. The rules are the same as for anyone who creates them one by one.
func (s *Service) Import(ctx context.Context, tx pgx.Tx, actor authz.Actor, projectID, importID uuid.UUID, items []NewItem) error {
	_, err := s.addMany(ctx, tx, actor, projectID, importID, items)
	return err
}

// addMany does the same as Import, and returns the new work items.
func (s *Service) addMany(ctx context.Context, tx pgx.Tx, actor authz.Actor, projectID, importID uuid.UUID, items []NewItem) ([]store.WorkItem, error) {
	if len(items) == 0 {
		return nil, nil
	}
	added := make([]newItem, len(items))
	var people []uuid.UUID
	for n, item := range items {
		added[n] = newItem{Description: item.Description, fields: fields{
			Title: &item.Title, StatusID: &item.StatusID, Priority: &item.Priority, LabelIDs: &item.LabelIDs,
			Assignee: httpapi.Optional[uuid.UUID]{Sent: true, Value: item.AssigneeID},
			DueDate:  httpapi.Optional[httpapi.Date]{Sent: true, Value: httpapi.NewDate(item.DueDate)},
			Estimate: httpapi.Optional[int32]{Sent: true, Value: item.Estimate},
			ParentID: httpapi.Optional[uuid.UUID]{Sent: true, Value: item.ParentID},
			CycleID:  httpapi.Optional[uuid.UUID]{Sent: true, Value: item.CycleID},
		}}
		if item.AssigneeID != nil {
			people = append(people, *item.AssigneeID)
		} else if item.AssigneeText != "" {
			added[n].AssigneeText = &item.AssigneeText
		}
	}
	actor, roles, err := s.hold(ctx, tx, actor, people)
	if err != nil {
		return nil, err
	}
	c := command{tx: tx, q: store.New(tx), actor: actor, roles: roles, identifiers: map[uuid.UUID]string{}}
	err = s.add(ctx, &c, projectID, importID, added)
	return c.rows, err
}

// add creates work items at the end of a project. c.rows are the new ones afterwards. The
// import they belong to is uuid.Nil if there is none.
func (s *Service) add(ctx context.Context, c *command, projectID, importID uuid.UUID, items []newItem) error {
	workspaceID := c.actor.WorkspaceID
	number, identifier, err := s.projects.TakeNumbers(ctx, c.tx, workspaceID, projectID, len(items))
	if err != nil {
		return err
	}
	c.identifiers[projectID] = identifier
	if c.actor, err = s.projects.WithAccess(ctx, c.tx, c.actor); err != nil {
		return err
	}
	where := authz.Resource{WorkspaceID: workspaceID, ProjectID: projectID}
	if !authz.Can(c.actor, authz.ProjectView, where) {
		return httpapi.NotFound()
	}
	if !authz.Can(c.actor, authz.WorkItemCreate, where) {
		return httpapi.Forbidden()
	}
	for _, in := range items {
		if err := checkParent(ctx, c.q, workspaceID, projectID, uuid.Nil, in.ParentID.Value); err != nil {
			return err
		}
	}
	// Creations and moves in one project take turns since TakeNumbers, so nobody else uses these ranks.
	last, err := c.q.LastRank(ctx, store.LastRankParams{WorkspaceID: workspaceID, ProjectID: projectID})
	if err != nil {
		return err
	}
	c.rows = make([]store.WorkItem, len(items))
	events := make([]event.Event, len(items), len(items)+1)
	for n, in := range items {
		if last, err = rank.Between(last, ""); err != nil {
			return err
		}
		if c.rows[n], events[n], err = s.insert(ctx, *c, projectID, number+int32(n), last, in); err != nil {
			return err
		}
		events[n].ImportID = importID
		if parent := in.ParentID.Value; parent != nil {
			events = append(events, about(c.actor, projectID, *parent, event.WorkItemSubTaskAdded, event.Change{New: c.rows[n].ID}))
		}
	}
	return s.events.Publish(ctx, c.tx, events...)
}

// insert stores one new work item with its labels and description.
func (s *Service) insert(ctx context.Context, c command, projectID uuid.UUID, number int32, place string, in newItem) (created store.WorkItem, e event.Event, err error) {
	workspaceID := c.actor.WorkspaceID
	id, err := uuid.NewV7()
	if err != nil {
		return created, e, err
	}
	if in.StatusID == nil {
		_, first, err := s.projects.Statuses(ctx, c.tx, workspaceID, projectID)
		if err != nil {
			return created, e, err
		}
		in.StatusID = &first
	}
	if err := s.check(ctx, c.tx, c.actor, c.roles, []uuid.UUID{projectID}, &in.fields); err != nil {
		return created, e, err
	}
	row := store.CreateItemParams{
		ID: id, WorkspaceID: workspaceID, ProjectID: projectID, Number: number, Title: *in.Title, StatusID: *in.StatusID, Priority: *in.Priority,
		AssigneeID: in.Assignee.Value, AssigneeText: in.AssigneeText, DueDate: in.DueDate.Value.Stored(), Estimate: in.Estimate.Value,
		Rank: place, CreatedBy: &c.actor.UserID, ParentID: in.ParentID.Value, CycleID: in.CycleID.Value,
	}
	if description := strings.TrimSpace(in.Description); description != "" {
		document, err := s.texts.CreatePlain(ctx, c.tx, workspaceID, subject, id, description)
		if err != nil {
			return created, e, err
		}
		row.DocumentID = &document
	}
	if created, err = c.q.CreateItem(ctx, row); err != nil {
		return created, e, err
	}
	if err := c.q.AddLabels(ctx, store.AddLabelsParams{WorkspaceID: workspaceID, WorkItemID: id, LabelIds: *in.LabelIDs}); err != nil {
		return created, e, err
	}
	return created, changed(c.actor, projectID, id, event.WorkItemCreated, created.Version, map[string]event.Change{
		"title": {New: row.Title}, "status_id": {New: row.StatusID, NewCategory: in.category}, "priority": {New: row.Priority}, "assignee_id": {New: row.AssigneeID},
		"assignee_text": {New: row.AssigneeText}, "label_ids": {New: *in.LabelIDs}, "due_date": {New: in.DueDate.Value},
		"estimate": {New: row.Estimate}, "document_id": {New: row.DocumentID}, "parent_id": {New: row.ParentID}, "cycle_id": {New: row.CycleID},
	}), nil
}

// apply gives the row and its labels their new values and returns what changed. A field that
// has the value already is no change.
func (in *fields) apply(row *store.WorkItem, labels *[]uuid.UUID) map[string]event.Change {
	changes := map[string]event.Change{}
	set(changes, "title", &row.Title, in.Title)
	set(changes, "status_id", &row.StatusID, in.StatusID)
	set(changes, "priority", &row.Priority, in.Priority)
	setOptional(changes, "assignee_id", &row.AssigneeID, in.Assignee)
	if in.Assignee.Sent {
		// Whoever decides who has it, also that nobody does, replaces the name from an import.
		setOptional(changes, "assignee_text", &row.AssigneeText, httpapi.Optional[string]{Sent: true})
	}
	setOptional(changes, "estimate", &row.Estimate, in.Estimate)
	setOptional(changes, "parent_id", &row.ParentID, in.ParentID)
	setOptional(changes, "cycle_id", &row.CycleID, in.CycleID)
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
	hold := s.projects.Hold
	if in.ParentID.Sent {
		// Two changes at once could put two work items below each other.
		hold = s.projects.HoldAlone
	}
	err = s.change(ctx, actor, targets, authz.WorkItemEdit, in.people(), hold, func(c command) error {
		if err := c.open(targets...); err != nil {
			return err
		}
		var projects []uuid.UUID
		for _, row := range c.rows {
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
			if changes["parent_id"].New != nil {
				if err := checkParent(ctx, c.q, row.WorkspaceID, row.ProjectID, row.ID, row.ParentID); err != nil {
					return err
				}
			}
			if c.rows[n], err = s.save(ctx, c, row, set, changes); err != nil {
				return err
			}
			if err := s.name(ctx, c, row.ProjectID, changes); err != nil {
				return err
			}
			events = append(events, changed(c.actor, row.ProjectID, row.ID, event.WorkItemUpdated, c.rows[n].Version, changes))
			if _, ok := changes["parent_id"]; ok {
				events = append(events, subTaskMoved(c.actor, stored, row.ParentID)...)
			}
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
		AssigneeID: row.AssigneeID, AssigneeText: row.AssigneeText, DueDate: row.DueDate, Estimate: row.Estimate, Rank: row.Rank, ParentID: row.ParentID, CycleID: row.CycleID,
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
		// The two say together who has it.
		if since[field] || field == "assignee_id" && since["assignee_text"] {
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

// restore brings archived work items back as they were. Doing it twice is fine. Those of an
// archived project come back with the project, unless they were archived on their own before.
func (s *Service) restore(ctx context.Context, actor authz.Actor, targets []target) error {
	archived := map[uuid.UUID]bool{}
	hold := func(ctx context.Context, tx pgx.Tx, workspaceID, projectID uuid.UUID) (identifier string, err error) {
		identifier, archived[projectID], err = s.projects.HoldArchived(ctx, tx, workspaceID, projectID)
		return identifier, err
	}
	return s.change(ctx, actor, targets, authz.WorkItemArchive, nil, hold, func(c command) error {
		var events []event.Event
		for n, row := range c.rows {
			if row.ArchivedAt != nil && time.Since(*row.ArchivedAt) > retention {
				return targets[n].explain(httpapi.NotFound(), "there is no such work item")
			}
			if archived[row.ProjectID] {
				return targets[n].explain(errProjectArchived, "its project is archived")
			}
			if row.ArchivedAt == nil {
				continue
			}
			if err := c.q.RestoreItem(ctx, store.RestoreItemParams{WorkspaceID: row.WorkspaceID, ID: row.ID}); err != nil {
				return err
			}
			events = append(events, changed(c.actor, row.ProjectID, row.ID, event.WorkItemRestored, 0, map[string]event.Change{"archived_at": {Old: row.ArchivedAt.UTC()}}))
		}
		return s.events.Publish(ctx, c.tx, events...)
	})
}
