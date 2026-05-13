package llm

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/nox/internal/nox/content"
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

type Message = content.Message

type MediaCapabilities struct {
	Images             bool `json:"images,omitempty"`
	Files              bool `json:"files,omitempty"`
	NativePDF          bool `json:"native_pdf,omitempty"`
	StreamingWithMedia bool `json:"streaming_with_media,omitempty"`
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

type MediaCapabilityProvider interface {
	MediaCapabilities(req Request) MediaCapabilities
}
