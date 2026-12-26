package slack

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/integration/connection"
	"github.com/Moccilabs/pacetion/internal/integration/slack/store"
	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/event"
	"github.com/Moccilabs/pacetion/internal/platform/mail"
)

// people returns one page of the members. The answer is 404 without a connection.
func (s *Service) people(ctx context.Context, actor authz.Actor, after uuid.UUID, limit int) (rows []Person, more bool, err error) {
	if err := connection.MayManage(actor); err != nil {
		return nil, false, err
	}
	err = s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		if _, err := s.Connections.Get(ctx, tx, actor.WorkspaceID, provider); err != nil {
			return err
		}
		var from *uuid.UUID
		if after != uuid.Nil {
			from = &after
		}
		rows, err = s.People.SlackPeople(ctx, tx, actor.WorkspaceID, from, limit+1)
		return err
	})
	if len(rows) > limit {
		return rows[:limit], true, err
	}
	return rows, false, err
}

// matchAgain asks Slack for everyone once more. Whether Slack answers at all is known at once; the
// rest is for a job.
func (s *Service) matchAgain(ctx context.Context, actor authz.Actor) (v View, err error) {
	o, err := s.openFor(ctx, actor)
	if err != nil {
		return v, err
	}
	if _, err := s.slack.whoIs(ctx, o.token); err != nil {
		return v, s.explain(ctx, o, err)
	}
	err = connection.Change(ctx, s.db, s.Workspaces, actor, func(tx pgx.Tx) error {
		row, err := s.Connections.Lock(ctx, tx, actor.WorkspaceID, provider)
		if err != nil {
			return err
		}
		known, err := settingsOf(row)
		if err != nil {
			return err
		}
		known.MatchedAt = nil
		if err := known.saveIn(&row); err != nil {
			return err
		}
		if row, err = s.Connections.Save(ctx, tx, row); err != nil {
			return err
		}
		if err := s.matchLater(ctx, tx, row); err != nil {
			return err
		}
		v, err = s.view(ctx, tx, row)
		return err
	})
	return v, err
}

// openFor returns the connection for somebody who manages it, or why it cannot be used. One that had
// stopped working is tried once more: somebody may have given the app its permission back, which
// leaves the token as it is.
func (s *Service) openFor(ctx context.Context, actor authz.Actor) (o opened, err error) {
	if err := connection.MayManage(actor); err != nil {
		return o, err
	}
	var works bool
	err = s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		if _, err := s.Connections.Get(ctx, tx, actor.WorkspaceID, provider); err != nil {
			return err
		}
		o, works, err = s.open(ctx, tx, actor.WorkspaceID)
		return err
	})
	if err != nil || works {
		return o, err
	}
	if o.token == "" {
		return o, errReconnect
	}
	who, err := s.slack.whoIs(ctx, o.token)
	if err != nil {
		return o, s.explain(ctx, o, err)
	}
	if len(who.Missing) > 0 {
		return o, errReconnect
	}
	return o, s.recover(ctx, actor, o)
}

// recover connects again with the token that is stored. Only what happens from now on goes out.
func (s *Service) recover(ctx context.Context, actor authz.Actor, o opened) error {
	return connection.Change(ctx, s.db, s.Workspaces, actor, func(tx pgx.Tx) error {
		row, err := s.Connections.Lock(ctx, tx, actor.WorkspaceID, provider)
		if err != nil {
			return err
		}
		if row.ID != o.ID || row.Version != o.Version {
			return connection.ErrConflict
		}
		if row.Problem == nil {
			return nil // somebody else was faster
		}
		known, err := settingsOf(row)
		if err != nil {
			return err
		}
		row.Problem, known.FailedAt = nil, nil
		if err := known.saveIn(&row); err != nil {
			return err
		}
		if row, err = s.Connections.Save(ctx, tx, row); err != nil {
			return err
		}
		if err := s.Drop(ctx, tx, row.WorkspaceID); err != nil {
			return err
		}
		return s.events.Publish(ctx, tx, about(actor, row.ID, event.IntegrationConnected, map[string]event.Change{"provider": {New: provider}, "account": {New: *row.Account}}))
	})
}

// explain returns what somebody is told when Slack did not do something, and stores it if the token
// is the reason. It is a conflict if somebody has replaced that token meanwhile.
func (s *Service) explain(ctx context.Context, o opened, cause error) error {
	switch v, err := s.fail(ctx, o, cause); {
	case err != nil:
		return err
	case v == refused:
		return errReconnect
	case v != unrelated:
		return connection.ErrConflict
	}
	if _, ok := after(cause); ok {
		return errBusy
	}
	return errUnreachable
}

func (s *Service) matchLater(ctx context.Context, tx pgx.Tx, row connection.Connection) error {
	_, err := s.jobs.InsertTx(ctx, tx, matchArgs{WorkspaceID: row.WorkspaceID, ConnectionID: row.ID}, nil)
	return err
}

