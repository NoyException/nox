package action

import (
	"fmt"
	"strconv"
	"strings"
)

func parseFieldActionBlock(kind ActionKind, text string) (Action, error) {
	fields, err := parseFieldMap(text)
	if err != nil {
		return Action{}, err
	}

	switch kind {
	case KindFilesystem:
		if err := rejectUnknownFields(fields, "method", "path", "start_line", "line_count", "filename_regex", "content", "content_regex", "exclude", "recurse"); err != nil {
			return Action{}, fmt.Errorf("filesystem: %w", err)
		}
		method, ok, err := singleField(fields, "method")
		if err != nil {
			return Action{}, fmt.Errorf("filesystem: %w", err)
		}
		if !ok || strings.TrimSpace(method) == "" {
			return Action{}, fmt.Errorf("filesystem: method is required")
		}
		paths := nonEmptyRepeatedFields(fields, "path")
		if len(paths) == 0 {
			return Action{}, fmt.Errorf("filesystem: path is required")
		}
		payload := FilesystemPayload{Method: method, Path: paths[0], Paths: append([]string(nil), paths...)}
		if payload.StartLine, err = optionalIntField(fields, "start_line"); err != nil {
			return Action{}, fmt.Errorf("filesystem: %w", err)
		}
		if payload.LineCount, err = optionalIntField(fields, "line_count"); err != nil {
			return Action{}, fmt.Errorf("filesystem: %w", err)
		}
		if recurse, ok, err := optionalBoolValue(fields, "recurse"); err != nil {
			return Action{}, fmt.Errorf("filesystem: %w", err)
		} else if ok {
			payload.Recurse = &recurse
		}
		payload.FilenameRegex, _ = optionalStringField(fields, "filename_regex")
		payload.Contents = nonEmptyRepeatedFields(fields, "content")
		payload.ContentRegexes = nonEmptyRepeatedFields(fields, "content_regex")
		payload.Excludes = nonEmptyRepeatedFields(fields, "exclude")
		switch strings.ToLower(strings.TrimSpace(payload.Method)) {
		case "read_range":
			if len(payload.Paths) != 1 {
				return Action{}, fmt.Errorf("filesystem: read_range requires exactly one path")
			}
			if payload.StartLine <= 0 {
				return Action{}, fmt.Errorf("filesystem: read_range.start_line must start from 1")
			}
			if payload.LineCount <= 0 {
				return Action{}, fmt.Errorf("filesystem: read_range.line_count must be > 0")
			}
			if len(payload.Excludes) > 0 {
				return Action{}, fmt.Errorf("filesystem: read_range does not support exclude")
			}
		case "list":
			if len(payload.Contents) > 0 {
				return Action{}, fmt.Errorf("filesystem: list does not support content")
			}
		case "search":
			if strings.TrimSpace(payload.FilenameRegex) != "" {
				return Action{}, fmt.Errorf("filesystem: search does not support filename_regex")
			}
			if len(payload.Contents) == 0 && len(payload.ContentRegexes) == 0 {
				return Action{}, fmt.Errorf("filesystem: search requires at least one content or content_regex field")
			}
		default:
			return Action{}, fmt.Errorf("filesystem: method must be one of list, read_range, search")
		}
		return Action{Kind: KindFilesystem, Filesystem: &payload}, nil

	case KindTerminal:
		if err := rejectUnknownFields(fields, "content", "pid", "terminal_type"); err != nil {
			return Action{}, fmt.Errorf("terminal: %w", err)
		}
		content, ok, err := singleField(fields, "content")
		if err != nil {
			return Action{}, fmt.Errorf("terminal: %w", err)
		}
		if !ok || strings.TrimSpace(content) == "" {
			return Action{}, fmt.Errorf("terminal: content is required")
		}
		payload := TerminalPayload{Content: content}
		if payload.PID, err = optionalIntField(fields, "pid"); err != nil {
			return Action{}, fmt.Errorf("terminal: %w", err)
		}
		payload.TerminalType, _ = optionalStringField(fields, "terminal_type")
		hasPID := payload.PID > 0
		hasType := strings.TrimSpace(payload.TerminalType) != ""
		if hasPID == hasType {
			return Action{}, fmt.Errorf("terminal: exactly one of pid or terminal_type is required")
		}
		return Action{Kind: KindTerminal, Terminal: &payload}, nil

	case KindApplyPatch:
		if err := rejectUnknownFields(fields, "content"); err != nil {
			return Action{}, fmt.Errorf("apply_patch: %w", err)
		}
		content, ok, err := singleField(fields, "content")
		if err != nil {
			return Action{}, fmt.Errorf("apply_patch: %w", err)
		}
		if !ok || strings.TrimSpace(content) == "" {
			return Action{}, fmt.Errorf("apply_patch: content is required")
		}
		return Action{Kind: KindApplyPatch, ApplyPatch: &ApplyPatchPayload{Content: content}}, nil

	case KindTask:
		if err := rejectUnknownFields(fields, "method", "task_id", "summary", "acceptance", "priority", "deps", "ref", "dep_refs", "scope_path", "scope_perms", "scope_network", "splittable", "note"); err != nil {
			return Action{}, fmt.Errorf("task: %w", err)
		}
		method, ok, err := singleField(fields, "method")
		if err != nil {
			return Action{}, fmt.Errorf("task: %w", err)
		}
		if !ok || strings.TrimSpace(method) == "" {
			return Action{}, fmt.Errorf("task: method is required")
		}
		payload := TaskPayload{Method: strings.TrimSpace(method)}
		if payload.TaskID, err = optionalUint64Field(fields, "task_id"); err != nil {
			return Action{}, fmt.Errorf("task: %w", err)
		}
		payload.Summary, _ = optionalStringField(fields, "summary")
		payload.Acceptance, _ = optionalStringField(fields, "acceptance")
		payload.Priority, _ = optionalStringField(fields, "priority")
		payload.Ref, _ = optionalStringField(fields, "ref")
		if deps, err := csvUint64List(fields, "deps"); err != nil {
			return Action{}, fmt.Errorf("task: %w", err)
		} else {
			payload.Deps = deps
		}
		if depRefs, err := csvStringList(fields, "dep_refs"); err != nil {
			return Action{}, fmt.Errorf("task: %w", err)
		} else {
			payload.DepRefs = depRefs
		}
		if splittable, ok, err := optionalBoolValue(fields, "splittable"); err != nil {
			return Action{}, fmt.Errorf("task: %w", err)
		} else if ok {
			payload.Splittable = &splittable
		}
		if notes := repeatedFields(fields, "note"); len(notes) > 0 {
			payload.Notes = notes
		}
		if scope := buildScopeValue(fields); len(scope) > 0 {
			payload.Scope = scope
		}
		switch payload.Method {
		case "add_child":
			if strings.TrimSpace(payload.Summary) == "" {
				return Action{}, fmt.Errorf("task: add_child.summary is required")
			}
		case "patch":
			if payload.TaskID == 0 {
				return Action{}, fmt.Errorf("task: patch.task_id is required")
			}
		case "delete":
			if payload.TaskID == 0 {
				return Action{}, fmt.Errorf("task: delete.task_id is required")
			}
		default:
			return Action{}, fmt.Errorf("task: method must be one of add_child, patch, delete")
		}
		return Action{Kind: KindTask, Task: &payload}, nil

	case KindSay:
		if err := rejectUnknownFields(fields, "message", "target_task_id"); err != nil {
			return Action{}, fmt.Errorf("say: %w", err)
		}
		message, ok, err := singleField(fields, "message")
		if err != nil {
			return Action{}, fmt.Errorf("say: %w", err)
		}
		if !ok || strings.TrimSpace(message) == "" {
			return Action{}, fmt.Errorf("say: message is required")
		}
		payload := SayPayload{Message: message}
		if target, ok, err := optionalUint64Value(fields, "target_task_id"); err != nil {
			return Action{}, fmt.Errorf("say: %w", err)
		} else if ok {
			payload.TargetTaskID = target
		}
		return Action{Kind: KindSay, Say: &payload}, nil

	case KindStop:
		if err := rejectUnknownFields(fields, "target_task_id", "reason"); err != nil {
			return Action{}, fmt.Errorf("stop: %w", err)
		}
		payload := StopPayload{}
		payload.Reason, _ = optionalStringField(fields, "reason")
		if target, ok, err := optionalUint64Value(fields, "target_task_id"); err != nil {
			return Action{}, fmt.Errorf("stop: %w", err)
		} else if ok {
			payload.TargetTaskID = target
		}
		return Action{Kind: KindStop, Stop: &payload}, nil

	case KindKill:
		if err := rejectUnknownFields(fields, "target_task_id", "reason"); err != nil {
			return Action{}, fmt.Errorf("kill: %w", err)
		}
		payload := KillPayload{}
		payload.Reason, _ = optionalStringField(fields, "reason")
		if target, ok, err := optionalUint64Value(fields, "target_task_id"); err != nil {
			return Action{}, fmt.Errorf("kill: %w", err)
		} else if ok {
			payload.TargetTaskID = target
		}
		return Action{Kind: KindKill, Kill: &payload}, nil

	case KindDurable:
		if err := rejectUnknownFields(fields, "method", "objective", "assumption_id", "decision_id", "thread_id", "text", "basis", "reason", "resolution"); err != nil {
			return Action{}, fmt.Errorf("durable: %w", err)
		}
		method, ok, err := singleField(fields, "method")
		if err != nil {
			return Action{}, fmt.Errorf("durable: %w", err)
		}
		if !ok || strings.TrimSpace(method) == "" {
			return Action{}, fmt.Errorf("durable: method is required")
		}
		payload := DurablePayload{Method: DurableMethod(strings.TrimSpace(method))}
		payload.Objective, _ = optionalStringField(fields, "objective")
		payload.AssumptionID, _ = optionalStringField(fields, "assumption_id")
		payload.DecisionID, _ = optionalStringField(fields, "decision_id")
		payload.ThreadID, _ = optionalStringField(fields, "thread_id")
		payload.Text, _ = optionalStringField(fields, "text")
		payload.Basis, _ = optionalStringField(fields, "basis")
		payload.Reason, _ = optionalStringField(fields, "reason")
		payload.Resolution, _ = optionalStringField(fields, "resolution")
		if err := validateDurablePayload(payload); err != nil {
			return Action{}, fmt.Errorf("durable: %w", err)
		}
		return Action{Kind: KindDurable, Durable: &payload}, nil
	}

	return Action{}, fmt.Errorf("unsupported action kind: %q", kind)
}

