package agent

import (
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/event"
)

var (
	replyStatusLinePattern   = regexp.MustCompile(`^nox\.update_status\(state=("([^"\\]|\\.)*"), summary=("([^"\\]|\\.)*")\)$`)
	replySpeakLinePattern    = regexp.MustCompile(`^nox\.speak\(text=("([^"\\]|\\.)*")\)$`)
	replyCancelSinglePattern = regexp.MustCompile(`^nox\.cancel\(action_id=("([^"\\]|\\.)*")\)$`)
	replyCancelListPattern   = regexp.MustCompile(`^nox\.cancel\(action_id=\[(.*)\]\)$`)
	replyQuotedPattern       = regexp.MustCompile(`"([^"\\]|\\.)*"`)
)

func autoCompleteReplyScripts(t *testing.T, a *Agent, got chan<- action.Action, after func(action.Action)) func(action.Action) {
	t.Helper()
	return func(act action.Action) {
		if got != nil {
			got <- act
		}
		if after != nil {
			after(act)
		}
		if act.Kind != action.KindScript || act.Script == nil {
			return
		}
		meta := parseGeneratedReplyScriptMeta(t, act.Script.Source)
		a.Mailbox() <- event.Event{Type: event.TypeActionProgress, Payload: event.MustMarshalPayload(event.ActionProgressPayload{
			Kind:    string(action.KindScript),
			Name:    "starlark",
			Status:  "completed",
			Summary: "starlark script completed",
			Output: map[string]any{
				"nox": meta,
			},
		})}
	}
}

func parseGeneratedReplyScriptMeta(t *testing.T, source string) map[string]any {
	t.Helper()

	meta := map[string]any{}
	for _, rawLine := range strings.Split(strings.ReplaceAll(source, "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		switch {
		case replyStatusLinePattern.MatchString(line):
			m := replyStatusLinePattern.FindStringSubmatch(line)
			meta["status"] = map[string]any{
				"state":   mustUnquoteTestString(t, m[1]),
				"summary": mustUnquoteTestString(t, m[3]),
			}
		case replySpeakLinePattern.MatchString(line):
			m := replySpeakLinePattern.FindStringSubmatch(line)
			meta["speech"] = mustUnquoteTestString(t, m[1])
		case replyCancelSinglePattern.MatchString(line):
			m := replyCancelSinglePattern.FindStringSubmatch(line)
			meta["cancel"] = []string{mustUnquoteTestString(t, m[1])}
		case replyCancelListPattern.MatchString(line):
			m := replyCancelListPattern.FindStringSubmatch(line)
			matches := replyQuotedPattern.FindAllString(m[1], -1)
			items := make([]string, 0, len(matches))
			for _, match := range matches {
				items = append(items, mustUnquoteTestString(t, match))
			}
			meta["cancel"] = items
		}
	}

	return meta
}

func mustUnquoteTestString(t *testing.T, quoted string) string {
	t.Helper()
	value, err := strconv.Unquote(quoted)
	if err != nil {
		t.Fatalf("failed to unquote %q: %v", quoted, err)
	}
	return value
}
