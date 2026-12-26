package audit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/ee/audit/store"
	"github.com/Moccilabs/pacetion/internal/entitlement"
	"github.com/Moccilabs/pacetion/internal/identity"
	"github.com/Moccilabs/pacetion/internal/platform/event"
	"github.com/Moccilabs/pacetion/internal/platform/tenancy"
)

// People knows the names of accounts.
type People interface {
	People(ctx context.Context, tx pgx.Tx, ids []uuid.UUID) (map[uuid.UUID]identity.Person, error)
}

// Workspaces knows them from outside, also the archived ones that can come back.
type Workspaces interface {
	Lasting(ctx context.Context, tx pgx.Tx) ([]uuid.UUID, error)
	LastingOfUser(ctx context.Context, tx pgx.Tx, userID uuid.UUID) ([]uuid.UUID, error)
}

// Projects knows the names of projects, also of archived ones.
type Projects interface {
	NamesOf(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, ids []uuid.UUID) (map[uuid.UUID]string, error)
}

// Recorder writes the entries. It implements event.Recorder, and has no state: all of that is in
// the database. It does not ask for the license either, because recording never stops (AD-7).
type Recorder struct {
	people     People
	workspaces Workspaces
	projects   Projects
}

// NewRecorder returns the recorder.
func NewRecorder(people People, workspaces Workspaces, projects Projects) *Recorder {
	return &Recorder{people, workspaces, projects}
}

const (
	// maxFailures is how many failed sign-ins of an account, and how many refused changes of its
	// password, get an entry of their own within failureWindow. Whoever tries passwords must not be able to fill the log.
	maxFailures   = 20
	failureWindow = time.Hour

	subjectPerson       = "person"
	subjectInstallation = "installation"
	fieldCount          = "count"
	fieldLead           = "lead_id"
	fieldFeatures       = "features"
)

// since tells when recording began, and whether it has.
func since(ctx context.Context, q *store.Queries) (at time.Time, recording bool, err error) {
	at, err = q.GetSince(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return at, false, nil
	}
	return at, err == nil, err
}

// Workspace implements event.Recorder.
func (r *Recorder) Workspace(ctx context.Context, tx pgx.Tx, events []event.Event) error {
	q := store.New(tx)
	if _, recording, err := since(ctx, q); err != nil || !recording {
		return err
	}
	var people, projects []uuid.UUID
	for _, e := range events {
		people = append(people, e.ActorID)
		if isPerson(e.SubjectType) {
			people = append(people, e.SubjectID)
		}
		people = append(people, idsIn(e.Changes[fieldLead])...)
		projects = append(projects, e.ProjectID)
	}
	persons, err := r.people.People(ctx, tx, distinct(people))
	if err != nil {
		return fmt.Errorf("look up names: %w", err)
	}
	projectNames, err := r.projects.NamesOf(ctx, tx, events[0].WorkspaceID, distinct(projects))
	if err != nil {
		return fmt.Errorf("look up projects: %w", err)
	}
	for _, e := range events {
		entry := store.AddEntryParams{
			WorkspaceID: e.WorkspaceID, Event: string(e.Type), ActorID: optional(e.ActorID), ActorName: persons[e.ActorID].Name,
			SubjectType: e.SubjectType, SubjectID: optional(e.SubjectID), SubjectName: e.SubjectName,
			ProjectID: optional(e.ProjectID), ProjectName: projectNames[e.ProjectID],
		}
		switch {
		case isPerson(e.SubjectType):
			person := persons[e.SubjectID]
			entry.SubjectType, entry.SubjectName, entry.SubjectEmail = subjectPerson, person.Name, person.Email
		case e.SubjectType == "invite" && entry.SubjectName == "":
			email := e.Changes["email"]
			for _, value := range []any{email.Old, email.New} {
				if text, ok := value.(string); ok {
					entry.SubjectName = text
				}
			}
		case e.SubjectType == "project":
			if entry.ProjectName == "" { // it is gone
				entry.ProjectName = entry.SubjectName
			}
			entry.SubjectName = entry.ProjectName
		}
		if lead, changed := e.Changes[fieldLead]; changed {
			name := func(value any) any {
				for _, id := range idsIn(event.Change{New: value}) {
					return persons[id].Name
				}
				return nil
			}
			lead.OldName, lead.NewName = name(lead.Old), name(lead.New)
			e.Changes[fieldLead] = lead // Changes is a copy, just for the recorder
		}
		if err := add(ctx, q, entry, e.Changes); err != nil {
			return err
		}
	}
	return nil
}

// Instance implements event.Recorder. The installation has no log of its own: every workspace that
// exists now gets the entry.
func (r *Recorder) Instance(ctx context.Context, tx pgx.Tx, e event.InstanceEvent) error {
	q := store.New(tx)
	if e.Type == event.LicenseInstalled && hasAuditLog(e.Changes[fieldFeatures]) {
		if err := q.StartRecording(ctx); err != nil {
			return fmt.Errorf("start recording: %w", err)
		}
	}
	if _, recording, err := since(ctx, q); err != nil || !recording {
		return err
	}
	persons, err := r.people.People(ctx, tx, distinct([]uuid.UUID{e.ActorID}))
	if err != nil {
		return fmt.Errorf("look up names: %w", err)
	}
	ids, err := r.workspaces.Lasting(ctx, tx)
	if err != nil {
		return fmt.Errorf("list workspaces: %w", err)
	}
	return everywhere(ctx, tx, ids, store.AddEntryParams{
		Event: string(e.Type), ActorID: optional(e.ActorID), ActorName: persons[e.ActorID].Name, SubjectType: subjectInstallation,
	}, e.Changes)
}

