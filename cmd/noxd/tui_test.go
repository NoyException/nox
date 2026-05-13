package main

import (
	"flag"
	"os"
	"reflect"
	"testing"
)

func TestMainDispatch_DefaultsToTUIArgs(t *testing.T) {
	if got := tuiArgs(nil); len(got) != 0 {
		t.Fatalf("tuiArgs(nil) = %#v, want empty", got)
	}

	args := []string{"-log", "events.jsonl"}
	if got := tuiArgs(args); !reflect.DeepEqual(got, args) {
		t.Fatalf("tuiArgs(%#v) = %#v, want same args", args, got)
	}
}

func TestMainDispatch_StripsExplicitTUISubcommand(t *testing.T) {
	args := []string{"tui", "-log", "events.jsonl"}
	want := []string{"-log", "events.jsonl"}
	if got := tuiArgs(args); !reflect.DeepEqual(got, want) {
		t.Fatalf("tuiArgs(%#v) = %#v, want %#v", args, got, want)
	}
}

func TestMainDispatch_RunSubcommandUsesHeadlessArgs(t *testing.T) {
	args := []string{"run", "-ticks", "1"}
	want := []string{"-ticks", "1"}
	got, ok := headlessRunArgs(args)
	if !ok {
		t.Fatalf("headlessRunArgs(%#v) ok=false, want true", args)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("headlessRunArgs(%#v) = %#v, want %#v", args, got, want)
	}

	if got, ok := headlessRunArgs([]string{"-ticks", "1"}); ok || got != nil {
		t.Fatalf("headlessRunArgs without run = %#v, %v; want nil, false", got, ok)
	}
}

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

	if err := fs.Parse([]string{"-llm-provider", "openai"}); err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if got := *llmProvider; got != "openai" {
		t.Fatalf("llm-provider = %q, want openai", got)
	}
}

func TestTUIFlags_DefaultHistoryCompressionBudgetsFromEnv(t *testing.T) {
	t.Setenv("NOX_HISTORY_COMPRESSION_TRIGGER_TOKENS", "4321")
	t.Setenv("NOX_HISTORY_COMPRESSION_TARGET_TOKENS", "2100")

	fs := flag.NewFlagSet("tui", flag.ContinueOnError)
	historyCompressionTriggerTokens := fs.Int("history-compression-trigger-tokens", getenvDefaultInt("NOX_HISTORY_COMPRESSION_TRIGGER_TOKENS", 100000), "")
	historyCompressionTargetTokens := fs.Int("history-compression-target-tokens", getenvDefaultInt("NOX_HISTORY_COMPRESSION_TARGET_TOKENS", 20000), "")

	if err := fs.Parse(nil); err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if got := *historyCompressionTriggerTokens; got != 4321 {
		t.Fatalf("history-compression-trigger-tokens default = %d, want 4321", got)
	}
	if got := *historyCompressionTargetTokens; got != 2100 {
		t.Fatalf("history-compression-target-tokens default = %d, want 2100", got)
	}
}

func TestCleanupEmptyCrashOutput_RemovesEmptyFile(t *testing.T) {
	path := t.TempDir() + string(os.PathSeparator) + "crash.log"
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	cleanupEmptyCrashOutput(path)

	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("expected empty crash log to be removed, stat err=%v", err)
	}
}

func TestCleanupEmptyCrashOutput_KeepsNonEmptyFile(t *testing.T) {
	path := t.TempDir() + string(os.PathSeparator) + "crash.log"
	if err := os.WriteFile(path, []byte("boom"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	cleanupEmptyCrashOutput(path)

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if string(data) != "boom" {
		t.Fatalf("data=%q want boom", string(data))
	}
}
