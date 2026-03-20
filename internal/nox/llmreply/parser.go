package llmreply

import (
	"fmt"
	"strings"
)

const starlarkBeginMarker = "[starlark_begin]"

type LLMReply struct {
	Status Status `json:"status,omitempty"`
	Script string `json:"script,omitempty"`

	ParseErrors []string `json:"parse_errors,omitempty"`
}

func ParseLLMReply(text string) *LLMReply {
	text = normalizeReplyText(text)
	var out LLMReply

	status, rest, err := ExtractStatus(text)
	if err != nil {
		out.ParseErrors = append(out.ParseErrors, fmt.Sprintf("status: %v", err))
		return &out
	}
	out.Status = status

	speech, rest, err := ExtractSpeech(rest)
	if err != nil {
		out.ParseErrors = append(out.ParseErrors, fmt.Sprintf("speak: %v", err))
		return &out
	}
	out.Status.Speech = speech

	script, err := ExtractStarlarkScript(rest)
	if err != nil {
		out.ParseErrors = append(out.ParseErrors, fmt.Sprintf("script: %v", err))
		return &out
	}
	out.Script = script

	if out.Status.State != StateWorking && strings.TrimSpace(out.Script) != "" {
		out.ParseErrors = append(out.ParseErrors, fmt.Sprintf("script: %q replies must not include %s", out.Status.State, starlarkBeginMarker))
	}
	if out.Status.State != StateWorking && strings.TrimSpace(out.Status.Speech) == "" {
		out.ParseErrors = append(out.ParseErrors, fmt.Sprintf("speak: speak is required when state=%q", out.Status.State))
	}

	return &out
}

func ExtractStatus(text string) (Status, string, error) {
	lines := splitReplyLines(text)
	if len(lines) < 2 {
		return Status{}, text, fmt.Errorf("state and summary are required")
	}
	stateText, ok := parseHeaderLine(lines[0], "state")
	if !ok {
		return Status{}, text, fmt.Errorf("missing `state:` line")
	}
	summary, ok := parseHeaderLine(lines[1], "summary")
	if !ok {
		return Status{}, text, fmt.Errorf("missing `summary:` line")
	}
	state, err := ParseStatusState(strings.ToLower(strings.TrimSpace(stateText)))
	if err != nil {
		return Status{}, text, fmt.Errorf("invalid status.state %q", strings.TrimSpace(stateText))
	}
	summary = strings.TrimSpace(summary)
	if summary == "" {
		return Status{}, text, fmt.Errorf("status.summary is required")
	}
	rest := strings.Join(lines[2:], "\n")
	return Status{State: state, Summary: summary}, strings.TrimSpace(rest), nil
}

func ExtractSpeech(text string) (speech string, rest string, err error) {
	lines := splitReplyLines(text)
	if len(lines) == 0 {
		return "", "", nil
	}
	if strings.TrimSpace(lines[0]) == starlarkBeginMarker {
		return "", strings.TrimSpace(strings.Join(lines, "\n")), nil
	}
	speech, ok := parseHeaderLine(lines[0], "speak")
	if !ok {
		return "", text, fmt.Errorf("unexpected line %q; expected `speak:` or %s", strings.TrimSpace(lines[0]), starlarkBeginMarker)
	}
	return strings.TrimSpace(speech), strings.TrimSpace(strings.Join(lines[1:], "\n")), nil
}

func ExtractStarlarkScript(text string) (string, error) {
	text = strings.TrimSpace(normalizeReplyText(text))
	if text == "" {
		return "", nil
	}
	lines := splitReplyLines(text)
	if len(lines) == 0 {
		return "", nil
	}
	if strings.TrimSpace(lines[0]) != starlarkBeginMarker {
		return "", fmt.Errorf("unexpected trailing content %q", strings.TrimSpace(lines[0]))
	}
	script := strings.TrimSpace(strings.Join(lines[1:], "\n"))
	if script == "" {
		return "", fmt.Errorf("%s must be followed by script content", starlarkBeginMarker)
	}
	return script, nil
}

func normalizeReplyText(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	return strings.TrimSpace(text)
}

func splitReplyLines(text string) []string {
	text = normalizeReplyText(text)
	if text == "" {
		return nil
	}
	return strings.Split(text, "\n")
}

func parseHeaderLine(line, key string) (string, bool) {
	line = strings.TrimSpace(line)
	prefix := key + ":"
	if !strings.HasPrefix(strings.ToLower(line), prefix) {
		return "", false
	}
	return strings.TrimSpace(line[len(prefix):]), true
}
