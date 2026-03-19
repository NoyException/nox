package dispatch

import (
	"fmt"
	"sort"
	"strings"

	"github.com/nox/internal/nox/llmreply"
	"go.starlark.net/starlark"
)

type scriptNoxState struct {
	status     *llmreply.Status
	speech     string
	cancelRefs []string
}

func (s *scriptNoxState) outputMap() map[string]any {
	if s == nil {
		return nil
	}
	out := map[string]any{}
	if s.status != nil {
		out["status"] = map[string]any{
			"state":   string(s.status.State),
			"summary": s.status.Summary,
		}
	}
	if text := strings.TrimSpace(s.speech); text != "" {
		out["speech"] = text
	}
	if len(s.cancelRefs) > 0 {
		out["cancel"] = append([]string(nil), s.cancelRefs...)
	}
	return out
}

func (e *scriptExecutor) builtinNoxUpdateStatus(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var stateValue string
	var summary string
	if err := starlark.UnpackArgs("nox.update_status", args, kwargs, "state", &stateValue, "summary", &summary); err != nil {
		return nil, err
	}
	state, err := llmreply.ParseStatusState(strings.ToLower(strings.TrimSpace(stateValue)))
	if err != nil {
		return nil, fmt.Errorf("nox.update_status: %w", err)
	}
	summary = strings.TrimSpace(summary)
	if summary == "" {
		return nil, fmt.Errorf("nox.update_status: summary is required")
	}
	e.nox.status = &llmreply.Status{State: state, Summary: summary}
	return starlarkErrOnly(nil)
}

func (e *scriptExecutor) builtinNoxSpeak(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var text string
	if err := starlark.UnpackArgs("nox.speak", args, kwargs, "text", &text); err != nil {
		return nil, err
	}
	e.nox.speech = strings.TrimSpace(text)
	return starlarkErrOnly(nil)
}

func (e *scriptExecutor) builtinNoxCancel(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var raw starlark.Value
	if err := starlark.UnpackArgs("nox.cancel", args, kwargs, "action_id", &raw); err != nil {
		return nil, err
	}
	refs, err := starlarkValueToCancelRefs(raw)
	if err != nil {
		return nil, fmt.Errorf("nox.cancel: %w", err)
	}
	e.nox.cancelRefs = refs
	return starlarkErrOnly(nil)
}

func (e *scriptExecutor) builtinNoxFail(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var message string
	if err := starlark.UnpackArgs("nox.fail", args, kwargs, "message", &message); err != nil {
		return nil, err
	}
	message = strings.TrimSpace(message)
	if message == "" {
		message = "script failed"
	}
	return nil, fmt.Errorf("%s", message)
}

func starlarkValueToCancelRefs(value starlark.Value) ([]string, error) {
	switch v := value.(type) {
	case starlark.String:
		ref, ok := llmreply.NormalizeActionLogRef(v.GoString())
		if !ok {
			return nil, fmt.Errorf("invalid action id %q", v.GoString())
		}
		return []string{ref}, nil
	case *starlark.List:
		return starlarkIterableToCancelRefs(v)
	case starlark.Tuple:
		return starlarkIterableToCancelRefs(v)
	default:
		return nil, fmt.Errorf("expected action id string or list of strings")
	}
}

func starlarkIterableToCancelRefs(iterable starlark.Iterable) ([]string, error) {
	it := iterable.Iterate()
	defer it.Done()
	seen := map[string]struct{}{}
	out := make([]string, 0)
	var item starlark.Value
	for it.Next(&item) {
		text, ok := item.(starlark.String)
		if !ok {
			return nil, fmt.Errorf("expected action id string, got %s", item.Type())
		}
		ref, normalized := llmreply.NormalizeActionLogRef(text.GoString())
		if !normalized {
			return nil, fmt.Errorf("invalid action id %q", text.GoString())
		}
		if _, exists := seen[ref]; exists {
			continue
		}
		seen[ref] = struct{}{}
		out = append(out, ref)
	}
	sort.Strings(out)
	return out, nil
}
