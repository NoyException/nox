package agent

import (
	"github.com/nox/internal/nox/llmreply"
)

type LocalContext struct {
	ActionDeltas  []string                   `json:"action_deltas,omitempty"`
	ActionResults []string                   `json:"action_results,omitempty"`
	ActionErrors  []string                   `json:"action_errors,omitempty"`
	ReasoningMem  llmreply.ReasoningMem      `json:"reasoning_mem,omitempty"`
	ChildStatus   map[string]llmreply.Status `json:"child_status,omitempty"`
	SelfStatus    llmreply.Status            `json:"self_status,omitempty"`

	// LLMParseErrors records recent parse/validation failures of LLM replies.
	// It is included in the next system prompt so the model can self-correct its format.
	LLMParseErrors []string `json:"llm_parse_errors,omitempty"`
}
