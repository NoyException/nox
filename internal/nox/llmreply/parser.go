package llmreply

import (
	"fmt"
	"regexp"
	"strings"
)

const (
	replyOpenTag  = "<reply>"
	replyCloseTag = "</reply>"
)

var dynamicReplyTagSuffixPattern = regexp.MustCompile(`^[a-z0-9]{3,8}$`)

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

	speech, rest, foundSpeak, err := extractDynamicTagBlock(rest, "speak")
	if err != nil {
		out.ParseErrors = append(out.ParseErrors, fmt.Sprintf("speak: %v", err))
		return &out
	}

	script, rest, foundScript, err := extractDynamicTagBlock(rest, "script")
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

func extractDynamicTagBlock(text, kind string) (content string, rest string, found bool, err error) {
	text = strings.TrimSpace(text)
	if text == "" || !strings.HasPrefix(text, "<"+kind+"_") {
		return "", text, false, nil
	}

	endOfOpenTag := strings.Index(text, ">")
	if endOfOpenTag < 0 {
		return "", text, true, fmt.Errorf("unterminated <%s_...> block", kind)
	}
	openTag := text[:endOfOpenTag+1]
	tagName, err := parseDynamicTagName(openTag, kind)
	if err != nil {
		return "", text, true, err
	}
	closeTag := "</" + tagName + ">"
	tail := text[endOfOpenTag+1:]
	idx := strings.Index(tail, closeTag)
	if idx < 0 {
		return "", text, true, fmt.Errorf("missing `%s` block", closeTag)
	}
	content = strings.TrimSpace(tail[:idx])
	rest = strings.TrimSpace(tail[idx+len(closeTag):])
	return content, rest, true, nil
}

func parseDynamicTagName(openTag, kind string) (string, error) {
	if !strings.HasPrefix(openTag, "<"+kind+"_") || !strings.HasSuffix(openTag, ">") {
		return "", fmt.Errorf("invalid <%s_...> block", kind)
	}

	inner := strings.TrimSuffix(strings.TrimPrefix(openTag, "<"), ">")
	fields := strings.Fields(inner)
	if len(fields) == 0 {
		return "", fmt.Errorf("invalid <%s_...> block", kind)
	}

	tagName := fields[0]
	suffix := strings.TrimPrefix(tagName, kind+"_")
	if tagName == suffix || !dynamicReplyTagSuffixPattern.MatchString(suffix) {
		return "", fmt.Errorf("invalid <%s_...> tag name %q", kind, tagName)
	}

	attrs := strings.TrimSpace(inner[len(tagName):])
	switch kind {
	case "speak":
		if attrs != "" {
			return "", fmt.Errorf("<%s_...> blocks do not accept attributes", kind)
		}
	case "script":
		if attrs != "" && attrs != `lang="starlark"` {
			return "", fmt.Errorf("<%s_...> only supports lang=\"starlark\"", kind)
		}
	}

	return tagName, nil
}
