package session

import "testing"

func TestGraphValidateAcyclic(t *testing.T) {
	g := NewGraph()
	if err := g.Add(&Session{ID: 1, Status: StatusPending}); err != nil {
		t.Fatal(err)
	}
	if err := g.Add(&Session{ID: 2, Status: StatusPending, Deps: []ID{1}}); err != nil {
		t.Fatal(err)
	}
	if err := g.ValidateAcyclic(); err != nil {
		t.Fatalf("expected acyclic, got %v", err)
	}
}

func TestGraphValidateAcyclic_DetectsCycle(t *testing.T) {
	g := NewGraph()
	_ = g.Add(&Session{ID: 1, Status: StatusPending, Deps: []ID{2}})
	if err := g.Add(&Session{ID: 2, Status: StatusPending, Deps: []ID{1}}); err == nil {
		t.Fatalf("expected cycle error")
	}
}

func TestGraph_DepsFinished_UnknownDepReturnsFalse(t *testing.T) {
	g := NewGraph()
	if err := g.Add(&Session{ID: 1, Status: StatusPending, Deps: []ID{42}}); err != nil {
		t.Fatal(err)
	}
	got, _ := g.Get(1)
	if g.DepsFinished(got) {
		t.Fatalf("expected DepsFinished=false when dep is missing")
	}
}

func TestGraph_PatchSession_DepsAffectReadinessInference(t *testing.T) {
	g := NewGraph()
	// 1 finished, 2 pending depends on 1
	if err := g.Add(&Session{ID: 1, Status: StatusFinished}); err != nil {
		t.Fatal(err)
	}
	if err := g.Add(&Session{ID: 2, Status: StatusPending, Deps: []ID{1}}); err != nil {
		t.Fatal(err)
	}

	// If we remove deps, deps are trivially finished.
	deps := []ID{}
	if err := g.PatchSession(2, Patch{Deps: &deps}); err != nil {
		t.Fatal(err)
	}
	got, _ := g.Get(2)
	if !g.DepsFinished(got) {
		t.Fatalf("expected DepsFinished=true after deps cleared")
	}

	// If we add an unknown dep, deps are not finished.
	deps2 := []ID{999}
	if err := g.PatchSession(2, Patch{Deps: &deps2}); err != nil {
		t.Fatal(err)
	}
	got, _ = g.Get(2)
	if g.DepsFinished(got) {
		t.Fatalf("expected DepsFinished=false with unknown dep")
	}
}
