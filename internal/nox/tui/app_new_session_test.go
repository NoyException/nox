package tui

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v3"
	tcellcolor "github.com/gdamore/tcell/v3/color"
	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/bootstrap"
	noxconfig "github.com/nox/internal/nox/config"
	"github.com/nox/internal/nox/content"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/llmreply"
	runtimepkg "github.com/nox/internal/nox/runtime"
	"github.com/nox/internal/nox/session"
)

type createSessionCaptureController struct {
	summaryCh  chan string
	roleCh     chan session.Role
	providerCh chan string
	modelCh    chan string
	setSIDCh   chan session.ID
}

type managedExitCaptureController struct {
	safeBlockers  []session.ID
	safeErr       error
	forceBlockers []session.ID
	forceErr      error
	forceBlock    <-chan struct{}
	safeReasons   []string
	forceReasons  []string
}

func ptrSessionID(id session.ID) *uint64 {
	v := uint64(id)
	return &v
}

type interruptScreen struct {
	eventCh chan tcell.Event
}

func newInterruptScreen(buffer int) *interruptScreen {
	if buffer <= 0 {
		buffer = 1
	}
	return &interruptScreen{eventCh: make(chan tcell.Event, buffer)}
}

func (s *interruptScreen) Init() error                                     { return nil }
func (s *interruptScreen) Fini()                                           {}
func (s *interruptScreen) Clear()                                          {}
func (s *interruptScreen) Fill(rune, tcell.Style)                          {}
func (s *interruptScreen) Put(int, int, string, tcell.Style) (string, int) { return "", 0 }
func (s *interruptScreen) PutStr(int, int, string)                         {}
func (s *interruptScreen) PutStrStyled(int, int, string, tcell.Style)      {}
func (s *interruptScreen) GetContent(int, int) (rune, []rune, tcell.Style, int) {
	return ' ', nil, tcell.StyleDefault, 1
}
func (s *interruptScreen) Get(int, int) (string, tcell.Style, int) {
	return " ", tcell.StyleDefault, 1
}
func (s *interruptScreen) SetContent(int, int, rune, []rune, tcell.Style)        {}
func (s *interruptScreen) SetStyle(tcell.Style)                                  {}
func (s *interruptScreen) ShowCursor(int, int)                                   {}
func (s *interruptScreen) HideCursor()                                           {}
func (s *interruptScreen) SetCursorStyle(tcell.CursorStyle, ...tcellcolor.Color) {}
func (s *interruptScreen) Size() (int, int)                                      { return 80, 24 }
func (s *interruptScreen) PostEvent(ev tcell.Event) error {
	select {
	case s.eventCh <- ev:
	default:
	}
	return nil
}
func (s *interruptScreen) PostEventWait(ev tcell.Event)                {}
func (s *interruptScreen) EnableMouse(...tcell.MouseFlags)             {}
func (s *interruptScreen) DisableMouse()                               {}
func (s *interruptScreen) EnableFocus()                                {}
func (s *interruptScreen) DisableFocus()                               {}
func (s *interruptScreen) GetClipboard()                               {}
func (s *interruptScreen) HasClipboard() bool                          { return false }
func (s *interruptScreen) SetClipboard([]byte)                         {}
func (s *interruptScreen) EnablePaste()                                {}
func (s *interruptScreen) DisablePaste()                               {}
func (s *interruptScreen) Colors() int                                 { return 0 }
func (s *interruptScreen) Show()                                       {}
func (s *interruptScreen) Sync()                                       {}
func (s *interruptScreen) CharacterSet() string                        { return "UTF-8" }
func (s *interruptScreen) RegisterRuneFallback(r rune, subst string)   {}
func (s *interruptScreen) UnregisterRuneFallback(r rune)               {}
func (s *interruptScreen) CanDisplay(r rune, checkFallbacks bool) bool { return true }
func (s *interruptScreen) Resize(int, int, int, int)                   {}
func (s *interruptScreen) Suspend() error                              { return nil }
func (s *interruptScreen) Resume() error                               { return nil }
func (s *interruptScreen) Beep() error                                 { return nil }
func (s *interruptScreen) SetSize(int, int)                            {}
func (s *interruptScreen) LockRegion(int, int, int, int, bool)         {}
func (s *interruptScreen) Tty() (tcell.Tty, bool)                      { return nil, false }
func (s *interruptScreen) SetTitle(string)                             {}
func (s *interruptScreen) ShowNotification(string, string)             {}
func (s *interruptScreen) Terminal() (string, string)                  { return "", "" }
func (s *interruptScreen) EventQ() chan tcell.Event                    { return s.eventCh }

func TestRuntimeLogWriter_InterruptsScreenWithoutWakeLoop(t *testing.T) {
	app := NewApp(nil, NewProjection(32, 32))
	screen := newInterruptScreen(1)
	app.screen = screen

	writer := app.RuntimeLogWriter(LogInfo)
	if _, err := writer.Write([]byte("runtime line\n")); err != nil {
		t.Fatalf("Write: %v", err)
	}

	select {
	case ev := <-screen.EventQ():
		if _, ok := ev.(*tcell.EventInterrupt); !ok {
			t.Fatalf("event type=%T want *tcell.EventInterrupt", ev)
		}
	default:
		t.Fatal("expected runtime log write to enqueue interrupt")
	}
}

func TestRuntimeLogWriter_BatchesInterruptsUntilDrain(t *testing.T) {
	app := NewApp(nil, NewProjection(32, 32))
	screen := newInterruptScreen(4)
	app.screen = screen

	writer := app.RuntimeLogWriter(LogInfo)
	if _, err := writer.Write([]byte("line one\n")); err != nil {
		t.Fatalf("first Write: %v", err)
	}
	if _, err := writer.Write([]byte("line two\n")); err != nil {
		t.Fatalf("second Write: %v", err)
	}

	count := 0
drainFirstBatch:
	for {
		select {
		case <-screen.EventQ():
			count++
		default:
			break drainFirstBatch
		}
	}
	if count != 1 {
		t.Fatalf("interrupt count before drain=%d want 1", count)
	}

	app.drainUpdates()

	if _, err := writer.Write([]byte("line three\n")); err != nil {
		t.Fatalf("third Write: %v", err)
	}

	select {
	case <-screen.EventQ():
	default:
		t.Fatal("expected interrupt after drain resets batching gate")
	}
}

func TestTUIHeaderText_ShowsWorkingDirectoryAndCurrentSession(t *testing.T) {
	got := tuiHeaderText(`C:\work\nox`, session.ID(42))
	want := `nox  wd=C:\work\nox  session=42`
	if got != want {
		t.Fatalf("tuiHeaderText = %q, want %q", got, want)
	}

	got = tuiHeaderText("   ", 0)
	want = "nox  wd=(unknown)  session=0"
	if got != want {
		t.Fatalf("tuiHeaderText blank wd = %q, want %q", got, want)
	}
}

func (c *createSessionCaptureController) SaySession(ctx context.Context, sid session.ID, message string) error {
	return nil
}
func (c *createSessionCaptureController) SaySessionParts(ctx context.Context, sid session.ID, parts []content.Part) error {
	return nil
}
func (c *createSessionCaptureController) ImportSessionAttachment(ctx context.Context, sid session.ID, path string) (content.Part, string, error) {
	return content.FilePart("asset-test", "text/plain", path), "@attachment-test", nil
}
func (c *createSessionCaptureController) DiscardSessionAttachment(ctx context.Context, sid session.ID, refName string) error {
	return nil
}
func (c *createSessionCaptureController) ContinueSession(ctx context.Context, sid session.ID) error {
	return nil
}
func (c *createSessionCaptureController) CreateSession(ctx context.Context, summary string, role session.Role, providerName string, model string) (session.ID, error) {
	c.summaryCh <- summary
	c.roleCh <- role
	c.providerCh <- providerName
	c.modelCh <- model
	return 42, nil
}
func (c *createSessionCaptureController) SetSessionProvider(ctx context.Context, sid session.ID, providerName string, model string) error {
	if c.setSIDCh != nil {
		c.setSIDCh <- sid
	}
	if c.providerCh != nil {
		c.providerCh <- providerName
	}
	if c.modelCh != nil {
		c.modelCh <- model
	}
	return nil
}
func (c *createSessionCaptureController) SyncProviders() error { return nil }
func (c *createSessionCaptureController) SafeExit(ctx context.Context, reason string) ([]session.ID, error) {
	return nil, nil
}
func (c *createSessionCaptureController) ForceExit(ctx context.Context, reason string) ([]session.ID, error) {
	return nil, nil
}
func (c *createSessionCaptureController) StopSession(ctx context.Context, sid session.ID, reason string) error {
	return nil
}
func (c *createSessionCaptureController) InterruptSession(ctx context.Context, sid session.ID, reason string) error {
	return nil
}
func (c *createSessionCaptureController) CheckSession(ctx context.Context, sid session.ID) error {
	return nil
}
func (c *createSessionCaptureController) CompressSession(ctx context.Context, sid session.ID, targetTokens int) error {
	return nil
}
func (c *createSessionCaptureController) DeleteSession(ctx context.Context, sid session.ID, allowChildren ...bool) error {
	return nil
}
func (c *createSessionCaptureController) ApproveUserTool(ctx context.Context, sid session.ID, actionID uint64, reason string) error {
	return nil
}
func (c *createSessionCaptureController) RejectUserTool(ctx context.Context, sid session.ID, actionID uint64, reason string) error {
	return nil
}

