package dispatch

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/action/protocol"
	"github.com/nox/internal/nox/action/tool"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/task"
	starlarkjson "go.starlark.net/lib/json"
	starlarkmath "go.starlark.net/lib/math"
	"go.starlark.net/starlark"
	"go.starlark.net/starlarkstruct"
)

const (
	starlarkRegexMaxPatternLen = 512
	starlarkRegexMaxFindAll    = 1000
	starlarkMaxExecutionSteps  = 10_000_000

	starlarkQuotaFS      = 24
	starlarkQuotaCode    = 8
	starlarkQuotaTask    = 6
	starlarkQuotaDurable = 8
	starlarkQuotaTerm    = 1
	starlarkQuotaControl = 4
)

type scriptExecutor struct {
	engine        *DefaultEngine
	inv           protocol.Invocation
	ctx           context.Context
	prints        []string
	libraryCounts map[string]int
	pending       []func() error
}

func (e *DefaultEngine) executeScript(ctx context.Context, inv protocol.Invocation) error {
	if inv.Action.Script == nil || strings.TrimSpace(inv.Action.Script.Source) == "" {
		inv.EmitFailed(ctx, inv.ActionID, "starlark", "script.source is required")
		inv.EmitEnd(ctx, inv.ActionID, "starlark", "error", true)
		return nil
	}

	inv.EmitStart(ctx, inv.ActionID, "starlark")
	exec := &scriptExecutor{
		engine:        e,
		inv:           inv,
		ctx:           ctx,
		libraryCounts: make(map[string]int),
	}
	if err := exec.run(ctx, inv.Action.Script.Source); err != nil {
		inv.EmitFailed(ctx, inv.ActionID, "starlark", exec.failureText(err))
		inv.EmitEnd(ctx, inv.ActionID, "starlark", "error", true)
		return nil
	}

	summary := "starlark script completed"
	if len(exec.prints) > 0 {
		summary = fmt.Sprintf("starlark script completed with %d log line(s)", len(exec.prints))
	}
	display := strings.TrimSpace(strings.Join(exec.prints, "\n"))
	output := map[string]any{
		"language": "starlark",
		"logs":     append([]string(nil), exec.prints...),
	}
	payload := event.ActionProgressPayload{
		Kind:          string(inv.Action.Kind),
		ActionID:      inv.ActionID,
		Name:          "starlark",
		Status:        "completed",
		Summary:       summary,
		RenderKey:     protocol.FormatActionIDKey(inv.ActionID),
		Display:       display,
		Output:        output,
		ExecutionMode: string(inv.Spec.ExecutionMode),
		Visibility:    string(inv.Spec.Visibility),
		ClosePolicy:   string(inv.Spec.ClosePolicy),
	}
	_, _ = inv.Events.Emit(ctx, event.TypeActionProgress, "runtime", &inv.TaskID, &inv.AgentID, payload)
	inv.Events.DeliverAgent(inv.AgentID, event.Event{Type: event.TypeActionProgress, Payload: event.MustMarshalPayload(payload)})
	inv.EmitEnd(ctx, inv.ActionID, "starlark", "ok", true)
	return nil
}

func (s *scriptExecutor) run(ctx context.Context, source string) error {
	thread := &starlark.Thread{
		Name: "nox-starlark",
		Print: func(_ *starlark.Thread, msg string) {
			s.prints = append(s.prints, strings.TrimSpace(msg))
		},
		Load: func(_ *starlark.Thread, module string) (starlark.StringDict, error) {
			return allowedStarlarkLoadModule(module)
		},
		OnMaxSteps: func(thread *starlark.Thread) {
			thread.Cancel("starlark step budget exceeded")
		},
	}
	thread.SetMaxExecutionSteps(starlarkMaxExecutionSteps)
	thread.SetLocal("ctx", ctx)
	_, err := starlark.ExecFile(thread, "agent.star", wrapScriptAsFunction(source), s.predeclared())
	if err != nil {
		return err
	}
	return s.commitPending()
}

func starlarkLibraryQuota(library string) int {
	switch library {
	case "fs":
		return starlarkQuotaFS
	case "code":
		return starlarkQuotaCode
	case "task":
		return starlarkQuotaTask
	case "durable":
		return starlarkQuotaDurable
	case "term":
		return starlarkQuotaTerm
	case "control":
		return starlarkQuotaControl
	default:
		return 0
	}
}

func (s *scriptExecutor) consumeLibraryQuota(library, fnName string) error {
	limit := starlarkLibraryQuota(library)
	if limit <= 0 {
		return nil
	}
	next := s.libraryCounts[library] + 1
	if next > limit {
		return fmt.Errorf("%s: %s library quota exceeded (%d call(s) per turn)", fnName, library, limit)
	}
	s.libraryCounts[library] = next
	return nil
}

func (s *scriptExecutor) enqueue(fn func() error) {
	s.pending = append(s.pending, fn)
}

func (s *scriptExecutor) commitPending() error {
	for _, fn := range s.pending {
		if err := fn(); err != nil {
			return err
		}
	}
	return nil
}

