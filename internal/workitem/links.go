package workitem

import (
	"bytes"
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/event"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/workitem/store"
)

var errLinkSelf = &huma.ErrorDetail{Location: "body.item", Message: "a work item cannot be linked to itself"}

// link connects two work items, or takes the connection away. It counts for both, and doing it
// twice is fine. The actor has to see both: otherwise the answer is a 404, also for removing a
// link that they cannot know about (INV-1).
func (s *Service) link(ctx context.Context, actor authz.Actor, one, other string, connect bool) error {
	return s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		targets := []target{{Ref: one}, {Ref: other, Location: "body.item"}}
		if !connect {
			targets[1].Location = "path.other"
		}
		first, err := s.find(ctx, tx, actor.WorkspaceID, one)
		if err != nil {
			return err
		}
		second, err := s.find(ctx, tx, actor.WorkspaceID, other)
		if err != nil && !isNotFound(err) {
			return err
		}
		if first == second {
			targets = targets[:1]
		}
		return s.changeIn(ctx, tx, actor, targets, authz.WorkItemEdit, nil, s.projects.Hold, func(c command) error {
			if err := c.open(targets...); err != nil {
				return err
			}
			if len(targets) == 1 {
				return invalid(errLinkSelf)
			}
			return s.setLink(ctx, c, connect)
		})
	})
}

func (s *Service) setLink(ctx context.Context, c command, connect bool) (err error) {
	a, b := c.rows[0], c.rows[1]
	first, second := a.ID, b.ID
	if bytes.Compare(first[:], second[:]) > 0 {
		first, second = second, first
	}
	var rows int64
	kind := event.WorkItemLinked
	if connect {
		rows, err = c.q.CreateLink(ctx, store.CreateLinkParams{WorkspaceID: c.actor.WorkspaceID, FirstID: first, SecondID: second, CreatedBy: &c.actor.UserID})
	} else {
		kind = event.WorkItemUnlinked
		rows, err = c.q.DeleteLink(ctx, store.DeleteLinkParams{WorkspaceID: c.actor.WorkspaceID, FirstID: first, SecondID: second})
	}
	if err != nil || rows == 0 {
		return err
	}
	side := func(row, other store.WorkItem) event.Event {
		change := event.Change{New: other.ID}
		if !connect {
			change = event.Change{Old: other.ID}
		}
		e := about(c.actor, row.ProjectID, row.ID, kind, change)
		if other.ProjectID != row.ProjectID {
			e.OtherProjectID = other.ProjectID
		}
		return e
	}
	return s.events.Publish(ctx, c.tx, side(a, b), side(b, a))
}

type linkInput struct {
	Slug string `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Item string `path:"item" maxLength:"200" example:"WEB-12" doc:"The ID of the work item, or its code."`
	Body struct {
		Item string `json:"item" minLength:"1" maxLength:"200" example:"API-3" doc:"The ID or the code of the other work item, also of another project."`
	}
}

type unlinkInput struct {
	Slug  string    `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Item  string    `path:"item" maxLength:"200" example:"WEB-12" doc:"The ID of the work item, or its code."`
	Other uuid.UUID `path:"other" doc:"The ID of the other work item."`
}

func (s *Service) registerLinks(members huma.API) {
	tags := []string{"Work items"}
	huma.Register(members, huma.Operation{
		OperationID: "link-work-item", Method: http.MethodPost, Path: "/work-items/{item}/links", Tags: tags,
		Summary:       "Link two work items",
		Description:   "For everyone who sees both. The link shows on both, and linking them again changes nothing.",
		DefaultStatus: http.StatusNoContent, Errors: []int{http.StatusForbidden, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *linkInput) (*struct{}, error) {
		return nil, s.link(ctx, httpapi.CurrentActor(ctx), in.Item, in.Body.Item, true)
	})

	huma.Register(members, huma.Operation{
		OperationID: "unlink-work-item", Method: http.MethodDelete, Path: "/work-items/{item}/links/{other}", Tags: tags,
		Summary: "Remove the link between two work items", Description: "For everyone who sees both. It disappears from both.",
		DefaultStatus: http.StatusNoContent, Errors: []int{http.StatusForbidden, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *unlinkInput) (*struct{}, error) {
		return nil, s.link(ctx, httpapi.CurrentActor(ctx), in.Item, in.Other.String(), false)
	})
}
