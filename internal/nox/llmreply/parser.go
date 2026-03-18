package llmreply

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

const (
	replyStart = "<reply>"
	replyEnd   = "</reply>"

	workingMemoryStart = "<working_memory>"
	workingMemoryEnd   = "</working_memory>"

	statusStart  = "<status>"
	statusEnd    = "</status>"
	stateStart   = "<state>"
	stateEnd     = "</state>"
	summaryStart = "<summary>"
	summaryEnd   = "</summary>"
	speechStart  = "<speech>"
	speechEnd    = "</speech>"

	nextWakeStart = "<next_wake>"
	nextWakeEnd   = "</next_wake>"

	cancelStart = "<cancel>"
	cancelEnd   = "</cancel>"

	scriptTagPrefix = "script_"
)

type LLMReply struct {
	WorkingMemory    string        `json:"working_memory,omitempty"`
	WorkingMemorySet bool          `json:"working_memory_set,omitempty"`
	Status           Status        `json:"status,omitempty"`
	NextWake         time.Duration `json:"next_wake,omitempty"`
	CancelIDs        []string      `json:"cancel_ids,omitempty"`
	Script           string        `json:"script,omitempty"`

	ParseErrors []string `json:"parse_errors,omitempty"`
}

func ParseLLMReply(text string) *LLMReply {
	text, _ = SplitFirstEnvelopeAndTail(text)
	var out LLMReply
	var errs []string

	if body, _, err := ExtractReply(text); err == nil {
		text = body
	} else {
		errs = append(errs, fmt.Sprintf("reply: %v", err))
	}

	workingMemory, rest, err := ExtractWorkingMemory(text)
	if err != nil {
		errs = append(errs, fmt.Sprintf("working_memory: %v", err))
	} else {
		out.WorkingMemory = workingMemory
		out.WorkingMemorySet = true
	}

	status, rest, err := ExtractStatus(rest)
	if err != nil {
		errs = append(errs, fmt.Sprintf("status: %v", err))
	}
	out.Status = status

	speech, rest, err := ExtractSpeech(rest)
	if err != nil {
		errs = append(errs, fmt.Sprintf("speech: %v", err))
	} else {
		out.Status.Speech = speech
	}

	nextWake, rest, err := ExtractNextWake(rest)
	if err != nil {
		errs = append(errs, fmt.Sprintf("next_wake: %v", err))
		out.NextWake = 5 * time.Second // default next wake duration on parse failure
	} else {
		out.NextWake = nextWake
	}

	cancelIDs, rest, err := ExtractCancel(rest)
	if err != nil {
		errs = append(errs, fmt.Sprintf("cancel: %v", err))
	}
	out.CancelIDs = cancelIDs

	out.Script = ExtractStarlarkScript(rest)

	out.ParseErrors = errs
	return &out
}

func SplitFirstEnvelopeAndTail(text string) (accepted string, tail string) {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	if strings.TrimSpace(text) == "" {
		return "", ""
	}
	if accepted, tail, ok := splitFirstReplyBlock(text); ok {
		return accepted, tail
	}
	return text, ""
}

func splitFirstReplyBlock(text string) (accepted string, tail string, ok bool) {
	start := strings.Index(text, replyStart)
	if start < 0 {
		return "", "", false
	}
	end := strings.Index(text[start+len(replyStart):], replyEnd)
	if end < 0 {
		return text, "", true
	}
	end += start + len(replyStart) + len(replyEnd)
	before := strings.TrimSpace(text[:start])
	accepted = strings.TrimSpace(text[start:end])
	after := strings.TrimSpace(text[end:])
	switch {
	case before == "" && after == "":
		return accepted, "", true
	case before == "":
		return accepted, after, true
	case after == "":
		return accepted, before, true
	default:
		return accepted, before + "\n\n" + after, true
	}
}

func ExtractReply(text string) (body string, rest string, err error) {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	start := strings.Index(text, replyStart)
	end := strings.Index(text, replyEnd)
	if start < 0 || end < 0 || end < start {
		return "", text, fmt.Errorf("missing <reply>...</reply>")
	}
	start += len(replyStart)
	body = strings.TrimSpace(text[start:end])
	rest = strings.TrimSpace(text[:start-len(replyStart)] + text[end+len(replyEnd):])
	return body, rest, nil
}