func allowedStarlarkLoadModule(module string) (starlark.StringDict, error) {
	switch strings.TrimSpace(module) {
	case "math":
		return starlarkModuleLoadDict("math", starlarkmath.Module), nil
	case "json":
		return starlarkModuleLoadDict("json", starlarkjson.Module), nil
	case "regex":
		return starlarkRegexModuleLoadDict(), nil
	default:
		return nil, fmt.Errorf("load(%q) is not allowed; allowed modules: math, json, regex", module)
	}
}

func starlarkModuleLoadDict(name string, module *starlarkstruct.Module) starlark.StringDict {
	out := starlark.StringDict{name: module}
	if module == nil {
		return out
	}
	for key, value := range module.Members {
		out[key] = value
	}
	return out
}

func starlarkRegexModuleLoadDict() starlark.StringDict {
	members := starlark.StringDict{
		"search":  starlark.NewBuiltin("regex.search", starlarkRegexSearch),
		"find":    starlark.NewBuiltin("regex.find", starlarkRegexFind),
		"findall": starlark.NewBuiltin("regex.findall", starlarkRegexFindAll),
		"replace": starlark.NewBuiltin("regex.replace", starlarkRegexReplace),
	}
	module := &starlarkstruct.Module{Name: "regex", Members: members}
	out := starlark.StringDict{"regex": module}
	for key, value := range members {
		out[key] = value
	}
	return out
}

func starlarkRegexSearch(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	re, text, err := starlarkRegexArgs("regex.search", args, kwargs)
	if err != nil {
		return nil, err
	}
	return starlark.Bool(re.MatchString(text)), nil
}

func starlarkRegexFind(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	re, text, err := starlarkRegexArgs("regex.find", args, kwargs)
	if err != nil {
		return nil, err
	}
	match := re.FindString(text)
	if match == "" {
		return starlark.None, nil
	}
	return starlark.String(match), nil
}

func starlarkRegexFindAll(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	re, text, err := starlarkRegexArgs("regex.findall", args, kwargs)
	if err != nil {
		return nil, err
	}
	matches := re.FindAllString(text, starlarkRegexMaxFindAll+1)
	if len(matches) > starlarkRegexMaxFindAll {
		return nil, fmt.Errorf("regex.findall: too many matches (max %d)", starlarkRegexMaxFindAll)
	}
	values := make([]starlark.Value, 0, len(matches))
	for _, match := range matches {
		values = append(values, starlark.String(match))
	}
	return starlark.NewList(values), nil
}

func starlarkRegexReplace(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var pattern, text, repl string
	count := -1
	if err := starlark.UnpackArgs("regex.replace", args, kwargs, "pattern", &pattern, "text", &text, "repl", &repl, "count?", &count); err != nil {
		return nil, err
	}
	re, err := compileStarlarkRegex(pattern)
	if err != nil {
		return nil, fmt.Errorf("regex.replace: %w", err)
	}
	if count == 0 {
		return starlark.String(text), nil
	}
	if count < 0 {
		return starlark.String(re.ReplaceAllString(text, repl)), nil
	}
	locs := re.FindAllStringSubmatchIndex(text, count)
	if len(locs) == 0 {
		return starlark.String(text), nil
	}
	var b strings.Builder
	last := 0
	for _, loc := range locs {
		if len(loc) < 2 {
			continue
		}
		b.WriteString(text[last:loc[0]])
		b.Write(re.ExpandString(nil, repl, text, loc))
		last = loc[1]
	}
	b.WriteString(text[last:])
	return starlark.String(b.String()), nil
}

func starlarkRegexArgs(fnName string, args starlark.Tuple, kwargs []starlark.Tuple) (*regexp.Regexp, string, error) {
	var pattern, text string
	if err := starlark.UnpackArgs(fnName, args, kwargs, "pattern", &pattern, "text", &text); err != nil {
		return nil, "", err
	}
	re, err := compileStarlarkRegex(pattern)
	if err != nil {
		return nil, "", fmt.Errorf("%s: %w", fnName, err)
	}
	return re, text, nil
}

func compileStarlarkRegex(pattern string) (*regexp.Regexp, error) {
	pattern = strings.TrimSpace(pattern)
	if pattern == "" {
		return nil, fmt.Errorf("pattern is required")
	}
	if len(pattern) > starlarkRegexMaxPatternLen {
		return nil, fmt.Errorf("pattern too long (max %d bytes)", starlarkRegexMaxPatternLen)
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil, err
	}
	return re, nil
}

