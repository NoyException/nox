package chatgpt

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/nox/internal/nox/llm"
)

// Client implements llm.Client via an OpenAI-compatible Chat Completions API.
// It supports both non-stream and SSE streaming.
//
// Note: this is intentionally minimal and focuses on the normalized llm schema.
// Provider-specific fields can be added later as needed.
type Client struct {
	APIKey  string
	BaseURL string
	HTTP    *http.Client
}

func New(apiKey string) *Client {
	return &Client{APIKey: apiKey, BaseURL: "https://api.openai.com", HTTP: http.DefaultClient}
}

func (c *Client) Provider() llm.Provider { return llm.ProviderChatGPT }

func (c *Client) Complete(ctx context.Context, req llm.Request) (llm.Response, error) {
	payload := map[string]any{
		"model":    req.Model,
		"messages": toMessages(req.Messages),
		"stream":   false,
	}
	if req.Temperature != 0 {
		payload["temperature"] = req.Temperature
	}
	if req.TopP != 0 {
		payload["top_p"] = req.TopP
	}
	if req.MaxTokens != 0 {
		payload["max_tokens"] = req.MaxTokens
	}

	b, _ := json.Marshal(payload)
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(c.BaseURL, "/")+"/v1/chat/completions", bytes.NewReader(b))
	if err != nil {
		return llm.Response{}, err
	}
	hreq.Header.Set("Content-Type", "application/json")
	if c.APIKey != "" {
		hreq.Header.Set("Authorization", "Bearer "+c.APIKey)
	}

	hc := c.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}

	resp, err := hc.Do(hreq)
	if err != nil {
		return llm.Response{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 32<<10))
		return llm.Response{}, fmt.Errorf("chatgpt: http %d: %s", resp.StatusCode, string(body))
	}

	var out struct {
		ID      string `json:"id"`
		Model   string `json:"model"`
		Choices []struct {
			FinishReason string `json:"finish_reason"`
			Message      struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Usage struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
			TotalTokens      int `json:"total_tokens"`
		} `json:"usage"`
	}
	dec := json.NewDecoder(resp.Body)
	if err := dec.Decode(&out); err != nil {
		return llm.Response{}, err
	}
	text := ""
	finish := ""
	if len(out.Choices) > 0 {
		text = out.Choices[0].Message.Content
		finish = out.Choices[0].FinishReason
	}
	return llm.Response{
		ID:           req.ID,
		Provider:     c.Provider(),
		Model:        out.Model,
		Text:         text,
		FinishReason: finish,
		Usage: llm.Usage{
			PromptTokens: out.Usage.PromptTokens,
			OutputTokens: out.Usage.CompletionTokens,
			TotalTokens:  out.Usage.TotalTokens,
		},
	}, nil
}

func (c *Client) Stream(ctx context.Context, req llm.Request) (llm.Stream, error) {
	payload := map[string]any{
		"model":    req.Model,
		"messages": toMessages(req.Messages),
		"stream":   true,
	}
	b, _ := json.Marshal(payload)
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(c.BaseURL, "/")+"/v1/chat/completions", bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	hreq.Header.Set("Content-Type", "application/json")
	if c.APIKey != "" {
		hreq.Header.Set("Authorization", "Bearer "+c.APIKey)
	}

	hc := c.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}

	resp, err := hc.Do(hreq)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 32<<10))
		_ = resp.Body.Close()
		return nil, fmt.Errorf("chatgpt: http %d: %s", resp.StatusCode, string(body))
	}

	return &sseStream{body: resp.Body, rd: bufio.NewReader(resp.Body)}, nil
}

func toMessages(ms []llm.Message) []map[string]any {
	out := make([]map[string]any, 0, len(ms))
	for _, m := range ms {
		out = append(out, map[string]any{"role": m.Role, "content": m.Content})
	}
	return out
}

type sseStream struct {
	body io.ReadCloser
	rd   *bufio.Reader
}

func (s *sseStream) Recv(ctx context.Context) (llm.Delta, error) {
	_ = ctx
	for {
		line, err := s.rd.ReadString('\n')
		if err != nil {
			return llm.Delta{}, err
		}
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, ":") {
			continue
		}
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "[DONE]" {
			return llm.Delta{}, io.EOF
		}
		var evt struct {
			Choices []struct {
				Delta struct {
					Content string `json:"content"`
				} `json:"delta"`
			} `json:"choices"`
		}
		if err := json.Unmarshal([]byte(data), &evt); err != nil {
			// Skip malformed chunks.
			continue
		}
		if len(evt.Choices) == 0 {
			continue
		}
		d := evt.Choices[0].Delta.Content
		if d == "" {
			continue
		}
		return llm.Delta{Text: d}, nil
	}
}

func (s *sseStream) Close() error { return s.body.Close() }
