package workitem

import (
	"bytes"
	"context"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/event"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/workitem/store"
)

const (
	// maxMentions is how many people one comment may mention.
	maxMentions = 50
)

// mention is how a comment names a person. The page shows the name that they have now.
var mention = regexp.MustCompile(`<@([0-9a-fA-F]{8}(?:-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12})>`)

var (
	errComment  = &huma.ErrorDetail{Location: "body.body", Message: "enter a comment"}
	errMention  = &huma.ErrorDetail{Location: "body.body", Message: "mention only people who can see this project"}
	errMentions = &huma.ErrorDetail{Location: "body.body", Message: "mention at most 50 people"}
	errFiles    = &huma.ErrorDetail{Location: "body.attachment_ids", Message: "some of the files are not there any more, so attach them again"}
	errEdited   = httpapi.NewProblem(http.StatusConflict, "version_conflict", "This comment has been changed in the meantime. Look at the latest version and try again.")
)

// Comment is a comment as whoever wrote it sees it.
type Comment struct {
	store.WorkItemComment
	Mentions []uuid.UUID          // in the order of their IDs
	Names    map[uuid.UUID]string // of the mentioned people, the author and whoever uploaded files
	Files    []Attachment
}

// mentioned returns the people in a text, each of them once.
func mentioned(text string) []uuid.UUID {
	people := []uuid.UUID{} // never nil, which would be NULL
	for _, found := range mention.FindAllStringSubmatch(text, -1) {
		if id, err := uuid.Parse(found[1]); err == nil {
			people = append(people, id)
		}
	}
	slices.SortFunc(people, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	return slices.Compact(people)
}

// written brings a text into the form in which it is stored.
func written(text string) (string, []uuid.UUID, error) {
	text = strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
	if text == "" {
		return "", nil, invalid(errComment)
	}
	people := mentioned(text)
	if len(people) > maxMentions {
		return "", nil, invalid(errMentions)
	}
	return text, people, nil
}

// checkMentions returns a 422 unless everyone may see the project. Who the comment mentioned
// before may stay in it, so that it can still be edited after they lost access.
func (s *Service) checkMentions(ctx context.Context, c command, projectID uuid.UUID, people, before []uuid.UUID) error {
	for _, id := range people {
		if slices.Contains(before, id) {
			continue
		}
		person, err := s.projects.WithAccess(ctx, c.tx, authz.Actor{UserID: id, WorkspaceID: c.actor.WorkspaceID, Role: c.roles[id]})
		if err != nil {
			return err
		}
		if !authz.Scope(person, authz.ProjectView).Includes(projectID) {
			return invalid(errMention)
		}
	}
	return nil
}

func (s *Service) viewComment(ctx context.Context, c command, row store.WorkItemComment, mentions []uuid.UUID) (Comment, error) {
	files, err := s.commentFiles(ctx, c, row.ID)
	if err != nil {
		return Comment{}, err
	}
	people := slices.Clone(mentions)
	if row.CreatedBy != nil {
		people = append(people, *row.CreatedBy)
	}
	names, err := s.users.Names(ctx, c.tx, people)
	return Comment{WorkItemComment: row, Mentions: mentions, Names: names, Files: files}, err
}

func commented(c command, t event.Type, changes map[string]event.Change) event.Event {
	return changed(c.actor, c.rows[0].ProjectID, c.rows[0].ID, t, 0, changes)
}

// comment adds a comment to a work item, with files that the actor has uploaded for it.
func (s *Service) comment(ctx context.Context, actor authz.Actor, ref, text string, files []uuid.UUID) (created Comment, err error) {
	text, people, err := written(text)
	if err != nil {
		return created, err
	}
	t := target{Ref: ref}
	err = s.change(ctx, actor, []target{t}, authz.CommentCreate, people, s.projects.Hold, func(c command) error {
		if err := c.open(t); err != nil {
			return err
		}
		item := c.rows[0]
		if err := s.checkMentions(ctx, c, item.ProjectID, people, nil); err != nil {
			return err
		}
		id, err := uuid.NewV7()
		if err != nil {
			return err
		}
		row, err := c.q.CreateComment(ctx, store.CreateCommentParams{ID: id, WorkspaceID: item.WorkspaceID, WorkItemID: item.ID, Body: text, CreatedBy: &c.actor.UserID})
		if err != nil {
			return err
		}
		if err := c.q.SetMentions(ctx, store.SetMentionsParams{WorkspaceID: item.WorkspaceID, CommentID: id, UserIds: people}); err != nil {
			return err
		}
		changes := map[string]event.Change{"comment_id": {New: id}, "mentioned_ids": {New: people}}
		if len(files) > 0 {
			if err := s.takeForComment(ctx, c, id, files); err != nil {
				return err
			}
			changes["attachment_ids"] = event.Change{New: files}
		}
		if created, err = s.viewComment(ctx, c, row, people); err != nil {
			return err
		}
		return s.events.Publish(ctx, c.tx, commented(c, event.CommentCreated, changes))
	})
	return created, err
}

// ownComment runs fn for a comment that the actor wrote. Others get a 403, or a 404 if they may
// not see the work item.
func (s *Service) ownComment(ctx context.Context, actor authz.Actor, id uuid.UUID, people []uuid.UUID, fn func(c command, stored store.WorkItemComment, mentions []uuid.UUID) error) error {
	return s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		q := store.New(tx)
		found, err := q.GetComment(ctx, store.GetCommentParams{WorkspaceID: actor.WorkspaceID, ID: id})
		if err != nil {
			return orNotFound(err)
		}
		t := target{Ref: found.WorkItemID.String()}
		return s.changeIn(ctx, tx, actor, []target{t}, authz.ProjectView, people, s.projects.Hold, func(c command) error {
			if err := c.open(t); err != nil {
				return err
			}
			where := authz.Resource{WorkspaceID: actor.WorkspaceID, ProjectID: c.rows[0].ProjectID}
			if found.CreatedBy != nil {
				where.CreatorID = *found.CreatedBy
			}
			if !authz.Can(c.actor, authz.CommentEdit, where) {
				return httpapi.Forbidden()
			}
			// Comments change with their work item locked, so this one stays as it is from here on.
			stored, err := q.GetComment(ctx, store.GetCommentParams{WorkspaceID: actor.WorkspaceID, ID: id})
			if err != nil {
				return orNotFound(err)
			}
			mentions, err := q.ListMentions(ctx, store.ListMentionsParams{WorkspaceID: actor.WorkspaceID, CommentID: id})
			if err != nil {
				return err
			}
			return fn(c, stored, mentions)
		})
	})
}

