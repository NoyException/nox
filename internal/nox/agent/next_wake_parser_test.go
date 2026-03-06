package agent

import (
	"testing"
	"time"
)

func TestExtractNextWake(t *testing.T) {
	in := "<next_wake>1500ms</next_wake>\n```finish\n{}\n```"
	d, rest, err := ExtractNextWake(in)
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
	in := "<next_wake>nope</next_wake>\n```finish\n{}\n```"
	_, _, err := ExtractNextWake(in)
	if err == nil {
		t.Fatalf("expected error")
	}
}
