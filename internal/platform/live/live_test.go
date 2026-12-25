package live

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"testing/synctest"
	"time"

	"github.com/danielgtaylor/huma/v2/sse"
	"github.com/google/uuid"

	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/event"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
)

var workspace, project = uuid.New(), uuid.New()

// page is one stream without a network or a database.
type page struct {
	hub    *Hub
	access struct {
		actor authz.Actor
		ok    bool
		err   error
	}
	got   []any // signals and resets
	beats int
	slow  bool
	done  bool
}

func open(t *testing.T, role authz.Role, projects ...uuid.UUID) *page {
	t.Helper()
	actor := authz.Actor{UserID: uuid.New(), WorkspaceID: workspace, Role: role, Projects: projects}
	return join(t, actor, actor, 0)
}

// join opens a stream for a page that was loaded some time ago. The access of the user may have
// changed since the request was checked.
func join(t *testing.T, before, now authz.Actor, ago time.Duration) *page {
	t.Helper()
	p := &page{hub: New(nil, nil, slog.New(slog.DiscardHandler))}
	p.access.actor = now
	p.access.ok = true
	ctx, cancel := context.WithCancel(t.Context())
	go func() {
		p.hub.follow(ctx, httpapi.User{ID: now.UserID}, before, ago,
			func(context.Context, httpapi.User, uuid.UUID) (authz.Actor, bool, error) {
				return p.access.actor, p.access.ok, p.access.err
			},
			func(m sse.Message) error {
				if m.Data == any(heartbeatBody{}) {
					p.beats++
				} else if m.Data != nil {
					p.got = append(p.got, m.Data)
				}
				if p.slow {
					time.Sleep(time.Second)
				}
				return nil
			})
		p.done = true
	}()
	t.Cleanup(cancel)
	synctest.Wait()
	return p
}

func (p *page) publish(types ...event.Type) {
	for _, t := range types {
		p.hub.publish(event.Signal{ID: uuid.New(), WorkspaceID: workspace, Type: t, SubjectID: uuid.New()})
	}
	synctest.Wait()
}

// E02-REQ-24: a session that runs out sends no signal, so the heartbeat has to notice it.
func TestTheHeartbeatChecksTheAccess(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		p := open(t, authz.Guest)
		time.Sleep(10*heartbeat + time.Second)
		if p.done || len(p.got) != 0 || p.beats != 10 {
			t.Fatalf("a quiet stream has ended (%t), got %v or %d heartbeats", p.done, p.got, p.beats)
		}
		p.access.actor.Projects = []uuid.UUID{project}
		time.Sleep(heartbeat + time.Second)
		if len(p.got) != 1 || p.got[0] != any(resetBody{}) {
			t.Errorf("got %v after the access changed", p.got)
		}
		p.access.ok = false
		time.Sleep(heartbeat + time.Second)
		if !p.done {
			t.Error("the stream survives the session")
		}
	})
}

// E02-REQ-24: there is no database here, so none of these can come from a search.
func TestStreamsStartWithAReset(t *testing.T) {
	t.Parallel()
	guest := authz.Actor{UserID: uuid.New(), WorkspaceID: workspace, Role: authz.Guest}
	shared := guest
	shared.Projects = []uuid.UUID{project}
	for name, c := range map[string]struct {
		before authz.Actor
		ago    time.Duration
		want   int
	}{
		"nothing changed":        {guest, 0, 0},
		"access has just ended":  {shared, 0, 1},
		"also for a recent page": {shared, time.Second, 1},
		"a very old page":        {guest, maxSearch + time.Millisecond, 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				if p := join(t, c.before, guest, c.ago); p.done || len(p.got) != c.want {
					t.Errorf("ended: %t, got %v, want %d resets", p.done, p.got, c.want)
				}
			})
		})
	}
}

// When nobody can tell who may see a change, nobody learns of it (INV-1).
func TestStreamsEndWhenTheAccessIsUnknown(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		p := open(t, authz.Member)
		p.access.err = errors.New("no database")
		p.publish(event.ProjectUpdated)
		if !p.done || len(p.got) != 0 {
			t.Errorf("ended: %t, got %v", p.done, p.got)
		}
	})
}

func TestSlowStreamsEnd(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		p := open(t, authz.Member)
		p.slow = true
		for range maxBehind + 2 {
			p.publish(event.LabelCreated)
		}
		if len(p.hub.streams) != 0 {
			t.Error("the hub still collects signals for a browser that does not read them")
		}
		time.Sleep(time.Hour)
		if !p.done {
			t.Error("the stream goes on although signals are missing")
		}
	})
}

// INV-1: what belongs to no project reaches only those who could also load it.
func TestAudience(t *testing.T) {
	t.Parallel()
	all := []event.Type{
		event.WorkspaceUpdated, event.LabelUpdated, event.MemberJoined, event.InviteCreated, event.JoinLinkCreated, "secret.created",
	}
	for role, want := range map[authz.Role]int{authz.Guest: 2, authz.Member: 3, authz.Admin: 5, authz.Owner: 5, "nobody": 0} {
		got := 0
		for _, t := range all {
			if maySee(authz.Actor{WorkspaceID: workspace, Role: role}, event.Signal{WorkspaceID: workspace, Type: t}) {
				got++
			}
		}
		if got != want {
			t.Errorf("%s learns of %d kinds, want %d", role, got, want)
		}
	}
	// A signal about a project never falls back to the rules for the workspace.
	guest := authz.Actor{WorkspaceID: workspace, Role: authz.Guest, Projects: []uuid.UUID{uuid.New()}}
	if maySee(guest, event.Signal{WorkspaceID: workspace, ProjectID: project, Type: event.LabelUpdated}) {
		t.Error("a guest learns of a project that is not shared")
	}
}

// INV-1: whoever sees only one side of a link does not learn that there is one.
func TestAudienceOfTwoProjects(t *testing.T) {
	t.Parallel()
	other := uuid.New()
	link := event.Signal{WorkspaceID: workspace, ProjectID: project, OtherProjectID: other, Type: event.WorkItemLinked}
	for name, tc := range map[string]struct {
		projects []uuid.UUID
		want     bool
	}{"both": {[]uuid.UUID{project, other}, true}, "one": {[]uuid.UUID{project}, false}, "the other": {[]uuid.UUID{other}, false}} {
		if got := maySee(authz.Actor{WorkspaceID: workspace, Role: authz.Guest, Projects: tc.projects}, link); got != tc.want {
			t.Errorf("who sees %s learns of a link: %v", name, got)
		}
	}
}

func TestClosedHubsEndNewStreams(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		p := open(t, authz.Member)
		p.hub.Close()
		p.hub.Close()
		synctest.Wait()
		if _, open := <-p.hub.join(uuid.New(), workspace).signals; open || !p.done {
			t.Error("a stream survives the end of the hub")
		}
	})
}
