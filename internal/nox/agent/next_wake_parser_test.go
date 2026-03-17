package agent

import (
	"testing"
	"time"

	"github.com/nox/internal/nox/llmreply"
)

func TestExtractNextWake(t *testing.T) {
	in := "<next_wake>1500ms</next_wake>\n<cancel>none</cancel>"
	d, rest, err := llmreply.ExtractNextWake(in)
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if d != 1500*time.Millisecond {
		t.Fatalf("nextWake=%v", d)
	}
	if rest == "" {
		t.Fatalf("rest empty")
	}
}

func TestExtractNextWake_Invalid(t *testing.T) {
	in := "<next_wake>nope</next_wake>\n<cancel>none</cancel>"
	_, _, err := llmreply.ExtractNextWake(in)
	if err == nil {
		t.Fatalf("expected error")
	}
}
