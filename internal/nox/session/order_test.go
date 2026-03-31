package session

import (
	"sort"
	"testing"
	"time"
)

func TestOrderFromLastInputMap_SameTimestampFallsBackToLargerSessionID(t *testing.T) {
	graph := NewGraph()
	graph.Sessions[3] = &Session{ID: 3}
	graph.Sessions[7] = &Session{ID: 7}
	graph.Sessions[9] = &Session{ID: 9}

	base := time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC)
	lastInputAt := map[ID]time.Time{
		7: base,
		3: base,
	}

	got := OrderFromLastInputMap(graph, lastInputAt)
	want := []ID{9, 7, 3}
	if len(got) != len(want) {
		t.Fatalf("len(OrderFromLastInputMap)=%d want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("OrderFromLastInputMap=%v want %v", got, want)
		}
	}
}

func TestOrderFromLastInputMap_ZeroTimestampSessionsTrailOrderedOnes(t *testing.T) {
	graph := NewGraph()
	graph.Sessions[2] = &Session{ID: 2}
	graph.Sessions[5] = &Session{ID: 5}
	graph.Sessions[9] = &Session{ID: 9}

	base := time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC)
	lastInputAt := map[ID]time.Time{
		2: base,
	}

	got := OrderFromLastInputMap(graph, lastInputAt)
	want := []ID{9, 5, 2}
	if len(got) != len(want) {
		t.Fatalf("len(OrderFromLastInputMap)=%d want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("OrderFromLastInputMap=%v want %v", got, want)
		}
	}
}

func TestOrderLess_NilTimestampIsNewestAndHigherSessionIDBreaksTie(t *testing.T) {
	base := time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC)
	order := []ID{2, 5, 7, 9}
	inputs := map[ID]time.Time{
		2: base,
		5: base,
	}
	sort.Slice(order, func(i, j int) bool {
		return OrderLess(inputs, order[i], order[j])
	})
	want := []ID{9, 7, 5, 2}
	if len(order) != len(want) {
		t.Fatalf("len(order)=%d want %d", len(order), len(want))
	}
	for i := range want {
		if order[i] != want[i] {
			t.Fatalf("OrderLess order=%v want %v", order, want)
		}
	}
}
