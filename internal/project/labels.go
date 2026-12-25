package project

import (
	"context"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/event"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/project/store"
)

const labelNameKey = "labels_name_key"

var (
	errLabelNameTaken = httpapi.NewProblem(http.StatusConflict, "label_name_taken", "This group already has a label with this name.")
	errLabelChanged   = versionConflict("this label")
)

// labelFields is what people decide about a label.
type labelFields struct{ Group, Name, Description, Color string }

// labelChange holds the fields that change. The others are nil. The group stays: a work item
// could end up with two labels of the group type.
type labelChange struct{ Name, Description, Color *string }

// changeLabels runs fn in the transaction of a command about labels.
func (s *Service) changeLabels(ctx context.Context, actor authz.Actor, fn func(c change) error) error {
	return s.change(ctx, actor, nil, func(c change) error {
		if err := require(c.actor, authz.LabelManage); err != nil {
			return err
		}
		return fn(c)
	})
}

func (s *Service) createLabel(ctx context.Context, actor authz.Actor, in labelFields) (label store.Label, err error) {
	id, err := uuid.NewV7()
	if err != nil {
		return store.Label{}, err
	}
	in.Name, in.Description = strings.TrimSpace(in.Name), strings.TrimSpace(in.Description)
	err = s.changeLabels(ctx, actor, func(c change) error {
		if in.Name == "" {
			return invalid(errEmptyName)
		}
		if label, err = c.q.CreateLabel(ctx, store.CreateLabelParams{
			ID: id, WorkspaceID: actor.WorkspaceID, LabelGroup: in.Group, Name: in.Name, Description: in.Description, Color: in.Color,
		}); err != nil {
			return err
		}
		return s.publishLabel(ctx, c, event.LabelCreated, id, map[string]event.Change{
			"group": {New: in.Group}, "name": {New: in.Name}, "description": {New: in.Description}, "color": {New: in.Color},
		})
	})
	return label, explainTaken(err, labelNameKey, errLabelNameTaken)
}

// updateLabel changes a label. version is the one the actor has seen.
func (s *Service) updateLabel(ctx context.Context, actor authz.Actor, id uuid.UUID, in labelChange, version int32) (label store.Label, err error) {
	err = s.changeLabels(ctx, actor, func(c change) error {
		if label, err = c.q.LockLabel(ctx, store.LockLabelParams{WorkspaceID: actor.WorkspaceID, ID: id}); err != nil {
			return orNotFound(err)
		}
		for _, text := range []**string{&in.Name, &in.Description} {
			if *text != nil {
				trimmed := strings.TrimSpace(**text)
				*text = &trimmed
			}
		}
		if in.Name != nil && *in.Name == "" {
			return invalid(errEmptyName)
		}
		if label.Version != version {
			return errLabelChanged
		}
		changed := changes{}
		set(changed, "name", &label.Name, in.Name)
		set(changed, "description", &label.Description, in.Description)
		set(changed, "color", &label.Color, in.Color)
		if len(changed) == 0 {
			return nil
		}
		if label, err = c.q.UpdateLabel(ctx, store.UpdateLabelParams{
			WorkspaceID: actor.WorkspaceID, ID: id, Name: label.Name, Description: label.Description, Color: label.Color,
		}); err != nil {
			return err
		}
		return s.publishLabel(ctx, c, event.LabelUpdated, id, changed)
	})
	return label, explainTaken(err, labelNameKey, errLabelNameTaken)
}

func (s *Service) deleteLabel(ctx context.Context, actor authz.Actor, id uuid.UUID) error {
	return s.changeLabels(ctx, actor, func(c change) error {
		label, err := c.q.LockLabel(ctx, store.LockLabelParams{WorkspaceID: actor.WorkspaceID, ID: id})
		if err != nil {
			return orNotFound(err)
		}
		if err := c.q.DeleteLabel(ctx, store.DeleteLabelParams{WorkspaceID: actor.WorkspaceID, ID: id}); err != nil {
			return err
		}
		return s.publishLabel(ctx, c, event.LabelDeleted, id, map[string]event.Change{
			"group": {Old: label.LabelGroup}, "name": {Old: label.Name}, "description": {Old: label.Description}, "color": {Old: label.Color},
		})
	})
}

func (s *Service) publishLabel(ctx context.Context, c change, t event.Type, id uuid.UUID, changes map[string]event.Change) error {
	return s.publish(ctx, c.tx, c.actor, uuid.Nil, t, "label", id, changes)
}
