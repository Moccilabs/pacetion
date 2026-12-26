package readmodel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/readmodel/store"
)

// maxExcerpt is how many characters of a comment the inbox shows at most.
const maxExcerpt = 200

// What has become of the work item, the cycle or the page of a notification.
const (
	stateOpen     = "open"
	stateArchived = "archived"
	stateDeleted  = "deleted"
)

type listInboxInput struct {
	Slug   string `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Tab    string `query:"tab" enum:"all,mentions,assigned,unread" default:"all"`
	Cursor string `query:"cursor" maxLength:"200" doc:"next_cursor of the previous page."`
	Limit  int    `query:"limit" minimum:"1" maximum:"100" default:"50"`
}

type notifiedItemBody struct {
	ID       uuid.UUID     `json:"id"`
	Code     string        `json:"code" example:"WEB-12" doc:"Empty when it is not known any more."`
	Title    string        `json:"title" doc:"Empty when it is deleted."`
	State    string        `json:"state" enum:"open,archived,deleted" doc:"An archived work item can be restored, a deleted one is gone for good."`
	Priority string        `json:"priority,omitempty" enum:"none,low,medium,high,urgent"`
	DueDate  *httpapi.Date `json:"due_date,omitempty"`
}

type notifiedCycleBody struct {
	ID        uuid.UUID `json:"id"`
	Name      string    `json:"name" doc:"Empty when it is not known any more."`
	State     string    `json:"state" enum:"open,completed,deleted"`
	Project   string    `json:"project" example:"WEB" doc:"The identifier of its project."`
	OpenCount int       `json:"open_count" doc:"How many work items you still have to complete in it."`
}

type notifiedPageBody struct {
	ID      uuid.UUID `json:"id"`
	Title   string    `json:"title" doc:"Empty when it has none, or when it is not known any more."`
	State   string    `json:"state" enum:"open,archived,deleted" doc:"An archived page can be restored, a deleted one is gone for good."`
	Project string    `json:"project" example:"WEB" doc:"The identifier of its project."`
}

type notifiedCommentBody struct {
	ID      uuid.UUID `json:"id"`
	Excerpt string    `json:"excerpt" doc:"How the comment begins, on one line and with the names of the people in it."`
}

type notifiedStatusBody struct {
	From      string `json:"from" doc:"The name of the status before."`
	To        string `json:"to" doc:"The name of the status after. The same as before when somebody changed it back."`
	Completed bool   `json:"completed" doc:"Whether the work item was completed."`
}

type notificationBody struct {
	ID            uuid.UUID            `json:"id"`
	Reason        string               `json:"reason" enum:"mention,assignment,comment,status,due_date,cycle" doc:"The most important reason for it. due_date is a reminder on the day before, and so is cycle, before the last day of a cycle."`
	At            time.Time            `json:"at" doc:"When it arrived, or came back after a snooze."`
	Actor         *personBody          `json:"actor,omitempty" doc:"Who did it. Missing when the account is gone, or when the system did it."`
	Integration   string               `json:"integration,omitempty" enum:"github" doc:"The service that did it, when no person did."`
	WorkItem      *notifiedItemBody    `json:"work_item,omitempty" doc:"Missing for the reason cycle, and for the reason mention when there is a page."`
	Cycle         *notifiedCycleBody   `json:"cycle,omitempty" doc:"Only for the reason cycle."`
	Page          *notifiedPageBody    `json:"page,omitempty" doc:"The page that somebody is mentioned in, for the reason mention."`
	Comment       *notifiedCommentBody `json:"comment,omitempty" doc:"For the reasons mention and comment. Missing when the comment is deleted, for a page, and with in_description."`
	InDescription bool                 `json:"in_description,omitempty" doc:"For the reason mention: whether it is in the description of the work item, and not in a comment."`
	Status        *notifiedStatusBody  `json:"status,omitempty" doc:"For the reason status. Missing when the work item is deleted."`
	DueDate       *httpapi.Date        `json:"due_date,omitempty" doc:"For the reason due_date: the date that it reminds of. The work item may have another one now. For the reason cycle: the last day of the cycle."`
	Read          bool                 `json:"read"`
	Done          bool                 `json:"done"`
	SnoozedUntil  *time.Time           `json:"snoozed_until,omitempty" doc:"Set while it is not in the inbox because of a snooze."`
}

type inboxBody struct {
	Items      []notificationBody `json:"items" nullable:"false"`
	NextCursor string             `json:"next_cursor,omitempty" doc:"Missing on the last page."`
}

type inboxOutput struct {
	Body inboxBody
}

type inboxCountsBody struct {
	All      int        `json:"all"`
	Mentions int        `json:"mentions"`
	Assigned int        `json:"assigned"`
	Unread   int        `json:"unread"`
	NewestAt *time.Time `json:"newest_at,omitempty" doc:"When the latest one arrived. Send it along to mark everything up to it as read."`
}

type inboxCountsOutput struct {
	Body inboxCountsBody
}

type getNotificationInput struct {
	Slug         string    `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Notification uuid.UUID `path:"notification" doc:"The ID of the notification."`
}

