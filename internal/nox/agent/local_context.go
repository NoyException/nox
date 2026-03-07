package agent

import (
	"github.com/nox/internal/nox/llmreply"
)

type LocalContext struct {
	ToolDeltas   []string                   `json:"tool_deltas,omitempty"`
	ToolResults  []string                   `json:"tool_results,omitempty"`
	ReasoningMem llmreply.ReasoningMem      `json:"reasoning_mem,omitempty"`
	ChildStatus  map[string]llmreply.Status `json:"child_status,omitempty"`
	SelfStatus   llmreply.Status            `json:"self_status,omitempty"`

	// LLMParseErrors records recent parse/validation failures of LLM replies.
	// It is included in the next system prompt so the model can self-correct its format.
	LLMParseErrors []string `json:"llm_parse_errors,omitempty"`
}