func (s *Service) editComment(ctx context.Context, actor authz.Actor, id uuid.UUID, version int32, text string) (edited Comment, err error) {
	text, people, err := written(text)
	if err != nil {
		return edited, err
	}
	err = s.ownComment(ctx, actor, id, people, func(c command, stored store.WorkItemComment, before []uuid.UUID) error {
		if text == stored.Body {
			edited, err = s.viewComment(ctx, c, stored, before)
			return err
		}
		if version != stored.Version {
			current, err := s.viewComment(ctx, c, stored, before)
			if err != nil {
				return err
			}
			problem := *errEdited
			problem.Current = toCommentBody(current)
			return &problem
		}
		if err := s.checkMentions(ctx, c, c.rows[0].ProjectID, people, before); err != nil {
			return err
		}
		row, err := c.q.UpdateComment(ctx, store.UpdateCommentParams{WorkspaceID: stored.WorkspaceID, ID: id, Body: text})
		if err != nil {
			return err
		}
		if err := c.q.SetMentions(ctx, store.SetMentionsParams{WorkspaceID: stored.WorkspaceID, CommentID: id, UserIds: people}); err != nil {
			return err
		}
		if edited, err = s.viewComment(ctx, c, row, people); err != nil {
			return err
		}
		return s.events.Publish(ctx, c.tx, commented(c, event.CommentUpdated, map[string]event.Change{"comment_id": {Old: id, New: id}, "mentioned_ids": {Old: before, New: people}}))
	})
	return edited, err
}

// deleteComment removes the text, its mentions and its files for good. The history only says that there was one.
func (s *Service) deleteComment(ctx context.Context, actor authz.Actor, id uuid.UUID) error {
	return s.ownComment(ctx, actor, id, nil, func(c command, stored store.WorkItemComment, _ []uuid.UUID) error {
		files, err := c.q.ListCommentFiles(ctx, store.ListCommentFilesParams{WorkspaceID: stored.WorkspaceID, CommentID: &id})
		if err != nil {
			return err
		}
		if err := c.q.DeleteComment(ctx, store.DeleteCommentParams{WorkspaceID: stored.WorkspaceID, ID: id}); err != nil {
			return err
		}
		if err := s.files.Release(ctx, c.tx, stored.WorkspaceID, files...); err != nil {
			return err
		}
		return s.events.Publish(ctx, c.tx, commented(c, event.CommentDeleted, map[string]event.Change{"comment_id": {Old: id}}))
	})
}

