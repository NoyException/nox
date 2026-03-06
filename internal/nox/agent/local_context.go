package agent

import (
	"fmt"
	"strings"

	"github.com/nox/internal/nox/event"
)

type LocalContext struct {
	ToolDeltas   []string                `json:"tool_deltas,omitempty"`
	ToolResults  []string                `json:"tool_results,omitempty"`
	ReasoningMem []string                `json:"reasoning_mem,omitempty"`
	ChildStatus  map[string]event.Status `json:"child_status,omitempty"`
	SelfStatus   event.Status            `json:"self_status,omitempty"`

	// LLMParseErrors records recent parse/validation failures of LLM replies.
	// It is included in the next system prompt so the model can self-correct its format.
	LLMParseErrors []string `json:"llm_parse_errors,omitempty"`
}

type localLogKind string

const (
	localLogKindToolDelta  localLogKind = "d"
	localLogKindToolResult localLogKind = "r"
	localLogKindReasoning  localLogKind = "m"
)

func appendNumberedLog(items []string, kind localLogKind, text string) []string {
	text = oneLine(text)
	if text == "" {
		return items
	}
	return append(items, fmt.Sprintf("%s%d %s", kind, nextLocalLogIndex(items, kind), text))
}

func nextLocalLogIndex(items []string, kind localLogKind) int {
	maxID := 0
	for _, item := range items {
		parsedKind, parsedID, _, ok := parseNumberedLog(item)
		if !ok || parsedKind != kind {
			continue
		}
		if parsedID > maxID {
			maxID = parsedID
		}
	}
	return maxID + 1
}

func parseNumberedLog(s string) (kind localLogKind, id int, body string, ok bool) {
	s = strings.TrimSpace(s)
	if len(s) < 3 {
		return "", 0, "", false
	}
	prefix := s[0]
	if prefix != 'd' && prefix != 'r' && prefix != 'm' {
		return "", 0, "", false
	}
	space := strings.IndexByte(s, ' ')
	if space <= 1 {
		return "", 0, "", false
	}
	var parsed int
	if _, err := fmt.Sscanf(s[1:space], "%d", &parsed); err != nil || parsed <= 0 {
		return "", 0, "", false
	}
	return localLogKind(prefix), parsed, strings.TrimSpace(s[space+1:]), true
}

func pruneNumberedLogs(items []string, removable map[string]struct{}) []string {
	if len(items) == 0 || len(removable) == 0 {
		return items
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		kind, id, _, ok := parseNumberedLog(item)
		if ok {
			if _, drop := removable[fmt.Sprintf("%s%d", kind, id)]; drop {
				continue
			}
		}
		out = append(out, item)
	}
	return out
}