func validateDurablePayload(payload DurablePayload) error {
	switch payload.Method {
	case DurableMethodSetObjective:
		if strings.TrimSpace(payload.Objective) == "" {
			return fmt.Errorf("set_objective requires objective")
		}
	case DurableMethodAddAssumption:
		if strings.TrimSpace(payload.Text) == "" {
			return fmt.Errorf("add_assumption requires text")
		}
	case DurableMethodValidateAssumption:
		if strings.TrimSpace(payload.AssumptionID) == "" {
			return fmt.Errorf("validate_assumption requires assumption_id")
		}
	case DurableMethodInvalidateAssumption:
		if strings.TrimSpace(payload.AssumptionID) == "" {
			return fmt.Errorf("invalidate_assumption requires assumption_id")
		}
		if strings.TrimSpace(payload.Reason) == "" {
			return fmt.Errorf("invalidate_assumption requires reason")
		}
	case DurableMethodAcceptDecision:
		if strings.TrimSpace(payload.Text) == "" || strings.TrimSpace(payload.Basis) == "" {
			return fmt.Errorf("accept_decision requires text and basis")
		}
	case DurableMethodRejectDecision:
		if strings.TrimSpace(payload.Text) == "" || strings.TrimSpace(payload.Reason) == "" {
			return fmt.Errorf("reject_decision requires text and reason")
		}
	case DurableMethodRetractDecision:
		if strings.TrimSpace(payload.DecisionID) == "" || strings.TrimSpace(payload.Reason) == "" {
			return fmt.Errorf("retract_decision requires decision_id and reason")
		}
	case DurableMethodAddThread:
		if strings.TrimSpace(payload.Text) == "" {
			return fmt.Errorf("add_thread requires text")
		}
	case DurableMethodResolveThread:
		if strings.TrimSpace(payload.ThreadID) == "" || strings.TrimSpace(payload.Resolution) == "" {
			return fmt.Errorf("resolve_thread requires thread_id and resolution")
		}
	case DurableMethodDropThread:
		if strings.TrimSpace(payload.ThreadID) == "" || strings.TrimSpace(payload.Reason) == "" {
			return fmt.Errorf("drop_thread requires thread_id and reason")
		}
	default:
		return fmt.Errorf("unsupported durable method %q", payload.Method)
	}
	return nil
}

