package planning

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/planning/store"
	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/event"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/platform/worklist"
)

// Who sees a saved view.
const (
	personal = "personal"
	shared   = "shared"
)

var (
	errAuthor = &huma.ErrorDetail{Location: "body.visibility", Message: "whoever made this view does not see the project any more, so it can only stay shared"}

	errViewChanged = httpapi.NewProblem(http.StatusConflict, "version_conflict",
		"Someone else changed this view in the meantime. Load the latest version and try again.")
)

// View is a saved view as someone who may see it sees it.
type View struct {
	store.View
	Settings   worklist.ViewSettings
	AuthorName string
	EditorName string
	CanEdit    bool
	// CanMakePersonal is for whoever may change it, while its author sees the project.
	CanMakePersonal bool
}

func visibility(row store.View) string {
	if row.OwnerID != nil {
		return personal
	}
	return shared
}

// resource is what decides who may do something with a view.
func resource(row store.View) authz.Resource {
	r := authz.Resource{WorkspaceID: row.WorkspaceID, ProjectID: row.ProjectID}
	if row.OwnerID != nil {
		r.OwnerID = *row.OwnerID
	}
	if row.CreatedBy != nil {
		r.CreatorID = *row.CreatedBy
	}
	return r
}

// viewFields holds the fields of a new view, or the ones that change. The others are nil.
type viewFields struct {
	Name, Visibility *string
	Settings         *worklist.ViewSettings
}

// viewCommand runs fn in the transaction of a command about the saved views of a project. people are
// others that it is about.
func (s *Service) viewCommand(ctx context.Context, actor authz.Actor, project string, people func(tx pgx.Tx) ([]uuid.UUID, error), fn func(c change) error) error {
	return s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		held := []uuid.UUID{actor.UserID}
		if people != nil {
			others, err := people(tx)
			if err != nil {
				return err
			}
			held = append(held, others...)
		}
		roles, err := s.workspaces.HoldRoles(ctx, tx, actor.WorkspaceID, held...)
		if err != nil {
			return err
		}
		role, ok := roles[actor.UserID]
		if !ok {
			return httpapi.NotFound()
		}
		actor.Role = role
		projectID, err := s.projects.Find(ctx, tx, actor.WorkspaceID, project)
		if err != nil {
			return err
		}
		// Views do not depend on each other, so others can save theirs at the same time.
		if _, err := s.projects.Hold(ctx, tx, actor.WorkspaceID, projectID); err != nil {
			return err
		}
		if actor, err = s.projects.WithAccess(ctx, tx, actor); err != nil {
			return err
		}
		if !authz.Can(actor, authz.ProjectView, authz.Resource{WorkspaceID: actor.WorkspaceID, ProjectID: projectID}) {
			return httpapi.NotFound()
		}
		return fn(change{tx: tx, q: store.New(tx), actor: actor, projectID: projectID, roles: roles})
	})
}

// lockView returns a view that the actor may change. A personal one of somebody else does not exist for
// them, whatever their role.
func (c change) lockView(ctx context.Context, id uuid.UUID) (store.View, error) {
	row, err := c.q.LockView(ctx, store.LockViewParams{WorkspaceID: c.actor.WorkspaceID, ProjectID: c.projectID, ID: id})
	if err != nil {
		return row, orNotFound(err)
	}
	if !authz.Can(c.actor, authz.ProjectView, resource(row)) {
		return row, httpapi.NotFound()
	}
	if !authz.Can(c.actor, authz.ViewManage, resource(row)) {
		return row, httpapi.Forbidden()
	}
	return row, nil
}

// authorSees reports whether whoever made a view still sees its project. Nobody else can own it.
func (s *Service) authorSees(ctx context.Context, c change, row store.View) (bool, error) {
	if row.CreatedBy == nil {
		return false, nil
	}
	// The zero role of someone who is not in the workspace sees nothing.
	author, err := s.projects.WithAccess(ctx, c.tx, authz.Actor{UserID: *row.CreatedBy, WorkspaceID: row.WorkspaceID, Role: c.roles[*row.CreatedBy]})
	return err == nil && authz.Scope(author, authz.ProjectView).Includes(row.ProjectID), err
}

