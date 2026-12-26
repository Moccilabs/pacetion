package notify

import (
	"context"
	"fmt"
	"slices"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/notify/store"
	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/event"
)

// Where notifications arrive.
const (
	inAppChannel = "in_app"
	emailChannel = "email"
	slackChannel = "slack"
)

// allKinds stands for a channel as a whole. Turning it off leaves the choices for each kind alone.
const allKinds = "all"

// channels says for one kind where somebody wants it.
type channels struct{ InApp, Email, Slack bool }

// kinds are the kinds of notifications that people can choose about, in the order of the page, with
// what applies until they do. A new one also needs its place in the CHECKs of notifications.reason,
// email_reason and slack_reason. A direct message interrupts, so only what is meant for one person
// starts with it.
var kinds = []struct {
	Name    string
	Default channels
}{
	{mention, channels{InApp: true, Email: true, Slack: true}},
	{assignment, channels{InApp: true, Email: true, Slack: true}},
	{status, channels{InApp: true}},
	{comment, channels{InApp: true}},
	{dueDate, channels{InApp: true, Email: true}},
	{cycleEnds, channels{InApp: true, Email: true}},
}

// alwaysInApp is the kind that nobody can keep out of their inbox.
const alwaysInApp = mention

// settings are the choices of one person in one workspace.
type settings struct {
	Email, Slack bool // whether they want anything there
	Kinds        map[string]channels
}

// of returns where a notification of a kind goes.
func (s settings) of(kind string) channels {
	c := s.Kinds[kind]
	c.Email = c.Email && s.Email
	c.Slack = c.Slack && s.Slack
	return c
}

// delivery is the reason that a notification has in each channel, or "" where it does not go.
type delivery struct{ InApp, Email, Slack string }

// choose returns, for each channel, the first of these reasons whose kind is on there.
func (s settings) choose(reasons []string) (d delivery) {
	for _, reason := range reasons {
		wanted := s.of(reason)
		if d.InApp == "" && wanted.InApp {
			d.InApp = reason
		}
		if d.Email == "" && wanted.Email {
			d.Email = reason
		}
		if d.Slack == "" && wanted.Slack {
			d.Slack = reason
		}
	}
	return d
}

// emailed returns the kinds that this person wants emails about.
func (s settings) emailed() []string {
	names := []string{}
	for _, kind := range kinds {
		if s.of(kind.Name).Email {
			names = append(names, kind.Name)
		}
	}
	return names
}

// loadSettings returns the settings of each of these people.
func loadSettings(ctx context.Context, q *store.Queries, workspaceID uuid.UUID, userIDs ...uuid.UUID) (map[uuid.UUID]settings, error) {
	rows, err := q.ListSettings(ctx, store.ListSettingsParams{WorkspaceID: workspaceID, UserIds: userIDs})
	if err != nil {
		return nil, err
	}
	found := make(map[uuid.UUID]settings, len(userIDs))
	for _, id := range userIDs {
		s := settings{Email: true, Slack: true, Kinds: make(map[string]channels, len(kinds))}
		for _, kind := range kinds {
			s.Kinds[kind.Name] = kind.Default
		}
		found[id] = s
	}
	for _, row := range rows {
		s := found[row.UserID]
		c, known := s.Kinds[row.Kind]
		switch {
		case row.Kind == allKinds && row.Channel == emailChannel:
			s.Email = row.Enabled
		case row.Kind == allKinds && row.Channel == slackChannel:
			s.Slack = row.Enabled
		case known && row.Channel == inAppChannel:
			c.InApp = row.Enabled
		case known && row.Channel == emailChannel:
			c.Email = row.Enabled
		case known && row.Channel == slackChannel:
			c.Slack = row.Enabled
		}
		if known {
			s.Kinds[row.Kind] = c
		}
		found[row.UserID] = s
	}
	return found, nil
}

// kindChange is what somebody chooses for one kind. What is nil stays as it is.
type kindChange struct {
	Kind                string
	InApp, Email, Slack *bool
}

// settingsChange is what somebody chooses at once.
type settingsChange struct {
	Email, Slack *bool // the whole channel
	Kinds        []kindChange
}

const (
	noEmailHere = "this installation sends no email"
	noSlackHere = "this workspace has not connected Slack"
)

