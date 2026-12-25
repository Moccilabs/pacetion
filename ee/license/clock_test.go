package license

import (
	"testing"
	"testing/synctest"
	"time"
)

func TestTheClockRisesNoFasterThanTimePasses(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		start := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
		var c clock
		c.observe(start)
		time.Sleep(3 * time.Hour)
		c.observe(start) // nothing was stored in the meantime
		if got := c.limit().Sub(start); got != 3*time.Hour {
			t.Errorf("after 3 hours the clock may rise by %v", got)
		}
		// Another process, which has been running for longer, was further.
		c.observe(start.Add(24 * time.Hour))
		time.Sleep(time.Hour)
		if got := c.limit().Sub(start); got != 25*time.Hour {
			t.Errorf("an hour after another process stored a day, the clock may rise to %v", got)
		}
	})
}

func TestLaterTimeCounts(t *testing.T) {
	t.Parallel()
	ends := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	for name, tc := range map[string]struct {
		database, latest time.Duration // compared with the end
		want             string
		soon             bool
	}{
		"long before":            {-31 * 24 * time.Hour, -31 * 24 * time.Hour, "active", false},
		"30 days before":         {-30 * 24 * time.Hour, -31 * 24 * time.Hour, "active", true},
		"just before":            {-time.Minute, -time.Hour, "active", true},
		"over":                   {time.Minute, -time.Hour, "ended", false},
		"over, clock set back":   {-300 * 24 * time.Hour, time.Minute, "ended", false},
		"set back, not yet over": {-300 * 24 * time.Hour, -time.Hour, "active", true},
	} {
		i := &installed{License: License{Ends: ends}, valid: true, databaseTime: ends.Add(tc.database), latest: ends.Add(tc.latest), readAt: time.Now()}
		if string(i.state()) != tc.want || i.endsSoon() != tc.soon {
			t.Errorf("%s: %s, ends soon: %t", name, i.state(), i.endsSoon())
		}
	}
}
