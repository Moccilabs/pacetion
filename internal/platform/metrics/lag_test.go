package metrics

import (
	"fmt"
	"testing"
	"time"
)

const segment = 16 << 20

func TestSegmentEnd(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]int64{
		"000000010000000000000001":                 2 * segment,
		"0000000200000003000000FF":                 4 << 32,
		"00000001000000000000000A.00000028.backup": 11 * segment,
		"00000002.history":                         0,
		"000000010000000000000001.partial":         0,
		"":                                         0,
	} {
		if got := segmentEnd(name, segment); got != want {
			t.Errorf("%q ends at %d, want %d", name, got, want)
		}
	}
}

// E17-REQ-13: the lag is the age of the oldest change that would be lost.
func TestLag(t *testing.T) {
	t.Parallel()
	start := time.Date(2026, 12, 26, 3, 0, 0, 0, time.UTC)
	at := func(seconds int) time.Time { return start.Add(time.Duration(seconds) * time.Second) }
	type step struct {
		at                int
		written, archived int64
		archivedAt        int
		want              int // seconds
	}
	for name, steps := range map[string][]step{
		"everything arrives": {{0, 100, 100, 0, 0}, {15, 200, 200, 14, 0}, {30, 300, 300, 29, 0}},
		"the archive stops": {
			{0, 100, 100, 0, 0}, {15, 150, 100, 0, 15}, {30, 160, 100, 0, 30}, {300, 900, 100, 0, 300},
			{315, 900, 900, 310, 0}, // it is back and has everything
		},
		"nobody works at night": {{0, 100, 100, 0, 0}, {36000, 100, 100, 0, 0}, {36015, 101, 100, 0, 15}},
		// The last part has just arrived, but it is an old one.
		"it catches up slowly": {
			{0, 100, 100, 0, 0}, {100, 200, 100, 0, 100}, {200, 300, 100, 0, 200}, {210, 310, 200, 209, 110}, {220, 320, 300, 219, 20}, {230, 330, 330, 229, 0},
		},
		"the app starts while the archive stands still": {{1000, 500, 100, 0, 1000}, {1015, 600, 100, 0, 1015}, {1030, 600, 600, 1029, 0}},
		"the history of a timeline has no position":     {{0, 100, 100, 0, 0}, {15, 150, 0, 14, 15}, {30, 150, 150, 29, 0}},
		// PostgreSQL started at 10, and says nothing about its archive.
		"an earlier state was restored": {{0, 900, 900, 0, 0}, {15, 300, 0, 10, 0}, {20, 305, 0, 10, 10}, {30, 310, 310, 29, 0}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var l lag
			for _, s := range steps {
				got, waiting := l.observe(at(s.at), position{written: s.written, archived: s.archived, archivedAt: at(s.archivedAt)})
				if got != time.Duration(s.want)*time.Second {
					t.Errorf("after %d s: the lag is %s, want %d s", s.at, got, s.want)
				}
				if (waiting > 0) != (s.want > 0) {
					t.Errorf("after %d s: %d bytes wait", s.at, waiting)
				}
			}
		})
	}
}

// After a crash PostgreSQL has forgotten its last part, and after a restore the last one is the history of
// a timeline. An app that starts then must not think that the whole log waits.
func TestLagOfANewProcessWithoutAPosition(t *testing.T) {
	t.Parallel()
	start := time.Date(2026, 12, 26, 3, 0, 0, 0, time.UTC)
	const written = 700 << 30
	history := "00000003.history"
	for name, last := range map[string]*string{"nothing arrived yet": nil, "a history arrived": &history} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var l lag
			for _, s := range []struct {
				at      time.Duration
				written int64
				behind  time.Duration
				waiting int64
			}{{5 * time.Second, written, 0, 0}, {20 * time.Second, written + 100, 20 * time.Second, 100}, {200 * time.Second, written + 300, 200 * time.Second, 300}} {
				p := numbers{Written: s.written, SegmentSize: segment, Archived: last, ArchivedAt: start}.position()
				if behind, waiting := l.observe(start.Add(s.at), p); behind != s.behind || waiting != s.waiting {
					t.Errorf("after %s: %s and %d bytes, want %s and %d", s.at, behind, waiting, s.behind, s.waiting)
				}
			}
			// The first part arrives, and from then on its position counts.
			arrived := fmt.Sprintf("00000003%08X%08X", written>>32, 0)
			p := numbers{Written: written + segment + 50, SegmentSize: segment, Archived: &arrived, ArchivedAt: start.Add(210 * time.Second)}.position()
			if behind, waiting := l.observe(start.Add(215*time.Second), p); behind != 15*time.Second || waiting != 50 {
				t.Errorf("after the first part: %s and %d bytes", behind, waiting)
			}
		})
	}
}

// Weeks without an archive must not fill the memory, or make the lag look smaller.
func TestLagNeedsLittleMemory(t *testing.T) {
	t.Parallel()
	var l lag
	start := time.Date(2026, 12, 26, 3, 0, 0, 0, time.UTC)
	l.observe(start, position{written: 1, archived: 1, archivedAt: start})
	const days = 21
	for i := range days * 24 * 60 * 4 {
		now := start.Add(time.Duration(i+1) * 15 * time.Second)
		if got, _ := l.observe(now, position{written: int64(i + 2), archived: 1, archivedAt: start}); got != now.Sub(start) {
			t.Fatalf("the lag is %s after %s", got, now.Sub(start))
		}
	}
	if len(l.seen) > maxSamples+1 {
		t.Errorf("%d samples", len(l.seen))
	}
}
