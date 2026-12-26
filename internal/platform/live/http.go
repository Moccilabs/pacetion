package live

import (
	"bytes"
	"context"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/danielgtaylor/huma/v2/sse"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/event"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
)

const (
	// heartbeat keeps proxies from closing a quiet stream, and shows browsers that it still
	// works. Access is checked as often, because running out of time ends a session without
	// any signal.
	heartbeat = 25 * time.Second
	// retry is how long a browser waits before it connects again.
	retry        = time.Second
	checkTimeout = 10 * time.Second
	// overlap allows for changes that began before a page was loaded and were saved after.
	overlap = 2 * time.Second
	// maxSearch is how far back a new stream looks for changes. For an older page the answer is
	// hardly ever no, so it loads again without a search.
	maxSearch = time.Hour
)

// Access returns the user with the role and the projects that they have now. ok is false when
// they are signed out or no longer in the workspace.
type Access func(ctx context.Context, user httpapi.User, workspaceID uuid.UUID) (actor authz.Actor, ok bool, err error)

type eventsInput struct {
	Slug      string `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	LoadedAgo int    `query:"loaded_ago" minimum:"0" doc:"How many milliseconds ago the client began to load what it shows. If something has changed since then, the stream starts with a reset. For more than an hour it always does."`
}

type signalBody struct {
	ID        uuid.UUID  `json:"id" doc:"The ID of the event. inbox.changed, subscription.changed and favorites.changed have one of their own."`
	Type      event.Type `json:"type" example:"work_item.updated" doc:"What happened. Clients ignore names they do not know."`
	ProjectID *uuid.UUID `json:"project_id,omitempty" doc:"Missing for what belongs to no project."`
	SubjectID uuid.UUID  `json:"subject_id" doc:"The work item, project, person and so on that it is about. inbox.changed, subscription.changed and favorites.changed are only sent to the person they are about."`
}

type resetBody struct{}

type heartbeatBody struct{}

// Register adds the operation. members is a group from workspace.Service.MemberGroup.
func (h *Hub) Register(members huma.API, access Access) {
	sse.Register(members, huma.Operation{
		OperationID: "stream-events", Method: http.MethodGet, Path: "/events", Tags: []string{"Live updates"},
		Summary: "Follow what changes in a workspace",
		Description: "Server-sent events. A `signal` says that something changed, and only reaches people who may see it at that moment. " +
			"It carries no content: load what you show again. An import sends one for many changes of the same type. `reset` says that anything may have changed, because signals were missed " +
			"or because the user got other rights: load everything that you show again. Do the same whenever a connection was gone. " +
			"`heartbeat` comes every 25 seconds: after a minute without anything, the connection is broken, so open another one. " +
			"The stream ends when the user is signed out or removed from the workspace.",
		Errors:      []int{http.StatusUnprocessableEntity},
		Middlewares: huma.Middlewares{openEnded},
	}, map[string]any{"signal": signalBody{}, "reset": resetBody{}, "heartbeat": heartbeatBody{}}, func(ctx context.Context, in *eventsInput, send sse.Sender) {
		// Any longer time means the same, and a very long one is too much for a Duration.
		ago := time.Duration(min(in.LoadedAgo, int(maxSearch.Milliseconds())+1)) * time.Millisecond
		h.follow(ctx, httpapi.CurrentUser(ctx), httpapi.CurrentActor(ctx), ago, access, send)
	})
}

// openEnded lets a response take longer than others, and keeps proxies from collecting it.
func openEnded(ctx huma.Context, next func(huma.Context)) {
	_, w := humachi.Unwrap(ctx)
	// Without this the server ends the request once its time for reading is over.
	if err := http.NewResponseController(w).SetReadDeadline(time.Time{}); err != nil {
		panic(err)
	}
	ctx.SetHeader("X-Accel-Buffering", "no")
	next(ctx)
}

// follow sends signals until the browser goes away or the user loses access. ago says how old
// the page is, or nothing.
func (h *Hub) follow(ctx context.Context, user httpapi.User, actor authz.Actor, ago time.Duration, access Access, send sse.Sender) {
	s := h.join(user.ID, actor.WorkspaceID)
	defer h.leave(s)
	// check returns false when the stream has to end, also when nobody can tell.
	check := func() (changed, ok bool) {
		ctx, cancel := context.WithTimeout(ctx, checkTimeout)
		defer cancel()
		now, ok, err := access(ctx, user, actor.WorkspaceID)
		if err != nil || !ok {
			return false, false
		}
		changed = !sameAccess(actor, now)
		actor = now
		return changed, true
	}
	reset := sse.Message{Data: resetBody{}}

	// Access may have ended after the request was checked and before the first signal arrives.
	changed, ok := check()
	if !ok {
		return
	}
	if send(sse.Message{Comment: "connected", Retry: int(retry.Milliseconds())}) != nil {
		return
	}
	outdated := changed || ago > maxSearch
	if !outdated && ago > 0 {
		var err error
		if outdated, err = h.changedSince(ctx, actor, ago+overlap); err != nil {
			return
		}
	}
	if outdated && send(reset) != nil {
		return
	}
	beat := time.NewTicker(heartbeat)
	defer beat.Stop()
	for {
		var message sse.Message
		select {
		case <-ctx.Done():
			return
		case <-beat.C:
			changed, ok := check()
			if !ok {
				return
			}
			message.Data = heartbeatBody{}
			if changed {
				message = reset
			}
		case signal, open := <-s.signals:
			if !open {
				return
			}
			if changesAccess(signal.Type) {
				changed, ok := check()
				if !ok {
					return
				}
				if changed || signal.Type == missed {
					message = reset
					break
				}
			}
			if !maySee(actor, signal) {
				continue
			}
			body := signalBody{ID: signal.ID, Type: signal.Type, SubjectID: signal.SubjectID}
			if signal.ProjectID != uuid.Nil {
				body.ProjectID = &signal.ProjectID
			}
			message.Data = body
		}
		if send(message) != nil {
			return
		}
	}
}

// changedSince reports whether something changed that the actor may learn of, or that may have
// taken access away from them. They may not see that with the rights they have now, but the reset
// that follows does not say what it was.
func (h *Hub) changedSince(ctx context.Context, actor authz.Actor, ago time.Duration) (bool, error) {
	var latest []event.Signal
	err := h.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) (err error) {
		latest, err = event.Since(ctx, tx, actor.WorkspaceID, ago)
		return err
	})
	return slices.ContainsFunc(latest, func(s event.Signal) bool { return changesAccess(s.Type) || maySee(actor, s) }), err
}

// changesAccess reports whether what somebody may see can be different afterwards.
func changesAccess(t event.Type) bool {
	switch t {
	case missed, event.SessionEnded, event.WorkspaceArchived:
		return true
	case event.ProjectStatusesReordered:
		return false
	}
	switch subjectOf(t) {
	case "member", "project", "project_member":
		return true
	}
	return false
}

// audience says who may learn of things that belong to no project. What is not listed here
// reaches nobody.
var audience = map[string]authz.Permission{
	"workspace":   authz.WorkspaceView,
	"label":       authz.WorkspaceView,
	"member":      authz.MemberView,
	"invite":      authz.MemberManage,
	"join_link":   authz.MemberManage,
	"export":      authz.WorkspaceExport,
	"integration": authz.WorkspaceManage,
	"billing":     authz.BillingManage,
}

func maySee(actor authz.Actor, signal event.Signal) bool {
	if signal.WorkspaceID != actor.WorkspaceID {
		return false
	}
	if signal.UserID != uuid.Nil && signal.UserID != actor.UserID {
		return false
	}
	if signal.ProjectID != uuid.Nil {
		if subjectOf(signal.Type) == "import" {
			return authz.Can(actor, authz.ProjectManage, authz.Resource{WorkspaceID: actor.WorkspaceID, ProjectID: signal.ProjectID})
		}
		visible := authz.Scope(actor, authz.ProjectView)
		// A link to a project that they do not see stays unknown to them (INV-1).
		return visible.Includes(signal.ProjectID) && (signal.OtherProjectID == uuid.Nil || visible.Includes(signal.OtherProjectID))
	}
	if signal.UserID != uuid.Nil {
		return true // it belongs to no project, but to them
	}
	permission, known := audience[subjectOf(signal.Type)]
	return known && authz.Can(actor, permission, authz.Resource{WorkspaceID: actor.WorkspaceID})
}

func subjectOf(t event.Type) string {
	subject, _, _ := strings.Cut(string(t), ".")
	return subject
}

func sameAccess(a, b authz.Actor) bool {
	return a.Role == b.Role && sameProjects(a.Projects, b.Projects) && sameProjects(a.Leads, b.Leads)
}

func sameProjects(a, b []uuid.UUID) bool {
	sorted := func(ids []uuid.UUID) []uuid.UUID {
		return slices.SortedFunc(slices.Values(ids), func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	}
	return slices.Equal(sorted(a), sorted(b))
}
