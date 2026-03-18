package llmreply

import (
	"strings"
	"testing"
)

func replyEnvelope(workingMemory, state, summary, speech, nextWake, cancel, script string) string {
	var b strings.Builder
	b.WriteString("<reply>\n")
	b.WriteString("<working_memory>\n")
	if strings.TrimSpace(workingMemory) == "" {
		b.WriteString("none\n")
	} else {
		b.WriteString(workingMemory)
		if !strings.HasSuffix(workingMemory, "\n") {
			b.WriteString("\n")
		}
	}
	b.WriteString("</working_memory>\n")
	b.WriteString("<status>\n")
	b.WriteString("<state>")
	b.WriteString(state)
	b.WriteString("</state>\n<summary>\n")
	b.WriteString(summary)
	b.WriteString("\n</summary>")
	b.WriteString("\n</status>\n")
	if strings.TrimSpace(speech) != "" {
		b.WriteString("<speech>\n")
		b.WriteString(speech)
		b.WriteString("\n</speech>\n")
	}
	b.WriteString("<next_wake>")
	if strings.TrimSpace(nextWake) == "" {
		b.WriteString("1s")
	} else {
		b.WriteString(nextWake)
	}
	b.WriteString("</next_wake>\n")
	b.WriteString("<cancel>")
	if strings.TrimSpace(cancel) == "" {
		b.WriteString("none")
	} else {
		b.WriteString(cancel)
	}
	b.WriteString("</cancel>")
	if strings.TrimSpace(script) != "" {
		b.WriteString("\n")
		b.WriteString("<script_test>\n")
		b.WriteString(script)
		if !strings.HasSuffix(script, "\n") {
			b.WriteString("\n")
		}
		b.WriteString("</script_test>\n")
	}
	b.WriteString("</reply>")
	return b.String()
}

func mustParseReply(t *testing.T, text string) *LLMReply {
	t.Helper()
	reply := ParseLLMReply(strings.TrimSpace(text))
	if len(reply.ParseErrors) != 0 {
		t.Fatalf("parse errors=%#v", reply.ParseErrors)
	}
	return reply
}
