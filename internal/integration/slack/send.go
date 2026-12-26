package slack

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/integration/connection"
	"github.com/Moccilabs/pacetion/internal/integration/slack/store"
	"github.com/Moccilabs/pacetion/internal/platform/authz"
)

// Result is what became of a message.
type Result struct {
	Sent bool
	// Again means that nothing was sent, and that it may work later.
	Again bool
	// After is how long to wait before that, if somebody has said so.
	After time.Duration
	// Err is why it was not sent, for the log: it never has a secret in it. It is nil when that is
	// nothing special, such as for somebody who is not in Slack.
	Err error
}

// errUnwanted means that a message may not go out any more.
var errUnwanted = errors.New("slack: the message is not wanted any more")

// errNobody means that Slack knows nobody with the address of the member.
var errNobody = errors.New("slack: there is nobody with this address")

// waitError means that a message may only go out after some time.
type waitError time.Duration

func (w waitError) Error() string { return "slack: too many messages at once" }

// Send sends a direct message to a member of a workspace. write is asked for it right before it goes
// out, after everything else that has to wait for Slack, and returns nil if it may not go out any more.
// When the result says neither Sent nor Again, it must not be sent again: nobody can or may get it, or
// nobody knows whether it has arrived.
func (s *Service) Send(ctx context.Context, workspaceID, userID uuid.UUID, write func(ctx context.Context) (*Message, error)) Result {
	var o opened
	var works bool
	if err := s.db.InWorkspace(ctx, workspaceID, func(tx pgx.Tx) (err error) {
		o, works, err = s.open(ctx, tx, workspaceID)
		return err
	}); err != nil {
		return Result{Again: true, Err: err}
	}
	if !works {
		return Result{}
	}
	posted, err := s.send(ctx, o, userID, false, func() (*Message, error) { return write(ctx) })
	var wait waitError
	switch {
	case err == nil:
		return Result{Sent: true}
	case errors.Is(err, errNobody), errors.Is(err, errUnwanted):
		return Result{}
	case errors.As(err, &wait):
		return Result{Again: true, After: time.Duration(wait)}
	}
	if pause, ok := after(err); ok {
		return Result{Again: true, After: pause}
	}
	if v, stored := s.fail(ctx, o, err); v != unrelated {
		return Result{Again: v == renewed, Err: errors.Join(err, stored)}
	}
	return Result{Again: !posted || isUnsent(err), Err: err}
}

// isUnsent reports whether it is certain that a message did not go out, and that it may work later.
// Slack says of its own errors that a part of the work may have been done.
func isUnsent(err error) bool {
	return errors.Is(err, errNotSent) || isRefusal(err, "service_unavailable", "org_login_required", "channel_not_found", "is_archived")
}

// send does what has to be done for one message. posted says whether the request with the message was
// made: an error of an earlier one means for certain that nothing has arrived.
func (s *Service) send(ctx context.Context, o opened, userID uuid.UUID, lookAgain bool, message func() (*Message, error)) (posted bool, err error) {
	to := recipient{o.ID, userID}
	if wait := s.pace.enter(to, time.Now()); wait > 0 {
		return false, waitError(wait)
	}
	defer func() { s.pace.leave(to, time.Now()) }()
	ask := func(err error) error {
		s.pace.learn(o.ID, time.Now(), err)
		return err
	}

	// A message that gets lost while Slack fails is not sent again. So as long as nobody knows that
	// Slack works, it is asked something harmless first.
	if !s.pace.isGood(o.ID, time.Now()) {
		if _, err := s.slack.whoIs(ctx, o.token); ask(err) != nil {
			return false, err
		}
	}
	var m matched
	if err := s.db.InWorkspace(ctx, o.WorkspaceID, func(tx pgx.Tx) (err error) {
		m, err = s.matchOf(ctx, tx, o, userID)
		return err
	}); err != nil {
		return false, err
	}
	if !m.isKnown || lookAgain && m.slackID == "" {
		if err := s.find(ctx, o, &m); err != nil {
			return false, ask(err)
		}
	}
	if m.slackID == "" {
		return false, errNobody
	}
	if m.conversation == "" {
		m.conversation, err = s.slack.converse(ctx, o.token, m.slackID)
		if isRefusal(err, "user_not_found", "user_disabled", "users_not_found", "cannot_dm_bot", "user_not_visible") {
			// They have left Slack since they were looked up.
			m.slackID = ""
			return false, errors.Join(errNobody, s.saveMatch(ctx, o, m))
		}
		if ask(err) != nil {
			return false, err
		}
		if err := s.saveConversation(ctx, o, m, &m.conversation); err != nil {
			return false, err
		}
	}
	content, err := message()
	if err != nil {
		return false, err
	}
	if content == nil {
		return false, errUnwanted
	}
	err = ask(s.slack.post(ctx, o.token, m.conversation, *content))
	if isRefusal(err, "channel_not_found", "is_archived") {
		// The next attempt starts a new conversation.
		if err := s.saveConversation(ctx, o, m, nil); err != nil {
			return false, err
		}
	}
	return true, err
}

func (s *Service) saveConversation(ctx context.Context, o opened, m matched, conversation *string) error {
	return s.db.InWorkspace(ctx, o.WorkspaceID, func(tx pgx.Tx) error {
		return store.New(tx).SaveConversation(ctx, store.SaveConversationParams{WorkspaceID: o.WorkspaceID, UserID: m.userID, SlackID: m.slackID, Conversation: conversation})
	})
}

// sendTest sends one message to whoever asks for it, and says what became of it. When somebody
// replaces the token meanwhile, it does so once more with the new one.
func (s *Service) sendTest(ctx context.Context, actor authz.Actor) error {
	err := s.tryTest(ctx, actor)
	if !errors.Is(err, connection.ErrConflict) {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(betweenMessages):
	}
	return s.tryTest(ctx, actor)
}

func (s *Service) tryTest(ctx context.Context, actor authz.Actor) error {
	o, err := s.openFor(ctx, actor)
	if err != nil {
		return err
	}
	posted, err := s.send(ctx, o, actor.UserID, true, func() (*Message, error) {
		var m Message
		err := s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
			name, slug, _, _, err := s.Workspaces.About(ctx, tx, actor.WorkspaceID)
			m = Message{Lead: "This is a test. Your notifications will arrive here.", Item: name, URL: s.BaseURL.JoinPath(slug).String()}
			return err
		})
		return &m, err
	})
	var wait waitError
	var no refusal
	switch {
	case err == nil:
		return nil
	case errors.Is(err, errNobody):
		return errNotInSlack
	case errors.As(err, &wait):
		return errBusy
	}
	slog.WarnContext(ctx, "cannot send a test message to Slack", "connection_id", o.ID, "error", err)
	if _, isProblem := problemOf(err); posted && !isProblem {
		if errors.As(err, &no) && !isRefusal(err, "internal_error", "fatal_error") {
			return errNotDelivered
		}
		if errors.Is(err, errUnclear) || errors.As(err, &no) {
			return errMaybeSent
		}
	}
	return s.explain(ctx, o, err)
}
