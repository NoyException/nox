package action

import (
	"encoding/json"
	"fmt"
	"strings"
)

type fencedBlock struct {
	kind string
	json string
}

func ParseActions(text string) ([]Action, error) {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.TrimSpace(text)
	if text == "" {
		return []Action{}, nil
	}

	blocks := extractFencedBlocks(text)
	if len(blocks) == 0 {
		return nil, fmt.Errorf("no fenced action blocks found")
	}

	out := make([]Action, 0, len(blocks))
	var errs []string
	for _, b := range blocks {
		act, err := ParseActionBlock(b.kind, b.json)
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

func ParseActionBlock(kind, jsonText string) (Action, error) {
	kind = strings.TrimSpace(strings.ToLower(kind))
	jsonText = strings.TrimSpace(jsonText)
	if kind == "" {
		return Action{}, fmt.Errorf("missing action kind")
	}
	if jsonText == "" {
		jsonText = "{}"
	}

	switch ActionKind(kind) {
	case KindFinish:
		var p FinishPayload
		if err := json.Unmarshal([]byte(jsonText), &p); err != nil {
			return Action{}, fmt.Errorf("finish json: %w", err)
		}
		return Action{Kind: KindFinish, Finish: &p}, nil
	case KindFilesystem:
		var payload FilesystemPayload
		if err := json.Unmarshal([]byte(jsonText), &payload); err != nil {
			return Action{}, fmt.Errorf("filesystem json: %w", err)
		}
		if strings.TrimSpace(payload.Method) == "" {
			return Action{}, fmt.Errorf("filesystem json: method is required")
		}
		if strings.TrimSpace(payload.Path) == "" {
			return Action{}, fmt.Errorf("filesystem json: path is required")
		}
		if strings.EqualFold(strings.TrimSpace(payload.Method), "read_range") {
			if payload.StartLine <= 0 {
				return Action{}, fmt.Errorf("filesystem json: read_range.start_line must start from 1")
			}
			if payload.LineCount <= 0 {
				return Action{}, fmt.Errorf("filesystem json: read_range.line_count must be > 0")
			}
		}
		return Action{Kind: KindFilesystem, Filesystem: &payload}, nil
	case KindTerminal:
		var payload TerminalPayload
		if err := json.Unmarshal([]byte(jsonText), &payload); err != nil {
			return Action{}, fmt.Errorf("terminal json: %w", err)
		}
		if strings.TrimSpace(payload.Content) == "" {
			return Action{}, fmt.Errorf("terminal json: content is required")
		}
		hasPID := payload.PID > 0
		hasType := strings.TrimSpace(payload.TerminalType) != ""
		if hasPID == hasType {
			return Action{}, fmt.Errorf("terminal json: exactly one of pid or terminal_type is required")
		}
		return Action{Kind: KindTerminal, Terminal: &payload}, nil
	case KindPatch:
		var p PatchPayload
		if err := json.Unmarshal([]byte(jsonText), &p); err != nil {
			return Action{}, fmt.Errorf("patch json: %w", err)
		}
		return Action{Kind: KindPatch, Patch: &p}, nil
	case KindAddChild:
		var p AddChildPayload
		if err := json.Unmarshal([]byte(jsonText), &p); err != nil {
			return Action{}, fmt.Errorf("add_child json: %w", err)
		}
		if strings.TrimSpace(p.Summary) == "" {
			return Action{}, fmt.Errorf("add_child.summary is required")
		}
		return Action{Kind: KindAddChild, AddChild: &p}, nil
	case KindSay:
		var p SayPayload
		if err := json.Unmarshal([]byte(jsonText), &p); err != nil {
			return Action{}, fmt.Errorf("say json: %w", err)
		}
		if p.TargetTaskID <= 0 {
			return Action{}, fmt.Errorf("invalid say.target_task_id")
		}
		if strings.TrimSpace(p.Message) == "" {
			return Action{}, fmt.Errorf("say.message is empty")
		}
		return Action{Kind: KindSay, Say: &p}, nil
	case KindStop:
		var p StopPayload
		if err := json.Unmarshal([]byte(jsonText), &p); err != nil {
			return Action{}, fmt.Errorf("stop json: %w", err)
		}
		return Action{Kind: KindStop, Stop: &p}, nil
	case KindKill:
		var p KillPayload
		if err := json.Unmarshal([]byte(jsonText), &p); err != nil {
			return Action{}, fmt.Errorf("kill json: %w", err)
		}
		return Action{Kind: KindKill, Kill: &p}, nil
	default:
		return Action{}, fmt.Errorf("unsupported action kind: %q", kind)
	}
}

func extractFencedBlocks(s string) []fencedBlock {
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
