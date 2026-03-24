package llmreply

import (
	"strings"
	"testing"
)

func TestExtractReplyTagBlock_ReturnsBody(t *testing.T) {
	script, rest, found, err := extractReplyTagBlock("<script>\nprint(\"hello\")\n</script>", "script")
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

func TestExtractReplyTagBlock_AcceptsScriptLangAttribute(t *testing.T) {
	script, rest, found, err := extractReplyTagBlock("<script lang=\"starlark\">\nprint(\"hello\")\n</script>", "script")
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

func TestExtractReplyTagBlock_AllowsEmptyTail(t *testing.T) {
	script, rest, found, err := extractReplyTagBlock("   \n", "script")
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if found || script != "" || rest != "" {
		t.Fatalf("script=%q rest=%q found=%v", script, rest, found)
	}
}

func TestExtractReplyTagBlock_RejectsContentWithoutRecognizedTag(t *testing.T) {
	_, rest, found, err := extractReplyTagBlock("print(\"legacy\")\n", "script")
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

func TestExtractReplyTagBlock_OnlyTreatsColumnZeroCloseTagAsBoundary(t *testing.T) {
	script, rest, found, err := extractReplyTagBlock("<script>\nprint(\"before\")\n    </script>\nprint(\"still inside\")\n</script>\nnext", "script")
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if !found {
		t.Fatal("expected script block to be found")
	}
	if !strings.Contains(script, "    </script>") || !strings.Contains(script, "print(\"still inside\")") || !strings.Contains(script, "print(\"before\")") {
		t.Fatalf("script=%q", script)
	}
	if rest != "next" {
		t.Fatalf("rest=%q", rest)
	}
}
