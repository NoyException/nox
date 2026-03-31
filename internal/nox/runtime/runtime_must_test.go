package runtime_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/agent"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/session"
)

func TestRuntime_MUST1_TaskTransitionsToRunningOnSpawn(t *testing.T) {
	ctx := context.Background()
	logPath := filepath.Join(t.TempDir(), "events.jsonl")

	rt, err := newRuntimeForTest(logPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	tid, err := rt.CreateWorkerSession(ctx, "t", nil)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := rt.SpawnAgent(ctx, tid); err != nil {
		t.Fatal(err)
	}

	got, _ := rt.SessionByID(tid)
	if got.Status != session.StatusRunning {
		t.Fatalf("expected running after spawn, got %s", got.Status)
	}
}

func TestRuntime_MUST2_SpawnIsIdempotent_NoDuplicateAgents(t *testing.T) {
	ctx := context.Background()
	logPath := filepath.Join(t.TempDir(), "events.jsonl")

	rt, err := newRuntimeForTest(logPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	tid, err := rt.CreateWorkerSession(ctx, "t", nil)
	if err != nil {
		t.Fatal(err)
	}

	a1, err := rt.SpawnAgent(ctx, tid)
	if err != nil {
		t.Fatal(err)
	}
	a2, err := rt.SpawnAgent(ctx, tid)
	if err != nil {
		t.Fatal(err)
	}
	if a1 != a2 {
		t.Fatalf("expected same agent id for idempotent spawn, got %d and %d", a1, a2)
	}
}

func TestRuntime_MUST3_DetachedFilesystemAction_IsNonBlocking(t *testing.T) {
	ctx := context.Background()
	logPath := filepath.Join(t.TempDir(), "events.jsonl")
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "sample.txt"), []byte("line1\nline2\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	rt, err := newRuntimeWithConfigForTest(Config{LogPath: logPath, WorkspaceRoot: root})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	// Create and spawn two sessions.
	t1, _ := rt.CreateWorkerSession(ctx, "tool session", nil)
	a1, _ := rt.SpawnAgent(ctx, t1)

	t2, _ := rt.CreateWorkerSession(ctx, "other session", nil)
	_, _ = rt.SpawnAgent(ctx, t2)

	start := time.Now()
	_ = rt.HandleAction(ctx, a1, t1, action.NewFilesystemAction(action.FilesystemPayload{
		Method:    "pin",
		Path:      "sample.txt",
		StartLine: 1,
		LineCount: 2,
	}))
	elapsed := time.Since(start)
	if elapsed > 200*time.Millisecond {
		t.Fatalf("expected detached action dispatch to be non-blocking, took %s", elapsed)
	}
}

func TestRuntime_TerminalAsync_EmitsProgressWithoutGraceDelay(t *testing.T) {
	ctx := context.Background()
	logPath := filepath.Join(t.TempDir(), "events.jsonl")
	rt, err := newRuntimeForTest(logPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	reg := action.NewRegistry()
	for _, spec := range action.NewDefaultRegistry().List() {
		if spec.Kind == action.KindTerminal {
			spec.ExecutionMode = action.ExecutionAsync
		}
		reg.MustRegister(spec)
	}
	rt.ReplaceActionRegistry(reg)

	tid, err := rt.CreateWorkerSession(ctx, "terminal grace", nil)
	if err != nil {
		t.Fatal(err)
	}
	aid, err := rt.SpawnAgent(ctx, tid)
	if err != nil {
		t.Fatal(err)
	}

	if err := rt.HandleAction(ctx, aid, tid, action.NewTerminalAction(action.TerminalPayload{
		TerminalType: "powershell.exe",
		Content:      "Start-Sleep -Milliseconds 1000",
	})); err != nil {
		t.Fatalf("terminal action: %v", err)
	}
	if err := rt.ApproveUserTool(ctx, tid, 0, "approved by user"); err != nil {
		t.Fatalf("ApproveUserTool: %v", err)
	}

	deadline := time.Now().Add(1200 * time.Millisecond)
	for time.Now().Before(deadline) {
		evts, err := event.ReadFile(logPath)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range evts {
			if e.Type != event.TypeActionProgress {
				continue
			}
			var p event.ActionProgressPayload
			if err := json.Unmarshal(e.Payload, &p); err != nil {
				t.Fatalf("decode action_progress: %v", err)
			}
			if p.ActionID == 1 {
				return
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("expected action_progress after approval without any grace delay")
}

func TestRuntime_DangerousTerminalSendRequiresDirectUserApproval(t *testing.T) {
	ctx := context.Background()
	logPath := filepath.Join(t.TempDir(), "events.jsonl")
	rt, err := newRuntimeForTest(logPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	tid, err := rt.CreateWorkerSession(ctx, "terminal session", nil)
	if err != nil {
		t.Fatal(err)
	}
	aid, err := rt.SpawnAgent(ctx, tid)
	if err != nil {
		t.Fatal(err)
	}
	if err := rt.HandleAction(ctx, aid, tid, action.NewTerminalAction(action.TerminalPayload{TerminalType: "powershell.exe", Content: "Write-Output boot"})); err != nil {
		t.Fatalf("terminal create action: %v", err)
	}
	if err := rt.ApproveUserTool(ctx, tid, 0, "approved by user"); err != nil {
		t.Fatalf("ApproveUserTool create: %v", err)
	}
	var pid int
	deadline := time.Now().Add(750 * time.Millisecond)
	for time.Now().Before(deadline) {
		rec, ok := rt.DetachedActionRecord(1)
		if ok {
			pid, _ = rec.State.Snapshot["pid"].(int)
			if pid > 0 {
				break
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	if pid <= 0 {
		t.Fatalf("expected terminal pid from detached state, got %d", pid)
	}

	if err := rt.HandleAction(ctx, aid, tid, action.NewTerminalAction(action.TerminalPayload{PID: pid, Content: "dir"})); err != nil {
		t.Fatalf("terminal send action: %v", err)
	}
	st, _ := rt.SessionByID(tid)
	if st.Status != session.StatusRunning {
		t.Fatalf("expected running while waiting for user approval, got %s", st.Status)
	}
	if err := rt.ApproveUserTool(ctx, tid, 0, "approved by user"); err != nil {
		t.Fatalf("ApproveUserTool send: %v", err)
	}
	deadline = time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if tt, _ := rt.SessionByID(tid); tt.Status == session.StatusRunning {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	st2, _ := rt.SessionByID(tid)
	if st2.Status != session.StatusRunning {
		t.Fatalf("expected running after direct user approval, got %s", st2.Status)
	}
	_, _ = rt.ForceExit(context.Background(), "cleanup")
	nevts, err := event.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	var hasReq, hasGrant, hasUnblock bool
	for _, e := range nevts {
		if e.Type == event.TypeUserApprovalRequested {
			hasReq = true
		}
		if e.Type == event.TypeUserApprovalGranted {
			hasGrant = true
		}
		if e.Type == event.TypeSessionApprovalUnblocked {
			hasUnblock = true
		}
	}
	if !hasReq || !hasGrant || !hasUnblock {
		t.Fatalf("expected direct user approval request+grant+unblock events, got req=%v grant=%v unblock=%v", hasReq, hasGrant, hasUnblock)
	}
}

func TestRuntime_DangerousTerminalSendRejectCarriesReason(t *testing.T) {
	ctx := context.Background()
	logPath := filepath.Join(t.TempDir(), "events.jsonl")
	rt, err := newRuntimeForTest(logPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	tid, err := rt.CreateWorkerSession(ctx, "terminal reject session", nil)
	if err != nil {
		t.Fatal(err)
	}
	aid, err := rt.SpawnAgent(ctx, tid)
	if err != nil {
		t.Fatal(err)
	}
	if err := rt.HandleAction(ctx, aid, tid, action.NewTerminalAction(action.TerminalPayload{TerminalType: "powershell.exe", Content: "Write-Output boot"})); err != nil {
		t.Fatalf("terminal create action: %v", err)
	}
	if err := rt.ApproveUserTool(ctx, tid, 0, "approved by user"); err != nil {
		t.Fatalf("ApproveUserTool create: %v", err)
	}
	var pid int
	deadline := time.Now().Add(750 * time.Millisecond)
	for time.Now().Before(deadline) {
		rec, ok := rt.DetachedActionRecord(1)
		if ok {
			pid, _ = rec.State.Snapshot["pid"].(int)
			if pid > 0 {
				break
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	if pid <= 0 {
		t.Fatalf("expected terminal pid from detached state, got %d", pid)
	}
	if err := rt.HandleAction(ctx, aid, tid, action.NewTerminalAction(action.TerminalPayload{PID: pid, Content: "Remove-Item * -Recurse"})); err != nil {
		t.Fatalf("terminal send action: %v", err)
	}
	if err := rt.RejectUserTool(ctx, tid, 0, "command is too risky"); err != nil {
		t.Fatalf("RejectUserTool: %v", err)
	}
	deadline = time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if tt, _ := rt.SessionByID(tid); tt.Status == session.StatusRunning {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	st2, _ := rt.SessionByID(tid)
	if st2.Status != session.StatusRunning {
		t.Fatalf("expected running after direct user rejection, got %s", st2.Status)
	}
	_, _ = rt.ForceExit(context.Background(), "cleanup")
	evts, err := event.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	var rejected, unblocked bool
	for _, e := range evts {
		if e.Type == event.TypeUserApprovalRejected {
			var p event.UserApprovalRejectedPayload
			if err := json.Unmarshal(e.Payload, &p); err != nil {
				t.Fatalf("decode rejection payload: %v", err)
			}
			if p.Reason != "user rejected dangerous tool: command is too risky" {
				t.Fatalf("rejection reason = %q, want %q", p.Reason, "command is too risky")
			}
			rejected = true
		}
		if e.Type == event.TypeSessionApprovalUnblocked {
			unblocked = true
		}
	}
	if !rejected {
		t.Fatalf("expected %s event", event.TypeUserApprovalRejected)
	}
	if !unblocked {
		t.Fatalf("expected %s event", event.TypeSessionApprovalUnblocked)
	}
}

func TestRuntime_ApproveCurrent_ApprovesQueuedUserRequestsSequentially(t *testing.T) {
	ctx := context.Background()
	logPath := filepath.Join(t.TempDir(), "events.jsonl")
	rt, err := newRuntimeForTest(logPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	tid, err := rt.CreateWorkerSession(ctx, "bulk approvals", nil)
	if err != nil {
		t.Fatal(err)
	}
	aid, err := rt.SpawnAgent(ctx, tid)
	if err != nil {
		t.Fatal(err)
	}

	if err := rt.HandleAction(ctx, aid, tid, action.NewTerminalAction(action.TerminalPayload{TerminalType: "powershell.exe", Content: "Write-Output first"})); err != nil {
		t.Fatalf("first terminal action: %v", err)
	}
	if err := rt.HandleAction(ctx, aid, tid, action.NewTerminalAction(action.TerminalPayload{TerminalType: "powershell.exe", Content: "Write-Output second"})); err != nil {
		t.Fatalf("second terminal action: %v", err)
	}

	if err := rt.ApproveUserTool(ctx, tid, 0, "approve first pending"); err != nil {
		t.Fatalf("ApproveUserTool(first): %v", err)
	}
	deadline := time.Now().Add(1500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if _, ok := rt.DetachedActionRecord(1); ok {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, ok := rt.DetachedActionRecord(1); !ok {
		t.Fatalf("expected detached action record 1 after first approval")
	}
	if _, ok := rt.DetachedActionRecord(2); ok {
		t.Fatalf("did not expect detached action record 2 before second approval")
	}
	if err := rt.ApproveUserTool(ctx, tid, 0, "approve second pending"); err != nil {
		t.Fatalf("ApproveUserTool(second): %v", err)
	}

	deadline = time.Now().Add(1500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if _, ok := rt.DetachedActionRecord(1); ok {
			if _, ok := rt.DetachedActionRecord(2); ok {
				break
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, ok := rt.DetachedActionRecord(1); !ok {
		t.Fatalf("expected detached action record 1 after APPROVE ALL")
	}
	if _, ok := rt.DetachedActionRecord(2); !ok {
		t.Fatalf("expected detached action record 2 after second approval")
	}

	_, _ = rt.ForceExit(context.Background(), "cleanup")
	evts, err := event.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	var requested, granted int
	for _, e := range evts {
		switch e.Type {
		case event.TypeUserApprovalRequested:
			requested++
		case event.TypeUserApprovalGranted:
			granted++
		}
	}
	if requested != 2 || granted != 2 {
		t.Fatalf("expected 2 sequential approval requests and 2 grants, got requested=%d granted=%d", requested, granted)
	}
}

func TestRuntime_PendingApprovals_AreExposedOnePerSession(t *testing.T) {
	ctx := context.Background()
	logPath := filepath.Join(t.TempDir(), "events.jsonl")
	rt, err := newRuntimeForTest(logPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	firstID, err := rt.CreateWorkerSession(ctx, "first approval session", nil)
	if err != nil {
		t.Fatal(err)
	}
	secondID, err := rt.CreateWorkerSession(ctx, "second approval session", nil)
	if err != nil {
		t.Fatal(err)
	}
	firstAID, err := rt.SpawnAgent(ctx, firstID)
	if err != nil {
		t.Fatal(err)
	}
	secondAID, err := rt.SpawnAgent(ctx, secondID)
	if err != nil {
		t.Fatal(err)
	}

	if err := rt.HandleAction(ctx, firstAID, firstID, action.NewTerminalAction(action.TerminalPayload{TerminalType: "powershell.exe", Content: "Write-Output first"})); err != nil {
		t.Fatalf("first terminal action: %v", err)
	}
	if err := rt.HandleAction(ctx, secondAID, secondID, action.NewTerminalAction(action.TerminalPayload{TerminalType: "powershell.exe", Content: "Write-Output second"})); err != nil {
		t.Fatalf("second terminal action: %v", err)
	}

	deadline := time.Now().Add(1500 * time.Millisecond)
	for time.Now().Before(deadline) {
		evts, err := event.ReadFile(logPath)
		if err != nil {
			t.Fatal(err)
		}
		sessionIDs := map[session.ID]struct{}{}
		for _, evt := range evts {
			if evt.Type != event.TypeUserApprovalRequested || evt.SessionID == nil || *evt.SessionID == 0 {
				continue
			}
			sessionIDs[session.ID(*evt.SessionID)] = struct{}{}
		}
		if len(sessionIDs) == 2 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}

	evts, err := event.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	var approvals []session.ID
	for _, evt := range evts {
		if evt.Type != event.TypeUserApprovalRequested || evt.SessionID == nil || *evt.SessionID == 0 {
			continue
		}
		approvals = append(approvals, session.ID(*evt.SessionID))
	}
	t.Fatalf("expected one visible approval for each session, got approval events for sessions %v", approvals)
}

func TestRuntime_ApprovalBlocking_PropagatesToAncestors(t *testing.T) {
	ctx := context.Background()
	logPath := filepath.Join(t.TempDir(), "events.jsonl")
	rt, err := newRuntimeForTest(logPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	rootID, err := rt.CreateSessionDetailed(ctx, "root", nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	parentID, err := rt.CreateSessionDetailed(ctx, "parent", nil, &rootID, nil)
	if err != nil {
		t.Fatal(err)
	}
	childID, err := rt.CreateSessionDetailed(ctx, "child", nil, &parentID, nil)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := rt.SpawnAgent(ctx, rootID); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.SpawnAgent(ctx, parentID); err != nil {
		t.Fatal(err)
	}
	childAID, err := rt.SpawnAgent(ctx, childID)
	if err != nil {
		t.Fatal(err)
	}

	if err := rt.HandleAction(ctx, childAID, childID, action.NewTerminalAction(action.TerminalPayload{TerminalType: "powershell.exe", Content: "Write-Output child"})); err != nil {
		t.Fatalf("child terminal action: %v", err)
	}
	if err := rt.ApproveUserTool(ctx, childID, 0, "approved"); err != nil {
		t.Fatalf("ApproveUserTool child: %v", err)
	}

	_, _ = rt.ForceExit(context.Background(), "cleanup")
	evts, err := event.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}

	blocked := map[uint64]bool{}
	unblocked := map[uint64]bool{}
	for _, e := range evts {
		switch e.Type {
		case event.TypeSessionApprovalBlocked:
			var p event.SessionApprovalBlockedPayload
			if err := json.Unmarshal(e.Payload, &p); err != nil {
				t.Fatalf("decode blocked payload: %v", err)
			}
			if p.SourceSessionID == uint64(childID) && e.SessionID != nil {
				blocked[*e.SessionID] = true
			}
		case event.TypeSessionApprovalUnblocked:
			var p event.SessionApprovalUnblockedPayload
			if err := json.Unmarshal(e.Payload, &p); err != nil {
				t.Fatalf("decode unblocked payload: %v", err)
			}
			if p.SourceSessionID == uint64(childID) && e.SessionID != nil {
				unblocked[*e.SessionID] = true
			}
		}
	}
	if !blocked[uint64(rootID)] || !blocked[uint64(parentID)] {
		t.Fatalf("expected approval blocking to propagate to root and parent, got blocked=%v", blocked)
	}
	if !unblocked[uint64(rootID)] || !unblocked[uint64(parentID)] {
		t.Fatalf("expected ancestor unblock after approval, got unblocked=%v", unblocked)
	}
}

func TestRuntime_CodeMoveSupervisorApprovalUnblocksAfterSuccessfulResume(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	logPath := filepath.Join(root, "events.jsonl")
	rt, err := newRuntimeWithConfigForTest(Config{LogPath: logPath, WorkspaceRoot: root})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	if err := os.MkdirAll(filepath.Join(root, "subdir"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "subdir", "from.txt"), []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}

	tid, err := rt.CreateWorkerSession(ctx, "code move approval", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := rt.PatchSession(ctx, tid, session.Patch{Scope: &session.Scope{
		Paths:   []string{"subdir"},
		Perms:   session.ScopeRW,
		Network: session.NetworkDeny,
	}}); err != nil {
		t.Fatal(err)
	}
	aid, err := rt.SpawnAgent(ctx, tid)
	if err != nil {
		t.Fatal(err)
	}

	if err := rt.HandleAction(ctx, aid, tid, action.NewCodeMoveAction("subdir/from.txt", "other/out.txt")); err != nil {
		t.Fatalf("code.move action: %v", err)
	}

	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		evts, readErr := event.ReadFile(logPath)
		if readErr != nil {
			t.Fatal(readErr)
		}
		found := false
		for _, e := range evts {
			if e.Type != event.TypeUserApprovalRequested {
				continue
			}
			var p event.UserApprovalRequestedPayload
			if err := json.Unmarshal(e.Payload, &p); err != nil {
				t.Fatalf("decode approval request: %v", err)
			}
			if p.ActionID == 1 && p.Tool == "code_move" && p.Target == "supervisor" {
				found = true
				break
			}
		}
		if found {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	if err := rt.GrantPermission(ctx, tid, aid, "allow move", session.Scope{
		Paths:   []string{"subdir", "other/out.txt"},
		Perms:   session.ScopeRW,
		Network: session.NetworkDeny,
	}); err != nil {
		t.Fatalf("GrantPermission: %v", err)
	}

	deadline = time.Now().Add(1000 * time.Millisecond)
	for time.Now().Before(deadline) {
		if _, statErr := os.Stat(filepath.Join(root, "other", "out.txt")); statErr == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := os.Stat(filepath.Join(root, "other", "out.txt")); err != nil {
		t.Fatalf("expected moved file after approval: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "subdir", "from.txt")); !os.IsNotExist(err) {
		t.Fatalf("expected source removed after move, err=%v", err)
	}

	deadline = time.Now().Add(750 * time.Millisecond)
	for time.Now().Before(deadline) {
		if tt, _ := rt.SessionByID(tid); tt.Status == session.StatusRunning {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	st, _ := rt.SessionByID(tid)
	if st.Status != session.StatusRunning {
		t.Fatalf("expected running after code.move approval resume, got %s", st.Status)
	}

	_, _ = rt.ForceExit(context.Background(), "cleanup")
	evts, err := event.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	var hasReq, hasGrant, hasUnblock bool
	var reqCWD string
	for _, e := range evts {
		switch e.Type {
		case event.TypeUserApprovalRequested:
			var p event.UserApprovalRequestedPayload
			if err := json.Unmarshal(e.Payload, &p); err != nil {
				t.Fatalf("decode approval requested: %v", err)
			}
			if p.Tool == "code_move" && p.Target == "supervisor" {
				hasReq = true
				if raw, ok := p.Input["cwd"].(string); ok {
					reqCWD = raw
				}
			}
		case event.TypePermissionGranted:
			var p event.PermissionGrantedPayload
			if err := json.Unmarshal(e.Payload, &p); err != nil {
				t.Fatalf("decode permission granted: %v", err)
			}
			if p.Tool == "code_move" {
				hasGrant = true
			}
		case event.TypeSessionApprovalUnblocked:
			hasUnblock = true
		}
	}
	if !hasReq || !hasGrant || !hasUnblock {
		t.Fatalf("expected code.move permission request+grant+unblock events, got req=%v grant=%v unblock=%v", hasReq, hasGrant, hasUnblock)
	}
	if reqCWD != root {
		t.Fatalf("code.move approval input cwd = %q, want %q", reqCWD, root)
	}
}

func TestRuntime_FailedDetachedActionStoredInLocalContextActionLogs(t *testing.T) {
	ctx := context.Background()
	logPath := filepath.Join(t.TempDir(), "events.jsonl")
	root := t.TempDir()
	rt, err := newRuntimeWithConfigForTest(Config{LogPath: logPath, WorkspaceRoot: root})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	tid, err := rt.CreateWorkerSession(ctx, "detached action failure", nil)
	if err != nil {
		t.Fatal(err)
	}
	aid, err := rt.SpawnAgent(ctx, tid)
	if err != nil {
		t.Fatal(err)
	}

	if err := rt.HandleAction(ctx, aid, tid, action.NewFilesystemAction(action.FilesystemPayload{
		Method: "list",
		Path:   "..",
	})); err != nil {
		t.Fatalf("filesystem action: %v", err)
	}

	deadline := time.Now().Add(750 * time.Millisecond)
	for time.Now().Before(deadline) {
		snap, ok := rt.AgentLocalContextSnapshot(aid)
		if ok {
			foundResult := runtimeHasActionEventSummary(snap.FlattenActionEvents(), agent.ActionEventKindResult, "escapes workspace root")
			if foundResult {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}

	if snap, ok := rt.AgentLocalContextSnapshot(aid); ok {
		t.Fatalf("expected detached failure in action events, got events=%#v", snap.FlattenActionEvents())
	}
	t.Fatalf("agent %d not found", aid)
}

func runtimeHasActionEventSummary(items []agent.ActionEventEntry, kind agent.ActionEventKind, needle string) bool {
	for _, item := range items {
		if item.EventKind == kind && strings.Contains(item.Summary, needle) {
			return true
		}
	}
	return false
}

func TestRuntime_CancelDetachedTerminalStopsLongRunningProcess(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	rt, err := newRuntimeWithConfigForTest(Config{WorkspaceRoot: root})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	tid, err := rt.CreateWorkerSession(ctx, "cancel terminal", nil)
	if err != nil {
		t.Fatal(err)
	}
	aid, err := rt.SpawnAgent(ctx, tid)
	if err != nil {
		t.Fatal(err)
	}

	startedPath := filepath.Join(root, "term-started.txt")
	finishedPath := filepath.Join(root, "term-finished.txt")
	script := "[System.IO.File]::WriteAllText('" + filepath.ToSlash(startedPath) + "', 'started'); Start-Sleep -Seconds 3; [System.IO.File]::WriteAllText('" + filepath.ToSlash(finishedPath) + "', 'finished')"
	if err := rt.HandleAction(ctx, aid, tid, action.NewTerminalAction(action.TerminalPayload{
		TerminalType: "powershell.exe",
		Content:      script,
	})); err != nil {
		t.Fatalf("terminal action: %v", err)
	}
	if err := rt.ApproveUserTool(ctx, tid, 0, "approved by user"); err != nil {
		t.Fatalf("ApproveUserTool: %v", err)
	}

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(startedPath); err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, err := os.Stat(startedPath); err != nil {
		t.Fatalf("expected started marker before cancellation, err=%v", err)
	}

	if err := rt.CancelDetachedAction(ctx, 1, nil); err != nil {
		t.Fatalf("CancelDetachedAction: %v", err)
	}

	time.Sleep(3500 * time.Millisecond)
	if _, err := os.Stat(finishedPath); err == nil {
		t.Fatalf("terminal should have been cancelled before writing %s", finishedPath)
	} else if !os.IsNotExist(err) {
		t.Fatalf("Stat(%s): %v", finishedPath, err)
	}
}
