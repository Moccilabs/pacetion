package workitem

import (
	"context"
	"net/http"
	"slices"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"

	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/event"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/platform/rank"
	"github.com/Moccilabs/pacetion/internal/workitem/store"
)

// maxRank is how long a rank may get before all ranks of the project are written anew.
const maxRank = 50

var (
	errPlace     = &huma.ErrorDetail{Location: "body.before", Message: "send either after or before"}
	errItself    = &huma.ErrorDetail{Location: "body.status_id", Message: "a work item cannot be next to itself"}
	errPlaceGone = httpapi.NewProblem(http.StatusConflict, "place_gone",
		"Someone else has moved or archived the work item next to this place. Look at the latest order and try again.")
)

// place is where a work item goes: right after or before another one that has the status, or to
// the end. The other one keeps meaning the same place when some work items are out of sight.
type place struct {
	StatusID      uuid.UUID
	After, Before *uuid.UUID
}

func (p place) neighbor() *uuid.UUID {
	if p.After != nil {
		return p.After
	}
	return p.Before
}

// move gives a work item a status and a place in the order that people choose, and returns it.
func (s *Service) move(ctx context.Context, actor authz.Actor, t target, to place) (item Item, err error) {
	if to.After != nil && to.Before != nil {
		return Item{}, invalid(errPlace)
	}
	// Moves and new work items of one project take turns, so every rank is computed from an
	// order that nobody else is changing.
	err = s.change(ctx, actor, []target{t}, authz.WorkItemEdit, nil, s.projects.HoldAlone, func(c command) error {
		stored := c.rows[0]
		if stored.ArchivedAt != nil {
			return httpapi.NotFound()
		}
		if err := s.check(ctx, c.tx, c.actor, c.roles, []uuid.UUID{stored.ProjectID}, &fields{StatusID: &to.StatusID}); err != nil {
			return err
		}
		row := stored
		changes := map[string]event.Change{}
		set(changes, "status_id", &row.StatusID, &to.StatusID)
		neighbor := to.neighbor()
		if neighbor != nil && *neighbor == stored.ID {
			return invalid(errItself)
		}
		// Who has not seen the latest move is told so first: their neighbor may be out of date too.
		if free, err := unchangedSince(ctx, c.tx, stored, t.Version, map[string]event.Change{"status_id": {}, "rank": {}}); err != nil {
			return err
		} else if !free {
			return s.conflict(ctx, c, errConflict, c.rows, false)
		}
		var next store.WorkItem
		if neighbor != nil {
			found, err := c.q.ListItems(ctx, store.ListItemsParams{WorkspaceID: stored.WorkspaceID, Ids: []uuid.UUID{*neighbor}})
			if err != nil {
				return err
			}
			// One that the actor may not see gives the same answer as one that is gone (INV-1).
			if len(found) == 0 || found[0].ProjectID != stored.ProjectID || found[0].ArchivedAt != nil || found[0].StatusID != to.StatusID {
				return s.conflict(ctx, c, errPlaceGone, c.rows, false)
			}
			next = found[0]
		}
		low, high, err := gap(ctx, c.q, stored, next, to)
		if err != nil {
			return err
		}
		if !between(stored.Rank, low, high) {
			// The error means that there is no room at all, between two equal ranks.
			if row.Rank, err = rank.Between(low, high); err != nil || len(row.Rank) > maxRank {
				if row.Rank, err = rewriteRanks(ctx, c.q, stored, to); err != nil {
					return err
				}
			}
			changes["rank"] = event.Change{Old: stored.Rank, New: row.Rank}
		}
		if len(changes) > 0 {
			if c.rows[0], err = s.save(ctx, c, row, nil, changes); err != nil {
				return err
			}
			if err := s.name(ctx, c, row.ProjectID, changes); err != nil {
				return err
			}
			if err := s.events.Publish(ctx, c.tx, changed(c.actor, row.ProjectID, row.ID, event.WorkItemUpdated, c.rows[0].Version, changes)); err != nil {
				return err
			}
		}
		items, err := s.view(ctx, c.tx, c.actor, c.identifiers, c.rows)
		if err != nil {
			return err
		}
		item = items[0]
		return nil
	})
	return item, err
}

// gap returns the ranks on both sides of the place, as if the moved work item were not there.
func gap(ctx context.Context, q *store.Queries, moved, next store.WorkItem, to place) (low, high string, err error) {
	switch {
	case to.After != nil:
		high, err = q.RankAfter(ctx, store.RankAfterParams{WorkspaceID: moved.WorkspaceID, ProjectID: moved.ProjectID, Rank: next.Rank, ID: next.ID, Moved: moved.ID})
		return next.Rank, high, err
	case to.Before != nil:
		low, err = q.RankBefore(ctx, store.RankBeforeParams{WorkspaceID: moved.WorkspaceID, ProjectID: moved.ProjectID, Rank: next.Rank, ID: next.ID, Moved: moved.ID})
		return low, next.Rank, err
	}
	low, err = q.LastRank(ctx, store.LastRankParams{WorkspaceID: moved.WorkspaceID, ProjectID: moved.ProjectID, Except: moved.ID})
	return low, "", err
}

// between reports whether a rank is in the gap already, so that nothing has to change.
func between(r, low, high string) bool { return r > low && (high == "" || r < high) }

// rewriteRanks gives all work items of the project short ranks in the order that they have,
// with the moved one in its new place, and returns its rank.
func rewriteRanks(ctx context.Context, q *store.Queries, moved store.WorkItem, to place) (string, error) {
	order, err := q.ListOrder(ctx, store.ListOrderParams{WorkspaceID: moved.WorkspaceID, ProjectID: moved.ProjectID})
	if err != nil {
		return "", err
	}
	order = slices.DeleteFunc(order, func(id uuid.UUID) bool { return id == moved.ID })
	at := len(order)
	if neighbor := to.neighbor(); neighbor != nil {
		at = slices.Index(order, *neighbor)
		if to.After != nil {
			at++
		}
	}
	order = slices.Insert(order, at, moved.ID)
	ranks := make([]string, len(order))
	last := ""
	for n := range ranks {
		if last, err = rank.Between(last, ""); err != nil {
			return "", err
		}
		ranks[n] = last
	}
	return ranks[at], q.SetRanks(ctx, store.SetRanksParams{WorkspaceID: moved.WorkspaceID, Ids: order, Ranks: ranks})
}
