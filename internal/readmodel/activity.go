package readmodel

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/event"
	"github.com/Moccilabs/pacetion/internal/platform/tenancy"
	"github.com/Moccilabs/pacetion/internal/readmodel/store"
)

// Use says how many of the people in a workspace were active in a week (OKR-1). Guests do not count.
type Use struct {
	Name, Slug      string // of the workspace, empty for the total
	Active, Members int
}

// ActiveMembers counts, for every workspace and in total, the Owners, Admins and Members that it
// had at the end of the seven days from start, and those among them who created or changed a work item,
// its description or a comment in these days. In the total everyone counts once, also people
// in several workspaces. Deleted workspaces are left out.
func (s *Service) ActiveMembers(ctx context.Context, start time.Time) (workspaces []Use, total Use, err error) {
	end := start.AddDate(0, 0, 7)
	var rows []store.ListWorkspacesInUseRow
	if err := s.db.InGlobal(ctx, func(tx pgx.Tx) (err error) {
		rows, err = store.New(tx).ListWorkspacesInUse(ctx, end)
		return err
	}); err != nil {
		return nil, Use{}, err
	}
	everyone := map[uuid.UUID]bool{} // and whether they were active anywhere
	for _, row := range rows {
		use := Use{Name: row.Name, Slug: row.Slug}
		if err := s.db.InWorkspace(ctx, row.ID, func(tx pgx.Tx) error {
			q := store.New(tx)
			members, err := membersAt(ctx, q, row.ID, end)
			if err != nil {
				return err
			}
			active, err := q.ListActiveUsers(ctx, store.ListActiveUsersParams{WorkspaceID: row.ID, Since: start, Until: end})
			if err != nil {
				return err
			}
			for id := range members {
				everyone[id] = everyone[id] // keeps what is known from another workspace
			}
			use.Members = len(members)
			for _, id := range active {
				if members[id] {
					use.Active++
					everyone[id] = true
				}
			}
			return nil
		}); err != nil {
			return nil, Use{}, err
		}
		workspaces = append(workspaces, use)
	}
	total.Members = len(everyone)
	for _, active := range everyone {
		if active {
			total.Active++
		}
	}
	return workspaces, total, nil
}

// Unread says how many of the notifications in a workspace nobody read in their first week (OKR-1).
type Unread struct {
	Name, Slug    string // of the workspace, empty for the total
	Unread, Total int
}

// UnreadNotifications counts, for every workspace and in total, the notifications of present members that
// came between 180 and 7 days ago, and those among them that were still unread after 7 days. Deleted
// workspaces are left out, and so is what the inbox does not show: notifications of archived projects
// and of projects that the member may not see any more.
func (s *Service) UnreadNotifications(ctx context.Context) (workspaces []Unread, total Unread, err error) {
	var rows []store.ListWorkspacesInUseRow
	if err := s.db.InGlobal(ctx, func(tx pgx.Tx) (err error) {
		rows, err = store.New(tx).ListWorkspacesInUse(ctx, time.Now())
		return err
	}); err != nil {
		return nil, Unread{}, err
	}
	for _, row := range rows {
		var counts store.CountLongUnreadRow
		if err := s.db.InWorkspace(ctx, row.ID, func(tx pgx.Tx) (err error) {
			counts, err = store.New(tx).CountLongUnread(ctx, store.CountLongUnreadParams{
				WorkspaceID: row.ID, AllRoles: authz.RolesWith(authz.ProjectView), OpenRoles: authz.RolesWith(authz.ProjectViewOpen),
			})
			return err
		}); err != nil {
			return nil, Unread{}, err
		}
		workspaces = append(workspaces, Unread{Name: row.Name, Slug: row.Slug, Unread: int(counts.Unread), Total: int(counts.Total)})
		total.Unread += int(counts.Unread)
		total.Total += int(counts.Total)
	}
	return workspaces, total, nil
}

// membersAt returns everyone who was in a workspace at a moment and not a guest: it takes the
// present roles and undoes what has changed since then.
func membersAt(ctx context.Context, q *store.Queries, workspaceID uuid.UUID, at time.Time) (map[uuid.UUID]bool, error) {
	now, err := q.ListRolesNow(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	changes, err := q.ListRoleChangesSince(ctx, store.ListRoleChangesSinceParams{WorkspaceID: workspaceID, Since: at})
	if err != nil {
		return nil, err
	}
	roles := make(map[uuid.UUID]string, len(now))
	for _, row := range now {
		roles[row.UserID] = row.Role
	}
	for _, change := range changes {
		if event.Type(change.Type) == event.MemberJoined {
			delete(roles, change.UserID)
		} else {
			roles[change.UserID] = change.OldRole
		}
	}
	members := map[uuid.UUID]bool{}
	for id, role := range roles {
		if authz.Role(role) != authz.Guest {
			members[id] = true
		}
	}
	return members, nil
}

// Team is a workspace that is old enough to say whether it was used in its fourth week.
type Team struct {
	CreatedAt time.Time
	Active    bool
}

// fourthWeek begins 21 days after a workspace was created.
const (
	fourthWeek    = 3 * 7 * 24 * time.Hour
	fourthWeekEnd = 4 * 7 * 24 * time.Hour
)

// FourthWeek returns all workspaces whose fourth week is over, the oldest first, and whether anybody
// created or changed a work item, its description or a comment in it. Workspaces that were deleted
// count, too, until they are purged.
func (Directory) FourthWeek(ctx context.Context, db *tenancy.DB) ([]Team, error) {
	var rows []store.ListWorkspacesCreatedBeforeRow
	if err := db.InGlobal(ctx, func(tx pgx.Tx) (err error) {
		rows, err = store.New(tx).ListWorkspacesCreatedBefore(ctx, time.Now().Add(-fourthWeekEnd))
		return err
	}); err != nil {
		return nil, err
	}
	teams := make([]Team, len(rows))
	for n, row := range rows {
		teams[n].CreatedAt = row.CreatedAt
		if err := db.InWorkspace(ctx, row.ID, func(tx pgx.Tx) (err error) {
			teams[n].Active, err = store.New(tx).HasActivity(ctx, store.HasActivityParams{
				WorkspaceID: row.ID, Since: row.CreatedAt.Add(fourthWeek), Until: row.CreatedAt.Add(fourthWeekEnd),
			})
			return err
		}); err != nil {
			return nil, err
		}
	}
	return teams, nil
}
