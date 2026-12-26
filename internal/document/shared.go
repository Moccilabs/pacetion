package document

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/document/store"
	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/event"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	editorschema "github.com/Moccilabs/pacetion/packages/editor-schema"
)

// Access returns the user with the role and the projects that they have at this moment. ok is false
// when they are signed out or no longer in the workspace.
type Access func(ctx context.Context, user httpapi.User, workspaceID uuid.UUID) (actor authz.Actor, ok bool, err error)

// quiet is how long somebody goes on writing before there is another event about it.
const quiet = 10 * time.Minute

var (
	errOutdatedPage = httpapi.NewProblem(http.StatusConflict, "editor_outdated", "Pacetion was updated. Reload to keep editing this text.")
	errNewerText    = httpapi.NewProblem(http.StatusConflict, "document_newer",
		"A newer version of Pacetion wrote this text, so this one can only show it.")
	errUnavailable = httpapi.NewProblem(http.StatusServiceUnavailable, "collaboration_unavailable",
		"Editing is paused while Pacetion reconnects. You can still read this text.")
	errMissing = httpapi.NewProblem(http.StatusServiceUnavailable, "collaboration_missing",
		"This installation has no collab service yet, so texts can only be read. Whoever runs the server can add it with the current compose.yaml.")
	errReadOnly   = httpapi.NewProblem(http.StatusConflict, "read_only", "This text can only be read now, not changed.")
	errUnreadable = httpapi.NewProblem(http.StatusConflict, "document_unreadable",
		"This text cannot be opened for editing, so it can only be read. Nothing in it was changed.")
	errNoState = httpapi.NewProblem(http.StatusConflict, "state_conflict", "Another state has been stored in the meantime.")
)

// session is what a browser needs to open a text for editing it together with others.
type session struct {
	Token string
	Name  string // what the collab service calls the document
	Write bool
}

// open lets a browser connect to the collab service. schemaVersion is the one of its editor.
func (s *Service) open(ctx context.Context, user httpapi.User, actor authz.Actor, ownerType string, ownerID uuid.UUID, schemaVersion int) (opened session, err error) {
	owner, err := s.owner(ownerType)
	if err != nil {
		return opened, err
	}
	var stored row
	err = s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		if _, opened.Write, err = owner.TextAccess(ctx, tx, actor, ownerID); err != nil {
			return err
		}
		if s.collab == nil {
			return errMissing
		}
		if schemaVersion != editorschema.Version() {
			return errOutdatedPage // an old editor would drop the blocks that it does not know (AD-14)
		}
		stored, err = s.found(ctx, tx, owner, actor.WorkspaceID, ownerType, ownerID)
		return err
	})
	switch {
	case err != nil:
		return opened, err
	case int(stored.SchemaVersion) > editorschema.Version():
		return opened, errNewerText
	case !s.collab.works(ctx):
		return opened, errUnavailable
	}
	opened.Name = stored.WorkspaceID.String() + "/" + stored.ID.String()
	opened.Token, err = s.collab.tokens.sign(claims{
		WorkspaceID: stored.WorkspaceID, DocumentID: stored.ID, UserID: user.ID, SessionID: user.SessionID, Write: opened.Write,
		SchemaVersion: schemaVersion, Expires: time.Now().Add(tokenLife).UTC(),
	})
	return opened, err
}

// found returns the document of a thing. What has none yet gets an empty one, which everybody who opens
// it from now on shares.
func (s *Service) found(ctx context.Context, tx pgx.Tx, owner Owner, workspaceID uuid.UUID, ownerType string, ownerID uuid.UUID) (row, error) {
	q, key := store.New(tx), store.GetDocumentParams{WorkspaceID: workspaceID, OwnerType: ownerType, OwnerID: ownerID}
	stored, err := q.GetDocument(ctx, key)
	starter, ok := owner.(Starter)
	if !errors.Is(err, pgx.ErrNoRows) || !ok {
		return stored, err
	}
	id, err := uuid.NewV7()
	if err != nil {
		return stored, err
	}
	added, err := q.StartDocument(ctx, store.StartDocumentParams{ID: id, WorkspaceID: workspaceID, OwnerType: ownerType, OwnerID: ownerID, SchemaVersion: int32(editorschema.Version())})
	if err != nil {
		return stored, err
	}
	if added > 0 {
		if err := starter.AttachText(ctx, tx, workspaceID, ownerID, id); err != nil {
			return stored, err
		}
	}
	return q.GetDocument(ctx, key)
}

