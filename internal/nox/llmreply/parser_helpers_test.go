package llmreply

import (
	"strings"
	"testing"
)

func replyEnvelope(_ string, state, target, speech, _ string, _ string, script string) string {
	var b strings.Builder
	b.WriteString("<reply>\n")
	b.WriteString("<state>\n")
	b.WriteString(strings.TrimSpace(state))
	b.WriteString("\n</state>\n")
	b.WriteString("<target>\n")
	b.WriteString(strings.TrimSpace(target))
	b.WriteString("\n</target>")
	if strings.TrimSpace(speech) != "" {
		b.WriteString("\n<speak>\n")
		b.WriteString(strings.TrimSpace(speech))
		b.WriteString("\n</speak>")
	}
	if strings.TrimSpace(script) != "" {
		b.WriteString("\n<script>\n")
		b.WriteString(strings.TrimSpace(script))
		b.WriteString("\n</script>")
	}
	b.WriteString("\n</reply>")
	return b.String()
}

func mustParseReply(t *testing.T, text string) *LLMReply {
	t.Helper()
	reply := ParseLLMReply(ProtocolXMLReply, strings.TrimSpace(text))
	if len(reply.ParseErrors) != 0 {
		t.Fatalf("parse errors=%#v", reply.ParseErrors)
	}
	return reply
}