// showView adds what is stored elsewhere. The command has to hold the role of the author.
func (s *Service) showView(ctx context.Context, c change, row store.View) (v View, err error) {
	v = View{View: row, CanEdit: authz.Can(c.actor, authz.ViewManage, resource(row))}
	if v.Settings, err = worklist.ParseSettings(row.Settings); err != nil {
		return v, err
	}
	if v.CanEdit {
		if v.CanMakePersonal, err = s.authorSees(ctx, c, row); err != nil {
			return v, err
		}
	}
	var people []uuid.UUID
	for _, id := range []*uuid.UUID{row.CreatedBy, row.UpdatedBy} {
		if id != nil {
			people = append(people, *id)
		}
	}
	names, err := s.users.Names(ctx, c.tx, people)
	if err != nil {
		return v, err
	}
	if row.CreatedBy != nil {
		v.AuthorName = names[*row.CreatedBy]
	}
	if row.UpdatedBy != nil {
		v.EditorName = names[*row.UpdatedBy]
	}
	return v, nil
}

// checkView returns the name without spaces around it and the settings as they are stored, or a 422.
func checkView(in viewFields) (name string, settings []byte, err error) {
	var problems []error
	if in.Name != nil {
		if name = strings.TrimSpace(*in.Name); name == "" {
			problems = append(problems, errName)
		}
	}
	if in.Settings != nil {
		in.Settings.Format = worklist.Format
		var invalid *worklist.Invalid
		if err := in.Settings.Check(); errors.As(err, &invalid) {
			problems = append(problems, &huma.ErrorDetail{Location: "body.settings." + invalid.Filter, Message: invalid.Message})
		} else if err != nil {
			return "", nil, err
		}
		if settings, err = json.Marshal(in.Settings); err != nil {
			return "", nil, err
		}
	}
	if len(problems) > 0 {
		return "", nil, huma.Error422UnprocessableEntity(checkFields, problems...)
	}
	return name, settings, nil
}

// createView saves a new view. All its fields have to be set. Everyone who sees the project can keep
// personal ones, also guests.
func (s *Service) createView(ctx context.Context, actor authz.Actor, project string, in viewFields) (created View, err error) {
	name, settings, err := checkView(in)
	if err != nil {
		return created, err
	}
	err = s.viewCommand(ctx, actor, project, nil, func(c change) error {
		id, err := uuid.NewV7()
		if err != nil {
			return err
		}
		new := store.CreateViewParams{ID: id, WorkspaceID: c.actor.WorkspaceID, ProjectID: c.projectID, Name: name, Settings: settings, ActorID: c.actor.UserID}
		if *in.Visibility == personal {
			new.OwnerID = &c.actor.UserID
		} else if !authz.Can(c.actor, authz.ViewShare, authz.Resource{WorkspaceID: c.actor.WorkspaceID, ProjectID: c.projectID}) {
			return httpapi.Forbidden()
		}
		row, err := c.q.CreateView(ctx, new)
		if err != nil {
			return err
		}
		if err := s.events.Publish(ctx, c.tx, aboutView(c.actor, row, event.ViewCreated, row.OwnerID, map[string]event.Change{
			"name": {New: row.Name}, "visibility": {New: visibility(row)}, "settings": {New: json.RawMessage(settings)},
		})); err != nil {
			return err
		}
		created, err = s.showView(ctx, c, row)
		return err
	})
	return created, err
}

