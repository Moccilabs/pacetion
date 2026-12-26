package readmodel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/event"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/readmodel/store"
)

// codePattern splits a code such as WEB-12, like the one in the module workitem.
var codePattern = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9]{1,5})-([1-9][0-9]{0,8})$`)

func code(identifier string, number int32) string { return fmt.Sprintf("%s-%d", identifier, number) }

// findWorkItem returns the work item that ref stands for: an ID, or a code with any identifier
// that its project has or had. One that does not exist and one that is hidden from the actor
// give the same answer (INV-1).
func findWorkItem(ctx context.Context, q *store.Queries, actor authz.Actor, ref string) (store.FindWorkItemRow, error) {
	scope := authz.Scope(actor, authz.ProjectView)
	params := store.FindWorkItemParams{WorkspaceID: actor.WorkspaceID, AllProjects: scope.All, Projects: filled(scope.Projects)}
	if parts := codePattern.FindStringSubmatch(ref); parts != nil {
		number, err := strconv.ParseInt(parts[2], 10, 32)
		if err != nil {
			return store.FindWorkItemRow{}, err
		}
		params.Identifier, params.Number = parts[1], int32(number)
	} else {
		id, err := uuid.Parse(ref)
		if err != nil {
			return store.FindWorkItemRow{}, httpapi.NotFound()
		}
		params.ID = &id
	}
	row, err := q.FindWorkItem(ctx, params)
	if errors.Is(err, pgx.ErrNoRows) {
		return row, httpapi.NotFound()
	}
	return row, err
}

// WorkItemPath says which work item a request is about.
type WorkItemPath struct {
	Slug string `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Item string `path:"item" maxLength:"200" example:"WEB-12" doc:"The ID of the work item, or its code."`
}

type itemProjectBody struct {
	ID         uuid.UUID `json:"id"`
	Identifier string    `json:"identifier" example:"WEB"`
	Name       string    `json:"name"`
}

type workItemRefBody struct {
	ID         uuid.UUID `json:"id"`
	Code       string    `json:"code" example:"API-3"`
	Title      string    `json:"title"`
	StatusName string    `json:"status_name"`
	// The same values as in the statuses of a project.
	StatusColor    string `json:"status_color" enum:"chart-1,chart-2,chart-3,chart-5,destructive,muted-foreground"`
	StatusCategory string `json:"status_category" enum:"open,in_progress,done"`
}

type workItemDetailsBody struct {
	WorkItem   ListedWorkItemBody `json:"work_item"`
	Project    itemProjectBody    `json:"project"`
	Parent     *workItemRefBody   `json:"parent,omitempty" doc:"The work item that this one is a sub-task of. Missing while that one is archived."`
	ArchivedAt *time.Time         `json:"archived_at,omitempty" doc:"Set while it is archived. Then nobody can change it, and those who may archive it can restore it."`
}

type workItemDetailsOutput struct {
	Body workItemDetailsBody
}

type listLinksInput struct {
	WorkItemPath
	Cursor string `query:"cursor" maxLength:"100" doc:"next_cursor of the previous page."`
	Limit  int    `query:"limit" minimum:"1" maximum:"100" default:"50"`
}

type workItemRefsBody struct {
	Items      []workItemRefBody `json:"items" nullable:"false"`
	NextCursor string            `json:"next_cursor,omitempty" doc:"Missing on the last page."`
}

type workItemRefsOutput struct {
	Body workItemRefsBody
}

