package dispatch

import (
	"fmt"
	"strings"

	"github.com/nox/internal/nox/action"
	"go.starlark.net/starlark"
)

func (s *scriptExecutor) builtinTaskAddChild(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var summary string
	acceptance := ""
	priority := "P2"
	var depsVal starlark.Value = starlark.None
	var scopeVal starlark.Value = starlark.None
	var splittableVal starlark.Value = starlark.None
	if err := starlark.UnpackArgs("task.add_child", args, kwargs,
		"summary", &summary,
		"acceptance?", &acceptance,
		"priority?", &priority,
		"deps?", &depsVal,
		"scope?", &scopeVal,
		"splittable?", &splittableVal,
	); err != nil {
		return nil, err
	}
	if err := s.consumeMethodQuota("task.add_child"); err != nil {
		return starlarkValueAndErr(starlark.MakeInt(0), err)
	}
	deps, err := starlarkValueToTaskIDs(depsVal)
	if err != nil {
		return nil, fmt.Errorf("task.add_child: %w", err)
	}
	scope, err := starlarkValueToScope(scopeVal)
	if err != nil {
		return nil, fmt.Errorf("task.add_child: %w", err)
	}
	splittable, err := starlarkValueToOptionalBool(splittableVal)
	if err != nil {
		return nil, fmt.Errorf("task.add_child: %w", err)
	}
	outcome, err := s.executeActionNow(action.NewTaskAction(action.TaskPayload{
		Method:     "add_child",
		Summary:    summary,
		Acceptance: acceptance,
		Priority:   priority,
		Deps:       deps,
		Scope:      scope,
		Splittable: splittable,
	}))
	if err != nil {
		return starlarkValueAndErr(starlark.MakeInt(0), err)
	}
	if errText := outcome.errString(); errText != "" {
		return starlarkValueAndErr(starlark.MakeInt(0), fmt.Errorf("%s", errText))
	}
	var taskID int64
	if created := outcome.outputValue("task_id"); created != nil {
		if value, ok := created.(float64); ok {
			taskID = int64(value)
		}
		if value, ok := created.(int64); ok {
			taskID = value
		}
		if value, ok := created.(int); ok {
			taskID = int64(value)
		}
	}
	return starlarkValueAndErr(starlark.MakeInt64(taskID), nil)
}

func (s *scriptExecutor) builtinTaskPatch(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var taskID uint64
	summary := ""
	acceptance := ""
	priority := ""
	var depsVal starlark.Value = starlark.None
	var scopeVal starlark.Value = starlark.None
	note := ""
	var splittableVal starlark.Value = starlark.None
	if err := starlark.UnpackArgs("task.patch", args, kwargs,
		"task_id", &taskID,
		"summary?", &summary,
		"acceptance?", &acceptance,
		"priority?", &priority,
		"deps?", &depsVal,
		"scope?", &scopeVal,
		"note?", &note,
		"splittable?", &splittableVal,
	); err != nil {
		return nil, err
	}
	if err := s.consumeMethodQuota("task.patch"); err != nil {
		return starlarkErrOnly(err)
	}
	deps, err := starlarkValueToTaskIDs(depsVal)
	if err != nil {
		return nil, fmt.Errorf("task.patch: %w", err)
	}
	scope, err := starlarkValueToScope(scopeVal)
	if err != nil {
		return nil, fmt.Errorf("task.patch: %w", err)
	}
	splittable, err := starlarkValueToOptionalBool(splittableVal)
	if err != nil {
		return nil, fmt.Errorf("task.patch: %w", err)
	}
	payload := action.TaskPayload{
		Method:     "patch",
		TaskID:     taskID,
		Summary:    summary,
		Acceptance: acceptance,
		Priority:   priority,
		Deps:       deps,
		Scope:      scope,
		Splittable: splittable,
	}
	if strings.TrimSpace(note) != "" {
		payload.Notes = []string{note}
	}
	outcome, err := s.executeActionNow(action.NewTaskAction(payload))
	if err != nil {
		return starlarkErrOnly(err)
	}
	return starlarkErrOnly(errStringAsError(outcome.errString()))
}

