package deepseek

import (
	"context"
	"net/http"

	"github.com/nox/internal/nox/llm"
	"github.com/nox/internal/nox/llm/openai"
	"github.com/nox/internal/nox/media"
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

func (c *Client) SetAssetStore(store *media.Store) {
	if c == nil || c.inner == nil {
		return
	}
	c.inner.SetAssetStore(store)
}

func (c *Client) ProviderType() llm.ProviderType { return llm.ProviderTypeDeepSeek }

func (c *Client) MediaCapabilities(req llm.Request) llm.MediaCapabilities {
	_ = req
	// DeepSeek is wired through the OpenAI-compatible client for text requests,
	// but nox does not currently assume media/file compatibility here.
	return llm.MediaCapabilities{}
}

func (c *Client) Complete(ctx context.Context, req llm.Request) (llm.Response, error) {
	// Ensure provider identity.
	req.Provider = c.ProviderType()
	res, err := c.inner.Complete(ctx, req)
	if err != nil {
		return llm.Response{}, err
	}
	res.Provider = c.ProviderType()
	return res, nil
}

func (c *Client) Stream(ctx context.Context, req llm.Request) (llm.Stream, error) {
	req.Provider = c.ProviderType()
	return c.inner.Stream(ctx, req)
}

func (c *Client) SetHTTPClient(h *http.Client) { c.inner.HTTP = h }
