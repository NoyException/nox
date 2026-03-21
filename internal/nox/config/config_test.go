package config

import "testing"

func TestDefaultGlobal_EnablesLLMStreaming(t *testing.T) {
	cfg := DefaultGlobal()
	if !cfg.LLM.Stream {
		t.Fatal("expected default global config to enable llm streaming")
	}
}

func TestDefaultTerminalCommandWhitelistIncludesSafePrefixes(t *testing.T) {
	whitelist := DefaultTerminalCommandWhitelist()
	if whitelist == nil {
		t.Fatal("expected default whitelist")
	}
	tests := []struct {
		name   string
		tokens []string
	}{
		{name: "go version", tokens: []string{"go", "version"}},
		{name: "go env", tokens: []string{"go", "env"}},
		{name: "git status", tokens: []string{"git", "status"}},
		{name: "git diff --stat", tokens: []string{"git", "diff", "--stat"}},
		{name: "python version", tokens: []string{"python", "--version"}},
	}
	for _, tt := range tests {
		if _, ok := whitelist.Match(tt.tokens); !ok {
			t.Fatalf("expected %s to match default whitelist", tt.name)
		}
	}
}

func TestMergeTerminalCommandWhitelistsPreservesDefaultsAndAddsOverlay(t *testing.T) {
	base := DefaultTerminalCommandWhitelist()
	overlay := TerminalCommandWhitelistFromPrefixes([]string{"git", "log", "--oneline"})
	merged := MergeTerminalCommandWhitelists(base, overlay)
	if merged == nil {
		t.Fatal("expected merged whitelist")
	}
	if _, ok := merged.Match([]string{"go", "version"}); !ok {
		t.Fatal("expected default prefix to remain")
	}
	if _, ok := merged.Match([]string{"git", "log", "--oneline"}); !ok {
		t.Fatal("expected overlay prefix to be added")
	}
}
