package runtime_test

import (
	"context"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/agent"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/llmreply"
	"github.com/nox/internal/nox/session"
)

func TestRuntime_CreateSession_DefaultSplittable(t *testing.T) {
	ctx := context.Background()
	rt, err := newRuntimeForTest("")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	rootID, err := rt.CreateWorkerSession(ctx, "root", nil)
	if err != nil {
		t.Fatalf("CreateWorkerSession: %v", err)
	}
	root, ok := rt.SessionByID(rootID)
	if !ok {
		t.Fatalf("missing root session")
	}
	if !root.Splittable {
		t.Fatalf("root session should default to splittable")
	}

	childID, err := rt.CreateChildSession(ctx, rootID, "child", nil, false)
	if err != nil {
		t.Fatalf("CreateChildSession: %v", err)
	}
	child, ok := rt.SessionByID(childID)
	if !ok {
		t.Fatalf("missing child session")
	}
	if child.Splittable {
		t.Fatalf("child session should default to non-splittable when requested false")
	}
	if child.Parent == nil || *child.Parent != rootID {
		t.Fatalf("child parent = %#v", child.Parent)
	}
	root, ok = rt.SessionByID(rootID)
	if !ok {
		t.Fatalf("missing root session after child creation")
	}
	if len(root.Children) != 1 || root.Children[0] != childID {
		t.Fatalf("root children = %#v", root.Children)
	}
}

func TestRuntime_HandleAction_AddChildCreatesTreeChild(t *testing.T) {
	ctx := context.Background()
	rt, err := newRuntimeForTest("")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	rootID, err := rt.CreateWorkerSession(ctx, "root", nil)
	if err != nil {
		t.Fatalf("CreateWorkerSession: %v", err)
	}
	depID, err := rt.CreateWorkerSession(ctx, "dep", nil)
	if err != nil {
		t.Fatalf("CreateWorkerSession dep: %v", err)
	}
	act := action.NewSessionAction(action.SessionPayload{
		Method:     "add_child",
		Summary:    "implement child session",
		Acceptance: "tests pass",
		Priority:   string(session.P1),
		Deps:       []uint64{uint64(depID)},
		Notes:      []string{"split from parent"},
	})
	if err := rt.HandleAction(ctx, agent.AgentID(1), rootID, act); err != nil {
		t.Fatalf("handleAction: %v", err)
	}
	root, _ := rt.SessionByID(rootID)
	if len(root.Children) != 1 {
		t.Fatalf("expected one child, got %#v", root.Children)
	}
	child, ok := rt.SessionByID(root.Children[0])
	if !ok {
		t.Fatalf("child session missing")
	}
	if child.Parent == nil || *child.Parent != rootID {
		t.Fatalf("child parent = %#v", child.Parent)
	}
	if child.Acceptance != "tests pass" {
		t.Fatalf("acceptance = %q", child.Acceptance)
	}
	if child.Priority != session.P1 {
		t.Fatalf("priority = %q", child.Priority)
	}
	if len(child.Deps) != 1 || child.Deps[0] != depID {
		t.Fatalf("deps = %#v", child.Deps)
	}
	if len(child.Notes) != 1 || child.Notes[0] != "split from parent" {
		t.Fatalf("notes = %#v", child.Notes)
	}
	if child.Splittable {
		t.Fatalf("new child should default to non-splittable")
	}
}

