package notify

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/notify/store"
	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/event"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/platform/tenancy"
)

// Items is what the commands of this module need to know about work items.
type Items interface {
	// Open returns the ID of a work item that is not archived, by its ID or code. The error is a
	// 404 when the actor may not see it.
	Open(ctx context.Context, tx pgx.Tx, actor authz.Actor, ref string) (uuid.UUID, error)
}

// Users is what this module needs to know about accounts.
type Users interface {
	// Contact returns the email address and the timezone of an account. Both are empty without the
	// account, and the timezone also until somebody has chosen one.
	Contact(ctx context.Context, tx pgx.Tx, id uuid.UUID) (email, timezone string, err error)
}

// Service lets people work through their own inbox, and choose what they hear of. No command here publishes an event: what
// somebody has read or follows is nobody else's business, and changes nothing in the workspace.
type Service struct {
	Parts
	db *tenancy.DB
}

// Parts is what the commands need besides the database.
type Parts struct {
	Members  Members
	Users    Users
	Projects Projects
	Items    Items
	Involved Involvement
	Links    *Links
	Slack    SlackConnections
	// SendsEmail says whether the installation does.
	SendsEmail bool
}

// New returns the service.
func New(db *tenancy.DB, parts Parts) *Service { return &Service{parts, db} }

var (
	errNothing = &huma.ErrorDetail{Location: "body", Message: "say what to change"}
	errBoth    = &huma.ErrorDetail{Location: "body.snoozed_until", Message: "a notification is either done or snoozed"}
	errPast    = &huma.ErrorDetail{Location: "body.snoozed_until", Message: "choose a time in the future"}
)

func invalid(problems ...error) error {
	return huma.Error422UnprocessableEntity("Check the highlighted fields.", problems...)
}

// change is what somebody does with one notification. What is nil stays as it is.
type change struct {
	Read, Done   *bool
	SnoozedUntil *time.Time
}

func (s *Service) change(ctx context.Context, actor authz.Actor, id uuid.UUID, c change) error {
	switch now := time.Now(); {
	case c == change{}:
		return invalid(errNothing)
	case c.SnoozedUntil != nil && c.Done != nil:
		return invalid(errBoth)
	case c.SnoozedUntil != nil && !c.SnoozedUntil.After(now):
		return invalid(errPast)
	}
	return s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		q := store.New(tx)
		n, err := q.LockNotification(ctx, store.LockNotificationParams{WorkspaceID: actor.WorkspaceID, UserID: actor.UserID, ID: id})
		if errors.Is(err, pgx.ErrNoRows) || err == nil && !authz.Can(actor, authz.ProjectView, authz.Resource{WorkspaceID: actor.WorkspaceID, ProjectID: n.ProjectID}) {
			return httpapi.NotFound()
		}
		if err != nil {
			return err
		}
		archived, err := s.Projects.Archived(ctx, tx, actor.WorkspaceID)
		if err != nil {
			return err
		}
		if slices.Contains(archived, n.ProjectID) {
			return httpapi.NotFound()
		}
		c.apply(&n, time.Now())
		if err := q.UpdateNotification(ctx, store.UpdateNotificationParams{
			WorkspaceID: n.WorkspaceID, ID: n.ID, ShownAt: n.ShownAt, ReadAt: n.ReadAt, FirstReadAt: n.FirstReadAt, DoneAt: n.DoneAt, SnoozedUntil: n.SnoozedUntil,
		}); err != nil {
			return err
		}
		return event.AnnounceInboxChanged(ctx, tx, actor.WorkspaceID, actor.UserID)
	})
}

func (c change) apply(n *store.Notification, now time.Time) {
	read := func() {
		if n.ReadAt == nil {
			n.ReadAt = &now
		}
		if n.FirstReadAt == nil {
			n.FirstReadAt = &now
		}
	}
	if c.Done != nil {
		n.DoneAt = nil
		if *c.Done {
			n.DoneAt, n.SnoozedUntil = &now, nil
			read()
		}
	}
	// A snoozed one comes back as unread, whoever opens it meanwhile.
	if isSnoozed := n.SnoozedUntil != nil && n.SnoozedUntil.After(now); c.Read != nil && !isSnoozed {
		n.ReadAt = nil
		if *c.Read {
			read()
		}
	}
	if c.SnoozedUntil != nil {
		// It comes back as something new.
		n.SnoozedUntil, n.ShownAt, n.ReadAt, n.DoneAt = c.SnoozedUntil, *c.SnoozedUntil, nil, nil
	}
}

// readAll marks everything as read that was in the inbox at that moment.
func (s *Service) readAll(ctx context.Context, actor authz.Actor, until time.Time) error {
	visible := authz.Scope(actor, authz.ProjectView)
	return s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		archived, err := s.Projects.Archived(ctx, tx, actor.WorkspaceID)
		if err != nil {
			return err
		}
		changed, err := store.New(tx).ReadAll(ctx, store.ReadAllParams{
			WorkspaceID: actor.WorkspaceID, UserID: actor.UserID, Until: until,
			AllProjects: visible.All, Projects: append([]uuid.UUID{}, visible.Projects...), Archived: append([]uuid.UUID{}, archived...),
		})
		if err != nil || changed == 0 {
			return err
		}
		return event.AnnounceInboxChanged(ctx, tx, actor.WorkspaceID, actor.UserID)
	})
}

// follows reports whether the actor follows a work item: because they chose it, or because they
// are involved and did not choose anything.
func (s *Service) follows(ctx context.Context, actor authz.Actor, ref string) (following bool, err error) {
	err = s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		id, err := s.Items.Open(ctx, tx, actor, ref)
		if err != nil {
			return err
		}
		state, err := store.New(tx).GetSubscription(ctx, store.GetSubscriptionParams{WorkspaceID: actor.WorkspaceID, WorkItemID: id, UserID: actor.UserID})
		if err == nil {
			following = state == followed
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		since, _, err := s.Involved.Involved(ctx, tx, actor.WorkspaceID, id)
		_, following = since[actor.UserID]
		return err
	})
	return following, err
}

func (s *Service) follow(ctx context.Context, actor authz.Actor, ref string, following bool) error {
	state := muted
	if following {
		state = followed
	}
	return s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		id, err := s.Items.Open(ctx, tx, actor, ref)
		if err != nil {
			return err
		}
		if err := store.New(tx).ChooseSubscription(ctx, store.ChooseSubscriptionParams{
			WorkspaceID: actor.WorkspaceID, WorkItemID: id, UserID: actor.UserID, State: state,
		}); err != nil {
			return err
		}
		return event.AnnounceSubscriptionChanged(ctx, tx, actor.WorkspaceID, actor.UserID)
	})
}