func wrapScriptAsFunction(source string) string {
	source = strings.ReplaceAll(source, "\r\n", "\n")
	lines := strings.Split(source, "\n")
	prelude := make([]string, 0, len(lines))
	body := make([]string, 0, len(lines))
	inPrelude := true
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if inPrelude {
			switch {
			case trimmed == "":
				prelude = append(prelude, line)
				continue
			case strings.HasPrefix(trimmed, "load("):
				prelude = append(prelude, line)
				continue
			default:
				inPrelude = false
			}
		}
		body = append(body, line)
	}

	var b strings.Builder
	for _, line := range prelude {
		b.WriteString(line)
		b.WriteString("\n")
	}
	b.WriteString("def __nox_main__():\n")
	if len(body) == 0 {
		b.WriteString("    pass\n")
	} else {
		b.WriteString(indentWrappedStarlarkBody(body))
	}
	b.WriteString("__nox_main__()\n")
	return b.String()
}

func indentWrappedStarlarkBody(lines []string) string {
	var b strings.Builder
	inMultiline := ""
	for _, line := range lines {
		if strings.TrimSpace(line) == "" && inMultiline == "" {
			b.WriteString("\n")
		} else {
			if inMultiline == "" {
				b.WriteString("    ")
			}
			b.WriteString(line)
			b.WriteString("\n")
		}
		inMultiline = scanStarlarkMultilineQuoteState(line, inMultiline)
	}
	return b.String()
}

func scanStarlarkMultilineQuoteState(line string, current string) string {
	for i := 0; i < len(line); {
		if current != "" {
			if i+3 <= len(line) && line[i:i+3] == current && !isEscapedQuote(line, i) {
				current = ""
				i += 3
				continue
			}
			i++
			continue
		}
		switch line[i] {
		case '#':
			return ""
		case '\'', '"':
			quote := line[i]
			if i+3 <= len(line) && line[i+1] == quote && line[i+2] == quote {
				current = strings.Repeat(string(quote), 3)
				i += 3
				continue
			}
			i++
			for i < len(line) {
				if line[i] == quote && !isEscapedQuote(line, i) {
					i++
					break
				}
				i++
			}
			continue
		default:
			i++
		}
	}
	return current
}

func isEscapedQuote(line string, idx int) bool {
	backslashes := 0
	for i := idx - 1; i >= 0 && line[i] == '\\'; i-- {
		backslashes++
	}
	return backslashes%2 == 1
}

func (s *scriptExecutor) failureText(err error) string {
	if len(s.prints) == 0 {
		return err.Error()
	}
	return strings.TrimSpace(strings.Join(append(append([]string{}, s.prints...), "error: "+err.Error()), "\n"))
}

func (s *scriptExecutor) predeclared() starlark.StringDict {
	return starlark.StringDict{
		"fs":      &starlarkstruct.Module{Name: "fs", Members: s.fsModule()},
		"code":    &starlarkstruct.Module{Name: "code", Members: s.codeModule()},
		"task":    &starlarkstruct.Module{Name: "task", Members: s.taskModule()},
		"durable": &starlarkstruct.Module{Name: "durable", Members: s.durableModule()},
		"term":    &starlarkstruct.Module{Name: "term", Members: s.termModule()},
		"control": &starlarkstruct.Module{Name: "control", Members: s.controlModule()},
	}
}

func (s *scriptExecutor) fsModule() starlark.StringDict {
	return starlark.StringDict{
		"glob":      starlark.NewBuiltin("fs.glob", s.builtinFSGlob),
		"read_text": starlark.NewBuiltin("fs.read_text", s.builtinFSReadText),
		"pin":       starlark.NewBuiltin("fs.pin", s.builtinFSPin),
		"exists":    starlark.NewBuiltin("fs.exists", s.builtinFSExists),
	}
}

func (s *scriptExecutor) codeModule() starlark.StringDict {
	return starlark.StringDict{
		"apply_patch":   starlark.NewBuiltin("code.apply_patch", s.builtinCodeApplyPatch),
		"transcode":     starlark.NewBuiltin("code.transcode", s.builtinCodeTranscode),
		"replace":       starlark.NewBuiltin("code.replace", s.builtinCodeReplace),
		"replace_all":   starlark.NewBuiltin("code.replace_all", s.builtinCodeReplaceAll),
		"insert_before": starlark.NewBuiltin("code.insert_before", s.builtinCodeInsertBefore),
		"insert_after":  starlark.NewBuiltin("code.insert_after", s.builtinCodeInsertAfter),
	}
}

func (s *scriptExecutor) taskModule() starlark.StringDict {
	return starlark.StringDict{
		"add_child": starlark.NewBuiltin("task.add_child", s.builtinTaskAddChild),
		"patch":     starlark.NewBuiltin("task.patch", s.builtinTaskPatch),
		"delete":    starlark.NewBuiltin("task.delete", s.builtinTaskDelete),
	}
}

func (s *scriptExecutor) durableModule() starlark.StringDict {
	return starlark.StringDict{
		"set_objective":         s.durableBuiltin("set_objective", "objective"),
		"add_assumption":        s.durableBuiltin("add_assumption", "text"),
		"validate_assumption":   s.durableBuiltin("validate_assumption", "assumption_id"),
		"invalidate_assumption": s.durableBuiltin("invalidate_assumption", "assumption_id", "reason"),
		"accept_decision":       s.durableBuiltin("accept_decision", "text", "basis"),
		"reject_decision":       s.durableBuiltin("reject_decision", "text", "reason"),
		"retract_decision":      s.durableBuiltin("retract_decision", "decision_id", "reason"),
		"add_thread":            s.durableBuiltin("add_thread", "text"),
		"resolve_thread":        s.durableBuiltin("resolve_thread", "thread_id", "resolution"),
		"drop_thread":           s.durableBuiltin("drop_thread", "thread_id", "reason"),
	}
}

