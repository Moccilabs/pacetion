package notify

import (
	"bytes"
	"context"
	"maps"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/notify/store"
	"github.com/Moccilabs/pacetion/internal/platform/tenancy"
)

// reminderHour is when somebody is reminded of something, by their own clock on the day before.
const reminderHour = 9

// DueItem is a work item with a due date that somebody still has to complete.
type DueItem struct {
	ID, ProjectID, AssigneeID uuid.UUID
	DueDate                   time.Time // the start of that day in UTC
	Timezone                  string    // of the assignee
}

// key makes one reminder unique: the same work item for the same person and the same date.
func (d DueItem) key() uuid.UUID {
	return uuid.NewSHA1(d.ID, []byte("due_date "+d.AssigneeID.String()+" "+d.DueDate.Format(time.DateOnly)))
}

// isDayBefore reports whether it is time to say that something happens on the next day: from
// reminderHour on, and as long as that day has not begun. So a reminder still arrives when nothing
// ran at that hour, or when somebody only chooses the date in the afternoon.
func isDayBefore(day time.Time, timezone string, now time.Time) bool {
	at, err := time.LoadLocation(timezone)
	if err != nil {
		at = time.UTC
	}
	year, month, date := day.Date()
	return !now.Before(time.Date(year, month, date-1, reminderHour, 0, 0, 0, at)) && now.Before(time.Date(year, month, date, 0, 0, 0, 0, at))
}

// reminders tells people of what is due on the next day.
type reminders struct {
	teller
	db     *tenancy.DB
	reader Reader
}

// send does so in one workspace. It can run any number of times, also at the same time.
func (r reminders) send(ctx context.Context, workspaceID uuid.UUID, now time.Time) error {
	perPerson := map[uuid.UUID][]DueItem{}
	if err := r.db.InWorkspace(ctx, workspaceID, func(tx pgx.Tx) error {
		// The next day is one of these, whatever the timezone.
		today := now.UTC().Truncate(24 * time.Hour)
		items, err := r.reader.DueItems(ctx, tx, workspaceID, today, today.AddDate(0, 0, 2))
		if err != nil {
			return err
		}
		items = slices.DeleteFunc(items, func(d DueItem) bool { return !isDayBefore(d.DueDate, d.Timezone, now) })
		ids := make([]uuid.UUID, len(items))
		for n, item := range items {
			ids[n] = item.ID
		}
		known, err := store.New(tx).ListKnownReminders(ctx, store.ListKnownRemindersParams{WorkspaceID: workspaceID, WorkItems: ids})
		if err != nil {
			return err
		}
		for _, item := range items {
			if !slices.Contains(known, item.key()) {
				perPerson[item.AssigneeID] = append(perPerson[item.AssigneeID], item)
			}
		}
		return nil
	}); err != nil {
		return err
	}
	for _, person := range slices.SortedFunc(maps.Keys(perPerson), func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) }) {
		if err := r.db.InWorkspace(ctx, workspaceID, func(tx pgx.Tx) error {
			for _, item := range perPerson[person] {
				about := notice{WorkspaceID: workspaceID, ProjectID: item.ProjectID, WorkItemID: item.ID, EventID: item.key(), DueDate: &item.DueDate}
				if err := r.tell(ctx, tx, about, map[uuid.UUID][]string{person: {dueDate}}); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			return err
		}
	}
	return nil
}
