package content

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/content/store"
	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/event"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/platform/rank"
)

var (
	// One of another project gives the same answer as one that does not exist (INV-1).
	errParent = &huma.ErrorDetail{Location: "body.parent_id", Message: "this project has no such page"}
	errLoop   = &huma.ErrorDetail{Location: "body.parent_id", Message: "a page cannot be below itself or below a page inside it"}
	errDeep   = &huma.ErrorDetail{Location: "body.parent_id", Message: "pages can be at most 8 levels deep"}
	errPlace  = &huma.ErrorDetail{Location: "body.after_id", Message: "send either after_id or first"}
	errItself = &huma.ErrorDetail{Location: "body.after_id", Message: "a page cannot be next to itself"}

	errTree      = httpapi.NewProblem(http.StatusConflict, "version_conflict", "Someone else has moved pages in the meantime. Look at the latest order and try again.")
	errPlaceGone = httpapi.NewProblem(http.StatusConflict, "place_gone", "Someone else has moved or archived a page at this place. Look at the latest order and try again.")
)

func invalid(problem error) error {
	return huma.Error422UnprocessableEntity("The page cannot go there.", problem)
}

// spot is where a page goes: below another one or at the top, and there after another one, first or last.
type spot struct {
	Parent, After *uuid.UUID
	First         bool
	// Tree is the version of the tree that the actor sees.
	Tree int64
}

// treeVersion says when a page of a project got its place last. It grows with every move.
func treeVersion(at time.Time) int64 { return at.UnixMicro() }

func isNewer(movedAt *time.Time, tree int64) bool {
	return movedAt != nil && treeVersion(*movedAt) > tree
}

// above returns a page that others can be below, and everything that it is below itself.
func (s *Service) above(ctx context.Context, c command, id uuid.UUID) ([]uuid.UUID, error) {
	parent, err := c.q.GetEvenArchived(ctx, store.GetEvenArchivedParams{WorkspaceID: c.actor.WorkspaceID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) || err == nil && parent.ProjectID != c.where.id {
		return nil, invalid(errParent)
	}
	if err != nil {
		return nil, err
	}
	if parent.ArchivedAt != nil {
		return nil, errPlaceGone
	}
	return c.q.ListAncestors(ctx, store.ListAncestorsParams{WorkspaceID: c.actor.WorkspaceID, ID: id})
}

// move gives a page another place in its project. The pages below it go along.
func (s *Service) move(ctx context.Context, actor authz.Actor, id uuid.UUID, to spot) (moved Page, err error) {
	switch {
	case to.After != nil && to.First:
		return moved, invalid(errPlace)
	case to.After != nil && *to.After == id:
		return moved, invalid(errItself)
	case to.Parent != nil && *to.Parent == id:
		return moved, invalid(errLoop)
	}
	// Moves of one project take turns, so two of them never make a loop together.
	err = s.changePage(ctx, actor, id, s.projects.HoldAlone, func(c command, row store.Page) error {
		// Whoever has not seen the last move of this page may not undo it unknowingly (INV-5).
		if isNewer(row.MovedAt, to.Tree) {
			return s.conflict(ctx, c, row, errTree)
		}
		if to.Parent != nil {
			if err := s.fits(ctx, c, row, to); err != nil {
				return err
			}
		}
		low, high, err := s.gap(ctx, c, row, to)
		if err != nil {
			return err
		}
		if !samePage(row.ParentID, to.Parent) || row.Rank <= low || high != "" && row.Rank >= high {
			changes := map[string]event.Change{"parent_id": {Old: row.ParentID, New: to.Parent}, "rank": {Old: row.Rank}}
			// The error means that there is no room at all, between two equal ranks.
			place, err := rank.Between(low, high)
			if err != nil || len(place) > maxRank {
				if place, err = rewriteRanks(ctx, c, row, to); err != nil {
					return err
				}
			}
			if row, err = c.q.PlacePage(ctx, store.PlacePageParams{WorkspaceID: row.WorkspaceID, ID: id, ParentID: to.Parent, Rank: place}); err != nil {
				return err
			}
			changes["rank"] = event.Change{Old: changes["rank"].Old, New: place}
			if err := s.events.Publish(ctx, c.tx, about(c.actor, row, event.PageMoved, changes)); err != nil {
				return err
			}
		}
		moved, err = s.view(ctx, c.tx, c.actor, row, c.where)
		return err
	})
	return moved, err
}

func samePage(a, b *uuid.UUID) bool { return a == nil && b == nil || a != nil && b != nil && *a == *b }

// fits checks that a page can go below another one. A loop that only exists because somebody else has
// moved something meanwhile is no mistake of the actor, so the answer says that instead.
func (s *Service) fits(ctx context.Context, c command, row store.Page, to spot) error {
	above, err := s.above(ctx, c, *to.Parent)
	if err != nil {
		return err
	}
	if slices.Contains(above, row.ID) {
		tree, err := c.q.GetTree(ctx, store.GetTreeParams{WorkspaceID: row.WorkspaceID, ProjectID: row.ProjectID, Retention: retention})
		if err != nil {
			return err
		}
		if isNewer(&tree.MovedAt, to.Tree) {
			return s.conflict(ctx, c, row, errTree)
		}
		return invalid(errLoop)
	}
	height, err := c.q.GetHeight(ctx, store.GetHeightParams{WorkspaceID: row.WorkspaceID, ID: row.ID})
	if err != nil {
		return err
	}
	if len(above)+int(height) > maxLevels {
		return invalid(errDeep)
	}
	return nil
}

// gap returns the ranks on both sides of the place, as if the moved page were not there.
func (s *Service) gap(ctx context.Context, c command, row store.Page, to spot) (low, high string, err error) {
	if to.After == nil && !to.First {
		low, err = c.q.LastRank(ctx, store.LastRankParams{WorkspaceID: row.WorkspaceID, ProjectID: row.ProjectID, ParentID: to.Parent, Moved: row.ID})
		return low, "", err
	}
	if to.After != nil {
		next, err := c.q.GetPage(ctx, store.GetPageParams{WorkspaceID: row.WorkspaceID, ID: *to.After})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return "", "", err
		}
		if err != nil || next.ProjectID != row.ProjectID || !samePage(next.ParentID, to.Parent) {
			return "", "", s.conflict(ctx, c, row, errPlaceGone)
		}
		low = next.Rank
	}
	high, err = c.q.RankAfter(ctx, store.RankAfterParams{WorkspaceID: row.WorkspaceID, ProjectID: row.ProjectID, ParentID: to.Parent, Rank: low, Moved: row.ID})
	return low, high, err
}

