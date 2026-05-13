package runtime

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	noxconfig "github.com/nox/internal/nox/config"
	"github.com/nox/internal/nox/content"
	"github.com/nox/internal/nox/event"
	"github.com/nox/internal/nox/llm"
	"github.com/nox/internal/nox/session"
)

func TestEstimateMaterializedPromptTokens_UsesLongestKnownPrefixSample(t *testing.T) {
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

	sid, err := rt.CreateWorkerSession(context.Background(), "prompt usage ledger", nil)
	if err != nil {
		t.Fatalf("CreateWorkerSession: %v", err)
	}
	prefixOne := session.LLMMessage{Role: "system", Parts: []content.Part{content.TextPart("rules")}}
	prefixTwo := session.LLMMessage{Role: "user", Parts: []content.Part{content.TextPart("hello")}}
	suffix := session.LLMMessage{Role: "assistant", Parts: []content.Part{content.TextPart("world")}}

	prefixOnly := []session.LLMMessage{prefixOne, prefixTwo}
	prefixResult, err := rt.MaterializePromptForSession(sid, prefixOnly)
	if err != nil {
		t.Fatalf("MaterializePromptForSession(prefix): %v", err)
	}
	shorterResult, err := rt.MaterializePromptForSession(sid, prefixOnly[:1])
	if err != nil {
		t.Fatalf("MaterializePromptForSession(shorter): %v", err)
	}
	rt.recordPromptUsageSample(sid, shorterResult.Key.CacheKey(), shorterResult.EffectiveMessages, 50)
	rt.recordPromptUsageSample(sid, prefixResult.Key.CacheKey(), prefixResult.EffectiveMessages, 100)

	gotExact := rt.EstimateMaterializedPromptTokens(sid, prefixOnly)
	if gotExact != 100 {
		t.Fatalf("exact estimate = %d, want 100", gotExact)
	}

	extended := append(append([]session.LLMMessage(nil), prefixOnly...), suffix)
	gotExtended := rt.EstimateMaterializedPromptTokens(sid, extended)
	wantExtended := 100 + suffix.ApproxPromptTokenCost() + promptTokenEstimateMessageOverhead
	if gotExtended != wantExtended {
		t.Fatalf("extended estimate = %d, want %d", gotExtended, wantExtended)
	}
}

func TestBuildPromptUsageLedgerFromEvents_ReconstructsSamplesAndClearsDeletedSessions(t *testing.T) {
	requestedMessages := []json.RawMessage{
		event.MustMarshalPayload(llm.Message{
			Role:  "system",
			Parts: []content.Part{content.TextPart("rules")},
		}),
		event.MustMarshalPayload(llm.Message{
			Role:  "user",
			Parts: []content.Part{content.TextPart("hello")},
		}),
	}
	sid := uint64(7)
	events := []event.Event{
		{
			Seq:       1,
			ID:        "1",
			TS:        time.Unix(1, 0),
			Type:      event.TypeLLMRequested,
			SessionID: &sid,
			Payload: event.MustMarshalPayload(event.LLMRequestedPayload{
				RequestID:          "req-1",
				MaterializationKey: "key-1",
				Messages:           requestedMessages,
			}),
		},
		{
			Seq:       2,
			ID:        "2",
			TS:        time.Unix(2, 0),
			Type:      event.TypeLLMResponded,
			SessionID: &sid,
			Payload: event.MustMarshalPayload(event.LLMRespondedPayload{
				RequestID:    "req-1",
				PromptTokens: 123,
			}),
		},
	}

	ledger := buildPromptUsageLedgerFromEvents(events)
	bySession := ledger[session.ID(sid)]
	if len(bySession) != 1 {
		t.Fatalf("ledger session entries = %#v, want 1 key", bySession)
	}
	samples := bySession["key-1"]
	if len(samples) != 1 {
		t.Fatalf("samples = %#v, want 1", samples)
	}
	if samples[0].PromptTokens != 123 || len(samples[0].MessageFingerprints) != 2 {
		t.Fatalf("sample = %#v, want prompt_tokens=123 and 2 message fingerprints", samples[0])
	}

	events = append(events, event.Event{
		Seq:       3,
		ID:        "3",
		TS:        time.Unix(3, 0),
		Type:      event.TypeSessionDeleted,
		SessionID: &sid,
		Payload: event.MustMarshalPayload(event.SessionDeletedPayload{
			SessionID:         sid,
			DeletedSessionIDs: []uint64{sid},
		}),
	})
	ledger = buildPromptUsageLedgerFromEvents(events)
	if _, ok := ledger[session.ID(sid)]; ok {
		t.Fatalf("expected ledger for deleted session %d to be removed", sid)
	}
}
