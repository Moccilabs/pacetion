package planning

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/Moccilabs/pacetion/internal/planning/store"
)

// E06-REQ-03
func TestStateOf(t *testing.T) {
	t.Parallel()
	day := func(text string) pgtype.Date {
		at, err := time.Parse(time.DateOnly, text)
		if err != nil {
			t.Fatal(err)
		}
		return pgtype.Date{Time: at, Valid: true}
	}
	completed := time.Now()
	for _, tc := range []struct {
		today     string
		completed *time.Time
		want      string
	}{
		{"2026-11-03", nil, "upcoming"}, {"2026-11-04", nil, "active"}, {"2026-11-17", nil, "active"}, {"2026-11-19", nil, "active"},
		{"2026-11-10", &completed, "completed"}, {"2026-11-19", &completed, "completed"},
	} {
		row := store.Cycle{StartsOn: day("2026-11-04"), EndsOn: day("2026-11-17"), CompletedAt: tc.completed}
		if got := stateOf(row, day(tc.today).Time); got != tc.want {
			t.Errorf("on %s: %s, want %s", tc.today, got, tc.want)
		}
	}
}