// problems says what is wrong with a change. Every choice is a value of its own that only its owner
// changes, so there is no version to compare: nobody can overwrite something they have not seen.
func (c settingsChange) problems(sendsEmail, hasSlack bool) (problems []error) {
	changes := c.Email != nil || c.Slack != nil
	if c.Email != nil && !sendsEmail {
		problems = append(problems, &huma.ErrorDetail{Location: "body.email_enabled", Message: noEmailHere})
	}
	if c.Slack != nil && !hasSlack {
		problems = append(problems, &huma.ErrorDetail{Location: "body.slack_enabled", Message: noSlackHere})
	}
	for n, kind := range c.Kinds {
		changes = changes || kind.InApp != nil || kind.Email != nil || kind.Slack != nil
		if kind.Kind == alwaysInApp && kind.InApp != nil && !*kind.InApp {
			problems = append(problems, &huma.ErrorDetail{Location: fmt.Sprintf("body.kinds[%d].in_app", n), Message: "mentions always show in your inbox"})
		}
		if kind.Email != nil && !sendsEmail {
			problems = append(problems, &huma.ErrorDetail{Location: fmt.Sprintf("body.kinds[%d].email", n), Message: noEmailHere})
		}
		if kind.Slack != nil && !hasSlack {
			problems = append(problems, &huma.ErrorDetail{Location: fmt.Sprintf("body.kinds[%d].slack", n), Message: noSlackHere})
		}
	}
	if !changes {
		problems = append(problems, errNothing)
	}
	return problems
}

// chosen is what the page shows: the choices of one person, and where the channels lead.
type chosen struct {
	settings
	Address string
	Slack   SlackConnection
}

func (s *Service) settings(ctx context.Context, actor authz.Actor) (found chosen, err error) {
	err = s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) (err error) {
		found, err = s.readSettings(ctx, tx, actor)
		return err
	})
	return found, err
}

func (s *Service) readSettings(ctx context.Context, tx pgx.Tx, actor authz.Actor) (found chosen, err error) {
	all, err := loadSettings(ctx, store.New(tx), actor.WorkspaceID, actor.UserID)
	if err != nil {
		return found, err
	}
	found.settings = all[actor.UserID]
	if found.Address, _, err = s.Users.Contact(ctx, tx, actor.UserID); err != nil {
		return found, err
	}
	found.Slack, err = s.Slack.Slack(ctx, tx, actor.WorkspaceID)
	return found, err
}

func (s *Service) changeSettings(ctx context.Context, actor authz.Actor, c settingsChange) (changed chosen, err error) {
	err = s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		connected, err := s.Slack.Slack(ctx, tx, actor.WorkspaceID)
		if err != nil {
			return err
		}
		if problems := c.problems(s.SendsEmail, connected.Account != ""); len(problems) > 0 {
			return invalid(problems...)
		}
		if err := saveSettings(ctx, tx, actor.WorkspaceID, actor.UserID, c); err != nil {
			return err
		}
		changed, err = s.readSettings(ctx, tx, actor)
		return err
	})
	return changed, err
}

// saveSettings stores choices, and tells the other open pages of this person.
func saveSettings(ctx context.Context, tx pgx.Tx, workspaceID, userID uuid.UUID, c settingsChange) error {
	q := store.New(tx)
	save := func(kind, channel string, enabled *bool) error {
		if enabled == nil {
			return nil
		}
		return q.SaveSetting(ctx, store.SaveSettingParams{WorkspaceID: workspaceID, UserID: userID, Kind: kind, Channel: channel, Enabled: *enabled})
	}
	if err := save(allKinds, emailChannel, c.Email); err != nil {
		return err
	}
	if err := save(allKinds, slackChannel, c.Slack); err != nil {
		return err
	}
	// Always in the same order, so that two changes never wait for each other.
	for _, kind := range slices.SortedStableFunc(slices.Values(c.Kinds), func(a, b kindChange) int { return kindOrder(a.Kind) - kindOrder(b.Kind) }) {
		if err := save(kind.Kind, inAppChannel, kind.InApp); err != nil {
			return err
		}
		if err := save(kind.Kind, emailChannel, kind.Email); err != nil {
			return err
		}
		if err := save(kind.Kind, slackChannel, kind.Slack); err != nil {
			return err
		}
	}
	return event.AnnounceInboxChanged(ctx, tx, workspaceID, userID)
}

// kindOrder is the place of a kind on the page, or -1.
func kindOrder(name string) int {
	for n, kind := range kinds {
		if kind.Name == name {
			return n
		}
	}
	return -1
}