func ExtractWorkingMemory(text string) (workingMemory string, rest string, err error) {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	start := strings.Index(text, workingMemoryStart)
	end := strings.Index(text, workingMemoryEnd)
	if start < 0 || end < 0 || end < start {
		return "", text, fmt.Errorf("missing <working_memory>...</working_memory>")
	}
	start += len(workingMemoryStart)
	body := strings.TrimSpace(text[start:end])
	if strings.EqualFold(body, "none") {
		body = ""
	}
	rest = strings.TrimSpace(text[:start-len(workingMemoryStart)] + text[end+len(workingMemoryEnd):])
	return body, rest, nil
}

// ExtractStatus extracts the required status part from an LLM reply.
// Required body format:
// <state>working|idle|finished|request_decision</state>
// <summary>...</summary>
// It returns the parsed payload and the remaining text with the status block removed.
func ExtractStatus(text string) (Status, string, error) {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	start := strings.Index(text, statusStart)
	end := strings.Index(text, statusEnd)
	if start < 0 || end < 0 || end < start {
		return Status{}, text, fmt.Errorf("missing <status>...</status>")
	}
	start += len(statusStart)
	body := strings.TrimSpace(text[start:end])
	if body == "" {
		return Status{}, text, fmt.Errorf("empty status")
	}
	parsed, err := parseStatus(body)
	if err != nil {
		return Status{}, text, err
	}
	rest := strings.TrimSpace(text[:start-len(statusStart)] + text[end+len(statusEnd):])
	return parsed, rest, nil
}

func parseStatus(body string) (Status, error) {
	var out Status
	stateValue, stateFound, err := extractStatusSubBlock(body, stateStart, stateEnd)
	if err != nil {
		return Status{}, err
	}
	summaryValue, summaryFound, err := extractStatusSubBlock(body, summaryStart, summaryEnd)
	if err != nil {
		return Status{}, err
	}
	if !stateFound {
		return Status{}, fmt.Errorf("missing <state>...</state>")
	}
	if !summaryFound {
		return Status{}, fmt.Errorf("missing <summary>...</summary>")
	}
	parsed, err := ParseStatusState(strings.ToLower(strings.TrimSpace(stateValue)))
	if err != nil {
		return Status{}, fmt.Errorf("invalid status.state %q", strings.TrimSpace(stateValue))
	}
	out.State = parsed
	out.Summary = strings.TrimSpace(summaryValue)
	if out.Summary == "" {
		return Status{}, fmt.Errorf("status.summary is required")
	}
	return out, nil
}

// ExtractSpeech extracts the optional top-level <speech>...</speech> part from an LLM reply.
// It must appear after </status> and before <next_wake>, and may contain multi-line plain text or markdown.
func ExtractSpeech(text string) (speech string, rest string, err error) {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	start := strings.Index(text, speechStart)
	end := strings.Index(text, speechEnd)
	switch {
	case start < 0 && end < 0:
		return "", text, nil
	case start < 0 || end < 0 || end < start:
		return "", text, fmt.Errorf("malformed <speech>...</speech>")
	}
	start += len(speechStart)
	speech = strings.TrimSpace(text[start:end])
	rest = strings.TrimSpace(text[:start-len(speechStart)] + text[end+len(speechEnd):])
	return speech, rest, nil
}

func extractStatusSubBlock(text, startTag, endTag string) (value string, found bool, err error) {
	start := strings.Index(text, startTag)
	end := strings.Index(text, endTag)
	switch {
	case start < 0 && end < 0:
		return "", false, nil
	case start < 0 || end < 0 || end < start:
		return "", true, fmt.Errorf("malformed %s...%s", startTag, endTag)
	}
	start += len(startTag)
	return text[start:end], true, nil
}

// ExtractNextWake extracts the required <next_wake>...</next_wake> part from an LLM reply.
// It returns the parsed duration and the remaining text with the tag removed.
//
// Duration format: Go time.ParseDuration, examples: 250ms, 2s, 1m. "0" means wake ASAP.
func ExtractNextWake(text string) (nextWake time.Duration, rest string, err error) {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	start := strings.Index(text, nextWakeStart)
	end := strings.Index(text, nextWakeEnd)
	if start < 0 || end < 0 || end < start {
		return 0, text, fmt.Errorf("missing <next_wake>...</next_wake>")
	}
	start += len(nextWakeStart)
	val := strings.TrimSpace(text[start:end])
	if val == "" {
		return 0, text, fmt.Errorf("empty next_wake")
	}
	d, err := time.ParseDuration(val)
	if err != nil {
		return 0, text, fmt.Errorf("invalid next_wake %q: %w", val, err)
	}
	rest = strings.TrimSpace(text[:start-len(nextWakeStart)] + text[end+len(nextWakeEnd):])
	return d, rest, nil
}

