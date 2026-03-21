package llmreply

import (
	"strings"
	"testing"
)

func replyEnvelope(_ string, state, target, speech, _ string, _ string, script string) string {
	var b strings.Builder
	b.WriteString("<reply>\n")
	b.WriteString("<state>")
	b.WriteString(strings.TrimSpace(state))
	b.WriteString("</state>\n")
	b.WriteString("<target>")
	b.WriteString(strings.TrimSpace(target))
	b.WriteString("</target>")
	if strings.TrimSpace(speech) != "" {
		b.WriteString("\n<speak_ab12>\n")
		b.WriteString(strings.TrimSpace(speech))
		b.WriteString("\n</speak_ab12>")
	}
	if strings.TrimSpace(script) != "" {
		b.WriteString("\n<script_cd34 lang=\"starlark\">\n")
		b.WriteString(strings.TrimSpace(script))
		b.WriteString("\n</script_cd34>")
	}
	b.WriteString("\n</reply>")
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
