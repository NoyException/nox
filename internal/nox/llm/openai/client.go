package openai

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"

	openaiapi "github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/openai/openai-go/v3/packages/ssestream"
	"github.com/openai/openai-go/v3/shared"

	"github.com/nox/internal/nox/llm"
)

// Client adapts the official openai-go client to the local llm.Client interface.
// BaseURL is expected to already include any required version prefix, for example
// https://api.openai.com/v1.
type Client struct {
	APIKey    string
	BaseURL   string
	HTTP      *http.Client
	UserAgent string
	MapRole   func(role string) string
}

func New(apiKey string) *Client {
	return &Client{
		APIKey:    apiKey,
		BaseURL:   "https://api.openai.com/v1",
		HTTP:      http.DefaultClient,
		UserAgent: "codex_cli_rs/0.77.0 (Windows 10.0.26100; x86_64) WindowsTerminal",
	}
}

func (c *Client) Provider() llm.Provider { return llm.ProviderOpenAI }

func (c *Client) Complete(ctx context.Context, req llm.Request) (llm.Response, error) {
	client := c.buildClient()
	resp, err := client.Chat.Completions.New(ctx, c.newParams(req), c.requestOptions(req)...)
	if err != nil {
		return llm.Response{}, err
	}

	text := ""
	finish := ""
	if len(resp.Choices) > 0 {
		text = resp.Choices[0].Message.Content
		finish = resp.Choices[0].FinishReason
	}

	return llm.Response{
		ID:           req.ID,
		Provider:     c.Provider(),
		Model:        resp.Model,
		Text:         text,
		FinishReason: finish,
		Usage: llm.Usage{
			PromptTokens: int(resp.Usage.PromptTokens),
			OutputTokens: int(resp.Usage.CompletionTokens),
			TotalTokens:  int(resp.Usage.TotalTokens),
		},
		Raw: json.RawMessage(resp.RawJSON()),
	}, nil
}

func (c *Client) Stream(ctx context.Context, req llm.Request) (llm.Stream, error) {
	client := c.buildClient()
	stream := client.Chat.Completions.NewStreaming(ctx, c.newParams(req), c.requestOptions(req)...)
	return &chatCompletionStream{stream: stream}, nil
}

func (c *Client) newParams(req llm.Request) openaiapi.ChatCompletionNewParams {
	params := openaiapi.ChatCompletionNewParams{
		Model:    shared.ChatModel(req.Model),
		Messages: c.toMessages(req.Messages),
	}
	if req.Temperature != 0 {
		params.Temperature = openaiapi.Float(req.Temperature)
	}
	if req.TopP != 0 {
		params.TopP = openaiapi.Float(req.TopP)
	}
	if req.MaxTokens != 0 {
		params.MaxTokens = openaiapi.Int(int64(req.MaxTokens))
	}
	return params
}

func (c *Client) buildClient() openaiapi.Client {
	opts := make([]option.RequestOption, 0, 4)
	if strings.TrimSpace(c.APIKey) != "" {
		opts = append(opts, option.WithAPIKey(strings.TrimSpace(c.APIKey)))
	}
	if strings.TrimSpace(c.BaseURL) != "" {
		opts = append(opts, option.WithBaseURL(strings.TrimRight(strings.TrimSpace(c.BaseURL), "/")))
	}
	if strings.TrimSpace(c.UserAgent) != "" {
		opts = append(opts, option.WithHeader("User-Agent", strings.TrimSpace(c.UserAgent)))
	}
	if c.HTTP != nil {
		opts = append(opts, option.WithHTTPClient(c.HTTP))
	}
	return openaiapi.NewClient(opts...)
}

func (c *Client) requestOptions(req llm.Request) []option.RequestOption {
	opts := make([]option.RequestOption, 0, 1)
	if req.Timeout > 0 {
		opts = append(opts, option.WithRequestTimeout(req.Timeout))
	}
	return opts
}

func (c *Client) toMessages(ms []llm.Message) []openaiapi.ChatCompletionMessageParamUnion {
	out := make([]openaiapi.ChatCompletionMessageParamUnion, 0, len(ms))
	for _, m := range ms {
		role := strings.ToLower(strings.TrimSpace(m.Role))
		if c != nil && c.MapRole != nil {
			role = strings.ToLower(strings.TrimSpace(c.MapRole(role)))
		}
		switch role {
		case "system":
			out = append(out, openaiapi.SystemMessage(m.Content))
		case "assistant":
			out = append(out, openaiapi.AssistantMessage(m.Content))
		case "developer":
			out = append(out, openaiapi.DeveloperMessage(m.Content))
		default:
			out = append(out, openaiapi.UserMessage(m.Content))
		}
	}
	return out
}

type chatCompletionStream struct {
	stream *ssestream.Stream[openaiapi.ChatCompletionChunk]
}

func (s *chatCompletionStream) Recv(ctx context.Context) (llm.Delta, error) {
	_ = ctx
	if s == nil || s.stream == nil {
		return llm.Delta{}, io.EOF
	}
	for s.stream.Next() {
		chunk := s.stream.Current()
		if len(chunk.Choices) == 0 {
			continue
		}
		delta := chunk.Choices[0].Delta.Content
		if delta == "" {
			continue
		}
		return llm.Delta{Text: delta}, nil
	}
	if err := s.stream.Err(); err != nil {
		return llm.Delta{}, err
	}
	return llm.Delta{}, io.EOF
}

func (s *chatCompletionStream) Close() error {
	if s == nil || s.stream == nil {
		return nil
	}
	s.stream.Close()
	return nil
}
