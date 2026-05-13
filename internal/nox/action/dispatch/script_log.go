package dispatch

import (
	"fmt"
	"strings"

	"github.com/nox/internal/nox/content"
	"github.com/nox/internal/nox/media"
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
		"attach": starlark.NewBuiltin("log.attach", s.builtinLogAttach),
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

func (s *scriptExecutor) builtinLogAttach(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var name string
	detail := "auto"
	if err := starlark.UnpackArgs("log.attach", args, kwargs, "name", &name, "detail?", &detail); err != nil {
		return nil, err
	}
	if err := s.consumeMethodQuota("log.attach"); err != nil {
		return starlarkErrOnly(err)
	}
	store := s.mediaStore()
	if store == nil {
		return starlarkErrOnly(fmt.Errorf("log.attach: media store is not configured"))
	}
	entry, err := store.GetSessionAssetByName(s.scriptSessionID(), name)
	if err != nil {
		return starlarkErrOnly(wrapStarlarkMethodError("log.attach", err))
	}
	part, err := scriptOutputPartForAsset(entry, detail)
	if err != nil {
		return starlarkErrOnly(wrapStarlarkMethodError("log.attach", err))
	}
	s.appendPart(part)
	s.appendLogWithHints(s.scriptAttachNote(entry, part, detail), "short", scriptLogShortHeadChars, scriptLogShortTailChars, false)
	return starlarkErrOnly(nil)
}

func scriptOutputPartForAsset(entry media.SessionAssetEntry, detail string) (content.Part, error) {
	mimeType := strings.TrimSpace(entry.MIMEType)
	switch {
	case strings.HasPrefix(strings.ToLower(mimeType), "image/"):
		return content.ImagePart(entry.AssetID, mimeType, normalizedImageDetail(detail), entry.OriginalName), nil
	case media.IsPDFMIMEType(mimeType):
		return content.FilePart(entry.AssetID, mimeType, entry.OriginalName), nil
	default:
		return content.Part{}, fmt.Errorf("unsupported asset MIME type %q", mimeType)
	}
}

func normalizedImageDetail(detail string) string {
	switch strings.ToLower(strings.TrimSpace(detail)) {
	case "low", "high":
		return strings.ToLower(strings.TrimSpace(detail))
	default:
		return "auto"
	}
}

func (s *scriptExecutor) scriptAttachNote(entry media.SessionAssetEntry, part content.Part, detail string) string {
	base := scriptAttachBaseNote(entry, detail)
	if s == nil || s.engine == nil || s.engine.rt == nil {
		return base
	}
	summary, degraded, err := s.engine.rt.DescribeSessionPartDelivery(s.inv.SessionID, part)
	if err != nil || !degraded || strings.TrimSpace(summary) == "" {
		return base
	}
	return base + "; " + strings.TrimSpace(summary)
}

func scriptAttachBaseNote(entry media.SessionAssetEntry, detail string) string {
	name := strings.TrimSpace(entry.OriginalName)
	if name == "" {
		name = strings.TrimSpace(entry.Name)
	}
	mimeType := strings.ToLower(strings.TrimSpace(entry.MIMEType))
	switch {
	case strings.HasPrefix(mimeType, "image/"):
		return fmt.Sprintf("Attached image: %s (detail=%s)", name, normalizedImageDetail(detail))
	case media.IsPDFMIMEType(mimeType):
		return fmt.Sprintf("Attached PDF: %s", name)
	default:
		return fmt.Sprintf("Attached file: %s", name)
	}
}
