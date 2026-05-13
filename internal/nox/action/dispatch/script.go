package dispatch

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/nox/internal/nox/action/protocol"
	"github.com/nox/internal/nox/action/tool"
	"github.com/nox/internal/nox/agent"
	"github.com/nox/internal/nox/content"
	"github.com/nox/internal/nox/event"
	starlarkjson "go.starlark.net/lib/json"
	starlarkmath "go.starlark.net/lib/math"
	"go.starlark.net/resolve"
	"go.starlark.net/starlark"
	"go.starlark.net/starlarkstruct"
	"go.starlark.net/syntax"
)

const (
	starlarkRegexMaxPatternLen = 512
	starlarkMaxExecutionSteps  = 10_000_000

	starlarkQuotaEdit    = 8
	starlarkQuotaSession = 6
	starlarkQuotaDurable = 8
	starlarkQuotaDanger  = 4
	starlarkQuotaControl = 4

	starlarkFSListMaxEntries               = 200
	starlarkFSReadMaxLines                 = 2000
	starlarkFSSearchMaxMatchedFiles        = 100
	starlarkFSSearchMaxFileSizeBytes int64 = 1 << 20
)

type scriptExecutor struct {
	engine       *DefaultEngine
	inv          protocol.Invocation
	ctx          context.Context
	logs         []scriptLogEntry
	parts        []content.Part
	methodCounts map[string]int
	plan         scriptPlanState
	permissions  *agent.PermissionGroups
}

type scriptLogEntry struct {
	Text      string `json:"text,omitempty"`
	Profile   string `json:"profile,omitempty"`
	HeadChars int    `json:"head_chars,omitempty"`
	TailChars int    `json:"tail_chars,omitempty"`
	DelayDrop bool   `json:"delay_drop,omitempty"`
}

var starlarkFSIgnoredDirNames = map[string]struct{}{
	".git":         {},
	".hg":          {},
	".svn":         {},
	".bzr":         {},
	"node_modules": {},
	"vendor":       {},
	"dist":         {},
	"build":        {},
	"target":       {},
	".next":        {},
	".cache":       {},
}

