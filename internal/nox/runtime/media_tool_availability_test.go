package runtime

import (
	"context"
	"strings"
	"testing"

	noxconfig "github.com/nox/internal/nox/config"
	"github.com/nox/internal/nox/content"
	"github.com/nox/internal/nox/llm"
	"github.com/nox/internal/nox/promptstate"
)

func TestPromptToolAvailability_AddsCurrentDegradedToolsForTextOnlyProvider(t *testing.T) {
	textClient := &recordingLLMClient{providerType: llm.ProviderType("text")}
	rt, _ := newMaterializationRuntimeForTest(t, "textonly", "text-model", false, map[string]testProviderFixture{
		"textonly": {
			config: noxconfig.ProviderConfig{
				Name:     "textonly",
				Type:     "text",
				Model:    "text-model",
				Protocol: noxconfig.ProviderProtocolChatCompletions,
			},
			client: textClient,
		},
	})
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	sid, err := rt.CreateWorkerSession(context.Background(), "degraded tools", nil)
	if err != nil {
		t.Fatalf("CreateWorkerSession: %v", err)
	}
	got := rt.PromptToolAvailability(sid, []promptstate.ToolAvailabilityStatus{
		{Name: "log", Permission: promptstate.ToolPermissionAllowed, Runtime: promptstate.ToolRuntimeAvailable},
	})
	var sawLogAttach bool
	var sawUserAttachments bool
	for _, item := range got {
		switch item.Name {
		case "log.attach":
			sawLogAttach = true
			if item.Runtime != promptstate.ToolRuntimeDegraded {
				t.Fatalf("log.attach runtime=%s want degraded", item.Runtime)
			}
			if !strings.Contains(item.RuntimeSummary, "attached images become text markers") || !strings.Contains(item.RuntimeSummary, "attached PDFs are delivered as extracted text or text summaries") {
				t.Fatalf("unexpected log.attach summary: %#v", item)
			}
		case "user_attachments":
			sawUserAttachments = true
			if item.Runtime != promptstate.ToolRuntimeDegraded {
				t.Fatalf("user_attachments runtime=%s want degraded", item.Runtime)
			}
			if !strings.Contains(item.RuntimeSummary, "pasted or imported images become text markers") || !strings.Contains(item.RuntimeSummary, "other pasted or imported files are downgraded to inline text or text summaries") {
				t.Fatalf("unexpected user_attachments summary: %#v", item)
			}
		}
	}
	if !sawLogAttach || !sawUserAttachments {
		t.Fatalf("expected degraded tool entries, got %#v", got)
	}
}

func TestDescribeSessionInputParts_UsesCurrentMaterializationSemantics(t *testing.T) {
	textClient := &recordingLLMClient{providerType: llm.ProviderType("text")}
	rt, _ := newMaterializationRuntimeForTest(t, "textonly", "text-model", false, map[string]testProviderFixture{
		"textonly": {
			config: noxconfig.ProviderConfig{
				Name:     "textonly",
				Type:     "text",
				Model:    "text-model",
				Protocol: noxconfig.ProviderProtocolChatCompletions,
			},
			client: textClient,
		},
	})
	defer func() { _, _ = rt.ForceExit(context.Background(), "cleanup") }()

	sid, err := rt.CreateWorkerSession(context.Background(), "attachment hints", nil)
	if err != nil {
		t.Fatalf("CreateWorkerSession: %v", err)
	}
	imageMeta, err := rt.MediaStore().ImportBytes("chart.png", []byte("fake-image"))
	if err != nil {
		t.Fatalf("ImportBytes(image): %v", err)
	}
	pdfMeta, err := rt.MediaStore().ImportBytes("spec.pdf", []byte("%PDF-1.4\n1 0 obj\n<<>>\nendobj\ntrailer\n<<>>\n%%EOF"))
	if err != nil {
		t.Fatalf("ImportBytes(pdf): %v", err)
	}
	textMeta, err := rt.MediaStore().ImportBytes("notes.txt", []byte("hello from attachment"))
	if err != nil {
		t.Fatalf("ImportBytes(text): %v", err)
	}
	hints, err := rt.DescribeSessionInputParts(context.Background(), sid, []content.Part{
		content.ImagePart(imageMeta.ID, imageMeta.MIMEType, "auto", "chart.png"),
		content.FilePart(pdfMeta.ID, pdfMeta.MIMEType, "spec.pdf"),
		content.FilePart(textMeta.ID, textMeta.MIMEType, "notes.txt"),
	})
	if err != nil {
		t.Fatalf("DescribeSessionInputParts: %v", err)
	}
	if len(hints) != 3 {
		t.Fatalf("hints=%d want 3 (%#v)", len(hints), hints)
	}
	joined := strings.Join(hints, "\n")
	if !strings.Contains(joined, "Attached image; current model will receive only a text marker.") {
		t.Fatalf("missing image hint: %q", joined)
	}
	if !strings.Contains(joined, "Attached PDF; current model will receive extracted text or a text summary.") {
		t.Fatalf("missing pdf hint: %q", joined)
	}
	if !strings.Contains(joined, "Attached file; current model will receive inline file text.") {
		t.Fatalf("missing text-file hint: %q", joined)
	}
}
