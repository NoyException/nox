package llmreply

import (
	"strings"
	"testing"
)

func replyEnvelope(_ string, state, target, speech, _ string, _ string, script string) string {
	var b strings.Builder
	b.WriteString("state: ")
	b.WriteString(strings.TrimSpace(state))
	b.WriteString("\ntarget: ")
	b.WriteString(strings.TrimSpace(target))
	if strings.TrimSpace(speech) != "" {
		b.WriteString("\nspeak: ")
		b.WriteString(strings.TrimSpace(speech))
	}
	if strings.TrimSpace(script) != "" {
		b.WriteString("\n")
		b.WriteString(starlarkBeginMarker)
		b.WriteString("\n")
		b.WriteString(strings.TrimSpace(script))
	}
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
