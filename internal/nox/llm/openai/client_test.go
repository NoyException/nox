package openai

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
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
			PromptCacheKey  string `json:"prompt_cache_key"`
			Metadata        any    `json:"metadata"`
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
		Metadata: map[string]any{
			"session_id": 42,
		},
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
	if captured.PromptCacheKey != "session:42" {
		t.Fatalf("prompt_cache_key = %q, want session:42", captured.PromptCacheKey)
	}
	if captured.Metadata != nil {
		t.Fatalf("responses request should omit metadata for gateway compatibility, got %#v", captured.Metadata)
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

func TestStream_ResponsesProtocolUsesResponsesStreamingEndpoint(t *testing.T) {
	var (
		requestPath string
		requestBody map[string]any
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestPath = r.URL.Path
		defer r.Body.Close()
		if err := json.NewDecoder(r.Body).Decode(&requestBody); err != nil {
			t.Fatalf("decode request body: %v", err)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(strings.Join([]string{
			"event: response.output_text.delta",
			`data: {"type":"response.output_text.delta","sequence_number":1,"item_id":"msg_1","output_index":0,"content_index":0,"delta":"hello "}`,
			"",
			"event: response.output_text.delta",
			`data: {"type":"response.output_text.delta","sequence_number":2,"item_id":"msg_1","output_index":0,"content_index":0,"delta":"world"}`,
			"",
			"event: response.completed",
			`data: {"type":"response.completed","sequence_number":3,"response":{"id":"resp_123","model":"gpt-5.4","status":"completed","output":[{"id":"msg_1","type":"message","status":"completed","role":"assistant","content":[{"type":"output_text","text":"hello world","annotations":[]}]}],"usage":{"input_tokens":3,"input_tokens_details":{"cached_tokens":0},"output_tokens":2,"output_tokens_details":{"reasoning_tokens":0},"total_tokens":5}}}`,
			"",
		}, "\n")))
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
	}))
	defer srv.Close()

	c := New("test-key")
	c.BaseURL = srv.URL
	c.HTTP = srv.Client()
	c.Protocol = "responses"

	stream, err := c.Stream(context.Background(), llm.Request{
		ID:       "test-stream",
		Model:    "gpt-5.4",
		Protocol: "responses",
		Metadata: map[string]any{
			"session_id": 99,
		},
		Messages: []llm.Message{
			{Role: "developer", Content: "follow the runtime protocol"},
			{Role: "user", Content: "hello"},
		},
	})
	if err != nil {
		t.Fatalf("Stream() error = %v", err)
	}
	defer stream.Close()

	delta1, err := stream.Recv(context.Background())
	if err != nil {
		t.Fatalf("Recv() first delta error = %v", err)
	}
	if delta1.Text != "hello " {
		t.Fatalf("first delta = %q, want hello ", delta1.Text)
	}

	delta2, err := stream.Recv(context.Background())
	if err != nil {
		t.Fatalf("Recv() second delta error = %v", err)
	}
	if delta2.Text != "world" {
		t.Fatalf("second delta = %q, want world", delta2.Text)
	}

	if _, err := stream.Recv(context.Background()); !errors.Is(err, io.EOF) {
		t.Fatalf("Recv() final error = %v, want EOF", err)
	}

	finaler, ok := stream.(llm.StreamFinalResponse)
	if !ok {
		t.Fatal("stream does not expose final response")
	}
	final, ok := finaler.FinalResponse()
	if !ok {
		t.Fatal("FinalResponse() = not available")
	}
	if final.ID == "" || final.Model != "gpt-5.4" || final.Text != "hello world" {
		t.Fatalf("unexpected final response: %#v", final)
	}
	if requestPath != "/responses" {
		t.Fatalf("path = %q, want /responses", requestPath)
	}
	if _, ok := requestBody["metadata"]; ok {
		t.Fatalf("responses streaming request should omit metadata for gateway compatibility, got %#v", requestBody["metadata"])
	}
	if got, ok := requestBody["prompt_cache_key"].(string); !ok || got != "session:99" {
		t.Fatalf("prompt_cache_key = %#v, want session:99", requestBody["prompt_cache_key"])
	}
	if streamValue, ok := requestBody["stream"].(bool); !ok || !streamValue {
		t.Fatalf("stream flag = %#v, want true", requestBody["stream"])
	}
}

func TestResponsesPromptCacheKey_PrefersExplicitMetadataKey(t *testing.T) {
	c := New("test-key")
	got := c.responsesPromptCacheKey(llm.Request{
		Metadata: map[string]any{
			"prompt_cache_key": "stable-user-7",
			"session_id":       42,
		},
	})
	if got != "stable-user-7" {
		t.Fatalf("responsesPromptCacheKey() = %q, want stable-user-7", got)
	}
}