func (e *DefaultEngine) executeScript(ctx context.Context, inv protocol.Invocation) error {
	if inv.Action.Script == nil || strings.TrimSpace(inv.Action.Script.Source) == "" {
		inv.EmitFailed(ctx, inv.ActionID, "starlark", "script.source is required")
		inv.EmitEnd(ctx, inv.ActionID, "starlark", "error", true)
		return nil
	}

	inv.EmitStart(ctx, inv.ActionID, "starlark")
	exec := &scriptExecutor{
		engine:       e,
		inv:          inv,
		ctx:          ctx,
		methodCounts: make(map[string]int),
		plan:         planStateFromScriptPayload(inv.Action.Script.Plan),
		permissions:  permissionGroupsForInvocation(inv),
	}
	if err := exec.run(ctx, inv.Action.Script.Source); err != nil {
		summary := exec.failureText(inv.Action.Script.Source, err)
		display := strings.TrimSpace(exec.logsDisplay())
		output := exec.outputMap()
		if plan := exec.plan.outputMap(); len(plan) > 0 {
			output["plan"] = plan
		}
		payload := event.ActionProgressPayload{
			Kind:          string(inv.Action.Kind),
			ActionID:      inv.ActionID,
			Name:          "starlark",
			Status:        string(tool.StatusErrored),
			Summary:       summary,
			RenderKey:     protocol.FormatActionIDKey(inv.ActionID),
			Display:       display,
			Output:        output,
			ExecutionMode: string(inv.Spec.ExecutionMode),
			Visibility:    string(inv.Spec.Visibility),
			ClosePolicy:   string(inv.Spec.ClosePolicy),
		}
		_, _ = inv.Events.Emit(ctx, event.TypeActionProgress, "runtime", &inv.SessionID, &inv.AgentID, payload)
		inv.Events.DeliverAgent(inv.AgentID, event.Event{Type: event.TypeActionProgress, Payload: event.MustMarshalPayload(payload)})
		inv.EmitEnd(ctx, inv.ActionID, "starlark", "error", true)
		return nil
	}

	summary := "starlark script completed"
	switch {
	case len(exec.logs) > 0 && len(exec.nonTextParts()) > 0:
		summary = fmt.Sprintf("starlark script completed with %d log line(s) and %d attached artifact(s)", len(exec.logs), len(exec.nonTextParts()))
	case len(exec.logs) > 0:
		summary = fmt.Sprintf("starlark script completed with %d log line(s)", len(exec.logs))
	case len(exec.nonTextParts()) > 0:
		summary = fmt.Sprintf("starlark script completed with %d attached artifact(s)", len(exec.nonTextParts()))
	}
	display := strings.TrimSpace(exec.logsDisplay())
	output := exec.outputMap()
	if plan := exec.plan.outputMap(); len(plan) > 0 {
		output["plan"] = plan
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
	_, _ = inv.Events.Emit(ctx, event.TypeActionProgress, "runtime", &inv.SessionID, &inv.AgentID, payload)
	inv.Events.DeliverAgent(inv.AgentID, event.Event{Type: event.TypeActionProgress, Payload: event.MustMarshalPayload(payload)})
	inv.EmitEnd(ctx, inv.ActionID, "starlark", "ok", true)
	return nil
}

func (s *scriptExecutor) run(ctx context.Context, source string) error {
	thread := &starlark.Thread{
		Name: "nox-starlark",
		Print: func(_ *starlark.Thread, msg string) {
			s.appendPrintedLog(msg)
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
	_, err := starlark.ExecFileOptions(&syntax.FileOptions{
		While:           true,
		TopLevelControl: false,
		GlobalReassign:  false,
		Recursion:       false,
	}, thread, "agent.star", wrapScriptAsFunction(source), s.predeclared())
	if err != nil {
		return err
	}
	return nil
}

func starlarkQuotaGroupForMethod(name string) string {
	switch strings.TrimSpace(name) {
	case "code.apply_patch", "code.transcode":
		return "edit"
	case "session.add_child", "session.delete":
		return "session_graph"
	case "durable.spoken_language", "durable.set_objective", "durable.add_assumption", "durable.validate_assumption", "durable.invalidate_assumption", "durable.accept_decision", "durable.reject_decision", "durable.retract_decision", "durable.add_thread", "durable.resolve_thread", "durable.drop_thread":
		return "durable_memory"
	case "web.search", "web.fetch":
		return "dangerous"
	case "term.run", "term.write", "term.exec":
		return "dangerous"
	case "control.say", "control.stop", "control.interrupt":
		return "control"
	default:
		return ""
	}
}

func starlarkQuotaLimitForGroup(name string) int {
	switch strings.TrimSpace(name) {
	case "edit":
		return starlarkQuotaEdit
	case "session_graph":
		return starlarkQuotaSession
	case "durable_memory":
		return starlarkQuotaDurable
	case "dangerous":
		return starlarkQuotaDanger
	case "control":
		return starlarkQuotaControl
	default:
		return 0
	}
}

func starlarkMethodQuota(name string) int {
	return starlarkQuotaLimitForGroup(starlarkQuotaGroupForMethod(name))
}

func starlarkPermissionGroupForMethod(name string) agent.PermissionGroup {
	switch strings.TrimSpace(name) {
	case "fs.find", "fs.stat", "fs.grep", "fs.read", "fs.match_context", "fs.exists":
		return agent.PermissionGroupFS
	case "matcher.exact", "matcher.begin_with", "matcher.end_with", "matcher.contains", "matcher.regex", "matcher.matches", "matcher.replace":
		return agent.PermissionGroupMatcher
	case "plan.create", "plan.update":
		return agent.PermissionGroupPlan
	case "asset.import_image", "asset.import_pdf", "asset.list", "asset.remove":
		return agent.PermissionGroupFS
	case "log.print", "log.short", "log.medium", "log.long", "log.error", "log.attach":
		return agent.PermissionGroupLog
	case "quota.limit", "quota.used", "quota.remaining", "quota.methods", "quota.groups":
		return agent.PermissionGroupQuota
	case "code.apply_patch", "code.move", "code.transcode":
		return agent.PermissionGroupCode
	case "web.search", "web.fetch":
		return agent.PermissionGroupWeb
	case "session.add_child", "session.delete":
		return agent.PermissionGroupSession
	case "durable.spoken_language", "durable.set_objective", "durable.add_assumption", "durable.validate_assumption", "durable.invalidate_assumption", "durable.accept_decision", "durable.reject_decision", "durable.retract_decision", "durable.add_thread", "durable.resolve_thread", "durable.drop_thread":
		return agent.PermissionGroupDurable
	case "term.run", "term.exec", "term.write", "term.wait", "term.tail", "term.status", "term.cancel":
		return agent.PermissionGroupTerm
	case "control.say", "control.stop", "control.interrupt":
		return agent.PermissionGroupControl
	default:
		return ""
	}
}

func permissionGroupsForInvocation(inv protocol.Invocation) *agent.PermissionGroups {
	groups := agent.NewPermissionGroupsWorker()
	groups.Deny(agent.PermissionGroupFS)
	groups.Deny(agent.PermissionGroupCode)
	groups.Deny(agent.PermissionGroupTerm)
	groups.Allow(agent.PermissionGroupMatcher)
	groups.Allow(agent.PermissionGroupPlan)
	groups.Allow(agent.PermissionGroupLog)
	groups.Allow(agent.PermissionGroupQuota)
	groups.Allow(agent.PermissionGroupDurable)
	groups.Allow(agent.PermissionGroupSession)
	groups.Allow(agent.PermissionGroupControl)
	groups.Allow(agent.PermissionGroupFS)
	groups.Allow(agent.PermissionGroupCode)
	groups.Allow(agent.PermissionGroupWeb)
	groups.Allow(agent.PermissionGroupTerm)
	return groups
}

func (s *scriptExecutor) requireMethodPermission(name string) error {
	group := starlarkPermissionGroupForMethod(name)
	if strings.TrimSpace(string(group)) == "" {
		return nil
	}
	if s.permissions == nil || !s.permissions.Allows(group) {
		return fmt.Errorf("%s: permission group %s is not allowed", name, group)
	}
	return nil
}

func (s *scriptExecutor) consumeMethodQuota(name string) error {
	if err := s.requireMethodPermission(name); err != nil {
		return err
	}
	group := starlarkQuotaGroupForMethod(name)
	limit := starlarkQuotaLimitForGroup(group)
	if limit <= 0 {
		return nil
	}
	next := s.methodCounts[group] + 1
	if next > limit {
		return fmt.Errorf("%s: quota exceeded for %s (%d call(s) per script)", name, group, limit)
	}
	s.methodCounts[group] = next
	return nil
}

func allowedStarlarkLoadModule(module string) (starlark.StringDict, error) {
	switch strings.TrimSpace(module) {
	case "math":
		return starlarkModuleLoadDict("math", starlarkmath.Module), nil
	case "json":
		return starlarkModuleLoadDict("json", starlarkjson.Module), nil
	default:
		return nil, fmt.Errorf("load(%q) is not allowed; only math and json may be loaded, and both are already available by default", module)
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
	prelude, body := splitStarlarkPreludeAndBody(source)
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

func splitStarlarkPreludeAndBody(source string) (prelude, body []string) {
	source = strings.ReplaceAll(source, "\r\n", "\n")
	lines := strings.Split(source, "\n")
	prelude = make([]string, 0, len(lines))
	body = make([]string, 0, len(lines))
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
	return prelude, body
}

type wrappedScriptLayout struct {
	preludeLines   int
	bodyIndentUsed []bool
	sourceLines    []string
}

func analyzeWrappedScriptLayout(source string) wrappedScriptLayout {
	prelude, body := splitStarlarkPreludeAndBody(source)
	layout := wrappedScriptLayout{
		preludeLines:   len(prelude),
		bodyIndentUsed: make([]bool, len(body)),
		sourceLines:    strings.Split(strings.ReplaceAll(source, "\r\n", "\n"), "\n"),
	}
	inMultiline := ""
	for i, line := range body {
		layout.bodyIndentUsed[i] = inMultiline == ""
		inMultiline = scanStarlarkMultilineQuoteState(line, inMultiline)
	}
	return layout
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

func (s *scriptExecutor) failureText(source string, err error) string {
	if text := formatStarlarkCompileError(source, err); text != "" {
		return text
	}
	if text := formatStarlarkRuntimeError(source, err); text != "" {
		return text
	}
	return "error: " + strings.TrimSpace(err.Error())
}

func formatStarlarkCompileError(source string, err error) string {
	layout := analyzeWrappedScriptLayout(source)

	var syntaxErr syntax.Error
	if errors.As(err, &syntaxErr) {
		return "compile error: " + formatStarlarkPositionMessage(layout, syntaxErr.Pos, syntaxErr.Msg)
	}

	var resolveErrs resolve.ErrorList
	if errors.As(err, &resolveErrs) {
		lines := make([]string, 0, len(resolveErrs))
		for _, item := range resolveErrs {
			lines = append(lines, formatStarlarkPositionMessage(layout, item.Pos, item.Msg))
		}
		return joinStarlarkCompileErrors(lines)
	}

	var resolveErr resolve.Error
	if errors.As(err, &resolveErr) {
		return "compile error: " + formatStarlarkPositionMessage(layout, resolveErr.Pos, resolveErr.Msg)
	}

	return ""
}

func formatStarlarkRuntimeError(source string, err error) string {
	var evalErr *starlark.EvalError
	if !errors.As(err, &evalErr) || evalErr == nil {
		return ""
	}
	layout := analyzeWrappedScriptLayout(source)
	posText := ""
	sourceText := ""
	for i := len(evalErr.CallStack) - 1; i >= 0; i-- {
		pos := layout.originalPosition(evalErr.CallStack[i].Pos)
		if !pos.IsValid() || pos.Filename() == "<builtin>" {
			continue
		}
		posText = pos.String()
		sourceText = layout.sourceLineWindow(pos.Line)
		break
	}
	msg := strings.TrimSpace(evalErr.Msg)
	if posText == "" {
		return ""
	}
	return formatStarlarkErrorWindow("error", posText, msg, sourceText)
}

func joinStarlarkCompileErrors(lines []string) string {
	filtered := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line != "" {
			filtered = append(filtered, line)
		}
	}
	switch len(filtered) {
	case 0:
		return "compile error"
	case 1:
		return "compile error: " + filtered[0]
	default:
		return "compile error:\n" + strings.Join(filtered, "\n")
	}
}

func formatStarlarkPositionMessage(layout wrappedScriptLayout, pos syntax.Position, msg string) string {
	msg = strings.TrimSpace(msg)
	if !pos.IsValid() {
		return msg
	}
	pos = layout.originalPosition(pos)
	return formatStarlarkErrorWindow("", pos.String(), msg, layout.sourceLineWindow(pos.Line))
}

func formatStarlarkErrorWindow(prefix, posText, msg, sourceText string) string {
	header := strings.TrimSpace(strings.TrimSpace(posText) + ": " + strings.TrimSpace(msg))
	if strings.TrimSpace(prefix) != "" {
		header = strings.TrimSpace(prefix) + ": " + header
	}
	sourceText = strings.TrimSpace(sourceText)
	if sourceText == "" {
		return header
	}
	return header + "\n" + sourceText
}

func (l wrappedScriptLayout) originalPosition(pos syntax.Position) syntax.Position {
	if !pos.IsValid() {
		return pos
	}
	bodyStartLine := l.preludeLines + 2
	bodyIdx := int(pos.Line) - bodyStartLine
	if bodyIdx < 0 || bodyIdx >= len(l.bodyIndentUsed) {
		return pos
	}
	filename := pos.Filename()
	line := pos.Line - 1
	col := pos.Col
	if l.bodyIndentUsed[bodyIdx] && col > 4 {
		col -= 4
	}
	return syntax.MakePosition(&filename, line, col)
}

func (l wrappedScriptLayout) sourceLineWindow(line int32) string {
	if line <= 0 {
		return ""
	}
	idx := int(line - 1)
	if idx < 0 || idx >= len(l.sourceLines) {
		return ""
	}
	return fmt.Sprintf("line %d: %s", line, l.sourceLines[idx])
}

func (s *scriptExecutor) predeclared() starlark.StringDict {
	out := starlark.StringDict{
		"math": starlarkmath.Module,
		"json": starlarkjson.Module,
	}
	if s.permissions == nil || s.permissions.Allows(agent.PermissionGroupFS) {
		out["fs"] = &starlarkstruct.Module{Name: "fs", Members: s.fsModule()}
		out["asset"] = &starlarkstruct.Module{Name: "asset", Members: s.assetModule()}
	}
	if s.permissions == nil || s.permissions.Allows(agent.PermissionGroupMatcher) {
		out["matcher"] = &starlarkstruct.Module{Name: "matcher", Members: s.matchModule()}
	}
	if s.permissions == nil || s.permissions.Allows(agent.PermissionGroupPlan) {
		out["plan"] = &starlarkstruct.Module{Name: "plan", Members: s.planModule()}
	}
	if s.permissions == nil || s.permissions.Allows(agent.PermissionGroupLog) {
		out["log"] = &starlarkstruct.Module{Name: "log", Members: s.logModule()}
	}
	if s.permissions == nil || s.permissions.Allows(agent.PermissionGroupQuota) {
		out["quota"] = &starlarkstruct.Module{Name: "quota", Members: s.quotaModule()}
	}
	if s.permissions == nil || s.permissions.Allows(agent.PermissionGroupCode) {
		out["code"] = &starlarkstruct.Module{Name: "code", Members: s.codeModule()}
	}
	if s.permissions == nil || s.permissions.Allows(agent.PermissionGroupWeb) {
		out["web"] = &starlarkstruct.Module{Name: "web", Members: s.webModule()}
	}
	if s.permissions == nil || s.permissions.Allows(agent.PermissionGroupSession) {
		out["session"] = &starlarkstruct.Module{Name: "session", Members: s.sessionModule()}
	}
	if s.permissions == nil || s.permissions.Allows(agent.PermissionGroupDurable) {
		out["durable"] = &starlarkstruct.Module{Name: "durable", Members: s.durableModule()}
	}
	if s.permissions == nil || s.permissions.Allows(agent.PermissionGroupTerm) {
		out["term"] = &starlarkstruct.Module{Name: "term", Members: s.termModule()}
	}
	if s.permissions == nil || s.permissions.Allows(agent.PermissionGroupControl) {
		out["control"] = &starlarkstruct.Module{Name: "control", Members: s.controlModule()}
	}
	return out
}

func (s *scriptExecutor) appendLog(text, profile string) {
	defaultProfile, headChars, tailChars, delayDrop := scriptLogDefaults(profile)
	if defaultProfile == "" {
		defaultProfile = "medium"
	}
	s.appendLogWithHints(text, defaultProfile, headChars, tailChars, delayDrop)
}

func (s *scriptExecutor) appendPrintedLog(text string) {
	profile, headChars, tailChars, delayDrop := scriptLogDefaults("print")
	s.appendLogWithHints(text, profile, headChars, tailChars, delayDrop)
}

func (s *scriptExecutor) appendLogWithHints(text, profile string, headChars, tailChars int, delayDrop bool) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	profile = strings.ToLower(strings.TrimSpace(profile))
	switch profile {
	case "short", "long", "error":
	default:
		profile = "medium"
	}
	if headChars < 0 {
		headChars = 0
	}
	if tailChars < 0 {
		tailChars = 0
	}
	s.logs = append(s.logs, scriptLogEntry{
		Text:      text,
		Profile:   profile,
		HeadChars: headChars,
		TailChars: tailChars,
		DelayDrop: delayDrop,
	})
}

func (s *scriptExecutor) logsDisplay() string {
	if len(s.logs) == 0 {
		return ""
	}
	lines := make([]string, 0, len(s.logs))
	for _, item := range s.logs {
		text := strings.TrimSpace(item.Text)
		if text != "" {
			lines = append(lines, text)
		}
	}
	return strings.Join(lines, "\n")
}

func (s *scriptExecutor) logsOutput() []map[string]any {
	if len(s.logs) == 0 {
		return nil
	}
	out := make([]map[string]any, 0, len(s.logs))
	for _, item := range s.logs {
		text := strings.TrimSpace(item.Text)
		if text == "" {
			continue
		}
		out = append(out, map[string]any{
			"text":       text,
			"profile":    strings.TrimSpace(item.Profile),
			"head_chars": item.HeadChars,
			"tail_chars": item.TailChars,
			"delay_drop": item.DelayDrop,
		})
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func (s *scriptExecutor) fsModule() starlark.StringDict {
	return starlark.StringDict{
		"find":          starlark.NewBuiltin("fs.find", s.builtinFSFind),
		"stat":          starlark.NewBuiltin("fs.stat", s.builtinFSStat),
		"grep":          starlark.NewBuiltin("fs.grep", s.builtinFSGrep),
		"read":          starlark.NewBuiltin("fs.read", s.builtinFSRead),
		"match_context": starlark.NewBuiltin("fs.match_context", s.builtinFSMatchContext),
		"exists":        starlark.NewBuiltin("fs.exists", s.builtinFSExists),
	}
}

func (s *scriptExecutor) matchModule() starlark.StringDict {
	return starlark.StringDict{
		"exact":      starlark.NewBuiltin("matcher.exact", s.builtinMatchExact),
		"begin_with": starlark.NewBuiltin("matcher.begin_with", s.builtinMatchBeginWith),
		"end_with":   starlark.NewBuiltin("matcher.end_with", s.builtinMatchEndWith),
		"contains":   starlark.NewBuiltin("matcher.contains", s.builtinMatchContains),
		"regex":      starlark.NewBuiltin("matcher.regex", s.builtinMatchRegex),
		"matches":    starlark.NewBuiltin("matcher.matches", s.builtinMatcherMatches),
		"replace":    starlark.NewBuiltin("matcher.replace", s.builtinMatcherReplace),
	}
}

func (s *scriptExecutor) quotaModule() starlark.StringDict {
	return starlark.StringDict{
		"limit":     starlark.NewBuiltin("quota.limit", s.builtinQuotaLimit),
		"used":      starlark.NewBuiltin("quota.used", s.builtinQuotaUsed),
		"remaining": starlark.NewBuiltin("quota.remaining", s.builtinQuotaRemaining),
		"methods":   starlark.NewBuiltin("quota.methods", s.builtinQuotaMethods),
		"groups":    starlark.NewBuiltin("quota.groups", s.builtinQuotaGroups),
	}
}

func (s *scriptExecutor) planModule() starlark.StringDict {
	return starlark.StringDict{
		"create": starlark.NewBuiltin("plan.create", s.builtinPlanCreate),
		"update": starlark.NewBuiltin("plan.update", s.builtinPlanUpdate),
	}
}

func (s *scriptExecutor) codeModule() starlark.StringDict {
	return starlark.StringDict{
		"apply_patch": starlark.NewBuiltin("code.apply_patch", s.builtinCodeApplyPatch),
		"move":        starlark.NewBuiltin("code.move", s.builtinCodeMove),
		"transcode":   starlark.NewBuiltin("code.transcode", s.builtinCodeTranscode),
	}
}

func (s *scriptExecutor) webModule() starlark.StringDict {
	return starlark.StringDict{
		"search": starlark.NewBuiltin("web.search", s.builtinWebSearch),
		"fetch":  starlark.NewBuiltin("web.fetch", s.builtinWebFetch),
	}
}

func (s *scriptExecutor) sessionModule() starlark.StringDict {
	return starlark.StringDict{
		"add_child": starlark.NewBuiltin("session.add_child", s.builtinSessionAddChild),
		"delete":    starlark.NewBuiltin("session.delete", s.builtinSessionDelete),
	}
}

func (s *scriptExecutor) durableModule() starlark.StringDict {
	return starlark.StringDict{
		"spoken_language":       starlark.NewBuiltin("durable.spoken_language", s.builtinDurableSpokenLanguage),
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
		"run":    starlark.NewBuiltin("term.run", s.builtinTermRun),
		"exec":   starlark.NewBuiltin("term.exec", s.builtinTermExec),
		"write":  starlark.NewBuiltin("term.write", s.builtinTermWrite),
		"wait":   starlark.NewBuiltin("term.wait", s.builtinTermAwait),
		"tail":   starlark.NewBuiltin("term.tail", s.builtinTermTail),
		"status": starlark.NewBuiltin("term.status", s.builtinTermStatus),
		"cancel": starlark.NewBuiltin("term.cancel", s.builtinTermCancel),
	}
}

func (s *scriptExecutor) controlModule() starlark.StringDict {
	return starlark.StringDict{
		"say":       starlark.NewBuiltin("control.say", s.builtinControlSay),
		"stop":      starlark.NewBuiltin("control.stop", s.builtinControlStop),
		"interrupt": starlark.NewBuiltin("control.interrupt", s.builtinControlInterrupt),
	}
}

func (s *scriptExecutor) workspaceRoot() string {
	if s.engine == nil || s.engine.rt == nil {
		return ""
	}
	return s.engine.rt.WorkspaceRoot()
}
