package dispatch

import (
	"fmt"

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
	if err := s.consumeLibraryQuota("code", "code.apply_patch"); err != nil {
		return nil, err
	}
	return s.dispatchAction(action.NewApplyPatchAction(content))
}

func (s *scriptExecutor) builtinCodeTranscode(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var filePath, encodingName string
	if err := starlark.UnpackArgs("code.transcode", args, kwargs, "path", &filePath, "encoding", &encodingName); err != nil {
		return nil, err
	}
	if err := s.consumeLibraryQuota("code", "code.transcode"); err != nil {
		return nil, err
	}
	return s.queueCodeAction(action.CodeWritePayload{
		Method:   "transcode",
		Path:     filePath,
		Encoding: encodingName,
	})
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
	if err := s.consumeLibraryQuota("code", "code.insert_before"); err != nil {
		return nil, err
	}
	patternKind, patternValue, err := starlarkPatternSpec(patternVal)
	if err != nil {
		return nil, fmt.Errorf("code.insert_before: invalid pattern: %w", err)
	}
	return s.queueCodeAction(action.CodeWritePayload{
		Method:       "insert_before",
		Path:         filePath,
		Content:      text,
		PatternKind:  patternKind,
		PatternValue: patternValue,
	})
}

func (s *scriptExecutor) builtinCodeInsertAfter(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var filePath, text string
	var patternVal starlark.Value
	if err := starlark.UnpackArgs("code.insert_after", args, kwargs, "path", &filePath, "pattern", &patternVal, "text", &text); err != nil {
		return nil, err
	}
	if err := s.consumeLibraryQuota("code", "code.insert_after"); err != nil {
		return nil, err
	}
	patternKind, patternValue, err := starlarkPatternSpec(patternVal)
	if err != nil {
		return nil, fmt.Errorf("code.insert_after: invalid pattern: %w", err)
	}
	return s.queueCodeAction(action.CodeWritePayload{
		Method:       "insert_after",
		Path:         filePath,
		Content:      text,
		PatternKind:  patternKind,
		PatternValue: patternValue,
	})
}

func (s *scriptExecutor) runReplace(fnName string, count int, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var filePath, old, new string
	if err := starlark.UnpackArgs(fnName, args, kwargs, "path", &filePath, "old", &old, "new", &new); err != nil {
		return nil, err
	}
	if err := s.consumeLibraryQuota("code", fnName); err != nil {
		return nil, err
	}
	method := "replace"
	if count < 0 {
		method = "replace_all"
	}
	return s.queueCodeAction(action.CodeWritePayload{
		Method: method,
		Path:   filePath,
		Old:    old,
		New:    new,
	})
}

func starlarkPatternSpec(v starlark.Value) (kind string, value string, err error) {
	matcher, err := starlarkMatcherFromValue(v)
	if err != nil {
		return "", "", err
	}
	return matcher.kind, matcher.value, nil
}
