// Package event records every change and tells the rest of the system about it (AD-4).
//
// A command changes its data and calls Publish in the same transaction. Publish
// writes one row in events and one dispatch job. The job creates one job per
// registered consumer, so a failing consumer never holds up the others. It also
// announces the event to every running process, for the pages that are open (AD-5).
package event

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
)

// Type names an event as "<subject>.<what happened>". Names are part of the API
// for webhooks and live updates, so they never change. registry.go says more about each.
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

	// BillingChanged is about the plan of a workspace in the cloud, and whether it is paid for. It has
	// no actor: the payment provider has reported it.
	BillingChanged Type = "billing.changed"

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
	// ProjectDeleted has no actor: it happens to what was archived long enough ago. It is all
	// that remains, and also stands for everything that was in the project.
	ProjectDeleted Type = "project.deleted"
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

	// WorkItemUpdated lists the fields that changed. It is also published for every item that
	// loses its status or assignee because of a change elsewhere. Deleting a label is no
	// change of the items that had it: LabelDeleted stands for all of them.
	WorkItemCreated  Type = "work_item.created"
	WorkItemUpdated  Type = "work_item.updated"
	WorkItemArchived Type = "work_item.archived"
	WorkItemRestored Type = "work_item.restored"
	// WorkItemDeleted has no actor: it happens to what was archived long enough ago. It is all
	// that remains of the work item, and names its code.
	WorkItemDeleted Type = "work_item.deleted"
	// WorkItemMentioned is published once for everyone who is mentioned in the description, as mentioned_ids.
	WorkItemMentioned Type = "work_item.mentioned"

	// CycleUpdated lists the fields that changed. It is also published when a cycle loses its lead,
	// because that person no longer sees the project. Work items that lose their cycle with
	// CycleDeleted have a WorkItemUpdated of their own.
	CycleCreated Type = "cycle.created"
	CycleUpdated Type = "cycle.updated"
	CycleDeleted Type = "cycle.deleted"
	// CycleCompleted names the cycle that took what was left, if one did. It is the cause of a
	// WorkItemUpdated for every work item that went there, or out of the cycle.
	CycleCompleted Type = "cycle.completed"

	// PageUpdated is about the title. DocumentUpdated is about the text.
	PageCreated Type = "page.created"
	PageUpdated Type = "page.updated"
	// PageMoved gives a page another place in its project: parent_id, or only its rank among the pages
	// next to it. What is below it goes along without an event of its own.
	PageMoved Type = "page.moved"
	// PageArchived and PageRestored are about one page and everything that was archived with it, which
	// page_ids lists. PageRestored has parent_id when the page could not go back to its place.
	PageArchived Type = "page.archived"
	PageRestored Type = "page.restored"
	// PageDeleted has no actor either: the page was archived long enough ago. Those of a project that is
	// deleted go without a word.
	PageDeleted Type = "page.deleted"
	// PageMentioned is published once for everyone who is mentioned in the text, as mentioned_ids.
	PageMentioned Type = "page.mentioned"

	// WorkItemSubTaskAdded and WorkItemSubTaskRemoved are about the parent, and name the other
	// one in work_item_id. The sub-task has a WorkItemCreated or WorkItemUpdated of its own.
	WorkItemSubTaskAdded   Type = "work_item.sub_task_added"
	WorkItemSubTaskRemoved Type = "work_item.sub_task_removed"
	// WorkItemLinked and WorkItemUnlinked are published for both work items. Each names the
	// other one in work_item_id by its ID only, because not everyone may see it.
	WorkItemLinked   Type = "work_item.linked"
	WorkItemUnlinked Type = "work_item.unlinked"

	// The subject of these is the work item. comment_id says which comment it is, and
	// mentioned_ids lists the people in it. The text is never part of an event. attachment_ids
	// lists the files that came with a new comment, if there are any.
	CommentCreated Type = "comment.created"
	CommentUpdated Type = "comment.updated"
	CommentDeleted Type = "comment.deleted"

	// AttachmentAdded and AttachmentRemoved are about one file on a work item: attachment_id, and
	// file_name with the name that it has. comment_id says in which comment it was, if it was in
	// one. A comment that is deleted takes its files along without events of their own.
	AttachmentAdded   Type = "attachment.added"
	AttachmentRemoved Type = "attachment.removed"

	// DocumentUpdated is published when someone changes a formatted text of any kind, in the editor or
	// through the API, but at most once in 10 minutes for each person and text. The subject is what
	// the text belongs to, such as a work item.
	DocumentUpdated Type = "document.updated"

	// ViewCreated, ViewUpdated and ViewDeleted are about a saved view. Only its owner may learn of
	// what happens to a personal one, which Event.PrivateTo says. Sharing a view, or making it
	// personal, is an event for everyone, and has only the field visibility.
	ViewCreated Type = "view.created"
	ViewUpdated Type = "view.updated"
	ViewDeleted Type = "view.deleted"

	// ImportStarted, ImportCompleted and ImportFailed are about one file. What it creates has
	// events of its own, which name the import in Event.ImportID.
	ImportStarted   Type = "import.started"
	ImportCompleted Type = "import.completed"
	ImportFailed    Type = "import.failed"

	// ExportStarted, ExportCompleted and ExportFailed are about one copy of the whole workspace.
	// Running out of time, which deletes the file, publishes nothing.
	ExportStarted   Type = "export.started"
	ExportCompleted Type = "export.completed"
	ExportFailed    Type = "export.failed"

	// IntegrationConnected, IntegrationUpdated and IntegrationDisconnected are about the connection
	// with one service, which provider names. IntegrationUpdated lists what changed: the secrets,
	// or what the service does with one project.
	IntegrationConnected    Type = "integration.connected"
	IntegrationUpdated      Type = "integration.updated"
	IntegrationDisconnected Type = "integration.disconnected"
	// IntegrationSynced has no actor. It says that what the service shares has changed, or whether the
	// connection works.
	IntegrationSynced Type = "integration.synced"

	// The subject of these is the work item that a pull request names, or no longer names. They have
	// no actor: a webhook made them. If the pull request also moves the work item, that is a
	// WorkItemUpdated caused by this event.
	PullRequestLinked   Type = "pull_request.linked"
	PullRequestUpdated  Type = "pull_request.updated"
	PullRequestUnlinked Type = "pull_request.unlinked"
)

