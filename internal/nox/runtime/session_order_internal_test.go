package runtime

import (
	"testing"
	"time"

	"github.com/nox/internal/nox/persist"
	"github.com/nox/internal/nox/session"
)

func TestSessionOrderFromLastInputRecords_OrdersByLatestInputAndNormalizesGraph(t *testing.T) {
	graph := session.NewGraph()
	graph.Sessions[3] = &session.Session{ID: 3}
	graph.Sessions[7] = &session.Session{ID: 7}
	graph.Sessions[9] = &session.Session{ID: 9}

	base := time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC)
	records := []persist.SessionRecord{
		{SessionID: 7, LastUserInputAt: base.Add(-1 * time.Minute)},
		{SessionID: 3, LastUserInputAt: base.Add(-2 * time.Minute)},
		{SessionID: 42, LastUserInputAt: base},
	}

	got := sessionOrderFromLastInputRecords(graph, records)
	want := []session.ID{9, 7, 3}
	if len(got) != len(want) {
		t.Fatalf("len(sessionOrderFromLastInputRecords)=%d want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("sessionOrderFromLastInputRecords=%v want %v", got, want)
		}
	}
}

func TestSessionOrderFromLastInputRecords_SameTimestampFallsBackToLargerSessionID(t *testing.T) {
	graph := session.NewGraph()
	graph.Sessions[3] = &session.Session{ID: 3}
	graph.Sessions[7] = &session.Session{ID: 7}
	graph.Sessions[9] = &session.Session{ID: 9}

	base := time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC)
	records := []persist.SessionRecord{
		{SessionID: 7, LastUserInputAt: base},
		{SessionID: 3, LastUserInputAt: base},
	}

	got := sessionOrderFromLastInputRecords(graph, records)
	want := []session.ID{9, 7, 3}
	if len(got) != len(want) {
		t.Fatalf("len(sessionOrderFromLastInputRecords)=%d want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("sessionOrderFromLastInputRecords=%v want %v", got, want)
		}
	}
}

func TestSessionOrderFromLastInputRecords_ZeroTimestampSessionsTrailOrderedOnes(t *testing.T) {
	graph := session.NewGraph()
	graph.Sessions[2] = &session.Session{ID: 2}
	graph.Sessions[5] = &session.Session{ID: 5}
	graph.Sessions[9] = &session.Session{ID: 9}

	base := time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC)
	records := []persist.SessionRecord{
		{SessionID: 5},
		{SessionID: 2, LastUserInputAt: base},
	}

	got := sessionOrderFromLastInputRecords(graph, records)
	want := []session.ID{9, 5, 2}
	if len(got) != len(want) {
		t.Fatalf("len(sessionOrderFromLastInputRecords)=%d want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("sessionOrderFromLastInputRecords=%v want %v", got, want)
		}
	}
}
