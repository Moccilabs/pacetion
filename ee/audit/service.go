package audit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/ee/audit/store"
	"github.com/Moccilabs/pacetion/internal/entitlement"
	"github.com/Moccilabs/pacetion/internal/platform/event"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/platform/tenancy"
)

// License is the license of the installation, or in the cloud what the workspaces pay for.
type License interface {
	entitlement.Source
	// Ended returns when it ended for a workspace, or nil if there is none or it is valid.
	Ended(ctx context.Context, workspaceID uuid.UUID) (*time.Time, error)
}

// Plans are those of the cloud.
type Plans interface {
	entitlement.Plans
	Ended(ctx context.Context, workspaceID uuid.UUID) (*time.Time, error)
}

// Service lets people read the log.
type Service struct {
	db       *tenancy.DB
	license  License
	paid     *entitlement.Service
	recorder *Recorder
}

// New returns the service. The recorder writes what is left to write when an hour is over.
func New(db *tenancy.DB, license License, recorder *Recorder) *Service {
	return &Service{db, license, entitlement.New(everLicensed{license, db}), recorder}
}

// NewForPlans returns the service of the cloud. It records in every workspace as soon as one of the
// plans has the audit log, and shows the entries to those that have such a plan or had one. The full
// export has them for every workspace: owners get everything that is stored (INV-4).
func NewForPlans(db *tenancy.DB, plans Plans, recorder *Recorder) *Service {
	return &Service{db, plans, entitlement.ForPlans(everOffered{plans, db}), recorder}
}

// everOffered keeps the audit log in the installation when no plan has it any more: workspaces may
// still have it.
type everOffered struct {
	entitlement.Plans
	db *tenancy.DB
}

func (p everOffered) State(ctx context.Context, workspaceID uuid.UUID, feature entitlement.Feature) (entitlement.State, error) {
	if workspaceID != uuid.Nil {
		return p.Plans.State(ctx, workspaceID, feature)
	}
	return everLicensed{p.Plans, p.db}.State(ctx, workspaceID, feature)
}

// everLicensed is the license of the installation. Where recording has begun there was one, so that
// a key without the audit log counts like one that has ended: people can read what is there.
type everLicensed struct {
	entitlement.Source
	db *tenancy.DB
}

func (l everLicensed) State(ctx context.Context, workspaceID uuid.UUID, feature entitlement.Feature) (entitlement.State, error) {
	state, err := l.Source.State(ctx, workspaceID, feature)
	if err != nil || state != entitlement.None {
		return state, err
	}
	err = l.db.InGlobal(ctx, func(tx pgx.Tx) error {
		_, recording, err := since(ctx, store.New(tx))
		if recording {
			state = entitlement.Ended
		}
		return err
	})
	return state, err
}

// Features returns the name for GET /instance if this installation has an audit log.
func (s *Service) Features(ctx context.Context) ([]string, error) {
	state, err := s.paid.State(ctx, uuid.Nil, entitlement.AuditLog)
	if err != nil || state == entitlement.None {
		return nil, err
	}
	return []string{string(entitlement.AuditLog)}, nil
}

// startIfLicensed starts recording in an installation that got its license before it had an audit
// log.
func (s *Service) startIfLicensed(ctx context.Context) error {
	state, err := s.license.State(ctx, uuid.Nil, entitlement.AuditLog)
	if err != nil || state == entitlement.None {
		return err
	}
	return s.db.InGlobal(ctx, func(tx pgx.Tx) error {
		q := store.New(tx)
		if _, recording, err := since(ctx, q); err != nil || recording {
			return err
		}
		return q.StartRecording(ctx)
	})
}

// System is the name of the person that stands for what nobody did, such as a daily job.
const System = "Pacetion"

// auditEntry is one line of the log.
type auditEntry struct {
	ID        uuid.UUID     `json:"id"`
	CreatedAt time.Time     `json:"created_at"`
	Event     string        `json:"event" example:"member.role_changed" doc:"Clients show entries with types that they do not know too."`
	Actor     *auditPerson  `json:"actor,omitempty" doc:"Missing when nobody did it, but Pacetion itself."`
	Subject   auditSubject  `json:"subject"`
	Project   *auditProject `json:"project,omitempty"`
	// Changes are in the order of the registry in the package event.
	Changes []auditChange `json:"changes" nullable:"false"`
}

// auditPerson is somebody with the name that they had at that time.
type auditPerson struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

// auditProject is a project with the name that it had at that time.
type auditProject struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

// auditSubject is what the entry is about, with the name that it had at that time.
type auditSubject struct {
	Type  string     `json:"type" example:"person"`
	ID    *uuid.UUID `json:"id,omitempty" doc:"Missing for the installation."`
	Name  string     `json:"name"`
	Email string     `json:"email,omitempty" doc:"Only of a person."`
}

// auditChange is what one field was before and after.
type auditChange struct {
	Field   string `json:"field" example:"role"`
	Old     any    `json:"old" doc:"null if there was nothing before."`
	New     any    `json:"new"`
	OldName string `json:"old_name,omitempty" doc:"The name of the person whose ID is in old."`
	NewName string `json:"new_name,omitempty"`
	Secret  bool   `json:"secret,omitempty" doc:"The value changed, but it is not recorded."`
}

// filter says which entries somebody wants to see.
type filter struct {
	people []uuid.UUID
	system bool // also what nobody did
	groups []auditGroup
	days   int // 0 for all time
}

// position is where a page begins. The zero value is the newest entry.
type position struct {
	at time.Time
	id uuid.UUID
}

