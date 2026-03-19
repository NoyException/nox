package dispatch

import (
	"fmt"
	"strings"

	"github.com/nox/internal/nox/action"
	"go.starlark.net/starlark"
)

var allowedPlanStatuses = map[string]string{
	"pending":    "Pending",
	"inprogress": "InProgress",
	"done":       "Done",
	"blocked":    "Blocked",
	"cancelled":  "Cancelled",
}

type scriptPlanItem struct {
	Step   string
	Status string
	Note   string
}

type scriptPlanState struct {
	Items []scriptPlanItem
}

func (s *scriptPlanState) outputMap() map[string]any {
	if s == nil || len(s.Items) == 0 {
		return nil
	}
	items := make([]map[string]any, 0, len(s.Items))
	for _, item := range s.Items {
		entry := map[string]any{
			"step":   item.Step,
			"status": item.Status,
		}
		if strings.TrimSpace(item.Note) != "" {
			entry["note"] = item.Note
		}
		items = append(items, entry)
	}
	return map[string]any{"items": items}
}

func (s *scriptPlanState) allFinished() bool {
	if s == nil || len(s.Items) == 0 {
		return true
	}
	for _, item := range s.Items {
		switch item.Status {
		case "Done", "Blocked", "Cancelled":
			continue
		default:
			return false
		}
	}
	return true
}

func (e *scriptExecutor) builtinPlanCreate(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var rawItems *starlark.List
	if err := starlark.UnpackArgs("plan.create", args, kwargs, "items", &rawItems); err != nil {
		return nil, err
	}
	if rawItems == nil || rawItems.Len() == 0 {
		return starlarkErrOnly(fmt.Errorf("plan.create: items must contain at least one step"))
	}
	if len(e.plan.Items) > 0 && !e.plan.allFinished() {
		return starlarkErrOnly(fmt.Errorf("plan.create: current plan is still active; finish or block every existing step before creating a new plan"))
	}
	items := make([]scriptPlanItem, 0, rawItems.Len())
	for i := 0; i < rawItems.Len(); i++ {
		text, ok := starlark.AsString(rawItems.Index(i))
		if !ok {
			return starlarkErrOnly(fmt.Errorf("plan.create: item %d must be a string", i+1))
		}
		text = strings.TrimSpace(text)
		if text == "" {
			return starlarkErrOnly(fmt.Errorf("plan.create: item %d is empty", i+1))
		}
		items = append(items, scriptPlanItem{Step: text, Status: "Pending"})
	}
	e.plan.Items = items
	return starlarkErrOnly(nil)
}

func (e *scriptExecutor) builtinPlanUpdate(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var step int
	var statusText string
	if err := starlark.UnpackArgs("plan.update", args, kwargs, "step", &step, "status", &statusText); err != nil {
		return nil, err
	}
	if len(e.plan.Items) == 0 {
		return starlarkErrOnly(fmt.Errorf("plan.update: no active plan"))
	}
	if step <= 0 || step > len(e.plan.Items) {
		return starlarkErrOnly(fmt.Errorf("plan.update: step must be between 1 and %d", len(e.plan.Items)))
	}
	status, ok := allowedPlanStatuses[strings.ToLower(strings.TrimSpace(statusText))]
	if !ok {
		return starlarkErrOnly(fmt.Errorf("plan.update: status must be one of Pending, InProgress, Done, Blocked, Cancelled"))
	}
	e.plan.Items[step-1].Status = status
	return starlarkErrOnly(nil)
}

func planStateFromScriptPayload(items []action.ScriptPlanItem) scriptPlanState {
	if len(items) == 0 {
		return scriptPlanState{}
	}
	out := make([]scriptPlanItem, 0, len(items))
	for _, item := range items {
		step := strings.TrimSpace(item.Step)
		status := strings.TrimSpace(item.Status)
		if step == "" || status == "" {
			continue
		}
		out = append(out, scriptPlanItem{
			Step:   step,
			Status: status,
			Note:   strings.TrimSpace(item.Note),
		})
	}
	return scriptPlanState{Items: out}
}
