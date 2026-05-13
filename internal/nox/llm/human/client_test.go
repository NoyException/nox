package human

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nox/internal/nox/content"
	"github.com/nox/internal/nox/llm"
)

type fakeRunner struct {
	result dialogResult
	err    error
	req    dialogRequest
}

func (r *fakeRunner) Run(_ context.Context, req dialogRequest) (dialogResult, error) {
	r.req = req
	if r.err != nil {
		return dialogResult{}, r.err
	}
	return r.result, nil
}

func TestCompleteSubmit(t *testing.T) {
	fr := &fakeRunner{result: dialogResult{Mode: "submit", Text: "manual answer"}}
	client := &Client{runner: fr}

	res, err := client.Complete(context.Background(), llm.Request{
		ID:       "req-1",
		Provider: llm.ProviderTypeHuman,
		Model:    "gpt-4o-mini",
		Timeout:  5 * time.Second,
		Messages: []llm.Message{
			content.NewTextMessage("system", "system prompt"),
			content.NewTextMessage("user", "user prompt"),
		},
		Metadata: map[string]any{"session_id": 7},
	})
	if err != nil {
		t.Fatalf("Complete() error = %v", err)
	}
	if res.Text != "manual answer" {
		t.Fatalf("response text = %q, want %q", res.Text, "manual answer")
	}
	if res.Provider != llm.ProviderTypeHuman {
		t.Fatalf("provider = %q, want %q", res.Provider, llm.ProviderTypeHuman)
	}
	if fr.req.Title != defaultDialogTitle {
		t.Fatalf("dialog title = %q, want %q", fr.req.Title, defaultDialogTitle)
	}
	if fr.req.Prompt == "" {
		t.Fatalf("prompt should not be empty")
	}
	if got, want := fr.req.AnswerTemplate, normalizeDialogNewlines(defaultAnswerTemplate); got != want {
		t.Fatalf("answer template = %q, want %q", got, want)
	}
}

func TestCompleteSimulatedTimeout(t *testing.T) {
	client := &Client{runner: &fakeRunner{result: dialogResult{Mode: "timeout"}}}

	_, err := client.Complete(context.Background(), llm.Request{ID: "req-2", Model: "test"})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Complete() error = %v, want deadline exceeded", err)
	}
}

func TestRenderPromptIncludesMessages(t *testing.T) {
	text := renderPrompt(llm.Request{
		ID:       "req-3",
		Provider: llm.ProviderTypeHuman,
		Model:    "demo-model",
		Messages: []llm.Message{
			content.NewTextMessage("system", "first"),
			content.NewTextMessage("user", "second"),
		},
	})
	if want := "[1] SYSTEM"; !strings.Contains(text, want) {
		t.Fatalf("rendered prompt missing %q: %s", want, text)
	}
	if want := "second"; !strings.Contains(text, want) {
		t.Fatalf("rendered prompt missing %q: %s", want, text)
	}
	if want := "temperature: 0"; !strings.Contains(text, want) {
		t.Fatalf("rendered prompt missing %q: %s", want, text)
	}
}

func TestRenderPromptIncludesScriptAttachmentNotes(t *testing.T) {
	text := renderPrompt(llm.Request{
		ID:       "req-4",
		Provider: llm.ProviderTypeHuman,
		Model:    "demo-model",
		Messages: []llm.Message{
			{
				Role: "developer",
				Parts: []content.Part{
					content.TextPart("# Script Output\nAttached PDF: spec.pdf"),
					content.FilePart("asset-spec", "application/pdf", "spec.pdf"),
				},
			},
		},
	})
	if want := "Attached PDF: spec.pdf"; !strings.Contains(text, want) {
		t.Fatalf("rendered prompt missing %q: %s", want, text)
	}
	if want := `<<NOX_ATTACHED_FILE name="spec.pdf" mime="application/pdf">>`; !strings.Contains(text, want) {
		t.Fatalf("rendered prompt missing attachment marker %q: %s", want, text)
	}
	if strings.Index(text, `<<NOX_ATTACHED_FILE name="spec.pdf" mime="application/pdf">>`) > strings.Index(text, "Attached PDF: spec.pdf") {
		t.Fatalf("expected attachment marker before script output text: %s", text)
	}
}

func TestRenderPromptUsesDistinctAttachmentMarkerForImages(t *testing.T) {
	text := renderPrompt(llm.Request{
		ID:       "req-5",
		Provider: llm.ProviderTypeHuman,
		Model:    "demo-model",
		Messages: []llm.Message{
			{
				Role: "user",
				Parts: []content.Part{
					content.TextPart("please inspect"),
					content.ImagePart("asset-image", "image/png", "low", "chart.png"),
				},
			},
		},
	})
	if want := `<<NOX_ATTACHED_IMAGE name="chart.png" mime="image/png" detail="low">>`; !strings.Contains(text, want) {
		t.Fatalf("rendered prompt missing image attachment marker %q: %s", want, text)
	}
}

func TestNormalizeDialogNewlines(t *testing.T) {
	got := normalizeDialogNewlines("a\nb\r\nc\rd")
	want := "a\r\nb\r\nc\r\nd"
	if got != want {
		t.Fatalf("normalizeDialogNewlines() = %q, want %q", got, want)
	}
}
