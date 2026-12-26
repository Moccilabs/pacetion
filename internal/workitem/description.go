package workitem

import (
	"context"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/event"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/workitem/store"
	editorschema "github.com/Moccilabs/pacetion/packages/editor-schema"
)

// TextAccess lets everyone who sees a work item read its description, also of an archived one as long as
// it can be restored. Whoever may change the work item may write, but nobody changes what is archived.
func (s *Service) TextAccess(ctx context.Context, tx pgx.Tx, actor authz.Actor, id uuid.UUID) (projectID uuid.UUID, write bool, err error) {
	row, _, err := s.see(ctx, tx, actor, id)
	if err != nil {
		return uuid.Nil, false, err
	}
	if row.ArchivedAt != nil && time.Since(*row.ArchivedAt) > retention {
		return uuid.Nil, false, httpapi.NotFound()
	}
	return row.ProjectID, row.ArchivedAt == nil && authz.Can(actor, authz.WorkItemEdit, resource(row)), nil
}

func evenArchived(ctx context.Context, q *store.Queries, workspaceID, id uuid.UUID) (store.WorkItem, error) {
	rows, err := q.ListItems(ctx, store.ListItemsParams{WorkspaceID: workspaceID, Ids: []uuid.UUID{id}})
	if err == nil && len(rows) == 0 {
		err = httpapi.NotFound()
	}
	if err != nil {
		return store.WorkItem{}, err
	}
	return rows[0], nil
}

// TextProject returns the project of a work item. The last words may arrive after somebody has archived it.
func (s *Service) TextProject(ctx context.Context, tx pgx.Tx, workspaceID, id uuid.UUID) (uuid.UUID, error) {
	row, err := evenArchived(ctx, store.New(tx), workspaceID, id)
	return row.ProjectID, err
}

// AttachText remembers the document of a description that was empty before.
func (s *Service) AttachText(ctx context.Context, tx pgx.Tx, workspaceID, id, documentID uuid.UUID) error {
	return store.New(tx).AttachDocument(ctx, store.AttachDocumentParams{WorkspaceID: workspaceID, ID: id, DocumentID: &documentID})
}

// TextFiles returns those of the files that somebody of these people sees on a work item.
func (s *Service) TextFiles(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, people, files []uuid.UUID) (seen []uuid.UUID, err error) {
	places, err := store.New(tx).ListFilePlaces(ctx, store.ListFilePlacesParams{WorkspaceID: workspaceID, FileIds: files, Retention: retention})
	if err != nil {
		return nil, err
	}
	for _, p := range places {
		if slices.Contains(seen, p.FileID) {
			continue
		}
		visible, err := s.whoSees(ctx, tx, workspaceID, p.ProjectID, people)
		if err != nil {
			return nil, err
		}
		if len(visible) > 0 {
			seen = append(seen, p.FileID)
		}
	}
	return seen, nil
}

// whoSees returns those of the people who may see a project now.
func (s *Service) whoSees(ctx context.Context, tx pgx.Tx, workspaceID, projectID uuid.UUID, people []uuid.UUID) (map[uuid.UUID]bool, error) {
	roles, err := s.members.Roles(ctx, tx, workspaceID, people...)
	if err != nil {
		return nil, err
	}
	visible := map[uuid.UUID]bool{}
	for id, role := range roles {
		actor, err := s.projects.WithAccess(ctx, tx, authz.Actor{UserID: id, WorkspaceID: workspaceID, Role: role})
		if err != nil {
			return nil, err
		}
		if authz.Can(actor, authz.ProjectView, authz.Resource{WorkspaceID: workspaceID, ProjectID: projectID}) {
			visible[id] = true
		}
	}
	return visible, nil
}

// TextKept looks for what is new in a description: whoever is mentioned for the first time hears of it, and
// images that were copied from elsewhere belong to this work item, too. What was there before somebody
// opened the description for the first time is no news.
func (s *Service) TextKept(ctx context.Context, tx pgx.Tx, workspaceID, id uuid.UUID, by []uuid.UUID, embeds editorschema.Embeds) error {
	q := store.New(tx)
	row, err := evenArchived(ctx, q, workspaceID, id)
	if err != nil {
		return err
	}
	if len(embeds.Files) > 0 {
		if err := q.AddImages(ctx, store.AddImagesParams{WorkspaceID: workspaceID, WorkItemID: id, FileIds: embeds.Files}); err != nil {
			return err
		}
	}
	if row.ArchivedAt != nil {
		return nil // these are the last words before it was archived. Who is mentioned in them hears of it with the next ones
	}
	return s.keepMentions(ctx, tx, row, by, embeds.Mentions)
}

func (s *Service) keepMentions(ctx context.Context, tx pgx.Tx, row store.WorkItem, by []uuid.UUID, mentions []editorschema.Mention) error {
	if len(mentions) == 0 {
		return nil
	}
	q := store.New(tx)
	known, err := q.ListKnownMentions(ctx, store.ListKnownMentionsParams{WorkspaceID: row.WorkspaceID, WorkItemID: row.ID})
	if err != nil {
		return err
	}
	mentions = slices.DeleteFunc(slices.Clone(mentions), func(m editorschema.Mention) bool { return slices.Contains(known, m.ID) })
	if len(mentions) == 0 {
		return nil
	}
	people := make([]uuid.UUID, len(mentions))
	for n, m := range mentions {
		people[n] = m.UserID
	}
	visible, err := s.whoSees(ctx, tx, row.WorkspaceID, row.ProjectID, people)
	if err != nil {
		return err
	}
	told := store.AddItemMentionsParams{WorkspaceID: row.WorkspaceID, WorkItemID: row.ID}
	strangers := store.AddItemStrangersParams{WorkspaceID: row.WorkspaceID, WorkItemID: row.ID}
	for _, m := range mentions {
		if visible[m.UserID] {
			told.Ids, told.UserIds = append(told.Ids, m.ID), append(told.UserIds, m.UserID)
		} else {
			strangers.Ids = append(strangers.Ids, m.ID)
		}
	}
	if len(strangers.Ids) > 0 {
		if err := q.AddItemStrangers(ctx, strangers); err != nil {
			return err
		}
	}
	if len(told.Ids) == 0 {
		return nil
	}
	if err := q.AddItemMentions(ctx, told); err != nil || len(by) == 0 {
		return err
	}
	for actor, ids := range editorschema.Mentioned(told.UserIds, by) {
		e := changed(authz.Actor{UserID: actor, WorkspaceID: row.WorkspaceID}, row.ProjectID, row.ID, event.WorkItemMentioned, 0, map[string]event.Change{"mentioned_ids": {New: ids}})
		if err := s.events.Publish(ctx, tx, e); err != nil {
			return err
		}
	}
	return nil
}
