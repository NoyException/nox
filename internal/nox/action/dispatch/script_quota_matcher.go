package dispatch

import (
	"fmt"
	"regexp"
	"strings"

	"go.starlark.net/starlark"
)

func starlarkQuotaMethodNames() []string {
	return []string{
		"fs.find", "fs.stat", "fs.grep", "fs.read", "fs.match_context", "fs.exists",
		"asset.import_image", "asset.import_pdf", "asset.list", "asset.remove",
		"log.attach",
		"code.apply_patch", "code.move", "code.transcode",
		"web.search", "web.fetch",
		"session.add_child", "session.delete",
		"durable.spoken_language", "durable.set_objective", "durable.add_assumption", "durable.validate_assumption", "durable.invalidate_assumption", "durable.accept_decision", "durable.reject_decision", "durable.retract_decision", "durable.add_thread", "durable.resolve_thread", "durable.drop_thread",
		"term.run", "term.exec", "term.write", "term.wait", "term.tail", "term.status", "term.cancel",
		"control.say", "control.stop", "control.interrupt",
	}
}

func starlarkQuotaGroupNames() []string {
	return []string{
		"edit",
		"session_graph",
		"durable_memory",
		"dangerous",
		"control",
	}
}

func (s *scriptExecutor) resolveQuotaQueryName(name string) (query string, group string, err error) {
	name = strings.TrimSpace(name)
	for _, item := range starlarkQuotaMethodNames() {
		if name == item {
			return name, starlarkQuotaGroupForMethod(name), nil
		}
	}
	for _, item := range starlarkQuotaGroupNames() {
		if name == item {
			return name, name, nil
		}
	}
	return "", "", fmt.Errorf("unknown quota name %q", name)
}

func (s *scriptExecutor) quotaLimitValue(name string) starlark.Value {
	_, group, err := s.resolveQuotaQueryName(name)
	if err != nil {
		return starlark.None
	}
	limit := starlarkQuotaLimitForGroup(group)
	if limit <= 0 {
		return starlark.None
	}
	return starlark.MakeInt(limit)
}

func (s *scriptExecutor) quotaUsedValue(name string) starlark.Value {
	_, group, err := s.resolveQuotaQueryName(name)
	if err != nil {
		return starlark.MakeInt(0)
	}
	return starlark.MakeInt(s.methodCounts[group])
}

func (s *scriptExecutor) quotaRemainingValue(name string) starlark.Value {
	_, group, err := s.resolveQuotaQueryName(name)
	if err != nil {
		return starlark.None
	}
	limit := starlarkQuotaLimitForGroup(group)
	if limit <= 0 {
		return starlark.None
	}
	return starlark.MakeInt(limit - s.methodCounts[group])
}

func (s *scriptExecutor) unpackQuotaName(fnName string, args starlark.Tuple, kwargs []starlark.Tuple) (string, error) {
	var name string
	if err := starlark.UnpackArgs(fnName, args, kwargs, "name", &name); err != nil {
		return "", err
	}
	name = strings.TrimSpace(name)
	if _, _, err := s.resolveQuotaQueryName(name); err != nil {
		return "", fmt.Errorf("%s: %w", fnName, err)
	}
	return name, nil
}

func (s *scriptExecutor) builtinQuotaLimit(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	name, err := s.unpackQuotaName("quota.limit", args, kwargs)
	if err != nil {
		return nil, err
	}
	return s.quotaLimitValue(name), nil
}

func (s *scriptExecutor) builtinQuotaUsed(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	name, err := s.unpackQuotaName("quota.used", args, kwargs)
	if err != nil {
		return nil, err
	}
	return s.quotaUsedValue(name), nil
}

func (s *scriptExecutor) builtinQuotaRemaining(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	name, err := s.unpackQuotaName("quota.remaining", args, kwargs)
	if err != nil {
		return nil, err
	}
	return s.quotaRemainingValue(name), nil
}

func (s *scriptExecutor) builtinQuotaMethods(_ *starlark.Thread, _ *starlark.Builtin, _ starlark.Tuple, _ []starlark.Tuple) (starlark.Value, error) {
	values := make([]starlark.Value, 0, len(starlarkQuotaMethodNames()))
	for _, name := range starlarkQuotaMethodNames() {
		values = append(values, starlark.String(name))
	}
	return starlark.NewList(values), nil
}

func (s *scriptExecutor) builtinQuotaGroups(_ *starlark.Thread, _ *starlark.Builtin, _ starlark.Tuple, _ []starlark.Tuple) (starlark.Value, error) {
	values := make([]starlark.Value, 0, len(starlarkQuotaGroupNames()))
	for _, name := range starlarkQuotaGroupNames() {
		values = append(values, starlark.String(name))
	}
	return starlark.NewList(values), nil
}

