package openai

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/nox/internal/nox/llm"
)

func TestComplete_UsesRequestTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(200 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"id":"chatcmpl-test",
			"object":"chat.completion",
			"created":1741680000,
			"model":"gpt-4o-mini",
			"choices":[{"index":0,"message":{"role":"assistant","content":"hello"},"finish_reason":"stop"}],
			"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}
		}`))
	}))
	defer srv.Close()

	c := New("test-key")
	c.BaseURL = srv.URL
	c.HTTP = srv.Client()

	start := time.Now()
	_, err := c.Complete(context.Background(), llm.Request{
		ID:       "test",
		Model:    "gpt-4o-mini",
		Messages: []llm.Message{{Role: "user", Content: "hello"}},
		Timeout:  50 * time.Millisecond,
	})
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("expected timeout error")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("error = %v, want deadline exceeded", err)
	}
	if elapsed >= 150*time.Millisecond {
		t.Fatalf("elapsed = %s, want request timeout to abort before server responds", elapsed)
	}
}

func TestComplete_SendsExplicitZeroTemperature(t *testing.T) {
	var captured struct {
		Temperature *float64 `json:"temperature"`
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer r.Body.Close()
		if err := json.NewDecoder(r.Body).Decode(&captured); err != nil {
			t.Fatalf("decode request body: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"id":"chatcmpl-test",
			"object":"chat.completion",
			"created":1741680000,
			"model":"gpt-4o-mini",
			"choices":[{"index":0,"message":{"role":"assistant","content":"hello"},"finish_reason":"stop"}],
			"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}
		}`))
	}))
	defer srv.Close()

	c := New("test-key")
	c.BaseURL = srv.URL
	c.HTTP = srv.Client()

	_, err := c.Complete(context.Background(), llm.Request{
		ID:          "test",
		Model:       "gpt-4o-mini",
		Messages:    []llm.Message{{Role: "user", Content: "hello"}},
		Temperature: 0,
	})
	if err != nil {
		t.Fatalf("Complete() error = %v", err)
	}
	if captured.Temperature == nil || *captured.Temperature != 0 {
		t.Fatalf("temperature = %#v, want explicit 0", captured.Temperature)
	}
}

func TestComplete_ResponsesProtocolUsesResponsesEndpoint(t *testing.T) {
	var (
		requestPath string
		captured    struct {
			Model           string `json:"model"`
			MaxOutputTokens int    `json:"max_output_tokens"`
			Input           []struct {
				Role    string `json:"role"`
				Content []struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"content"`
			} `json:"input"`
		}
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestPath = r.URL.Path
		defer r.Body.Close()
		if err := json.NewDecoder(r.Body).Decode(&captured); err != nil {
			t.Fatalf("decode request body: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"id":"resp_test",
			"model":"gpt-4.1-mini",
			"output":[{"type":"message","status":"completed","content":[{"type":"output_text","text":"hello from responses"}]}],
			"usage":{"input_tokens":3,"output_tokens":4,"total_tokens":7}
		}`))
	}))
	defer srv.Close()

	c := New("test-key")
	c.BaseURL = srv.URL
	c.HTTP = srv.Client()
	c.Protocol = "responses"

	resp, err := c.Complete(context.Background(), llm.Request{
		ID:        "test",
		Model:     "gpt-4.1-mini",
		Protocol:  "responses",
		MaxTokens: 128,
		Messages: []llm.Message{
			{Role: "developer", Content: "follow the runtime protocol"},
			{Role: "user", Content: "hello"},
		},
	})
	if err != nil {
		t.Fatalf("Complete() error = %v", err)
	}
	if requestPath != "/responses" {
		t.Fatalf("path = %q, want /responses", requestPath)
	}
	if captured.Model != "gpt-4.1-mini" || captured.MaxOutputTokens != 128 {
		t.Fatalf("unexpected request payload: %#v", captured)
	}
	if len(captured.Input) != 2 || captured.Input[0].Role != "developer" || captured.Input[1].Role != "user" {
		t.Fatalf("unexpected input roles: %#v", captured.Input)
	}
	if len(captured.Input[1].Content) != 1 || captured.Input[1].Content[0].Type != "input_text" || captured.Input[1].Content[0].Text != "hello" {
		t.Fatalf("unexpected input content: %#v", captured.Input)
	}
	if resp.Text != "hello from responses" {
		t.Fatalf("text = %q, want hello from responses", resp.Text)
	}
	if resp.FinishReason != "completed" {
		t.Fatalf("finish reason = %q, want completed", resp.FinishReason)
	}
	if resp.Usage.PromptTokens != 3 || resp.Usage.OutputTokens != 4 || resp.Usage.TotalTokens != 7 {
		t.Fatalf("unexpected usage: %#v", resp.Usage)
	}
}
