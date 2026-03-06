package agent

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/event"
)

const (
	statusSummaryStart = "<status_summary>"
	statusSummaryEnd   = "</status_summary>"

	nextWakeStart = "<next_wake>"
	nextWakeEnd   = "</next_wake>"

	logCleanupStart = "<log_cleanup>"
	logCleanupEnd   = "</log_cleanup>"
)

type StatusSummary struct {
	State   event.StatusState
	Summary string
}

// ExtractStatusSummary extracts the required status summary part from an LLM reply.
// Expected body format:
// state: working|idle|request_parent_decision
// summary: ...
// It returns the parsed payload and the remaining text with the summary removed.
func ExtractStatusSummary(text string) (StatusSummary, string, error) {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	start := strings.Index(text, statusSummaryStart)
	end := strings.Index(text, statusSummaryEnd)
	if start < 0 || end < 0 || end < start {
		return StatusSummary{}, text, fmt.Errorf("missing <status_summary>...</status_summary>")
	}
	start += len(statusSummaryStart)
	body := strings.TrimSpace(text[start:end])
	if body == "" {
		return StatusSummary{}, text, fmt.Errorf("empty status summary")
	}
	parsed, err := parseStatusSummary(body)
	if err != nil {
		return StatusSummary{}, text, err
	}
	rest := strings.TrimSpace(text[:start-len(statusSummaryStart)] + text[end+len(statusSummaryEnd):])
	return parsed, rest, nil
}

func parseStatusSummary(body string) (StatusSummary, error) {
	var out StatusSummary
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
			parsed, err := event.ParseStatusState(strings.ToLower(val))
			if err != nil {
				return StatusSummary{}, fmt.Errorf("invalid status_summary.state %q", val)
			}
			out.State = parsed
		case "summary":
			out.Summary = val
		}
	}
	if out.State == "" {
		return StatusSummary{}, fmt.Errorf("status_summary.state is required")
	}
	if strings.TrimSpace(out.Summary) == "" {
		return StatusSummary{}, fmt.Errorf("status_summary.summary is required")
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
// d1, d2, r1, m3
// Legacy format also accepted for compatibility:
// drop: none
// drop: d1, d2, r1, m3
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
	if strings.Contains(line, ":") {
		parts := strings.SplitN(line, ":", 2)
		if len(parts) != 2 || !strings.EqualFold(strings.TrimSpace(parts[0]), "drop") {
			return nil, fmt.Errorf("log_cleanup must be 'none' or a comma-separated list of ids")
		}
		line = strings.TrimSpace(parts[1])
	}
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
		kind, id, _, ok := parseNumberedLog(token + " x")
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
		return nil, fmt.Errorf("missing action kind")
	}
	if jsonText == "" {
		jsonText = "{}"
	}

	switch action.Kind(kind) {
	case action.KindFinish:
		var a action.FinishAction
		if err := json.Unmarshal([]byte(jsonText), &a); err != nil {
			return nil, fmt.Errorf("finish json: %w", err)
		}
		return a, nil
	case action.KindTool:
		return parseToolAction(jsonText)
	case action.KindSpawn:
		var a action.SpawnAction
		if err := json.Unmarshal([]byte(jsonText), &a); err != nil {
			return nil, fmt.Errorf("spawn json: %w", err)
		}
		return a, nil
	case action.KindPatch:
		var a action.PatchAction
		if err := json.Unmarshal([]byte(jsonText), &a); err != nil {
			return nil, fmt.Errorf("patch json: %w", err)
		}
		return a, nil
	case action.KindSay:
		var a action.SayAction
		if err := json.Unmarshal([]byte(jsonText), &a); err != nil {
			return nil, fmt.Errorf("say json: %w", err)
		}
		if a.TargetTaskID <= 0 {
			return nil, fmt.Errorf("invalid say.target_task_id")
		}
		if strings.TrimSpace(a.Message) == "" {
			return nil, fmt.Errorf("say.message is empty")
		}
		return a, nil
	case action.KindStop:
		var a action.StopAction
		if err := json.Unmarshal([]byte(jsonText), &a); err != nil {
			return nil, fmt.Errorf("stop json: %w", err)
		}
		return a, nil
	case action.KindKill:
		var a action.KillAction
		if err := json.Unmarshal([]byte(jsonText), &a); err != nil {
			return nil, fmt.Errorf("kill json: %w", err)
		}
		return a, nil
	default:
		return nil, fmt.Errorf("unsupported action kind: %q", kind)
	}
}

func parseToolAction(jsonText string) (action.Action, error) {
	var req action.ToolRequest
	if err := json.Unmarshal([]byte(jsonText), &req); err != nil {
		return nil, fmt.Errorf("tool json: %w", err)
	}
	if strings.TrimSpace(req.Name) == "" {
		return nil, fmt.Errorf("tool json: name is required")
	}
	if req.Input == nil {
		req.Input = map[string]any{}
	}
	return action.ToolAction{Request: req}, nil
}
