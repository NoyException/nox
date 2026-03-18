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

func TestSplitFirstEnvelopeAndTail_WaitsForMatchingScriptCloseTag(t *testing.T) {
	text := "" +
		"<working_memory>\nfirst\n</working_memory>\n" +
		"<status>\n<state>working</state>\n<summary>ok</summary>\n</status>\n" +
		"<next_wake>1s</next_wake>\n<cancel>none</cancel>\n" +
		"<script_keepme>\n" +
		"print(\"first\")\n" +
		"</script_keepme>\n" +
		"<working_memory>\nsecond\n</working_memory>\n"

	accepted, tail := SplitFirstEnvelopeAndTail(text)
	if !strings.Contains(accepted, "</script_keepme>") || strings.Contains(accepted, "<working_memory>\nsecond") {
		t.Fatalf("accepted=%q", accepted)
	}
	if !strings.Contains(tail, "<working_memory>\nsecond") {
		t.Fatalf("tail=%q", tail)
	}
}

func TestSplitFirstEnvelopeAndTail_DoesNotTruncateBeforeMatchingScriptCloseTag(t *testing.T) {
	text := "" +
		"<working_memory>\nfirst\n</working_memory>\n" +
		"<status>\n<state>working</state>\n<summary>ok</summary>\n</status>\n" +
		"<next_wake>1s</next_wake>\n<cancel>none</cancel>\n" +
		"<script_keepme>\n" +
		"print(\"first\")\n" +
		"<working_memory>\nsecond\n</working_memory>\n"

	accepted, tail := SplitFirstEnvelopeAndTail(text)
	if strings.TrimSpace(tail) != "" {
		t.Fatalf("tail=%q, want empty", tail)
	}
	if !strings.Contains(accepted, "<working_memory>\nsecond") {
		t.Fatalf("accepted=%q", accepted)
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
