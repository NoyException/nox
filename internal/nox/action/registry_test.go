package action

import "testing"

func TestNewDefaultRegistry_ContainsOnlyAgentFacingKinds(t *testing.T) {
	r := NewDefaultRegistry()

	if _, ok := r.Get(KindFilesystem); !ok {
		t.Fatalf("expected public filesystem action kind to be registered")
	}
	if _, ok := r.Get(KindTerminal); !ok {
		t.Fatalf("expected public terminal action kind to be registered")
	}
	if _, ok := r.Get(KindApplyPatch); !ok {
		t.Fatalf("expected public apply_patch action kind to be registered")
	}
	for _, kind := range []ActionKind{"tool_cancel", "tool_update", "tool_status", "tool_render"} {
		if _, ok := r.Get(kind); ok {
			t.Fatalf("did not expect detached lifecycle method %q in default registry", kind)
		}
	}
}
