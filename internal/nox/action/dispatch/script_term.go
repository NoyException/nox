package dispatch

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/action/protocol"
	"github.com/nox/internal/nox/action/tool"
	"go.starlark.net/starlark"
)

const termAwaitPollInterval = 100 * time.Millisecond
const defaultTermExecCWD = "."
const defaultTermExecTimeout = "30s"

func (s *scriptExecutor) builtinTermRun(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	terminalType := ""
	var content string
	if err := starlark.UnpackArgs("term.run", args, kwargs, "terminal_type?", &terminalType, "content", &content); err != nil {
		return nil, err
	}
	terminalType = strings.TrimSpace(terminalType)
	if terminalType == "" {
		return starlarkValueAndErr(starlark.MakeInt(0), fmt.Errorf("term.run: terminal_type is required"))
	}
	if err := s.consumeMethodQuota("term.run"); err != nil {
		return starlarkValueAndErr(starlark.MakeInt(0), err)
	}
	outcome, err := s.executeActionNow(action.NewTerminalAction(action.TerminalPayload{
		Content:      content,
		TerminalType: terminalType,
	}))
	if err != nil {
		return starlarkValueAndErr(starlark.MakeInt(0), err)
	}
	if errText := outcome.errString(); errText != "" {
		return starlarkValueAndErr(starlark.MakeInt(0), errStringAsError(errText))
	}
	pid, _ := intValue(outcome.outputValue("pid"))
	createdTerminalType := stringValue(outcome.outputValue("terminal_type"))
	if createdTerminalType == "" {
		createdTerminalType = terminalType
	}
	s.appendLog(fmt.Sprintf("term.run created terminal_type=%s pid=%d", createdTerminalType, pid), "medium")
	return starlarkValueAndErr(starlark.MakeInt(pid), nil)
}

func (s *scriptExecutor) builtinTermExec(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	terminalType := ""
	var cmd string
	cwd := defaultTermExecCWD
	timeoutText := defaultTermExecTimeout
	var argsVal starlark.Value = starlark.None
	var envAllowlistVal starlark.Value = starlark.None
	if err := starlark.UnpackArgs("term.exec", args, kwargs,
		"terminal_type?", &terminalType,
		"cmd?", &cmd,
		"args", &argsVal,
		"cwd?", &cwd,
		"env_allowlist?", &envAllowlistVal,
		"timeout?", &timeoutText,
	); err != nil {
		return nil, err
	}
	argsList, err := starlarkValueToStrings(argsVal)
	if err != nil {
		return starlarkValuesAndErr([]starlark.Value{starlark.MakeInt(-1), starlark.String(""), starlark.String(""), starlark.Bool(false)}, fmt.Errorf("term.exec: invalid args: %w", err))
	}
	envAllowlist, err := starlarkValueToStrings(envAllowlistVal)
	if err != nil {
		return starlarkValuesAndErr([]starlark.Value{starlark.MakeInt(-1), starlark.String(""), starlark.String(""), starlark.Bool(false)}, fmt.Errorf("term.exec: invalid env_allowlist: %w", err))
	}
	terminalType = strings.TrimSpace(terminalType)
	if terminalType == "" {
		return starlarkValuesAndErr([]starlark.Value{starlark.MakeInt(-1), starlark.String(""), starlark.String(""), starlark.Bool(false)}, fmt.Errorf("term.exec: terminal_type is required"))
	}
	cmd = strings.TrimSpace(cmd)
	if cmd == "" {
		return starlarkValuesAndErr([]starlark.Value{starlark.MakeInt(-1), starlark.String(""), starlark.String(""), starlark.Bool(false)}, fmt.Errorf("term.exec: cmd is required"))
	}
	cwd = strings.TrimSpace(cwd)
	if cwd == "" {
		cwd = defaultTermExecCWD
	}
	timeoutText = strings.TrimSpace(timeoutText)
	if timeoutText == "" {
		timeoutText = defaultTermExecTimeout
	}
	timeout, err := time.ParseDuration(timeoutText)
	if err != nil {
		return starlarkValuesAndErr([]starlark.Value{starlark.MakeInt(-1), starlark.String(""), starlark.String(""), starlark.Bool(false)}, fmt.Errorf("term.exec: invalid timeout %q: %w", timeoutText, err))
	}
	if timeout <= 0 {
		return starlarkValuesAndErr([]starlark.Value{starlark.MakeInt(-1), starlark.String(""), starlark.String(""), starlark.Bool(false)}, fmt.Errorf("term.exec: timeout must be > 0"))
	}
	if err := s.consumeMethodQuota("term.exec"); err != nil {
		return starlarkValuesAndErr([]starlark.Value{starlark.MakeInt(-1), starlark.String(""), starlark.String(""), starlark.Bool(false)}, err)
	}
	outcome, err := s.executeActionNow(action.NewTerminalAction(action.TerminalPayload{
		Method:       "exec",
		TerminalType: terminalType,
		Cmd:          cmd,
		Args:         argsList,
		CWD:          cwd,
		EnvAllowlist: envAllowlist,
		TimeoutMS:    int64(timeout / time.Millisecond),
	}))
	if err != nil {
		return starlarkValuesAndErr([]starlark.Value{starlark.MakeInt(-1), starlark.String(""), starlark.String(""), starlark.Bool(false)}, err)
	}
	exitCode, ok := intValue(outcome.outputValue("exit_code"))
	if !ok {
		exitCode = -1
	}
	stdout := stringValue(outcome.outputValue("stdout"))
	stderr := stringValue(outcome.outputValue("stderr"))
	timedOut, _ := outcome.outputValue("timed_out").(bool)
	return starlarkValuesAndErr(
		[]starlark.Value{
			starlark.MakeInt(exitCode),
			starlark.String(stdout),
			starlark.String(stderr),
			starlark.Bool(timedOut),
		},
		errStringAsError(outcome.errString()),
	)
}

