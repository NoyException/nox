package llmreply

import (
	"strings"
	"testing"
)

func TestExtractStarlarkScript_ReturnsBody(t *testing.T) {
	script := ExtractStarlarkScript("<script_abcde>\nprint(\"hello\")\n</script_abcde>\n")
	if strings.TrimSpace(script) != "print(\"hello\")" {
		t.Fatalf("script=%q", script)
	}
}

func TestExtractStarlarkScript_AllowsEmptyTail(t *testing.T) {
	script := ExtractStarlarkScript("   \n")
	if script != "" {
		t.Fatalf("script=%q, want empty", script)
	}
}

func TestExtractStarlarkScript_FallsBackToLegacyRawTail(t *testing.T) {
	script := ExtractStarlarkScript("print(\"legacy\")\n")
	if strings.TrimSpace(script) != "print(\"legacy\")" {
		t.Fatalf("script=%q", script)
	}
}
