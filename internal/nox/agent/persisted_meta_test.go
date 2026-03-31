package agent

import "testing"

func TestRestorePersistedMeta_DropsStaleReplyScriptWaitState(t *testing.T) {
	a := NewAgent(1, 1, nil, AgentOptions{})

	a.RestorePersistedMeta(PersistedMeta{
		Blocked:                   true,
		AwaitingReplyScriptResult: true,
	})

	if a.awaitingReplyScriptResult {
		t.Fatal("expected stale awaitingReplyScriptResult to be cleared on restore")
	}
	if a.blocked {
		t.Fatal("expected blocked=false when stale reply-script wait is the only blocker")
	}
	if got := len(a.pendingActionIDs); got != 0 {
		t.Fatalf("pendingActionIDs=%v want empty", a.pendingActionIDs)
	}
}