type searchWorkItemsInput struct {
	Slug   string `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Search string `query:"search" required:"true" minLength:"1" maxLength:"255" pattern:"^[^\\p{Cc}]*$" patternDescription:"text on one line" doc:"Part of a title, or the beginning of a code."`
	// Only for narrowing down: the actor's scope decides what is found.
	Project string `query:"project" format:"uuid" doc:"The ID of a project, for only its work items."`
	Limit   int    `query:"limit" minimum:"1" maximum:"50" default:"10"`
}

type foundWorkItemsOutput struct {
	Body struct {
		Items []workItemRefBody `json:"items" nullable:"false"`
	}
}

type neighborsInput struct {
	WorkItemPath
	WorkItemFilters
	GroupBy string `query:"group_by" enum:"status,priority,assignee,cycle,none" default:"status"`
	Sort    string `query:"sort" enum:"due_date,priority,created,updated,manual" default:"due_date"`
}

type neighborsBody struct {
	Position int    `json:"position,omitempty" doc:"Its place in the list, beginning with 1. Missing when the filters leave it out."`
	Total    int    `json:"total" doc:"How many work items the list has."`
	Previous string `json:"previous,omitempty" example:"WEB-11" doc:"The code of the one before. Missing for the first."`
	Next     string `json:"next,omitempty" example:"WEB-13" doc:"The code of the one after. Missing for the last."`
}

type neighborsOutput struct {
	Body neighborsBody
}

func (s *Service) registerDetails(members huma.API) {
	tags := []string{"Work items"}
	huma.Register(members, huma.Operation{
		OperationID: "get-work-item-details", Method: http.MethodGet, Path: "/work-items/{item}/details", Tags: tags,
		Summary:     "Get what the page of a work item shows",
		Description: "Also for an archived work item, as long as it can be restored. Its description is a document of its own; sub-tasks, links and activity are lists of their own.",
		Errors:      []int{http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *WorkItemPath) (*workItemDetailsOutput, error) {
		body, err := s.workItemDetails(ctx, httpapi.CurrentActor(ctx), in.Item)
		return &workItemDetailsOutput{Body: body}, err
	})

	huma.Register(members, huma.Operation{
		OperationID: "list-work-item-links", Method: http.MethodGet, Path: "/work-items/{item}/links", Tags: tags,
		Summary: "List the work items that one is linked to", Description: "Only those that the signed-in user may see.",
		Errors: []int{http.StatusBadRequest, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *listLinksInput) (*workItemRefsOutput, error) {
		body, err := s.listLinks(ctx, httpapi.CurrentActor(ctx), in)
		return &workItemRefsOutput{Body: body}, err
	})

	huma.Register(members, huma.Operation{
		OperationID: "search-work-items", Method: http.MethodGet, Path: "/work-items/search", Tags: tags,
		Summary: "Find work items in all projects", Description: "In the projects that the signed-in user may see. One with exactly this code comes first, then the ones that changed last.",
		Errors: []int{http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *searchWorkItemsInput) (*foundWorkItemsOutput, error) {
		out := &foundWorkItemsOutput{}
		var err error
		out.Body.Items, err = s.searchWorkItems(ctx, httpapi.CurrentActor(ctx), in)
		return out, err
	})

	huma.Register(members, huma.Operation{
		OperationID: "get-work-item-neighbors", Method: http.MethodGet, Path: "/work-items/{item}/neighbors", Tags: tags,
		Summary:     "Find the work items before and after one in a list",
		Description: "The list has the filters of list-work-items, the groups of list-work-item-groups one after the other, and the order in them.",
		Errors:      []int{http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *neighborsInput) (*neighborsOutput, error) {
		body, err := s.neighbors(ctx, httpapi.CurrentActor(ctx), in)
		return &neighborsOutput{Body: body}, err
	})

	huma.Register(members, huma.Operation{
		OperationID: "list-work-item-activity", Method: http.MethodGet, Path: "/work-items/{item}/activity", Tags: tags,
		Summary: "List the comments and changes of a work item",
		Description: "The latest first. Changes that name another work item are missing when the signed-in user may not see that one. When " +
			"somebody saves the description several times with less than ten minutes between them, only the last time is listed.",
		Errors: []int{http.StatusBadRequest, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *activityInput) (*activityOutput, error) {
		body, err := s.activity(ctx, httpapi.CurrentActor(ctx), in)
		return &activityOutput{Body: body}, err
	})
}

func (s *Service) workItemDetails(ctx context.Context, actor authz.Actor, ref string) (body workItemDetailsBody, err error) {
	err = s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		q := store.New(tx)
		row, err := findWorkItem(ctx, q, actor, ref)
		if err != nil {
			return err
		}
		body.Project = itemProjectBody{ID: row.ProjectID, Identifier: row.Identifier, Name: row.ProjectName}
		body.WorkItem = toWorkItem(actor, store.FindProjectRow{ID: row.ProjectID, Identifier: row.Identifier}, store.ListWorkItemsRow{
			ID: row.ID, Number: row.Number, Title: row.Title, StatusID: row.StatusID, Priority: row.Priority, AssigneeID: row.AssigneeID,
			AssigneeText: row.AssigneeText, AssigneeName: row.AssigneeName, DueDate: row.DueDate, Estimate: row.Estimate, ParentID: row.ParentID, CycleID: row.CycleID,
			CreatedBy: row.CreatedBy, CreatorName: row.CreatorName, Version: row.Version, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
			LabelIds: row.LabelIds, CommentCount: row.CommentCount, SubTaskCount: row.SubTaskCount, DoneSubTaskCount: row.DoneSubTaskCount,
		})
		if row.ArchivedAt != nil {
			at := row.ArchivedAt.UTC()
			body.ArchivedAt = &at
		}
		if row.ParentID == nil {
			return nil
		}
		refs, err := listRefs(ctx, q, actor, []uuid.UUID{*row.ParentID})
		if parent, ok := refs[*row.ParentID]; ok && parent.ArchivedAt == nil {
			ref := toRef(store.ListLinkedWorkItemsRow{
				ID: parent.ID, Identifier: parent.Identifier, Number: parent.Number, Title: parent.Title,
				StatusName: parent.StatusName, StatusColor: parent.StatusColor, StatusCategory: parent.StatusCategory,
			})
			body.Parent = &ref
		}
		return err
	})
	return body, err
}

func toRef(row store.ListLinkedWorkItemsRow) workItemRefBody {
	return workItemRefBody{
		ID: row.ID, Code: code(row.Identifier, row.Number), Title: row.Title, StatusName: row.StatusName, StatusColor: row.StatusColor, StatusCategory: row.StatusCategory,
	}
}

// listRefs returns the work items that the actor may see.
func listRefs(ctx context.Context, q *store.Queries, actor authz.Actor, ids []uuid.UUID) (map[uuid.UUID]store.ListWorkItemRefsRow, error) {
	scope := authz.Scope(actor, authz.ProjectView)
	rows, err := q.ListWorkItemRefs(ctx, store.ListWorkItemRefsParams{WorkspaceID: actor.WorkspaceID, Ids: filled(ids), AllProjects: scope.All, Projects: filled(scope.Projects)})
	refs := make(map[uuid.UUID]store.ListWorkItemRefsRow, len(rows))
	for _, row := range rows {
		refs[row.ID] = row
	}
	return refs, err
}

func (s *Service) listLinks(ctx context.Context, actor authz.Actor, in *listLinksInput) (body workItemRefsBody, err error) {
	after, err := httpapi.DecodeCursor(in.Cursor)
	if err != nil {
		return body, err
	}
	err = s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		q := store.New(tx)
		item, err := findWorkItem(ctx, q, actor, in.Item)
		if err != nil {
			return err
		}
		scope := authz.Scope(actor, authz.ProjectView)
		rows, err := q.ListLinkedWorkItems(ctx, store.ListLinkedWorkItemsParams{
			WorkspaceID: actor.WorkspaceID, WorkItemID: item.ID, After: after, AllProjects: scope.All, Projects: filled(scope.Projects), MaxRows: int32(in.Limit + 1),
		})
		if err != nil {
			return err
		}
		if len(rows) > in.Limit {
			rows = rows[:in.Limit]
			body.NextCursor = httpapi.EncodeCursor(rows[in.Limit-1].ID)
		}
		body.Items = make([]workItemRefBody, len(rows))
		for n, row := range rows {
			body.Items[n] = toRef(row)
		}
		return nil
	})
	return body, err
}

func (s *Service) searchWorkItems(ctx context.Context, actor authz.Actor, in *searchWorkItemsInput) (found []workItemRefBody, err error) {
	scope := authz.Scope(actor, authz.ProjectView)
	var project *uuid.UUID
	if id, err := uuid.Parse(in.Project); err == nil {
		project = &id
	}
	err = s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		rows, err := store.New(tx).SearchWorkItems(ctx, store.SearchWorkItemsParams{
			WorkspaceID: actor.WorkspaceID, AllProjects: scope.All, Projects: filled(scope.Projects), Search: in.Search, OnlyProject: project, MaxRows: int32(in.Limit),
		})
		found = make([]workItemRefBody, len(rows))
		for n, row := range rows {
			found[n] = toRef(store.ListLinkedWorkItemsRow(row))
		}
		return err
	})
	return found, err
}

func (s *Service) neighbors(ctx context.Context, actor authz.Actor, in *neighborsInput) (body neighborsBody, err error) {
	params := store.PlaceWorkItemParams{
		WorkspaceID: actor.WorkspaceID, GroupBy: in.GroupBy, Sort: in.Sort, Statuses: filled(in.Status), Priorities: filled(in.Priority), Labels: filled(in.Label),
		Title: in.Title, Completed: in.Completed,
	}
	if params.Assignees, params.Unassigned, err = in.assignees(); err != nil {
		return body, err
	}
	err = s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		q := store.New(tx)
		item, err := findWorkItem(ctx, q, actor, in.Item)
		if err != nil {
			return err
		}
		if item.ArchivedAt != nil {
			return httpapi.NotFound() // no list has it
		}
		params.ProjectID, params.WorkItemID = item.ProjectID, item.ID
		cycles, err := in.cycles(ctx, q, actor.WorkspaceID, item.ProjectID)
		if err != nil {
			return err
		}
		params.Cycles, params.NoCycle, params.OnlyIds = cycles.ids, cycles.none, cycles.only
		calendar, err := q.GetCalendar(ctx, actor.WorkspaceID)
		if err != nil {
			return err
		}
		params.Today = calendar.Today
		row, err := q.PlaceWorkItem(ctx, params)
		if err != nil {
			return err
		}
		body.Total = int(row.Total)
		if row.Matches {
			body.Position = int(row.Place)
		}
		if row.Previous > 0 {
			body.Previous = code(item.Identifier, row.Previous)
		}
		if row.Next > 0 {
			body.Next = code(item.Identifier, row.Next)
		}
		return nil
	})
	return body, err
}

type activityInput struct {
	WorkItemPath
	Show   string `query:"show" enum:"all,comments,history" default:"all"`
	Cursor string `query:"cursor" maxLength:"2000" doc:"next_cursor of the previous page."`
	Limit  int    `query:"limit" minimum:"1" maximum:"100" default:"50"`
}

// activityCommentBody has the same fields as the answers of the module workitem.
type activityCommentBody struct {
	ID          uuid.UUID              `json:"id"`
	Body        string                 `json:"body" doc:"Plain text. <@ID of a person> stands for someone in mentions."`
	Mentions    []personBody           `json:"mentions" nullable:"false" doc:"The people in the text, with the names that they have now."`
	Attachments []listedAttachmentBody `json:"attachments" nullable:"false"`
	Author      *personBody            `json:"author,omitempty" doc:"Missing when the account is gone."`
	CanEdit     bool                   `json:"can_edit" doc:"Whether the signed-in user may change and delete it."`
	Version     int32                  `json:"version" doc:"Send it along when you change the comment."`
	CreatedAt   time.Time              `json:"created_at"`
	EditedAt    *time.Time             `json:"edited_at,omitempty" doc:"Missing when it is as it was sent."`
}

type fieldChangeBody struct {
	Field string   `json:"field" enum:"title,status,priority,assignee,labels,due_date,estimate,parent,cycle"`
	From  []string `json:"from" nullable:"false" doc:"The value before, with the names from then. Empty for none, several for labels."`
	To    []string `json:"to" nullable:"false" doc:"The value after."`
	// People may have the same name.
	ToUserID *uuid.UUID `json:"to_user_id,omitempty" doc:"Only for assignee: the ID of the person in to. Missing for none."`
}

type namedWorkItemBody struct {
	ID    uuid.UUID `json:"id"`
	Code  string    `json:"code" example:"API-3"`
	Title string    `json:"title"`
}

type activityBody struct {
	ID       uuid.UUID            `json:"id"`
	Type     string               `json:"type" example:"work_item.updated" doc:"comment, or the type of an event. Clients leave out types they do not know."`
	At       time.Time            `json:"at"`
	Actor    *personBody          `json:"actor,omitempty" doc:"Missing when the account is gone, or when the system did it."`
	Imported bool                 `json:"imported,omitempty" doc:"Whether an import did it."`
	Comment  *activityCommentBody `json:"comment,omitempty" doc:"Only for the type comment."`
	Changes  []fieldChangeBody    `json:"changes,omitempty" nullable:"false" doc:"Only for work_item.updated."`
	WorkItem *namedWorkItemBody   `json:"work_item,omitempty" doc:"The sub-task or the linked work item that it is about."`
	FileName string               `json:"file_name,omitempty" doc:"Only for attachment.added and attachment.removed: what the file is or was called."`
}

type activityListBody struct {
	Items      []activityBody `json:"items" nullable:"false"`
	NextCursor string         `json:"next_cursor,omitempty" doc:"Missing on the last page."`
}

type activityOutput struct {
	Body activityListBody
}

// history lists the events that the history of a work item shows. A new or changed comment
// shows as itself.
var history = []string{
	string(event.WorkItemCreated), string(event.WorkItemUpdated), string(event.WorkItemArchived), string(event.WorkItemRestored),
	string(event.WorkItemSubTaskAdded), string(event.WorkItemSubTaskRemoved), string(event.WorkItemLinked), string(event.WorkItemUnlinked),
	string(event.DocumentUpdated), string(event.CommentDeleted), string(event.AttachmentAdded), string(event.AttachmentRemoved),
}

const activitySort = "activity"

func (s *Service) activity(ctx context.Context, actor authz.Actor, in *activityInput) (body activityListBody, err error) {
	before, err := parsePosition(in.Cursor, activitySort)
	if err != nil {
		return body, err
	}
	scope := authz.Scope(actor, authz.ProjectView)
	err = s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		q := store.New(tx)
		item, err := findWorkItem(ctx, q, actor, in.Item)
		if err != nil {
			return err
		}
		rows, err := q.ListActivity(ctx, store.ListActivityParams{
			WorkspaceID: actor.WorkspaceID, WorkItemID: item.ID, Comments: in.Show != "history", History: in.Show != "comments", Types: history,
			AllProjects: scope.All, Projects: filled(scope.Projects), HasCursor: in.Cursor != "", BeforeTime: time.UnixMicro(before.Number), BeforeID: before.ID,
			MaxRows: int32(in.Limit + 1),
		})
		if err != nil {
			return err
		}
		if len(rows) > in.Limit {
			rows = rows[:in.Limit]
			last := rows[in.Limit-1]
			if body.NextCursor, err = (position{Sort: activitySort, Number: last.CreatedAt.UnixMicro(), ID: last.ID}).cursor(); err != nil {
				return err
			}
		}
		body.Items, err = describe(ctx, q, actor, item, rows)
		return err
	})
	return body, err
}

// storedChange is one entry of events.changes.
type storedChange struct {
	Old     json.RawMessage `json:"old"`
	New     json.RawMessage `json:"new"`
	OldName json.RawMessage `json:"old_name"`
	NewName json.RawMessage `json:"new_name"`
}

// describe turns the rows of one work item into what people read.
func describe(ctx context.Context, q *store.Queries, actor authz.Actor, item store.FindWorkItemRow, rows []store.ListActivityRow) ([]activityBody, error) {
	entries, mentions, err := explain(ctx, q, actor, rows)
	if err != nil {
		return nil, err
	}
	var comments []uuid.UUID
	for _, row := range rows {
		if row.Type == "comment" {
			comments = append(comments, row.ID)
		}
	}
	files, err := listCommentFiles(ctx, q, actor, item, comments)
	if err != nil {
		return nil, err
	}
	for n, row := range rows {
		if row.Type == "comment" {
			entries[n].Comment = toActivityComment(actor, item, row, entries[n].Actor, filled(mentions[row.ID]))
			entries[n].Comment.Attachments = filled(files[row.ID])
		}
	}
	return entries, nil
}

// explain turns rows into what people read, apart from the comments: of these it returns whom
// they mention.
func explain(ctx context.Context, q *store.Queries, actor authz.Actor, rows []store.ListActivityRow) ([]activityBody, map[uuid.UUID][]personBody, error) {
	changes := make([]map[string]storedChange, len(rows))
	var comments, named, items []uuid.UUID
	for n, row := range rows {
		if row.Type == "comment" {
			comments = append(comments, row.ID)
			continue
		}
		if err := json.Unmarshal(row.Changes, &changes[n]); err != nil {
			return nil, nil, fmt.Errorf("read the changes of event %s: %w", row.ID, err)
		}
		for field, change := range changes[n] {
			switch field {
			case "status_id", "label_ids", "assignee_id", "cycle_id":
				named = append(append(named, ids(change.Old)...), ids(change.New)...)
			case "parent_id", "work_item_id":
				items = append(append(items, ids(change.Old)...), ids(change.New)...)
			}
		}
	}
	mentions := map[uuid.UUID][]personBody{}
	people, err := q.ListCommentMentions(ctx, store.ListCommentMentionsParams{WorkspaceID: actor.WorkspaceID, CommentIds: filled(comments)})
	if err != nil {
		return nil, nil, err
	}
	for _, person := range people {
		mentions[person.CommentID] = append(mentions[person.CommentID], personBody{UserID: person.UserID, Name: person.Name})
	}
	found, err := q.ListNames(ctx, store.ListNamesParams{WorkspaceID: actor.WorkspaceID, Ids: filled(named)})
	if err != nil {
		return nil, nil, err
	}
	names := make(map[uuid.UUID]string, len(found))
	for _, row := range found {
		names[row.ID] = row.Name
	}
	refs, err := listRefs(ctx, q, actor, items)
	if err != nil {
		return nil, nil, err
	}

	entries := make([]activityBody, len(rows))
	for n, row := range rows {
		entry := activityBody{ID: row.ID, Type: row.Type, At: row.CreatedAt.UTC(), Imported: row.Imported}
		if row.ActorID != nil {
			entry.Actor = &personBody{UserID: *row.ActorID, Name: row.ActorName}
		}
		switch row.Type {
		case "comment":
			// Whoever needs the text adds it.
		case string(event.WorkItemUpdated):
			entry.Changes = fieldChanges(changes[n], names, refs)
		case string(event.AttachmentAdded), string(event.AttachmentRemoved):
			change := changes[n]["file_name"]
			for _, name := range append(texts(change.Old), texts(change.New)...) {
				entry.FileName = name
			}
		default:
			change := changes[n]["work_item_id"]
			for _, id := range append(ids(change.Old), ids(change.New)...) {
				if ref, ok := refs[id]; ok {
					entry.WorkItem = &namedWorkItemBody{ID: id, Code: code(ref.Identifier, ref.Number), Title: ref.Title}
				}
			}
		}
		entries[n] = entry
	}
	return entries, mentions, nil
}

func toActivityComment(actor authz.Actor, item store.FindWorkItemRow, row store.ListActivityRow, author *personBody, mentions []personBody) *activityCommentBody {
	comment := &activityCommentBody{ID: row.ID, Body: row.Body, Mentions: mentions, Author: author, Version: row.Version, CreatedAt: row.CreatedAt.UTC()}
	if row.EditedAt != nil {
		at := row.EditedAt.UTC()
		comment.EditedAt = &at
	}
	where := authz.Resource{WorkspaceID: actor.WorkspaceID, ProjectID: item.ProjectID}
	if author != nil {
		where.CreatorID = author.UserID
	}
	comment.CanEdit = item.ArchivedAt == nil && authz.Can(actor, authz.CommentEdit, where)
	return comment
}

// ids returns the IDs in a value: one, a list, or none.
func ids(value json.RawMessage) []uuid.UUID {
	var one uuid.UUID
	if json.Unmarshal(value, &one) == nil && one != uuid.Nil {
		return []uuid.UUID{one}
	}
	var several []uuid.UUID
	if json.Unmarshal(value, &several) != nil {
		return nil
	}
	return several
}

// texts returns a value as people read it: one text, several, or none.
func texts(value json.RawMessage) []string {
	var one any
	if json.Unmarshal(value, &one) != nil {
		return []string{}
	}
	switch v := one.(type) {
	case string:
		return []string{v}
	case float64:
		return []string{strconv.FormatFloat(v, 'f', -1, 64)}
	case []any:
		list := []string{}
		for _, part := range v {
			if text, ok := part.(string); ok {
				list = append(list, text)
			}
		}
		return list
	}
	return []string{}
}

// fieldChanges returns the changes that people care about, always in the same order.
func fieldChanges(changes map[string]storedChange, names map[uuid.UUID]string, refs map[uuid.UUID]store.ListWorkItemRefsRow) []fieldChangeBody {
	// Events from before names were stored in them get the names of today.
	called := func(value, name json.RawMessage) []string {
		if stored := texts(name); len(stored) > 0 {
			return stored
		}
		list := []string{}
		for _, id := range ids(value) {
			if name, ok := names[id]; ok {
				list = append(list, name)
			}
		}
		return list
	}
	parent := func(value, name json.RawMessage) []string {
		if stored := texts(name); len(stored) > 0 {
			return stored
		}
		list := []string{}
		for _, id := range ids(value) {
			if ref, ok := refs[id]; ok {
				list = append(list, code(ref.Identifier, ref.Number)+" "+ref.Title)
			}
		}
		return list
	}
	list := []fieldChangeBody{}
	for _, field := range []string{"title", "status_id", "priority", "assignee_id", "label_ids", "due_date", "estimate", "parent_id", "cycle_id"} {
		change, ok := changes[field]
		if !ok {
			// Leaving a name from an import to somebody, or to nobody, changes only this.
			if field != "assignee_id" {
				continue
			}
			if change, ok = changes["assignee_text"]; !ok {
				continue
			}
		}
		switch field {
		case "title", "priority", "due_date", "estimate":
			list = append(list, fieldChangeBody{Field: field, From: texts(change.Old), To: texts(change.New)})
		case "status_id":
			list = append(list, fieldChangeBody{Field: "status", From: called(change.Old, change.OldName), To: called(change.New, change.NewName)})
		case "label_ids":
			list = append(list, fieldChangeBody{Field: "labels", From: called(change.Old, change.OldName), To: called(change.New, change.NewName)})
		case "cycle_id":
			list = append(list, fieldChangeBody{Field: "cycle", From: called(change.Old, change.OldName), To: called(change.New, change.NewName)})
		case "parent_id":
			list = append(list, fieldChangeBody{Field: "parent", From: parent(change.Old, change.OldName), To: parent(change.New, change.NewName)})
		case "assignee_id":
			before := append(texts(changes["assignee_text"].Old), called(changes["assignee_id"].Old, changes["assignee_id"].OldName)...)
			assigned := fieldChangeBody{Field: "assignee", From: before, To: called(changes["assignee_id"].New, changes["assignee_id"].NewName)}
			for _, id := range ids(changes["assignee_id"].New) {
				assigned.ToUserID = &id
			}
			list = append(list, assigned)
		}
	}
	return list
}