func (c *managedExitCaptureController) SaySession(ctx context.Context, sid session.ID, message string) error {
	return nil
}
func (c *managedExitCaptureController) SaySessionParts(ctx context.Context, sid session.ID, parts []content.Part) error {
	return nil
}
func (c *managedExitCaptureController) ImportSessionAttachment(ctx context.Context, sid session.ID, path string) (content.Part, string, error) {
	return content.FilePart("asset-test", "text/plain", path), "@attachment-test", nil
}
func (c *managedExitCaptureController) DiscardSessionAttachment(ctx context.Context, sid session.ID, refName string) error {
	return nil
}
func (c *managedExitCaptureController) ContinueSession(ctx context.Context, sid session.ID) error {
	return nil
}
func (c *managedExitCaptureController) CreateSession(ctx context.Context, summary string, role session.Role, providerName string, model string) (session.ID, error) {
	return 0, nil
}
func (c *managedExitCaptureController) SetSessionProvider(ctx context.Context, sid session.ID, providerName string, model string) error {
	return nil
}
func (c *managedExitCaptureController) SyncProviders() error { return nil }
func (c *managedExitCaptureController) SafeExit(ctx context.Context, reason string) ([]session.ID, error) {
	c.safeReasons = append(c.safeReasons, reason)
	return append([]session.ID(nil), c.safeBlockers...), c.safeErr
}
func (c *managedExitCaptureController) ForceExit(ctx context.Context, reason string) ([]session.ID, error) {
	c.forceReasons = append(c.forceReasons, reason)
	if c.forceBlock != nil {
		select {
		case <-c.forceBlock:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return append([]session.ID(nil), c.forceBlockers...), c.forceErr
}
func (c *managedExitCaptureController) StopSession(ctx context.Context, sid session.ID, reason string) error {
	return nil
}
func (c *managedExitCaptureController) InterruptSession(ctx context.Context, sid session.ID, reason string) error {
	return nil
}
func (c *managedExitCaptureController) CheckSession(ctx context.Context, sid session.ID) error {
	return nil
}
func (c *managedExitCaptureController) CompressSession(ctx context.Context, sid session.ID, targetTokens int) error {
	return nil
}
func (c *managedExitCaptureController) DeleteSession(ctx context.Context, sid session.ID, allowChildren ...bool) error {
	return nil
}
func (c *managedExitCaptureController) ApproveUserTool(ctx context.Context, sid session.ID, actionID uint64, reason string) error {
	return nil
}
func (c *managedExitCaptureController) RejectUserTool(ctx context.Context, sid session.ID, actionID uint64, reason string) error {
	return nil
}

func waitForApprovalRequest(t *testing.T, logPath string, sid session.ID, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		evts, err := event.ReadFile(logPath)
		if err != nil {
			t.Fatalf("ReadFile: %v", err)
		}
		for _, evt := range evts {
			if evt.Type == event.TypeUserApprovalRequested && evt.SessionID != nil && session.ID(*evt.SessionID) == sid {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for pending approval on session %d", sid)
}

func newRuntimeForExitCommandTest(t *testing.T) (*runtimepkg.Runtime, string) {
	t.Helper()
	logFile, err := os.CreateTemp("", "nox-tui-exit-*.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	logPath := logFile.Name()
	_ = logFile.Close()
	rtCfg := noxconfig.DefaultRuntimeWithLogPath(logPath)
	rtCfg.Agent.WorkspaceRoot = t.TempDir()
	rt, err := bootstrap.NewRuntime(rtCfg)
	if err != nil {
		_ = os.Remove(logPath)
		t.Fatalf("NewRuntime: %v", err)
	}
	return rt, logPath
}

func newApprovalBlockedApp(t *testing.T) (*App, *runtimepkg.Runtime, session.ID, string) {
	t.Helper()
	rt, logPath := newRuntimeForExitCommandTest(t)
	sid, err := rt.CreateWorkerSession(context.Background(), "approval blocked", nil)
	if err != nil {
		_, _ = rt.ForceExit(context.Background(), "cleanup")
		_ = os.Remove(logPath)
		t.Fatalf("CreateWorkerSession: %v", err)
	}
	aid, err := rt.SpawnAgent(context.Background(), sid)
	if err != nil {
		_, _ = rt.ForceExit(context.Background(), "cleanup")
		_ = os.Remove(logPath)
		t.Fatalf("SpawnAgent: %v", err)
	}
	if err := rt.HandleAction(context.Background(), aid, sid, action.NewTerminalAction(action.TerminalPayload{
		TerminalType: "powershell.exe",
		Content:      "Write-Output needs-approval",
	})); err != nil {
		_, _ = rt.ForceExit(context.Background(), "cleanup")
		_ = os.Remove(logPath)
		t.Fatalf("HandleAction(terminal): %v", err)
	}
	waitForApprovalRequest(t, logPath, sid, 2*time.Second)

	app := NewApp(rt, NewProjection(32, 32))
	app.selectedSession = sid
	app.focus = focusInput
	app.screen = newInterruptScreen(8)
	return app, rt, sid, logPath
}

func waitForAppRunReady(t *testing.T, app *App, rt *runtimepkg.Runtime, sid session.ID, wantScreen tcell.Screen, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		screenReady := false
		if app != nil {
			app.screenMu.RLock()
			screenReady = app.screen == wantScreen
			app.screenMu.RUnlock()
		}
		if screenReady && rt != nil && sid != 0 &&
			rt.SessionEventSubscriptionCount(sid) > 0 &&
			rt.ControlEventSubscriptionCount() > 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("app.Run did not finish initializing live subscriptions")
}

func TestAppRebuildSessionRows_IncludesCreateRow(t *testing.T) {
	graph := session.NewGraph()
	if err := graph.Add(&session.Session{
		ID:      7,
		Status:  session.StatusPending,
		Summary: "existing",
	}); err != nil {
		t.Fatalf("graph.Add: %v", err)
	}

	proj := NewProjection(32, 32)
	proj.SeedOverview(&session.Overview{Graph: graph})

	app := NewApp(nil, proj)
	if len(app.sessionRows) < 2 {
		t.Fatalf("expected create row plus existing session, got %d rows", len(app.sessionRows))
	}
	if !app.sessionRows[0].Create || app.sessionRows[0].Text != "+ session" {
		t.Fatalf("unexpected create row: %+v", app.sessionRows[0])
	}
	if app.sessionRows[1].ID != 7 {
		t.Fatalf("unexpected first session row: %+v", app.sessionRows[1])
	}
}

func TestAppRebuildSessionRows_UsesOverviewSessionOrder(t *testing.T) {
	graph := session.NewGraph()
	if err := graph.Add(&session.Session{ID: 1, Status: session.StatusPending, Summary: "one"}); err != nil {
		t.Fatalf("graph.Add 1: %v", err)
	}
	if err := graph.Add(&session.Session{ID: 2, Status: session.StatusPending, Summary: "two"}); err != nil {
		t.Fatalf("graph.Add 2: %v", err)
	}

	proj := NewProjection(32, 32)
	proj.SeedOverview(&session.Overview{
		Graph:        graph,
		SessionOrder: []session.ID{2, 1},
	})

	app := NewApp(nil, proj)
	if len(app.sessionRows) < 3 {
		t.Fatalf("expected create row plus sessions, got %d rows", len(app.sessionRows))
	}
	if app.sessionRows[1].ID != 2 || app.sessionRows[2].ID != 1 {
		t.Fatalf("session row order = [%d, %d], want [2, 1]", app.sessionRows[1].ID, app.sessionRows[2].ID)
	}
}

func TestProjectionApply_NonInputEventDoesNotChangeSessionOrder(t *testing.T) {
	graph := session.NewGraph()
	if err := graph.Add(&session.Session{ID: 12, Status: session.StatusPending, Summary: "twelve"}); err != nil {
		t.Fatalf("graph.Add 12: %v", err)
	}
	if err := graph.Add(&session.Session{ID: 13, Status: session.StatusPending, Summary: "thirteen"}); err != nil {
		t.Fatalf("graph.Add 13: %v", err)
	}
	if err := graph.Add(&session.Session{ID: 14, Status: session.StatusPending, Summary: "fourteen"}); err != nil {
		t.Fatalf("graph.Add 14: %v", err)
	}

	proj := NewProjection(32, 32)
	proj.SeedOverview(&session.Overview{
		Graph:        graph,
		SessionOrder: []session.ID{13, 12, 14},
	})

	payload, err := json.Marshal(event.SessionStatusChangedPayload{From: "pending", To: "running"})
	if err != nil {
		t.Fatalf("Marshal status payload: %v", err)
	}
	proj.Apply(event.Event{
		Type:      event.TypeSessionStatusChanged,
		SessionID: ptrSessionID(14),
		TS:        time.Date(2026, 3, 29, 10, 3, 0, 0, time.UTC),
		Payload:   payload,
	})

	items := proj.SnapshotSessions()
	if len(items) != 3 {
		t.Fatalf("len(items)=%d want 3", len(items))
	}
	if items[0].ID != 13 || items[1].ID != 12 || items[2].ID != 14 {
		t.Fatalf("order after non-input event = [%d, %d, %d], want [13, 12, 14]", items[0].ID, items[1].ID, items[2].ID)
	}
}

func TestProjectionSnapshotPendingApprovals_ExposesOnlyOldestPerSession(t *testing.T) {
	proj := NewProjection(32, 32)
	ts := time.Date(2026, 3, 30, 8, 0, 0, 0, time.UTC)

	firstPayload, err := json.Marshal(event.UserApprovalRequestedPayload{ActionID: 11, Tool: "terminal", Reason: "first"})
	if err != nil {
		t.Fatalf("Marshal first approval: %v", err)
	}
	secondPayload, err := json.Marshal(event.UserApprovalRequestedPayload{ActionID: 12, Tool: "terminal", Reason: "second"})
	if err != nil {
		t.Fatalf("Marshal second approval: %v", err)
	}
	otherPayload, err := json.Marshal(event.UserApprovalRequestedPayload{ActionID: 21, Tool: "terminal", Reason: "other"})
	if err != nil {
		t.Fatalf("Marshal other approval: %v", err)
	}
	grantedPayload, err := json.Marshal(event.UserApprovalGrantedPayload{ActionID: 11, Tool: "terminal", Reason: "approved"})
	if err != nil {
		t.Fatalf("Marshal granted approval: %v", err)
	}

	proj.Apply(event.Event{Seq: 1, Type: event.TypeUserApprovalRequested, TS: ts, SessionID: ptrSessionID(7), Payload: firstPayload})
	proj.Apply(event.Event{Seq: 2, Type: event.TypeUserApprovalRequested, TS: ts.Add(time.Second), SessionID: ptrSessionID(7), Payload: secondPayload})
	proj.Apply(event.Event{Seq: 3, Type: event.TypeUserApprovalRequested, TS: ts.Add(2 * time.Second), SessionID: ptrSessionID(9), Payload: otherPayload})

	approvals := proj.SnapshotPendingApprovals()
	if len(approvals) != 2 {
		t.Fatalf("len(approvals)=%d want 2", len(approvals))
	}
	if approvals[0].SessionID != 7 || approvals[0].ActionID != 11 {
		t.Fatalf("approvals[0]=%+v want session 7 action 11", approvals[0])
	}
	if approvals[1].SessionID != 9 || approvals[1].ActionID != 21 {
		t.Fatalf("approvals[1]=%+v want session 9 action 21", approvals[1])
	}

	proj.Apply(event.Event{Seq: 4, Type: event.TypeUserApprovalGranted, TS: ts.Add(3 * time.Second), SessionID: ptrSessionID(7), Payload: grantedPayload})
	approvals = proj.SnapshotPendingApprovals()
	if len(approvals) != 2 {
		t.Fatalf("len(approvals after grant)=%d want 2", len(approvals))
	}
	if approvals[0].SessionID != 7 || approvals[0].ActionID != 12 {
		t.Fatalf("approvals[0] after grant=%+v want session 7 action 12", approvals[0])
	}
}

func TestAppRenderApprovalLines_ShowsSelectedSessionApproval(t *testing.T) {
	proj := NewProjection(32, 32)
	payload, err := json.Marshal(event.UserApprovalRequestedPayload{
		ActionID: 31,
		Tool:     "terminal",
		Reason:   "needs review",
		Target:   "user",
		Input: map[string]any{
			"content": "Write-Output risky",
		},
	})
	if err != nil {
		t.Fatalf("Marshal approval payload: %v", err)
	}
	proj.Apply(event.Event{Seq: 1, Type: event.TypeUserApprovalRequested, TS: time.Now(), SessionID: ptrSessionID(7), Payload: payload})

	app := NewApp(nil, proj)
	app.selectedSession = 7
	proj.SelectSession(7)

	lines := app.renderApprovalLines(80)
	text := strings.Join(lines, "\n")
	if !strings.Contains(text, "command: \"Write-Output risky\"") {
		t.Fatalf("approval view missing command: %q", text)
	}
	if !strings.Contains(text, "reason: needs review") {
		t.Fatalf("approval view missing reason: %q", text)
	}
	if strings.Contains(text, "session 7") || strings.Contains(text, "action 31") {
		t.Fatalf("approval view should not show session/action metadata: %q", text)
	}
}

func TestAppRenderApprovalLines_PrefersInputCWDForScopeContext(t *testing.T) {
	proj := NewProjection(32, 32)
	graph := session.NewGraph()
	if err := graph.Add(&session.Session{
		ID:      7,
		Status:  session.StatusRunning,
		Summary: "scope approval",
		Scope: session.Scope{
			Paths:   []string{"D:/Projects/Go/nox"},
			Perms:   session.ScopeRW,
			Network: session.NetworkDeny,
		},
	}); err != nil {
		t.Fatalf("graph.Add: %v", err)
	}
	proj.SeedOverview(&session.Overview{Graph: graph})
	payload, err := json.Marshal(event.UserApprovalRequestedPayload{
		ActionID: 41,
		Tool:     "code_move",
		Reason:   "target path outside current scope",
		Target:   "supervisor",
		Input: map[string]any{
			"cwd":       "D:/Projects/Go/nox",
			"from_path": "./README",
			"to_path":   "../README",
		},
		RequestedScope: session.Scope{
			Paths: []string{"D:/Projects/Go/nox", "../README"},
			Perms: session.ScopeRW,
		},
	})
	if err != nil {
		t.Fatalf("Marshal approval payload: %v", err)
	}
	proj.Apply(event.Event{Seq: 1, Type: event.TypeUserApprovalRequested, TS: time.Now(), SessionID: ptrSessionID(7), Payload: payload})

	app := NewApp(nil, proj)
	app.selectedSession = 7
	proj.SelectSession(7)

	text := strings.Join(app.renderApprovalLines(120), "\n")
	if !strings.Contains(text, "approval: persistent scope expansion") {
		t.Fatalf("approval view missing persistent scope label: %q", text)
	}
	if !strings.Contains(text, "pwd: D:/Projects/Go/nox") {
		t.Fatalf("approval view missing pwd line: %q", text)
	}
	if strings.Contains(text, "../README (rw)") {
		t.Fatalf("approval view should not dump requested scope paths: %q", text)
	}
}

func TestAppRenderApprovalLines_DistinguishesSingleUseNetworkApprovalAndShowsURL(t *testing.T) {
	proj := NewProjection(32, 32)
	graph := session.NewGraph()
	if err := graph.Add(&session.Session{
		ID:      7,
		Status:  session.StatusRunning,
		Summary: "network approval",
		Scope: session.Scope{
			Paths:   []string{"D:/Projects/Go/nox"},
			Perms:   session.ScopeRW,
			Network: session.NetworkDeny,
		},
	}); err != nil {
		t.Fatalf("graph.Add: %v", err)
	}
	proj.SeedOverview(&session.Overview{Graph: graph})

	payload, err := json.Marshal(event.UserApprovalRequestedPayload{
		ActionID: 51,
		Tool:     "web",
		Reason:   "network denied by scope for web url https://example.com/docs",
		Target:   "supervisor",
		Input: map[string]any{
			"url": "https://example.com/docs",
		},
		RequestedScope: session.Scope{
			Paths:   []string{"D:/Projects/Go/nox"},
			Perms:   session.ScopeRW,
			Network: session.NetworkAllow,
		},
	})
	if err != nil {
		t.Fatalf("Marshal approval payload: %v", err)
	}
	proj.Apply(event.Event{Seq: 1, Type: event.TypeUserApprovalRequested, TS: time.Now(), SessionID: ptrSessionID(7), Payload: payload})

	app := NewApp(nil, proj)
	app.selectedSession = 7
	proj.SelectSession(7)

	text := strings.Join(app.renderApprovalLines(120), "\n")
	if !strings.Contains(text, "url: https://example.com/docs") {
		t.Fatalf("approval view missing url line: %q", text)
	}
	if !strings.Contains(text, "approval: single-use network access") {
		t.Fatalf("approval view missing single-use network label: %q", text)
	}
	if strings.Contains(text, "approval: persistent scope expansion") {
		t.Fatalf("approval view should not show persistent scope label for network approval: %q", text)
	}
}

func TestAppRenderApprovalLines_WhenSelectedSessionHasNone_IsHidden(t *testing.T) {
	proj := NewProjection(32, 32)
	payload, err := json.Marshal(event.UserApprovalRequestedPayload{ActionID: 44, Tool: "terminal", Reason: "other session"})
	if err != nil {
		t.Fatalf("Marshal approval payload: %v", err)
	}
	proj.Apply(event.Event{Seq: 1, Type: event.TypeUserApprovalRequested, TS: time.Now(), SessionID: ptrSessionID(9), Payload: payload})

	app := NewApp(nil, proj)
	app.selectedSession = 7
	proj.SelectSession(7)

	if lines := app.renderApprovalLines(80); len(lines) != 0 {
		t.Fatalf("approval view should be hidden when selected session has no approval, got %q", strings.Join(lines, "\n"))
	}
}

func TestProjectionSeedOverview_WithoutSessionOrderFallsBackToDescendingIDs(t *testing.T) {
	graph := session.NewGraph()
	if err := graph.Add(&session.Session{ID: 12, Status: session.StatusPending, Summary: "twelve"}); err != nil {
		t.Fatalf("graph.Add 12: %v", err)
	}
	if err := graph.Add(&session.Session{ID: 13, Status: session.StatusPending, Summary: "thirteen"}); err != nil {
		t.Fatalf("graph.Add 13: %v", err)
	}
	if err := graph.Add(&session.Session{ID: 14, Status: session.StatusPending, Summary: "fourteen"}); err != nil {
		t.Fatalf("graph.Add 14: %v", err)
	}

	proj := NewProjection(32, 32)
	proj.SeedOverview(&session.Overview{Graph: graph})

	items := proj.SnapshotSessions()
	if len(items) != 3 {
		t.Fatalf("len(items)=%d want 3", len(items))
	}
	if items[0].ID != 14 || items[1].ID != 13 || items[2].ID != 12 {
		t.Fatalf("fallback order = [%d, %d, %d], want [14, 13, 12]", items[0].ID, items[1].ID, items[2].ID)
	}
}

func TestSnapshotSessionsSorted_UsesLatestSessionActivityTime(t *testing.T) {
	proj := NewProjection(32, 32)
	t1 := time.Date(2026, 3, 29, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(1 * time.Minute)
	t3 := t1.Add(2 * time.Minute)

	payload1, err := json.Marshal(struct {
		Session session.Session `json:"session"`
	}{Session: session.Session{ID: 1, Status: session.StatusPending, Summary: "older created, newer log"}})
	if err != nil {
		t.Fatalf("Marshal session 1: %v", err)
	}
	payload2, err := json.Marshal(struct {
		Session session.Session `json:"session"`
	}{Session: session.Session{ID: 2, Status: session.StatusPending, Summary: "newer created"}})
	if err != nil {
		t.Fatalf("Marshal session 2: %v", err)
	}
	statusPayload, err := json.Marshal(event.SessionStatusChangedPayload{From: "pending", To: "running"})
	if err != nil {
		t.Fatalf("Marshal status payload: %v", err)
	}

	proj.Apply(event.Event{Type: event.TypeSessionCreated, TS: t1, SessionID: ptrSessionID(1), Payload: payload1})
	proj.Apply(event.Event{Type: event.TypeSessionCreated, TS: t2, SessionID: ptrSessionID(2), Payload: payload2})
	proj.Apply(event.Event{Type: event.TypeSessionStatusChanged, TS: t3, SessionID: ptrSessionID(1), Payload: statusPayload})

	app := NewApp(nil, proj)
	items := app.snapshotSessionsSorted()
	if len(items) != 2 {
		t.Fatalf("sorted sessions len=%d want 2", len(items))
	}
	if items[0].ID != 2 || items[1].ID != 1 {
		t.Fatalf("sorted session IDs = [%d, %d], want [2, 1]", items[0].ID, items[1].ID)
	}
}

func TestRebuildSessionRows_KeepsCursorBoundToSelectedSessionAfterResort(t *testing.T) {
	proj := NewProjection(32, 32)
	t1 := time.Date(2026, 3, 29, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(1 * time.Minute)
	t3 := t1.Add(2 * time.Minute)

	payload1, err := json.Marshal(struct {
		Session session.Session `json:"session"`
	}{Session: session.Session{ID: 1, Status: session.StatusPending, Summary: "one"}})
	if err != nil {
		t.Fatalf("Marshal session 1: %v", err)
	}
	payload2, err := json.Marshal(struct {
		Session session.Session `json:"session"`
	}{Session: session.Session{ID: 2, Status: session.StatusPending, Summary: "two"}})
	if err != nil {
		t.Fatalf("Marshal session 2: %v", err)
	}
	statusPayload, err := json.Marshal(event.SessionStatusChangedPayload{From: "pending", To: "running"})
	if err != nil {
		t.Fatalf("Marshal status payload: %v", err)
	}

	proj.Apply(event.Event{Type: event.TypeSessionCreated, TS: t1, SessionID: ptrSessionID(1), Payload: payload1})
	proj.Apply(event.Event{Type: event.TypeSessionCreated, TS: t2, SessionID: ptrSessionID(2), Payload: payload2})

	app := NewApp(nil, proj)
	app.selectedSession = 1
	proj.SelectSession(1)
	app.rebuildSessionRows()
	if app.sessionCursor != 2 {
		t.Fatalf("initial cursor=%d want 2", app.sessionCursor)
	}

	proj.Apply(event.Event{Type: event.TypeSessionStatusChanged, TS: t3, SessionID: ptrSessionID(1), Payload: statusPayload})
	app.rebuildSessionRows()

	if app.selectedSession != 1 {
		t.Fatalf("selectedSession=%d want 1", app.selectedSession)
	}
	if app.sessionCursor != 2 {
		t.Fatalf("cursor=%d want 2 after non-input update", app.sessionCursor)
	}
	if app.sessionRows[2].ID != 1 {
		t.Fatalf("row[2]=%+v want session 1", app.sessionRows[2])
	}
}

func TestRebuildSessionRows_FallsBackToTopSessionWhenSelectedMissing(t *testing.T) {
	proj := NewProjection(32, 32)
	t1 := time.Date(2026, 3, 29, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(1 * time.Minute)

	payload1, err := json.Marshal(struct {
		Session session.Session `json:"session"`
	}{Session: session.Session{ID: 1, Status: session.StatusPending, Summary: "one"}})
	if err != nil {
		t.Fatalf("Marshal session 1: %v", err)
	}
	payload2, err := json.Marshal(struct {
		Session session.Session `json:"session"`
	}{Session: session.Session{ID: 2, Status: session.StatusPending, Summary: "two"}})
	if err != nil {
		t.Fatalf("Marshal session 2: %v", err)
	}

	proj.Apply(event.Event{Type: event.TypeSessionCreated, TS: t1, SessionID: ptrSessionID(1), Payload: payload1})
	proj.Apply(event.Event{Type: event.TypeSessionCreated, TS: t2, SessionID: ptrSessionID(2), Payload: payload2})

	app := NewApp(nil, proj)
	app.selectedSession = 99
	proj.SelectSession(99)
	app.rebuildSessionRows()

	if app.selectedSession != 2 {
		t.Fatalf("selectedSession=%d want 2", app.selectedSession)
	}
	if app.sessionCursor != 1 {
		t.Fatalf("cursor=%d want 1", app.sessionCursor)
	}
	if app.sessionRows[1].ID != 2 {
		t.Fatalf("row[1]=%+v want session 2", app.sessionRows[1])
	}
}

func TestRebuildSessionRows_PreservesCreateCursor(t *testing.T) {
	graph := session.NewGraph()
	if err := graph.Add(&session.Session{ID: 1, Status: session.StatusPending, Summary: "one"}); err != nil {
		t.Fatalf("graph.Add: %v", err)
	}
	proj := NewProjection(32, 32)
	proj.SeedOverview(&session.Overview{Graph: graph, SessionOrder: []session.ID{1}})

	app := NewApp(nil, proj)
	app.focus = focusSessions
	app.sessionCursor = 0
	app.rebuildSessionRows()

	if app.sessionCursor != 0 {
		t.Fatalf("sessionCursor=%d want 0", app.sessionCursor)
	}
	if !app.sessionRows[0].Create {
		t.Fatalf("row[0]=%+v want create row", app.sessionRows[0])
	}
}

func TestSubmitInput_TouchesSessionOrderForSubmittedSession(t *testing.T) {
	graph := session.NewGraph()
	if err := graph.Add(&session.Session{ID: 12, Status: session.StatusPending, Summary: "twelve"}); err != nil {
		t.Fatalf("graph.Add 12: %v", err)
	}
	if err := graph.Add(&session.Session{ID: 13, Status: session.StatusPending, Summary: "thirteen"}); err != nil {
		t.Fatalf("graph.Add 13: %v", err)
	}
	if err := graph.Add(&session.Session{ID: 14, Status: session.StatusPending, Summary: "fourteen"}); err != nil {
		t.Fatalf("graph.Add 14: %v", err)
	}
	proj := NewProjection(32, 32)
	proj.SeedOverview(&session.Overview{
		Graph:        graph,
		SessionOrder: []session.ID{13, 12, 14},
	})

	ctrl := &slashCompletionControllerStub{sayCh: make(chan string, 1)}
	app := NewApp(ctrl, proj)
	app.selectedSession = 14
	app.proj.SelectSession(14)
	app.inputBuf.SetPlainText("hello")

	app.submitInput(context.Background())

	if app.sessionRows[1].ID != 14 || app.sessionRows[2].ID != 13 || app.sessionRows[3].ID != 12 {
		t.Fatalf("rows after submit = [%d, %d, %d], want [14, 13, 12]", app.sessionRows[1].ID, app.sessionRows[2].ID, app.sessionRows[3].ID)
	}
}

func TestNewSessionSummaryFromInput(t *testing.T) {
	if got := newSessionSummaryFromInput("  plan runtime watchdog  "); got != "plan runtime watchdog" {
		t.Fatalf("unexpected trimmed summary: %q", got)
	}
	if got := newSessionSummaryFromInput("   "); got != "new session" {
		t.Fatalf("unexpected default summary: %q", got)
	}
}

func TestInputUpFocusesLogTailAndLogDownReturnsToInput(t *testing.T) {
	app := NewApp(nil, NewProjection(32, 32))
	app.selectedSession = 7
	app.appendCmdLog(CmdLogEntry{Kind: CmdLogRuntime, SID: 7, Text: "line one"})
	app.appendCmdLog(CmdLogEntry{Kind: CmdLogRuntime, SID: 7, Text: "line two"})
	app.appendCmdLog(CmdLogEntry{Kind: CmdLogRuntime, SID: 7, Text: "line three"})

	lines, _ := app.currentLogLinesAndHeight()
	if len(lines) < 3 {
		t.Fatalf("expected log lines, got %d", len(lines))
	}

	app.focus = focusInput
	app.handleInputKey(context.Background(), tcell.NewEventKey(tcell.KeyUp, "", tcell.ModNone))
	if app.focus != focusLog {
		t.Fatalf("expected focusLog, got %v", app.focus)
	}
	lines, _ = app.currentLogLinesAndHeight()
	if app.logCursor != len(lines)-1 {
		t.Fatalf("expected tail cursor %d, got %d", len(lines)-1, app.logCursor)
	}

	app.handleLogKey(tcell.NewEventKey(tcell.KeyDown, "", tcell.ModNone))
	if app.focus != focusInput {
		t.Fatalf("expected focusInput after pressing down on log tail, got %v", app.focus)
	}
}

func TestAppendCmdLogKeepsInputFocusedViewAtTail(t *testing.T) {
	app := NewApp(nil, NewProjection(32, 32))
	app.selectedSession = 7
	app.focus = focusInput
	for _, text := range []string{"one", "two", "three"} {
		app.appendCmdLog(CmdLogEntry{Kind: CmdLogRuntime, SID: 7, Text: text})
	}

	lines, height := app.currentLogLinesAndHeight()
	app.clampLogViewport(len(lines), height)
	if app.logCursor != len(lines)-1 {
		t.Fatalf("cursor=%d want tail %d", app.logCursor, len(lines)-1)
	}
	if got, want := app.logViewStart, max(len(lines)-height, 0); got != want {
		t.Fatalf("logViewStart=%d want tail start %d", got, want)
	}
}

func TestAppendCmdLogPreservesScrolledLogFocus(t *testing.T) {
	app := NewApp(nil, NewProjection(32, 32))
	app.selectedSession = 7
	for _, text := range []string{"one", "two", "three"} {
		app.appendCmdLog(CmdLogEntry{Kind: CmdLogRuntime, SID: 7, Text: text})
	}
	app.focusLogTail()
	app.handleLogKey(tcell.NewEventKey(tcell.KeyUp, "", tcell.ModNone))
	scrolledCursor := app.logCursor

	app.appendCmdLog(CmdLogEntry{Kind: CmdLogRuntime, SID: 7, Text: "four"})

	if app.logCursor != scrolledCursor {
		t.Fatalf("cursor=%d want preserved %d", app.logCursor, scrolledCursor)
	}
}

func TestInputUpMovesCursorToPreviousInputLineBeforeFocusingLog(t *testing.T) {
	app := NewApp(nil, NewProjection(32, 32))
	app.focus = focusInput
	app.inputBuf.SetPlainText("abc\ndef")
	app.inputBuf.SetCursor(len([]rune("abc\nde")))

	app.handleInputKey(context.Background(), tcell.NewEventKey(tcell.KeyUp, "", tcell.ModNone))

	if app.focus != focusInput {
		t.Fatalf("expected focusInput to remain, got %v", app.focus)
	}
	if got := app.inputBuf.Cursor(); got != 2 {
		t.Fatalf("cursor=%d want 2", got)
	}
}

func TestInputDownMovesCursorToNextInputLine(t *testing.T) {
	app := NewApp(nil, NewProjection(32, 32))
	app.focus = focusInput
	app.inputBuf.SetPlainText("abc\ndef")
	app.inputBuf.SetCursor(2)

	app.handleInputKey(context.Background(), tcell.NewEventKey(tcell.KeyDown, "", tcell.ModNone))

	if app.focus != focusInput {
		t.Fatalf("expected focusInput to remain, got %v", app.focus)
	}
	if got := app.inputBuf.Cursor(); got != len([]rune("abc\nde")) {
		t.Fatalf("cursor=%d want %d", got, len([]rune("abc\nde")))
	}
}

func TestInputUpDoesNotLandInsidePastePlaceholder(t *testing.T) {
	app := NewApp(nil, NewProjection(32, 32))
	app.focus = focusInput
	app.inputBuf.InsertText("A\n")
	app.inputBuf.InsertPaste(strings.Repeat("x", largePasteThreshold+1))
	app.inputBuf.InsertText("\nB")
	app.inputBuf.SetCursor(app.inputBuf.Len())

	spans := app.inputBuf.PlaceholderSpans()
	if len(spans) != 1 {
		t.Fatalf("placeholder spans=%d want 1", len(spans))
	}

	app.handleInputKey(context.Background(), tcell.NewEventKey(tcell.KeyUp, "", tcell.ModNone))

	if got := app.inputBuf.Cursor(); got != spans[0].start {
		t.Fatalf("cursor=%d want placeholder start %d", got, spans[0].start)
	}
}

func TestInputDownDoesNotLandInsidePastePlaceholder(t *testing.T) {
	app := NewApp(nil, NewProjection(32, 32))
	app.focus = focusInput
	app.inputBuf.InsertText("1234567890123456\n")
	app.inputBuf.InsertPaste(strings.Repeat("x", largePasteThreshold+1))
	app.inputBuf.SetCursor(len([]rune("1234567890123456")))

	spans := app.inputBuf.PlaceholderSpans()
	if len(spans) != 1 {
		t.Fatalf("placeholder spans=%d want 1", len(spans))
	}

	app.handleInputKey(context.Background(), tcell.NewEventKey(tcell.KeyDown, "", tcell.ModNone))

	if got := app.inputBuf.Cursor(); got != spans[0].end {
		t.Fatalf("cursor=%d want placeholder end %d", got, spans[0].end)
	}
}

func TestLogFocusMovesByLineBeforeReturningToInput(t *testing.T) {
	app := NewApp(nil, NewProjection(32, 32))
	app.selectedSession = 9
	app.appendCmdLog(CmdLogEntry{Kind: CmdLogRuntime, SID: 9, Text: "alpha"})
	app.appendCmdLog(CmdLogEntry{Kind: CmdLogRuntime, SID: 9, Text: "beta"})
	app.appendCmdLog(CmdLogEntry{Kind: CmdLogRuntime, SID: 9, Text: "gamma"})

	app.focusLogTail()
	last := app.logCursor

	app.handleLogKey(tcell.NewEventKey(tcell.KeyUp, "", tcell.ModNone))
	if app.focus != focusLog {
		t.Fatalf("expected log focus to remain after moving up, got %v", app.focus)
	}
	if app.logCursor != last-1 {
		t.Fatalf("expected cursor %d after moving up, got %d", last-1, app.logCursor)
	}

	app.handleLogKey(tcell.NewEventKey(tcell.KeyDown, "", tcell.ModNone))
	if app.focus != focusLog {
		t.Fatalf("expected log focus to stay on last line before exiting, got %v", app.focus)
	}
	if app.logCursor != last {
		t.Fatalf("expected cursor to return to tail %d, got %d", last, app.logCursor)
	}
}

func TestTabOnlySwitchesBetweenSessionsAndInput(t *testing.T) {
	app := NewApp(nil, NewProjection(32, 32))

	app.focus = focusSessions
	app.handleKey(context.Background(), tcell.NewEventKey(tcell.KeyTAB, "", tcell.ModNone))
	if app.focus != focusInput {
		t.Fatalf("expected input focus after tab from sessions, got %v", app.focus)
	}

	app.focus = focusLog
	app.handleKey(context.Background(), tcell.NewEventKey(tcell.KeyTAB, "", tcell.ModNone))
	if app.focus != focusSessions {
		t.Fatalf("expected sessions focus after tab from log, got %v", app.focus)
	}
}

func TestCurrentLayoutHidesSessionsOutsideSessionsFocus(t *testing.T) {
	app := NewApp(nil, NewProjection(32, 32))

	app.focus = focusSessions
	layout := app.currentLayout()
	if !layout.showSessions {
		t.Fatalf("expected sessions to be visible when sessions pane is focused")
	}

	app.focus = focusInput
	layout = app.currentLayout()
	if layout.showSessions {
		t.Fatalf("expected sessions to be hidden when input pane is focused")
	}
	if layout.rightX != 0 {
		t.Fatalf("expected right pane to start at 0 when sessions are hidden, got %d", layout.rightX)
	}
}

func TestCurrentLayoutInputHeightTracksRenderedLineCount(t *testing.T) {
	app := NewApp(nil, NewProjection(32, 32))
	app.focus = focusInput
	app.inputBuf.SetPlainText("one\ntwo\nthree")

	layout := app.layoutForSize(120, 32)

	if got := layout.inputBoxH; got != 5 {
		t.Fatalf("inputBoxH=%d want 5", got)
	}
	if layout.approvalBoxH != 0 {
		t.Fatalf("approvalBoxH=%d want hidden approval box", layout.approvalBoxH)
	}
	if got := layout.logBoxH; got != layout.contentH-layout.inputBoxH-1 {
		t.Fatalf("logBoxH=%d inconsistent with content=%d input=%d", got, layout.contentH, layout.inputBoxH)
	}
}

func TestCurrentLayoutInputHeightExpandsForWrappedText(t *testing.T) {
	app := NewApp(nil, NewProjection(32, 32))
	app.focus = focusInput
	app.inputBuf.SetPlainText(strings.Repeat("a", 80))

	layout := app.layoutForSize(40, 20)

	if got := layout.inputBoxH; got != 5 {
		t.Fatalf("inputBoxH=%d want 5", got)
	}
}

func TestCurrentLayoutInputHeightKeepsLogMinimum(t *testing.T) {
	app := NewApp(nil, NewProjection(32, 32))
	app.focus = focusInput
	app.inputBuf.SetPlainText(strings.Repeat("a", 2000))

	layout := app.layoutForSize(40, 12)

	if layout.logBoxH < 3 {
		t.Fatalf("logBoxH=%d want at least 3", layout.logBoxH)
	}
	if layout.approvalBoxH != 0 {
		t.Fatalf("approvalBoxH=%d want hidden approval box", layout.approvalBoxH)
	}
	if got, max := layout.inputBoxH, layout.contentH-3-1; got != max {
		t.Fatalf("inputBoxH=%d want capped value %d", got, max)
	}
}

func TestCurrentLayout_WithSelectedApproval_ShowsApprovalBoxAndReservesHeight(t *testing.T) {
	proj := NewProjection(32, 32)
	payload, err := json.Marshal(event.UserApprovalRequestedPayload{
		ActionID: 51,
		Tool:     "terminal",
		Reason:   "needs review",
		Input: map[string]any{
			"content": "Write-Output risky",
		},
	})
	if err != nil {
		t.Fatalf("Marshal approval payload: %v", err)
	}
	proj.Apply(event.Event{Seq: 1, Type: event.TypeUserApprovalRequested, TS: time.Now(), SessionID: ptrSessionID(7), Payload: payload})

	app := NewApp(nil, proj)
	app.focus = focusInput
	app.selectedSession = 7
	proj.SelectSession(7)

	layout := app.layoutForSize(120, 32)

	if layout.approvalBoxH < 5 {
		t.Fatalf("approvalBoxH=%d want at least 5", layout.approvalBoxH)
	}
	if layout.inputBoxY != layout.approvalBoxY+layout.approvalBoxH+1 {
		t.Fatalf("inputBoxY=%d inconsistent with approval box", layout.inputBoxY)
	}
	if layout.logBoxH != layout.contentH-layout.inputBoxH-layout.approvalBoxH-2 {
		t.Fatalf("logBoxH=%d inconsistent with content=%d input=%d approval=%d", layout.logBoxH, layout.contentH, layout.inputBoxH, layout.approvalBoxH)
	}
}

func TestLogEnterOpensPreviewAndEscapeClosesIt(t *testing.T) {
	app := NewApp(nil, NewProjection(32, 32))
	app.selectedSession = 11
	app.appendCmdLog(CmdLogEntry{
		Kind:   CmdLogLLM,
		SID:    11,
		Text:   "llm reply",
		Detail: "tokens: 42",
		Reply:  "hello world",
	})

	app.focusLogTail()
	app.handleLogKey(tcell.NewEventKey(tcell.KeyEnter, "", tcell.ModNone))
	if !app.previewOpen {
		t.Fatalf("expected preview to open")
	}
	if len(app.previewTabs) == 0 {
		t.Fatalf("expected preview tabs")
	}

	app.handleKey(context.Background(), tcell.NewEventKey(tcell.KeyEscape, "", tcell.ModNone))
	if app.previewOpen {
		t.Fatalf("expected preview to close on escape")
	}
}

func TestPreviewPressCUsesClipboardWriter(t *testing.T) {
	app := NewApp(nil, NewProjection(32, 32))
	app.previewOpen = true
	app.previewTabs = []cmdLogPreviewTab{{name: "Prompt", copy: "full prompt text"}}

	var copied string
	prev := clipboardWriteText
	clipboardWriteText = func(text string) error {
		copied = text
		return nil
	}
	defer func() { clipboardWriteText = prev }()

	app.handlePreviewKey(tcell.NewEventKey(tcell.KeyRune, "c", tcell.ModNone))
	if copied != "full prompt text" {
		t.Fatalf("copied=%q", copied)
	}
}

func TestPreviewPromptDefaultsToTailForLongContent(t *testing.T) {
	app := NewApp(nil, NewProjection(32, 32))
	longPrompt := strings.Repeat("line\n", 200)
	app.previewTabs = []cmdLogPreviewTab{{name: "Prompt", display: longPrompt, copy: longPrompt}}
	app.previewOpen = true

	app.resetPreviewScrollForCurrentTab()
	if app.previewScroll <= 0 {
		t.Fatalf("expected prompt preview to default near tail, got %d", app.previewScroll)
	}
}

func TestPreviewRenderLines_UsesRawPromptTextInsteadOfTagStripping(t *testing.T) {
	tab := cmdLogPreviewTab{
		name:    "Prompt",
		display: tuiEscape("[system]\nabc\n[user]\ndef"),
		copy:    "[system]\nabc\n[user]\ndef",
	}
	lines := previewRenderLines(tab, 80)
	rendered := strings.Join(lines, "\n")
	if !strings.Contains(rendered, "[system]") || !strings.Contains(rendered, "[user]") {
		t.Fatalf("preview lost raw prompt markers: %q", rendered)
	}
}

func TestSubmitCreateSessionDialog_UsesSelectedRoleAndProvider(t *testing.T) {
	ctrl := &createSessionCaptureController{
		summaryCh:  make(chan string, 1),
		roleCh:     make(chan session.Role, 1),
		providerCh: make(chan string, 1),
		modelCh:    make(chan string, 1),
	}
	app := NewApp(ctrl, NewProjection(32, 32))
	app.createDialog = createSessionDialogState{
		open:          true,
		field:         createFieldCreate,
		summary:       "investigate crash path",
		model:         newInputBuffer(),
		roles:         []session.Role{session.RoleWorker, session.RoleReviewer, session.RoleSupervisor},
		roleIndex:     2,
		providers:     []providerChoice{{Label: "(default)"}, {Label: "demo", ProviderName: "demo", Model: "gpt-x"}},
		providerIndex: 1,
	}
	app.createDialog.model.SetPlainText("gpt-x")

	app.submitCreateSessionDialog(context.Background())

	select {
	case summary := <-ctrl.summaryCh:
		if summary != "investigate crash path" {
			t.Fatalf("summary=%q", summary)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for CreateSession summary")
	}
	if role := <-ctrl.roleCh; role != session.RoleSupervisor {
		t.Fatalf("role=%q", role)
	}
	if provider := <-ctrl.providerCh; provider != "demo" {
		t.Fatalf("provider=%q", provider)
	}
	if model := <-ctrl.modelCh; model != "gpt-x" {
		t.Fatalf("model=%q", model)
	}
}

func TestInvokeCommand_ProviderUsesAvailableProviderModel(t *testing.T) {
	defer func() {
		_ = noxconfig.SaveUserProviders(nil)
	}()

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if err := os.MkdirAll(filepath.Join(home, ".nox"), 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := noxconfig.SaveUserProviders([]noxconfig.ProviderConfig{{
		Name:  "demo",
		Type:  "mock",
		Model: "gpt-x",
	}}); err != nil {
		t.Fatalf("SaveUserProviders: %v", err)
	}

	ctrl := &createSessionCaptureController{
		providerCh: make(chan string, 1),
		modelCh:    make(chan string, 1),
		setSIDCh:   make(chan session.ID, 1),
	}
	app := NewApp(ctrl, NewProjection(32, 32))

	if errText := app.invokeCommand(context.Background(), Command{Kind: CmdPROVIDER, SID: 7, ProviderName: "demo"}); errText != "" {
		t.Fatalf("invokeCommand err=%q", errText)
	}
	if sid := <-ctrl.setSIDCh; sid != 7 {
		t.Fatalf("sid=%d want 7", sid)
	}
	if provider := <-ctrl.providerCh; provider != "demo" {
		t.Fatalf("provider=%q want demo", provider)
	}
	if model := <-ctrl.modelCh; model != "gpt-x" {
		t.Fatalf("model=%q want gpt-x", model)
	}
}

func TestCreateDialogProviderDropdownStartsWithEdit(t *testing.T) {
	app := NewApp(nil, NewProjection(32, 32))
	app.createDialog = createSessionDialogState{
		open:          true,
		field:         createFieldProvider,
		providers:     []providerChoice{{Label: "demo", ProviderName: "demo"}, {Label: "prod", ProviderName: "prod"}},
		providerIndex: 0,
	}
	app.openCreateDialogDropdown(createFieldProvider)
	options := app.currentCreateDialogDropdownOptions()
	if len(options) != 3 {
		t.Fatalf("expected provider dropdown options, got %v", options)
	}
	if options[0] != "[edit]" {
		t.Fatalf("first provider dropdown option = %q, want [edit]", options[0])
	}
	if options[1] != "demo" || options[2] != "prod" {
		t.Fatalf("unexpected provider dropdown options: %v", options)
	}
}

func TestCreateDialogEnterOnRoleOpensDropdown(t *testing.T) {
	app := NewApp(nil, NewProjection(32, 32))
	app.createDialog = createSessionDialogState{
		open:      true,
		field:     createFieldRole,
		roles:     []session.Role{session.RoleWorker, session.RoleReviewer},
		roleIndex: 0,
	}
	app.handleCreateDialogEnter(context.Background())
	if !app.createDialog.dropdownOpen {
		t.Fatal("expected role dropdown to open")
	}
	if app.createDialog.dropdownField != createFieldRole {
		t.Fatalf("dropdownField=%v", app.createDialog.dropdownField)
	}
}

func TestProviderEditorSelectDropdownStartsWithNew(t *testing.T) {
	app := NewApp(nil, NewProjection(32, 32))
	app.providerEdit = providerEditorDialogState{
		open:      true,
		field:     providerEditorSelect,
		providers: []noxconfig.ProviderConfig{{Name: "demo"}},
	}
	app.openProviderEditorDropdown(providerEditorSelect)
	options := app.currentProviderEditorDropdownOptions()
	if len(options) != 2 {
		t.Fatalf("unexpected provider editor options: %v", options)
	}
	if options[0] != "[new]" {
		t.Fatalf("first provider editor option = %q, want [new]", options[0])
	}
	if options[1] != "demo" {
		t.Fatalf("second provider editor option = %q, want demo", options[1])
	}
}

func TestSaveProviderEditorDialogPersistsToProvidersFile(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)

	app := NewApp(nil, NewProjection(32, 32))
	app.providerEdit = providerEditorDialogState{
		open:      true,
		providers: []noxconfig.ProviderConfig{{}},
		selected:  0,
		name:      newInputBuffer(),
		model:     newInputBuffer(),
		baseURL:   newInputBuffer(),
		apiKey:    newInputBuffer(),
		types:     []string{"openai", "deepseek", "human", "mock"},
		protocols: []string{string(noxconfig.ProviderProtocolChatCompletions), string(noxconfig.ProviderProtocolResponses)},
		typeIndex: 0,
	}
	app.providerEdit.name.SetPlainText("demo")
	app.providerEdit.model.SetPlainText("gpt-test")
	app.providerEdit.baseURL.SetPlainText("https://example.com")
	app.providerEdit.apiKey.SetPlainText("secret")
	app.providerEdit.protocolIndex = 1

	app.saveProviderEditorDialog()

	providers, err := noxconfig.LoadUserProviders()
	if err != nil {
		t.Fatalf("LoadUserProviders: %v", err)
	}
	if len(providers) != 1 {
		t.Fatalf("providers=%v", providers)
	}
	if providers[0].Name != "demo" || providers[0].Model != "gpt-test" || providers[0].BaseURL != "https://example.com" || providers[0].Protocol != noxconfig.ProviderProtocolResponses {
		t.Fatalf("unexpected persisted provider: %+v", providers[0])
	}
}

func TestSaveProviderEditorDialogPersistsEditedExistingProvider(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	if err := noxconfig.SaveUserProviders([]noxconfig.ProviderConfig{{
		Name:     "demo",
		Type:     "openai",
		Model:    "gpt-old",
		Protocol: noxconfig.ProviderProtocolChatCompletions,
		BaseURL:  "https://old.example.com",
		APIKey:   "old-secret",
	}}); err != nil {
		t.Fatalf("SaveUserProviders seed: %v", err)
	}

	app := NewApp(nil, NewProjection(32, 32))
	app.openProviderEditorDialog()
	app.providerEdit.name.SetPlainText("demo-new")
	app.providerEdit.model.SetPlainText("gpt-new")
	app.providerEdit.baseURL.SetPlainText("https://new.example.com")
	app.providerEdit.apiKey.SetPlainText("new-secret")
	app.providerEdit.protocolIndex = 1

	app.saveProviderEditorDialog()

	providers, err := noxconfig.LoadUserProviders()
	if err != nil {
		t.Fatalf("LoadUserProviders: %v", err)
	}
	if len(providers) != 1 {
		t.Fatalf("providers=%v", providers)
	}
	if got := providers[0]; got.Name != "demo-new" || got.Model != "gpt-new" || got.Protocol != noxconfig.ProviderProtocolResponses || got.BaseURL != "https://new.example.com" || got.APIKey != "new-secret" {
		t.Fatalf("unexpected persisted provider after edit: %+v", got)
	}
}

func TestTopProviderEditorDialogPersistsOrder(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	if err := noxconfig.SaveUserProviders([]noxconfig.ProviderConfig{
		{Name: "alpha", Type: "openai", Model: "m1", BaseURL: "https://a", APIKey: "k1"},
		{Name: "beta", Type: "openai", Model: "m2", BaseURL: "https://b", APIKey: "k2"},
	}); err != nil {
		t.Fatalf("SaveUserProviders seed: %v", err)
	}

	app := NewApp(nil, NewProjection(32, 32))
	app.openProviderEditorDialog()
	app.providerEdit.selected = 1
	app.loadProviderEditorSelection()

	app.topProviderEditorDialog()

	providers, err := noxconfig.LoadUserProviders()
	if err != nil {
		t.Fatalf("LoadUserProviders: %v", err)
	}
	if len(providers) != 2 {
		t.Fatalf("providers=%v", providers)
	}
	if providers[0].Name != "beta" || providers[1].Name != "alpha" {
		t.Fatalf("unexpected provider order: %+v", providers)
	}
}

func TestTopProviderEditorDialogPersistsEditedSelectionBeforeReordering(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	if err := noxconfig.SaveUserProviders([]noxconfig.ProviderConfig{
		{Name: "alpha", Type: "openai", Model: "m1", BaseURL: "https://a", APIKey: "k1"},
		{Name: "beta", Type: "openai", Model: "m2", BaseURL: "https://b", APIKey: "k2"},
	}); err != nil {
		t.Fatalf("SaveUserProviders seed: %v", err)
	}

	app := NewApp(nil, NewProjection(32, 32))
	app.openProviderEditorDialog()
	app.providerEdit.selected = 1
	app.loadProviderEditorSelection()
	app.providerEdit.name.SetPlainText("beta-top")
	app.providerEdit.model.SetPlainText("m2-new")
	app.providerEdit.baseURL.SetPlainText("https://beta-new")
	app.providerEdit.apiKey.SetPlainText("k2-new")

	app.topProviderEditorDialog()

	providers, err := noxconfig.LoadUserProviders()
	if err != nil {
		t.Fatalf("LoadUserProviders: %v", err)
	}
	if len(providers) != 2 {
		t.Fatalf("providers=%v", providers)
	}
	if got := providers[0]; got.Name != "beta-top" || got.Model != "m2-new" || got.BaseURL != "https://beta-new" || got.APIKey != "k2-new" {
		t.Fatalf("unexpected top provider after edit: %+v", got)
	}
	if providers[1].Name != "alpha" {
		t.Fatalf("unexpected provider order after top: %+v", providers)
	}
}

func TestSaveProviderEditorDialogSelectsInvalidProviderAndMarksMissingFields(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	if err := noxconfig.SaveUserProviders([]noxconfig.ProviderConfig{
		{Name: "test", Type: "openai", Model: "gpt-bad", APIKey: "bad-key"},
		{Name: "wxb2", Type: "openai", Model: "gpt-5.4-free", BaseURL: "http://10.214.211.52:5835/v1", APIKey: "abcdefghijklmnopqrstuvwxyz1234567890ABCDEFGHIJKLMNO"},
	}); err == nil {
		t.Fatal("expected seed with missing base_url to fail")
	}

	app := NewApp(nil, NewProjection(32, 32))
	app.providerEdit = providerEditorDialogState{
		open: true,
		providers: []noxconfig.ProviderConfig{
			{Name: "test", Type: "openai", Model: "gpt-bad", APIKey: "bad-key"},
			{Name: "wxb2", Type: "openai", Model: "gpt-5.4-free", BaseURL: "http://10.214.211.52:5835/v1", APIKey: "abcdefghijklmnopqrstuvwxyz1234567890ABCDEFGHIJKLMNO"},
		},
		selected:  1,
		name:      newInputBuffer(),
		model:     newInputBuffer(),
		baseURL:   newInputBuffer(),
		apiKey:    newInputBuffer(),
		types:     []string{"openai", "deepseek", "human", "mock"},
		protocols: []string{string(noxconfig.ProviderProtocolChatCompletions), string(noxconfig.ProviderProtocolResponses)},
		typeIndex: 0,
	}
	app.loadProviderEditorSelection()

	app.saveProviderEditorDialog()

	if app.providerEdit.selected != 0 {
		t.Fatalf("selected=%d want 0", app.providerEdit.selected)
	}
	if app.providerEdit.errorText == "" || !strings.Contains(app.providerEdit.errorText, `provider #1 "test" missing required fields: BaseURL`) {
		t.Fatalf("errorText=%q", app.providerEdit.errorText)
	}
	if !app.providerEdit.invalidFields[providerEditorBaseURL] {
		t.Fatalf("expected BaseURL field to be marked invalid, invalidFields=%v", app.providerEdit.invalidFields)
	}
	if got := app.providerEdit.name.VisibleText(); got != "test" {
		t.Fatalf("name=%q want test", got)
	}
}

func TestValidateProviderEditorConfig_MockDoesNotRequireAPIKey(t *testing.T) {
	err := validateProviderEditorConfig(0, noxconfig.ProviderConfig{
		Name:  "demo",
		Type:  "mock",
		Model: "mock-model",
	})
	if err != nil {
		t.Fatalf("validateProviderEditorConfig: %v", err)
	}
}

func TestOpenProviderEditorDialogLoadsPersistedProtocol(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	if err := noxconfig.SaveUserProviders([]noxconfig.ProviderConfig{{
		Name:     "demo",
		Type:     "openai",
		Model:    "gpt-test",
		Protocol: noxconfig.ProviderProtocolResponses,
		BaseURL:  "https://example.com",
		APIKey:   "secret",
	}}); err != nil {
		t.Fatalf("SaveUserProviders seed: %v", err)
	}

	app := NewApp(nil, NewProjection(32, 32))
	app.openProviderEditorDialog()

	if got := app.providerEditorProtocolText(); !strings.Contains(got, string(noxconfig.ProviderProtocolResponses)) {
		t.Fatalf("protocol text=%q", got)
	}
}

func TestValidateProviderEditorConfig_RejectsInvalidProtocol(t *testing.T) {
	err := validateProviderEditorConfig(0, noxconfig.ProviderConfig{
		Name:     "demo",
		Type:     "openai",
		Model:    "gpt-test",
		Protocol: noxconfig.ProviderProtocol("xml_reply"),
		BaseURL:  "https://example.com",
		APIKey:   "secret",
	})
	if err == nil {
		t.Fatal("expected invalid protocol to fail")
	}
	vErr, ok := err.(*providerEditorValidationError)
	if !ok {
		t.Fatalf("err=%T %v", err, err)
	}
	if len(vErr.fields) != 1 || vErr.fields[0] != providerEditorProtocol {
		t.Fatalf("fields=%v", vErr.fields)
	}
}

func TestHandleKeyCtrlCClearsInputBeforeExit(t *testing.T) {
	app := NewApp(nil, NewProjection(32, 32))
	app.inputBuf.SetPlainText("draft command")
	first := app.handleKey(context.Background(), tcell.NewEventKey(tcell.KeyCtrlC, "", tcell.ModNone))
	if first {
		t.Fatal("expected first Ctrl+C to clear input instead of exiting")
	}
	if app.inputBuf.Len() != 0 {
		t.Fatalf("input length=%d want 0", app.inputBuf.Len())
	}
	if app.closing.Load() {
		t.Fatal("expected app to remain open after clearing input")
	}

	second := app.handleKey(context.Background(), tcell.NewEventKey(tcell.KeyCtrlC, "", tcell.ModNone))
	if !second {
		t.Fatal("expected second Ctrl+C to exit when input is empty")
	}
	if !app.closing.Load() {
		t.Fatal("expected app to be marked closing after second Ctrl+C")
	}
}

func TestHandleKeyCtrlCUsesManagedForceExitPath(t *testing.T) {
	ctrl := &managedExitCaptureController{}
	app := NewApp(ctrl, NewProjection(32, 32))

	quit := app.handleKey(context.Background(), tcell.NewEventKey(tcell.KeyCtrlC, "", tcell.ModNone))
	if quit {
		t.Fatal("expected Ctrl+C to keep the event loop alive until runtime force-exit finishes")
	}
	if app.closing.Load() {
		t.Fatal("expected app to remain open while runtime force-exit is still being coordinated")
	}
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) && (len(ctrl.forceReasons) == 0 || !app.closing.Load()) {
		time.Sleep(10 * time.Millisecond)
	}
	if len(ctrl.forceReasons) != 1 || ctrl.forceReasons[0] != "user interrupted" {
		t.Fatalf("forceReasons=%v", ctrl.forceReasons)
	}
	if !app.closing.Load() {
		t.Fatal("expected app to mark closing after managed force-exit completed")
	}
	if len(ctrl.safeReasons) != 0 {
		t.Fatalf("safeReasons=%v want none", ctrl.safeReasons)
	}
}

func TestHandleKeyCtrlCDoesNotBlockEventLoopWhileManagedForceExitRuns(t *testing.T) {
	block := make(chan struct{})
	ctrl := &managedExitCaptureController{forceBlock: block}
	app := NewApp(ctrl, NewProjection(32, 32))

	start := time.Now()
	quit := app.handleKey(context.Background(), tcell.NewEventKey(tcell.KeyCtrlC, "", tcell.ModNone))
	elapsed := time.Since(start)
	if quit {
		t.Fatal("expected Ctrl+C to wait for runtime force-exit completion before terminating the event loop")
	}
	if elapsed > 100*time.Millisecond {
		t.Fatalf("Ctrl+C handling blocked for %v", elapsed)
	}

	done := make(chan struct{})
	go func() {
		_, _ = app.WaitForPendingExit()
		close(done)
	}()

	select {
	case <-done:
		t.Fatal("WaitForPendingExit should block until force exit finishes")
	case <-time.After(50 * time.Millisecond):
	}

	close(block)
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("WaitForPendingExit did not finish after managed force exit completed")
	}
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) && !app.closing.Load() {
		time.Sleep(10 * time.Millisecond)
	}
	if !app.closing.Load() {
		t.Fatal("expected app to mark closing after managed force exit completed")
	}
}

func TestAppRequestForceExitFromOutsideEventLoopUsesManagedForceExit(t *testing.T) {
	block := make(chan struct{})
	ctrl := &managedExitCaptureController{forceBlock: block}
	app := NewApp(ctrl, NewProjection(32, 32))

	start := time.Now()
	app.RequestForceExit("process interrupted")
	if elapsed := time.Since(start); elapsed > 100*time.Millisecond {
		t.Fatalf("RequestForceExit blocked for %v", elapsed)
	}
	if app.closing.Load() {
		t.Fatal("expected app to stay open until managed force-exit completes")
	}
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) && len(ctrl.forceReasons) == 0 {
		time.Sleep(10 * time.Millisecond)
	}
	if len(ctrl.forceReasons) != 1 || ctrl.forceReasons[0] != "process interrupted" {
		t.Fatalf("forceReasons=%v", ctrl.forceReasons)
	}

	done := make(chan struct{})
	go func() {
		_, _ = app.WaitForPendingExit()
		close(done)
	}()

	select {
	case <-done:
		t.Fatal("WaitForPendingExit should block while managed force-exit is still running")
	case <-time.After(50 * time.Millisecond):
	}

	close(block)
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("WaitForPendingExit did not finish after external force-exit completed")
	}
	deadline = time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) && !app.closing.Load() {
		time.Sleep(10 * time.Millisecond)
	}
	if !app.closing.Load() {
		t.Fatal("expected app to mark closing after external force-exit completed")
	}
	if len(ctrl.safeReasons) != 0 {
		t.Fatalf("safeReasons=%v want none", ctrl.safeReasons)
	}
}

func TestExitCommandUsesManagedSafeExitPath(t *testing.T) {
	ctrl := &managedExitCaptureController{}
	app := NewApp(ctrl, NewProjection(32, 32))
	app.focus = focusInput
	app.inputBuf.SetPlainText("/exit")

	quit := app.handleEvent(context.Background(), tcell.NewEventKey(tcell.KeyEnter, "", tcell.ModNone))
	if quit {
		t.Fatal("expected /exit to keep the event loop alive until managed safe-exit completes")
	}
	if app.inputBuf.Len() != 0 {
		t.Fatalf("input length=%d want 0", app.inputBuf.Len())
	}
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		app.drainUpdates()
		if len(ctrl.safeReasons) == 1 && app.closing.Load() {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(ctrl.safeReasons) != 1 || ctrl.safeReasons[0] != "user requested exit" {
		t.Fatalf("safeReasons=%v", ctrl.safeReasons)
	}
	if !app.closing.Load() {
		t.Fatal("expected app to be marked closing after managed safe-exit completes")
	}
	if len(ctrl.forceReasons) != 0 {
		t.Fatalf("forceReasons=%v want none", ctrl.forceReasons)
	}
}

func TestExitForceCommandUsesManagedForceExitPath(t *testing.T) {
	block := make(chan struct{})
	ctrl := &managedExitCaptureController{forceBlock: block}
	app := NewApp(ctrl, NewProjection(32, 32))
	app.focus = focusInput
	app.inputBuf.SetPlainText("/exit force")

	quit := app.handleEvent(context.Background(), tcell.NewEventKey(tcell.KeyEnter, "", tcell.ModNone))
	if quit {
		t.Fatal("expected /exit force to keep the event loop alive until runtime force-exit finishes")
	}
	if app.closing.Load() {
		t.Fatal("expected app to remain open while managed force-exit is running")
	}
	close(block)
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) && (len(ctrl.forceReasons) == 0 || !app.closing.Load()) {
		time.Sleep(10 * time.Millisecond)
	}
	if len(ctrl.forceReasons) != 1 || ctrl.forceReasons[0] != "user forced exit" {
		t.Fatalf("forceReasons=%v", ctrl.forceReasons)
	}
	if !app.closing.Load() {
		t.Fatal("expected app to mark closing after managed force-exit completed")
	}
	if len(ctrl.safeReasons) != 0 {
		t.Fatalf("safeReasons=%v want none", ctrl.safeReasons)
	}
}

func TestExitCommandShowsSafePointBlockers(t *testing.T) {
	ctrl := &managedExitCaptureController{
		safeBlockers: []session.ID{7},
	}
	app := NewApp(ctrl, NewProjection(32, 32))
	app.focus = focusInput
	app.selectedSession = 7
	app.inputBuf.SetPlainText("/exit")

	quit := app.handleEvent(context.Background(), tcell.NewEventKey(tcell.KeyEnter, "", tcell.ModNone))
	if quit {
		t.Fatal("expected /exit to keep the event loop running when sessions are not at safe point")
	}
	if app.closing.Load() {
		t.Fatal("expected app to remain open when /exit is rejected")
	}
	if app.inputBuf.Len() != 0 {
		t.Fatalf("input length=%d want 0", app.inputBuf.Len())
	}
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		app.drainUpdates()
		entries := app.logEntriesForSelection()
		if len(entries) >= 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	entries := app.logEntriesForSelection()
	if len(entries) < 2 {
		t.Fatalf("expected rejection logs, got %#v", entries)
	}
	if entries[len(entries)-2].Text != "cannot exit: sessions not at safe point" {
		t.Fatalf("summary log=%q", entries[len(entries)-2].Text)
	}
	if entries[len(entries)-1].Text != "session 7" {
		t.Fatalf("detail log=%q", entries[len(entries)-1].Text)
	}
}

func TestExitCommandWithRealRuntimePendingApprovalReturnsPromptly(t *testing.T) {
	app, rt, sid, logPath := newApprovalBlockedApp(t)
	defer func() {
		_, _ = rt.ForceExit(context.Background(), "cleanup")
		_ = os.Remove(logPath)
	}()

	app.inputBuf.SetPlainText("/exit")
	done := make(chan bool, 1)
	go func() {
		done <- app.handleEvent(context.Background(), tcell.NewEventKey(tcell.KeyEnter, "", tcell.ModNone))
	}()

	select {
	case quit := <-done:
		if quit {
			t.Fatal("expected /exit to refuse exit when approval is pending")
		}
	case <-time.After(time.Second):
		t.Fatal("/exit hung with pending approval")
	}

	if app.closing.Load() {
		t.Fatal("expected app to remain open after safe exit rejection")
	}
	if app.inputBuf.Len() != 0 {
		t.Fatalf("expected /exit command to be consumed, input length=%d", app.inputBuf.Len())
	}
	got, ok := rt.SessionByID(sid)
	if !ok {
		t.Fatalf("missing session %d", sid)
	}
	if got.Status != session.StatusRunning {
		t.Fatalf("/exit must not interrupt the session, got status=%s", got.Status)
	}
}

func TestExitForceCommandWithRealRuntimePendingApprovalCompletes(t *testing.T) {
	app, rt, sid, logPath := newApprovalBlockedApp(t)
	defer func() {
		_, _ = rt.ForceExit(context.Background(), "cleanup")
		_ = os.Remove(logPath)
	}()

	app.inputBuf.SetPlainText("/exit force")
	done := make(chan bool, 1)
	go func() {
		done <- app.handleEvent(context.Background(), tcell.NewEventKey(tcell.KeyEnter, "", tcell.ModNone))
	}()

	select {
	case quit := <-done:
		if quit {
			t.Fatal("expected /exit force to keep the event loop alive until runtime shutdown completes")
		}
	case <-time.After(time.Second):
		t.Fatal("/exit force command handling hung")
	}

	waitDone := make(chan struct{})
	var (
		lines []string
		err   error
	)
	go func() {
		lines, err = app.WaitForPendingExit()
		close(waitDone)
	}()

	select {
	case <-waitDone:
	case <-time.After(2 * time.Second):
		t.Fatal("/exit force did not finish managed exit with pending approval")
	}
	if err != nil {
		t.Fatalf("WaitForPendingExit: %v (lines=%v)", err, lines)
	}
	if len(lines) != 0 {
		t.Fatalf("unexpected exit blocker lines: %v", lines)
	}
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) && !app.closing.Load() {
		time.Sleep(10 * time.Millisecond)
	}
	if !app.closing.Load() {
		t.Fatal("expected app to close after /exit force completes")
	}
	got, ok := rt.SessionByID(sid)
	if !ok {
		t.Fatalf("missing session %d", sid)
	}
	if got.Status != session.StatusAborted {
		t.Fatalf("expected forced exit to abort session, got status=%s", got.Status)
	}
}

func TestRunExitCommandWithRealRuntimePendingApprovalStaysResponsive(t *testing.T) {
	app, rt, sid, logPath := newApprovalBlockedApp(t)
	defer func() {
		_, _ = rt.ForceExit(context.Background(), "cleanup")
		_ = os.Remove(logPath)
	}()
	screen := newInterruptScreen(32)
	oldFactory := newScreen
	newScreen = func() (tcell.Screen, error) { return screen, nil }
	defer func() { newScreen = oldFactory }()

	app.inputBuf.SetPlainText("/exit")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	runDone := make(chan error, 1)
	go func() {
		runDone <- app.Run(ctx, logPath)
	}()

	waitForAppRunReady(t, app, rt, sid, screen, 2*time.Second)
	screen.EventQ() <- tcell.NewEventKey(tcell.KeyEnter, "", tcell.ModNone)

	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) && app.inputBuf.Len() != 0 {
		time.Sleep(10 * time.Millisecond)
	}
	if app.inputBuf.Len() != 0 {
		t.Fatal("/exit command was not processed while app was running")
	}
	if app.closing.Load() {
		t.Fatal("expected /exit to keep app open when approval is pending")
	}

	select {
	case err := <-runDone:
		t.Fatalf("app.Run exited unexpectedly: %v", err)
	case <-time.After(200 * time.Millisecond):
	}

	cancel()
	select {
	case err := <-runDone:
		if err != context.Canceled {
			t.Fatalf("app.Run err=%v want context.Canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("app.Run did not exit after context cancellation")
	}

	got, ok := rt.SessionByID(sid)
	if !ok {
		t.Fatalf("missing session %d", sid)
	}
	if got.Status != session.StatusRunning {
		t.Fatalf("/exit must not interrupt the session, got status=%s", got.Status)
	}
}

func TestRunExitForceCommandWithRealRuntimePendingApprovalCompletes(t *testing.T) {
	app, rt, sid, logPath := newApprovalBlockedApp(t)
	defer func() {
		_, _ = rt.ForceExit(context.Background(), "cleanup")
		_ = os.Remove(logPath)
	}()
	screen := newInterruptScreen(32)
	oldFactory := newScreen
	newScreen = func() (tcell.Screen, error) { return screen, nil }
	defer func() { newScreen = oldFactory }()

	app.inputBuf.SetPlainText("/exit force")
	runDone := make(chan error, 1)
	go func() {
		runDone <- app.Run(context.Background(), logPath)
	}()

	waitForAppRunReady(t, app, rt, sid, screen, 2*time.Second)
	screen.EventQ() <- tcell.NewEventKey(tcell.KeyEnter, "", tcell.ModNone)

	select {
	case err := <-runDone:
		if err != nil {
			t.Fatalf("app.Run: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("app.Run did not exit after /exit force with pending approval")
	}

	lines, err := app.WaitForPendingExit()
	if err != nil {
		t.Fatalf("WaitForPendingExit: %v (lines=%v)", err, lines)
	}
	if len(lines) != 0 {
		t.Fatalf("unexpected exit blocker lines: %v", lines)
	}
	got, ok := rt.SessionByID(sid)
	if !ok {
		t.Fatalf("missing session %d", sid)
	}
	if got.Status != session.StatusAborted {
		t.Fatalf("expected forced exit to abort session, got status=%s", got.Status)
	}
}

func TestLogEntriesForSelection_DoesNotShowSyntheticStatusLine(t *testing.T) {
	graph := session.NewGraph()
	if err := graph.Add(&session.Session{ID: 6, Status: session.StatusRunning, Summary: "demo"}); err != nil {
		t.Fatalf("graph.Add: %v", err)
	}
	proj := NewProjection(32, 32)
	proj.SeedOverview(&session.Overview{
		Graph: graph,
		AgentStatuses: map[session.ID]llmreply.AgentStatus{
			6: {State: llmreply.StateIdle, Target: "Agent initialized and idle"},
		},
	})
	app := NewApp(nil, proj)
	app.selectedSession = 6

	entries := app.logEntriesForSelection()
	if len(entries) != 0 {
		t.Fatalf("expected no synthetic status log entries, got %#v", entries)
	}
}

func TestAppRebuildSessionRows_UsesSessionStatusWhenNotRunningEvenIfAgentStatusExists(t *testing.T) {
	graph := session.NewGraph()
	if err := graph.Add(&session.Session{ID: 7, Status: session.StatusInterrupting, Summary: "interrupting"}); err != nil {
		t.Fatalf("graph.Add 7: %v", err)
	}
	if err := graph.Add(&session.Session{ID: 8, Status: session.StatusAborted, Summary: "aborted"}); err != nil {
		t.Fatalf("graph.Add 8: %v", err)
	}

	proj := NewProjection(32, 32)
	proj.SeedOverview(&session.Overview{
		Graph: graph,
		AgentStatuses: map[session.ID]llmreply.AgentStatus{
			7: {State: llmreply.StateIdle, Target: "stale idle"},
			8: {State: llmreply.StateWorking, Target: "stale working"},
		},
		SessionOrder: []session.ID{8, 7},
	})

	app := NewApp(nil, proj)
	if len(app.sessionRows) < 3 {
		t.Fatalf("expected create row plus sessions, got %d rows", len(app.sessionRows))
	}
	if !strings.Contains(app.sessionRows[1].Text, "[aborted]") {
		t.Fatalf("row 1=%q want aborted status", app.sessionRows[1].Text)
	}
	if !strings.Contains(app.sessionRows[2].Text, "[interrupting]") {
		t.Fatalf("row 2=%q want interrupting status", app.sessionRows[2].Text)
	}
}

func TestProjectionEventToCmdLogEntries_ShowsDeliveredAndDiscardedUserSayEvents(t *testing.T) {
	proj := NewProjection(32, 32)
	deliveredPayload, err := json.Marshal(event.SayRequestedPayload{Parts: []content.Part{content.TextPart("123")}})
	if err != nil {
		t.Fatalf("Marshal delivered payload: %v", err)
	}
	discardedPayload, err := json.Marshal(event.SayDiscardedPayload{Parts: []content.Part{content.TextPart("123")}})
	if err != nil {
		t.Fatalf("Marshal discarded payload: %v", err)
	}

	delivered := proj.EventToCmdLogEntries(event.Event{Type: event.TypeSayDelivered, Payload: deliveredPayload})
	discarded := proj.EventToCmdLogEntries(event.Event{Type: event.TypeSayDiscarded, Payload: discardedPayload})
	if len(delivered) != 1 {
		t.Fatalf("expected delivered say logs, got %#v", delivered)
	}
	if delivered[0].Kind != CmdLogDelivered || delivered[0].Text != "User: 123" {
		t.Fatalf("unexpected delivered entry: %#v", delivered[0])
	}
	if len(discarded) != 1 {
		t.Fatalf("expected discarded say logs, got %#v", discarded)
	}
	if discarded[0].Kind != CmdLogDiscarded || discarded[0].Text != "User: 123" || !discarded[0].Discarded {
		t.Fatalf("unexpected discarded entry: %#v", discarded[0])
	}
}

func TestStyleForCmdLogEntry_DiscardedUsesGrayStrikeThrough(t *testing.T) {
	style := styleForCmdLogEntry(CmdLogEntry{Kind: CmdLogDiscarded})
	if !style.HasStrikeThrough() {
		t.Fatal("expected discarded log style to use strike-through")
	}
	if got := style.GetForeground(); got != tcell.ColorGray {
		t.Fatalf("foreground=%v want %v", got, tcell.ColorGray)
	}
}
