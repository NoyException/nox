package main

import (
	"flag"
	"os"
	"path/filepath"
	"testing"
)

func TestRuntimeConfigFlags_LoadsTerminalWhitelistFromYAMLFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "terminal-whitelist.yaml")
	content := "prefixes:\n  - [go, version]\n  - [git, status]\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	fs := flag.NewFlagSet("runtime", flag.ContinueOnError)
	flags := bindRuntimeConfigFlags(fs)
	if err := fs.Parse([]string{"-terminal-whitelist-file", path}); err != nil {
		t.Fatalf("Parse: %v", err)
	}
	cfg, err := flags.Global("events.jsonl")
	if err != nil {
		t.Fatalf("Global: %v", err)
	}
	if cfg.Terminal.CommandWhitelist == nil {
		t.Fatal("expected whitelist to load")
	}
	if _, ok := cfg.Terminal.CommandWhitelist.Match([]string{"go", "version"}); !ok {
		t.Fatal("expected go version to be whitelisted")
	}
	if _, ok := cfg.Terminal.CommandWhitelist.Match([]string{"git", "status"}); !ok {
		t.Fatal("expected git status to be whitelisted")
	}
	if _, ok := cfg.Terminal.CommandWhitelist.Match([]string{"python", "--version"}); !ok {
		t.Fatal("expected YAML file to merge with default whitelist")
	}
}
