// Package event records every change and tells the rest of the system about it (AD-4).
//
// A command changes its data and calls Publish in the same transaction. Publish
// writes one row in events and one dispatch job. The job creates one job per
// registered consumer, so a failing consumer never holds up the others.
package event

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
)

// Type names an event as "<subject>.<what happened>". Names are part of the API
// for webhooks and live updates, so they never change.
type Type string

const (
	// WorkspaceCreated is published once per workspace.
	WorkspaceCreated Type = "workspace.created"
	// WorkspaceUpdated is about the settings, and lists the ones that changed.
	WorkspaceUpdated Type = "workspace.updated"
	// WorkspaceArchived hides the workspace from everyone. WorkspaceRestored brings it back,
	// and has no actor, because it is a command on the server.
	WorkspaceArchived Type = "workspace.archived"
	WorkspaceRestored Type = "workspace.restored"

	// InviteCreated and InviteRevoked are about one address. An invite that is replaced
	// by a newer one counts as revoked; one that is accepted leads to MemberJoined.
	InviteCreated Type = "invite.created"
	InviteRevoked Type = "invite.revoked"
	// InviteExpired means that the link was ended early, because someone who may have
	// seen it can no longer give that role. Running out of time publishes nothing.
	InviteExpired Type = "invite.expired"
	// JoinLinkCreated is published for the first link and for every reset, which also
	// ends the link before. JoinLinkRevoked leaves the workspace without a link.
	JoinLinkCreated Type = "join_link.created"
	JoinLinkRevoked Type = "join_link.revoked"

	// The subject of these is the user. Someone who leaves is the actor of their own removal.
	MemberJoined      Type = "member.joined"
	MemberRoleChanged Type = "member.role_changed"
	MemberRemoved     Type = "member.removed"

	// ProjectUpdated is about the settings, and lists the ones that changed. ProjectCreated
	// also stands for the statuses that every project starts with.
	ProjectCreated  Type = "project.created"
	ProjectUpdated  Type = "project.updated"
	ProjectArchived Type = "project.archived"
	ProjectRestored Type = "project.restored"
	// ProjectStatusesReordered lists the IDs in their old and new order.
	ProjectStatusesReordered Type = "project.statuses_reordered"
	// The subject of these is the user, a guest or a member of a private project. Whoever
	// becomes the lead of a private project is in it without an event of their own.
	ProjectMemberAdded   Type = "project_member.added"
	ProjectMemberRemoved Type = "project_member.removed"

	ProjectStatusCreated Type = "project_status.created"
	ProjectStatusUpdated Type = "project_status.updated"
	ProjectStatusDeleted Type = "project_status.deleted"

	// Labels belong to the workspace, not to a project.
	LabelCreated Type = "label.created"
	LabelUpdated Type = "label.updated"
	LabelDeleted Type = "label.deleted"
)

// InstanceType names a fact about the installation, which belongs to no workspace.
type InstanceType string

const (
	// FirstAccountCreated and FirstWorkspaceCreated are recorded once per installation
	// and measure the time from installing to working (OKR-3).
	FirstAccountCreated   InstanceType = "instance.first_account_created"
	FirstWorkspaceCreated InstanceType = "instance.first_workspace_created"
)

// MaxDepth limits how long a chain of events triggering events may get.
const MaxDepth = 5

// ErrTooDeep means that a chain of triggered events passed MaxDepth.
var ErrTooDeep = errors.New("event: chain of triggered events is too long")

// Change holds the old and new value of one field.
type Change struct {
	Old any `json:"old"`
	New any `json:"new"`
}

// Event is one change in a workspace.
type Event struct {
	ID          uuid.UUID
	WorkspaceID uuid.UUID
	Type        Type
	ProjectID   uuid.UUID // empty for what belongs to no project; only people who see the project may learn of the others
	ActorID     uuid.UUID // empty when the system acted
	SubjectType string
	SubjectID   uuid.UUID
	Changes     map[string]Change
	CauseID     uuid.UUID // empty when a person or schedule started it
	Depth       int
	CreatedAt   time.Time
}

// CausedBy marks the event as triggered by another one.
func (e Event) CausedBy(cause Event) Event {
	e.CauseID, e.Depth = cause.ID, cause.Depth+1
	return e
}

// Publisher writes events.
type Publisher struct {
	jobs *river.Client[pgx.Tx]
}

// NewPublisher returns a publisher that queues dispatch jobs with the client.
func NewPublisher(jobs *river.Client[pgx.Tx]) *Publisher { return &Publisher{jobs: jobs} }

// Publish records the event and queues its dispatch. tx must be the transaction
// that changes the data, opened with tenancy.InWorkspace.
func (p *Publisher) Publish(ctx context.Context, tx pgx.Tx, e Event) error {
	if e.Depth > MaxDepth {
		return ErrTooDeep
	}
	id, err := uuid.NewV7()
	if err != nil {
		return err
	}
	if e.Changes == nil {
		e.Changes = map[string]Change{}
	}
	changes, err := json.Marshal(e.Changes)
	if err != nil {
		return fmt.Errorf("encode changes of %s: %w", e.Type, err)
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO events (id, workspace_id, project_id, type, actor_id, subject_type, subject_id, changes, cause_id, depth)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
		id, e.WorkspaceID, nullable(e.ProjectID), e.Type, nullable(e.ActorID), e.SubjectType, e.SubjectID, changes, nullable(e.CauseID), e.Depth)
	if err != nil {
		return fmt.Errorf("record %s: %w", e.Type, err)
	}
	if _, err := p.jobs.InsertTx(ctx, tx, dispatchArgs{WorkspaceID: e.WorkspaceID, EventID: id}, nil); err != nil {
		return fmt.Errorf("queue dispatch of %s: %w", e.Type, err)
	}
	return nil
}

// RecordFirst stores when something happened for the first time in this
// installation. Later calls change nothing.
func RecordFirst(ctx context.Context, tx pgx.Tx, t InstanceType, actorID uuid.UUID) error {
	id, err := uuid.NewV7()
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO instance_events (id, type, actor_id) VALUES ($1, $2, $3)
		ON CONFLICT (type) WHERE type LIKE 'instance.first\_%' DO NOTHING`, id, t, nullable(actorID))
	if err != nil {
		return fmt.Errorf("record %s: %w", t, err)
	}
	return nil
}

func load(ctx context.Context, tx pgx.Tx, id uuid.UUID) (Event, error) {
	var e Event
	var projectID, actorID, causeID *uuid.UUID
	err := tx.QueryRow(ctx, `
		SELECT id, workspace_id, project_id, type, actor_id, subject_type, subject_id, changes, cause_id, depth, created_at
		FROM events WHERE id = $1`, id).
		Scan(&e.ID, &e.WorkspaceID, &projectID, &e.Type, &actorID, &e.SubjectType, &e.SubjectID, &e.Changes, &causeID, &e.Depth, &e.CreatedAt)
	if projectID != nil {
		e.ProjectID = *projectID
	}
	if actorID != nil {
		e.ActorID = *actorID
	}
	if causeID != nil {
		e.CauseID = *causeID
	}
	return e, err
}

func nullable(id uuid.UUID) *uuid.UUID {
	if id == uuid.Nil {
		return nil
	}
	return &id
}
