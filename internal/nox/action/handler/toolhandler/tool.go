package toolhandler

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/action/protocol"
	"github.com/nox/internal/nox/action/tool"
	noxconfig "github.com/nox/internal/nox/config"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/pathutil"
	"github.com/nox/internal/nox/runtime"
	"github.com/nox/internal/nox/session"
)

type actionHandler struct {
	rt              *runtime.Runtime
	requiresNetwork func(string) bool
}

type Bundle struct {
	Registry *tool.Registry
	Cleanup  func()
}

type applyPatchActionHandler struct {
	rt *runtime.Runtime
}

type codeWriteActionHandler struct {
	rt *runtime.Runtime
}

type detachedStartRequest struct {
	ActionID  uint64
	Name      string
	Input     map[string]any
	TimeoutMS int64
}

func NewDefaultToolBundle(global noxconfig.Global) Bundle {
	reg := tool.NewRegistry()
	terminalManager := tool.NewTerminalManagerForRuntime()
	_ = reg.Register(tool.Filesystem{})
	_ = reg.Register(tool.NewCodeMoveForRuntime())
	_ = reg.Register(tool.NewWebForRuntime())
	_ = reg.Register(tool.NewTerminalForRuntimeWithSafeExecPrefixes(terminalManager, global.Terminal.CommandWhitelist))
	return Bundle{
		Registry: reg,
		Cleanup: func() {
			tool.CloseAllTerminalsForRuntime(terminalManager)
		},
	}
}

func NewDefaultDetachedHandlers(rt *runtime.Runtime, requiresNetwork func(string) bool) map[action.ActionKind]protocol.DetachedHandler {
	h := actionHandler{rt: rt, requiresNetwork: requiresNetwork}
	return map[action.ActionKind]protocol.DetachedHandler{
		action.KindFilesystem: h,
		action.KindWeb:        h,
		action.KindTerminal:   h,
	}
}

func NewDefaultInstantHandlers(rt *runtime.Runtime) map[action.ActionKind]protocol.InstantHandler {
	return map[action.ActionKind]protocol.InstantHandler{
		action.KindApplyPatch: applyPatchActionHandler{rt: rt},
		action.KindCodeWrite:  codeWriteActionHandler{rt: rt},
		action.KindCodeMove:   codeMoveActionHandler{rt: rt},
	}
}

type codeMoveActionHandler struct {
	rt *runtime.Runtime
}

func (h applyPatchActionHandler) Handle(ctx context.Context, inv protocol.Invocation) error {
	inv.EmitRequested(ctx, inv.ActionID, "")
	if inv.Action.ApplyPatch == nil || strings.TrimSpace(inv.Action.ApplyPatch.Content) == "" {
		err := fmt.Errorf("apply_patch: content is required")
		inv.EmitFailedWithOutput(ctx, inv.ActionID, "apply_patch", tool.ExplainApplyPatchFailure(err), tool.ApplyPatchFailureOutput(err))
		return nil
	}
	doc, err := tool.ParseApplyPatchDocument(inv.Action.ApplyPatch.Content)
	if err != nil {
		inv.EmitFailedWithOutput(ctx, inv.ActionID, "apply_patch", tool.ExplainApplyPatchFailure(err), tool.ApplyPatchFailureOutput(err))
		return nil
	}
	sessionState, ok := h.rt.SessionByID(inv.SessionID)
	if !ok {
		err := fmt.Errorf("apply_patch: unknown session %d", inv.SessionID)
		inv.EmitFailedWithOutput(ctx, inv.ActionID, "apply_patch", tool.ExplainApplyPatchFailure(err), tool.ApplyPatchFailureOutput(err))
		return nil
	}
	if !inv.SkipPermissionCheck() {
		if requestedScope, reason, needs := patchPermissionRequest(h.rt.WorkspaceRoot(), sessionState.Scope, doc.TargetPaths()); needs {
			input := map[string]any{
				"targets": doc.TargetPaths(),
				"cwd":     h.rt.WorkspaceRoot(),
			}
			requestPayload := event.PermissionRequestedPayload{
				Reason:         reason,
				RequestedScope: requestedScope,
				Target:         string(protocol.PermissionTargetSupervisor),
				ActionID:       inv.ActionID,
				Tool:           "apply_patch",
				Input:          input,
			}
			inv.Events.DeliverAgent(inv.AgentID, event.Event{Type: event.TypePermissionRequested, Payload: event.MustMarshalPayload(requestPayload)})
			_, _ = h.rt.EmitEvent(ctx, event.TypeSessionApprovalBlocked, "runtime", &inv.SessionID, &inv.AgentID, event.SessionApprovalBlockedPayload{Reason: "waiting for supervisor permission", SourceSessionID: uint64(inv.SessionID)})
			h.rt.EnqueuePermissionRequest(protocol.PermissionRequest{
				SessionID: inv.SessionID,
				AgentID:   inv.AgentID,
				Reason:    reason,
				Scope:     requestedScope,
				Input:     input,
				Target:    protocol.PermissionTargetSupervisor,
				ActionRequest: &action.ActionRequest{
					Kind:                action.KindApplyPatch,
					ActionID:            inv.ActionID,
					Action:              inv.Action,
					SkipPermissionCheck: true,
				},
			})
			return nil
		}
	}
	report, err := tool.ApplyPatch(h.rt.WorkspaceRoot(), doc)
	if err != nil {
		output := map[string]any{}
		if len(report.Files) > 0 {
			output["files"] = append([]string(nil), report.Files...)
		}
		if len(report.Pins) > 0 {
			pins := make([]map[string]any, 0, len(report.Pins))
			for _, pin := range report.Pins {
				pins = append(pins, map[string]any{
					"path":       pin.Path,
					"start_line": pin.StartLine,
					"line_count": pin.LineCount,
				})
			}
			output["pins"] = pins
		}
		if results := tool.ApplyPatchResultsOutput(report.Results); len(results) > 0 {
			output["results"] = results
		}
		if failureOutput := tool.ApplyPatchFailureOutput(err); len(failureOutput) > 0 {
			for k, v := range failureOutput {
				output[k] = v
			}
		}
		if diff := strings.TrimSpace(inv.Action.ApplyPatch.Content); diff != "" {
			output["diff"] = diff
		}
		if len(output) == 0 {
			output = nil
		}
		inv.EmitFailedWithOutput(ctx, inv.ActionID, "apply_patch", tool.ExplainApplyPatchFailure(err), output)
		return nil
	}
	summary := tool.SummarizeApplyPatch(report)
	output := map[string]any{}
	if len(report.Files) > 0 {
		output["files"] = append([]string(nil), report.Files...)
	}
	if len(report.Pins) > 0 {
		pins := make([]map[string]any, 0, len(report.Pins))
		for _, pin := range report.Pins {
			pins = append(pins, map[string]any{
				"path":       pin.Path,
				"start_line": pin.StartLine,
				"line_count": pin.LineCount,
			})
		}
		output["pins"] = pins
	}
	if results := tool.ApplyPatchResultsOutput(report.Results); len(results) > 0 {
		output["results"] = results
	}
	if diff := strings.TrimSpace(inv.Action.ApplyPatch.Content); diff != "" {
		output["diff"] = diff
	}
	inv.FinishResultWithOutput(ctx, summary, output)
	return nil
}