// InstanceType names a fact about the installation, which belongs to no workspace.
type InstanceType string

const (
	// FirstAccountCreated and FirstWorkspaceCreated are recorded once per installation
	// and measure the time from installing to working (OKR-3).
	FirstAccountCreated   InstanceType = "instance.first_account_created"
	FirstWorkspaceCreated InstanceType = "instance.first_workspace_created"

	// LicenseInstalled is recorded for every license key that an admin saves.
	LicenseInstalled InstanceType = "instance.license_installed"

	// SAMLSettingsChanged lists the settings of the sign-in with SAML that changed.
	SAMLSettingsChanged InstanceType = "instance.saml_settings_changed"

	// PaymentReceived, PaymentRefunded and LicenseKeyMade are recorded where licenses are sold.
	// They have no actor: the payment provider or a job caused them.
	PaymentReceived InstanceType = "instance.payment_received"
	PaymentRefunded InstanceType = "instance.payment_refunded" // completely or partly
	LicenseKeyMade  InstanceType = "instance.license_key_made"
)

// MaxDepth limits how long a chain of events triggering events may get.
const MaxDepth = 5

// ErrTooDeep means that a chain of triggered events passed MaxDepth.
var ErrTooDeep = errors.New("event: chain of triggered events is too long")

// Change holds the old and new value of one field.
type Change struct {
	Old any `json:"old"`
	New any `json:"new"`
	// The names that belong to IDs in Old and New, in the same form: histories show them as they
	// were, also when the status, label or person is gone.
	OldName any `json:"old_name,omitempty"`
	NewName any `json:"new_name,omitempty"`
	// The categories that the statuses in Old and New had: a status can get another one later.
	OldCategory string `json:"old_category,omitempty"`
	NewCategory string `json:"new_category,omitempty"`
	// Secret stands instead of all of these in what a Recorder gets.
	Secret bool `json:"secret,omitempty"`
}

// Event is one change in a workspace.
type Event struct {
	// ID is chosen by Publish, unless there is one already because other events name this one as
	// their cause in the same transaction. That is a new UUID of version 7: events are in the order of their IDs.
	ID          uuid.UUID
	WorkspaceID uuid.UUID
	Type        Type
	ProjectID   uuid.UUID // empty for what belongs to no project; only people who see the project may learn of the others
	// OtherProjectID is set when the event also says something about another project. Then only
	// people who see both may learn of it.
	OtherProjectID uuid.UUID
	// PrivateTo is set when only this person may learn of it, whatever others may see in the project.
	PrivateTo   uuid.UUID
	ActorID     uuid.UUID // empty when the system acted
	SubjectType string
	SubjectID   uuid.UUID
	// SubjectName is what people call the subject, for a Recorder that cannot look it up: because it
	// is gone, or because Changes does not say it. It is not stored with the event.
	SubjectName string
	// SubjectVersion is the version that the subject got with this change. It is 0 for
	// subjects that refuse every change based on an old version, and makes ChangedSince work.
	SubjectVersion int32
	Changes        map[string]Change
	// CycleID is the cycle that a work item came into with this change. It is stored on its own, so
	// that an index leads to everything that was ever in a cycle.
	CycleID uuid.UUID
	CauseID uuid.UUID // empty when a person or schedule started it
	// ImportID is set when an import did this, as one of many. Nobody is notified of these
	// events: ImportCompleted and ImportFailed tell the person who started the import.
	ImportID uuid.UUID
	// Integration is the service that did this, such as "github", when no person here did.
	Integration string
	Depth       int
	CreatedAt   time.Time
}

