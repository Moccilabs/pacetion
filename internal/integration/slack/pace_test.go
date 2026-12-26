package slack

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
)

// E13-REQ-06: one message per second and conversation, a few at once for a connection, and a pause
// when Slack asks for one.
func TestPace(t *testing.T) {
	t.Parallel()
	p, now := newPace(), time.Now()
	acme, globex := uuid.New(), uuid.New()
	people := make([]recipient, perConnection+1)
	for n := range people {
		people[n] = recipient{acme, uuid.New()}
	}
	enter := func(to recipient, want time.Duration) {
		t.Helper()
		if got := p.enter(to, now); got != want {
			t.Errorf("wait for %v, want %v", got, want)
		}
	}
	for _, to := range people[:perConnection] {
		enter(to, 0)
	}
	enter(people[perConnection], time.Second) // too many at once
	other := recipient{globex, uuid.New()}
	enter(other, 0) // another workspace does not wait for them
	enter(other, time.Second)
	p.leave(other, now)
	enter(other, time.Second) // the same conversation
	now = now.Add(600 * time.Millisecond)
	enter(other, 400*time.Millisecond)
	now = now.Add(400 * time.Millisecond)
	enter(other, 0)
	p.leave(people[0], now)
	enter(people[perConnection], 0)

	if p.isGood(globex, now) {
		t.Error("nobody has asked Slack yet")
	}
	p.learn(globex, now, nil)
	p.learn(globex, now, refusal("users_not_found")) // that is an answer
	if !p.isGood(globex, now) || p.isGood(acme, now) || p.isGood(globex, now.Add(goodFor)) {
		t.Error("a good answer counts for a minute, for its own connection")
	}
	p.learn(globex, now, pauseError(7*time.Second))
	p.leave(other, now)
	enter(other, 7*time.Second)
	enter(recipient{globex, uuid.New()}, 7*time.Second)
	now = now.Add(7 * time.Second)
	enter(other, 0)
	p.learn(globex, now, errUnclear)
	if p.isGood(globex, now) {
		t.Error("Slack has failed")
	}
	p.learn(globex, now, nil)
	p.learn(globex, now, refusal("internal_error"))
	if p.isGood(globex, now) {
		t.Error("Slack has failed, although it has answered")
	}
	if len(p.paused) != 0 || len(p.next) > 1 {
		t.Errorf("remembers %v and %v", p.paused, p.next)
	}
}

func TestProblems(t *testing.T) {
	t.Parallel()
	for err, want := range map[error]string{
		refusal("token_revoked"): problemToken, refusal("invalid_auth"): problemToken, refusal("missing_scope"): problemPermission,
		refusal("channel_not_found"): "", refusal("org_login_required"): "", errUnclear: "", pauseError(time.Second): "",
	} {
		if got, ok := problemOf(errors.Join(err)); got != want || ok != (want != "") {
			t.Errorf("%v is %q, want %q", err, got, want)
		}
	}
	for err, want := range map[error]bool{errNotSent: true, refusal("service_unavailable"): true, refusal("org_login_required"): true, refusal("internal_error"): false, errUnclear: false} {
		if got := isUnsent(err); got != want {
			t.Errorf("%v: %v", err, got)
		}
	}
}
