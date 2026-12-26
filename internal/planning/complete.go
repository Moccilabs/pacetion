package planning

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/planning/store"
	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/event"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
)

var (
	errNotStarted    = httpapi.NewProblem(http.StatusConflict, "cycle_not_started", "This cycle has not started yet, so there is nothing to complete.")
	errSomethingLeft = httpapi.NewProblem(http.StatusConflict, "something_left",
		"Someone reopened or added work items in the meantime, so the cycle is not completed. Choose where they go.")
	errTargetGone = httpapi.NewProblem(http.StatusConflict, "target_gone",
		"The cycle that the rest should move to was deleted or completed in the meantime. Nothing has changed. Choose where it goes again.")
)

// errAlreadyCompleted tells the second of two people who it was.
func errAlreadyCompleted(name string) error {
	detail := "Someone has already completed this cycle."
	if name != "" {
		detail = name + " has already completed this cycle."
	}
	return httpapi.NewProblem(http.StatusConflict, "already_completed", detail)
}

// destination is where the work items go that are not completed: into a cycle that is planned
// already, into a new one, or out of any if both are nil. Nothing is for an actor who saw that all
// of them are completed, and has therefore not chosen anything.
type destination struct {
	Cycle   *uuid.UUID
	New     *fields
	Nothing bool
}

// completion is what came of completing a cycle.
type completion struct {
	Cycle Cycle
	Moved int
	To    *store.Cycle
}

// complete closes a cycle, moves what is left and keeps the numbers as they are at this moment, all
// of it or nothing. What is left is decided now, whatever the actor saw before. version is the one
// they have seen (INV-5).
func (s *Service) complete(ctx context.Context, actor authz.Actor, project string, id uuid.UUID, version int32, rest destination) (done completion, err error) {
	err = s.change(ctx, actor, project, nil, func(c change) error {
		row, err := c.q.LockCycle(ctx, store.LockCycleParams{WorkspaceID: actor.WorkspaceID, ProjectID: c.projectID, ID: id})
		if err != nil {
			return orNotFound(err)
		}
		current, err := s.view(ctx, c.tx, row)
		if err != nil {
			return err
		}
		switch {
		case current.State == "completed":
			return errAlreadyCompleted(current.CompleterName)
		case row.Version != version:
			return errChanged
		case current.State == "upcoming":
			return errNotStarted
		}
		if done.To, err = s.destination(ctx, c, row, rest); err != nil {
			return err
		}
		var to *uuid.UUID
		var toName string
		if done.To != nil {
			to, toName = &done.To.ID, done.To.Name
		}
		// Before anything moves.
		result, err := s.results.CycleResult(ctx, c.tx, row.WorkspaceID, c.projectID, row.ID, to, toName)
		if err != nil {
			return err
		}
		if row, err = c.q.CompleteCycle(ctx, store.CompleteCycleParams{WorkspaceID: row.WorkspaceID, ID: row.ID, CompletedBy: c.actor.UserID, Result: result}); err != nil {
			return err
		}
		completed := about(c.actor, row, event.CycleCompleted, map[string]event.Change{"completed_at": {New: row.CompletedAt.UTC().Format(time.RFC3339)}})
		if to != nil {
			completed.Changes["moved_to_id"] = event.Change{New: to, NewName: toName}
		}
		if completed.ID, err = uuid.NewV7(); err != nil {
			return err
		}
		if err := s.events.Publish(ctx, c.tx, completed); err != nil {
			return err
		}
		if done.Moved, err = s.items.MoveUnfinished(ctx, c.tx, c.actor, c.projectID, row.ID, row.Name, to, toName, completed); err != nil {
			return err
		}
		if rest.Nothing && done.Moved > 0 {
			return errSomethingLeft // and the transaction takes all of it back
		}
		done.Cycle, err = s.view(ctx, c.tx, row)
		return err
	})
	return done, err
}

// destination returns the cycle that takes the rest, or nil if none does.
func (s *Service) destination(ctx context.Context, c change, from store.Cycle, rest destination) (*store.Cycle, error) {
	if rest.New != nil {
		c.body = "body.leftovers.new_cycle"
		row, err := s.add(ctx, c, *rest.New)
		return &row, err
	}
	if rest.Cycle == nil {
		return nil, nil
	}
	row, err := c.q.LockCycle(ctx, store.LockCycleParams{WorkspaceID: from.WorkspaceID, ProjectID: c.projectID, ID: *rest.Cycle})
	if errors.Is(err, pgx.ErrNoRows) || err == nil && (row.CompletedAt != nil || row.ID == from.ID) {
		return nil, errTargetGone
	}
	return &row, err
}
