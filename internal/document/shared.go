package document

import (
	"context"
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
	errOutdatedPage = httpapi.NewProblem(http.StatusConflict, "editor_outdated", "Pacetion was updated. Reload to keep editing this page.")
	errNewerText    = httpapi.NewProblem(http.StatusConflict, "document_newer",
		"A newer version of Pacetion wrote this text, so this one can only show it.")
	errUnavailable = httpapi.NewProblem(http.StatusServiceUnavailable, "collaboration_unavailable",
		"Editing is paused while Pacetion reconnects. You can still read this page.")
	errMissing = httpapi.NewProblem(http.StatusServiceUnavailable, "collaboration_missing",
		"This installation has no collab service yet, so pages can only be read. Whoever runs the server can add it with the current compose.yaml.")
	errReadOnly = httpapi.NewProblem(http.StatusConflict, "read_only", "This text can only be read now, not changed.")
	errNoState  = httpapi.NewProblem(http.StatusConflict, "state_conflict", "Another state has been stored in the meantime.")
)

// session is what a browser needs to open a text for editing it together with others.
type session struct {
	Token string
	Name  string // what the collab service calls the document
	Write bool
}

// open lets a browser connect to the collab service. schemaVersion is the one of its editor.
func (s *Service) open(ctx context.Context, user httpapi.User, actor authz.Actor, ownerType string, ownerID uuid.UUID, schemaVersion int) (opened session, err error) {
	shared, ok := s.shared[ownerType]
	if !ok {
		return opened, httpapi.NotFound()
	}
	var stored row
	err = s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		if _, opened.Write, err = shared.TextAccess(ctx, tx, actor, ownerID); err != nil {
			return err
		}
		stored, err = store.New(tx).GetDocument(ctx, store.GetDocumentParams{WorkspaceID: actor.WorkspaceID, OwnerType: ownerType, OwnerID: ownerID})
		return err
	})
	switch {
	case err != nil:
		return opened, err
	case s.collab == nil:
		return opened, errMissing
	case schemaVersion != editorschema.Version():
		return opened, errOutdatedPage // an old editor would drop the blocks that it does not know (AD-14)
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

// replace gives a text that people edit together a new content. Whoever has it open sees that at once.
func (s *Service) replace(ctx context.Context, actor authz.Actor, shared Shared, ownerType string, ownerID uuid.UUID, in input) (d Document, err error) {
	if _, _, err := in.check(); err != nil {
		return d, err
	}
	var stored row
	if err := s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		_, write, err := shared.TextAccess(ctx, tx, actor, ownerID)
		if err == nil && !write {
			err = errReadOnly
		}
		if err != nil {
			return err
		}
		stored, err = store.New(tx).GetDocument(ctx, store.GetDocumentParams{WorkspaceID: actor.WorkspaceID, OwnerType: ownerType, OwnerID: ownerID})
		return err
	}); err != nil {
		return d, err
	}
	if s.collab == nil {
		return d, errMissing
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
	shared, known := s.shared[owners[at].OwnerType]
	if !known {
		return false, false, nil
	}
	_, write, err = shared.TextAccess(ctx, tx, actor, owners[at].OwnerID)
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
			changed, err := q.SetFirstState(ctx, store.SetFirstStateParams{WorkspaceID: workspaceID, ID: id, State: in.State})
			if err != nil {
				return err
			}
			if changed == 0 {
				return refusedState(ctx, q, workspaceID, id)
			}
			version = in.Version
			return nil
		}
		saved, err := q.SetState(ctx, params)
		if errors.Is(err, pgx.ErrNoRows) {
			return refusedState(ctx, q, workspaceID, id)
		}
		if err != nil {
			return err
		}
		version = saved.Version
		if shared, ok := s.shared[saved.OwnerType]; ok && params.Blocks != nil {
			if err := shared.TextKept(ctx, tx, workspaceID, saved.OwnerID, in.UserIDs, editorschema.EmbedsOf(in.Content)); err != nil {
				return err
			}
		}
		return s.tell(ctx, tx, workspaceID, id, in, saved)
	})
	return version, err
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
	shared, ok := s.shared[saved.OwnerType]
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
			if projectID, err = shared.TextProject(ctx, tx, workspaceID, saved.OwnerID); err != nil {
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
