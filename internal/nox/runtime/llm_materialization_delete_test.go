package runtime

import (
	"context"
	"testing"

	noxconfig "github.com/nox/internal/nox/config"
	"github.com/nox/internal/nox/content"
	"github.com/nox/internal/nox/llm"
	"github.com/nox/internal/nox/session"
)

func TestDeleteSession_ClearsPromptMaterializationState(t *testing.T) {
	textClient := &recordingLLMClient{
		providerType: llm.ProviderType("text"),
	}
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

	sid, err := rt.CreateWorkerSession(context.Background(), "materialize delete cleanup", nil)
	if err != nil {
		t.Fatalf("CreateWorkerSession: %v", err)
	}
	imageMeta, err := rt.MediaStore().ImportBytes("chart.png", []byte("fake-image"))
	if err != nil {
		t.Fatalf("ImportBytes(image): %v", err)
	}
	messages := []session.LLMMessage{{
		Role: "user",
		Parts: []content.Part{
			content.TextPart("inspect"),
			content.ImagePart(imageMeta.ID, imageMeta.MIMEType, "auto", "chart.png"),
		},
	}}

	result, err := rt.MaterializePromptForSession(sid, messages)
	if err != nil {
		t.Fatalf("MaterializePromptForSession: %v", err)
	}
	if got := len(rt.materializedPromptCache[sid]); got == 0 {
		t.Fatalf("cache size before delete = %d, want > 0", got)
	}
	rt.recordPromptUsageSample(sid, result.Key.CacheKey(), result.EffectiveMessages, 123)
	if got := len(rt.promptUsageLedger[sid]); got == 0 {
		t.Fatalf("ledger size before delete = %d, want > 0", got)
	}

	if err := rt.DeleteSession(context.Background(), sid); err != nil {
		t.Fatalf("DeleteSession: %v", err)
	}
	if _, ok := rt.materializedPromptCache[sid]; ok {
		t.Fatalf("expected materializedPromptCache[%d] to be cleared", sid)
	}
	if _, ok := rt.promptUsageLedger[sid]; ok {
		t.Fatalf("expected promptUsageLedger[%d] to be cleared", sid)
	}
}
