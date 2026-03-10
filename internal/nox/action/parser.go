package action

import (
	"fmt"
	"strings"
	"sync/atomic"
)

var nextParseBatchID uint64

type fencedBlock struct {
	kind string
	body string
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
	batchID := fmt.Sprintf("batch-%d", atomic.AddUint64(&nextParseBatchID, 1))
	for _, b := range blocks {
		act, err := ParseActionBlock(b.kind, b.body)
		if err != nil {
			errs = append(errs, err.Error())
			continue
		}
		act.RawText = strings.TrimSpace("```" + b.kind + "\n" + b.body + "\n```")
		act.BatchID = batchID
		out = append(out, act)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no valid actions parsed: %s", strings.Join(errs, "; "))
	}
	return out, nil
}

func ParseActionBlock(kind, body string) (Action, error) {
	kind = strings.TrimSpace(strings.ToLower(kind))
	body = strings.TrimSpace(body)
	if kind == "" {
		return Action{}, fmt.Errorf("missing action kind")
	}
	return parseFieldActionBlock(ActionKind(kind), body)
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
			out = append(out, fencedBlock{kind: kind, body: strings.TrimSpace(strings.Join(buf, "\n"))})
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