func (s *scriptExecutor) termModule() starlark.StringDict {
	return starlark.StringDict{
		"run": starlark.NewBuiltin("term.run", s.builtinTermRun),
	}
}

func (s *scriptExecutor) controlModule() starlark.StringDict {
	return starlark.StringDict{
		"say":  starlark.NewBuiltin("control.say", s.builtinControlSay),
		"stop": starlark.NewBuiltin("control.stop", s.builtinControlStop),
		"kill": starlark.NewBuiltin("control.kill", s.builtinControlKill),
	}
}

func (s *scriptExecutor) builtinFSGlob(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var pattern string
	if err := starlark.UnpackArgs("fs.glob", args, kwargs, "pattern", &pattern); err != nil {
		return nil, err
	}
	if err := s.consumeLibraryQuota("fs", "fs.glob"); err != nil {
		return nil, err
	}
	matches, err := s.glob(pattern)
	if err != nil {
		return nil, err
	}
	values := make([]starlark.Value, 0, len(matches))
	for _, item := range matches {
		values = append(values, starlark.String(item))
	}
	return starlark.NewList(values), nil
}

func (s *scriptExecutor) builtinFSReadText(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var filePath string
	if err := starlark.UnpackArgs("fs.read_text", args, kwargs, "path", &filePath); err != nil {
		return nil, err
	}
	if err := s.consumeLibraryQuota("fs", "fs.read_text"); err != nil {
		return nil, err
	}
	text, err := s.readText(filePath)
	if err != nil {
		return nil, err
	}
	return starlark.String(text), nil
}

func (s *scriptExecutor) builtinFSExists(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var filePath string
	if err := starlark.UnpackArgs("fs.exists", args, kwargs, "path", &filePath); err != nil {
		return nil, err
	}
	if err := s.consumeLibraryQuota("fs", "fs.exists"); err != nil {
		return nil, err
	}
	abs, err := s.resolveReadPath(filePath)
	if err != nil {
		return nil, err
	}
	_, statErr := os.Stat(abs)
	if statErr == nil {
		return starlark.Bool(true), nil
	}
	if os.IsNotExist(statErr) {
		return starlark.Bool(false), nil
	}
	return nil, statErr
}

func (s *scriptExecutor) builtinFSPin(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	if err := s.consumeLibraryQuota("fs", "fs.pin"); err != nil {
		return nil, err
	}
	return s.patchPinnedSnapshot("fs.pin", "pin", args, kwargs)
}

func (s *scriptExecutor) patchPinnedSnapshot(fnName, operation string, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var filePath string
	var startLine, lineCount int
	if err := starlark.UnpackArgs(fnName, args, kwargs, "path", &filePath, "start_line", &startLine, "line_count", &lineCount); err != nil {
		return nil, err
	}
	if startLine <= 0 || lineCount <= 0 {
		return nil, fmt.Errorf("%s: start_line and line_count must be > 0", fnName)
	}
	resolvedPath, err := s.resolveReadPath(filePath)
	if err != nil {
		return nil, err
	}
	payload := event.PinnedSnapshotPatchedPayload{
		ActionID:     s.engine.allocateActionID(),
		Operation:    operation,
		Path:         filepath.ToSlash(filePath),
		ResolvedPath: resolvedPath,
		StartLine:    startLine,
		LineCount:    lineCount,
	}
	s.enqueue(func() error {
		_, _ = s.inv.Events.Emit(s.ctx, event.TypePinnedSnapshotPatched, "runtime", &s.inv.TaskID, &s.inv.AgentID, payload)
		s.inv.Events.DeliverAgent(s.inv.AgentID, event.Event{Type: event.TypePinnedSnapshotPatched, Payload: event.MustMarshalPayload(payload)})
		return nil
	})
	return starlark.None, nil
}

func (s *scriptExecutor) builtinCodeReplace(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	return s.runReplace("code.replace", 1, args, kwargs)
}

func (s *scriptExecutor) builtinCodeApplyPatch(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var content string
	if err := starlark.UnpackArgs("code.apply_patch", args, kwargs, "content", &content); err != nil {
		return nil, err
	}
	if err := s.consumeLibraryQuota("code", "code.apply_patch"); err != nil {
		return nil, err
	}
	return s.dispatchAction(action.NewApplyPatchAction(content))
}

