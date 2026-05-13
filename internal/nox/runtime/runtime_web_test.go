package runtime_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/action/tool"
	"github.com/nox/internal/nox/bootstrap"
	noxconfig "github.com/nox/internal/nox/config"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/session"
)

func TestHandleAction_ScriptWebMethodsUseDangerousQuota(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "events.jsonl")
	baseURL := ""
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/search":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(`
				<html><body>
					<a class="result__a" href="https://duckduckgo.com/l/?uddg=` + url.QueryEscape(baseURL+`/page`) + `">Example Result</a>
					<div class="result__snippet">Useful snippet.</div>
				</body></html>
			`))
		case "/page":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(`
				<html>
					<head><title>Fetched Example</title></head>
					<body><p>Readable fetched body.</p></body>
				</html>
			`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	baseURL = server.URL

	rt := newRuntimeWithCustomWebToolForTest(t, dir, logPath, server.URL+"/search", server.Client())
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	tid, err := rt.CreateWorkerSession(context.Background(), "web", nil)
	if err != nil {
		t.Fatalf("CreateWorkerSession: %v", err)
	}
	if err := rt.PatchSessionWithoutUserInput(context.Background(), tid, session.Patch{Scope: &session.Scope{
		Paths:   []string{"."},
		Perms:   session.ScopeRW,
		Network: session.NetworkAllow,
	}}); err != nil {
		t.Fatalf("PatchSessionWithoutUserInput: %v", err)
	}
	aid, err := rt.SpawnAgent(context.Background(), tid)
	if err != nil {
		t.Fatalf("SpawnAgent: %v", err)
	}

	script := "results, err = web.search(query=\"nox runtime\", limit=1, timeout=\"2s\")\nif err:\n    fail(err)\nprint(\"search\", len(results), quota.used(name=\"dangerous\"), quota.remaining(name=\"dangerous\"))\npage, err = web.fetch(url=results[0][\"url\"], timeout=\"2s\", max_chars=200)\nif err:\n    fail(err)\nprint(\"fetch\", page[\"title\"], quota.used(name=\"dangerous\"), quota.remaining(name=\"dangerous\"))"
	if err := rt.HandleAction(context.Background(), aid, tid, action.NewScriptAction(script)); err != nil {
		t.Fatalf("HandleAction(script): %v", err)
	}

	time.Sleep(100 * time.Millisecond)
	evts, err := event.ReadFile(logPath)
	if err != nil {
		t.Fatalf("ReadFile(events): %v", err)
	}
	var display string
	for _, e := range evts {
		if e.Type != event.TypeActionProgress {
			continue
		}
		var p event.ActionProgressPayload
		if err := json.Unmarshal(e.Payload, &p); err != nil {
			t.Fatalf("unmarshal action_progress: %v", err)
		}
		if p.Kind == string(action.KindScript) {
			display = p.Display
		}
	}
	if !strings.Contains(display, "search 1 1 3") {
		t.Fatalf("expected dangerous quota after web.search, got %q", display)
	}
	if !strings.Contains(display, "fetch Fetched Example 2 2") {
		t.Fatalf("expected dangerous quota after web.fetch, got %q", display)
	}
}

func TestHandleAction_ScriptWebApprovalIsSingleUseAndResumes(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "events.jsonl")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`
			<html>
				<head><title>Approval Example</title></head>
				<body><p>Readable fetched body.</p></body>
			</html>
		`))
	}))
	defer server.Close()

	rt := newRuntimeWithCustomWebToolForTest(t, dir, logPath, server.URL, server.Client())
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	tid, err := rt.CreateWorkerSession(context.Background(), "web approval", nil)
	if err != nil {
		t.Fatalf("CreateWorkerSession: %v", err)
	}
	aid, err := rt.SpawnAgent(context.Background(), tid)
	if err != nil {
		t.Fatalf("SpawnAgent: %v", err)
	}

	script := "page, err = web.fetch(url=" + strconv.Quote(server.URL) + ", timeout=\"2s\", max_chars=200)\nif err:\n    fail(err)\nprint(\"fetch\", page[\"title\"])"

	firstDone := make(chan error, 1)
	go func() {
		firstDone <- rt.HandleAction(context.Background(), aid, tid, action.NewScriptAction(script))
	}()

	firstApprovalID := waitForSupervisorWebApproval(t, logPath, 0)
	if reason := approvalReasonForActionID(t, logPath, firstApprovalID); !strings.Contains(reason, server.URL) {
		t.Fatalf("first approval reason = %q, want request URL %q", reason, server.URL)
	}
	select {
	case err := <-firstDone:
		t.Fatalf("expected script to remain blocked before first approval, got %v", err)
	case <-time.After(150 * time.Millisecond):
	}

	if err := rt.ApproveUserTool(context.Background(), tid, firstApprovalID, "allow once"); err != nil {
		t.Fatalf("ApproveUserTool(first): %v", err)
	}
	select {
	case err := <-firstDone:
		if err != nil {
			t.Fatalf("HandleAction(first script): %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("expected first script to finish after approval")
	}

	sessionState, ok := rt.SessionByID(tid)
	if !ok {
		t.Fatalf("SessionByID(%d): missing session", tid)
	}
	if sessionState.Scope.Network != session.NetworkDeny {
		t.Fatalf("scope.network after first approval = %q, want %q", sessionState.Scope.Network, session.NetworkDeny)
	}

	secondDone := make(chan error, 1)
	go func() {
		secondDone <- rt.HandleAction(context.Background(), aid, tid, action.NewScriptAction(script))
	}()

	secondApprovalID := waitForSupervisorWebApproval(t, logPath, firstApprovalID)
	if secondApprovalID == firstApprovalID {
		t.Fatalf("expected new approval action id, got %d", secondApprovalID)
	}
	if reason := approvalReasonForActionID(t, logPath, secondApprovalID); !strings.Contains(reason, server.URL) {
		t.Fatalf("second approval reason = %q, want request URL %q", reason, server.URL)
	}
	select {
	case err := <-secondDone:
		t.Fatalf("expected second script to remain blocked before second approval, got %v", err)
	case <-time.After(150 * time.Millisecond):
	}

	if err := rt.ApproveUserTool(context.Background(), tid, secondApprovalID, "allow once again"); err != nil {
		t.Fatalf("ApproveUserTool(second): %v", err)
	}
	select {
	case err := <-secondDone:
		if err != nil {
			t.Fatalf("HandleAction(second script): %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("expected second script to finish after approval")
	}

	sessionState, ok = rt.SessionByID(tid)
	if !ok {
		t.Fatalf("SessionByID(%d): missing session after second approval", tid)
	}
	if sessionState.Scope.Network != session.NetworkDeny {
		t.Fatalf("scope.network after second approval = %q, want %q", sessionState.Scope.Network, session.NetworkDeny)
	}
}

func TestHandleAction_ScriptWebSearchHonorsRequestedTimeout(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "events.jsonl")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(150 * time.Millisecond)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`
			<html><body>
				<a class="result__a" href="https://go.dev/">Go</a>
			</body></html>
		`))
	}))
	defer server.Close()

	rt := newRuntimeWithCustomWebToolForTest(t, dir, logPath, server.URL, server.Client())
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	tid, err := rt.CreateWorkerSession(context.Background(), "web timeout", nil)
	if err != nil {
		t.Fatalf("CreateWorkerSession: %v", err)
	}
	if err := rt.PatchSessionWithoutUserInput(context.Background(), tid, session.Patch{Scope: &session.Scope{
		Paths:   []string{"."},
		Perms:   session.ScopeRW,
		Network: session.NetworkAllow,
	}}); err != nil {
		t.Fatalf("PatchSessionWithoutUserInput: %v", err)
	}
	aid, err := rt.SpawnAgent(context.Background(), tid)
	if err != nil {
		t.Fatalf("SpawnAgent: %v", err)
	}

	start := time.Now()
	script := "results, err = web.search(query=\"slow search\", limit=1, timeout=\"40ms\")\nprint(\"search_len\", len(results), \"err\", err)"
	if err := rt.HandleAction(context.Background(), aid, tid, action.NewScriptAction(script)); err != nil {
		t.Fatalf("HandleAction(script): %v", err)
	}
	if elapsed := time.Since(start); elapsed >= 300*time.Millisecond {
		t.Fatalf("expected runtime to stop well before server completes, elapsed=%v", elapsed)
	}

	time.Sleep(100 * time.Millisecond)
	evts, err := event.ReadFile(logPath)
	if err != nil {
		t.Fatalf("ReadFile(events): %v", err)
	}
	var display string
	var webProgress []string
	var webTimeouts []string
	for _, e := range evts {
		switch e.Type {
		case event.TypeActionProgress:
			var p event.ActionProgressPayload
			if err := json.Unmarshal(e.Payload, &p); err != nil {
				t.Fatalf("unmarshal action_progress: %v", err)
			}
			if p.Kind == string(action.KindScript) {
				display = p.Display
			}
			if p.Kind == string(action.KindWeb) {
				webProgress = append(webProgress, p.Status+":"+p.Summary)
			}
		case event.TypeActionTimeout:
			var p event.ActionTimeoutPayload
			if err := json.Unmarshal(e.Payload, &p); err != nil {
				t.Fatalf("unmarshal action_timeout: %v", err)
			}
			if p.Kind == string(action.KindWeb) {
				webTimeouts = append(webTimeouts, p.Reason)
			}
		}
	}
	rec, ok := rt.DetachedActionRecord(2)
	if !ok {
		t.Fatalf("expected detached web action record")
	}
	if rec.State.Status != tool.StatusTimedOut {
		t.Fatalf("expected detached web action to time out, got status=%q error=%q summary=%q", rec.State.Status, rec.State.Error, rec.State.Summary)
	}
	if !strings.Contains(rec.State.Error, "deadline exceeded") {
		t.Fatalf("expected detached web action deadline error, got %q", rec.State.Error)
	}
	if strings.Contains(display, "timed out waiting for tool result") || strings.Contains(display, "timed out waiting for action") || strings.Contains(display, "timed out waiting for 2") {
		t.Fatalf("expected web timeout to control script wait, but script wait fired first: display=%q web_progress=%v web_timeouts=%v detached_status=%q detached_error=%q detached_summary=%q", display, webProgress, webTimeouts, rec.State.Status, rec.State.Error, rec.State.Summary)
	}
	if !strings.Contains(display, "context deadline exceeded") && !strings.Contains(display, "deadline exceeded") {
		t.Fatalf("expected deadline exceeded in script display, got display=%q web_progress=%v web_timeouts=%v", display, webProgress, webTimeouts)
	}
}

func TestHandleAction_ScriptWebSearchWaitsLongerThanDefaultScriptSyncTimeout(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "events.jsonl")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(3 * time.Second)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`
			<html><body>
				<a class="result__a" href="https://example.com/trail">MacLehose Trail</a>
				<div class="result__snippet">Hong Kong long-distance hiking route.</div>
			</body></html>
		`))
	}))
	defer server.Close()

	rt := newRuntimeWithCustomWebToolForTest(t, dir, logPath, server.URL, server.Client())
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	tid, err := rt.CreateWorkerSession(context.Background(), "web long wait", nil)
	if err != nil {
		t.Fatalf("CreateWorkerSession: %v", err)
	}
	if err := rt.PatchSessionWithoutUserInput(context.Background(), tid, session.Patch{Scope: &session.Scope{
		Paths:   []string{"."},
		Perms:   session.ScopeRW,
		Network: session.NetworkAllow,
	}}); err != nil {
		t.Fatalf("PatchSessionWithoutUserInput: %v", err)
	}
	aid, err := rt.SpawnAgent(context.Background(), tid)
	if err != nil {
		t.Fatalf("SpawnAgent: %v", err)
	}

	start := time.Now()
	script := "results, err = web.search(query=\"麦理浩径\", limit=1, timeout=\"5s\")\nif err:\n    fail(err)\nprint(\"search\", len(results), results[0][\"title\"])"
	if err := rt.HandleAction(context.Background(), aid, tid, action.NewScriptAction(script)); err != nil {
		t.Fatalf("HandleAction(script): %v", err)
	}

	elapsed := time.Since(start)
	if elapsed < 3*time.Second {
		t.Fatalf("expected script to wait past 2s sync default and complete after server response, elapsed=%v", elapsed)
	}
	if elapsed >= 5*time.Second {
		t.Fatalf("expected search to finish before requested timeout, elapsed=%v", elapsed)
	}

	time.Sleep(100 * time.Millisecond)
	evts, err := event.ReadFile(logPath)
	if err != nil {
		t.Fatalf("ReadFile(events): %v", err)
	}
	var display string
	for _, e := range evts {
		if e.Type != event.TypeActionProgress {
			continue
		}
		var p event.ActionProgressPayload
		if err := json.Unmarshal(e.Payload, &p); err != nil {
			t.Fatalf("unmarshal action_progress: %v", err)
		}
		if p.Kind == string(action.KindScript) {
			display = p.Display
		}
	}
	if !strings.Contains(display, "search 1 MacLehose Trail") {
		t.Fatalf("expected successful search output, got %q", display)
	}
}

func waitForSupervisorWebApproval(t *testing.T, logPath string, afterActionID uint64) uint64 {
	t.Helper()

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		evts, err := event.ReadFile(logPath)
		if err != nil {
			t.Fatalf("ReadFile(events): %v", err)
		}
		for _, e := range evts {
			if e.Type != event.TypeUserApprovalRequested {
				continue
			}
			var p event.UserApprovalRequestedPayload
			if err := json.Unmarshal(e.Payload, &p); err != nil {
				t.Fatalf("unmarshal user_approval_requested: %v", err)
			}
			if p.Tool == "web" && p.Target == "supervisor" && p.ActionID > afterActionID {
				return p.ActionID
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("expected supervisor approval request for web action after action id %d", afterActionID)
	return 0
}

func approvalReasonForActionID(t *testing.T, logPath string, actionID uint64) string {
	t.Helper()

	evts, err := event.ReadFile(logPath)
	if err != nil {
		t.Fatalf("ReadFile(events): %v", err)
	}
	for _, e := range evts {
		if e.Type != event.TypeUserApprovalRequested {
			continue
		}
		var p event.UserApprovalRequestedPayload
		if err := json.Unmarshal(e.Payload, &p); err != nil {
			t.Fatalf("unmarshal user_approval_requested: %v", err)
		}
		if p.ActionID == actionID {
			return p.Reason
		}
	}
	t.Fatalf("expected approval reason for action id %d", actionID)
	return ""
}

func newRuntimeWithCustomWebToolForTest(t *testing.T, workspaceRoot, logPath, searchURL string, client *http.Client) *Runtime {
	t.Helper()

	cfg := noxconfig.DefaultRuntime()
	cfg.Global.LogPath = logPath
	cfg.Agent.WorkspaceRoot = workspaceRoot

	builder, err := bootstrap.NewRuntimeBuilder(cfg)
	if err != nil {
		t.Fatalf("NewRuntimeBuilder: %v", err)
	}

	reg := tool.NewRegistry()
	terminalManager := tool.NewTerminalManagerForRuntime()
	if err := reg.Register(tool.Filesystem{}); err != nil {
		t.Fatalf("register filesystem: %v", err)
	}
	if err := reg.Register(tool.NewCodeMoveForRuntime()); err != nil {
		t.Fatalf("register code_move: %v", err)
	}
	if err := reg.Register(tool.Web{Client: client, SearchURL: searchURL, UserAgent: "nox-test"}); err != nil {
		t.Fatalf("register web: %v", err)
	}
	if err := reg.Register(tool.NewTerminalForRuntimeWithSafeExecPrefixes(terminalManager, cfg.Global.Terminal.CommandWhitelist)); err != nil {
		t.Fatalf("register terminal: %v", err)
	}

	builder.Deps.ToolRegistry = reg
	builder.Deps.ToolCleanup = func() {
		tool.CloseAllTerminalsForRuntime(terminalManager)
	}

	rt, err := builder.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return rt
}