// The activity in readmodel answers with the same fields.
type commentBody struct {
	ID          uuid.UUID        `json:"id"`
	Body        string           `json:"body" doc:"Plain text. <@ID of a person> stands for someone in mentions."`
	Mentions    []itemPersonBody `json:"mentions" nullable:"false" doc:"The people in the text, with the names that they have now."`
	Attachments []attachmentBody `json:"attachments" nullable:"false"`
	Author      *itemPersonBody  `json:"author,omitempty" doc:"Missing when the account is gone."`
	CanEdit     bool             `json:"can_edit" doc:"Whether the signed-in user may change and delete it."`
	Version     int32            `json:"version" doc:"Send it along when you change the comment."`
	CreatedAt   time.Time        `json:"created_at"`
	EditedAt    *time.Time       `json:"edited_at,omitempty" doc:"Missing when it is as it was sent."`
}

func toCommentBody(c Comment) commentBody {
	body := commentBody{
		ID: c.ID, Body: c.Body, Mentions: make([]itemPersonBody, len(c.Mentions)), CanEdit: true, Version: c.Version, CreatedAt: c.CreatedAt.UTC(),
		Attachments: toAttachmentBodies(c.Files),
	}
	for n, id := range c.Mentions {
		body.Mentions[n] = itemPersonBody{UserID: id, Name: c.Names[id]}
	}
	if c.CreatedBy != nil {
		body.Author = &itemPersonBody{UserID: *c.CreatedBy, Name: c.Names[*c.CreatedBy]}
	}
	if c.EditedAt != nil {
		at := c.EditedAt.UTC()
		body.EditedAt = &at
	}
	return body
}

// CommentText is what people write in a comment.
type CommentText struct {
	Body string `json:"body" minLength:"1" maxLength:"10000" pattern:"^[\\n\\r\\t\\P{Cc}]*$" patternDescription:"text" doc:"Plain text. Write <@ID of a person> to mention someone who can see the project."`
}

type createCommentInput struct {
	Slug string `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Item string `path:"item" maxLength:"200" example:"WEB-12" doc:"The ID of the work item, or its code."`
	Body struct {
		CommentText
		AttachmentIDs []uuid.UUID `json:"attachment_ids,omitempty" nullable:"false" maxItems:"20" uniqueItems:"true" doc:"Files that the signed-in user has uploaded for this work item with draft=true. Upload them again when the answer is 422."`
	}
}

type updateCommentInput struct {
	Slug    string    `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Comment uuid.UUID `path:"comment"`
	Body    struct {
		Version int32 `json:"version" doc:"The version that the change is based on."`
		CommentText
	}
}

type oneCommentInput struct {
	Slug    string    `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Comment uuid.UUID `path:"comment"`
}

type commentOutput struct {
	Body commentBody
}

func (s *Service) registerComments(members huma.API) {
	tags := []string{"Comments"}
	huma.Register(members, huma.Operation{
		OperationID: "create-comment", Method: http.MethodPost, Path: "/work-items/{item}/comments", Tags: tags,
		Summary: "Comment on a work item", Description: "For everyone who sees the project.",
		DefaultStatus: http.StatusCreated, Errors: []int{http.StatusForbidden, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *createCommentInput) (*commentOutput, error) {
		comment, err := s.comment(ctx, httpapi.CurrentActor(ctx), in.Item, in.Body.Body, in.Body.AttachmentIDs)
		if err != nil {
			return nil, err
		}
		return &commentOutput{Body: toCommentBody(comment)}, nil
	})

	huma.Register(members, huma.Operation{
		OperationID: "update-comment", Method: http.MethodPatch, Path: "/comments/{comment}", Tags: tags,
		Summary: "Change a comment",
		Description: "Only for whoever wrote it. If it has been changed since `version`, the answer is 409 with the code `version_conflict`, " +
			"and `current` is the comment as it is now.",
		Errors: []int{http.StatusForbidden, http.StatusConflict, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *updateCommentInput) (*commentOutput, error) {
		comment, err := s.editComment(ctx, httpapi.CurrentActor(ctx), in.Comment, in.Body.Version, in.Body.Body)
		if err != nil {
			return nil, err
		}
		return &commentOutput{Body: toCommentBody(comment)}, nil
	})

	huma.Register(members, huma.Operation{
		OperationID: "delete-comment", Method: http.MethodDelete, Path: "/comments/{comment}", Tags: tags,
		Summary: "Delete a comment", Description: "Only for whoever wrote it. Its text and its files are gone for good.",
		DefaultStatus: http.StatusNoContent, Errors: []int{http.StatusForbidden, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *oneCommentInput) (*struct{}, error) {
		return nil, s.deleteComment(ctx, httpapi.CurrentActor(ctx), in.Comment)
	})
}