// CausedBy marks the event as triggered by another one.
func (e Event) CausedBy(cause Event) Event {
	e.CauseID, e.Depth = cause.ID, cause.Depth+1
	return e
}

type quietKey struct{}

// Quietly returns a context in which Publish notifies nobody of what happens, for data that nobody
// has been waiting for, such as the examples of a demo. Consumers are asked as for an import.
func Quietly(ctx context.Context) context.Context { return context.WithValue(ctx, quietKey{}, true) }

// Publisher writes events.
type Publisher struct {
	jobs *river.Client[pgx.Tx]
}

// NewPublisher returns a publisher that queues dispatch jobs with the client.
func NewPublisher(jobs *river.Client[pgx.Tx]) *Publisher { return &Publisher{jobs: jobs} }

// Publish records events, queues their dispatch and announces them. tx must be the transaction that
// changes the data, opened with tenancy.InWorkspace.
func (p *Publisher) Publish(ctx context.Context, tx pgx.Tx, events ...Event) error {
	if len(events) == 0 {
		return nil
	}
	type topic struct {
		importID, projectID uuid.UUID
		kind                Type
	}
	quiet := ctx.Value(quietKey{}) != nil
	told := map[topic]bool{}
	var rows pgx.Batch
	jobs := make([]river.InsertManyParams, len(events))
	for n, e := range events {
		if e.Depth > MaxDepth {
			return ErrTooDeep
		}
		imported := quiet || e.ImportID != uuid.Nil
		id := e.ID
		if id == uuid.Nil {
			var err error
			if id, err = uuid.NewV7(); err != nil {
				return err
			}
		}
		changes, err := json.Marshal(workspaceKinds[e.Type].stored(e.Changes))
		if err != nil {
			return fmt.Errorf("encode changes of %s: %w", e.Type, err)
		}
		var version *int32
		if e.SubjectVersion != 0 {
			version = &e.SubjectVersion
		}
		rows.Queue(`
			INSERT INTO events (id, workspace_id, project_id, type, actor_id, subject_type, subject_id, subject_version, changes, cause_id, depth, import_id, other_project_id, cycle_id, integration, private_to)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, NULLIF($15, ''), $16)`,
			id, e.WorkspaceID, nullable(e.ProjectID), e.Type, nullable(e.ActorID), e.SubjectType, e.SubjectID, version, changes, nullable(e.CauseID), e.Depth, nullable(e.ImportID), nullable(e.OtherProjectID), nullable(e.CycleID), e.Integration, nullable(e.PrivateTo))
		// A page loads the same again, however many work items an import has added to it.
		if about := (topic{e.ImportID, e.ProjectID, e.Type}); !quiet && (e.ImportID == uuid.Nil || !told[about]) {
			told[about] = true
			signal, err := json.Marshal(Signal{ID: id, WorkspaceID: e.WorkspaceID, ProjectID: e.ProjectID, OtherProjectID: e.OtherProjectID, Type: e.Type, SubjectID: e.SubjectID, UserID: e.PrivateTo})
			if err != nil {
				return err
			}
			rows.Queue(notify, string(signal))
		}
		jobs[n].Args = dispatchArgs{WorkspaceID: e.WorkspaceID, EventID: id, Type: e.Type, Imported: imported, Fields: slices.Sorted(maps.Keys(e.Changes))}
		if imported {
			// Thousands at once: what people do meanwhile goes first.
			jobs[n].InsertOpts = &river.InsertOpts{Priority: 4}
		}
	}
	if err := tx.SendBatch(ctx, &rows).Close(); err != nil {
		return fmt.Errorf("record %s: %w", events[0].Type, err)
	}
	if _, err := p.jobs.InsertManyTx(ctx, tx, jobs); err != nil {
		return fmt.Errorf("queue dispatch of %s: %w", events[0].Type, err)
	}
	return recordWorkspace(ctx, tx, events)
}