func (s *scriptExecutor) builtinTermWrite(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var pid int
	var content string
	if err := starlark.UnpackArgs("term.write", args, kwargs, "pid", &pid, "content", &content); err != nil {
		return nil, err
	}
	if err := s.consumeMethodQuota("term.write"); err != nil {
		return starlarkErrOnly(err)
	}
	outcome, err := s.executeActionNow(action.NewTerminalAction(action.TerminalPayload{
		PID:     pid,
		Content: content,
	}))
	if err != nil {
		return starlarkErrOnly(err)
	}
	return starlarkErrOnly(errStringAsError(outcome.errString()))
}

func (s *scriptExecutor) builtinTermAwait(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var pid int
	var durationText string
	if err := starlark.UnpackArgs("term.wait", args, kwargs, "pid", &pid, "duration", &durationText); err != nil {
		return nil, err
	}
	durationText = strings.TrimSpace(durationText)
	if durationText == "" {
		return starlarkValuesAndErr([]starlark.Value{starlark.String(""), starlark.Bool(false)}, fmt.Errorf("term.wait: duration is required"))
	}
	waitFor, err := time.ParseDuration(durationText)
	if err != nil {
		return starlarkValuesAndErr([]starlark.Value{starlark.String(""), starlark.Bool(false)}, fmt.Errorf("term.wait: invalid duration %q: %w", durationText, err))
	}
	if waitFor < 0 {
		return starlarkValuesAndErr([]starlark.Value{starlark.String(""), starlark.Bool(false)}, fmt.Errorf("term.wait: duration must be >= 0"))
	}
	deadline := time.Now().Add(waitFor)
	for {
		text, running, err := s.terminalTailSnapshot(pid)
		if err != nil || !running || waitFor == 0 || !time.Now().Before(deadline) {
			return starlarkValuesAndErr([]starlark.Value{starlark.String(text), starlark.Bool(running)}, err)
		}
		wait := time.Until(deadline)
		if wait > termAwaitPollInterval {
			wait = termAwaitPollInterval
		}
		if err := sleepWithContext(s.ctx, wait); err != nil {
			return starlarkValuesAndErr([]starlark.Value{starlark.String(text), starlark.Bool(running)}, err)
		}
	}
}