// rewriteRanks gives the pages below one page short ranks in the order that they have, with the moved
// one in its new place, and returns its rank.
func rewriteRanks(ctx context.Context, c command, moved store.Page, to spot) (string, error) {
	order, err := c.q.ListOrder(ctx, store.ListOrderParams{WorkspaceID: moved.WorkspaceID, ProjectID: moved.ProjectID, ParentID: to.Parent})
	if err != nil {
		return "", err
	}
	order = slices.DeleteFunc(order, func(id uuid.UUID) bool { return id == moved.ID })
	at := len(order)
	if to.First {
		at = 0
	} else if to.After != nil {
		at = slices.Index(order, *to.After) + 1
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
	return ranks[at], c.q.SetRanks(ctx, store.SetRanksParams{WorkspaceID: moved.WorkspaceID, Ids: order, Ranks: ranks})
}

// archive hides a page with everything below it, and returns how many pages these are. The event names
// them all: whoever has one open loses it.
func (s *Service) archive(ctx context.Context, actor authz.Actor, id uuid.UUID) (count int, err error) {
	err = s.changePage(ctx, actor, id, s.projects.HoldAlone, func(c command, row store.Page) error {
		ids, err := c.q.ArchivePages(ctx, store.ArchivePagesParams{WorkspaceID: row.WorkspaceID, ID: id, ArchivedBy: actor.UserID})
		if err != nil {
			return err
		}
		count = len(ids)
		return s.events.Publish(ctx, c.tx, about(c.actor, row, event.PageArchived, map[string]event.Change{"archived_at": {New: time.Now().UTC()}, "page_ids": {New: ids}}))
	})
	return count, err
}

// restore brings a page back with what was archived together with it. It goes to the top of the project
// when the page that it was below is not there any more, or too deep by now.
func (s *Service) restore(ctx context.Context, actor authz.Actor, id uuid.UUID) (restored Page, err error) {
	// Only what somebody archived themselves comes back, not a part of it.
	find := func(q *store.Queries) (store.Page, error) {
		row, err := q.GetEvenArchived(ctx, store.GetEvenArchivedParams{WorkspaceID: actor.WorkspaceID, ID: id})
		if err == nil && (row.ArchivedAt == nil || *row.ArchivedWith != id || time.Since(*row.ArchivedAt) > retention) {
			err = pgx.ErrNoRows
		}
		return row, orNotFound(err)
	}
	err = s.change(ctx, actor, s.projects.HoldAlone, mayEdit,
		func(tx pgx.Tx) (uuid.UUID, error) {
			row, err := find(store.New(tx))
			return row.ProjectID, err
		},
		func(c command) error {
			row, err := find(c.q) // somebody else may have been faster
			if err != nil {
				return err
			}
			height, err := c.q.GetHeight(ctx, store.GetHeightParams{WorkspaceID: row.WorkspaceID, ID: id, ArchivedWith: &id})
			if err != nil {
				return err
			}
			ids, err := c.q.RestorePages(ctx, store.RestorePagesParams{WorkspaceID: row.WorkspaceID, ID: id})
			if err != nil {
				return err
			}
			if row, err = c.q.GetEvenArchived(ctx, store.GetEvenArchivedParams{WorkspaceID: row.WorkspaceID, ID: id}); err != nil {
				return orNotFound(err) // deleted for good at this moment
			}
			changes := map[string]event.Change{"page_ids": {New: ids}}
			if row.ParentID != nil {
				above, err := s.above(ctx, c, *row.ParentID)
				if err != nil && !errors.Is(err, errPlaceGone) {
					return err
				}
				if err != nil || len(above)+int(height) > maxLevels {
					last, err := c.q.LastRank(ctx, store.LastRankParams{WorkspaceID: row.WorkspaceID, ProjectID: row.ProjectID, Moved: id})
					if err != nil {
						return err
					}
					place, err := rank.Between(last, "")
					if err != nil {
						return err
					}
					changes["parent_id"] = event.Change{Old: row.ParentID}
					if row, err = c.q.PlacePage(ctx, store.PlacePageParams{WorkspaceID: row.WorkspaceID, ID: id, Rank: place}); err != nil {
						return err
					}
				}
			}
			if err := s.events.Publish(ctx, c.tx, about(c.actor, row, event.PageRestored, changes)); err != nil {
				return err
			}
			restored, err = s.view(ctx, c.tx, c.actor, row, c.where)
			return err
		})
	return restored, err
}

// own runs fn for something that only the actor learns of, about a page that they see. It is no event:
// nobody else has to know, and it changes nothing in the workspace (AD-4).
func (s *Service) own(ctx context.Context, actor authz.Actor, id uuid.UUID, fn func(tx pgx.Tx, q *store.Queries) error) error {
	return s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		if _, _, err := s.TextAccess(ctx, tx, actor, id); err != nil {
			return err
		}
		return fn(tx, store.New(tx))
	})
}