// save replaces the whole text. Whoever has it open sees that at once. The answer is a 409 when someone
// else has changed it since the version that the actor started from (INV-5).
func (s *Service) save(ctx context.Context, actor authz.Actor, ownerType string, ownerID uuid.UUID, in input) (d Document, err error) {
	owner, err := s.owner(ownerType)
	if err != nil {
		return d, err
	}
	if _, _, err := in.check(); err != nil {
		return d, err
	}
	var stored row
	if err := s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		_, write, err := owner.TextAccess(ctx, tx, actor, ownerID)
		if err == nil && !write {
			err = errReadOnly
		}
		if err == nil && s.collab == nil {
			err = errMissing
		}
		if err != nil {
			return err
		}
		stored, err = s.found(ctx, tx, owner, actor.WorkspaceID, ownerType, ownerID)
		return err
	}); err != nil {
		return d, err
	}
	refused, err := s.collab.replace(ctx, stored.WorkspaceID, stored.ID, replacement{Version: in.Version, Content: in.Blocks, UserID: actor.UserID})
	if err != nil {
		return d, err
	}
	d, err = s.get(ctx, actor, ownerType, ownerID)
	if err == nil && refused {
		return d, conflict(d)
	}
	return d, err
}

// connection is one that is open at the collab service.
type connection struct {
	WorkspaceID uuid.UUID `json:"workspace_id"`
	DocumentID  uuid.UUID `json:"document_id"`
	UserID      uuid.UUID `json:"user_id"`
	SessionID   uuid.UUID `json:"session_id"`
	Write       bool      `json:"write"`
}

// ended returns the places in the list of the connections that have to end, because their user may
// not do what they could when they connected. Somebody who may now do more connects again, too.
func (s *Service) ended(ctx context.Context, connections []connection) (places []int, err error) {
	type person struct{ workspaceID, userID, sessionID uuid.UUID }
	of := map[person][]int{}
	for n, c := range connections {
		p := person{c.WorkspaceID, c.UserID, c.SessionID}
		of[p] = append(of[p], n)
	}
	places = []int{}
	for p, theirs := range of {
		actor, ok, err := s.access(ctx, httpapi.User{ID: p.userID, SessionID: p.sessionID}, p.workspaceID)
		if err != nil {
			return nil, err
		}
		if !ok {
			places = append(places, theirs...)
			continue
		}
		if err := s.db.InWorkspace(ctx, p.workspaceID, func(tx pgx.Tx) error {
			ids := make([]uuid.UUID, len(theirs))
			for n, place := range theirs {
				ids[n] = connections[place].DocumentID
			}
			owners, err := store.New(tx).ListOwners(ctx, store.ListOwnersParams{WorkspaceID: p.workspaceID, Ids: ids})
			if err != nil {
				return err
			}
			for _, place := range theirs {
				write, ok, err := s.may(ctx, tx, actor, owners, connections[place].DocumentID)
				if err != nil {
					return err
				}
				if !ok || write != connections[place].Write {
					places = append(places, place)
				}
			}
			return nil
		}); err != nil {
			return nil, err
		}
	}
	slices.Sort(places)
	return places, nil
}

// may returns what the actor may do with a document now. ok is false when they may not see it, or when it is gone.
func (s *Service) may(ctx context.Context, tx pgx.Tx, actor authz.Actor, owners []store.ListOwnersRow, id uuid.UUID) (write, ok bool, err error) {
	at := slices.IndexFunc(owners, func(o store.ListOwnersRow) bool { return o.ID == id })
	if at < 0 {
		return false, false, nil
	}
	owner, known := s.owners[owners[at].OwnerType]
	if !known {
		return false, false, nil
	}
	_, write, err = owner.TextAccess(ctx, tx, actor, owners[at].OwnerID)
	var problem *httpapi.Problem
	if errors.As(err, &problem) && problem.Status == http.StatusNotFound {
		return false, false, nil
	}
	return write, err == nil, err
}

