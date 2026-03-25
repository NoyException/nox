package session

import "testing"

func TestGraph_PatchSession_RejectsCycles(t *testing.T) {
	g := NewGraph()
	if err := g.Add(&Session{ID: 1, Status: StatusPending, Summary: "A"}); err != nil {
		t.Fatal(err)
	}
	if err := g.Add(&Session{ID: 2, Status: StatusPending, Summary: "B", Deps: []ID{1}}); err != nil {
		t.Fatal(err)
	}

	deps := []ID{2}
	if err := g.PatchSession(1, Patch{Deps: &deps}); err == nil {
		t.Fatalf("expected cycle rejection")
	}
}
