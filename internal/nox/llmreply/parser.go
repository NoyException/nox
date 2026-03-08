package llmreply

import (
	"encoding/json"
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

	logCleanupStart = "<log_cleanup>"
	logCleanupEnd   = "</log_cleanup>"
)

type LLMReply struct {
	Status   Status          `json:"status,omitempty"`
	NextWake time.Duration   `json:"next_wake,omitempty"`
	DropIDs  []string        `json:"drop_ids,omitempty"`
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

	dropIDs, rest, err := ExtractLogCleanup(rest)
	if err != nil {
		errs = append(errs, fmt.Sprintf("log_cleanup: %v", err))
	}
	out.DropIDs = dropIDs

	actions, err := ParseLLMReplyToActions(rest)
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
	if strings.TrimSpace(out.Reasoning) == "" {
		return Status{}, fmt.Errorf("status.reasoning is required")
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

// ExtractLogCleanup extracts the required <log_cleanup>...</log_cleanup> part from an LLM reply.
// Expected body format:
// none
// or
// d1, d2, r1, e3
func ExtractLogCleanup(text string) (dropIDs []string, rest string, err error) {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	start := strings.Index(text, logCleanupStart)
	end := strings.Index(text, logCleanupEnd)
	if start < 0 || end < 0 || end < start {
		return nil, text, fmt.Errorf("missing <log_cleanup>...</log_cleanup>")
	}
	start += len(logCleanupStart)
	body := strings.TrimSpace(text[start:end])
	if body == "" {
		return nil, text, fmt.Errorf("empty log_cleanup")
	}
	parsed, err := parseLogCleanup(body)
	if err != nil {
		return nil, text, err
	}
	rest = strings.TrimSpace(text[:start-len(logCleanupStart)] + text[end+len(logCleanupEnd):])
	return parsed, rest, nil
}

func parseLogCleanup(body string) ([]string, error) {
	lines := strings.Split(body, "\n")
	if len(lines) != 1 {
		return nil, fmt.Errorf("log_cleanup must contain exactly one line")
	}
	line := strings.TrimSpace(lines[0])
	if line == "" {
		return nil, fmt.Errorf("log_cleanup value is required")
	}
	if strings.EqualFold(line, "none") {
		return nil, nil
	}
	seen := map[string]struct{}{}
	out := make([]string, 0)
	for _, token := range strings.Split(line, ",") {
		token = strings.ToLower(strings.TrimSpace(token))
		if token == "" {
			continue
		}
		kind, id, _, ok := ParseNumberedLog(token + " x")
		if !ok {
			return nil, fmt.Errorf("invalid log_cleanup id %q", token)
		}
		normalized := fmt.Sprintf("%s%d", kind, id)
		if _, exists := seen[normalized]; exists {
			continue
		}
		seen[normalized] = struct{}{}
		out = append(out, normalized)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("log_cleanup must be 'none' or contain at least one id")
	}
	sort.Strings(out)
	return out, nil
}

// ParseLLMReplyToActions parses an LLM reply that contains one or more markdown fenced
// code blocks, where the fence language tag is the action kind (tool/finish/spawn/patch/say/ask/stop/kill/llm)
// and the body is a single JSON object.
//
// Example:
// ```tool
// {"name":"echo","input":{"method":"echo","message":"hi"}}
// ```
func ParseLLMReplyToActions(text string) ([]action.Action, error) {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.TrimSpace(text)
	if text == "" {
		return make([]action.Action, 0), nil
	}

	blocks := extractFencedBlocks(text)
	if len(blocks) == 0 {
		return nil, fmt.Errorf("no fenced action blocks found")
	}

	out := make([]action.Action, 0, len(blocks))
	var errs []string
	for _, b := range blocks {
		act, err := parseActionBlock(b.kind, b.json)
		if err != nil {
			errs = append(errs, err.Error())
			continue
		}
		act.RawText = strings.TrimSpace("```" + b.kind + "\n" + b.json + "\n```")
		out = append(out, act)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no valid actions parsed: %s", strings.Join(errs, "; "))
	}
	return out, nil
}

type fencedBlock struct {
	kind string
	json string
}

func extractFencedBlocks(s string) []fencedBlock {
	// Very small, robust-enough parser for our constrained format.
	// It scans for lines starting with ``` and pairs them.
	lines := strings.Split(s, "\n")
	var out []fencedBlock

	in := false
	kind := ""
	var buf []string
	for _, ln := range lines {
		trim := strings.TrimSpace(ln)
		if strings.HasPrefix(trim, "```") {
			if !in {
				kind = strings.TrimSpace(strings.TrimPrefix(trim, "```"))
				in = true
				buf = buf[:0]
				continue
			}
			// closing fence
			out = append(out, fencedBlock{kind: kind, json: strings.TrimSpace(strings.Join(buf, "\n"))})
			in = false
			kind = ""
			buf = buf[:0]
			continue
		}
		if in {
			buf = append(buf, ln)
		}
	}
	return out
}

func parseActionBlock(kind, jsonText string) (action.Action, error) {
	kind = strings.TrimSpace(strings.ToLower(kind))
	jsonText = strings.TrimSpace(jsonText)
	if kind == "" {
		return action.Action{}, fmt.Errorf("missing action kind")
	}
	if jsonText == "" {
		jsonText = "{}"
	}

	switch action.ActionKind(kind) {
	case action.KindFinish:
		var p action.FinishPayload
		if err := json.Unmarshal([]byte(jsonText), &p); err != nil {
			return action.Action{}, fmt.Errorf("finish json: %w", err)
		}
		return action.Action{Kind: action.KindFinish, Finish: &p}, nil
	case action.KindTool:
		var payload action.ToolPayload
		if err := json.Unmarshal([]byte(jsonText), &payload); err != nil {
			return action.Action{}, fmt.Errorf("tool json: %w", err)
		}
		if strings.TrimSpace(payload.Name) == "" {
			return action.Action{}, fmt.Errorf("tool json: name is required")
		}
		if payload.Input == nil {
			payload.Input = map[string]any{}
		}
		return action.Action{Kind: action.KindTool, Tool: &payload}, nil
	case action.KindPatch:
		var p action.PatchPayload
		if err := json.Unmarshal([]byte(jsonText), &p); err != nil {
			return action.Action{}, fmt.Errorf("patch json: %w", err)
		}
		return action.Action{Kind: action.KindPatch, Patch: &p}, nil
	case action.KindAddChild:
		var p action.AddChildPayload
		if err := json.Unmarshal([]byte(jsonText), &p); err != nil {
			return action.Action{}, fmt.Errorf("add_child json: %w", err)
		}
		if strings.TrimSpace(p.Summary) == "" {
			return action.Action{}, fmt.Errorf("add_child.summary is required")
		}
		return action.Action{Kind: action.KindAddChild, AddChild: &p}, nil
	case action.KindSay:
		var p action.SayPayload
		if err := json.Unmarshal([]byte(jsonText), &p); err != nil {
			return action.Action{}, fmt.Errorf("say json: %w", err)
		}
		if p.TargetTaskID <= 0 {
			return action.Action{}, fmt.Errorf("invalid say.target_task_id")
		}
		if strings.TrimSpace(p.Message) == "" {
			return action.Action{}, fmt.Errorf("say.message is empty")
		}
		return action.Action{Kind: action.KindSay, Say: &p}, nil
	case action.KindStop:
		var p action.StopPayload
		if err := json.Unmarshal([]byte(jsonText), &p); err != nil {
			return action.Action{}, fmt.Errorf("stop json: %w", err)
		}
		return action.Action{Kind: action.KindStop, Stop: &p}, nil
	case action.KindKill:
		var p action.KillPayload
		if err := json.Unmarshal([]byte(jsonText), &p); err != nil {
			return action.Action{}, fmt.Errorf("kill json: %w", err)
		}
		return action.Action{Kind: action.KindKill, Kill: &p}, nil
	default:
		return action.Action{}, fmt.Errorf("unsupported action kind: %q", kind)
	}
}
