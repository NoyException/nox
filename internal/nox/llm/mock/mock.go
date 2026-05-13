package mock

import (
	"context"
	"io"
	"strings"
	"sync"

	"github.com/nox/internal/nox/llm"
	"go.uber.org/zap"
)

type Client struct {
	Texts []string

	CompleteCalls int
	StreamCalls   int

	mu sync.Mutex
}

func New(texts []string) *Client { return &Client{Texts: texts} }

func (c *Client) ProviderType() llm.ProviderType { return llm.ProviderTypeMock }

func (c *Client) Complete(ctx context.Context, req llm.Request) (llm.Response, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	_ = ctx
	text := c.Texts[c.CompleteCalls%len(c.Texts)]
	c.CompleteCalls += 1
	for _, msg := range req.Messages {
		zap.L().Info(msg.Role + ": " + msg.Summary())
	}
	return llm.Response{ID: req.ID, Provider: c.ProviderType(), Model: req.Model, Text: text}, nil
}

func (c *Client) Stream(ctx context.Context, req llm.Request) (llm.Stream, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	_ = ctx
	text := c.Texts[c.StreamCalls%len(c.Texts)]
	c.StreamCalls += 1
	return &stream{req: req, parts: strings.Split(text, " ")}, nil
}

type stream struct {
	req   llm.Request
	idx   int
	parts []string
}

func (s *stream) Recv(ctx context.Context) (llm.Delta, error) {
	_ = ctx
	if s.idx >= len(s.parts) {
		return llm.Delta{}, io.EOF
	}
	p := s.parts[s.idx]
	s.idx++
	if s.idx < len(s.parts) {
		p += " "
	}
	return llm.Delta{Text: p}, nil
}

func (s *stream) Close() error { return nil }
