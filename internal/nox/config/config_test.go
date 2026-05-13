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
		{name: "gofmt", tokens: []string{"gofmt"}},
		{name: "git status", tokens: []string{"git", "status"}},
		{name: "git blame", tokens: []string{"git", "blame", "README.md"}},
		{name: "git cat-file", tokens: []string{"git", "cat-file", "-t", "HEAD"}},
		{name: "git describe", tokens: []string{"git", "describe", "--always"}},
		{name: "git diff", tokens: []string{"git", "diff"}},
		{name: "git diff --stat", tokens: []string{"git", "diff", "--stat"}},
		{name: "git grep", tokens: []string{"git", "grep", "TODO"}},
		{name: "git ls-files", tokens: []string{"git", "ls-files"}},
		{name: "git ls-tree", tokens: []string{"git", "ls-tree", "HEAD"}},
		{name: "git log", tokens: []string{"git", "log", "--oneline"}},
		{name: "git merge-base", tokens: []string{"git", "merge-base", "HEAD", "HEAD"}},
		{name: "git rev-list", tokens: []string{"git", "rev-list", "--count", "HEAD"}},
		{name: "git show", tokens: []string{"git", "show", "HEAD"}},
		{name: "git branch", tokens: []string{"git", "branch", "--show-current"}},
		{name: "python version", tokens: []string{"python", "--version"}},
	}
	for _, tt := range tests {
		if _, ok := whitelist.Match(tt.tokens); !ok {
			t.Fatalf("expected %s to match default whitelist", tt.name)
		}
	}
	if _, ok := whitelist.Match([]string{"git", "branch", "-D", "main"}); ok {
		t.Fatal("expected mutating git branch invocation not to match default whitelist")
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
