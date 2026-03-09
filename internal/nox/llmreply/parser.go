package llmreply

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/nox/internal/nox/action"
)

const (
	statusStart = "<status>"
	statusEnd   = "</status>"

	nextWakeStart = "<next_wake>"
	nextWakeEnd   = "</next_wake>"

	closeStart = "<close>"
	closeEnd   = "</close>"

	legacyLogCleanupStart = "<log_cleanup>"
	legacyLogCleanupEnd   = "</log_cleanup>"
)

type LLMReply struct {
	Status   Status          `json:"status,omitempty"`
	NextWake time.Duration   `json:"next_wake,omitempty"`
	CloseIDs []string        `json:"close_ids,omitempty"`
	Actions  []action.Action `json:"actions,omitempty"`

	ParseErrors []string `json:"parse_errors,omitempty"`
}

func ParseLLMReply(text string) *LLMReply {
	var out LLMReply
	var errs []string

	status, rest, err := ExtractStatus(text)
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

	closeIDs, rest, err := ExtractClose(rest)
	if err != nil {
		errs = append(errs, fmt.Sprintf("close: %v", err))
	}
	out.CloseIDs = closeIDs

	actions, err := action.ParseActions(rest)
	if err != nil {
		errs = append(errs, fmt.Sprintf("actions: %v", err))
	}
	out.Actions = actions

	if status.State == StateWorking && len(actions) == 0 {
		errs = append(errs, fmt.Sprintf("actions: at least one action is required when status is working"))
	}

	out.ParseErrors = errs
	return &out
}

// ExtractStatus extracts the required status part from an LLM reply.
// Expected body format:
// state: working|idle|request_decision
// summary: ...
// reasoning: ...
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
		case "reasoning":
			out.Reasoning = val
		}
	}
	if out.State == "" {
		return Status{}, fmt.Errorf("status.state is required")
	}
	if strings.TrimSpace(out.Summary) == "" {
		return Status{}, fmt.Errorf("status.summary is required")
	}
	if out.State != StateWorking && strings.TrimSpace(out.Reasoning) == "" {
		return Status{}, fmt.Errorf("status.reasoning is required unless state is working")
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

// ExtractClose extracts the required <close>...</close> part from an LLM reply.
// Expected body format:
// none
// or
// A1, A3
func ExtractClose(text string) (closeIDs []string, rest string, err error) {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	start := strings.Index(text, closeStart)
	end := strings.Index(text, closeEnd)
	startTag := closeStart
	endTag := closeEnd
	if start < 0 || end < 0 || end < start {
		start = strings.Index(text, legacyLogCleanupStart)
		end = strings.Index(text, legacyLogCleanupEnd)
		startTag = legacyLogCleanupStart
		endTag = legacyLogCleanupEnd
	}
	if start < 0 || end < 0 || end < start {
		return nil, text, fmt.Errorf("missing <close>...</close>")
	}
	start += len(startTag)
	body := strings.TrimSpace(text[start:end])
	if body == "" {
		return nil, text, fmt.Errorf("empty close")
	}
	parsed, err := parseClose(body)
	if err != nil {
		return nil, text, err
	}
	rest = strings.TrimSpace(text[:start-len(startTag)] + text[end+len(endTag):])
	return parsed, rest, nil
}

func parseClose(body string) ([]string, error) {
	lines := strings.Split(body, "\n")
	if len(lines) != 1 {
		return nil, fmt.Errorf("close must contain exactly one line")
	}
	line := strings.TrimSpace(lines[0])
	if line == "" {
		return nil, fmt.Errorf("close value is required")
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
			return nil, fmt.Errorf("invalid close id %q", token)
		}
		if _, exists := seen[normalized]; exists {
			continue
		}
		seen[normalized] = struct{}{}
		out = append(out, normalized)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("close must be 'none' or contain at least one id")
	}
	sort.Strings(out)
	return out, nil
}

// ParseLLMReplyToActions parses an LLM reply that contains one or more markdown fenced
// code blocks, where the fence language tag is the action kind (filesystem/terminal/finish/patch/add_child/say/stop/kill)
// and the body is a single JSON object.
//
// Example:
// ```filesystem
// {"method":"list","path":"."}
// ```
func ParseLLMReplyToActions(text string) ([]action.Action, error) {
	return action.ParseActions(text)
}
