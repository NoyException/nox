package deepseek

import (
	"context"
	"net/http"

	"github.com/nox/internal/nox/llm"
	"github.com/nox/internal/nox/llm/openai"
)

// Client implements llm.Client for DeepSeek.
// DeepSeek's API is OpenAI-compatible for chat completions, so we reuse the openai client.
// Override BaseURL/APIKey as needed.
type Client struct {
	inner *openai.Client
}

func New(apiKey string) *Client {
	c := openai.New(apiKey)
	c.BaseURL = "https://api.deepseek.com"
	c.MapRole = func(role string) string {
		if role == "developer" {
			return "system"
		}
		return role
	}
	return &Client{inner: c}
}

// SetBaseURL overrides the API base URL.
func (c *Client) SetBaseURL(u string) {
	c.inner.BaseURL = u
}

func (c *Client) Provider() llm.Provider { return llm.ProviderDeepSeek }

func (c *Client) Complete(ctx context.Context, req llm.Request) (llm.Response, error) {
	// Ensure provider identity.
	req.Provider = c.Provider()
	res, err := c.inner.Complete(ctx, req)
	if err != nil {
		return llm.Response{}, err
	}
	res.Provider = c.Provider()
	return res, nil
}

func (c *Client) Stream(ctx context.Context, req llm.Request) (llm.Stream, error) {
	req.Provider = c.Provider()
	return c.inner.Stream(ctx, req)
}

func (c *Client) SetHTTPClient(h *http.Client) { c.inner.HTTP = h }
