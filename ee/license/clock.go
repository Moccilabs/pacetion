package license

import (
	"sync"
	"time"
)

// clock limits how far the stored latest time may rise: by one day per day that this process has
// been running. So a clock that is far in the future for a moment ends no license for good. The
// time during which Pacetion did not run is not made up for: after a clock is set back, an ended
// license can be valid again for at most that long.
type clock struct {
	mu     sync.Mutex
	latest time.Time // the stored value when it was read at readAt
	readAt time.Time // on the monotonic clock of this process
}

// observe takes in the stored value. It only matters the first time, and when another process has
// raised it further than this one would.
func (c *clock) observe(latest time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.readAt.IsZero() || latest.After(c.reachable()) {
		c.latest, c.readAt = latest, time.Now()
	}
}

// reachable needs c.mu.
func (c *clock) reachable() time.Time { return c.latest.Add(time.Since(c.readAt)) }

// limit returns the time that must not be passed.
func (c *clock) limit() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.reachable()
}
