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
