// Package live tells open pages that something has changed, so that they load it again (AD-5).
//
// A Hub keeps one connection to the database for the whole process and hands what it hears
// on that connection to every stream. Each stream is one browser that looks at one workspace,
// and decides itself what its user may learn of (INV-1).
package live

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/Moccilabs/pacetion/internal/platform/event"
	"github.com/Moccilabs/pacetion/internal/platform/tenancy"
)

const (
	// A stream that is this many signals behind ends. The browser connects again and loads everything.
	maxBehind = 256
	// A connection that has been silent for this long has to prove that it still works.
	maxSilence     = 20 * time.Second
	connectTimeout = 10 * time.Second
	minRetry       = 250 * time.Millisecond
	maxRetry       = 5 * time.Second
)

// missed takes the place of the signals that a stream may have missed.
const missed event.Type = "missed"

// Hub hands out the signals of the installation. It has to be started, and closed at the end.
type Hub struct {
	database *pgx.ConnConfig
	db       *tenancy.DB
	log      *slog.Logger

	mu      sync.Mutex
	streams map[*stream]struct{}
	closed  bool

	listeners map[event.Type][]func() // only written before the start
	onAccess  []func()                // the same

	stop context.CancelFunc
	done chan struct{}
}

// stream is what one browser still has to get. The channels are only closed or written to
// while Hub.mu is held.
type stream struct {
	userID, workspaceID uuid.UUID
	signals             chan event.Signal // closed when the stream ends
}

// New returns a hub that listens to the database with a connection of its own.
func New(database *pgx.ConnConfig, db *tenancy.DB, log *slog.Logger) *Hub {
	return &Hub{database: database, db: db, log: log, streams: map[*stream]struct{}{}, listeners: map[event.Type][]func(){}, done: make(chan struct{})}
}

// On calls fn for every signal of a type that is about the whole installation, and whenever one
// may have been missed. It has to come before Start, and fn must not wait for anything.
func (h *Hub) On(t event.Type, fn func()) {
	h.listeners[t] = append(h.listeners[t], fn)
}

// OnAccess calls fn whenever somebody may have lost access to something, with the same rules as On.
func (h *Hub) OnAccess(fn func()) { h.onAccess = append(h.onAccess, fn) }

// Start connects in the background, and again whenever the connection breaks.
func (h *Hub) Start() {
	ctx, stop := context.WithCancel(context.Background())
	h.stop = stop
	go func() {
		defer close(h.done)
		h.run(ctx)
	}()
}

// Close ends all streams, and new ones right away. It has to come before the server waits for
// its running requests. Closing twice, or without a start, is fine.
func (h *Hub) Close() {
	h.mu.Lock()
	h.closed = true
	for s := range h.streams {
		h.end(s)
	}
	h.mu.Unlock()
	if h.stop != nil {
		h.stop()
		<-h.done
	}
}

func (h *Hub) run(ctx context.Context) {
	retry := minRetry
	for failing := false; ; {
		err := h.listen(ctx, func() {
			if failing {
				h.log.InfoContext(ctx, "live updates work again")
			}
			failing, retry = false, minRetry
		})
		if ctx.Err() != nil {
			return
		}
		if !failing {
			h.log.WarnContext(ctx, "live updates stopped: no connection to the database, trying again", "error", err)
		}
		failing = true
		select {
		case <-ctx.Done():
			return
		case <-time.After(retry):
		}
		retry = min(2*retry, maxRetry)
	}
}

// listen passes on what the database announces until the connection breaks.
func (h *Hub) listen(ctx context.Context, onReady func()) error {
	conn, err := connect(ctx, h.database)
	if err != nil {
		return err
	}
	defer func() {
		closing, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer cancel()
		_ = conn.Close(closing)
	}()
	onReady()
	// Nobody knows what happened while there was no connection.
	h.publish(event.Signal{Type: missed})
	for {
		waiting, cancel := context.WithTimeout(ctx, maxSilence)
		notification, err := conn.WaitForNotification(waiting)
		cancel()
		switch {
		case ctx.Err() != nil:
			return ctx.Err()
		case pgconn.Timeout(err):
			checking, cancel := context.WithTimeout(ctx, connectTimeout)
			err = conn.Ping(checking)
			cancel()
			if err != nil {
				return err
			}
			continue
		case err != nil:
			return err
		}
		var signal event.Signal
		if err := json.Unmarshal([]byte(notification.Payload), &signal); err != nil {
			h.log.WarnContext(ctx, "a signal is not readable", "error", err)
			signal = event.Signal{Type: missed}
		}
		h.publish(signal)
	}
}

func connect(ctx context.Context, database *pgx.ConnConfig) (*pgx.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()
	conn, err := pgx.ConnectConfig(ctx, database.Copy())
	if err != nil {
		return nil, err
	}
	if _, err := conn.Exec(ctx, "LISTEN "+event.Channel); err != nil {
		return nil, errors.Join(fmt.Errorf("listen: %w", err), conn.Close(ctx))
	}
	return conn, nil
}

// publish gives a signal to every stream that it could be for. It never waits for a stream.
func (h *Hub) publish(signal event.Signal) {
	for t, listeners := range h.listeners {
		if signal.Type == t || signal.Type == missed {
			for _, fn := range listeners {
				fn()
			}
		}
	}
	// Nobody has other rights after a page was archived, but whoever has it open loses it. The description of
	// a work item can only be read from then on.
	if changesAccess(signal.Type) || signal.Type == event.PageArchived || signal.Type == event.WorkItemArchived {
		for _, fn := range h.onAccess {
			fn()
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for s := range h.streams {
		switch signal.Type {
		case missed:
		case event.SessionEnded:
			if signal.UserID != s.userID {
				continue
			}
		default:
			if signal.WorkspaceID != s.workspaceID || signal.UserID != uuid.Nil && signal.UserID != s.userID {
				continue
			}
		}
		select {
		case s.signals <- signal:
		default:
			h.end(s)
		}
	}
}

func (h *Hub) join(userID, workspaceID uuid.UUID) *stream {
	s := &stream{userID: userID, workspaceID: workspaceID, signals: make(chan event.Signal, maxBehind)}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.streams[s] = struct{}{}
	if h.closed {
		h.end(s)
	}
	return s
}

func (h *Hub) leave(s *stream) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.end(s)
}

// end needs h.mu.
func (h *Hub) end(s *stream) {
	if _, ok := h.streams[s]; ok {
		delete(h.streams, s)
		close(s.signals)
	}
}
