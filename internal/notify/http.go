package notify

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"

	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
)

type updateNotificationInput struct {
	Slug         string    `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Notification uuid.UUID `path:"notification" doc:"The ID of the notification."`
	Body         struct {
		Read         *bool      `json:"read,omitempty" doc:"Whether you have read it. A snoozed one stays unread."`
		Done         *bool      `json:"done,omitempty" doc:"Whether it is finished. That also marks it as read, and takes it out of the inbox."`
		SnoozedUntil *time.Time `json:"snoozed_until,omitempty" doc:"Takes it out of the inbox until then. It comes back as unread."`
	}
}

type readInboxInput struct {
	Slug string `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Body struct {
		Until time.Time `json:"until" doc:"newest_at of the counts that the page shows. What arrived later stays unread."`
	}
}

type subscriptionBody struct {
	Following bool `json:"following" doc:"Whether you are notified of comments and changes of the status. Mentions and assignments arrive anyway."`
}

type subscriptionInput struct {
	Slug string `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Item string `path:"item" maxLength:"200" example:"WEB-12" doc:"The ID of the work item, or its code."`
}

type setSubscriptionInput struct {
	Slug string `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Item string `path:"item" maxLength:"200" example:"WEB-12" doc:"The ID of the work item, or its code."`
	Body subscriptionBody
}

type subscriptionOutput struct {
	Body subscriptionBody
}

type kindSettingsBody struct {
	Kind  string `json:"kind" enum:"mention,assignment,status,comment,due_date,cycle" doc:"The same as the reason of a notification."`
	InApp bool   `json:"in_app" doc:"Whether these arrive in the inbox. Always for mentions."`
	Email *bool  `json:"email,omitempty" doc:"Whether these are sent by email when they stay unread. Missing when the installation sends no email."`
	Slack *bool  `json:"slack,omitempty" doc:"Whether these arrive as a direct message in Slack. Missing when the workspace has not connected Slack."`
}

type emailSettingsBody struct {
	Address string `json:"address" doc:"Where emails go: the address of the account."`
	Enabled bool   `json:"enabled" doc:"Without it, no email is sent, whatever the choices for each kind are."`
}

type slackSettingsBody struct {
	Account string `json:"account" example:"acme.slack.com" doc:"The Slack workspace that the messages come from."`
	Enabled bool   `json:"enabled" doc:"Without it, no message is sent, whatever the choices for each kind are."`
	Paused  bool   `json:"paused" doc:"Slack no longer accepts the connection. No message is sent until an admin connects it again."`
}

type notificationSettingsBody struct {
	Email *emailSettingsBody `json:"email,omitempty" doc:"Missing when the installation sends no email."`
	Slack *slackSettingsBody `json:"slack,omitempty" doc:"Missing when the workspace has not connected Slack."`
	Kinds []kindSettingsBody `json:"kinds" nullable:"false" doc:"In the order in which to show them. Clients ignore kinds that they do not know."`
}

type settingsOutput struct {
	Body notificationSettingsBody
}

type kindChangeBody struct {
	Kind  string `json:"kind" enum:"mention,assignment,status,comment,due_date,cycle"`
	InApp *bool  `json:"in_app,omitempty"`
	Email *bool  `json:"email,omitempty"`
	Slack *bool  `json:"slack,omitempty"`
}