// Account implements event.Recorder. Every workspace of the person gets the entry.
func (r *Recorder) Account(ctx context.Context, tx pgx.Tx, e event.AccountEvent) error {
	q := store.New(tx)
	if _, recording, err := since(ctx, q); err != nil || !recording {
		return err
	}
	persons, err := r.people.People(ctx, tx, distinct([]uuid.UUID{e.UserID, e.ActorID}))
	if err != nil {
		return fmt.Errorf("look up names: %w", err)
	}
	if _, exists := persons[e.UserID]; !exists {
		return nil // deleted in the meantime, or never there
	}
	if e.Type == event.SignInFailed || e.Type == event.PasswordRefused {
		if full, err := r.countFailure(ctx, tx, e.UserID, e.Type, e.At); err != nil || full {
			return err
		}
	}
	return r.account(ctx, tx, persons, e)
}

func (r *Recorder) account(ctx context.Context, tx pgx.Tx, persons map[uuid.UUID]identity.Person, e event.AccountEvent) error {
	ids, err := r.workspaces.LastingOfUser(ctx, tx, e.UserID)
	if err != nil {
		return fmt.Errorf("list the workspaces of a person: %w", err)
	}
	entry := store.AddEntryParams{
		Event: string(e.Type), ActorID: optional(e.ActorID), ActorName: persons[e.ActorID].Name,
		SubjectType: subjectPerson, SubjectID: &e.UserID, SubjectName: persons[e.UserID].Name, SubjectEmail: persons[e.UserID].Email,
	}
	if !e.At.IsZero() {
		entry.CreatedAt = &e.At
	}
	return everywhere(ctx, tx, ids, entry, e.Changes)
}

// countFailure tells whether there have been too many failures of this type in this hour for another entry.
func (r *Recorder) countFailure(ctx context.Context, tx pgx.Tx, userID uuid.UUID, t event.AccountType, at time.Time) (full bool, err error) {
	q := store.New(tx)
	if at.IsZero() {
		at = time.Now()
	}
	row, err := q.LockFailures(ctx, store.LockFailuresParams{UserID: userID, Event: string(t), Since: at})
	if err != nil {
		return false, fmt.Errorf("count failures: %w", err)
	}
	if at.Sub(row.Since) >= failureWindow {
		if err := r.summarize(ctx, tx, userID, t, row.Since, row.Count); err != nil {
			return false, err
		}
		row.Since, row.Count = at, 0
	}
	row.Count++
	err = q.SetFailures(ctx, store.SetFailuresParams{UserID: userID, Event: string(t), Since: row.Since, Count: row.Count})
	return row.Count > maxFailures, err
}

// summarize adds one entry at the end of the hour for all failures of a type in it that have none.
func (r *Recorder) summarize(ctx context.Context, tx pgx.Tx, userID uuid.UUID, t event.AccountType, since time.Time, count int32) error {
	if count <= maxFailures {
		return nil
	}
	persons, err := r.people.People(ctx, tx, []uuid.UUID{userID})
	if err != nil {
		return fmt.Errorf("look up names: %w", err)
	}
	return r.account(ctx, tx, persons, event.AccountEvent{
		Type: t, UserID: userID, ActorID: userID, At: since.Add(failureWindow),
		Changes: map[string]event.Change{fieldCount: {New: count - maxFailures}},
	})
}

// everywhere adds the same entry to several workspaces.
func everywhere(ctx context.Context, tx pgx.Tx, workspaceIDs []uuid.UUID, entry store.AddEntryParams, changes map[string]event.Change) error {
	return tenancy.Visit(ctx, tx, workspaceIDs, func(id uuid.UUID) error {
		entry.WorkspaceID = id
		return add(ctx, store.New(tx), entry, changes)
	})
}

func add(ctx context.Context, q *store.Queries, entry store.AddEntryParams, changes map[string]event.Change) (err error) {
	if entry.ID, err = uuid.NewV7(); err != nil {
		return err
	}
	if changes == nil {
		changes = map[string]event.Change{}
	}
	if entry.Changes, err = json.Marshal(changes); err != nil {
		return fmt.Errorf("encode changes: %w", err)
	}
	if err := q.AddEntry(ctx, entry); err != nil {
		return fmt.Errorf("add to the audit log: %w", err)
	}
	return nil
}

func isPerson(subjectType string) bool {
	return subjectType == "member" || subjectType == "project_member"
}

func hasAuditLog(features event.Change) bool {
	list, _ := features.New.([]entitlement.Feature)
	return slices.Contains(list, entitlement.AuditLog)
}

// idsIn returns the ID before and after a change, as far as there is one.
func idsIn(change event.Change) (ids []uuid.UUID) {
	for _, value := range []any{change.Old, change.New} {
		switch id := value.(type) {
		case uuid.UUID:
			ids = append(ids, id)
		case *uuid.UUID:
			if id != nil {
				ids = append(ids, *id)
			}
		}
	}
	return ids
}

func distinct(ids []uuid.UUID) []uuid.UUID {
	known := []uuid.UUID{}
	for _, id := range ids {
		if id != uuid.Nil && !slices.Contains(known, id) {
			known = append(known, id)
		}
	}
	return known
}

func optional(id uuid.UUID) *uuid.UUID {
	if id == uuid.Nil {
		return nil
	}
	return &id
}
