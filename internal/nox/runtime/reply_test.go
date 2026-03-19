package runtime_test

import (
	"fmt"
	"strings"

	"github.com/nox/internal/nox/llmreply"
)

func reply(body string) string {
	parsed := llmreply.ParseLLMReply("<reply>\n" + body + "\n</reply>")
	if len(parsed.ParseErrors) > 0 {
		panic(fmt.Sprintf("invalid legacy reply fixture: %s", strings.Join(parsed.ParseErrors, "; ")))
	}

	lines := []string{
		fmt.Sprintf("nox.update_status(state=%q, summary=%q)", string(parsed.Status.State), parsed.Status.Summary),
	}
	if speech := strings.TrimSpace(parsed.Status.Speech); speech != "" {
		lines = append(lines, fmt.Sprintf("nox.speak(text=%q)", speech))
	}
	switch len(parsed.CancelIDs) {
	case 0:
	case 1:
		lines = append(lines, fmt.Sprintf("nox.cancel(action_id=%q)", parsed.CancelIDs[0]))
	default:
		quoted := make([]string, 0, len(parsed.CancelIDs))
		for _, id := range parsed.CancelIDs {
			quoted = append(quoted, fmt.Sprintf("%q", id))
		}
		lines = append(lines, "nox.cancel(action_id=["+strings.Join(quoted, ", ")+"])")
	}
	if script := strings.TrimSpace(parsed.Script); script != "" {
		lines = append(lines, script)
	}
	return strings.Join(lines, "\n")
}
