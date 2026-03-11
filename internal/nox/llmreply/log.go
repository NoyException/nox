package llmreply

import (
	"fmt"
	"strings"
)

type LocalLogKind string

const (
	LocalLogKindToolResult LocalLogKind = "r"
	LocalLogKindToolError  LocalLogKind = "e"
)

type ActionLogKind string

const (
	ActionLogKindResult ActionLogKind = "A"
	ActionLogKindError  ActionLogKind = "A"
)

func oneLine(s string) string {
	s = strings.TrimSpace(s)
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.Join(strings.Fields(s), " ")
	return s
}

func AppendNumberedLog(items []string, kind LocalLogKind, text string) []string {
	text = oneLine(text)
	if text == "" {
		return items
	}
	return append(items, fmt.Sprintf("%s%d %s", kind, nextLocalLogIndex(items, kind), text))
}

func nextLocalLogIndex(items []string, kind LocalLogKind) int {
	maxID := 0
	for _, item := range items {
		parsedKind, parsedID, _, ok := ParseNumberedLog(item)
		if !ok || parsedKind != kind {
			continue
		}
		if parsedID > maxID {
			maxID = parsedID
		}
	}
	return maxID + 1
}

func ParseNumberedLog(s string) (kind LocalLogKind, id int, body string, ok bool) {
	s = strings.TrimSpace(s)
	if len(s) < 3 {
		return "", 0, "", false
	}
	prefix := s[0]
	if prefix != 'r' && prefix != 'e' && prefix != 'm' {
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
	return LocalLogKind(prefix), parsed, strings.TrimSpace(s[space+1:]), true
}

func PruneNumberedLogs(items []string, removable map[string]struct{}) []string {
	if len(items) == 0 || len(removable) == 0 {
		return items
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		kind, id, _, ok := ParseNumberedLog(item)
		if ok {
			if _, drop := removable[fmt.Sprintf("%s%d", kind, id)]; drop {
				continue
			}
		}
		out = append(out, item)
	}
	return out
}

func FormatActionLog(kind ActionLogKind, actionID uint64, text string) string {
	text = strings.TrimSpace(text)
	if actionID == 0 || text == "" {
		return ""
	}
	return fmt.Sprintf("%s%d: %s", kind, actionID, text)
}

func ParseActionLog(s string) (kind ActionLogKind, actionID uint64, body string, ok bool) {
	s = strings.TrimSpace(s)
	if len(s) < 4 {
		return "", 0, "", false
	}
	prefix := s[0]
	if prefix != 'A' {
		return "", 0, "", false
	}
	colon := strings.IndexByte(s, ':')
	if colon <= 1 {
		return "", 0, "", false
	}
	var parsed uint64
	if _, err := fmt.Sscanf(s[1:colon], "%d", &parsed); err != nil || parsed == 0 {
		return "", 0, "", false
	}
	return ActionLogKindResult, parsed, strings.TrimSpace(s[colon+1:]), true
}

func NormalizeActionLogRef(token string) (string, bool) {
	token = strings.ToUpper(strings.TrimSpace(token))
	if len(token) < 2 {
		return "", false
	}
	if token[0] != 'A' {
		return "", false
	}
	var parsed uint64
	if _, err := fmt.Sscanf(token[1:], "%d", &parsed); err != nil || parsed == 0 {
		return "", false
	}
	return fmt.Sprintf("A%d", parsed), true
}

func UpsertActionLog(items []string, kind ActionLogKind, actionID uint64, text string) []string {
	entry := FormatActionLog(kind, actionID, text)
	if entry == "" {
		return items
	}
	ref := fmt.Sprintf("%s%d", kind, actionID)
	out := make([]string, 0, len(items)+1)
	replaced := false
	for _, item := range items {
		existingKind, existingID, _, ok := ParseActionLog(item)
		if ok && fmt.Sprintf("%s%d", existingKind, existingID) == ref {
			if !replaced {
				out = append(out, entry)
				replaced = true
			}
			continue
		}
		out = append(out, item)
	}
	if !replaced {
		out = append(out, entry)
	}
	return out
}

func PruneActionLogs(items []string, removable map[string]struct{}) []string {
	if len(items) == 0 || len(removable) == 0 {
		return items
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		kind, actionID, _, ok := ParseActionLog(item)
		if ok {
			if _, drop := removable[fmt.Sprintf("%s%d", kind, actionID)]; drop {
				continue
			}
		}
		out = append(out, item)
	}
	return out
}