func TestRuntime_HandleAction_AddChildCanDependOnEarlierAddChildInSameReply(t *testing.T) {
	ctx := context.Background()
	rt, err := newRuntimeForTest("")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	rootID, err := rt.CreateWorkerSession(ctx, "root", nil)
	if err != nil {
		t.Fatalf("CreateWorkerSession: %v", err)
	}

	acts := []action.Action{
		{
			Kind:    action.KindSession,
			BatchID: "batch-test",
			Session: &action.SessionPayload{
				Method:  "add_child",
				Ref:     "prep",
				Summary: "prepare shared inputs",
			},
		},
		{
			Kind:    action.KindSession,
			BatchID: "batch-test",
			Session: &action.SessionPayload{
				Method:  "add_child",
				Summary: "execute main work",
				DepRefs: []string{"prep"},
			},
		},
	}
	for _, act := range acts {
		if err := rt.HandleAction(ctx, agent.AgentID(1), rootID, act); err != nil {
			t.Fatalf("HandleAction(%s): %v", act.Kind, err)
		}
	}

	root, _ := rt.SessionByID(rootID)
	if len(root.Children) != 2 {
		t.Fatalf("expected two children, got %#v", root.Children)
	}
	first, ok := rt.SessionByID(root.Children[0])
	if !ok {
		t.Fatalf("first child missing")
	}
	second, ok := rt.SessionByID(root.Children[1])
	if !ok {
		t.Fatalf("second child missing")
	}
	if first.Summary != "prepare shared inputs" {
		t.Fatalf("first summary=%q", first.Summary)
	}
	if second.Summary != "execute main work" {
		t.Fatalf("second summary=%q", second.Summary)
	}
	if len(second.Deps) != 1 || second.Deps[0] != first.ID {
		t.Fatalf("second deps=%#v, want [%d]", second.Deps, first.ID)
	}
}

func TestRuntime_CreateChildSession_RejectsNonSplittableParent(t *testing.T) {
	ctx := context.Background()
	rt, err := newRuntimeForTest("")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	rootID, err := rt.CreateWorkerSession(ctx, "root", nil)
	if err != nil {
		t.Fatalf("CreateWorkerSession: %v", err)
	}
	f := false
	if err := rt.PatchSession(ctx, rootID, session.Patch{Splittable: &f}); err != nil {
		t.Fatalf("PatchSession: %v", err)
	}
	if _, err := rt.CreateChildSession(ctx, rootID, "child", nil, false); err == nil {
		t.Fatalf("expected non-splittable parent rejection")
	}
}

func TestRuntime_HandleAction_SessionDeleteDeletesFinishedLeafSession(t *testing.T) {
	ctx := context.Background()
	rt, err := newRuntimeForTest("")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	rootID, err := rt.CreateWorkerSession(ctx, "root", nil)
	if err != nil {
		t.Fatalf("CreateWorkerSession: %v", err)
	}
	childID, err := rt.CreateChildSession(ctx, rootID, "finished child", nil, false)
	if err != nil {
		t.Fatalf("CreateChildSession: %v", err)
	}
	if _, err := rt.EmitEvent(ctx, event.TypeSessionStatusChanged, "test", &childID, nil, event.SessionStatusChangedPayload{From: "pending", To: string(session.StatusFinished)}); err != nil {
		t.Fatalf("EmitEvent: %v", err)
	}

	act := action.NewSessionAction(action.SessionPayload{
		Method:    "delete",
		SessionID: uint64(childID),
	})
	if err := rt.HandleAction(ctx, agent.AgentID(1), rootID, act); err != nil {
		t.Fatalf("HandleAction: %v", err)
	}
	if _, ok := rt.SessionByID(childID); ok {
		t.Fatalf("session %d should have been deleted", childID)
	}
	root, _ := rt.SessionByID(rootID)
	if len(root.Children) != 0 {
		t.Fatalf("root children = %#v", root.Children)
	}
}

