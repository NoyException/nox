package llmreply

import (
	"strings"
	"testing"
)

func TestExtractStarlarkScript_ReturnsBody(t *testing.T) {
	script, err := ExtractStarlarkScript("[starlark_begin]\nprint(\"hello\")\n")
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if strings.TrimSpace(script) != "print(\"hello\")" {
		t.Fatalf("script=%q", script)
	}
}

func TestExtractStarlarkScript_AllowsEmptyTail(t *testing.T) {
	script, err := ExtractStarlarkScript("   \n")
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if script != "" {
		t.Fatalf("script=%q, want empty", script)
	}
}

func TestExtractStarlarkScript_RejectsContentWithoutMarker(t *testing.T) {
	_, err := ExtractStarlarkScript("print(\"legacy\")\n")
	if err == nil {
		t.Fatalf("expected error")
	}
}
