package tui

import (
	"testing"
	"time"
)

func TestParseCommand_InvalidSingleTokenDoesNotHang(t *testing.T) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = ParseCommand("uwu")
	}()

	select {
	case <-done:
		// ok
	case <-time.After(100 * time.Millisecond):
		t.Fatalf("ParseCommand(\"uwu\") appears to hang")
	}
}

func TestParseCommand_HelpAndExit(t *testing.T) {
	for _, tc := range []struct {
		in   string
		kind CommandKind
	}{
		{in: "?", kind: CmdHELP},
		{in: "help", kind: CmdHELP},
		{in: ":help", kind: CmdHELP},
		{in: "exit", kind: CmdEXIT},
		{in: ":exit", kind: CmdEXIT},
		{in: "quit", kind: CmdEXIT},
	} {
		cmd, err := ParseCommand(tc.in)
		if err != nil {
			t.Fatalf("ParseCommand(%q) error: %v", tc.in, err)
		}
		if cmd.Kind != tc.kind {
			t.Fatalf("ParseCommand(%q) kind=%s, want %s", tc.in, cmd.Kind, tc.kind)
		}
		if cmd.TaskID != 0 {
			t.Fatalf("ParseCommand(%q) taskID=%d, want 0", tc.in, cmd.TaskID)
		}
	}
}

func TestParseCommand_Check(t *testing.T) {
	cmd, err := ParseCommand("CHECK 42")
	if err != nil {
		t.Fatalf("ParseCommand(CHECK) error: %v", err)
	}
	if cmd.Kind != CmdCHECK {
		t.Fatalf("kind=%s want %s", cmd.Kind, CmdCHECK)
	}
	if cmd.TaskID != 42 {
		t.Fatalf("taskID=%d want 42", cmd.TaskID)
	}
}

func TestParseCommand_Compress(t *testing.T) {
	cmd, err := ParseCommand("COMPRESS 42")
	if err != nil {
		t.Fatalf("ParseCommand(COMPRESS) error: %v", err)
	}
	if cmd.Kind != CmdCOMPRESS {
		t.Fatalf("kind=%s want %s", cmd.Kind, CmdCOMPRESS)
	}
	if cmd.TaskID != 42 {
		t.Fatalf("taskID=%d want 42", cmd.TaskID)
	}
	if cmd.TargetTokens != 0 {
		t.Fatalf("targetTokens=%d want 0", cmd.TargetTokens)
	}
}

func TestParseCommand_CompressWithTarget(t *testing.T) {
	cmd, err := ParseCommand("COMPRESS 42 8192")
	if err != nil {
		t.Fatalf("ParseCommand(COMPRESS target) error: %v", err)
	}
	if cmd.Kind != CmdCOMPRESS {
		t.Fatalf("kind=%s want %s", cmd.Kind, CmdCOMPRESS)
	}
	if cmd.TaskID != 42 {
		t.Fatalf("taskID=%d want 42", cmd.TaskID)
	}
	if cmd.TargetTokens != 8192 {
		t.Fatalf("targetTokens=%d want 8192", cmd.TargetTokens)
	}
}

func TestParseCommand_SayAllowsEmptyMessage(t *testing.T) {
	cmd, err := ParseCommand("SAY 42")
	if err != nil {
		t.Fatalf("ParseCommand(SAY) error: %v", err)
	}
	if cmd.Kind != CmdSAY {
		t.Fatalf("kind=%s want %s", cmd.Kind, CmdSAY)
	}
	if cmd.TaskID != 42 {
		t.Fatalf("taskID=%d want 42", cmd.TaskID)
	}
	if cmd.Text != "" {
		t.Fatalf("text=%q want empty", cmd.Text)
	}
}