func (h codeWriteActionHandler) Handle(ctx context.Context, inv protocol.Invocation) error {
	inv.EmitRequested(ctx, inv.ActionID, "")
	if inv.Action.CodeWrite == nil || strings.TrimSpace(inv.Action.CodeWrite.Path) == "" {
		inv.EmitFailed(ctx, inv.ActionID, "code_write", "code_write.path is required")
		return nil
	}
	target, displayPath, mode, currentEncoding, err := resolveCodeWriteTarget(h.rt, inv.SessionID, inv.Action.CodeWrite.Path)
	if err != nil {
		inv.EmitFailed(ctx, inv.ActionID, "code_write", err.Error())
		return nil
	}
	nextText, targetEncoding, err := applyCodeWritePayload(*inv.Action.CodeWrite, target, displayPath, currentEncoding)
	if err != nil {
		inv.EmitFailed(ctx, inv.ActionID, "code_write", err.Error())
		return nil
	}
	encoded, err := tool.EncodeTextBytes(nextText, targetEncoding)
	if err != nil {
		inv.EmitFailed(ctx, inv.ActionID, "code_write", err.Error())
		return nil
	}
	if err := os.WriteFile(target, encoded, mode); err != nil {
		inv.EmitFailed(ctx, inv.ActionID, "code_write", err.Error())
		return nil
	}
	summary := "code_write " + displayPath
	if method := strings.TrimSpace(inv.Action.CodeWrite.Method); method != "" {
		summary = "code." + method + " " + displayPath
	}
	inv.FinishResult(ctx, summary)
	return nil
}

func (h codeMoveActionHandler) Handle(ctx context.Context, inv protocol.Invocation) error {
	inv.EmitRequested(ctx, inv.ActionID, "")
	if inv.Action.CodeMove == nil {
		inv.EmitFailed(ctx, inv.ActionID, "code_move", "code_move payload is required")
		return nil
	}
	input := map[string]any{
		"from_path": inv.Action.CodeMove.FromPath,
		"to_path":   inv.Action.CodeMove.ToPath,
		"cwd":       h.rt.WorkspaceRoot(),
	}
	input["__workspace_root"] = h.rt.WorkspaceRoot()
	sessionState, ok := h.rt.SessionByID(inv.SessionID)
	if !ok {
		inv.EmitFailed(ctx, inv.ActionID, "code_move", fmt.Sprintf("unknown session %d", inv.SessionID))
		return nil
	}
	if !inv.SkipPermissionCheck() {
		targets := []string{inv.Action.CodeMove.FromPath, inv.Action.CodeMove.ToPath}
		if requestedScope, reason, needs := patchPermissionRequest(h.rt.WorkspaceRoot(), sessionState.Scope, targets); needs {
			requestPayload := event.PermissionRequestedPayload{
				Reason:         reason,
				RequestedScope: requestedScope,
				Target:         string(protocol.PermissionTargetSupervisor),
				ActionID:       inv.ActionID,
				Tool:           "code_move",
				Input:          input,
			}
			inv.Events.DeliverAgent(inv.AgentID, event.Event{Type: event.TypePermissionRequested, Payload: event.MustMarshalPayload(requestPayload)})
			_, _ = h.rt.EmitEvent(ctx, event.TypeSessionApprovalBlocked, "runtime", &inv.SessionID, &inv.AgentID, event.SessionApprovalBlockedPayload{Reason: "waiting for supervisor permission", SourceSessionID: uint64(inv.SessionID)})
			h.rt.EnqueuePermissionRequest(protocol.PermissionRequest{
				SessionID: inv.SessionID,
				AgentID:   inv.AgentID,
				Reason:    reason,
				Scope:     requestedScope,
				Input:     input,
				Target:    protocol.PermissionTargetSupervisor,
				ActionRequest: &action.ActionRequest{
					Kind:                action.KindCodeMove,
					ActionID:            inv.ActionID,
					Action:              inv.Action,
					SkipPermissionCheck: true,
				},
			})
			return nil
		}
	}
	entry, ok := h.rt.LookupTool("code_move")
	if !ok {
		inv.EmitFailed(ctx, inv.ActionID, "code_move", "tool code_move is not registered")
		return nil
	}
	if !inv.SkipUserApproval() {
		if approvalTool, ok := entry.(tool.ApprovalAware); ok {
			approval := approvalTool.ApprovalFor("move", input, nil)
			if approval.Required {
				requestPayload := event.UserApprovalRequestedPayload{
					ActionID: inv.ActionID,
					Tool:     "code_move",
					Reason:   approval.Reason,
				}
				inv.Events.DeliverAgent(inv.AgentID, event.Event{Type: event.TypeUserApprovalRequested, Payload: event.MustMarshalPayload(requestPayload)})
				_, _ = h.rt.EmitEvent(ctx, event.TypeSessionApprovalBlocked, "runtime", &inv.SessionID, &inv.AgentID, event.SessionApprovalBlockedPayload{Reason: "waiting for user approval", SourceSessionID: uint64(inv.SessionID)})
				h.rt.EnqueuePermissionRequest(protocol.PermissionRequest{
					SessionID: inv.SessionID,
					AgentID:   inv.AgentID,
					Target:    protocol.PermissionTargetUser,
					Reason:    approval.Reason,
					Input:     input,
					ActionRequest: &action.ActionRequest{
						Kind:             action.KindCodeMove,
						ActionID:         inv.ActionID,
						Action:           inv.Action,
						SkipUserApproval: true,
					},
				})
				return nil
			}
		}
	}
	result, err := tool.RunDetachedWithAvailability(h.rt.ToolRegistry(), entry, ctx, tool.Request{
		ID:    protocol.FormatActionIDKey(inv.ActionID),
		Name:  "code_move",
		Input: input,
	})
	if err != nil {
		inv.EmitFailed(ctx, inv.ActionID, "code_move", err.Error())
		return nil
	}
	if !result.OK {
		inv.EmitFailedWithOutput(ctx, inv.ActionID, "code_move", result.Error, result.Output)
		return nil
	}
	inv.FinishResultWithOutput(ctx, result.Summary, result.Output)
	return nil
}

