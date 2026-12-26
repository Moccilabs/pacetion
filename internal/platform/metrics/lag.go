package metrics

import (
	"strconv"
	"strings"
	"sync"
	"time"
)

// maxSamples keeps the memory of lag small while the archive stands still for days.
const maxSamples = 2048

// position is how far the write-ahead log and its archive reach, in bytes since the beginning.
type position struct {
	written, archived int64
	// archivedAt is when the last part arrived in the archive.
	archivedAt time.Time
}

func (n numbers) position() position {
	p := position{written: n.Written, archivedAt: n.ArchivedAt}
	if n.Archived != nil {
		p.archived = segmentEnd(*n.Archived, n.SegmentSize)
	}
	return p
}

// segmentEnd returns where a file of the write-ahead log ends. Its name has the timeline, the upper 32
// bits of the position and the number of the segment below that, each with 8 hexadecimal digits. It
// returns 0 for the history of a timeline, which has no position, and for the last part of a timeline that
// was left, because the new one goes on in the middle of it.
func segmentEnd(name string, size int64) int64 {
	if len(name) < 24 || strings.HasSuffix(name, ".partial") {
		return 0
	}
	high, err1 := strconv.ParseInt(name[8:16], 16, 64)
	segment, err2 := strconv.ParseInt(name[16:24], 16, 64)
	if err1 != nil || err2 != nil {
		return 0
	}
	return high<<32 + (segment+1)*size
}

// lag finds out how old the oldest change is that is not in the archive. PostgreSQL only knows when the
// last part arrived there. That says little while many parts wait, because then one arrives every
// moment, or after a quiet night. So this remembers when the log had reached which position.
type lag struct {
	mu       sync.Mutex
	archived int64    // 0 while nobody knows how far the archive reaches
	first    int64    // how far the log reached at the first call
	seen     []sample // from old to new
}

type sample struct {
	at      time.Time
	written int64
}

// observe returns the age of the oldest change that is not in the archive, and how many bytes wait. The
// age is at most too high by the time since the call before.
//
// After a crash or a restore, PostgreSQL does not know how far its archive reaches until the next part
// arrives. Until then, only what was written since the first call waits, and its age counts from the
// start of the server.
func (l *lag) observe(now time.Time, p position) (behind time.Duration, waiting int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.seen) > 0 && p.written < l.seen[len(l.seen)-1].written {
		// The log never gets shorter: this is an earlier state of the database, which somebody restored.
		l.seen, l.archived = nil, 0
	}
	if len(l.seen) == 0 {
		// The process has just started. What is not in the archive is from after the last part.
		l.seen = append(l.seen, sample{at: p.archivedAt})
		l.first = p.written
	}
	// The history of a timeline says nothing about the position, so the last one that is known counts.
	l.archived = max(l.archived, p.archived)
	l.seen = append(l.seen, sample{at: now, written: p.written})
	// Everything that was written at the time of the newest sample below the archive is in there.
	newest := 0
	for i, s := range l.seen {
		if s.written <= l.archived {
			newest = i
		}
	}
	l.seen = l.seen[newest:]
	if len(l.seen) > maxSamples {
		l.thin()
	}
	known := l.archived
	if known == 0 {
		known = l.first
	}
	if p.written <= known {
		return 0, 0
	}
	return max(now.Sub(l.seen[0].at), 0), p.written - known
}

// thin forgets every other sample, but not the oldest one.
func (l *lag) thin() {
	kept := l.seen[:0]
	for i, s := range l.seen {
		if i%2 == 0 {
			kept = append(kept, s)
		}
	}
	l.seen = kept
}