// updateView changes a view and returns it. version is the one the actor has seen (INV-5).
func (s *Service) updateView(ctx context.Context, actor authz.Actor, project string, id uuid.UUID, in viewFields, version int32) (updated View, err error) {
	name, settings, err := checkView(in)
	if err != nil {
		return updated, err
	}
	// A personal view belongs to whoever made it, who has to stay in the workspace meanwhile.
	author := func(tx pgx.Tx) ([]uuid.UUID, error) {
		by, err := store.New(tx).GetViewAuthor(ctx, store.GetViewAuthorParams{WorkspaceID: actor.WorkspaceID, ID: id})
		if by == nil {
			return nil, orNotFound(err)
		}
		return []uuid.UUID{*by}, nil
	}
	err = s.viewCommand(ctx, actor, project, author, func(c change) error {
		row, err := c.lockView(ctx, id)
		if err != nil {
			return err
		}
		if row.Version != version {
			current, err := s.showView(ctx, c, row)
			if err != nil {
				return err
			}
			problem := *errViewChanged
			problem.Current = toViewBody(current)
			return &problem
		}
		before, changes := row, map[string]event.Change{}
		if in.Name != nil && name != row.Name {
			changes["name"] = event.Change{Old: row.Name, New: name}
			row.Name = name
		}
		if in.Settings != nil {
			// The database keeps the fields in another order.
			old, err := worklist.ParseSettings(row.Settings)
			if err != nil {
				return err
			}
			stored, err := json.Marshal(old)
			if err != nil {
				return err
			}
			if !bytes.Equal(stored, settings) {
				changes["settings"] = event.Change{Old: json.RawMessage(stored), New: json.RawMessage(settings)}
				row.Settings = settings
			}
		}
		moved := in.Visibility != nil && *in.Visibility != visibility(row)
		switch {
		case moved && *in.Visibility == shared:
			if !authz.Can(c.actor, authz.ViewShare, authz.Resource{WorkspaceID: row.WorkspaceID, ProjectID: row.ProjectID}) {
				return httpapi.Forbidden()
			}
			row.OwnerID = nil
		case moved:
			if ok, err := s.authorSees(ctx, c, row); err != nil {
				return err
			} else if !ok {
				return huma.Error422UnprocessableEntity(checkFields, errAuthor)
			}
			row.OwnerID = row.CreatedBy
		}
		if len(changes) == 0 && !moved {
			updated, err = s.showView(ctx, c, row)
			return err
		}
		if row, err = c.q.UpdateView(ctx, store.UpdateViewParams{
			WorkspaceID: row.WorkspaceID, ID: row.ID, Name: row.Name, OwnerID: row.OwnerID, Settings: row.Settings, ActorID: c.actor.UserID,
		}); err != nil {
			return err
		}
		var events []event.Event
		// What a personal view is called, and what is in it, stays with its owner.
		owner := row.OwnerID
		if moved {
			events = append(events, aboutView(c.actor, row, event.ViewUpdated, nil, map[string]event.Change{"visibility": {Old: visibility(before), New: visibility(row)}}))
			if owner == nil {
				owner = before.OwnerID
			}
		}
		if len(changes) > 0 {
			events = append(events, aboutView(c.actor, row, event.ViewUpdated, owner, changes))
		}
		if err := s.events.Publish(ctx, c.tx, events...); err != nil {
			return err
		}
		updated, err = s.showView(ctx, c, row)
		return err
	})
	return updated, err
}

// deleteView removes a view. No work item changes.
func (s *Service) deleteView(ctx context.Context, actor authz.Actor, project string, id uuid.UUID) error {
	return s.viewCommand(ctx, actor, project, nil, func(c change) error {
		row, err := c.lockView(ctx, id)
		if err != nil {
			return err
		}
		if err := c.q.DeleteView(ctx, store.DeleteViewParams{WorkspaceID: row.WorkspaceID, ID: row.ID}); err != nil {
			return err
		}
		return s.events.Publish(ctx, c.tx, aboutView(c.actor, row, event.ViewDeleted, row.OwnerID, map[string]event.Change{
			"name": {Old: row.Name}, "visibility": {Old: visibility(row)},
		}))
	})
}

// aboutView returns an event about a view. If owner is set, only they may learn of it.
func aboutView(actor authz.Actor, row store.View, t event.Type, owner *uuid.UUID, changes map[string]event.Change) event.Event {
	e := event.Event{
		WorkspaceID: row.WorkspaceID, ProjectID: row.ProjectID, Type: t, ActorID: actor.UserID,
		SubjectType: "view", SubjectID: row.ID, Changes: changes,
	}
	if owner != nil {
		e.PrivateTo = *owner
	}
	return e
}