func applyCodeWritePayload(payload action.CodeWritePayload, target, displayPath string, currentEncoding tool.TextEncoding) (string, tool.TextEncoding, error) {
	method := strings.TrimSpace(payload.Method)
	if method == "" {
		method = "write"
	}
	switch method {
	case "write":
		encoding := currentEncoding
		if requested := strings.TrimSpace(payload.Encoding); requested != "" {
			parsed, err := tool.ParseTextEncoding(requested)
			if err != nil {
				return "", "", fmt.Errorf("code_write: invalid encoding %q", requested)
			}
			encoding = parsed
		}
		return payload.Content, encoding, nil
	case "transcode":
		currentText, err := readDecodedCodeText(target)
		if err != nil {
			return "", "", err
		}
		switch method {
		case "transcode":
			parsed, err := tool.ParseTextEncoding(strings.TrimSpace(payload.Encoding))
			if err != nil {
				return "", "", fmt.Errorf("code.transcode: invalid encoding %q", payload.Encoding)
			}
			return currentText, parsed, nil
		}
	default:
		return "", "", fmt.Errorf("code_write: unsupported method %q", method)
	}
	return "", "", fmt.Errorf("code_write: unsupported method %q", method)
}

func readDecodedCodeText(target string) (string, error) {
	data, err := os.ReadFile(target)
	if err != nil {
		return "", err
	}
	decoded, err := tool.DecodeTextBytes(data)
	if err != nil {
		return "", err
	}
	return decoded.Text, nil
}

type codePayloadMatcher struct {
	kind  string
	value string
	regex *regexp.Regexp
}

func newCodePayloadMatcher(kind, value string) (*codePayloadMatcher, error) {
	kind = strings.TrimSpace(kind)
	value = strings.TrimSpace(value)
	if kind == "" {
		kind = "contains"
	}
	if value == "" {
		return nil, fmt.Errorf("value is required")
	}
	matcher := &codePayloadMatcher{kind: kind, value: value}
	switch kind {
	case "exact", "begin_with", "end_with", "contains":
		return matcher, nil
	case "regex":
		re, err := regexp.Compile(value)
		if err != nil {
			return nil, err
		}
		matcher.regex = re
		return matcher, nil
	default:
		return nil, fmt.Errorf("unknown matcher kind %q", kind)
	}
}

func (m *codePayloadMatcher) FindSpan(text string) (start int, end int, ok bool) {
	switch m.kind {
	case "exact", "contains":
		start = strings.Index(text, m.value)
		if start < 0 {
			return 0, 0, false
		}
		return start, start + len(m.value), true
	case "begin_with":
		if !strings.HasPrefix(text, m.value) {
			return 0, 0, false
		}
		return 0, len(m.value), true
	case "end_with":
		if !strings.HasSuffix(text, m.value) {
			return 0, 0, false
		}
		return len(text) - len(m.value), len(text), true
	case "regex":
		if m.regex == nil {
			return 0, 0, false
		}
		loc := m.regex.FindStringIndex(text)
		if len(loc) != 2 {
			return 0, 0, false
		}
		return loc[0], loc[1], true
	default:
		return 0, 0, false
	}
}

func (m *codePayloadMatcher) Replace(text, repl string, count int) string {
	switch m.kind {
	case "regex":
		if count == 0 || m.regex == nil {
			return text
		}
		if count < 0 {
			return m.regex.ReplaceAllString(text, repl)
		}
		locs := m.regex.FindAllStringSubmatchIndex(text, count)
		if len(locs) == 0 {
			return text
		}
		var b strings.Builder
		last := 0
		for _, loc := range locs {
			if len(loc) < 2 {
				continue
			}
			b.WriteString(text[last:loc[0]])
			b.Write(m.regex.ExpandString(nil, repl, text, loc))
			last = loc[1]
		}
		b.WriteString(text[last:])
		return b.String()
	case "exact", "contains":
		if count == 0 || m.value == "" {
			return text
		}
		if count < 0 {
			return strings.ReplaceAll(text, m.value, repl)
		}
		return strings.Replace(text, m.value, repl, count)
	case "begin_with":
		if !strings.HasPrefix(text, m.value) || count == 0 {
			return text
		}
		return repl + text[len(m.value):]
	case "end_with":
		if !strings.HasSuffix(text, m.value) || count == 0 {
			return text
		}
		return text[:len(text)-len(m.value)] + repl
	default:
		return text
	}
}

