package dispatch

import (
	"fmt"
	"strings"

	"go.starlark.net/starlark"
)

const (
	scriptLogShortHeadChars  = 48
	scriptLogShortTailChars  = 48
	scriptLogMediumHeadChars = 160
	scriptLogMediumTailChars = 160
	scriptLogLongHeadChars   = 640
	scriptLogLongTailChars   = 640
	scriptLogErrorHeadChars  = 320
	scriptLogErrorTailChars  = 320
)

func (s *scriptExecutor) logModule() starlark.StringDict {
	return starlark.StringDict{
		"print":  s.logBuiltin("print"),
		"short":  s.logBuiltin("short"),
		"medium": s.logBuiltin("medium"),
		"long":   s.logBuiltin("long"),
		"error":  s.logBuiltin("error"),
	}
}

func scriptLogDefaults(level string) (profile string, headChars, tailChars int, delayDrop bool) {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "short":
		return "short", scriptLogShortHeadChars, scriptLogShortTailChars, false
	case "long":
		return "long", scriptLogLongHeadChars, scriptLogLongTailChars, false
	case "error":
		return "error", scriptLogErrorHeadChars, scriptLogErrorTailChars, true
	case "print", "medium":
		return "medium", scriptLogMediumHeadChars, scriptLogMediumTailChars, false
	default:
		return "medium", scriptLogMediumHeadChars, scriptLogMediumTailChars, false
	}
}

func (s *scriptExecutor) logBuiltin(level string) *starlark.Builtin {
	name := "log." + level
	return starlark.NewBuiltin(name, func(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
		var text string
		profile, headChars, tailChars, delayDrop := scriptLogDefaults(level)
		if err := starlark.UnpackArgs(name, args, kwargs, "text", &text, "head?", &headChars, "tail?", &tailChars, "delay_drop?", &delayDrop); err != nil {
			return nil, err
		}
		if strings.TrimSpace(text) == "" {
			return starlarkErrOnly(fmt.Errorf("%s: text is required", name))
		}
		if headChars < 0 {
			return starlarkErrOnly(fmt.Errorf("%s: head must be >= 0", name))
		}
		if tailChars < 0 {
			return starlarkErrOnly(fmt.Errorf("%s: tail must be >= 0", name))
		}
		if strings.EqualFold(strings.TrimSpace(level), "error") {
			delayDrop = true
		}
		s.appendLogWithHints(text, profile, headChars, tailChars, delayDrop)
		return starlarkErrOnly(nil)
	})
}
