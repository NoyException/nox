package llmreply

import (
	"encoding/json"
	"fmt"
	"strings"
)

const (
	replyOpenTag      = "<reply>"
	replyCloseTag     = "</reply>"
	speakOpenTag      = "<speak>"
	speakCloseTag     = "</speak>"
	scriptOpenTag     = "<script>"
	scriptOpenTagLang = `<script lang="starlark">`
	scriptCloseTag    = "</script>"
)

type LLMReply struct {
	Status AgentStatus `json:"status,omitempty"`
	Script string      `json:"script,omitempty"`

	ParseErrors []string `json:"parse_errors,omitempty"`
}

func ParseLLMReply(protocol Protocol, text string) *LLMReply {
	switch protocol {
	case ProtocolResponsesJSON:
		return parseJSONLLMReply(text)
	case ProtocolXMLReply:
		return parseXMLLLMReply(text)
	default:
		return &LLMReply{ParseErrors: []string{fmt.Sprintf("status: unsupported llm reply protocol %q", protocol)}}
	}
}

func parseXMLLLMReply(text string) *LLMReply {
	var out LLMReply
	body, err := extractReplyBody(text)
	if err != nil {
		out.ParseErrors = append(out.ParseErrors, fmt.Sprintf("status: %v", err))
		return &out
	}

	stateText, rest, err := extractFixedTag(body, "state")
	if err != nil {
		out.ParseErrors = append(out.ParseErrors, fmt.Sprintf("status: %v", err))
		return &out
	}
	state, err := ParseStatusState(strings.ToLower(strings.TrimSpace(stateText)))
	if err != nil {
		out.ParseErrors = append(out.ParseErrors, fmt.Sprintf("status: invalid status.state %q", strings.TrimSpace(stateText)))
		return &out
	}

	target, rest, err := extractFixedTag(rest, "target")
	if err != nil {
		out.ParseErrors = append(out.ParseErrors, fmt.Sprintf("status: %v", err))
		return &out
	}
	target = normalizeReplyTarget(target)
	if target == "" {
		out.ParseErrors = append(out.ParseErrors, "status: status.target is required")
		return &out
	}

	speech, rest, foundSpeak, err := extractReplyTagBlock(rest, "speak")
	if err != nil {
		out.ParseErrors = append(out.ParseErrors, fmt.Sprintf("speak: %v", err))
		return &out
	}

	script, rest, foundScript, err := extractReplyTagBlock(rest, "script")
	if err != nil {
		out.ParseErrors = append(out.ParseErrors, fmt.Sprintf("script: %v", err))
		return &out
	}

	if strings.TrimSpace(rest) != "" {
		out.ParseErrors = append(out.ParseErrors, fmt.Sprintf("script: unexpected trailing content %q", strings.TrimSpace(rest)))
		return &out
	}

	out.Status = AgentStatus{
		State:  state,
		Target: target,
		Speech: normalizeReplySpeech(speech),
	}
	out.Script = strings.TrimSpace(script)

	if foundScript && out.Status.State != StateWorking && out.Script != "" {
		out.ParseErrors = append(out.ParseErrors, fmt.Sprintf("script: %q replies must not include script blocks", out.Status.State))
	}
	if !foundSpeak && out.Status.State != StateWorking {
		out.ParseErrors = append(out.ParseErrors, fmt.Sprintf("speak: speak block is required when state=%q", out.Status.State))
	}
	if foundSpeak && out.Status.State != StateWorking && out.Status.Speech == "" {
		out.ParseErrors = append(out.ParseErrors, fmt.Sprintf("speak: speak block must not be empty when state=%q", out.Status.State))
	}

	return &out
}