func resolveCodeWriteTarget(rt *runtime.Runtime, sid session.ID, rawPath string) (string, string, os.FileMode, tool.TextEncoding, error) {
	if rt == nil {
		return "", "", 0, "", fmt.Errorf("runtime is not configured")
	}
	workspaceRoot := strings.TrimSpace(rt.WorkspaceRoot())
	if workspaceRoot == "" {
		return "", "", 0, "", fmt.Errorf("workspace root is not configured")
	}
	target := rawPath
	if !filepath.IsAbs(target) {
		target = filepath.Join(workspaceRoot, filepath.FromSlash(rawPath))
	}
	abs, err := filepath.Abs(target)
	if err != nil {
		return "", "", 0, "", err
	}
	rel, err := filepath.Rel(workspaceRoot, abs)
	if err != nil {
		return "", "", 0, "", err
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", "", 0, "", fmt.Errorf("path escapes workspace root: %s", rawPath)
	}
	sessionState, ok := rt.SessionByID(sid)
	if !ok {
		return "", "", 0, "", fmt.Errorf("unknown session %d", sid)
	}
	displayPath := filepath.ToSlash(filepath.Clean(rel))
	if sessionState.Scope.Perms != session.ScopeRW {
		return "", "", 0, "", fmt.Errorf("write access denied by scope: %s", displayPath)
	}
	if blockedRoot, blocked := pathutil.BlockedVCSRoot(abs, workspaceRoot); blocked && !pathutil.ScopeExplicitlyAllowsVCS(abs, workspaceRoot, sessionState.Scope.Paths) {
		return "", "", 0, "", fmt.Errorf("write access denied by scope: %s is under VCS directory %s", displayPath, blockedRoot)
	}
	if !pathutil.PathWithinScope(abs, workspaceRoot, sessionState.Scope.Paths) {
		return "", "", 0, "", fmt.Errorf("target path outside current scope: %s", displayPath)
	}
	mode := os.FileMode(0o644)
	encoding := tool.TextEncoding("utf-8")
	if info, statErr := os.Stat(abs); statErr == nil {
		mode = info.Mode().Perm()
		if data, readErr := os.ReadFile(abs); readErr == nil {
			if decoded, decodeErr := tool.DecodeTextBytes(data); decodeErr == nil {
				encoding = decoded.Encoding
			}
		}
	}
	return abs, displayPath, mode, encoding, nil
}

func (h actionHandler) Start(ctx context.Context, inv protocol.Invocation) error {
	req, err := startRequestFromAction(h.rt, inv)
	if err != nil {
		inv.EmitFailed(ctx, inv.ActionID, "", err.Error())
		return nil
	}
	if req.Name == "" {
		inv.EmitFailed(ctx, req.ActionID, "", "missing tool name")
		return nil
	}
	if req.Input == nil {
		req.Input = map[string]any{}
	}
	if req.Name == "filesystem" && h.rt.WorkspaceRoot() != "" {
		req.Input["__workspace_root"] = h.rt.WorkspaceRoot()
		if renderKey, err := tool.FilesystemRenderKeyForInput(h.rt.WorkspaceRoot(), req.Input); err == nil {
			if existing, ok := inv.DetachedActions.GetRendered(renderKey); ok && len(existing.Output) > 0 {
				req.Input["__seed_render_output"] = tool.CloneMap(existing.Output)
			}
		}
	}
	reqID := inv.ActionID
	req.ActionID = reqID
	timeout := 5 * time.Second
	if req.TimeoutMS > 0 {
		timeout = time.Duration(req.TimeoutMS) * time.Millisecond
	}
	exec, ok := h.rt.LookupTool(req.Name)
	if !ok {
		inv.EmitFailed(ctx, reqID, req.Name, "unknown tool")
		return nil
	}
	emitTerminalCommandPreview(ctx, inv, req)
	resume := action.ActionRequest{
		Kind:     inv.Action.Kind,
		ActionID: reqID,
		Timeout:  timeout,
		Action:   inv.Action,
	}
	if approval := approvalForToolAction(exec, req.Name, req.Input, nil); !inv.SkipUserApproval() && approval.Required && strings.EqualFold(approval.Target, "user") {
		reason := strings.TrimSpace(approval.Reason)
		if reason == "" {
			reason = "dangerous tool requires direct user approval"
		}
		requestPayload := event.UserApprovalRequestedPayload{
			ActionID: reqID,
			Tool:     req.Name,
			Reason:   reason,
			Input:    req.Input,
		}
		inv.Events.DeliverAgent(inv.AgentID, event.Event{Type: event.TypeUserApprovalRequested, Payload: event.MustMarshalPayload(requestPayload)})
		_, _ = h.rt.EmitEvent(ctx, event.TypeSessionApprovalBlocked, "runtime", &inv.SessionID, &inv.AgentID, event.SessionApprovalBlockedPayload{Reason: "waiting for direct user approval", SourceSessionID: uint64(inv.SessionID)})
		resume.SkipUserApproval = true
		h.rt.EnqueuePermissionRequest(protocol.PermissionRequest{
			SessionID:     inv.SessionID,
			AgentID:       inv.AgentID,
			Reason:        reason,
			Input:         req.Input,
			Target:        protocol.PermissionTargetUser,
			ActionRequest: &resume,
		})
		return nil
	}
	if t, ok := h.rt.SessionByID(inv.SessionID); ok {
		if !inv.SkipPermissionCheck() && toolRequiresNetworkExec(exec, req.Name, req.Input, h.requiresNetwork) && t.Scope.Network == session.NetworkDeny {
			reason := networkPermissionReason(req.Name, req.Input)
			requested := session.Scope{Paths: t.Scope.Paths, Perms: t.Scope.Perms, Network: session.NetworkAllow}
			requestPayload := event.PermissionRequestedPayload{
				Reason:         reason,
				RequestedScope: requested,
				Target:         string(protocol.PermissionTargetSupervisor),
				ActionID:       reqID,
				Tool:           req.Name,
				Input:          req.Input,
			}
			inv.Events.DeliverAgent(inv.AgentID, event.Event{Type: event.TypePermissionRequested, Payload: event.MustMarshalPayload(requestPayload)})
			_, _ = h.rt.EmitEvent(ctx, event.TypeSessionApprovalBlocked, "runtime", &inv.SessionID, &inv.AgentID, event.SessionApprovalBlockedPayload{Reason: "waiting for supervisor permission", SourceSessionID: uint64(inv.SessionID)})
			resume.SkipPermissionCheck = true
			h.rt.EnqueuePermissionRequest(protocol.PermissionRequest{
				SessionID:     inv.SessionID,
				AgentID:       inv.AgentID,
				Reason:        reason,
				Input:         req.Input,
				Scope:         requested,
				Target:        protocol.PermissionTargetSupervisor,
				ActionRequest: &resume,
			})
			return nil
		}
	}

	now := time.Now()
	record := protocol.DetachedActionRecord{
		ActionID:  reqID,
		Kind:      inv.Action.Kind,
		Spec:      inv.Spec,
		SessionID: inv.SessionID,
		AgentID:   inv.AgentID,
		Name:      req.Name,
		Tool:      exec,
		StartedAt: now,
		UpdatedAt: now,
		Timeout:   timeout,
		State: tool.State{
			ActionID: reqID,
			Name:     req.Name,
			Status:   tool.StatusRunning,
			Summary:  "starting " + req.Name,
			Snapshot: map[string]any{"input": tool.CloneMap(req.Input)},
		},
	}
	inv.DetachedActions.Store(record)
	inv.EmitRequested(ctx, reqID, req.Name)

	go runDetachedToolStart(protocol.Invocation{
		Events:          inv.Events,
		DetachedActions: inv.DetachedActions,
		AgentID:         inv.AgentID,
		SessionID:       inv.SessionID,
		ActionID:        inv.ActionID,
		Action:          inv.Action,
		Spec:            inv.Spec,
		Resume:          inv.Resume,
	}, h.rt.ToolRegistry(), exec, req, timeout)
	return nil
}