func (s *scriptExecutor) builtinCodeTranscode(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var filePath, encodingName string
	if err := starlark.UnpackArgs("code.transcode", args, kwargs, "path", &filePath, "encoding", &encodingName); err != nil {
		return nil, err
	}
	if err := s.consumeLibraryQuota("code", "code.transcode"); err != nil {
		return nil, err
	}
	targetEncoding, err := tool.ParseTextEncoding(encodingName)
	if err != nil {
		return nil, fmt.Errorf("code.transcode: %w", err)
	}
	abs, err := s.resolveWritePath(filePath)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		return nil, err
	}
	decoded, err := tool.DecodeTextBytes(data)
	if err != nil {
		return nil, err
	}
	mode := os.FileMode(0o644)
	if info, statErr := os.Stat(abs); statErr == nil {
		mode = info.Mode().Perm()
	}
	encoded, err := tool.EncodeTextBytes(decoded.Text, targetEncoding)
	if err != nil {
		return nil, err
	}
	s.enqueue(func() error {
		if err := os.WriteFile(abs, encoded, mode); err != nil {
			return err
		}
		s.logf("code: transcoded %s to %s", filepath.ToSlash(filePath), targetEncoding)
		return nil
	})
	return starlark.None, nil
}

func (s *scriptExecutor) builtinCodeReplaceAll(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	return s.runReplace("code.replace_all", -1, args, kwargs)
}

func (s *scriptExecutor) builtinCodeInsertBefore(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var filePath, anchor, text string
	if err := starlark.UnpackArgs("code.insert_before", args, kwargs, "path", &filePath, "anchor", &anchor, "text", &text); err != nil {
		return nil, err
	}
	if err := s.consumeLibraryQuota("code", "code.insert_before"); err != nil {
		return nil, err
	}
	current, err := s.readText(filePath)
	if err != nil {
		return nil, err
	}
	idx := strings.Index(current, anchor)
	if idx < 0 {
		return nil, fmt.Errorf("code.insert_before: anchor not found in %s", filePath)
	}
	return s.writeFile(filePath, current[:idx]+text+current[idx:])
}

func (s *scriptExecutor) builtinCodeInsertAfter(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var filePath, anchor, text string
	if err := starlark.UnpackArgs("code.insert_after", args, kwargs, "path", &filePath, "anchor", &anchor, "text", &text); err != nil {
		return nil, err
	}
	if err := s.consumeLibraryQuota("code", "code.insert_after"); err != nil {
		return nil, err
	}
	current, err := s.readText(filePath)
	if err != nil {
		return nil, err
	}
	idx := strings.Index(current, anchor)
	if idx < 0 {
		return nil, fmt.Errorf("code.insert_after: anchor not found in %s", filePath)
	}
	end := idx + len(anchor)
	return s.writeFile(filePath, current[:end]+text+current[end:])
}

func (s *scriptExecutor) builtinTaskAddChild(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var summary string
	acceptance := ""
	priority := "P2"
	var depsVal starlark.Value = starlark.None
	var scopeVal starlark.Value = starlark.None
	var splittableVal starlark.Value = starlark.None
	if err := starlark.UnpackArgs("task.add_child", args, kwargs,
		"summary", &summary,
		"acceptance?", &acceptance,
		"priority?", &priority,
		"deps?", &depsVal,
		"scope?", &scopeVal,
		"splittable?", &splittableVal,
	); err != nil {
		return nil, err
	}
	if err := s.consumeLibraryQuota("task", "task.add_child"); err != nil {
		return nil, err
	}
	deps, err := starlarkValueToTaskIDs(depsVal)
	if err != nil {
		return nil, fmt.Errorf("task.add_child: %w", err)
	}
	scope, err := starlarkValueToScope(scopeVal)
	if err != nil {
		return nil, fmt.Errorf("task.add_child: %w", err)
	}
	splittable, err := starlarkValueToOptionalBool(splittableVal)
	if err != nil {
		return nil, fmt.Errorf("task.add_child: %w", err)
	}
	return s.dispatchAction(action.NewTaskAction(action.TaskPayload{
		Method:     "add_child",
		Summary:    summary,
		Acceptance: acceptance,
		Priority:   priority,
		Deps:       deps,
		Scope:      scope,
		Splittable: splittable,
	}))
}

func (s *scriptExecutor) builtinTaskPatch(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var taskID uint64
	summary := ""
	acceptance := ""
	priority := ""
	var depsVal starlark.Value = starlark.None
	var scopeVal starlark.Value = starlark.None
	note := ""
	var splittableVal starlark.Value = starlark.None
	if err := starlark.UnpackArgs("task.patch", args, kwargs,
		"task_id", &taskID,
		"summary?", &summary,
		"acceptance?", &acceptance,
		"priority?", &priority,
		"deps?", &depsVal,
		"scope?", &scopeVal,
		"note?", &note,
		"splittable?", &splittableVal,
	); err != nil {
		return nil, err
	}
	if err := s.consumeLibraryQuota("task", "task.patch"); err != nil {
		return nil, err
	}
	deps, err := starlarkValueToTaskIDs(depsVal)
	if err != nil {
		return nil, fmt.Errorf("task.patch: %w", err)
	}
	scope, err := starlarkValueToScope(scopeVal)
	if err != nil {
		return nil, fmt.Errorf("task.patch: %w", err)
	}
	splittable, err := starlarkValueToOptionalBool(splittableVal)
	if err != nil {
		return nil, fmt.Errorf("task.patch: %w", err)
	}
	payload := action.TaskPayload{
		Method:     "patch",
		TaskID:     taskID,
		Summary:    summary,
		Acceptance: acceptance,
		Priority:   priority,
		Deps:       deps,
		Scope:      scope,
		Splittable: splittable,
	}
	if strings.TrimSpace(note) != "" {
		payload.Notes = []string{note}
	}
	return s.dispatchAction(action.NewTaskAction(payload))
}

