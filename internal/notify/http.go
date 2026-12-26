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

// Register adds the operations. members is a group from workspace.Service.MemberGroup.
func (s *Service) Register(members huma.API) {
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