func networkPermissionReason(toolName string, input map[string]any) string {
	toolName = strings.TrimSpace(strings.ToLower(toolName))
	if rawURL := strings.TrimSpace(stringValue(input, "url")); rawURL != "" {
		if toolName != "" {
			return fmt.Sprintf("network denied by scope for %s url %s", toolName, rawURL)
		}
		return "network denied by scope for url " + rawURL
	}
	if query := strings.TrimSpace(stringValue(input, "query")); query != "" {
		if toolName != "" {
			return fmt.Sprintf("network denied by scope for %s query %q", toolName, query)
		}
		return fmt.Sprintf("network denied by scope for query %q", query)
	}
	if toolName != "" {
		return "network denied by scope for " + toolName
	}
	return "network denied by scope"
}

func stringValue(input map[string]any, key string) string {
	if len(input) == 0 {
		return ""
	}
	value, _ := input[key].(string)
	return value
}

func runDetachedToolStart(inv protocol.Invocation, registry *tool.Registry, exec tool.Detached, req detachedStartRequest, timeout time.Duration) {
	ctx := context.Background()
	ctxTool, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	state, err := startDetachedTool(ctxTool, exec, req, timeout)
	applyDetachedToolStartOutcome(ctx, inv, registry, exec, req, state, err, 0)
}

func startDetachedTool(ctx context.Context, exec tool.Detached, req detachedStartRequest, timeout time.Duration) (tool.State, error) {
	return exec.Start(ctx, tool.StartRequest{
		ActionID:  req.ActionID,
		Name:      req.Name,
		Input:     tool.CloneMap(req.Input),
		TimeoutMS: int64(timeout / time.Millisecond),
	})
}

func applyDetachedToolStartOutcome(ctx context.Context, inv protocol.Invocation, registry *tool.Registry, exec tool.Detached, req detachedStartRequest, state tool.State, err error, remainingGrace time.Duration) {
	if err != nil {
		status := tool.StatusErrored
		if protocol.ErrorsIsDeadlineExceeded(err) {
			status = tool.StatusTimedOut
			inv.EmitTimeout(ctx, req.ActionID, req.Name, err.Error())
		}
		inv.DetachedActions.Update(req.ActionID, func(rec *protocol.DetachedActionRecord) {
			rec.State.Status = status
			rec.State.Error = err.Error()
			rec.State.Summary = err.Error()
			rec.UpdatedAt = time.Now()
		})
		inv.EmitProgress(ctx, req.ActionID, req.Name, tool.State{
			ActionID:  req.ActionID,
			Name:      req.Name,
			RenderKey: protocol.FormatActionIDKey(req.ActionID),
			Status:    status,
			Summary:   err.Error(),
			Error:     err.Error(),
		}, action.Rendered{ActionID: req.ActionID, RenderKey: protocol.FormatActionIDKey(req.ActionID), Summary: err.Error()})
		inv.EmitEnd(ctx, req.ActionID, req.Name, "error", true)
		inv.DetachedActions.MarkEnded(req.ActionID)
		reportToolAvailabilityOutcome(registry, req, tool.State{Status: status})
		return
	}
	inv.DetachedActions.Update(req.ActionID, func(rec *protocol.DetachedActionRecord) {
		rec.State = protocol.CloneToolState(state)
		rec.UpdatedAt = time.Now()
	})
	if state.Status == tool.StatusRunning && remainingGrace > 0 {
		state = waitDetachedToolGrace(ctx, inv, exec, req, state, remainingGrace)
	}
	if state.Status == tool.StatusRunning {
		_ = emitDetachedToolSnapshot(ctx, inv, req)
		return
	}
	emitDetachedToolState(ctx, inv, registry, req, state)
}

func waitDetachedToolGrace(ctx context.Context, inv protocol.Invocation, exec tool.Detached, req detachedStartRequest, state tool.State, grace time.Duration) tool.State {
	deadline := time.Now().Add(grace)
	current := protocol.CloneToolState(state)
	for {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return current
		}
		sleep := remaining
		if sleep > 100*time.Millisecond {
			sleep = 100 * time.Millisecond
		}
		timer := time.NewTimer(sleep)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return current
		}
		next, err := exec.Status(ctx, protocol.CloneToolState(current), tool.ControlRequest{ActionID: req.ActionID, Input: tool.CloneMap(req.Input)})
		if err != nil {
			current.Status = tool.StatusErrored
			current.Error = err.Error()
			current.Summary = err.Error()
			inv.DetachedActions.Update(req.ActionID, func(rec *protocol.DetachedActionRecord) {
				rec.State = protocol.CloneToolState(current)
				rec.UpdatedAt = time.Now()
			})
			return current
		}
		current = protocol.CloneToolState(next)
		inv.DetachedActions.Update(req.ActionID, func(rec *protocol.DetachedActionRecord) {
			rec.State = protocol.CloneToolState(current)
			rec.UpdatedAt = time.Now()
		})
		if current.Status != tool.StatusRunning {
			return current
		}
	}
}

