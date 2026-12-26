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

// EndingCycle is a cycle in which somebody still has work items to complete.
type EndingCycle struct {
	ID, ProjectID, AssigneeID uuid.UUID
	EndsOn                    time.Time // the start of the last day in UTC
	Timezone                  string    // of the assignee
}

// reminder says to one person that something happens on a day.
type reminder struct {
	reason    string
	projectID uuid.UUID
	subjectID uuid.UUID // the work item, or the cycle
	person    uuid.UUID
	day       time.Time
}

// key makes a reminder unique: about the same thing for the same person and the same date.
func (r reminder) key() uuid.UUID {
	return uuid.NewSHA1(r.subjectID, []byte(r.reason+" "+r.person.String()+" "+r.day.Format(time.DateOnly)))
}

func (r reminder) notice(workspaceID uuid.UUID) notice {
	about := notice{WorkspaceID: workspaceID, ProjectID: r.projectID, EventID: r.key(), DueDate: &r.day}
	if r.reason == cycleEnds {
		about.CycleID = &r.subjectID
	} else {
		about.WorkItemID = &r.subjectID
	}
	return about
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

// reminders tells people of what is due or ends on the next day.
type reminders struct {
	teller
	db     *tenancy.DB
	reader Reader
}

// send does so in one workspace. It can run any number of times, also at the same time.
func (r reminders) send(ctx context.Context, workspaceID uuid.UUID, now time.Time) error {
	perPerson := map[uuid.UUID][]reminder{}
	if err := r.db.InWorkspace(ctx, workspaceID, func(tx pgx.Tx) error {
		// The next day is one of these, whatever the timezone.
		today := now.UTC().Truncate(24 * time.Hour)
		last := today.AddDate(0, 0, 2)
		items, err := r.reader.DueItems(ctx, tx, workspaceID, today, last)
		if err != nil {
			return err
		}
		cycles, err := r.reader.EndingCycles(ctx, tx, workspaceID, today, last)
		if err != nil {
			return err
		}
		all, itemIDs, cycleIDs := []reminder{}, []uuid.UUID{}, []uuid.UUID{}
		for _, item := range items {
			if isDayBefore(item.DueDate, item.Timezone, now) {
				all = append(all, reminder{dueDate, item.ProjectID, item.ID, item.AssigneeID, item.DueDate})
				itemIDs = append(itemIDs, item.ID)
			}
		}
		for _, cycle := range cycles {
			if isDayBefore(cycle.EndsOn, cycle.Timezone, now) {
				all = append(all, reminder{cycleEnds, cycle.ProjectID, cycle.ID, cycle.AssigneeID, cycle.EndsOn})
				cycleIDs = append(cycleIDs, cycle.ID)
			}
		}
		q := store.New(tx)
		known, err := q.ListKnownReminders(ctx, store.ListKnownRemindersParams{WorkspaceID: workspaceID, WorkItems: itemIDs})
		if err != nil {
			return err
		}
		more, err := q.ListKnownCycleReminders(ctx, store.ListKnownCycleRemindersParams{WorkspaceID: workspaceID, Cycles: cycleIDs})
		if err != nil {
			return err
		}
		known = append(known, more...)
		for _, one := range all {
			if !slices.Contains(known, one.key()) {
				perPerson[one.person] = append(perPerson[one.person], one)
			}
		}
		return nil
	}); err != nil {
		return err
	}
	for _, person := range slices.SortedFunc(maps.Keys(perPerson), func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) }) {
		if err := r.db.InWorkspace(ctx, workspaceID, func(tx pgx.Tx) error {
			for _, one := range perPerson[person] {
				if err := r.tell(ctx, tx, one.notice(workspaceID), map[uuid.UUID][]string{person: {one.reason}}); err != nil {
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