func TestRuntime_DeleteSession_RejectsParentWithoutRecursive(t *testing.T) {
	ctx := context.Background()
	rt, err := newRuntimeForTest("")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	rootID, err := rt.CreateWorkerSession(ctx, "root", nil)
	if err != nil {
		t.Fatalf("CreateWorkerSession: %v", err)
	}
	if _, err := rt.CreateChildSession(ctx, rootID, "child", nil, false); err != nil {
		t.Fatalf("CreateChildSession: %v", err)
	}

	err = rt.DeleteSession(ctx, rootID)
	if err == nil {
		t.Fatal("expected delete rejection")
	}
	if got := err.Error(); got == "" || !containsAll(got, "child sessions", "/delete recursive") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestRuntime_DeleteSession_RecursiveDeletesSubtree(t *testing.T) {
	ctx := context.Background()
	rt, err := newRuntimeForTest("")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	rootID, err := rt.CreateWorkerSession(ctx, "root", nil)
	if err != nil {
		t.Fatalf("CreateWorkerSession: %v", err)
	}
	childID, err := rt.CreateChildSession(ctx, rootID, "child", nil, true)
	if err != nil {
		t.Fatalf("CreateChildSession: %v", err)
	}
	grandID, err := rt.CreateChildSession(ctx, childID, "grand", nil, false)
	if err != nil {
		t.Fatalf("CreateChildSession grand: %v", err)
	}

	if err := rt.DeleteSession(ctx, rootID, true); err != nil {
		t.Fatalf("DeleteSession recursive: %v", err)
	}
	if _, ok := rt.SessionByID(rootID); ok {
		t.Fatalf("root session %d should have been deleted", rootID)
	}
	if _, ok := rt.SessionByID(childID); ok {
		t.Fatalf("child session %d should have been deleted", childID)
	}
	if _, ok := rt.SessionByID(grandID); ok {
		t.Fatalf("grandchild session %d should have been deleted", grandID)
	}
}

func TestRuntime_DeleteSession_AllowsRunningSessionWhenAgentNotWorking(t *testing.T) {
	ctx := context.Background()
	rt, err := newRuntimeForTest("")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	sid, err := rt.CreateWorkerSession(ctx, "idle session", nil)
	if err != nil {
		t.Fatalf("CreateWorkerSession: %v", err)
	}
	if _, err := rt.SpawnAgent(ctx, sid); err != nil {
		t.Fatalf("SpawnAgent: %v", err)
	}
	if err := rt.UpdateAgentStatus(sid, llmreply.AgentStatus{
		State:  llmreply.StateIdle,
		Target: "waiting for input",
	}, true, true); err != nil {
		t.Fatalf("UpdateAgentStatus: %v", err)
	}

	if err := rt.DeleteSession(ctx, sid); err != nil {
		t.Fatalf("DeleteSession idle running session: %v", err)
	}
	if _, ok := rt.SessionByID(sid); ok {
		t.Fatalf("session %d should have been deleted", sid)
	}
}

func TestRuntime_DeleteSession_RemovesPersistedSessionData(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	logPath := filepath.Join(dir, ".nox", "events.jsonl")
	rt1, err := newRuntimeForTest(logPath)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer func() { _, _ = rt1.ForceExit(context.Background(), "cleanup") }()

	sid, err := rt1.CreateWorkerSession(ctx, "persisted", nil)
	if err != nil {
		t.Fatalf("CreateWorkerSession: %v", err)
	}
	if _, err := rt1.ForceExit(context.Background(), "cleanup"); err != nil {
		t.Fatalf("Close: %v", err)
	}

	sessionDir := filepath.Join(dir, ".nox", "sessions", "1")
	if _, err := os.Stat(sessionDir); err != nil {
		t.Fatalf("expected persisted session dir before delete: %v", err)
	}

	rt2, err := newRuntimeForTest(logPath)
	if err != nil {
		t.Fatalf("New reopen: %v", err)
	}
	defer func() { _, _ = rt2.ForceExit(context.Background(), "cleanup") }()
	if _, err := rt2.Replay(ctx, logPath); err != nil {
		t.Fatalf("Replay: %v", err)
	}

	if err := rt2.DeleteSession(ctx, sid); err != nil {
		t.Fatalf("DeleteSession: %v", err)
	}
	if _, err := os.Stat(sessionDir); !os.IsNotExist(err) {
		t.Fatalf("persisted session dir still exists after delete, err=%v", err)
	}
}

func TestRuntime_DeleteSession_RemovesOwnedAssetFilesWhenUnreferenced(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	rt, err := newRuntimeForTest(filepath.Join(dir, ".nox", "events.jsonl"))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	sid, err := rt.CreateWorkerSession(ctx, "asset owner", nil)
	if err != nil {
		t.Fatalf("CreateWorkerSession: %v", err)
	}
	store := rt.MediaStore()
	if store == nil {
		t.Fatal("expected media store")
	}
	meta, err := store.ImportBytes("pixel.png", mustDecodeBase64AddChild(t, "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+aP8sAAAAASUVORK5CYII="))
	if err != nil {
		t.Fatalf("ImportBytes: %v", err)
	}
	if _, err := store.RegisterSessionAsset(uint64(sid), "pixel", meta, "pixel.png"); err != nil {
		t.Fatalf("RegisterSessionAsset: %v", err)
	}

	assetPath := filepath.Join(store.Root(), meta.ID)
	metaPath := filepath.Join(store.Root(), meta.ID+".json")
	manifestPath := filepath.Join(store.Root(), "sessions", "1.json")
	if _, err := os.Stat(assetPath); err != nil {
		t.Fatalf("expected asset blob before delete: %v", err)
	}
	if _, err := os.Stat(manifestPath); err != nil {
		t.Fatalf("expected asset manifest before delete: %v", err)
	}

	if err := rt.DeleteSession(ctx, sid); err != nil {
		t.Fatalf("DeleteSession: %v", err)
	}
	if _, err := os.Stat(assetPath); !os.IsNotExist(err) {
		t.Fatalf("asset blob still exists after delete, err=%v", err)
	}
	if _, err := os.Stat(metaPath); !os.IsNotExist(err) {
		t.Fatalf("asset meta still exists after delete, err=%v", err)
	}
	if _, err := os.Stat(manifestPath); !os.IsNotExist(err) {
		t.Fatalf("asset manifest still exists after delete, err=%v", err)
	}
}

func TestRuntime_DeleteSession_KeepsSharedBlobUntilLastSessionIsDeleted(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	rt, err := newRuntimeForTest(filepath.Join(dir, ".nox", "events.jsonl"))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	sid1, err := rt.CreateWorkerSession(ctx, "asset owner 1", nil)
	if err != nil {
		t.Fatalf("CreateWorkerSession sid1: %v", err)
	}
	sid2, err := rt.CreateWorkerSession(ctx, "asset owner 2", nil)
	if err != nil {
		t.Fatalf("CreateWorkerSession sid2: %v", err)
	}
	store := rt.MediaStore()
	if store == nil {
		t.Fatal("expected media store")
	}
	data := mustDecodeBase64AddChild(t, "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+aP8sAAAAASUVORK5CYII=")
	meta, err := store.ImportBytes("pixel.png", data)
	if err != nil {
		t.Fatalf("ImportBytes: %v", err)
	}
	if _, err := store.RegisterSessionAsset(uint64(sid1), "pixel1", meta, "pixel.png"); err != nil {
		t.Fatalf("RegisterSessionAsset sid1: %v", err)
	}
	if _, err := store.RegisterSessionAsset(uint64(sid2), "pixel2", meta, "pixel.png"); err != nil {
		t.Fatalf("RegisterSessionAsset sid2: %v", err)
	}
	assetPath := filepath.Join(store.Root(), meta.ID)

	if err := rt.DeleteSession(ctx, sid1); err != nil {
		t.Fatalf("DeleteSession sid1: %v", err)
	}
	if _, err := os.Stat(assetPath); err != nil {
		t.Fatalf("shared asset blob should remain after first delete: %v", err)
	}
	entries, err := store.ListSessionAssets(uint64(sid2))
	if err != nil {
		t.Fatalf("ListSessionAssets sid2: %v", err)
	}
	if len(entries) != 1 || entries[0].Name != "pixel2" {
		t.Fatalf("sid2 assets = %#v", entries)
	}

	if err := rt.DeleteSession(ctx, sid2); err != nil {
		t.Fatalf("DeleteSession sid2: %v", err)
	}
	if _, err := os.Stat(assetPath); !os.IsNotExist(err) {
		t.Fatalf("shared asset blob still exists after last delete, err=%v", err)
	}
}

func containsAll(s string, want ...string) bool {
	for _, item := range want {
		if !strings.Contains(s, item) {
			return false
		}
	}
	return true
}

func mustDecodeBase64AddChild(t *testing.T, text string) []byte {
	t.Helper()
	data, err := base64.StdEncoding.DecodeString(text)
	if err != nil {
		t.Fatalf("DecodeString: %v", err)
	}
	return data
}