// ChangedSince returns the fields of a subject that changed after the version since, up to
// the version now. ok is false when the events do not cover every version in between.
func ChangedSince(ctx context.Context, tx pgx.Tx, workspaceID, subjectID uuid.UUID, since, now int32) (fields map[string]bool, ok bool, err error) {
	rows, err := tx.Query(ctx, `
		SELECT changes FROM events
		WHERE workspace_id = $1 AND subject_id = $2 AND subject_version > $3 AND subject_version <= $4`, workspaceID, subjectID, since, now)
	if err != nil {
		return nil, false, err
	}
	events, err := pgx.CollectRows(rows, pgx.RowTo[map[string]json.RawMessage])
	if err != nil {
		return nil, false, fmt.Errorf("read the changes since version %d: %w", since, err)
	}
	fields = map[string]bool{}
	for _, changes := range events {
		for field := range changes {
			fields[field] = true
		}
	}
	return fields, len(events) == int(now-since), nil
}

// Forget deletes everything that is recorded about subjects which are deleted for good in the
// same transaction.
func Forget(ctx context.Context, tx pgx.Tx, subjectIDs ...uuid.UUID) error {
	if _, err := tx.Exec(ctx, "SELECT forget_events($1)", subjectIDs); err != nil {
		return fmt.Errorf("delete events: %w", err)
	}
	return nil
}

// ForgetProject deletes some of what is recorded about a project and everything in it, and says
// whether there is more. WorkItemDeleted stays.
func ForgetProject(ctx context.Context, tx pgx.Tx, projectID uuid.UUID) (more bool, err error) {
	const batch = 2000
	var deleted int
	if err := tx.QueryRow(ctx, "SELECT forget_project_events($1, $2)", projectID, batch).Scan(&deleted); err != nil {
		return false, fmt.Errorf("delete events of a project: %w", err)
	}
	return deleted == batch, nil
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

// Record stores a fact about the installation that can happen again and again.
func Record(ctx context.Context, tx pgx.Tx, t InstanceType, actorID uuid.UUID) error {
	return RecordChanges(ctx, tx, t, actorID, map[string]Change{})
}

// RecordChanges is Record for settings of the installation. A setting whose value is a secret, or
// says how the installation is protected, has an empty Change: its name is enough.
func RecordChanges(ctx context.Context, tx pgx.Tx, t InstanceType, actorID uuid.UUID, changes map[string]Change) error {
	id, err := uuid.NewV7()
	if err != nil {
		return err
	}
	encoded, err := json.Marshal(instanceKinds[t].stored(changes))
	if err != nil {
		return fmt.Errorf("encode changes of %s: %w", t, err)
	}
	if _, err = tx.Exec(ctx, "INSERT INTO instance_events (id, type, actor_id, changes) VALUES ($1, $2, $3, $4)", id, t, nullable(actorID), encoded); err != nil {
		return fmt.Errorf("record %s: %w", t, err)
	}
	return recordInstance(ctx, tx, InstanceEvent{Type: t, ActorID: actorID, Changes: changes})
}

func load(ctx context.Context, tx pgx.Tx, id uuid.UUID) (Event, error) {
	var e Event
	var projectID, actorID, causeID, importID, otherProjectID, cycleID, privateTo *uuid.UUID
	var version *int32
	err := tx.QueryRow(ctx, `
		SELECT id, workspace_id, project_id, type, actor_id, subject_type, subject_id, subject_version, changes, cause_id, depth, import_id, other_project_id, cycle_id, coalesce(integration, ''), private_to, created_at
		FROM events WHERE id = $1`, id).
		Scan(&e.ID, &e.WorkspaceID, &projectID, &e.Type, &actorID, &e.SubjectType, &e.SubjectID, &version, &e.Changes, &causeID, &e.Depth, &importID, &otherProjectID, &cycleID, &e.Integration, &privateTo, &e.CreatedAt)
	if projectID != nil {
		e.ProjectID = *projectID
	}
	if actorID != nil {
		e.ActorID = *actorID
	}
	if causeID != nil {
		e.CauseID = *causeID
	}
	if importID != nil {
		e.ImportID = *importID
	}
	if otherProjectID != nil {
		e.OtherProjectID = *otherProjectID
	}
	if cycleID != nil {
		e.CycleID = *cycleID
	}
	if privateTo != nil {
		e.PrivateTo = *privateTo
	}
	if version != nil {
		e.SubjectVersion = *version
	}
	return e, err
}

func nullable(id uuid.UUID) *uuid.UUID {
	if id == uuid.Nil {
		return nil
	}
	return &id
}
