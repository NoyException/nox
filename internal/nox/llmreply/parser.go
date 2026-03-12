package llmreply

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/nox/internal/nox/action"
)

const (
	workingMemoryStart = "<working_memory>"
	workingMemoryEnd   = "</working_memory>"

	statusStart = "<status>"
	statusEnd   = "</status>"

	nextWakeStart = "<next_wake>"
	nextWakeEnd   = "</next_wake>"

	detachStart = "<detach>"
	detachEnd   = "</detach>"
)

type LLMReply struct {
	WorkingMemory    string          `json:"working_memory,omitempty"`
	WorkingMemorySet bool            `json:"working_memory_set,omitempty"`
	Status           Status          `json:"status,omitempty"`
	NextWake         time.Duration   `json:"next_wake,omitempty"`
	DetachIDs        []string        `json:"detach_ids,omitempty"`
	Actions          []action.Action `json:"actions,omitempty"`

	ParseErrors []string `json:"parse_errors,omitempty"`
}

func ParseLLMReply(text string) *LLMReply {
	text, _ = SplitFirstEnvelopeAndTail(text)
	var out LLMReply
	var errs []string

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

	nextWake, rest, err := ExtractNextWake(rest)
	if err != nil {
		errs = append(errs, fmt.Sprintf("next_wake: %v", err))
		out.NextWake = 5 * time.Second // default next wake duration on parse failure
	} else {
		out.NextWake = nextWake
	}

	detachIDs, rest, err := ExtractDetach(rest)
	if err != nil {
		errs = append(errs, fmt.Sprintf("detach: %v", err))
	}
	out.DetachIDs = detachIDs

	actions, err := action.ParseActions(rest)
	if err != nil && !(status.State != StateWorking && strings.Contains(err.Error(), "no fenced action blocks found")) {
		errs = append(errs, fmt.Sprintf("actions: %v", err))
	}
	out.Actions = actions

	if status.State == StateWorking && len(out.Actions) == 0 {
		errs = append(errs, fmt.Sprintf("actions: at least one action is required when status is working"))
	}

	out.ParseErrors = errs
	return &out
}

func SplitFirstEnvelopeAndTail(text string) (accepted string, tail string) {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	if strings.TrimSpace(text) == "" {
		return "", ""
	}
	detachStartIndex := strings.Index(text, detachStart)
	detachEndIndex := strings.Index(text, detachEnd)
	if detachStartIndex < 0 || detachEndIndex < 0 || detachEndIndex < detachStartIndex {
		return text, ""
	}
	detachEndIndex += len(detachEnd)
	rest := text[detachEndIndex:]
	tailIndex := findNextEnvelopeStart(rest)
	if tailIndex < 0 {
		return text, ""
	}
	split := detachEndIndex + tailIndex
	return strings.TrimSpace(text[:split]), strings.TrimSpace(text[split:])
}

func findNextEnvelopeStart(text string) int {
	markers := []string{
		workingMemoryStart,
		statusStart,
		nextWakeStart,
		detachStart,
	}
	best := -1
	for _, marker := range markers {
		for _, idx := range []int{strings.Index(text, "\n"+marker), strings.Index(text, marker)} {
			if idx < 0 {
				continue
			}
			if strings.HasPrefix(text[idx:], "\n") {
				idx++
			}
			if best < 0 || idx < best {
				best = idx
			}
		}
	}
	return best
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
// Expected body format:
// state: working|idle|finished|request_decision
// summary: ...
// speech: ... (optional)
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
	for _, ln := range strings.Split(body, "\n") {
		ln = strings.TrimSpace(ln)
		if ln == "" {
			continue
		}
		parts := strings.SplitN(ln, ":", 2)
		if len(parts) != 2 {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(parts[0]))
		val := strings.TrimSpace(parts[1])
		switch key {
		case "state":
			parsed, err := ParseStatusState(strings.ToLower(val))
			if err != nil {
				return Status{}, fmt.Errorf("invalid status.state %q", val)
			}
			out.State = parsed
		case "summary":
			out.Summary = val
		case "speech":
			out.Speech = val
		}
	}
	if out.State == "" {
		return Status{}, fmt.Errorf("status.state is required")
	}
	if strings.TrimSpace(out.Summary) == "" {
		return Status{}, fmt.Errorf("status.summary is required")
	}
	return out, nil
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

// ExtractDetach extracts the required <detach>...</detach> part from an LLM reply.
// Expected body format:
// none
// or
// A1, A3
func ExtractDetach(text string) (detachIDs []string, rest string, err error) {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	start := strings.Index(text, detachStart)
	end := strings.Index(text, detachEnd)
	if start < 0 || end < 0 || end < start {
		return nil, text, fmt.Errorf("missing <detach>...</detach>")
	}
	start += len(detachStart)
	body := strings.TrimSpace(text[start:end])
	if body == "" {
		return nil, text, fmt.Errorf("empty detach")
	}
	parsed, err := parseDetach(body)
	if err != nil {
		return nil, text, err
	}
	rest = strings.TrimSpace(text[:start-len(detachStart)] + text[end+len(detachEnd):])
	return parsed, rest, nil
}

func parseDetach(body string) ([]string, error) {
	lines := strings.Split(body, "\n")
	if len(lines) != 1 {
		return nil, fmt.Errorf("detach must contain exactly one line")
	}
	line := strings.TrimSpace(lines[0])
	if line == "" {
		return nil, fmt.Errorf("detach value is required")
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
			return nil, fmt.Errorf("invalid detach id %q", token)
		}
		if _, exists := seen[normalized]; exists {
			continue
		}
		seen[normalized] = struct{}{}
		out = append(out, normalized)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("detach must be 'none' or contain at least one id")
	}
	sort.Strings(out)
	return out, nil
}

// ParseLLMReplyToActions parses an LLM reply that contains one or more markdown fenced
// code blocks, where the fence language tag is the action kind (filesystem/terminal/task/say/stop/kill/apply_patch)
// and the body uses the restricted action block syntax.
//
// Example:
// ```filesystem
// method: list
// path: .
// ```
func ParseLLMReplyToActions(text string) ([]action.Action, error) {
	return action.ParseActions(text)
}
