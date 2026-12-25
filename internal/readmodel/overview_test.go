package readmodel

import (
	"slices"
	"testing"
	"time"
)

func TestPercentages(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ counts, want []int }{
		{[]int{0, 0, 0, 0}, []int{0, 0, 0, 0}},
		{[]int{1, 0, 0, 0}, []int{100, 0, 0, 0}},
		{[]int{1, 1, 1, 0}, []int{33, 34, 33, 0}},
		{[]int{30, 10, 6, 2}, []int{62, 21, 13, 4}}, // 62.5, 20.8, 12.5 and 4.2
		{[]int{1, 1, 1, 1}, []int{25, 25, 25, 25}},
		{[]int{999, 1, 0, 0}, []int{99, 1, 0, 0}},
		{[]int{2, 0, 0, 1}, []int{66, 0, 0, 34}},
		{[]int{0, 1, 2, 3}, []int{0, 17, 33, 50}},
	} {
		if got := percentages(tc.counts); !slices.Equal(got, tc.want) {
			t.Errorf("percentages(%v) = %v, want %v", tc.counts, got, tc.want)
		}
	}
	for a := range 12 {
		for b := range 12 {
			for c := range 12 {
				counts := []int{a, b, c, 1}
				got, sum := percentages(counts), 0
				for n, percent := range got {
					sum += percent
					if counts[n] == 0 && percent != 0 {
						t.Fatalf("percentages(%v) = %v", counts, got)
					}
				}
				if sum != 100 || got[0] != 100*a/(a+b+c+1) {
					t.Fatalf("percentages(%v) = %v", counts, got)
				}
			}
		}
	}
}

func TestTodayIn(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 24, 20, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		zones []string
		want  string
	}{
		{[]string{"", "", "UTC"}, "2026-12-24"},
		{[]string{"Asia/Jakarta", "America/New_York", "UTC"}, "2026-12-25"},
		{[]string{"", "Asia/Jakarta", "UTC"}, "2026-12-25"},
		{[]string{"", "Mars/Olympus", "Asia/Jakarta"}, "2026-12-25"},
		{nil, "2026-12-24"},
	} {
		if got := todayIn(now, tc.zones...).Format(time.DateOnly); got != tc.want {
			t.Errorf("todayIn(%q) = %s, want %s", tc.zones, got, tc.want)
		}
	}
}