func optionalStringField(fields fieldMap, key string) (string, bool) {
	value, ok, err := singleField(fields, key)
	if err != nil {
		return "", false
	}
	return value, ok
}

func optionalIntField(fields fieldMap, key string) (int, error) {
	value, ok, err := singleField(fields, key)
	if err != nil {
		return 0, err
	}
	if !ok || strings.TrimSpace(value) == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil {
		return 0, fmt.Errorf("field %q must be a decimal integer", key)
	}
	return n, nil
}

func optionalUint64Field(fields fieldMap, key string) (uint64, error) {
	value, ok, err := singleField(fields, key)
	if err != nil {
		return 0, err
	}
	if !ok || strings.TrimSpace(value) == "" {
		return 0, nil
	}
	n, err := strconv.ParseUint(strings.TrimSpace(value), 10, 64)
	if err != nil {
		return 0, fmt.Errorf("field %q must be a decimal integer", key)
	}
	return n, nil
}

func optionalUint64Value(fields fieldMap, key string) (uint64, bool, error) {
	value, ok, err := singleField(fields, key)
	if err != nil {
		return 0, false, err
	}
	if !ok || strings.TrimSpace(value) == "" {
		return 0, false, nil
	}
	n, err := strconv.ParseUint(strings.TrimSpace(value), 10, 64)
	if err != nil {
		return 0, false, fmt.Errorf("field %q must be a decimal integer", key)
	}
	return n, true, nil
}