func (s *scriptExecutor) builtinTaskDelete(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var taskID uint64
	if err := starlark.UnpackArgs("task.delete", args, kwargs, "task_id", &taskID); err != nil {
		return nil, err
	}
	if err := s.consumeLibraryQuota("task", "task.delete"); err != nil {
		return nil, err
	}
	return s.dispatchAction(action.NewTaskAction(action.TaskPayload{Method: "delete", TaskID: taskID}))
}

func (s *scriptExecutor) durableBuiltin(method string, fields ...string) *starlark.Builtin {
	return starlark.NewBuiltin("durable."+method, func(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
		values := make([]string, len(fields))
		unpack := make([]any, 0, len(fields)*2)
		for i := range fields {
			unpack = append(unpack, fields[i], &values[i])
		}
		if err := starlark.UnpackArgs("durable."+method, args, kwargs, unpack...); err != nil {
			return nil, err
		}
		if err := s.consumeLibraryQuota("durable", "durable."+method); err != nil {
			return nil, err
		}
		payload := action.DurablePayload{Method: action.DurableMethod(method)}
		for i, field := range fields {
			switch field {
			case "objective":
				payload.Objective = values[i]
			case "text":
				payload.Text = values[i]
			case "assumption_id":
				payload.AssumptionID = values[i]
			case "decision_id":
				payload.DecisionID = values[i]
			case "thread_id":
				payload.ThreadID = values[i]
			case "basis":
				payload.Basis = values[i]
			case "reason":
				payload.Reason = values[i]
			case "resolution":
				payload.Resolution = values[i]
			}
		}
		return s.dispatchAction(action.NewDurableAction(payload))
	})
}

func (s *scriptExecutor) builtinTermRun(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var content string
	pid := 0
	terminalType := ""
	if err := starlark.UnpackArgs("term.run", args, kwargs, "content", &content, "pid?", &pid, "terminal_type?", &terminalType); err != nil {
		return nil, err
	}
	if err := s.consumeLibraryQuota("term", "term.run"); err != nil {
		return nil, err
	}
	return s.dispatchAction(action.NewTerminalAction(action.TerminalPayload{
		Content:      content,
		PID:          pid,
		TerminalType: terminalType,
	}))
}

func (s *scriptExecutor) builtinControlSay(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var message string
	var targetTaskID uint64
	if err := starlark.UnpackArgs("control.say", args, kwargs, "message", &message, "target_task_id", &targetTaskID); err != nil {
		return nil, err
	}
	if err := s.consumeLibraryQuota("control", "control.say"); err != nil {
		return nil, err
	}
	if targetTaskID == 0 {
		return nil, fmt.Errorf("control.say: target_task_id must be > 0")
	}
	return s.dispatchAction(action.NewSayAction(targetTaskID, message))
}

func (s *scriptExecutor) builtinControlStop(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var targetTaskID uint64
	reason := ""
	if err := starlark.UnpackArgs("control.stop", args, kwargs, "target_task_id", &targetTaskID, "reason?", &reason); err != nil {
		return nil, err
	}
	if err := s.consumeLibraryQuota("control", "control.stop"); err != nil {
		return nil, err
	}
	if targetTaskID == 0 {
		return nil, fmt.Errorf("control.stop: target_task_id must be > 0")
	}
	return s.dispatchAction(action.NewStopAction(targetTaskID, reason))
}

func (s *scriptExecutor) builtinControlKill(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var targetTaskID uint64
	reason := ""
	if err := starlark.UnpackArgs("control.kill", args, kwargs, "target_task_id", &targetTaskID, "reason?", &reason); err != nil {
		return nil, err
	}
	if err := s.consumeLibraryQuota("control", "control.kill"); err != nil {
		return nil, err
	}
	if targetTaskID == 0 {
		return nil, fmt.Errorf("control.kill: target_task_id must be > 0")
	}
	return s.dispatchAction(action.NewKillAction(targetTaskID, reason))
}

func (s *scriptExecutor) runReplace(fnName string, count int, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var filePath, old, new string
	if err := starlark.UnpackArgs(fnName, args, kwargs, "path", &filePath, "old", &old, "new", &new); err != nil {
		return nil, err
	}
	if err := s.consumeLibraryQuota("code", fnName); err != nil {
		return nil, err
	}
	current, err := s.readText(filePath)
	if err != nil {
		return nil, err
	}
	next := strings.Replace(current, old, new, count)
	if next == current {
		return nil, fmt.Errorf("%s: old text not found in %s", fnName, filePath)
	}
	return s.writeFile(filePath, next)
}

