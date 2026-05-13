package runtime

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nox/internal/nox/action/tool"
	"github.com/nox/internal/nox/agent"
	noxconfig "github.com/nox/internal/nox/config"
	"github.com/nox/internal/nox/content"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/llm"
	"github.com/nox/internal/nox/media"
	"github.com/nox/internal/nox/promptstate"
	"github.com/nox/internal/nox/session"
)

type testProviderFixture struct {
	config noxconfig.ProviderConfig
	client llm.Client
}

func TestMaterializePromptForSession_ReusesCacheUntilProviderKeyChanges(t *testing.T) {
	visionClient := &recordingLLMClient{
		providerType: llm.ProviderType("vision"),
		mediaCaps: llm.MediaCapabilities{
			Images:             true,
			Files:              true,
			NativePDF:          true,
			StreamingWithMedia: true,
		},
	}
	textClient := &recordingLLMClient{
		providerType: llm.ProviderType("text"),
	}
	rt, _ := newMaterializationRuntimeForTest(t, "vision", "vision-model", false, map[string]testProviderFixture{
		"vision": {
			config: noxconfig.ProviderConfig{
				Name:     "vision",
				Type:     "vision",
				Model:    "vision-model",
				Protocol: noxconfig.ProviderProtocolResponses,
			},
			client: visionClient,
		},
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

	sid, err := rt.CreateWorkerSession(context.Background(), "materialize cache", nil)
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

	visionResult, err := rt.MaterializePromptForSession(sid, messages)
	if err != nil {
		t.Fatalf("MaterializePromptForSession(vision): %v", err)
	}
	if len(visionResult.Transforms) != 0 {
		t.Fatalf("vision transforms = %#v, want none", visionResult.Transforms)
	}
	if got := len(rt.materializedPromptCache[sid]); got != 1 {
		t.Fatalf("cache size after first materialization = %d, want 1", got)
	}

	visionAgain, err := rt.MaterializePromptForSession(sid, messages)
	if err != nil {
		t.Fatalf("MaterializePromptForSession(vision again): %v", err)
	}
	if visionAgain.Key.CacheKey() != visionResult.Key.CacheKey() {
		t.Fatalf("vision key changed unexpectedly: %q vs %q", visionAgain.Key.CacheKey(), visionResult.Key.CacheKey())
	}
	if got := len(rt.materializedPromptCache[sid]); got != 1 {
		t.Fatalf("cache size after repeated materialization = %d, want 1", got)
	}

	if err := rt.SetSessionProvider(context.Background(), sid, "textonly", "text-model"); err != nil {
		t.Fatalf("SetSessionProvider: %v", err)
	}
	textResult, err := rt.MaterializePromptForSession(sid, messages)
	if err != nil {
		t.Fatalf("MaterializePromptForSession(text): %v", err)
	}
	if textResult.Key.CacheKey() == visionResult.Key.CacheKey() {
		t.Fatalf("expected provider switch to change materialization key, got %q", textResult.Key.CacheKey())
	}
	if len(textResult.Transforms) != 1 {
		t.Fatalf("text transforms = %#v, want 1 transform", textResult.Transforms)
	}
	if len(textResult.EffectiveMessages) != 1 {
		t.Fatalf("effective messages = %d, want 1", len(textResult.EffectiveMessages))
	}
	if content.HasNonTextParts(textResult.EffectiveMessages[0].Parts) {
		t.Fatalf("effective message still has non-text parts: %#v", textResult.EffectiveMessages[0].Parts)
	}
	if got := textResult.EffectiveMessages[0].PlainText(); !strings.Contains(got, "[image:chart.png]") || !strings.Contains(got, "downgraded to text") {
		t.Fatalf("effective text = %q, want downgraded image text", got)
	}
	if got := len(rt.materializedPromptCache[sid]); got != 2 {
		t.Fatalf("cache size after provider switch = %d, want 2", got)
	}

	if _, err := rt.MaterializePromptForSession(sid, messages); err != nil {
		t.Fatalf("MaterializePromptForSession(text again): %v", err)
	}
	if got := len(rt.materializedPromptCache[sid]); got != 2 {
		t.Fatalf("cache size after repeated text materialization = %d, want 2", got)
	}
}

func TestRequestLLMAsync_EmitsCanonicalAndEffectiveMaterializedPrompt(t *testing.T) {
	textClient := &recordingLLMClient{
		providerType: llm.ProviderType("text"),
	}
	rt, logPath := newMaterializationRuntimeForTest(t, "textonly", "text-model", false, map[string]testProviderFixture{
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

	sid, err := rt.CreateWorkerSession(context.Background(), "text only request", nil)
	if err != nil {
		t.Fatalf("CreateWorkerSession: %v", err)
	}
	imageMeta, err := rt.MediaStore().ImportBytes("chart.png", []byte("fake-image"))
	if err != nil {
		t.Fatalf("ImportBytes(image): %v", err)
	}
	fileMeta, err := rt.MediaStore().ImportBytes("notes.txt", []byte("hello from attachment\nsecond line"))
	if err != nil {
		t.Fatalf("ImportBytes(file): %v", err)
	}
	aid := agent.AgentID(77)
	mailbox := make(chan event.Event, 4)
	rt.RegisterAgentMailbox(aid, mailbox)

	rt.requestLLMAsync(context.Background(), aid, sid, promptRequestWithUserParts(
		content.TextPart("please inspect"),
		content.ImagePart(imageMeta.ID, imageMeta.MIMEType, "auto", "chart.png"),
		content.FilePart(fileMeta.ID, fileMeta.MIMEType, "notes.txt"),
	))

	select {
	case msg := <-mailbox:
		if msg.Type != event.TypeLLMResultReady {
			t.Fatalf("mailbox event = %s, want %s", msg.Type, event.TypeLLMResultReady)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for llm_result_ready")
	}

	requests := textClient.Requests()
	if len(requests) != 1 {
		t.Fatalf("client requests = %d, want 1", len(requests))
	}
	for _, msg := range requests[0].Messages {
		if content.HasNonTextParts(msg.Parts) {
			t.Fatalf("client received non-text parts: %#v", msg.Parts)
		}
	}
	if got := flattenPromptText(requests[0].Messages); !strings.Contains(got, "[image:chart.png]") || !strings.Contains(got, "hello from attachment") {
		t.Fatalf("client effective text = %q, want downgraded image + inline file text", got)
	}

	evts, err := event.ReadFile(logPath)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	var requested event.LLMRequestedPayload
	found := false
	for _, evt := range evts {
		if evt.Type != event.TypeLLMRequested {
			continue
		}
		if err := json.Unmarshal(evt.Payload, &requested); err != nil {
			t.Fatalf("unmarshal llm_requested: %v", err)
		}
		found = true
	}
	if !found {
		t.Fatal("missing llm_requested event")
	}
	if strings.TrimSpace(requested.MaterializationKey) == "" {
		t.Fatal("expected materialization_key in llm_requested")
	}
	if len(requested.Transforms) != 2 {
		t.Fatalf("transforms = %#v, want 2 transforms", requested.Transforms)
	}

	canonicalMessages := decodeMaterializationMessages(t, requested.CanonicalMessages)
	if !messagesContainNonTextParts(canonicalMessages) {
		t.Fatalf("canonical messages lost non-text parts: %#v", canonicalMessages)
	}

	effectiveMessages := decodeMaterializationMessages(t, requested.Messages)
	if messagesContainNonTextParts(effectiveMessages) {
		t.Fatalf("effective messages still have non-text parts: %#v", effectiveMessages)
	}
	if got := flattenPromptText(effectiveMessages); !strings.Contains(got, "[image:chart.png]") || !strings.Contains(got, "hello from attachment") {
		t.Fatalf("effective prompt text = %q, want downgraded image + inline file text", got)
	}
}

func newMaterializationRuntimeForTest(t *testing.T, defaultProvider string, defaultModel string, stream bool, providers map[string]testProviderFixture) (*Runtime, string) {
	t.Helper()

	dir := t.TempDir()
	mediaStore := media.NewStore(dir)
	if mediaStore == nil {
		t.Fatal("expected media store")
	}
	cfg := noxconfig.DefaultRuntime()
	cfg.Agent.WorkspaceRoot = dir
	cfg.Global.LogPath = dir + "\\events.jsonl"
	cfg.Global.LLM.Provider = defaultProvider
	cfg.Global.LLM.Model = defaultModel
	cfg.Global.LLM.Stream = stream

	normalized, err := cfg.Normalize()
	if err != nil {
		t.Fatalf("Normalize: %v", err)
	}

	reg := llm.NewRegistry()
	for name, fixture := range providers {
		if err := reg.RegisterConfig(fixture.config, fixture.client); err != nil {
			t.Fatalf("RegisterConfig(%s): %v", name, err)
		}
	}

	rt, err := NewWithConfig(normalized, Deps{
		ToolRegistry: tool.NewRegistry(),
		MediaStore:   mediaStore,
		LLMRegistry:  reg,
	})
	if err != nil {
		t.Fatalf("NewWithConfig: %v", err)
	}
	return rt, normalized.Global.LogPath
}

func promptRequestWithUserParts(parts ...content.Part) session.LLMRequest {
	return session.LLMRequest{
		Prompt: &promptstate.Request{
			LocalContext: promptstate.LocalContext{
				TurnBundles: []promptstate.TurnBundle{{
					Turn: 1,
					UserMessages: []promptstate.TurnUserMessage{{
						Parts: content.CloneParts(parts),
					}},
				}},
			},
		},
	}
}

func decodeMaterializationMessages(t *testing.T, raws []json.RawMessage) []llm.Message {
	t.Helper()
	out := make([]llm.Message, 0, len(raws))
	for _, raw := range raws {
		var msg llm.Message
		if err := json.Unmarshal(raw, &msg); err != nil {
			t.Fatalf("unmarshal llm message: %v", err)
		}
		out = append(out, msg)
	}
	return out
}

func messagesContainNonTextParts(messages []llm.Message) bool {
	for _, msg := range messages {
		if content.HasNonTextParts(msg.Parts) {
			return true
		}
	}
	return false
}

func flattenPromptText(messages []llm.Message) string {
	parts := make([]string, 0, len(messages))
	for _, msg := range messages {
		text := strings.TrimSpace(msg.PlainText())
		if text == "" {
			continue
		}
		parts = append(parts, text)
	}
	return strings.Join(parts, "\n")
}
