package dispatch

import (
	"fmt"
	"strings"

	"github.com/nox/internal/nox/action"
	"go.starlark.net/starlark"
)

func (s *scriptExecutor) builtinCodeReplace(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	return s.runReplace("code.replace", 1, args, kwargs)
}

func (s *scriptExecutor) builtinCodeApplyPatch(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var content string
	if err := starlark.UnpackArgs("code.apply_patch", args, kwargs, "content", &content); err != nil {
		return nil, err
	}
	if err := s.consumeMethodQuota("code.apply_patch"); err != nil {
		return starlarkApplyPatchResult(nil, err)
	}
	outcome, err := s.executeActionNow(action.NewApplyPatchAction(content))
	if err != nil {
		return starlarkApplyPatchResult(nil, err)
	}
	return starlarkApplyPatchResult(outcome.outputValue("results"), errStringAsError(outcome.errString()))
}

func (s *scriptExecutor) builtinCodeTranscode(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var filePath, encodingName string
	if err := starlark.UnpackArgs("code.transcode", args, kwargs, "path", &filePath, "encoding", &encodingName); err != nil {
		return nil, err
	}
	if err := s.consumeMethodQuota("code.transcode"); err != nil {
		return starlarkValueAndErr(starlark.Bool(false), err)
	}
	outcome, err := s.executeActionNow(action.NewCodeWriteAction(action.CodeWritePayload{
		Method:   "transcode",
		Path:     filePath,
		Encoding: encodingName,
	}))
	if err != nil {
		return starlarkValueAndErr(starlark.Bool(false), err)
	}
	return starlarkValueAndErr(starlark.Bool(outcome.errString() == ""), errStringAsError(outcome.errString()))
}

func (s *scriptExecutor) builtinCodeReplaceAll(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	return s.runReplace("code.replace_all", -1, args, kwargs)
}

func (s *scriptExecutor) builtinCodeInsertBefore(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var filePath, text string
	var patternVal starlark.Value
	if err := starlark.UnpackArgs("code.insert_before", args, kwargs, "path", &filePath, "pattern", &patternVal, "text", &text); err != nil {
		return nil, err
	}
	if err := s.consumeMethodQuota("code.insert_before"); err != nil {
		return starlarkValueAndErr(starlark.Bool(false), err)
	}
	patternKind, patternValue, err := starlarkPatternSpec(patternVal)
	if err != nil {
		return nil, fmt.Errorf("code.insert_before: invalid pattern: %w", err)
	}
	outcome, err := s.executeActionNow(action.NewCodeWriteAction(action.CodeWritePayload{
		Method:       "insert_before",
		Path:         filePath,
		Content:      text,
		PatternKind:  patternKind,
		PatternValue: patternValue,
	}))
	if err != nil {
		return starlarkValueAndErr(starlark.Bool(false), err)
	}
	return starlarkValueAndErr(starlark.Bool(outcome.errString() == ""), errStringAsError(outcome.errString()))
}

func (s *scriptExecutor) builtinCodeInsertAfter(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var filePath, text string
	var patternVal starlark.Value
	if err := starlark.UnpackArgs("code.insert_after", args, kwargs, "path", &filePath, "pattern", &patternVal, "text", &text); err != nil {
		return nil, err
	}
	if err := s.consumeMethodQuota("code.insert_after"); err != nil {
		return starlarkValueAndErr(starlark.Bool(false), err)
	}
	patternKind, patternValue, err := starlarkPatternSpec(patternVal)
	if err != nil {
		return nil, fmt.Errorf("code.insert_after: invalid pattern: %w", err)
	}
	outcome, err := s.executeActionNow(action.NewCodeWriteAction(action.CodeWritePayload{
		Method:       "insert_after",
		Path:         filePath,
		Content:      text,
		PatternKind:  patternKind,
		PatternValue: patternValue,
	}))
	if err != nil {
		return starlarkValueAndErr(starlark.Bool(false), err)
	}
	return starlarkValueAndErr(starlark.Bool(outcome.errString() == ""), errStringAsError(outcome.errString()))
}

func (s *scriptExecutor) runReplace(fnName string, count int, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var filePath, new string
	var oldVal starlark.Value
	if err := starlark.UnpackArgs(fnName, args, kwargs, "path", &filePath, "old", &oldVal, "new", &new); err != nil {
		return nil, err
	}
	if err := s.consumeMethodQuota(fnName); err != nil {
		return starlarkValueAndErr(starlark.Bool(false), err)
	}
	method := "replace"
	if count < 0 {
		method = "replace_all"
	}
	payload := action.CodeWritePayload{
		Method: method,
		Path:   filePath,
		New:    new,
	}
	if old, ok := starlark.AsString(oldVal); ok {
		payload.Old = old
	} else {
		patternKind, patternValue, err := starlarkPatternSpec(oldVal)
		if err != nil {
			return nil, fmt.Errorf("%s: invalid old pattern: %w", fnName, err)
		}
		payload.PatternKind = patternKind
		payload.PatternValue = patternValue
	}
	outcome, err := s.executeActionNow(action.NewCodeWriteAction(payload))
	if err != nil {
		return starlarkValueAndErr(starlark.Bool(false), err)
	}
	return starlarkValueAndErr(starlark.Bool(outcome.errString() == ""), errStringAsError(outcome.errString()))
}

func starlarkPatternSpec(v starlark.Value) (kind string, value string, err error) {
	matcher, err := starlarkMatcherFromValue(v)
	if err != nil {
		return "", "", err
	}
	return matcher.kind, matcher.value, nil
}

func starlarkApplyPatchResult(rawResults any, err error) (starlark.Value, error) {
	values := make([]starlark.Value, 0)
	switch items := rawResults.(type) {
	case []map[string]any:
		values = starlarkApplyPatchTupleValues(items)
	case []any:
		converted := make([]map[string]any, 0, len(items))
		for _, item := range items {
			typed, ok := item.(map[string]any)
			if !ok {
				continue
			}
			converted = append(converted, typed)
		}
		values = starlarkApplyPatchTupleValues(converted)
	}
	return starlarkValueAndErr(starlark.NewList(values), err)
}

func starlarkApplyPatchTupleValues(results []map[string]any) []starlark.Value {
	values := make([]starlark.Value, 0, len(results))
	for _, result := range results {
		lineValue := starlark.Value(starlark.None)
		if line, ok := intValue(result["last_match_line"]); ok && line > 0 {
			lineValue = starlark.MakeInt(line)
		}
		values = append(values, starlark.Tuple{
			starlark.String(strings.TrimSpace(stringValue(result["path"]))),
			starlark.Bool(boolValue(result["path_exists"])),
			starlark.Bool(boolValue(result["applied"])),
			lineValue,
			starlark.String(strings.TrimSpace(stringValue(result["err"]))),
		})
	}
	return values
}

func boolValue(v any) bool {
	b, _ := v.(bool)
	return b
}
