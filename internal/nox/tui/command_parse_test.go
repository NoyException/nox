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
		in    string
		kind  CommandKind
		force bool
	}{
		{in: "?", kind: CmdHELP},
		{in: "help", kind: CmdHELP},
		{in: "/help", kind: CmdHELP},
		{in: "exit", kind: CmdEXIT},
		{in: "/exit", kind: CmdEXIT},
		{in: "/exit force", kind: CmdEXIT, force: true},
		{in: "quit", kind: CmdEXIT},
	} {
		cmd, err := ParseCommand(tc.in)
		if err != nil {
			t.Fatalf("ParseCommand(%q) error: %v", tc.in, err)
		}
		if cmd.Kind != tc.kind {
			t.Fatalf("ParseCommand(%q) kind=%s, want %s", tc.in, cmd.Kind, tc.kind)
		}
		if cmd.SID != 0 {
			t.Fatalf("ParseCommand(%q) sessionID=%d, want 0", tc.in, cmd.SID)
		}
		if cmd.Force != tc.force {
			t.Fatalf("ParseCommand(%q) force=%v want %v", tc.in, cmd.Force, tc.force)
		}
	}
}

func TestParseCommand_RequiresContextForSessionCommands(t *testing.T) {
	_, err := ParseCommand("CHECK")
	if err != nil {
		if !strings.Contains(err.Error(), "requires a selected session") {
			t.Fatalf("unexpected error: %v", err)
		}
		return
	}
	t.Fatal("expected error")
}

func TestParseCommandInContext_CheckUsesSelectedSession(t *testing.T) {
	cmd, err := ParseCommandInContext("/check", 42)
	if err != nil {
		t.Fatalf("ParseCommandInContext(/check) error: %v", err)
	}
	if cmd.Kind != CmdCHECK {
		t.Fatalf("kind=%s want %s", cmd.Kind, CmdCHECK)
	}
	if cmd.SID != 42 {
		t.Fatalf("sessionID=%d want 42", cmd.SID)
	}
}

func TestParseCommandInContext_CompressWithTargetUsesSelectedSession(t *testing.T) {
	cmd, err := ParseCommandInContext("/compress 8192", 42)
	if err != nil {
		t.Fatalf("ParseCommandInContext(/compress) error: %v", err)
	}
	if cmd.Kind != CmdCOMPRESS {
		t.Fatalf("kind=%s want %s", cmd.Kind, CmdCOMPRESS)
	}
	if cmd.SID != 42 {
		t.Fatalf("sessionID=%d want 42", cmd.SID)
	}
	if cmd.TargetTokens != 8192 {
		t.Fatalf("targetTokens=%d want 8192", cmd.TargetTokens)
	}
}

func TestParseCommandInContext_SayUsesSelectedSession(t *testing.T) {
	cmd, err := ParseCommandInContext("hello there", 7)
	if err != nil {
		t.Fatalf("ParseCommandInContext(SAY) error: %v", err)
	}
	if cmd.Kind != CmdSAY {
		t.Fatalf("kind=%s want %s", cmd.Kind, CmdSAY)
	}
	if cmd.SID != 7 {
		t.Fatalf("sessionID=%d want 7", cmd.SID)
	}
	if cmd.Text != "hello there" {
		t.Fatalf("text=%q want hello there", cmd.Text)
	}
}

func TestParseCommandInContext_ContinueUsesSelectedSession(t *testing.T) {
	cmd, err := ParseCommandInContext("/continue", 7)
	if err != nil {
		t.Fatalf("ParseCommandInContext(/continue) error: %v", err)
	}
	if cmd.Kind != CmdCONTINUE {
		t.Fatalf("kind=%s want %s", cmd.Kind, CmdCONTINUE)
	}
	if cmd.SID != 7 {
		t.Fatalf("sessionID=%d want 7", cmd.SID)
	}
}

func TestParseCommandInContext_ApproveUsesSelectedSession(t *testing.T) {
	cmd, err := ParseCommandInContext("/approve ok", 7)
	if err != nil {
		t.Fatalf("ParseCommandInContext(APPROVE) error: %v", err)
	}
	if cmd.Kind != CmdAPPROVE {
		t.Fatalf("kind=%s want %s", cmd.Kind, CmdAPPROVE)
	}
	if cmd.SID != 7 {
		t.Fatalf("sessionID=%d want 7", cmd.SID)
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
	if !strings.Contains(err.Error(), "no selected session") {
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
	if cmd.SID != 7 {
		t.Fatalf("sessionID=%d want 7", cmd.SID)
	}
	if cmd.Text != "approve 123 ok" {
		t.Fatalf("text=%q want %q", cmd.Text, "approve 123 ok")
	}
}

func TestParseCommandInContext_DeleteRecursiveUsesSelectedSession(t *testing.T) {
	cmd, err := ParseCommandInContext("/delete recursive", 7)
	if err != nil {
		t.Fatalf("ParseCommandInContext(/delete recursive) error: %v", err)
	}
	if cmd.Kind != CmdDELETE {
		t.Fatalf("kind=%s want %s", cmd.Kind, CmdDELETE)
	}
	if cmd.SID != 7 {
		t.Fatalf("sessionID=%d want 7", cmd.SID)
	}
	if !cmd.Recursive {
		t.Fatal("expected recursive delete")
	}
}

func TestParseCommandInContext_ProviderUsesSelectedSession(t *testing.T) {
	cmd, err := ParseCommandInContext("/provider demo", 7)
	if err != nil {
		t.Fatalf("ParseCommandInContext(/provider demo) error: %v", err)
	}
	if cmd.Kind != CmdPROVIDER {
		t.Fatalf("kind=%s want %s", cmd.Kind, CmdPROVIDER)
	}
	if cmd.SID != 7 {
		t.Fatalf("sessionID=%d want 7", cmd.SID)
	}
	if cmd.ProviderName != "demo" {
		t.Fatalf("provider=%q want demo", cmd.ProviderName)
	}
}

func TestParseCommandInContext_ToRunTargetsAnotherSession(t *testing.T) {
	cmd, err := ParseCommandInContext("/to 42 run /continue", 7)
	if err != nil {
		t.Fatalf("ParseCommandInContext(/to ... run /continue) error: %v", err)
	}
	if cmd.Kind != CmdCONTINUE {
		t.Fatalf("kind=%s want %s", cmd.Kind, CmdCONTINUE)
	}
	if cmd.SID != 42 {
		t.Fatalf("sessionID=%d want 42", cmd.SID)
	}
}

func TestParseCommandInContext_ToRunAllowsSay(t *testing.T) {
	cmd, err := ParseCommandInContext("/to 42 run hello there", 7)
	if err != nil {
		t.Fatalf("ParseCommandInContext(/to ... run SAY) error: %v", err)
	}
	if cmd.Kind != CmdSAY {
		t.Fatalf("kind=%s want %s", cmd.Kind, CmdSAY)
	}
	if cmd.SID != 42 {
		t.Fatalf("sessionID=%d want 42", cmd.SID)
	}
	if cmd.Text != "hello there" {
		t.Fatalf("text=%q want hello there", cmd.Text)
	}
}