type notificationOutput struct {
	Body notificationBody
}

func (s *Service) registerInbox(members huma.API) {
	tags := []string{"Inbox"}
	huma.Register(members, huma.Operation{
		OperationID: "list-inbox", Method: http.MethodGet, Path: "/inbox", Tags: tags,
		Summary: "List your notifications",
		Description: "The latest first, without those that are done or snoozed. Those of projects that you may no longer see are missing, and come back when you " +
			"see the project again.",
		Errors: []int{http.StatusBadRequest, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *listInboxInput) (*inboxOutput, error) {
		body, err := s.listInbox(ctx, httpapi.CurrentActor(ctx), in)
		return &inboxOutput{Body: body}, err
	})

	huma.Register(members, huma.Operation{
		OperationID: "count-inbox", Method: http.MethodGet, Path: "/inbox/counts", Tags: tags,
		Summary: "Count your notifications", Description: "How many each tab of list-inbox has.",
	}, func(ctx context.Context, _ *struct {
		Slug string `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	}) (*inboxCountsOutput, error) {
		body, err := s.countInbox(ctx, httpapi.CurrentActor(ctx))
		return &inboxCountsOutput{Body: body}, err
	})

	huma.Register(members, huma.Operation{
		OperationID: "get-notification", Method: http.MethodGet, Path: "/inbox/{notification}", Tags: tags,
		Summary: "Get one of your notifications", Description: "Also one that is done or snoozed. It does not mark it as read.",
		Errors: []int{http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *getNotificationInput) (*notificationOutput, error) {
		body, err := s.notification(ctx, httpapi.CurrentActor(ctx), in.Notification)
		return &notificationOutput{Body: body}, err
	})
}

func (s *Service) listInbox(ctx context.Context, actor authz.Actor, in *listInboxInput) (body inboxBody, err error) {
	sort := "inbox" + in.Tab
	before, err := parsePosition(in.Cursor, sort)
	if err != nil {
		return body, err
	}
	scope := authz.Scope(actor, authz.ProjectView)
	err = s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		q := store.New(tx)
		rows, err := q.ListNotifications(ctx, store.ListNotificationsParams{
			WorkspaceID: actor.WorkspaceID, UserID: actor.UserID, AllProjects: scope.All, Projects: filled(scope.Projects), Tab: in.Tab,
			Only: []uuid.UUID{}, HasCursor: in.Cursor != "", BeforeTime: time.UnixMicro(before.Number), BeforeID: before.ID, MaxRows: int32(in.Limit + 1),
		})
		if err != nil {
			return err
		}
		if len(rows) > in.Limit {
			rows = rows[:in.Limit]
			last := rows[in.Limit-1]
			if body.NextCursor, err = (position{Sort: sort, Number: last.ShownAt.UnixMicro(), ID: last.ID}).cursor(); err != nil {
				return err
			}
		}
		body.Items, err = toNotifications(ctx, q, actor, rows)
		return err
	})
	return body, err
}

func (s *Service) countInbox(ctx context.Context, actor authz.Actor) (body inboxCountsBody, err error) {
	scope := authz.Scope(actor, authz.ProjectView)
	err = s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		row, err := store.New(tx).CountNotifications(ctx, store.CountNotificationsParams{
			WorkspaceID: actor.WorkspaceID, UserID: actor.UserID, AllProjects: scope.All, Projects: filled(scope.Projects),
		})
		body = inboxCountsBody{All: int(row.Everything), Mentions: int(row.Mentions), Assigned: int(row.Assigned), Unread: int(row.Unread)}
		if row.Everything > 0 {
			at := row.NewestAt.UTC()
			body.NewestAt = &at
		}
		return err
	})
	return body, err
}

func (s *Service) notification(ctx context.Context, actor authz.Actor, id uuid.UUID) (body notificationBody, err error) {
	scope := authz.Scope(actor, authz.ProjectView)
	err = s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		q := store.New(tx)
		rows, err := q.ListNotifications(ctx, store.ListNotificationsParams{
			WorkspaceID: actor.WorkspaceID, UserID: actor.UserID, AllProjects: scope.All, Projects: filled(scope.Projects), Only: []uuid.UUID{id}, MaxRows: 1,
		})
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			return httpapi.NotFound()
		}
		found, err := toNotifications(ctx, q, actor, rows)
		if err != nil {
			return err
		}
		body = found[0]
		return nil
	})
	return body, err
}

func toNotifications(ctx context.Context, q *store.Queries, actor authz.Actor, rows []store.ListNotificationsRow) ([]notificationBody, error) {
	comments := []uuid.UUID{}
	for _, row := range rows {
		if row.CommentID != nil {
			comments = append(comments, *row.CommentID)
		}
	}
	mentioned, err := q.ListCommentMentions(ctx, store.ListCommentMentionsParams{WorkspaceID: actor.WorkspaceID, CommentIds: comments})
	if err != nil {
		return nil, err
	}
	names := make(map[string]string, len(mentioned))
	for _, person := range mentioned {
		names[person.UserID.String()] = person.Name
	}
	bodies := make([]notificationBody, len(rows))
	for n, row := range rows {
		body := notificationBody{
			ID: row.ID, Reason: row.Reason, At: row.ShownAt.UTC(), WorkItem: toNotifiedItem(row), Cycle: toNotifiedCycle(row), Page: toNotifiedPage(row), DueDate: httpapi.NewDate(row.RemindsOf), Read: row.ReadAt != nil, Done: row.DoneAt != nil,
			Integration: row.Integration,
		}
		if row.SnoozedUntil != nil && row.SnoozedUntil.After(time.Now()) {
			until := row.SnoozedUntil.UTC()
			body.SnoozedUntil = &until
		}
		if row.ActorID != nil {
			body.Actor = &personBody{UserID: *row.ActorID, Name: row.ActorName}
		}
		if body.WorkItem != nil && body.WorkItem.State != stateDeleted {
			body.InDescription = row.InDescription
			if row.CommentID != nil {
				body.Comment = &notifiedCommentBody{ID: *row.CommentID, Excerpt: excerpt(row.Comment, names)}
			}
			if body.Status, err = toNotifiedStatus(row); err != nil {
				return nil, err
			}
		}
		bodies[n] = body
	}
	return bodies, nil
}

func toNotifiedCycle(row store.ListNotificationsRow) *notifiedCycleBody {
	if row.CycleID == nil {
		return nil
	}
	cycle := &notifiedCycleBody{ID: *row.CycleID, Name: row.OldCode, Project: row.Identifier, State: stateDeleted}
	if row.CycleName == nil {
		return cycle
	}
	cycle.Name, cycle.State, cycle.OpenCount = *row.CycleName, stateOpen, int(row.OpenCount)
	if row.CycleCompleted {
		cycle.State = "completed"
	}
	return cycle
}

func toNotifiedPage(row store.ListNotificationsRow) *notifiedPageBody {
	if row.PageID == nil {
		return nil
	}
	page := &notifiedPageBody{ID: *row.PageID, Project: row.Identifier, State: stateDeleted}
	if row.PageTitle == nil || row.PageArchivedAt != nil && time.Since(*row.PageArchivedAt) > retention {
		return page // the next daily job deletes it, and until then nobody sees it
	}
	page.Title, page.State = *row.PageTitle, stateOpen
	if row.PageArchivedAt != nil {
		page.State = stateArchived
	}
	return page
}

func toNotifiedItem(row store.ListNotificationsRow) *notifiedItemBody {
	if row.WorkItemID == nil {
		return nil
	}
	item := &notifiedItemBody{ID: *row.WorkItemID, Code: row.OldCode, State: stateDeleted}
	if row.Number == nil {
		return item
	}
	item.Code = code(row.Identifier, *row.Number)
	if row.ArchivedAt != nil && time.Since(*row.ArchivedAt) > retention {
		return item // the next daily job deletes it, and until then nobody sees it
	}
	item.Title, item.Priority, item.DueDate, item.State = *row.Title, *row.Priority, httpapi.NewDate(row.DueDate), stateOpen
	if row.ArchivedAt != nil {
		item.State = stateArchived
	}
	return item
}

// toNotifiedStatus names the statuses before the first and after the last change that a
// notification stands for.
func toNotifiedStatus(row store.ListNotificationsRow) (*notifiedStatusBody, error) {
	var first, last map[string]storedChange
	if err := errors.Join(json.Unmarshal(row.FirstChanges, &first), json.Unmarshal(row.LastChanges, &last)); err != nil {
		return nil, fmt.Errorf("read the changes for notification %s: %w", row.ID, err)
	}
	from, to := texts(first["status_id"].OldName), texts(last["status_id"].NewName)
	if len(from) == 0 || len(to) == 0 {
		return nil, nil
	}
	return &notifiedStatusBody{From: from[0], To: to[0], Completed: row.Completed}, nil
}

// excerpt returns the beginning of a comment on one line.
func excerpt(text string, names map[string]string) string {
	text = strings.Join(strings.Fields(withNames(text, names)), " ")
	if runes := []rune(text); len(runes) > maxExcerpt {
		text = strings.TrimSpace(string(runes[:maxExcerpt-1])) + "…"
	}
	return text
}