func (s *scriptExecutor) builtinTaskDelete(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var taskID uint64
	if err := starlark.UnpackArgs("task.delete", args, kwargs, "task_id", &taskID); err != nil {
		return nil, err
	}
	if err := s.consumeMethodQuota("task.delete"); err != nil {
		return starlarkErrOnly(err)
	}
	outcome, err := s.executeActionNow(action.NewTaskAction(action.TaskPayload{Method: "delete", TaskID: taskID}))
	if err != nil {
		return starlarkErrOnly(err)
	}
	return starlarkErrOnly(errStringAsError(outcome.errString()))
}

func (s *scriptExecutor) durableBuiltin(method string, fields ...string) *starlark.Builtin {
	return starlark.NewBuiltin("durable."+method, func(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
		values := make([]string, len(fields))
		unpack := make([]any, 0, len(fields)*2)
		for i := range fields {
			unpack = append(unpack, fields[i], &values[i])
		}
		if err := starlark.UnpackArgs("durable."+method, args, kwargs, unpack...); err != nil {
			return nil, err
		}
		if err := s.consumeMethodQuota("durable." + method); err != nil {
			if method == "add_assumption" || method == "accept_decision" || method == "reject_decision" || method == "add_thread" {
				return starlarkValueAndErr(starlark.String(""), err)
			}
			return starlarkErrOnly(err)
		}
		payload := action.DurablePayload{Method: action.DurableMethod(method)}
		for i, field := range fields {
			switch field {
			case "objective":
				payload.Objective = values[i]
			case "text":
				payload.Text = values[i]
			case "assumption_id":
				payload.AssumptionID = values[i]
			case "decision_id":
				payload.DecisionID = values[i]
			case "thread_id":
				payload.ThreadID = values[i]
			case "basis":
				payload.Basis = values[i]
			case "reason":
				payload.Reason = values[i]
			case "resolution":
				payload.Resolution = values[i]
			}
		}
		outcome, err := s.executeActionNow(action.NewDurableAction(payload))
		if err != nil {
			if method == "add_assumption" || method == "accept_decision" || method == "reject_decision" || method == "add_thread" {
				return starlarkValueAndErr(starlark.String(""), err)
			}
			return starlarkErrOnly(err)
		}
		errText := strings.TrimSpace(outcome.errString())
		switch method {
		case "add_assumption":
			return starlarkValueAndErr(starlark.String(stringValue(outcome.outputValue("assumption_id"))), errStringAsError(errText))
		case "accept_decision", "reject_decision":
			return starlarkValueAndErr(starlark.String(stringValue(outcome.outputValue("decision_id"))), errStringAsError(errText))
		case "add_thread":
			return starlarkValueAndErr(starlark.String(stringValue(outcome.outputValue("thread_id"))), errStringAsError(errText))
		default:
			return starlarkErrOnly(errStringAsError(errText))
		}
	})
}

func (s *scriptExecutor) builtinControlSay(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var message string
	var targetTaskID uint64
	if err := starlark.UnpackArgs("control.say", args, kwargs, "message", &message, "target_task_id", &targetTaskID); err != nil {
		return nil, err
	}
	if err := s.consumeMethodQuota("control.say"); err != nil {
		return starlarkErrOnly(err)
	}
	outcome, err := s.executeActionNow(action.NewSayAction(targetTaskID, message))
	if err != nil {
		return starlarkErrOnly(err)
	}
	return starlarkErrOnly(errStringAsError(outcome.errString()))
}

func (s *scriptExecutor) builtinControlStop(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var targetTaskID uint64
	reason := ""
	if err := starlark.UnpackArgs("control.stop", args, kwargs, "target_task_id", &targetTaskID, "reason?", &reason); err != nil {
		return nil, err
	}
	if err := s.consumeMethodQuota("control.stop"); err != nil {
		return starlarkErrOnly(err)
	}
	outcome, err := s.executeActionNow(action.NewStopAction(targetTaskID, reason))
	if err != nil {
		return starlarkErrOnly(err)
	}
	return starlarkErrOnly(errStringAsError(outcome.errString()))
}

func (s *scriptExecutor) builtinControlKill(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var targetTaskID uint64
	reason := ""
	if err := starlark.UnpackArgs("control.kill", args, kwargs, "target_task_id", &targetTaskID, "reason?", &reason); err != nil {
		return nil, err
	}
	if err := s.consumeMethodQuota("control.kill"); err != nil {
		return starlarkErrOnly(err)
	}
	outcome, err := s.executeActionNow(action.NewKillAction(targetTaskID, reason))
	if err != nil {
		return starlarkErrOnly(err)
	}
	return starlarkErrOnly(errStringAsError(outcome.errString()))
}
