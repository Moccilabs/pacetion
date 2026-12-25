package readmodel

import (
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Moccilabs/pacetion/internal/readmodel/store"
)

func TestIdealLine(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		scope, days int
		want        []float64
	}{
		{10, 5, []float64{10, 7.5, 5, 2.5, 0}},
		{5, 4, []float64{5, 3.3, 1.7, 0}},
		{0, 3, []float64{0, 0, 0}},
		{7, 1, []float64{0}},
	} {
		if got := idealLine(tc.scope, tc.days); !slices.Equal(got, tc.want) {
			t.Errorf("idealLine(%d, %d) = %v, want %v", tc.scope, tc.days, got, tc.want)
		}
	}
}

// Two transactions changed the same work item at almost the same time. The one that began first
// got the lock last, so what it did is what counts, also across the end of a day.
func TestReplayOfOverlappingTransactions(t *testing.T) {
	t.Parallel()
	midnight := time.Date(2026, 11, 5, 0, 0, 0, 0, time.UTC)
	item, open, done := uuid.New(), uuid.New(), uuid.New()
	history := []store.ListCycleHistoryRow{
		{SubjectID: item, Type: "work_item.created", CreatedAt: midnight.Add(-time.Hour), SetsCycle: true, InCycle: true, StatusID: open, StatusCategory: "open"},
		{SubjectID: item, Type: "work_item.updated", CreatedAt: midnight.Add(time.Second), StatusID: done, StatusCategory: "done"},
		{SubjectID: item, Type: "work_item.updated", CreatedAt: midnight.Add(-time.Second), StatusID: open, StatusCategory: "open"},
	}
	moments := []time.Time{midnight, midnight.AddDate(0, 0, 1)}
	if got := replay(history, nil, moments, false); !slices.Equal(got, []int{1, 1}) {
		t.Errorf("remaining = %v", got)
	}

	// The same with a work item and the category of its status.
	history = []store.ListCycleHistoryRow{
		{SubjectID: item, Type: "work_item.created", CreatedAt: midnight.Add(-time.Hour), SetsCycle: true, InCycle: true, StatusID: open, StatusCategory: "open"},
		{SubjectID: item, Type: "work_item.updated", CreatedAt: midnight.Add(2 * time.Second), StatusID: done, StatusCategory: "in_progress"},
		{SubjectID: done, Type: "project_status.updated", CreatedAt: midnight.Add(time.Second), OldCategory: "in_progress", NewCategory: "done"},
	}
	if got := replay(history, nil, moments, false); !slices.Equal(got, []int{1, 0}) {
		t.Errorf("with another category, remaining = %v", got)
	}
}