func requiredUint64Field(fields fieldMap, key string) (uint64, bool, error) {
	return optionalUint64Value(fields, key)
}

func optionalBoolValue(fields fieldMap, key string) (bool, bool, error) {
	value, ok, err := singleField(fields, key)
	if err != nil {
		return false, false, err
	}
	if !ok || strings.TrimSpace(value) == "" {
		return false, false, nil
	}
	switch strings.TrimSpace(value) {
	case "true":
		return true, true, nil
	case "false":
		return false, true, nil
	default:
		return false, false, fmt.Errorf("field %q must be true or false", key)
	}
}

func mergedUint64List(fields fieldMap, repeatedKey, csvKey string) ([]uint64, error) {
	out := make([]uint64, 0)
	for _, item := range repeatedFields(fields, repeatedKey) {
		n, err := strconv.ParseUint(strings.TrimSpace(item), 10, 64)
		if err != nil {
			return nil, fmt.Errorf("field %q must contain decimal integers", repeatedKey)
		}
		out = append(out, n)
	}
	if csv, ok, err := singleField(fields, csvKey); err != nil {
		return nil, err
	} else if ok && strings.TrimSpace(csv) != "" {
		for _, part := range strings.Split(csv, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			n, err := strconv.ParseUint(part, 10, 64)
			if err != nil {
				return nil, fmt.Errorf("field %q must contain decimal integers", csvKey)
			}
			out = append(out, n)
		}
	}
	return out, nil
}

func csvUint64List(fields fieldMap, key string) ([]uint64, error) {
	out := make([]uint64, 0)
	csv, ok, err := singleField(fields, key)
	if err != nil {
		return nil, err
	}
	if !ok || strings.TrimSpace(csv) == "" {
		return out, nil
	}
	for _, part := range strings.Split(csv, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		n, err := strconv.ParseUint(part, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("field %q must contain decimal integers", key)
		}
		out = append(out, n)
	}
	return out, nil
}

func csvStringList(fields fieldMap, key string) ([]string, error) {
	out := make([]string, 0)
	csv, ok, err := singleField(fields, key)
	if err != nil {
		return nil, err
	}
	if !ok || strings.TrimSpace(csv) == "" {
		return out, nil
	}
	for _, part := range strings.Split(csv, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		out = append(out, part)
	}
	return out, nil
}

func buildScopeValue(fields fieldMap) map[string]any {
	scope := map[string]any{}
	if paths := repeatedFields(fields, "scope_path"); len(paths) > 0 {
		scope["paths"] = paths
	}
	if perms, ok, err := singleField(fields, "scope_perms"); err == nil && ok && strings.TrimSpace(perms) != "" {
		scope["perms"] = perms
	}
	if network, ok, err := singleField(fields, "scope_network"); err == nil && ok && strings.TrimSpace(network) != "" {
		scope["network"] = network
	}
	return scope
}

func assignOptionalStringField(dst map[string]any, dstKey string, fields fieldMap, fieldKey string) {
	value, ok, err := singleField(fields, fieldKey)
	if err != nil || !ok || strings.TrimSpace(value) == "" {
		return
	}
	dst[dstKey] = value
}