// match looks up all members at Slack. An error means that it can be tried again.
func (s *Service) match(ctx context.Context, workspaceID, connectionID uuid.UUID) error {
	var o opened
	var works bool
	if err := s.db.InWorkspace(ctx, workspaceID, func(tx pgx.Tx) (err error) {
		o, works, err = s.open(ctx, tx, workspaceID)
		return err
	}); err != nil || !works || o.ID != connectionID {
		return err // disconnected meanwhile, or it has to be connected again
	}
	found := map[string]string{}
	if err := s.slack.people(ctx, o.token, func(email, id string) { found[email] = id }); err != nil {
		if v, stored := s.fail(ctx, o, err); v != unrelated {
			return stored
		}
		return err
	}
	return s.db.InWorkspace(ctx, workspaceID, func(tx pgx.Tx) error {
		row, err := s.Connections.Lock(ctx, tx, workspaceID, provider)
		if connection.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if row.ID != o.ID || row.Version != o.Version {
			return nil // there is another token, with a job of its own
		}
		// Only now, so that nobody is missing who came while Slack answered.
		emails, err := s.People.Everyone(ctx, tx, workspaceID)
		if err != nil {
			return err
		}
		params := store.SavePeopleParams{WorkspaceID: workspaceID, ConnectionID: row.ID}
		for id, email := range emails {
			email = mail.NormalizeAddress(email)
			params.UserIds, params.Emails, params.SlackIds = append(params.UserIds, id), append(params.Emails, email), append(params.SlackIds, found[email])
		}
		if err := store.New(tx).SavePeople(ctx, params); err != nil {
			return err
		}
		known, err := settingsOf(row)
		if err != nil {
			return err
		}
		now := time.Now()
		known.MatchedAt = &now
		if err := known.saveIn(&row); err != nil {
			return err
		}
		if _, err := s.Connections.Save(ctx, tx, row); err != nil {
			return err
		}
		return s.synced(ctx, tx, row)
	})
}

// matched is one member as Slack knows them.
type matched struct {
	userID       uuid.UUID
	email        string
	slackID      string // empty when Slack knows nobody with this address
	conversation string // empty until there is one
	isKnown      bool   // whether Slack was asked about this address already
}

// matchOf returns what is known about one member. Somebody with another address than the one that was
// looked up is not known.
func (s *Service) matchOf(ctx context.Context, tx pgx.Tx, o opened, userID uuid.UUID) (m matched, err error) {
	email, _, err := s.Users.Contact(ctx, tx, userID)
	if err != nil {
		return m, err
	}
	m = matched{userID: userID, email: mail.NormalizeAddress(email)}
	row, err := store.New(tx).GetPerson(ctx, store.GetPersonParams{WorkspaceID: o.WorkspaceID, ConnectionID: o.ID, UserID: userID})
	if errors.Is(err, pgx.ErrNoRows) || err == nil && row.Email != m.email {
		return m, nil
	}
	if err != nil {
		return m, err
	}
	m.isKnown = true
	if row.SlackID != nil {
		m.slackID = *row.SlackID
	}
	if row.Conversation != nil {
		m.conversation = *row.Conversation
	}
	return m, nil
}

// find asks Slack about one member, and stores the answer.
func (s *Service) find(ctx context.Context, o opened, m *matched) error {
	if m.email == "" {
		return nil // the account is gone
	}
	id, err := s.slack.find(ctx, o.token, m.email)
	if err != nil {
		return err
	}
	m.slackID, m.conversation, m.isKnown = id, "", true
	return s.saveMatch(ctx, o, *m)
}

func (s *Service) saveMatch(ctx context.Context, o opened, m matched) error {
	return s.db.InWorkspace(ctx, o.WorkspaceID, func(tx pgx.Tx) error {
		row, err := s.Connections.Lock(ctx, tx, o.WorkspaceID, provider)
		if connection.IsNotFound(err) || err == nil && (row.ID != o.ID || row.Version != o.Version) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := store.New(tx).SavePeople(ctx, store.SavePeopleParams{
			WorkspaceID: o.WorkspaceID, ConnectionID: o.ID, UserIds: []uuid.UUID{m.userID}, Emails: []string{m.email}, SlackIds: []string{m.slackID},
		}); err != nil {
			return err
		}
		return s.synced(ctx, tx, row)
	})
}

// findNew looks up somebody who has just joined the workspace.
func (s *Service) findNew(ctx context.Context, workspaceID, userID uuid.UUID) error {
	var o opened
	var m matched
	var works bool
	if err := s.db.InWorkspace(ctx, workspaceID, func(tx pgx.Tx) (err error) {
		if o, works, err = s.open(ctx, tx, workspaceID); err != nil || !works {
			return err
		}
		m, err = s.matchOf(ctx, tx, o, userID)
		return err
	}); err != nil || !works || m.isKnown {
		return err
	}
	err := s.find(ctx, o, &m)
	if v, stored := s.fail(ctx, o, err); v != unrelated {
		return stored // another token comes with a job that looks everyone up
	}
	return err
}