type changeSettingsInput struct {
	Slug string `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Body struct {
		EmailEnabled *bool            `json:"email_enabled,omitempty" doc:"Turns all emails off or on, and leaves the choices for each kind as they are."`
		SlackEnabled *bool            `json:"slack_enabled,omitempty" doc:"The same for direct messages in Slack."`
		Kinds        []kindChangeBody `json:"kinds,omitempty" nullable:"false" maxItems:"20"`
	}
}

type unsubscribeInput struct {
	Body struct {
		Token string `json:"token" doc:"The last part of the link in the email."`
	}
}

type subscriberBody struct {
	Email         string   `json:"email" doc:"Who gets the emails."`
	WorkspaceName string   `json:"workspace_name"`
	WorkspaceSlug string   `json:"workspace_slug"`
	Kinds         []string `json:"kinds" nullable:"false" enum:"mention,assignment,status,comment,due_date,cycle" doc:"What the emails are about. Clients ignore kinds that they do not know."`
	InInbox       bool     `json:"in_inbox" doc:"Whether all of this still arrives in the inbox."`
	Stopped       bool     `json:"stopped" doc:"Whether all of these kinds are turned off for email already. Email as a whole does not count, because it can come back on."`
}

type subscriberOutput struct {
	Body subscriberBody
}

func (s *Service) toSettings(found chosen) *settingsOutput {
	out := &settingsOutput{Body: notificationSettingsBody{Kinds: make([]kindSettingsBody, len(kinds))}}
	if s.SendsEmail {
		out.Body.Email = &emailSettingsBody{Address: found.Address, Enabled: found.Email}
	}
	if found.Slack.Account != "" {
		out.Body.Slack = &slackSettingsBody{Account: found.Slack.Account, Enabled: found.settings.Slack, Paused: !found.Slack.Works}
	}
	for n, kind := range kinds {
		chosen := found.Kinds[kind.Name]
		out.Body.Kinds[n] = kindSettingsBody{Kind: kind.Name, InApp: chosen.InApp}
		if s.SendsEmail {
			out.Body.Kinds[n].Email = &chosen.Email
		}
		if found.Slack.Account != "" {
			out.Body.Kinds[n].Slack = &chosen.Slack
		}
	}
	return out
}

// Register adds the operations. members is a group from workspace.Service.MemberGroup.
func (s *Service) Register(api, members huma.API) {
	s.registerSettings(members)
	s.registerUnsubscribe(api)
	tags := []string{"Inbox"}
	huma.Register(members, huma.Operation{
		OperationID: "update-notification", Method: http.MethodPatch, Path: "/inbox/{notification}", Tags: tags,
		Summary: "Read, finish or snooze a notification", Description: "Send only what changes. A notification that is done comes back with `done` set to false.",
		DefaultStatus: http.StatusNoContent, Errors: []int{http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *updateNotificationInput) (*struct{}, error) {
		return nil, s.change(ctx, httpapi.CurrentActor(ctx), in.Notification, change{Read: in.Body.Read, Done: in.Body.Done, SnoozedUntil: in.Body.SnoozedUntil})
	})

	huma.Register(members, huma.Operation{
		OperationID: "read-inbox", Method: http.MethodPost, Path: "/inbox/read", Tags: tags,
		Summary:       "Mark everything in the inbox as read",
		DefaultStatus: http.StatusNoContent, Errors: []int{http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *readInboxInput) (*struct{}, error) {
		return nil, s.readAll(ctx, httpapi.CurrentActor(ctx), in.Body.Until)
	})

	huma.Register(members, huma.Operation{
		OperationID: "get-subscription", Method: http.MethodGet, Path: "/work-items/{item}/subscription", Tags: tags,
		Summary: "Find out whether you follow a work item", Description: "Whoever creates, gets or comments on a work item follows it, until they choose something else.",
		Errors: []int{http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *subscriptionInput) (*subscriptionOutput, error) {
		following, err := s.follows(ctx, httpapi.CurrentActor(ctx), in.Item)
		return &subscriptionOutput{Body: subscriptionBody{Following: following}}, err
	})

	huma.Register(members, huma.Operation{
		OperationID: "set-subscription", Method: http.MethodPut, Path: "/work-items/{item}/subscription", Tags: tags,
		Summary: "Follow a work item, or stop following it", Description: "The choice stays, also when you comment on the work item or get it later.",
		Errors: []int{http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *setSubscriptionInput) (*subscriptionOutput, error) {
		err := s.follow(ctx, httpapi.CurrentActor(ctx), in.Item, in.Body.Following)
		return &subscriptionOutput{Body: in.Body}, err
	})
}

func (s *Service) registerSettings(members huma.API) {
	tags := []string{"Inbox"}
	huma.Register(members, huma.Operation{
		OperationID: "get-notification-settings", Method: http.MethodGet, Path: "/notification-settings", Tags: tags,
		Summary: "Get what you are notified of", Description: "The settings are yours alone, and count in this workspace.",
	}, func(ctx context.Context, _ *struct {
		Slug string `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	}) (*settingsOutput, error) {
		found, err := s.settings(ctx, httpapi.CurrentActor(ctx))
		if err != nil {
			return nil, err
		}
		return s.toSettings(found), nil
	})

	huma.Register(members, huma.Operation{
		OperationID: "update-notification-settings", Method: http.MethodPatch, Path: "/notification-settings", Tags: tags,
		Summary:     "Choose what you are notified of",
		Description: "Send only what changes. What is off is not made any more; what is in the inbox already stays there.",
		Errors:      []int{http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *changeSettingsInput) (*settingsOutput, error) {
		c := settingsChange{Email: in.Body.EmailEnabled, Slack: in.Body.SlackEnabled}
		for _, kind := range in.Body.Kinds {
			c.Kinds = append(c.Kinds, kindChange(kind))
		}
		found, err := s.changeSettings(ctx, httpapi.CurrentActor(ctx), c)
		if err != nil {
			return nil, err
		}
		return s.toSettings(found), nil
	})
}

func (s *Service) registerUnsubscribe(api huma.API) {
	tags := []string{"Inbox"}
	for _, op := range []struct {
		huma.Operation
		do func(ctx context.Context, token string) (subscriber, error)
	}{
		{huma.Operation{
			OperationID: "look-up-unsubscribe-link", Method: http.MethodPost, Path: "/unsubscribe/lookup", Tags: tags,
			Summary: "See which emails a link would stop", Description: "Needs no account, and changes nothing. A link that this server did not make gets 400.",
			Errors: []int{http.StatusBadRequest, http.StatusUnprocessableEntity},
		}, s.lookUp},
		{huma.Operation{
			OperationID: "unsubscribe", Method: http.MethodPost, Path: "/unsubscribe", Tags: tags,
			Summary: "Stop the emails that a link is about", Description: "Needs no account. A link that this server did not make gets 400. Mail programs send a POST to the link itself instead (RFC 8058).",
			Errors: []int{http.StatusBadRequest, http.StatusUnprocessableEntity},
		}, s.unsubscribe},
	} {
		huma.Register(api, op.Operation, func(ctx context.Context, in *unsubscribeInput) (*subscriberOutput, error) {
			found, err := op.do(ctx, in.Body.Token)
			if err != nil {
				return nil, err
			}
			return &subscriberOutput{Body: subscriberBody(found)}, nil
		})
	}
}
