package dispatch

import (
	"fmt"
	"strings"

	"go.starlark.net/starlark"
)

func (s *scriptExecutor) logModule() starlark.StringDict {
	return starlark.StringDict{
		"low":    s.logBuiltin("low"),
		"normal": s.logBuiltin("normal"),
		"high":   s.logBuiltin("high"),
	}
}

func (s *scriptExecutor) logBuiltin(level string) *starlark.Builtin {
	return starlark.NewBuiltin("log."+level, func(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
		var text string
		if err := starlark.UnpackArgs("log."+level, args, kwargs, "text", &text); err != nil {
			return nil, err
		}
		if strings.TrimSpace(text) == "" {
			return starlarkErrOnly(fmt.Errorf("log.%s: text is required", level))
		}
		s.appendLog(text, level)
		return starlarkErrOnly(nil)
	})
}
