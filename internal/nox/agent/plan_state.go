package agent

import (
	"strings"

	"github.com/nox/internal/nox/event"
)

func applyPlanUpdateOutput(lc *LocalContext, p event.ActionProgressPayload) bool {
	if lc == nil || p.Output == nil {
		return false
	}
	raw, ok := p.Output["plan"]
	if !ok {
		return false
	}
	next, ok := planStateFromOutput(raw)
	if !ok {
		return false
	}
	lc.PlanState = next
	markPlanStatusUpdate(lc)
	return true
}

func planStateFromOutput(raw any) (PlanState, bool) {
	metaMap, ok := raw.(map[string]any)
	if !ok {
		return PlanState{}, false
	}
	rawItems, ok := metaMap["items"]
	if !ok {
		return PlanState{}, true
	}
	itemsAny, ok := rawItems.([]any)
	if !ok {
		if typed, ok := rawItems.([]map[string]any); ok {
			itemsAny = make([]any, 0, len(typed))
			for _, item := range typed {
				itemsAny = append(itemsAny, item)
			}
		} else {
			return PlanState{}, false
		}
	}
	items := make([]PlanItemState, 0, len(itemsAny))
	for _, rawItem := range itemsAny {
		itemMap, ok := rawItem.(map[string]any)
		if !ok {
			continue
		}
		step, _ := itemMap["step"].(string)
		status, _ := itemMap["status"].(string)
		note, _ := itemMap["note"].(string)
		step = strings.TrimSpace(step)
		status = strings.TrimSpace(status)
		note = strings.TrimSpace(note)
		if step == "" || status == "" {
			continue
		}
		items = append(items, PlanItemState{
			Step:   step,
			Status: status,
			Note:   note,
		})
	}
	return PlanState{Items: items}, true
}