func parseJSONLLMReply(text string) *LLMReply {
	text = normalizeReplyText(text)
	var out LLMReply
	if text == "" || !strings.HasPrefix(text, "{") {
		out.ParseErrors = append(out.ParseErrors, "status: missing structured JSON reply body")
		return &out
	}

	var raw struct {
		State  string `json:"state"`
		Target string `json:"target"`
		Speak  string `json:"speak"`
		Script string `json:"script"`
	}
	if err := json.Unmarshal([]byte(text), &raw); err != nil {
		out.ParseErrors = append(out.ParseErrors, fmt.Sprintf("status: invalid structured JSON reply: %v", err))
		return &out
	}

	state, err := ParseStatusState(strings.ToLower(strings.TrimSpace(raw.State)))
	if err != nil {
		out.ParseErrors = append(out.ParseErrors, fmt.Sprintf("status: invalid status.state %q", strings.TrimSpace(raw.State)))
		return &out
	}
	target := normalizeReplyTarget(raw.Target)
	if target == "" {
		out.ParseErrors = append(out.ParseErrors, "status: status.target is required")
		return &out
	}

	out.Status = AgentStatus{
		State:  state,
		Target: target,
		Speech: normalizeReplySpeech(raw.Speak),
	}
	out.Script = strings.TrimSpace(raw.Script)

	if out.Script != "" && out.Status.State != StateWorking {
		out.ParseErrors = append(out.ParseErrors, fmt.Sprintf("script: %q replies must not include script blocks", out.Status.State))
	}
	if out.Status.State != StateWorking && out.Status.Speech == "" {
		out.ParseErrors = append(out.ParseErrors, fmt.Sprintf("speak: speak block is required when state=%q", out.Status.State))
	}
	return &out
}

func normalizeReplyText(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	return strings.TrimSpace(text)
}

func AcceptedReplyText(protocol Protocol, text string) (string, error) {
	text = normalizeReplyText(text)
	switch protocol {
	case ProtocolResponsesJSON:
		structured := parseJSONLLMReply(text)
		if len(structured.ParseErrors) > 0 {
			return "", fmt.Errorf("%s", strings.Join(structured.ParseErrors, "; "))
		}
		return text, nil
	case ProtocolXMLReply:
	default:
		return "", fmt.Errorf("unsupported llm reply protocol %q", protocol)
	}
	start, openLineEnd, ok := findStandaloneTagLine(text, replyOpenTag)
	if !ok {
		if containsTag(text, replyOpenTag) {
			return "", invalidOpeningTagError(replyOpenTag)
		}
		return "", fmt.Errorf("missing %s", replyOpenTag)
	}
	text = text[start:]
	bodyStart := openLineEnd
	if bodyStart < len(text) && text[bodyStart] == '\n' {
		bodyStart++
	}
	closeEnd, ok, invalidClose := findAcceptedReplyClose(text[bodyStart:])
	if !ok {
		if invalidClose || containsTag(text[bodyStart:], replyCloseTag) {
			return "", invalidClosingTagError(replyCloseTag)
		}
		return "", fmt.Errorf("missing %s", replyCloseTag)
	}
	end := bodyStart + closeEnd
	return strings.TrimSpace(text[:end]), nil
}

func normalizeReplySpeech(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	text = strings.TrimLeft(text, "\n")
	return strings.TrimSpace(text)
}

func normalizeReplyTarget(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	return strings.Join(strings.Fields(text), " ")
}

func splitReplyLines(text string) []string {
	text = normalizeReplyText(text)
	if text == "" {
		return nil
	}
	return strings.Split(text, "\n")
}

func extractReplyBody(text string) (string, error) {
	accepted, err := AcceptedReplyText(ProtocolXMLReply, text)
	if err != nil {
		return "", err
	}
	lines := splitReplyLines(accepted)
	if len(lines) < 2 {
		return "", fmt.Errorf("missing reply body")
	}
	body := strings.TrimSpace(strings.Join(lines[1:len(lines)-1], "\n"))
	return body, nil
}

func extractFixedTag(text, tag string) (content string, rest string, err error) {
	text = strings.TrimSpace(text)
	openTag := "<" + tag + ">"
	closeTag := "</" + tag + ">"
	if !hasStandaloneOpenTag(text, openTag) {
		if strings.HasPrefix(text, "<"+tag) {
			return "", text, invalidOpeningTagError(openTag)
		}
		return "", text, fmt.Errorf("missing `%s` opening tag", openTag)
	}
	tail := text[len(openTag):]
	if len(tail) == 0 || tail[0] != '\n' {
		return "", text, invalidOpeningTagError(openTag)
	}
	tail = tail[1:]
	closeStart, closeLineEnd, ok := findStandaloneTagLine(tail, closeTag)
	if !ok {
		if containsTag(tail, closeTag) {
			return "", text, invalidClosingTagError(closeTag)
		}
		return "", text, fmt.Errorf("missing `%s` closing tag", closeTag)
	}
	content = strings.TrimSpace(tail[:closeStart])
	afterClose := closeLineEnd
	if afterClose < len(tail) && tail[afterClose] == '\n' {
		afterClose++
	}
	rest = strings.TrimSpace(tail[afterClose:])
	return content, rest, nil
}

