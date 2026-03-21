package llmreply

import (
	"strings"
	"testing"
)

func TestExtractDynamicTagBlock_ReturnsBody(t *testing.T) {
	script, rest, found, err := extractDynamicTagBlock("<script_cd34 lang=\"starlark\">\nprint(\"hello\")\n</script_cd34>", "script")
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if !found {
		t.Fatal("expected script block to be found")
	}
	if strings.TrimSpace(script) != "print(\"hello\")" {
		t.Fatalf("script=%q", script)
	}
	if rest != "" {
		t.Fatalf("rest=%q, want empty", rest)
	}
}

func TestExtractDynamicTagBlock_AllowsEmptyTail(t *testing.T) {
	script, rest, found, err := extractDynamicTagBlock("   \n", "script")
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if found || script != "" || rest != "" {
		t.Fatalf("script=%q rest=%q found=%v", script, rest, found)
	}
}

func TestExtractDynamicTagBlock_RejectsContentWithoutRecognizedTag(t *testing.T) {
	_, rest, found, err := extractDynamicTagBlock("print(\"legacy\")\n", "script")
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if found {
		t.Fatal("expected block to be absent")
	}
	if strings.TrimSpace(rest) != "print(\"legacy\")" {
		t.Fatalf("rest=%q", rest)
	}
}
