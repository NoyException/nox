package action

import (
	"testing"
	"time"
)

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
			t.Fatalf("did not expect internal control method %q in default registry", kind)
		}
	}
}

func TestNewDefaultRegistry_UsesSplitActionTraits(t *testing.T) {
	r := NewDefaultRegistry()

	fs, ok := r.Get(KindFilesystem)
	if !ok {
		t.Fatal("expected filesystem spec")
	}
	if fs.ExecutionMode != ExecutionGraceAsync || fs.ExecutionGrace != 500*time.Millisecond || fs.Visibility != VisibilityAttached || fs.ClosePolicy != ClosePolicyManual {
		t.Fatalf("filesystem spec = %+v", fs)
	}

	patch, ok := r.Get(KindApplyPatch)
	if !ok {
		t.Fatal("expected apply_patch spec")
	}
	if patch.ExecutionMode != ExecutionInline || patch.Visibility != VisibilityEphemeral || patch.ClosePolicy != ClosePolicyManual {
		t.Fatalf("apply_patch spec = %+v", patch)
	}

	terminal, ok := r.Get(KindTerminal)
	if !ok {
		t.Fatal("expected terminal spec")
	}
	if terminal.ExecutionMode != ExecutionGraceAsync || terminal.ExecutionGrace != 5*time.Second || terminal.Visibility != VisibilityAttached || terminal.ClosePolicy != ClosePolicyManual {
		t.Fatalf("terminal spec = %+v", terminal)
	}
}