func extractReplyTagBlock(text, kind string) (content string, rest string, found bool, err error) {
	text = strings.TrimSpace(text)
	openTag, closeTag, found, err := matchReplyOpenTag(text, kind)
	if err != nil {
		return "", text, false, err
	}
	if !found {
		return "", text, false, nil
	}

	tail := text[len(openTag):]
	if len(tail) == 0 || tail[0] != '\n' {
		return "", text, true, invalidOpeningTagError(openTag)
	}
	tail = tail[1:]
	closeStart, closeLineEnd, ok := findReplyCloseTagLine(tail, closeTag)
	if !ok {
		if containsTag(tail, closeTag) {
			return "", text, true, invalidClosingTagError(closeTag)
		}
		return "", text, true, fmt.Errorf("missing `%s` closing tag", closeTag)
	}

	content = strings.TrimSpace(tail[:closeStart])
	afterClose := closeLineEnd
	if afterClose < len(tail) && tail[afterClose] == '\n' {
		afterClose++
	}
	rest = strings.TrimSpace(tail[afterClose:])
	return content, rest, true, nil
}

func matchReplyOpenTag(text, kind string) (openTag string, closeTag string, found bool, err error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return "", "", false, nil
	}
	switch kind {
	case "speak":
		if hasStandaloneOpenTag(text, speakOpenTag) {
			return speakOpenTag, speakCloseTag, true, nil
		}
		if strings.HasPrefix(text, "<speak") {
			return "", "", false, invalidOpeningTagError(speakOpenTag)
		}
		return "", "", false, nil
	case "script":
		switch {
		case hasStandaloneOpenTag(text, scriptOpenTagLang):
			return scriptOpenTagLang, scriptCloseTag, true, nil
		case hasStandaloneOpenTag(text, scriptOpenTag):
			return scriptOpenTag, scriptCloseTag, true, nil
		case strings.HasPrefix(text, "<script"):
			return "", "", false, fmt.Errorf("invalid `<script>` opening tag; use `%s` or `%s` alone on its own line", scriptOpenTag, scriptOpenTagLang)
		default:
			return "", "", false, nil
		}
	default:
		return "", "", false, fmt.Errorf("unsupported reply block kind %q", kind)
	}
}

func hasStandaloneOpenTag(text, openTag string) bool {
	if !strings.HasPrefix(text, openTag) {
		return false
	}
	if len(text) == len(openTag) {
		return true
	}
	return text[len(openTag)] == '\n'
}

func findStandaloneTagLine(text, tag string) (lineStart int, lineEnd int, found bool) {
	lineStart = 0
	for {
		lineEnd = len(text)
		if idx := strings.IndexByte(text[lineStart:], '\n'); idx >= 0 {
			lineEnd = lineStart + idx
		}
		line := text[lineStart:lineEnd]
		lineNoTrail := strings.TrimRight(line, " \t")
		if strings.HasPrefix(line, tag) && lineNoTrail == tag {
			return lineStart, lineEnd, true
		}
		if lineEnd >= len(text) {
			return 0, 0, false
		}
		lineStart = lineEnd + 1
	}
}

func findReplyCloseTagLine(text, closeTag string) (lineStart int, lineEnd int, found bool) {
	return findStandaloneTagLine(text, closeTag)
}

func findAcceptedReplyClose(text string) (end int, found bool, invalid bool) {
	lineStart := 0
	for {
		lineEnd := len(text)
		if idx := strings.IndexByte(text[lineStart:], '\n'); idx >= 0 {
			lineEnd = lineStart + idx
		}
		line := text[lineStart:lineEnd]
		lineNoTrail := strings.TrimRight(line, " \t")
		switch {
		case strings.HasPrefix(line, replyCloseTag) && lineNoTrail == replyCloseTag:
			return lineEnd, true, false
		case strings.HasPrefix(line, replyCloseTag+replyOpenTag) && lineNoTrail == replyCloseTag+replyOpenTag:
			return lineStart + len(replyCloseTag), true, false
		case strings.Contains(line, replyCloseTag):
			invalid = true
		}
		if lineEnd >= len(text) {
			return 0, false, invalid
		}
		lineStart = lineEnd + 1
	}
}

func containsTag(text, tag string) bool {
	return strings.Contains(text, tag)
}

func invalidOpeningTagError(tag string) error {
	return fmt.Errorf("invalid `%s` opening tag; `%s` must appear alone on its own line", tag, tag)
}

func invalidClosingTagError(tag string) error {
	return fmt.Errorf("invalid `%s` closing tag; `%s` must appear alone on its own line at column 0", tag, tag)
}