// ExtractCancel extracts the required <cancel>...</cancel> part from an LLM reply.
// Expected body format:
// none
// or
// A1, A3
func ExtractCancel(text string) (cancelIDs []string, rest string, err error) {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	start := strings.Index(text, cancelStart)
	end := strings.Index(text, cancelEnd)
	if start < 0 || end < 0 || end < start {
		return nil, text, fmt.Errorf("missing <cancel>...</cancel>")
	}
	start += len(cancelStart)
	body := strings.TrimSpace(text[start:end])
	if body == "" {
		return nil, text, fmt.Errorf("empty cancel")
	}
	parsed, err := parseCancel(body)
	if err != nil {
		return nil, text, err
	}
	rest = strings.TrimSpace(text[:start-len(cancelStart)] + text[end+len(cancelEnd):])
	return parsed, rest, nil
}

func parseCancel(body string) ([]string, error) {
	lines := strings.Split(body, "\n")
	if len(lines) != 1 {
		return nil, fmt.Errorf("cancel must contain exactly one line")
	}
	line := strings.TrimSpace(lines[0])
	if line == "" {
		return nil, fmt.Errorf("cancel value is required")
	}
	if strings.EqualFold(line, "none") {
		return nil, nil
	}
	seen := map[string]struct{}{}
	out := make([]string, 0)
	for _, token := range strings.Split(line, ",") {
		token = strings.TrimSpace(token)
		if token == "" {
			continue
		}
		normalized, ok := NormalizeActionLogRef(token)
		if !ok {
			return nil, fmt.Errorf("invalid cancel id %q", token)
		}
		if _, exists := seen[normalized]; exists {
			continue
		}
		seen[normalized] = struct{}{}
		out = append(out, normalized)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("cancel must be 'none' or contain at least one id")
	}
	sort.Strings(out)
	return out, nil
}

func ExtractStarlarkScript(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	if script := parseLeadingScriptBlock(text); script.closed {
		return strings.TrimSpace(script.body)
	}
	return strings.TrimSpace(text)
}

type scriptBlockMatch struct {
	body      string
	end       int
	foundOpen bool
	closed    bool
}

func parseLeadingScriptBlock(text string) scriptBlockMatch {
	start := leadingWhitespaceLen(text)
	if !strings.HasPrefix(text[start:], "<"+scriptTagPrefix) {
		return scriptBlockMatch{}
	}

	tagEnd := strings.IndexByte(text[start:], '>')
	if tagEnd < 0 {
		return scriptBlockMatch{foundOpen: true}
	}
	tagEnd += start
	tagName := text[start+1 : tagEnd]
	if !isValidScriptTagName(tagName) {
		return scriptBlockMatch{}
	}

	closeTag := "</" + tagName + ">"
	bodyStart := tagEnd + 1
	closeIndex := strings.Index(text[bodyStart:], closeTag)
	if closeIndex < 0 {
		return scriptBlockMatch{foundOpen: true}
	}
	closeIndex += bodyStart
	return scriptBlockMatch{
		body:      text[bodyStart:closeIndex],
		end:       closeIndex + len(closeTag),
		foundOpen: true,
		closed:    true,
	}
}

func leadingWhitespaceLen(text string) int {
	for i := 0; i < len(text); i++ {
		switch text[i] {
		case ' ', '\t', '\n':
			continue
		default:
			return i
		}
	}
	return len(text)
}

func isValidScriptTagName(name string) bool {
	if !strings.HasPrefix(name, scriptTagPrefix) || len(name) == len(scriptTagPrefix) {
		return false
	}
	for i := len(scriptTagPrefix); i < len(name); i++ {
		switch c := name[i]; {
		case c >= 'a' && c <= 'z':
		case c >= 'A' && c <= 'Z':
		case c >= '0' && c <= '9':
		case c == '_' || c == '-':
		default:
			return false
		}
	}
	return true
}
