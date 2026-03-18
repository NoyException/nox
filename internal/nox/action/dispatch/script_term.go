package dispatch

import (
	"github.com/nox/internal/nox/action"
	"go.starlark.net/starlark"
)

func (s *scriptExecutor) builtinTermRun(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var content string
	pid := 0
	terminalType := ""
	if err := starlark.UnpackArgs("term.run", args, kwargs, "content", &content, "pid?", &pid, "terminal_type?", &terminalType); err != nil {
		return nil, err
	}
	if err := s.consumeLibraryQuota("term", "term.run"); err != nil {
		return nil, err
	}
	return s.dispatchAction(action.NewTerminalAction(action.TerminalPayload{
		Content:      content,
		PID:          pid,
		TerminalType: terminalType,
	}))
}
