package agent

import (
	"strings"
	"testing"

	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/llmreply"
)

func reply(body string) string {
	state := legacyReplyBlock(body, "state")
	target := legacyReplyBlock(body, "target")
	if strings.TrimSpace(target) == "" {
		target = legacyReplyBlock(body, "summary")
	}
	speech := legacyReplyBlock(body, "speech")
	script := legacyReplyScript(body)

	var lines []string
	lines = append(lines, "<reply>")
	lines = append(lines, "<state>")
	lines = append(lines, state)
	lines = append(lines, "</state>")
	lines = append(lines, "<target>")
	lines = append(lines, target)
	lines = append(lines, "</target>")
	if strings.TrimSpace(speech) != "" {
		lines = append(lines, "<speak>")
		lines = append(lines, strings.TrimSpace(speech))
		lines = append(lines, "</speak>")
	}
	if strings.TrimSpace(script) != "" {
		lines = append(lines, "<script>")
		lines = append(lines, strings.TrimSpace(script))
		lines = append(lines, "</script>")
	}
	lines = append(lines, "</reply>")
	return strings.Join(lines, "\n")
}

func legacyReplyBlock(body, tag string) string {
	startTag := "<" + tag + ">"
	endTag := "</" + tag + ">"
	start := strings.Index(body, startTag)
	end := strings.Index(body, endTag)
	if start < 0 || end < 0 || end < start {
		return ""
	}
	start += len(startTag)
	return strings.TrimSpace(body[start:end])
}

func legacyReplyScript(body string) string {
	end := strings.Index(body, "</cancel>")
	if end < 0 {
		return ""
	}
	return strings.TrimSpace(body[end+len("</cancel>"):])
}

func parsedReply(text string) *llmreply.LLMReply {
	normalized := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n"))
	protocol := llmreply.ProtocolXMLReply
	if strings.HasPrefix(normalized, "{") {
		protocol = llmreply.ProtocolResponsesJSON
	}
	return llmreply.ParseLLMReply(protocol, normalized)
}

func readyPayload(text string) event.LLMResultReadyPayload {
	normalized := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n"))
	parsed := parsedReply(text)
	if parsed != nil && len(parsed.ParseErrors) == 0 {
		protocol := llmreply.ProtocolXMLReply
		if strings.HasPrefix(normalized, "{") {
			protocol = llmreply.ProtocolResponsesJSON
		}
		if accepted, err := llmreply.AcceptedReplyText(protocol, normalized); err == nil {
			normalized = accepted
		}
	}
	return event.LLMResultReadyPayload{
		Text:  normalized,
		Reply: parsed,
	}
}

func readyPayloadRequest(requestID, text string) event.LLMResultReadyPayload {
	payload := readyPayload(text)
	payload.RequestID = requestID
	return payload
}

func spokenReply(speech string) *llmreply.LLMReply {
	return &llmreply.LLMReply{
		Status: llmreply.AgentStatus{
			Speech: strings.TrimSpace(speech),
		},
	}
}

func renderReply(t testing.TB, protocol llmreply.Protocol, reply *llmreply.LLMReply) string {
	t.Helper()
	rendered, err := llmreply.RenderLLMReply(protocol, reply)
	if err != nil {
		t.Fatalf("RenderLLMReply: %v", err)
	}
	return rendered
}
