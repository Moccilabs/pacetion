package notify

import (
	"testing"
	"time"
	_ "time/tzdata"
)

// E04-REQ-14
func TestIsDayBefore(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, day, timezone, from, until string }{
		{"UTC", "2026-11-25", "UTC", "2026-11-24T09:00:00Z", "2026-11-25T00:00:00Z"},
		{"east of UTC", "2026-11-25", "Asia/Jakarta", "2026-11-24T02:00:00Z", "2026-11-24T17:00:00Z"},
		{"west of UTC", "2026-11-25", "America/Los_Angeles", "2026-11-24T17:00:00Z", "2026-11-25T08:00:00Z"},
		{"the first to reach a day", "2026-11-25", "Pacific/Kiritimati", "2026-11-23T19:00:00Z", "2026-11-24T10:00:00Z"},
		{"the last to reach a day", "2026-11-25", "Pacific/Pago_Pago", "2026-11-24T20:00:00Z", "2026-11-25T11:00:00Z"},
		{"three quarters of an hour", "2026-11-25", "Asia/Kathmandu", "2026-11-24T03:15:00Z", "2026-11-24T18:15:00Z"},
		// Europe sets its clocks back at 01:00 UTC on 25 October, and forward on 29 March.
		{"the day before winter time", "2026-10-25", "Europe/Berlin", "2026-10-24T07:00:00Z", "2026-10-24T22:00:00Z"},
		{"the first day of winter time", "2026-10-26", "Europe/Berlin", "2026-10-25T08:00:00Z", "2026-10-25T23:00:00Z"},
		{"the first day of summer time", "2026-03-30", "Europe/Berlin", "2026-03-29T07:00:00Z", "2026-03-29T22:00:00Z"},
		{"the first of a month", "2027-01-01", "UTC", "2026-12-31T09:00:00Z", "2027-01-01T00:00:00Z"},
		{"a timezone that is gone", "2026-11-25", "Mars/Olympus", "2026-11-24T09:00:00Z", "2026-11-25T00:00:00Z"},
	} {
		day, err := time.Parse(time.DateOnly, tc.day)
		if err != nil {
			t.Fatal(err)
		}
		from, until := at(t, tc.from), at(t, tc.until)
		for now, want := range map[time.Time]bool{from.Add(-time.Second): false, from: true, until.Add(-time.Second): true, until: false} {
			if got := isDayBefore(day, tc.timezone, now); got != want {
				t.Errorf("%s: at %s it is %v, want %v", tc.name, now.Format(time.RFC3339), got, want)
			}
		}
	}
}

func at(t *testing.T, text string) time.Time {
	t.Helper()
	parsed, err := time.Parse(time.RFC3339, text)
	if err != nil {
		t.Fatal(err)
	}
	return parsed
}

func TestQuarterHours(t *testing.T) {
	t.Parallel()
	for now, want := range map[string]string{"2026-11-24T08:59:59Z": "2026-11-24T09:00:00Z", "2026-11-24T09:00:00Z": "2026-11-24T09:15:00Z", "2026-11-24T23:50:00Z": "2026-11-25T00:00:00Z"} {
		if got := (quarterHours{}).Next(at(t, now)); !got.Equal(at(t, want)) {
			t.Errorf("after %s comes %s, want %s", now, got, want)
		}
	}
}
