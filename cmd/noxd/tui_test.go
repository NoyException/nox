package main

import (
	"flag"
	"os"
	"testing"
)

func TestTUIFlags_DefaultLLMProviderFromEnv(t *testing.T) {
	t.Setenv("NOX_LLM_PROVIDER", "deepseek")
	t.Setenv("NOX_LLM_MODEL", "deepseek-chat")
	t.Setenv("NOX_DEEPSEEK_API_KEY", "test-key")

	fs := flag.NewFlagSet("tui", flag.ContinueOnError)
	llmProvider := fs.String("llm-provider", getenvDefault("NOX_LLM_PROVIDER", "mock"), "")
	llmModel := fs.String("llm-model", getenvDefault("NOX_LLM_MODEL", "gpt-4o-mini"), "")
	deepseekKey := fs.String("deepseek-key", os.Getenv("NOX_DEEPSEEK_API_KEY"), "")

	if err := fs.Parse(nil); err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if got := *llmProvider; got != "deepseek" {
		t.Fatalf("llm-provider default = %q, want deepseek", got)
	}
	if got := *llmModel; got != "deepseek-chat" {
		t.Fatalf("llm-model default = %q, want deepseek-chat", got)
	}
	if got := *deepseekKey; got != "test-key" {
		t.Fatalf("deepseek-key default = %q, want test-key", got)
	}
}

func TestTUIFlags_ExplicitProviderOverridesEnv(t *testing.T) {
	t.Setenv("NOX_LLM_PROVIDER", "deepseek")

	fs := flag.NewFlagSet("tui", flag.ContinueOnError)
	llmProvider := fs.String("llm-provider", getenvDefault("NOX_LLM_PROVIDER", "mock"), "")

	if err := fs.Parse([]string{"-llm-provider", "chatgpt"}); err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if got := *llmProvider; got != "chatgpt" {
		t.Fatalf("llm-provider = %q, want chatgpt", got)
	}
}