// read returns the entries after a position, the newest first.
func (f filter) read(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, after position, limit int) ([]auditEntry, error) {
	if after.at.IsZero() {
		after = position{time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC), uuid.Max}
	}
	var from time.Time
	if f.days > 0 {
		from = time.Now().Add(-time.Duration(f.days) * 24 * time.Hour)
	}
	rows, err := store.New(tx).ListEntries(ctx, store.ListEntriesParams{
		WorkspaceID: workspaceID, Since: from, Before: after.at, BeforeID: after.id,
		Everyone: len(f.people) == 0 && !f.system, People: append([]uuid.UUID{}, f.people...), System: f.system,
		AllEvents: len(f.groups) == 0, Events: eventsOf(f.groups), MaxRows: int32(limit),
	})
	if err != nil {
		return nil, fmt.Errorf("read the audit log: %w", err)
	}
	entries := make([]auditEntry, len(rows))
	for n, row := range rows {
		if entries[n], err = toEntry(row); err != nil {
			return nil, err
		}
	}
	return entries, nil
}

func (e auditEntry) position() position { return position{e.CreatedAt, e.ID} }

func toEntry(row store.ListEntriesRow) (auditEntry, error) {
	e := auditEntry{
		ID: row.ID, CreatedAt: row.CreatedAt.UTC(), Event: row.Event,
		Subject: auditSubject{Type: row.SubjectType, ID: row.SubjectID, Name: row.SubjectName, Email: row.SubjectEmail},
	}
	if row.ActorID != nil {
		e.Actor = &auditPerson{*row.ActorID, row.ActorName}
	}
	if row.ProjectID != nil {
		e.Project = &auditProject{*row.ProjectID, row.ProjectName}
	}
	var err error
	if e.Changes, err = toChanges(row.Event, row.Changes); err != nil {
		return e, fmt.Errorf("read the changes of entry %s: %w", row.ID, err)
	}
	return e, nil
}

var registry = event.Kinds()

func toChanges(eventType string, stored []byte) ([]auditChange, error) {
	var fields map[string]struct {
		Old     any  `json:"old"`
		New     any  `json:"new"`
		OldName any  `json:"old_name"`
		NewName any  `json:"new_name"`
		Secret  bool `json:"secret"`
	}
	if err := json.NewDecoder(bytes.NewReader(stored)).Decode(&fields); err != nil {
		return nil, err
	}
	changes := make([]auditChange, 0, len(fields))
	for field, c := range fields {
		oldName, _ := c.OldName.(string)
		newName, _ := c.NewName.(string)
		changes = append(changes, auditChange{Field: field, Old: c.Old, New: c.New, OldName: oldName, NewName: newName, Secret: c.Secret})
	}
	order := strings.Fields(registry[eventType].Fields)
	place := func(field string) int {
		if n := slices.Index(order, field); n >= 0 {
			return n
		}
		return len(order)
	}
	slices.SortFunc(changes, func(a, b auditChange) int {
		if d := place(a.Field) - place(b.Field); d != 0 {
			return d
		}
		return strings.Compare(a.Field, b.Field)
	})
	return changes, nil
}

// page is what the first look at the log needs to know, and one part of the entries.
type page struct {
	entries []auditEntry
	more    bool
	since   time.Time
	empty   bool // the workspace has no entries at all
	state   entitlement.State
	ended   *time.Time
}

func (s *Service) list(ctx context.Context, workspaceID uuid.UUID, f filter, cursor uuid.UUID, limit int) (p page, err error) {
	if p.state, err = s.paid.State(ctx, workspaceID, entitlement.AuditLog); err != nil {
		return p, err
	}
	if p.state == entitlement.Ended {
		if p.ended, err = s.license.Ended(ctx, workspaceID); err != nil {
			return p, err
		}
	}
	err = s.db.InWorkspace(ctx, workspaceID, func(tx pgx.Tx) error {
		q := store.New(tx)
		var recording bool
		if p.since, recording, err = since(ctx, q); err != nil {
			return err
		}
		if !recording {
			// The job that starts it after an update has not run yet.
			p.since = time.Now()
		}
		var after position
		if cursor != uuid.Nil {
			after.id = cursor
			if after.at, err = q.GetTime(ctx, store.GetTimeParams{WorkspaceID: workspaceID, ID: cursor}); errors.Is(err, pgx.ErrNoRows) {
				return httpapi.InvalidCursor()
			} else if err != nil {
				return err
			}
		}
		if p.entries, err = f.read(ctx, tx, workspaceID, after, limit+1); err != nil {
			return err
		}
		if p.more = len(p.entries) > limit; p.more {
			p.entries = p.entries[:limit]
		}
		if len(p.entries) == 0 {
			some, err := q.HasEntries(ctx, workspaceID)
			p.empty = !some
			return err
		}
		return nil
	})
	return p, err
}

// people returns those who are in the log, for the filter: some of them, or whoever has or had a
// name with the search in it.
func (s *Service) listPeople(ctx context.Context, workspaceID uuid.UUID, f filter, search string, limit int) (people []store.ListPeopleRow, err error) {
	err = s.db.InWorkspace(ctx, workspaceID, func(tx pgx.Tx) error {
		people, err = store.New(tx).ListPeople(ctx, store.ListPeopleParams{
			WorkspaceID: workspaceID, Ids: append([]uuid.UUID{}, f.people...), System: f.system, Search: search, MaxRows: int32(limit),
		})
		return err
	})
	return people, err
}
