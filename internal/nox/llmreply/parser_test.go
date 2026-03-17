package llmreply

import (
	"strings"
	"testing"
)

func TestParseLLMReply_RejectsMultipleReplyEnvelopes(t *testing.T) {
	replyText := replyEnvelope("first pass", "working", "first block", "", "1s", "none", "print(\"first action\")") +
		"\n\n" +
		replyEnvelope("second pass", "working", "second block", "", "1s", "none", "print(\"hallucinated follow-up\")")
	accepted, tail := SplitFirstEnvelopeAndTail(strings.TrimSpace(replyText))
	if !strings.Contains(accepted, "first action") || strings.Contains(accepted, "hallucinated follow-up") {
		t.Fatalf("accepted=%q", accepted)
	}
	if !strings.Contains(tail, "hallucinated follow-up") {
		t.Fatalf("tail=%q", tail)
	}

	reply := mustParseReply(t, replyText)
	if !strings.Contains(reply.Script, "first action") || strings.Contains(reply.Script, "hallucinated follow-up") {
		t.Fatalf("script=%q", reply.Script)
	}
}

func TestParseLLMReply_ParsesStarlarkScriptBlock(t *testing.T) {
	reply := mustParseReply(t, replyEnvelope(
		"inspect file and patch if needed",
		"working",
		"inspecting current file state",
		"",
		"1s",
		"none",
		"text = fs.read_text(\"go.mod\")\nprint(text)",
	))
	if !strings.Contains(reply.Script, "fs.read_text(\"go.mod\")") {
		t.Fatalf("script=%q", reply.Script)
	}
}
