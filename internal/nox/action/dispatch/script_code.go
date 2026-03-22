package dispatch

import (
	"strings"

	"github.com/nox/internal/nox/action"
	"go.starlark.net/starlark"
)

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

func (s *scriptExecutor) builtinCodeMove(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var fromPath, toPath string
	if err := starlark.UnpackArgs("code.move", args, kwargs, "from_path", &fromPath, "to_path", &toPath); err != nil {
		return nil, err
	}
	if err := s.consumeMethodQuota("code.move"); err != nil {
		return starlarkErrOnly(err)
	}
	outcome, err := s.executeActionNow(action.NewCodeMoveAction(fromPath, toPath))
	if err != nil {
		return starlarkErrOnly(err)
	}
	return starlarkErrOnly(errStringAsError(outcome.errString()))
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