func emitDetachedToolSnapshot(ctx context.Context, inv protocol.Invocation, req detachedStartRequest) bool {
	rec, ok := inv.DetachedActions.Get(req.ActionID)
	if !ok {
		return false
	}
	rendered, err := rec.Tool.Render(protocol.CloneToolState(rec.State))
	if err != nil {
		emitDetachedToolState(ctx, inv, nil, req, tool.State{
			ActionID:  req.ActionID,
			Name:      req.Name,
			RenderKey: protocol.FormatActionIDKey(req.ActionID),
			Status:    tool.StatusErrored,
			Summary:   err.Error(),
			Error:     err.Error(),
		})
		return true
	}
	if rec.State.Status == tool.StatusRunning && strings.TrimSpace(rendered.Display) == "" && !strings.EqualFold(req.Name, "terminal") {
		return false
	}
	inv.EmitProgress(ctx, req.ActionID, req.Name, rec.State, rendered)
	return true
}

func emitDetachedToolState(ctx context.Context, inv protocol.Invocation, registry *tool.Registry, req detachedStartRequest, state tool.State) {
	_, rendered, renderErr := inv.DetachedActions.RenderAction(ctx, req.ActionID)
	if renderErr != nil {
		inv.DetachedActions.Update(req.ActionID, func(rec *protocol.DetachedActionRecord) {
			rec.State.Status = tool.StatusErrored
			rec.State.Error = renderErr.Error()
			rec.State.Summary = renderErr.Error()
			rec.UpdatedAt = time.Now()
		})
		inv.EmitProgress(ctx, req.ActionID, req.Name, tool.State{
			ActionID:  req.ActionID,
			Name:      req.Name,
			RenderKey: protocol.FormatActionIDKey(req.ActionID),
			Status:    tool.StatusErrored,
			Summary:   renderErr.Error(),
			Error:     renderErr.Error(),
		}, action.Rendered{ActionID: req.ActionID, RenderKey: protocol.FormatActionIDKey(req.ActionID), Summary: renderErr.Error()})
		inv.EmitEnd(ctx, req.ActionID, req.Name, "error", true)
		inv.DetachedActions.MarkEnded(req.ActionID)
		return
	}
	inv.EmitProgress(ctx, req.ActionID, req.Name, state, rendered)
	if state.Status == tool.StatusRunning {
		return
	}
	status := "ok"
	if state.Status == tool.StatusCancelled {
		status = "cancelled"
	}
	if state.Status == tool.StatusErrored || state.Status == tool.StatusTimedOut {
		status = "error"
	}
	inv.EmitEnd(ctx, req.ActionID, req.Name, status, true)
	inv.DetachedActions.MarkEnded(req.ActionID)
	reportToolAvailabilityOutcome(registry, req, state)
}

func reportToolAvailabilityOutcome(registry *tool.Registry, req detachedStartRequest, state tool.State) {
	if registry == nil {
		return
	}
	hint := tool.AvailabilityHintFromRequest(tool.Request{Name: req.Name, Input: tool.CloneMap(req.Input)})
	switch state.Status {
	case tool.StatusCompleted:
		registry.MarkToolCallResult(hint, true)
	case tool.StatusErrored, tool.StatusTimedOut:
		registry.MarkToolCallResult(hint, false)
	}
}

func startRequestFromAction(rt *runtime.Runtime, inv protocol.Invocation) (detachedStartRequest, error) {
	switch inv.Action.Kind {
	case action.KindFilesystem:
		if inv.Action.Filesystem == nil {
			return detachedStartRequest{}, fmt.Errorf("filesystem action is missing payload")
		}
		p := inv.Action.Filesystem
		input := map[string]any{
			"method": p.Method,
		}
		if len(p.Paths) > 1 {
			input["path"] = append([]string(nil), p.Paths...)
		} else {
			input["path"] = p.Path
		}
		if strings.EqualFold(strings.TrimSpace(p.Method), "pin") || p.StartLine != 0 {
			input["start_line"] = p.StartLine
		}
		if strings.EqualFold(strings.TrimSpace(p.Method), "pin") || p.LineCount != 0 {
			input["line_count"] = p.LineCount
		}
		if strings.TrimSpace(p.FilenameRegex) != "" {
			input["filename_regex"] = p.FilenameRegex
		}
		if len(p.Contents) > 0 {
			input["content"] = append([]string(nil), p.Contents...)
		}
		if len(p.ContentRegexes) > 0 {
			input["content_regex"] = append([]string(nil), p.ContentRegexes...)
		}
		if len(p.Excludes) > 0 {
			input["exclude"] = append([]string(nil), p.Excludes...)
		}
		if p.Recurse != nil {
			input["recurse"] = *p.Recurse
		}
		return detachedStartRequest{Name: "filesystem", Input: input}, nil
	case action.KindWeb:
		if inv.Action.Web == nil {
			return detachedStartRequest{}, fmt.Errorf("web action is missing payload")
		}
		p := inv.Action.Web
		input := map[string]any{
			"operation": strings.TrimSpace(p.Method),
		}
		if query := strings.TrimSpace(p.Query); query != "" {
			input["query"] = query
		}
		if rawURL := strings.TrimSpace(p.URL); rawURL != "" {
			input["url"] = rawURL
		}
		if p.Limit > 0 {
			input["limit"] = p.Limit
		}
		if p.MaxChars > 0 {
			input["max_chars"] = p.MaxChars
		}
		return detachedStartRequest{Name: "web", Input: input, TimeoutMS: p.TimeoutMS}, nil
	case action.KindTerminal:
		if inv.Action.Terminal == nil {
			return detachedStartRequest{}, fmt.Errorf("terminal action is missing payload")
		}
		p := inv.Action.Terminal
		if strings.EqualFold(strings.TrimSpace(p.Method), "exec") {
			if strings.TrimSpace(p.Cmd) == "" {
				return detachedStartRequest{}, fmt.Errorf("terminal cmd is required")
			}
			if strings.TrimSpace(p.TerminalType) == "" {
				return detachedStartRequest{}, fmt.Errorf("terminal terminal_type is required")
			}
			if strings.TrimSpace(p.CWD) == "" {
				return detachedStartRequest{}, fmt.Errorf("terminal cwd is required")
			}
			if p.TimeoutMS <= 0 {
				return detachedStartRequest{}, fmt.Errorf("terminal timeout_ms must be > 0")
			}
			cwd, err := resolveTerminalExecCWD(rt, inv.SessionID, p.CWD)
			if err != nil {
				return detachedStartRequest{}, err
			}
			input := map[string]any{
				"terminal_type": strings.TrimSpace(p.TerminalType),
				"operation":     "exec",
				"cmd":           strings.TrimSpace(p.Cmd),
				"args":          append([]string{}, p.Args...),
				"cwd":           cwd,
				"env_allowlist": append([]string{}, p.EnvAllowlist...),
			}
			return detachedStartRequest{Name: "terminal", Input: input, TimeoutMS: p.TimeoutMS}, nil
		}
		if strings.TrimSpace(p.Content) == "" {
			return detachedStartRequest{}, fmt.Errorf("terminal content is required")
		}
		hasPID := p.PID > 0
		hasType := strings.TrimSpace(p.TerminalType) != ""
		if hasPID && hasType {
			return detachedStartRequest{}, fmt.Errorf("terminal action must specify exactly one of pid or terminal_type")
		}
		if !hasPID && !hasType {
			return detachedStartRequest{}, fmt.Errorf("terminal_type is required for a new terminal session")
		}
		input := map[string]any{"content": p.Content}
		if hasPID {
			input["pid"] = p.PID
		}
		if hasType {
			input["terminal_type"] = p.TerminalType
		}
		return detachedStartRequest{Name: "terminal", Input: input}, nil
	default:
		return detachedStartRequest{}, fmt.Errorf("missing start payload")
	}
}