// setFavorite puts a page on top of the actor's own list, or takes it away. Their other windows learn of it.
func (s *Service) setFavorite(ctx context.Context, actor authz.Actor, id uuid.UUID, favorite bool) error {
	return s.own(ctx, actor, id, func(tx pgx.Tx, q *store.Queries) (err error) {
		var changed int64
		if favorite {
			changed, err = q.AddFavorite(ctx, store.AddFavoriteParams{WorkspaceID: actor.WorkspaceID, PageID: id, UserID: actor.UserID})
		} else {
			changed, err = q.RemoveFavorite(ctx, store.RemoveFavoriteParams{WorkspaceID: actor.WorkspaceID, PageID: id, UserID: actor.UserID})
		}
		if err != nil || changed == 0 {
			return err
		}
		return event.AnnounceFavoritesChanged(ctx, tx, actor.WorkspaceID, actor.UserID)
	})
}

// visit remembers that the actor has opened a page.
func (s *Service) visit(ctx context.Context, actor authz.Actor, id uuid.UUID) error {
	return s.own(ctx, actor, id, func(_ pgx.Tx, q *store.Queries) error {
		_, err := q.Visit(ctx, store.VisitParams{WorkspaceID: actor.WorkspaceID, PageID: id, UserID: actor.UserID})
		return err
	})
}