// visitor is who a token stands for.
type visitor struct {
	UserID        uuid.UUID `json:"user_id"`
	Name          string    `json:"name"`
	SessionID     uuid.UUID `json:"session_id"`
	Write         bool      `json:"write"`
	SchemaVersion int       `json:"schema_version"`
}

// admit reads the token of a browser that connects to the collab service. The rights are the ones of
// this moment, which may be others than when the token was made.
func (s *Service) admit(ctx context.Context, workspaceID, documentID uuid.UUID, token string) (v visitor, ok bool, err error) {
	c, ok := s.collab.tokens.read(token, time.Now())
	if !ok || c.WorkspaceID != workspaceID || c.DocumentID != documentID || c.SchemaVersion != editorschema.Version() {
		return v, false, nil
	}
	places, err := s.ended(ctx, []connection{{WorkspaceID: workspaceID, DocumentID: documentID, UserID: c.UserID, SessionID: c.SessionID, Write: c.Write}})
	if err != nil || len(places) > 0 {
		return v, false, err
	}
	v = visitor{UserID: c.UserID, SessionID: c.SessionID, Write: c.Write, SchemaVersion: c.SchemaVersion}
	err = s.db.InWorkspace(ctx, workspaceID, func(tx pgx.Tx) error {
		names, err := s.users.Names(ctx, tx, []uuid.UUID{c.UserID})
		v.Name = names[c.UserID]
		return err
	})
	return v, err == nil, err
}

// change is a new state of a text, as the collab service stores it.
type change struct {
	// Version is the one that the state comes from.
	Version int32 `json:"version"`
	// First is set for the state that the collab service makes from the seed.
	First         bool   `json:"first"`
	SchemaVersion int    `json:"schema_version"`
	State         []byte `json:"state"`
	// Content has the same blocks, for reading and searching. It is missing with a first state, and
	// when the collab service cannot make blocks of the state.
	Content []any `json:"content"`
	// UserIDs lists who has typed since the last state, the latest at the end.
	UserIDs []uuid.UUID `json:"user_ids"`
}

func notFoundIfNone(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return httpapi.NotFound()
	}
	return err
}

// load returns what the collab service starts from.
func (s *Service) load(ctx context.Context, workspaceID, id uuid.UUID) (stored store.GetStateRow, err error) {
	err = s.db.InWorkspace(ctx, workspaceID, func(tx pgx.Tx) error {
		stored, err = store.New(tx).GetState(ctx, store.GetStateParams{WorkspaceID: workspaceID, ID: id})
		return notFoundIfNone(err)
	})
	return stored, err
}

// keep stores a state, with the copies for reading, and returns the version that the text has now. The
// answer is a 409 when it does not come from the stored one, and then nothing changes (INV-5).
func (s *Service) keep(ctx context.Context, workspaceID, id uuid.UUID, in change) (version int32, err error) {
	if in.SchemaVersion != editorschema.Version() || len(in.State) == 0 {
		return 0, errNoState
	}
	params := store.SetStateParams{WorkspaceID: workspaceID, ID: id, Version: in.Version, State: in.State, SchemaVersion: int32(in.SchemaVersion)}
	if len(in.UserIDs) > 0 {
		params.UpdatedBy = &in.UserIDs[len(in.UserIDs)-1]
	}
	if !in.First && in.Content != nil {
		encoded, plain, err := input{SchemaVersion: params.SchemaVersion, Blocks: in.Content}.checkUpTo(maxSharedBytes)
		if err != nil {
			// What people typed counts more than the copy. The next state brings another one.
			s.log.ErrorContext(ctx, "the copy of a text for reading is not valid, so the last one stays", "document_id", id, "error", err)
		} else {
			params.Blocks, params.PlainText = encoded, &plain
		}
	}
	err = s.db.InWorkspace(ctx, workspaceID, func(tx pgx.Tx) error {
		q := store.New(tx)
		if in.First {
			opened, err := q.SetFirstState(ctx, store.SetFirstStateParams{WorkspaceID: workspaceID, ID: id, State: in.State})
			if errors.Is(err, pgx.ErrNoRows) {
				return refusedState(ctx, q, workspaceID, id)
			}
			if err != nil {
				return err
			}
			version = opened.Version
			var blocks []any
			if err := json.Unmarshal(opened.Content, &blocks); err != nil {
				return err
			}
			return s.kept(ctx, tx, workspaceID, opened.OwnerType, opened.OwnerID, nil, editorschema.EmbedsOf(blocks))
		}
		var embeds editorschema.Embeds
		if params.Blocks != nil && len(in.UserIDs) > 0 {
			embeds = editorschema.EmbedsOf(in.Content)
			if embeds.Files, err = newFiles(ctx, q, workspaceID, id, in.Version, embeds.Files); err != nil {
				return err
			}
		}
		saved, err := q.SetState(ctx, params)
		if errors.Is(err, pgx.ErrNoRows) {
			return refusedState(ctx, q, workspaceID, id)
		}
		if err != nil {
			return err
		}
		version = saved.Version
		if err := s.kept(ctx, tx, workspaceID, saved.OwnerType, saved.OwnerID, in.UserIDs, embeds); err != nil {
			return err
		}
		return s.tell(ctx, tx, workspaceID, id, in, saved)
	})
	return version, err
}

