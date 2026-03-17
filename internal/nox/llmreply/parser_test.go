package llmreply

import (
	"strings"
	"testing"
)

func TestParseLLMReply_RejectsMultipleReplyEnvelopes(t *testing.T) {
	replyText := "" +
		"<working_memory>\n" +
		"first pass\n" +
		"</working_memory>\n" +
		"<status>\n" +
		"state: working\n" +
		"summary: first block\n" +
		"</status>\n" +
		"<next_wake>1s</next_wake>\n" +
		"<cancel>none</cancel>\n" +
		"```task\n" +
		"method: patch\n" +
		"task_id: 1\n" +
		"note: first action\n" +
		"```\n\n" +
		"<working_memory>\n" +
		"second pass\n" +
		"</working_memory>\n" +
		"<status>\n" +
		"state: working\n" +
		"summary: second block\n" +
		"</status>\n" +
		"<next_wake>1s</next_wake>\n" +
		"<cancel>none</cancel>\n" +
		"```task\n" +
		"method: patch\n" +
		"task_id: 1\n" +
		"note: hallucinated follow-up\n" +
		"```"
	accepted, tail := SplitFirstEnvelopeAndTail(strings.TrimSpace(replyText))
	if !strings.Contains(accepted, "first action") || strings.Contains(accepted, "hallucinated follow-up") {
		t.Fatalf("accepted=%q", accepted)
	}
	if !strings.Contains(tail, "hallucinated follow-up") {
		t.Fatalf("tail=%q", tail)
	}

	reply := ParseLLMReply(strings.TrimSpace(replyText))
	if len(reply.ParseErrors) != 0 {
		t.Fatalf("parse errors=%#v", reply.ParseErrors)
	}
	if len(reply.Actions) != 1 || reply.Actions[0].Task == nil || reply.Actions[0].Task.Notes[0] != "first action" {
		t.Fatalf("actions=%#v", reply.Actions)
	}
}
