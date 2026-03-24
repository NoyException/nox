package llmreply

import (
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
	Status Status `json:"status,omitempty"`
	Script string `json:"script,omitempty"`

	ParseErrors []string `json:"parse_errors,omitempty"`
}

func ParseLLMReply(text string) *LLMReply {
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
	target = strings.TrimSpace(target)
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

	out.Status = Status{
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

func normalizeReplyText(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	return strings.TrimSpace(text)
}

func AcceptedReplyText(text string) (string, error) {
	text = normalizeReplyText(text)
	start := strings.Index(text, replyOpenTag)
	if start < 0 {
		return "", fmt.Errorf("missing %s", replyOpenTag)
	}
	text = text[start:]
	end := strings.Index(text, replyCloseTag)
	if end < 0 {
		return "", fmt.Errorf("missing %s", replyCloseTag)
	}
	end += len(replyCloseTag)
	return strings.TrimSpace(text[:end]), nil
}

func normalizeReplySpeech(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	text = strings.TrimLeft(text, "\n")
	return strings.TrimSpace(text)
}

func splitReplyLines(text string) []string {
	text = normalizeReplyText(text)
	if text == "" {
		return nil
	}
	return strings.Split(text, "\n")
}

func extractReplyBody(text string) (string, error) {
	accepted, err := AcceptedReplyText(text)
	if err != nil {
		return "", err
	}
	body := strings.TrimSpace(accepted[len(replyOpenTag) : len(accepted)-len(replyCloseTag)])
	return body, nil
}

func extractFixedTag(text, tag string) (content string, rest string, err error) {
	text = strings.TrimSpace(text)
	openTag := "<" + tag + ">"
	closeTag := "</" + tag + ">"
	if !strings.HasPrefix(text, openTag) {
		return "", text, fmt.Errorf("missing `%s` block", openTag)
	}
	tail := text[len(openTag):]
	idx := strings.Index(tail, closeTag)
	if idx < 0 {
		return "", text, fmt.Errorf("missing `%s` block", closeTag)
	}
	content = strings.TrimSpace(tail[:idx])
	rest = strings.TrimSpace(tail[idx+len(closeTag):])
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
	closeStart, closeLineEnd, ok := findReplyCloseTagLine(tail, closeTag)
	if !ok {
		return "", text, true, fmt.Errorf("missing line-start `%s` block", closeTag)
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
		if strings.HasPrefix(text, speakOpenTag) {
			return speakOpenTag, speakCloseTag, true, nil
		}
		if strings.HasPrefix(text, "<speak") {
			return "", "", false, fmt.Errorf("invalid `speak` opening tag; use `%s` exactly", speakOpenTag)
		}
		return "", "", false, nil
	case "script":
		switch {
		case strings.HasPrefix(text, scriptOpenTagLang):
			return scriptOpenTagLang, scriptCloseTag, true, nil
		case strings.HasPrefix(text, scriptOpenTag):
			return scriptOpenTag, scriptCloseTag, true, nil
		case strings.HasPrefix(text, "<script"):
			return "", "", false, fmt.Errorf("invalid `script` opening tag; use `%s` or `%s`", scriptOpenTag, scriptOpenTagLang)
		default:
			return "", "", false, nil
		}
	default:
		return "", "", false, fmt.Errorf("unsupported reply block kind %q", kind)
	}
}

func findReplyCloseTagLine(text, closeTag string) (lineStart int, lineEnd int, found bool) {
	lineStart = 0
	for {
		lineEnd = len(text)
		if idx := strings.IndexByte(text[lineStart:], '\n'); idx >= 0 {
			lineEnd = lineStart + idx
		}
		line := text[lineStart:lineEnd]
		lineNoTrail := strings.TrimRight(line, " \t")
		if strings.HasPrefix(line, closeTag) && lineNoTrail == closeTag {
			return lineStart, lineEnd, true
		}
		if lineEnd >= len(text) {
			return 0, 0, false
		}
		lineStart = lineEnd + 1
	}
}
