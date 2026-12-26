package slack

import (
	"errors"
	"maps"
	"sync"
	"time"

	"github.com/google/uuid"
)

const (
	// perConnection is how many messages of one connection go out at the same time, so that a
	// workspace with many of them never keeps the others waiting.
	perConnection = 3
	// betweenMessages is what Slack asks for in one conversation.
	betweenMessages = time.Second
	// goodFor is how long Slack counts as working after a good answer.
	goodFor = time.Minute
)

type recipient struct{ connection, user uuid.UUID }

// pace keeps to the limits of Slack. Every process has its own: when there are several, Slack asks
// one of them to wait now and then.
type pace struct {
	mu     sync.Mutex
	busy   map[uuid.UUID]int       // how many messages are going out
	alone  map[recipient]bool      // whether one of them is to this person
	paused map[uuid.UUID]time.Time // until when Slack wants to be left alone
	next   map[recipient]time.Time // when the next message may go out
	good   map[uuid.UUID]time.Time // when Slack answered last
}

func newPace() *pace {
	return &pace{busy: map[uuid.UUID]int{}, alone: map[recipient]bool{}, paused: map[uuid.UUID]time.Time{}, next: map[recipient]time.Time{}, good: map[uuid.UUID]time.Time{}}
}

// enter returns how long to wait before a message can go out. When that is 0, the caller sends it now,
// and calls leave afterwards.
func (p *pace) enter(to recipient, now time.Time) (wait time.Duration) {
	p.mu.Lock()
	defer p.mu.Unlock()
	wait = max(p.paused[to.connection].Sub(now), p.next[to].Sub(now), 0)
	if wait == 0 && (p.alone[to] || p.busy[to.connection] >= perConnection) {
		wait = betweenMessages
	}
	if wait > 0 {
		return wait
	}
	over := func(at time.Time) bool { return !at.After(now) }
	maps.DeleteFunc(p.next, func(_ recipient, at time.Time) bool { return over(at) })
	maps.DeleteFunc(p.paused, func(_ uuid.UUID, at time.Time) bool { return over(at) })
	p.busy[to.connection]++
	p.alone[to] = true
	return 0
}

func (p *pace) leave(to recipient, now time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.busy[to.connection]--; p.busy[to.connection] == 0 {
		delete(p.busy, to.connection)
	}
	delete(p.alone, to)
	p.next[to] = now.Add(betweenMessages)
}

// learn remembers how Slack has answered. Saying no is an answer, too, unless it is Slack that fails.
func (p *pace) learn(connection uuid.UUID, now time.Time, err error) {
	var no refusal
	p.mu.Lock()
	defer p.mu.Unlock()
	if pause, ok := after(err); ok {
		p.paused[connection] = now.Add(pause)
		return
	}
	if err != nil && (!errors.As(err, &no) || isFailure(err)) {
		delete(p.good, connection)
		return
	}
	p.good[connection] = now
}

// isGood reports whether Slack has answered a short time ago, and not failed since.
func (p *pace) isGood(connection uuid.UUID, now time.Time) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	at, ok := p.good[connection]
	return ok && now.Sub(at) < goodFor
}
