package llmreply

import (
	"encoding/json"
	"fmt"
	"strings"
)

func RenderLLMReply(protocol Protocol, reply *LLMReply) (string, error) {
	if reply == nil {
		return "", nil
	}
	if !protocol.IsValid() {
		return "", fmt.Errorf("unsupported llm reply protocol %q", protocol)
	}
	switch protocol {
	case ProtocolResponsesJSON:
		return renderJSONReply(reply)
	case ProtocolXMLReply:
		return renderXMLReply(reply), nil
	default:
		return "", fmt.Errorf("unsupported llm reply protocol %q", protocol)
	}
}

func renderJSONReply(reply *LLMReply) (string, error) {
	payload := struct {
		State  AgentState `json:"state"`
		Target string     `json:"target,omitempty"`
		Speak  string     `json:"speak,omitempty"`
		Script string     `json:"script,omitempty"`
	}{
		State:  reply.Status.State,
		Target: strings.TrimSpace(reply.Status.Target),
		Speak:  strings.TrimSpace(reply.Status.Speech),
		Script: strings.TrimSpace(reply.Script),
	}
	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func renderXMLReply(reply *LLMReply) string {
	var b strings.Builder
	b.WriteString("<reply>\n")
	b.WriteString("<state>\n")
	b.WriteString(string(reply.Status.State))
	b.WriteString("\n</state>\n")
	b.WriteString("<target>\n")
	b.WriteString(strings.TrimSpace(reply.Status.Target))
	b.WriteString("\n</target>\n")
	if speech := strings.TrimSpace(reply.Status.Speech); speech != "" {
		b.WriteString("<speak>\n")
		b.WriteString(speech)
		b.WriteString("\n</speak>\n")
	}
	if script := strings.TrimSpace(reply.Script); script != "" {
		b.WriteString("<script lang=\"starlark\">\n")
		b.WriteString(script)
		b.WriteString("\n</script>\n")
	}
	b.WriteString("</reply>")
	return b.String()
}