func (s *scriptExecutor) builtinTermTail(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var pid int
	if err := starlark.UnpackArgs("term.tail", args, kwargs, "pid", &pid); err != nil {
		return nil, err
	}
	text, running, err := s.terminalTailSnapshot(pid)
	if err != nil {
		return starlarkValuesAndErr([]starlark.Value{starlark.String(""), starlark.Bool(false)}, err)
	}
	return starlarkValuesAndErr([]starlark.Value{starlark.String(text), starlark.Bool(running)}, nil)
}

func (s *scriptExecutor) builtinTermStatus(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var pid int
	if err := starlark.UnpackArgs("term.status", args, kwargs, "pid", &pid); err != nil {
		return nil, err
	}
	rec, ok := s.engine.DetachedActions().GetByRenderKey(fmt.Sprintf("terminal:%d", pid))
	if !ok {
		return starlarkValuesAndErr([]starlark.Value{starlark.Bool(false), starlark.String("")}, fmt.Errorf("terminal session pid=%d not found", pid))
	}
	state, _, err := s.engine.Status(s.ctx, rec.ActionID, map[string]any{"pid": pid})
	if err != nil {
		return starlarkValuesAndErr([]starlark.Value{starlark.Bool(false), starlark.String("")}, err)
	}
	running := strings.TrimSpace(string(state.Status)) == string(tool.StatusRunning)
	return starlarkValuesAndErr([]starlark.Value{starlark.Bool(running), starlark.String(strings.TrimSpace(state.Summary))}, nil)
}

func (s *scriptExecutor) builtinTermCancel(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var pid int
	if err := starlark.UnpackArgs("term.cancel", args, kwargs, "pid", &pid); err != nil {
		return nil, err
	}
	rec, ok := s.engine.DetachedActions().GetByRenderKey(fmt.Sprintf("terminal:%d", pid))
	if !ok {
		return starlarkErrOnly(fmt.Errorf("terminal session pid=%d not found", pid))
	}
	if err := s.engine.Cancel(s.ctx, rec.ActionID, map[string]any{"pid": pid}); err != nil {
		return starlarkErrOnly(err)
	}
	return starlarkErrOnly(nil)
}

func (s *scriptExecutor) terminalRecord(pid int) (protocol.DetachedActionRecord, error) {
	rec, ok := s.engine.DetachedActions().GetByRenderKey(fmt.Sprintf("terminal:%d", pid))
	if !ok {
		return protocol.DetachedActionRecord{}, fmt.Errorf("terminal session pid=%d not found", pid)
	}
	return rec, nil
}

func (s *scriptExecutor) terminalTailSnapshot(pid int) (string, bool, error) {
	rec, err := s.terminalRecord(pid)
	if err != nil {
		return "", false, err
	}
	state, err := rec.Tool.Status(s.ctx, rec.State, tool.ControlRequest{ActionID: rec.ActionID, Input: map[string]any{"pid": pid}})
	if err != nil {
		return "", false, err
	}
	rendered, err := rec.Tool.Render(state)
	if err != nil {
		return "", false, err
	}
	rec.State = state
	rendered = s.engine.DetachedActions().MergeRendered(rec, rendered)
	s.engine.DetachedActions().Update(rec.ActionID, func(existing *protocol.DetachedActionRecord) {
		existing.State = state
		if state.Status != tool.StatusRunning {
			existing.Ended = true
		}
	})
	text := strings.TrimSpace(rendered.Display)
	if text == "" {
		text = strings.TrimSpace(rendered.Summary)
	}
	return text, strings.TrimSpace(string(state.Status)) == string(tool.StatusRunning), nil
}

func sleepWithContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
