package task

import "testing"

func TestGraph_PatchTask_RejectsCycles(t *testing.T) {
	g := NewGraph()
	if err := g.Add(&Task{ID: 1, Status: StatusPending, Summary: "A"}); err != nil {
		t.Fatal(err)
	}
	if err := g.Add(&Task{ID: 2, Status: StatusPending, Summary: "B", Deps: []TaskID{1}}); err != nil {
		t.Fatal(err)
	}

	deps := []TaskID{2}
	if err := g.PatchTask(1, Patch{Deps: &deps}); err == nil {
		t.Fatalf("expected cycle rejection")
	}
}
