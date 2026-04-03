package llmreply

import (
	"fmt"
	"strings"
)

type Protocol string

const (
	ProtocolXMLReply      Protocol = "xml_reply"
	ProtocolResponsesJSON Protocol = "responses_json"
)

func (p Protocol) IsValid() bool {
	switch p {
	case ProtocolXMLReply, ProtocolResponsesJSON:
		return true
	default:
		return false
	}
}

func ParseProtocol(v string) (Protocol, error) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case string(ProtocolXMLReply):
		return ProtocolXMLReply, nil
	case string(ProtocolResponsesJSON):
		return ProtocolResponsesJSON, nil
	default:
		return "", fmt.Errorf("invalid llm reply protocol %q", v)
	}
}
