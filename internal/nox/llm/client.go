package llm

import (
	"context"
	"encoding/json"
	"errors"
	"time"
)

// ProviderType is a named LLM backend ("mock", "openai", "deepseek", ...).
type ProviderType string

const (
	ProviderTypeMock     ProviderType = "mock"
	ProviderTypeHuman    ProviderType = "human"
	ProviderTypeOpenAI   ProviderType = "openai"
	ProviderTypeDeepSeek ProviderType = "deepseek"
)

var (
	ErrUnsupported = errors.New("llm: unsupported")
)

// Message is a minimal chat message.
// Content is plain text for now; later we can extend to multimodal/tool calls.
type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

func (m Message) MarshalJSON() ([]byte, error) {
	type alias Message
	return json.Marshal(alias(m))
}

// Request is the normalized request shape used by runtime.
type Request struct {
	ID       string       `json:"id"`
	Provider ProviderType `json:"provider"`
	Model    string       `json:"model"`
	Protocol string       `json:"protocol,omitempty"`
	Stream   bool         `json:"stream"`
	Messages []Message    `json:"messages"`

	Temperature float64 `json:"temperature,omitempty"`
	TopP        float64 `json:"top_p,omitempty"`
	MaxTokens   int     `json:"max_tokens,omitempty"`

	Metadata map[string]any `json:"metadata,omitempty"`
	Timeout  time.Duration  `json:"-"`
}

type Usage struct {
	PromptTokens int `json:"prompt_tokens,omitempty"`
	OutputTokens int `json:"output_tokens,omitempty"`
	TotalTokens  int `json:"total_tokens,omitempty"`
}

type Response struct {
	ID           string          `json:"id"`
	Provider     ProviderType    `json:"provider"`
	Model        string          `json:"model"`
	Text         string          `json:"text"`
	FinishReason string          `json:"finish_reason,omitempty"`
	Usage        Usage           `json:"usage,omitempty"`
	Raw          json.RawMessage `json:"raw,omitempty"`
}

type Delta struct {
	Text string `json:"text"`
}

// Stream yields deltas until io.EOF.
type Stream interface {
	Recv(ctx context.Context) (Delta, error)
	Close() error
}

// StreamFinalResponse optionally exposes the terminal response metadata collected
// by a streaming client implementation.
type StreamFinalResponse interface {
	FinalResponse() (Response, bool)
}

type Client interface {
	ProviderType() ProviderType
	Complete(ctx context.Context, req Request) (Response, error)
	Stream(ctx context.Context, req Request) (Stream, error)
}
