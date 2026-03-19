package agent

import (
	"fmt"
	"strings"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/action/tool"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/llmreply"
)

type scriptNoxMeta struct {
	Status *llmreply.Status
	Speech string
	Cancel []string
}

func scriptNoxMetaFromProgress(p event.ActionProgressPayload) (scriptNoxMeta, bool, error) {
	if strings.TrimSpace(p.Kind) != string(action.KindScript) {
		return scriptNoxMeta{}, false, nil
	}
	progressStatus := strings.TrimSpace(p.Status)
	if progressStatus != "completed" && progressStatus != string(tool.StatusErrored) {
		return scriptNoxMeta{}, false, nil
	}
	raw, ok := p.Output["nox"]
	if !ok {
		return scriptNoxMeta{}, false, nil
	}
	metaMap, ok := raw.(map[string]any)
	if !ok {
		return scriptNoxMeta{}, true, fmt.Errorf("invalid script nox metadata")
	}

	var status *llmreply.Status
	if rawStatus, ok := metaMap["status"].(map[string]any); ok {
		stateText, _ := rawStatus["state"].(string)
		state, err := llmreply.ParseStatusState(strings.TrimSpace(stateText))
		if err != nil {
			return scriptNoxMeta{}, true, fmt.Errorf("invalid script nox status.state %q", strings.TrimSpace(stateText))
		}
		summary, _ := rawStatus["summary"].(string)
		summary = strings.TrimSpace(summary)
		if summary == "" {
			return scriptNoxMeta{}, true, fmt.Errorf("missing script nox status.summary")
		}
		status = &llmreply.Status{State: state, Summary: summary}
	}

	meta := scriptNoxMeta{
		Status: status,
		Speech: strings.TrimSpace(stringValue(metaMap["speech"])),
		Cancel: stringListValue(metaMap["cancel"]),
	}
	return meta, true, nil
}

func stringValue(v any) string {
	s, _ := v.(string)
	return s
}

func stringListValue(v any) []string {
	items, ok := v.([]any)
	if !ok {
		if existing, ok := v.([]string); ok {
			return append([]string(nil), existing...)
		}
		return nil
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		text, ok := item.(string)
		if !ok {
			continue
		}
		text = strings.TrimSpace(text)
		if text == "" {
			continue
		}
		out = append(out, text)
	}
	return out
}
