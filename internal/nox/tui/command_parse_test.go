package tui

import (
	"strings"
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
		{in: "/help", kind: CmdHELP},
		{in: "exit", kind: CmdEXIT},
		{in: "/exit", kind: CmdEXIT},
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

func TestParseCommand_ContinueAllowsExplicitTask(t *testing.T) {
	cmd, err := ParseCommand("/continue 42")
	if err != nil {
		t.Fatalf("ParseCommand(/continue) error: %v", err)
	}
	if cmd.Kind != CmdCONTINUE {
		t.Fatalf("kind=%s want %s", cmd.Kind, CmdCONTINUE)
	}
	if cmd.TaskID != 42 {
		t.Fatalf("taskID=%d want 42", cmd.TaskID)
	}
}

func TestParseCommandInContext_SayUsesSelectedTask(t *testing.T) {
	cmd, err := ParseCommandInContext("hello there", 7)
	if err != nil {
		t.Fatalf("ParseCommandInContext(SAY) error: %v", err)
	}
	if cmd.Kind != CmdSAY {
		t.Fatalf("kind=%s want %s", cmd.Kind, CmdSAY)
	}
	if cmd.TaskID != 7 {
		t.Fatalf("taskID=%d want 7", cmd.TaskID)
	}
	if cmd.Text != "hello there" {
		t.Fatalf("text=%q want hello there", cmd.Text)
	}
}

func TestParseCommandInContext_ContinueUsesSelectedTask(t *testing.T) {
	cmd, err := ParseCommandInContext("/continue", 7)
	if err != nil {
		t.Fatalf("ParseCommandInContext(/continue) error: %v", err)
	}
	if cmd.Kind != CmdCONTINUE {
		t.Fatalf("kind=%s want %s", cmd.Kind, CmdCONTINUE)
	}
	if cmd.TaskID != 7 {
		t.Fatalf("taskID=%d want 7", cmd.TaskID)
	}
}

func TestParseCommandInContext_ApproveUsesSelectedTask(t *testing.T) {
	cmd, err := ParseCommandInContext("/approve 123 ok", 7)
	if err != nil {
		t.Fatalf("ParseCommandInContext(APPROVE) error: %v", err)
	}
	if cmd.Kind != CmdAPPROVE {
		t.Fatalf("kind=%s want %s", cmd.Kind, CmdAPPROVE)
	}
	if cmd.TaskID != 7 {
		t.Fatalf("taskID=%d want 7", cmd.TaskID)
	}
	if cmd.ActionID != 123 {
		t.Fatalf("actionID=%d want 123", cmd.ActionID)
	}
	if cmd.Text != "ok" {
		t.Fatalf("text=%q want ok", cmd.Text)
	}
}

func TestParseCommandInContext_WithoutSelectedTaskKeepsOriginalError(t *testing.T) {
	_, err := ParseCommandInContext("hello there", 0)
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "no selected task") {
		t.Fatalf("err=%q", err)
	}
}

func TestParseCommandInContext_CommandRequiresSlashPrefix(t *testing.T) {
	cmd, err := ParseCommandInContext("approve 123 ok", 7)
	if err != nil {
		t.Fatalf("ParseCommandInContext(default SAY) error: %v", err)
	}
	if cmd.Kind != CmdSAY {
		t.Fatalf("kind=%s want %s", cmd.Kind, CmdSAY)
	}
	if cmd.TaskID != 7 {
		t.Fatalf("taskID=%d want 7", cmd.TaskID)
	}
	if cmd.Text != "approve 123 ok" {
		t.Fatalf("text=%q want %q", cmd.Text, "approve 123 ok")
	}
}