func emitTerminalCommandPreview(ctx context.Context, inv protocol.Invocation, req detachedStartRequest) {
	if req.Name != "terminal" {
		return
	}
	commandLine, detail := terminalCommandPreview(req)
	if commandLine == "" {
		return
	}
	payload := event.ActionProgressPayload{
		Kind:          string(inv.Action.Kind),
		ActionID:      req.ActionID,
		Name:          req.Name,
		Status:        string(tool.StatusRunning),
		Summary:       commandLine,
		RenderKey:     fmt.Sprintf("terminal_preview:%d", req.ActionID),
		Display:       detail,
		Output:        terminalCommandPreviewOutput(req, commandLine),
		ExecutionMode: string(inv.Spec.ExecutionMode),
		Visibility:    string(action.VisibilityEphemeral),
		ClosePolicy:   string(inv.Spec.ClosePolicy),
	}
	_, _ = inv.Events.Emit(ctx, event.TypeActionProgress, "runtime", &inv.SessionID, &inv.AgentID, payload)
	inv.Events.DeliverAgent(inv.AgentID, event.Event{Type: event.TypeActionProgress, Payload: event.MustMarshalPayload(payload)})
}

func terminalCommandPreview(req detachedStartRequest) (string, string) {
	if strings.EqualFold(strings.TrimSpace(firstString(req.Input["operation"])), "exec") {
		commandLine := terminalExecCommandLine(req.Input)
		if commandLine == "" {
			return "", ""
		}
		var detail strings.Builder
		detail.WriteString("command:\n")
		detail.WriteString(commandLine)
		if terminalType := strings.TrimSpace(firstString(req.Input["terminal_type"])); terminalType != "" {
			detail.WriteString("\n\nterminal_type:\n")
			detail.WriteString(terminalType)
		}
		if cwd := strings.TrimSpace(firstString(req.Input["cwd"])); cwd != "" {
			detail.WriteString("\n\ncwd:\n")
			detail.WriteString(cwd)
		}
		if allowlist := stringSliceAny(req.Input["env_allowlist"]); len(allowlist) > 0 {
			detail.WriteString("\n\nenv_allowlist:\n")
			detail.WriteString(strings.Join(allowlist, ", "))
		}
		if req.TimeoutMS > 0 {
			detail.WriteString("\n\ntimeout_ms:\n")
			detail.WriteString(fmt.Sprintf("%d", req.TimeoutMS))
		}
		return commandLine, detail.String()
	}
	if pid, ok := intAny(req.Input["pid"]); ok && pid > 0 {
		content := strings.TrimSpace(firstString(req.Input["content"]))
		if content == "" {
			return fmt.Sprintf("term.write pid=%d", pid), fmt.Sprintf("pid=%d", pid)
		}
		return fmt.Sprintf("term.write pid=%d %s", pid, content), fmt.Sprintf("pid=%d\n\ncontent:\n%s", pid, content)
	}
	terminalType := strings.TrimSpace(firstString(req.Input["terminal_type"]))
	content := strings.TrimSpace(firstString(req.Input["content"]))
	if terminalType == "" && content == "" {
		return "", ""
	}
	if content == "" {
		return "term.run " + terminalType, "terminal_type:\n" + terminalType
	}
	return fmt.Sprintf("term.run %s %s", terminalType, content), fmt.Sprintf("terminal_type:\n%s\n\ncontent:\n%s", terminalType, content)
}

func terminalCommandPreviewOutput(req detachedStartRequest, commandLine string) map[string]any {
	output := tool.CloneMap(req.Input)
	if output == nil {
		output = map[string]any{}
	}
	output["preview_kind"] = "terminal_request"
	output["command_line"] = commandLine
	return output
}

func terminalExecCommandLine(input map[string]any) string {
	parts := make([]string, 0, 4)
	if terminalType := strings.TrimSpace(firstString(input["terminal_type"])); terminalType != "" {
		parts = append(parts, terminalType)
	}
	cmd := strings.TrimSpace(firstString(input["cmd"]))
	if cmd == "" {
		return ""
	}
	parts = append(parts, shellQuote(cmd))
	for _, arg := range stringSliceAny(input["args"]) {
		parts = append(parts, shellQuote(arg))
	}
	return strings.Join(parts, " ")
}

func shellQuote(text string) string {
	if text == "" {
		return `""`
	}
	if !strings.ContainsAny(text, " \t\"'`") {
		return text
	}
	return strconv.Quote(text)
}

func firstString(value any) string {
	text, _ := value.(string)
	return text
}

