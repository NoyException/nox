package agent

import "testing"

func TestRestorePersistedMeta_DropsStaleActionBlockState(t *testing.T) {
	a := NewAgent(1, 1)

	a.RestorePersistedMeta(PersistedMeta{
		Blocked:          true,
		ActionBlocked:    true,
		PendingActionIDs: []uint64{11, 13},
	})

	if a.actionBlocked {
		t.Fatal("expected stale actionBlocked to be cleared on restore")
	}
	if a.blocked {
		t.Fatal("expected blocked=false when stale action block is the only blocker")
	}
	if got := len(a.pendingActionIDs); got != 0 {
		t.Fatalf("pendingActionIDs=%v want empty", a.pendingActionIDs)
	}
}