func (s *scriptExecutor) dispatchAction(act action.Action) (starlark.Value, error) {
	s.enqueue(func() error {
		return s.engine.Dispatch(s.ctx, s.inv.AgentID, s.inv.TaskID, act, nil)
	})
	return starlark.None, nil
}

func (s *scriptExecutor) projectRoot() string {
	if s.engine == nil || s.engine.rt == nil {
		return ""
	}
	return s.engine.rt.ProjectRoot()
}

func (s *scriptExecutor) writeFile(filePath, content string) (starlark.Value, error) {
	abs, err := s.resolveWritePath(filePath)
	if err != nil {
		return nil, err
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
	encoded, err := tool.EncodeTextBytes(content, encoding)
	if err != nil {
		return nil, err
	}
	s.enqueue(func() error {
		if err := os.WriteFile(abs, encoded, mode); err != nil {
			return err
		}
		s.logf("code: wrote %s", filepath.ToSlash(filePath))
		return nil
	})
	return starlark.None, nil
}

func (s *scriptExecutor) logf(format string, args ...any) {
	s.prints = append(s.prints, fmt.Sprintf(format, args...))
}

func (s *scriptExecutor) readText(filePath string) (string, error) {
	abs, err := s.resolveReadPath(filePath)
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		return "", err
	}
	decoded, err := tool.DecodeTextBytes(data)
	if err != nil {
		return "", err
	}
	return decoded.Text, nil
}

func (s *scriptExecutor) resolveReadPath(raw string) (string, error) {
	root := strings.TrimSpace(s.projectRoot())
	if root == "" {
		return "", fmt.Errorf("project root is not configured")
	}
	target := raw
	if !filepath.IsAbs(target) {
		target = filepath.Join(root, filepath.FromSlash(raw))
	}
	target, err := filepath.Abs(target)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return "", err
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path escapes project root: %s", raw)
	}
	return target, nil
}

func (s *scriptExecutor) resolveWritePath(raw string) (string, error) {
	target, err := s.resolveReadPath(raw)
	if err != nil {
		return "", err
	}
	if s.engine == nil || s.engine.rt == nil {
		return "", fmt.Errorf("runtime is not configured")
	}
	taskState, ok := s.engine.rt.TaskByID(s.inv.TaskID)
	if !ok {
		return "", fmt.Errorf("unknown task %d", s.inv.TaskID)
	}
	displayPath := workspaceRelativePath(s.projectRoot(), target)
	if taskState.Scope.Perms != task.ScopeRW {
		return "", fmt.Errorf("write access denied by scope: %s", displayPath)
	}
	if blockedRoot, blocked := blockedVCSRoot(target, s.projectRoot()); blocked && !scopeExplicitlyAllowsVCS(target, s.projectRoot(), taskState.Scope.Paths) {
		return "", fmt.Errorf("write access denied by scope: %s is under VCS directory %s", displayPath, blockedRoot)
	}
	if !pathWithinScope(target, s.projectRoot(), taskState.Scope.Paths) {
		return "", fmt.Errorf("target path outside current scope: %s", displayPath)
	}
	return target, nil
}

func (s *scriptExecutor) glob(pattern string) ([]string, error) {
	root := filepath.Clean(s.projectRoot())
	if strings.Contains(pattern, "**") {
		return s.globDoublestar(root, pattern)
	}
	absPattern, err := s.resolveReadPath(pattern)
	if err != nil {
		return nil, err
	}
	matches, err := filepath.Glob(absPattern)
	if err != nil {
		return nil, err
	}
	return relativeSorted(root, matches), nil
}

func (s *scriptExecutor) globDoublestar(root, pattern string) ([]string, error) {
	re, err := doublestarPatternToRegexp(filepath.ToSlash(filepath.Clean(pattern)))
	if err != nil {
		return nil, err
	}
	var matches []string
	err = filepath.WalkDir(root, func(current string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(root, current)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if rel == "." {
			return nil
		}
		if re.MatchString(rel) {
			matches = append(matches, rel)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(matches)
	return matches, nil
}

func relativeSorted(root string, paths []string) []string {
	out := make([]string, 0, len(paths))
	for _, item := range paths {
		rel, err := filepath.Rel(root, item)
		if err != nil {
			continue
		}
		out = append(out, filepath.ToSlash(rel))
	}
	sort.Strings(out)
	return out
}

var blockedVCSDirNames = map[string]struct{}{
	".git": {},
	".hg":  {},
	".svn": {},
	".bzr": {},
}

func pathWithinScope(target, projectRoot string, scopePaths []string) bool {
	if len(scopePaths) == 0 {
		return false
	}
	for _, raw := range scopePaths {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		root := raw
		if !filepath.IsAbs(root) {
			root = filepath.Join(projectRoot, filepath.FromSlash(raw))
		}
		root, err := filepath.Abs(root)
		if err != nil {
			continue
		}
		rel, err := filepath.Rel(root, target)
		if err != nil {
			continue
		}
		if rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))) {
			return true
		}
	}
	return false
}