// newFiles returns those of the files that the copy of a text does not have yet. The others were
// looked at when they came: who types next to them has not put them there, and may see more than
// whoever did (INV-1). Without that version, the state will not be stored either.
func newFiles(ctx context.Context, q *store.Queries, workspaceID, id uuid.UUID, version int32, files []uuid.UUID) ([]uuid.UUID, error) {
	if len(files) == 0 {
		return nil, nil
	}
	encoded, err := q.GetCopy(ctx, store.GetCopyParams{WorkspaceID: workspaceID, ID: id, Version: version})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var blocks []any
	if err := json.Unmarshal(encoded, &blocks); err != nil {
		return nil, err
	}
	before := editorschema.EmbedsOf(blocks).Files
	return slices.DeleteFunc(files, func(file uuid.UUID) bool { return slices.Contains(before, file) }), nil
}

// kept tells the owner of a text what is in the new copy of it. The files are only those that are new.
func (s *Service) kept(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, ownerType string, ownerID uuid.UUID, by []uuid.UUID, embeds editorschema.Embeds) error {
	owner, ok := s.owners[ownerType]
	if !ok {
		return nil
	}
	if len(embeds.Mentions)+len(embeds.Files) == 0 {
		return nil
	}
	// An image may come from a thing of another module. Whoever sees it there may put it here.
	var files []uuid.UUID
	if len(embeds.Files) > 0 && len(by) > 0 {
		for _, module := range s.owners {
			seen, err := module.TextFiles(ctx, tx, workspaceID, by, embeds.Files)
			if err != nil {
				return err
			}
			files = append(files, seen...)
		}
	}
	embeds.Files = files
	return owner.TextKept(ctx, tx, workspaceID, ownerID, by, embeds)
}

// refusedState says why a state could not be stored.
func refusedState(ctx context.Context, q *store.Queries, workspaceID, id uuid.UUID) error {
	if _, err := q.GetState(ctx, store.GetStateParams{WorkspaceID: workspaceID, ID: id}); err != nil {
		return notFoundIfNone(err)
	}
	return errNoState
}

// tell publishes that people have written something, and not again for each of them while they go on.
func (s *Service) tell(ctx context.Context, tx pgx.Tx, workspaceID, id uuid.UUID, in change, saved store.SetStateRow) error {
	owner, ok := s.owners[saved.OwnerType]
	if !ok {
		return nil
	}
	var projectID uuid.UUID
	for _, userID := range in.UserIDs {
		known, err := event.Recently(ctx, tx, workspaceID, event.DocumentUpdated, userID, saved.OwnerID, quiet)
		if err != nil {
			return err
		}
		if known {
			continue
		}
		if projectID == uuid.Nil {
			if projectID, err = owner.TextProject(ctx, tx, workspaceID, saved.OwnerID); err != nil {
				return err
			}
		}
		if err := s.events.Publish(ctx, tx, event.Event{
			WorkspaceID: workspaceID, ProjectID: projectID, Type: event.DocumentUpdated, ActorID: userID, SubjectType: saved.OwnerType, SubjectID: saved.OwnerID,
			Changes: map[string]event.Change{"document_id": {New: id}, "document_version": {Old: in.Version, New: saved.Version}},
		}); err != nil {
			return err
		}
	}
	return nil
}