type starlarkStringMatcher struct {
	kind  string
	value string
	regex *regexp.Regexp
}

func newStarlarkStringMatcher(kind, value string) (*starlarkStringMatcher, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil, fmt.Errorf("value is required")
	}
	matcher := &starlarkStringMatcher{kind: kind, value: value}
	switch kind {
	case "exact", "begin_with", "end_with", "contains":
		return matcher, nil
	case "regex":
		compiled, err := compileStarlarkRegex(value)
		if err != nil {
			return nil, err
		}
		matcher.regex = compiled
		return matcher, nil
	default:
		return nil, fmt.Errorf("unknown matcher kind %q", kind)
	}
}

func (m *starlarkStringMatcher) String() string {
	return fmt.Sprintf("matcher.%s(%q)", m.kind, m.value)
}

func (m *starlarkStringMatcher) Type() string         { return "pattern" }
func (m *starlarkStringMatcher) Freeze()              {}
func (m *starlarkStringMatcher) Truth() starlark.Bool { return starlark.True }
func (m *starlarkStringMatcher) Hash() (uint32, error) {
	return starlark.String(m.kind + "\x00" + m.value).Hash()
}

func (m *starlarkStringMatcher) Match(text string) bool {
	switch m.kind {
	case "exact":
		return text == m.value
	case "begin_with":
		return strings.HasPrefix(text, m.value)
	case "end_with":
		return strings.HasSuffix(text, m.value)
	case "contains":
		return strings.Contains(text, m.value)
	case "regex":
		return m.regex != nil && m.regex.MatchString(text)
	default:
		return false
	}
}

func (m *starlarkStringMatcher) FindSpan(text string) (start int, end int, ok bool) {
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

func (s *scriptExecutor) newMatchValue(fnName, kind string, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var value string
	if err := starlark.UnpackArgs(fnName, args, kwargs, "value", &value); err != nil {
		return nil, err
	}
	return newStarlarkStringMatcher(kind, value)
}

func (s *scriptExecutor) builtinMatchExact(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	return s.newMatchValue("matcher.exact", "exact", args, kwargs)
}

func (s *scriptExecutor) builtinMatchBeginWith(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	return s.newMatchValue("matcher.begin_with", "begin_with", args, kwargs)
}

func (s *scriptExecutor) builtinMatchEndWith(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	return s.newMatchValue("matcher.end_with", "end_with", args, kwargs)
}

func (s *scriptExecutor) builtinMatchContains(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	return s.newMatchValue("matcher.contains", "contains", args, kwargs)
}

func (s *scriptExecutor) builtinMatchRegex(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	return s.newMatchValue("matcher.regex", "regex", args, kwargs)
}

func starlarkMatcherFromValue(v starlark.Value) (*starlarkStringMatcher, error) {
	switch value := v.(type) {
	case *starlarkStringMatcher:
		return value, nil
	default:
		text, ok := starlark.AsString(v)
		if !ok {
			return nil, fmt.Errorf("expected string or pattern")
		}
		return newStarlarkStringMatcher("contains", text)
	}
}

func (s *scriptExecutor) builtinMatcherMatches(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var patternVal starlark.Value
	var text string
	if err := starlark.UnpackArgs("matcher.matches", args, kwargs, "pattern", &patternVal, "text", &text); err != nil {
		return nil, err
	}
	matcher, err := starlarkMatcherFromValue(patternVal)
	if err != nil {
		return nil, fmt.Errorf("matcher.matches: %w", err)
	}
	return starlark.Bool(matcher.Match(text)), nil
}

func starlarkReplaceN(text, old, repl string, count int) string {
	if count == 0 || old == "" {
		return text
	}
	if count < 0 {
		return strings.ReplaceAll(text, old, repl)
	}
	return strings.Replace(text, old, repl, count)
}

func (m *starlarkStringMatcher) Replace(text, repl string, count int) string {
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
		return starlarkReplaceN(text, m.value, repl, count)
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

func (s *scriptExecutor) builtinMatcherReplace(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var patternVal starlark.Value
	var text, repl string
	count := -1
	if err := starlark.UnpackArgs("matcher.replace", args, kwargs, "pattern", &patternVal, "text", &text, "repl", &repl, "count?", &count); err != nil {
		return nil, err
	}
	matcher, err := starlarkMatcherFromValue(patternVal)
	if err != nil {
		return nil, fmt.Errorf("matcher.replace: %w", err)
	}
	return starlark.String(matcher.Replace(text, repl, count)), nil
}