func workspaceRelativePath(projectRoot, target string) string {
	root := strings.TrimSpace(projectRoot)
	if root == "" {
		return filepath.ToSlash(filepath.Clean(target))
	}
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return filepath.ToSlash(filepath.Clean(target))
	}
	return filepath.ToSlash(filepath.Clean(rel))
}

func blockedVCSRoot(target, projectRoot string) (string, bool) {
	rel := workspaceRelativePath(projectRoot, target)
	parts := strings.Split(rel, "/")
	if len(parts) == 0 {
		return "", false
	}
	prefix := make([]string, 0, len(parts))
	for _, part := range parts {
		if part == "." || part == "" {
			continue
		}
		prefix = append(prefix, part)
		if _, ok := blockedVCSDirNames[part]; ok {
			return strings.Join(prefix, "/"), true
		}
	}
	return "", false
}

func scopeExplicitlyAllowsVCS(target, projectRoot string, scopePaths []string) bool {
	for _, raw := range scopePaths {
		root := strings.TrimSpace(raw)
		if root == "" {
			continue
		}
		if !filepath.IsAbs(root) {
			root = filepath.Join(projectRoot, filepath.FromSlash(root))
		}
		root, err := filepath.Abs(root)
		if err != nil {
			continue
		}
		if !pathWithinScope(target, projectRoot, []string{root}) {
			continue
		}
		if _, blocked := blockedVCSRoot(root, projectRoot); blocked {
			return true
		}
	}
	return false
}

func doublestarPatternToRegexp(pattern string) (*regexp.Regexp, error) {
	var b strings.Builder
	b.WriteString("^")
	for i := 0; i < len(pattern); i++ {
		ch := pattern[i]
		if ch == '*' {
			if i+1 < len(pattern) && pattern[i+1] == '*' {
				b.WriteString(".*")
				i++
				continue
			}
			b.WriteString("[^/]*")
			continue
		}
		if ch == '?' {
			b.WriteString("[^/]")
			continue
		}
		b.WriteString(regexp.QuoteMeta(string(ch)))
	}
	b.WriteString("$")
	return regexp.Compile(b.String())
}

func starlarkValueToStrings(v starlark.Value) ([]string, error) {
	if v == nil || v == starlark.None {
		return nil, nil
	}
	iterable, ok := v.(starlark.Iterable)
	if !ok {
		return nil, fmt.Errorf("expected list or tuple")
	}
	it := starlark.Iterate(v)
	defer it.Done()
	var item starlark.Value
	var out []string
	for it.Next(&item) {
		text, ok := starlark.AsString(item)
		if !ok {
			return nil, fmt.Errorf("expected string entries")
		}
		out = append(out, text)
	}
	_ = iterable
	return out, nil
}

func starlarkValueToTaskIDs(v starlark.Value) ([]uint64, error) {
	if v == nil || v == starlark.None {
		return nil, nil
	}
	it := starlark.Iterate(v)
	if it == nil {
		return nil, fmt.Errorf("expected iterable task ids")
	}
	defer it.Done()
	var out []uint64
	var item starlark.Value
	for it.Next(&item) {
		var id uint64
		if err := starlark.AsInt(item, &id); err != nil {
			return nil, fmt.Errorf("expected integer task id")
		}
		out = append(out, id)
	}
	return out, nil
}

func starlarkValueToOptionalBool(v starlark.Value) (*bool, error) {
	if v == nil || v == starlark.None {
		return nil, nil
	}
	b, ok := v.(starlark.Bool)
	if !ok {
		return nil, fmt.Errorf("expected bool")
	}
	value := bool(b)
	return &value, nil
}

func starlarkValueToScope(v starlark.Value) (any, error) {
	if v == nil || v == starlark.None {
		return nil, nil
	}
	dict, ok := v.(*starlark.Dict)
	if !ok {
		return nil, fmt.Errorf("expected dict")
	}
	scope := map[string]any{}
	for _, key := range []string{"paths", "perms", "network"} {
		value, found, err := dict.Get(starlark.String(key))
		if err != nil || !found {
			continue
		}
		switch key {
		case "paths":
			paths, err := starlarkValueToStrings(value)
			if err != nil {
				return nil, fmt.Errorf("scope.paths: %w", err)
			}
			scope["paths"] = paths
		case "perms":
			text, ok := starlark.AsString(value)
			if !ok {
				return nil, fmt.Errorf("scope.perms: expected string")
			}
			scope["perms"] = text
		case "network":
			text, ok := starlark.AsString(value)
			if !ok {
				return nil, fmt.Errorf("scope.network: expected string")
			}
			scope["network"] = text
		}
	}
	return scope, nil
}