func stringSliceAny(value any) []string {
	switch items := value.(type) {
	case []string:
		out := make([]string, 0, len(items))
		for _, item := range items {
			item = strings.TrimSpace(item)
			if item != "" {
				out = append(out, item)
			}
		}
		return out
	case []any:
		out := make([]string, 0, len(items))
		for _, item := range items {
			text, _ := item.(string)
			text = strings.TrimSpace(text)
			if text != "" {
				out = append(out, text)
			}
		}
		return out
	default:
		return nil
	}
}

func intAny(value any) (int, bool) {
	switch n := value.(type) {
	case int:
		return n, true
	case int64:
		return int(n), true
	case uint64:
		return int(n), true
	case float64:
		return int(n), true
	default:
		return 0, false
	}
}

func resolveTerminalExecCWD(rt *runtime.Runtime, sid session.ID, rawPath string) (string, error) {
	if rt == nil {
		return "", fmt.Errorf("runtime is not configured")
	}
	workspaceRoot := strings.TrimSpace(rt.WorkspaceRoot())
	if workspaceRoot == "" {
		return "", fmt.Errorf("workspace root is not configured")
	}
	target := strings.TrimSpace(rawPath)
	if target == "" {
		return "", fmt.Errorf("terminal cwd is required")
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(workspaceRoot, filepath.FromSlash(target))
	}
	abs, err := filepath.Abs(target)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(workspaceRoot, abs)
	if err != nil {
		return "", err
	}
	displayPath := filepath.ToSlash(filepath.Clean(rel))
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("cwd escapes workspace root: %s", rawPath)
	}
	info, err := os.Stat(abs)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("cwd is not a directory: %s", displayPath)
	}
	sessionState, ok := rt.SessionByID(sid)
	if !ok {
		return "", fmt.Errorf("unknown session %d", sid)
	}
	if !pathutil.PathWithinScope(abs, workspaceRoot, sessionState.Scope.Paths) {
		return "", fmt.Errorf("cwd outside current scope: %s", displayPath)
	}
	return abs, nil
}

func approvalForToolAction(exec tool.Detached, actionName string, input map[string]any, state *tool.State) tool.ApprovalSpec {
	if aware, ok := exec.(tool.ApprovalAware); ok {
		return aware.ApprovalFor(toolOperationName(actionName, input), input, state)
	}
	spec := exec.Spec()
	for _, op := range spec.Operations {
		if strings.EqualFold(strings.TrimSpace(op.Name), toolOperationName(actionName, input)) && op.Approval.Required {
			return op.Approval
		}
	}
	return spec.Approval
}

func toolOperationName(toolName string, input map[string]any) string {
	if op, _ := input["operation"].(string); strings.TrimSpace(op) != "" {
		return strings.TrimSpace(op)
	}
	if method, _ := input["method"].(string); strings.TrimSpace(method) != "" {
		return strings.TrimSpace(method)
	}
	return strings.TrimSpace(toolName)
}

func toolRequiresNetworkExec(exec tool.Detached, name string, input map[string]any, fallback func(string) bool) bool {
	if aware, ok := exec.(tool.NetworkAware); ok {
		return aware.RequiresNetwork(toolOperationName(name, input), input)
	}
	if fallback == nil {
		return true
	}
	return fallback(name)
}

func patchPermissionRequest(projectRoot string, scope session.Scope, targets []string) (session.Scope, string, bool) {
	requested := session.Scope{
		Paths:   append([]string(nil), scope.Paths...),
		Perms:   scope.Perms,
		Network: scope.Network,
	}
	reasons := make([]string, 0, 2)
	targetSummary := summarizeTargets(targets)
	if scope.Perms != session.ScopeRW {
		requested.Perms = session.ScopeRW
		reasons = append(reasons, fmt.Sprintf("write access denied by scope for %s", targetSummary))
	}
	missingPaths := missingScopePaths(projectRoot, scope.Paths, targets)
	if len(missingPaths) > 0 {
		requested.Paths = appendUniquePaths(requested.Paths, missingPaths...)
		reasons = append(reasons, "target path outside current scope")
	}
	if len(reasons) == 0 {
		return session.Scope{}, "", false
	}
	return requested, strings.Join(reasons, "; "), true
}

func missingScopePaths(projectRoot string, scopePaths, targets []string) []string {
	if len(targets) == 0 {
		return nil
	}
	root := strings.TrimSpace(projectRoot)
	allowed := make([]string, 0, len(scopePaths))
	for _, path := range scopePaths {
		resolved, err := pathutil.ResolveScopePath(root, path)
		if err == nil {
			allowed = append(allowed, resolved)
		}
	}
	var missing []string
	for _, target := range targets {
		resolved, err := pathutil.ResolveScopePath(root, target)
		if err != nil {
			missing = append(missing, filepath.ToSlash(filepath.Clean(target)))
			continue
		}
		if pathutil.BlockedVCSPath(target) && !pathutil.ScopeExplicitlyAllowsVCSPath(projectRoot, scopePaths, resolved) {
			missing = append(missing, filepath.ToSlash(filepath.Clean(target)))
			continue
		}
		if !pathutil.PathWithinAny(resolved, allowed) {
			missing = append(missing, filepath.ToSlash(filepath.Clean(target)))
		}
	}
	return missing
}

func appendUniquePaths(existing []string, extra ...string) []string {
	seen := map[string]struct{}{}
	out := make([]string, 0, len(existing)+len(extra))
	for _, path := range existing {
		key := filepath.ToSlash(filepath.Clean(strings.TrimSpace(path)))
		if key == "" {
			continue
		}
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, key)
	}
	for _, path := range extra {
		key := filepath.ToSlash(filepath.Clean(strings.TrimSpace(path)))
		if key == "" {
			continue
		}
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, key)
	}
	return out
}

func summarizeTargets(targets []string) string {
	cleaned := make([]string, 0, len(targets))
	for _, target := range targets {
		target = filepath.ToSlash(filepath.Clean(strings.TrimSpace(target)))
		if target == "" || target == "." {
			continue
		}
		cleaned = append(cleaned, target)
	}
	switch len(cleaned) {
	case 0:
		return "requested target"
	case 1:
		return cleaned[0]
	case 2:
		return cleaned[0] + ", " + cleaned[1]
	default:
		return fmt.Sprintf("%s and %d more", cleaned[0], len(cleaned)-1)
	}
}
