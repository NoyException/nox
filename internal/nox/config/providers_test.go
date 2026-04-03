package config

import (
	"strings"
	"testing"

	"github.com/nox/internal/nox/llmreply"
)

func TestProviderConfigValidate_RequiresBaseURLForOpenAICompatibleProviders(t *testing.T) {
	err := (ProviderConfig{
		Name:   "demo",
		Type:   "openai",
		Model:  "gpt-5.4",
		APIKey: "secret",
	}).Validate()
	if err == nil {
		t.Fatal("expected missing base_url to fail validation")
	}
	if !strings.Contains(err.Error(), `provider "demo" base_url is required`) {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestProviderConfigValidate_MockDoesNotRequireBaseURL(t *testing.T) {
	err := (ProviderConfig{
		Name:  "demo",
		Type:  "mock",
		Model: "mock-model",
	}).Validate()
	if err != nil {
		t.Fatalf("Validate: %v", err)
	}
}

func TestParseAndMarshalProvidersTOML_PreservesProtocol(t *testing.T) {
	input := "[[providers]]\n" +
		"name = \"demo\"\n" +
		"type = \"openai\"\n" +
		"model = \"gpt-4o-mini\"\n" +
		"protocol = \"responses\"\n" +
		"base_url = \"https://example.test/v1\"\n" +
		"api_key = \"secret\"\n"

	providers, err := ParseProvidersTOML(input)
	if err != nil {
		t.Fatalf("ParseProvidersTOML: %v", err)
	}
	if len(providers) != 1 || providers[0].Protocol != ProviderProtocolResponses {
		t.Fatalf("protocol not preserved after parse: %#v", providers)
	}

	out, err := MarshalProvidersTOML(providers)
	if err != nil {
		t.Fatalf("MarshalProvidersTOML: %v", err)
	}
	if !strings.Contains(out, "protocol = \"responses\"") {
		t.Fatalf("marshal output missing protocol: %s", out)
	}
}

func TestProviderProtocolReplyProtocol(t *testing.T) {
	got, err := ProviderProtocolResponses.ReplyProtocol()
	if err != nil {
		t.Fatalf("ReplyProtocol: %v", err)
	}
	if got != llmreply.ProtocolResponsesJSON {
		t.Fatalf("reply protocol = %q", got)
	}
}

func TestProviderProtocolNormalize_DoesNotAcceptReplyProtocolAliases(t *testing.T) {
	if got := ProviderProtocol("xml_reply").Normalize(); got != ProviderProtocol("xml_reply") {
		t.Fatalf("Normalize(xml_reply) = %q", got)
	}
	if got := ProviderProtocol("responses_json").Normalize(); got != ProviderProtocol("responses_json") {
		t.Fatalf("Normalize(responses_json) = %q", got)
	}
}

func TestProviderConfigValidate_RejectsReplyProtocolAlias(t *testing.T) {
	err := (ProviderConfig{
		Name:     "demo",
		Type:     "openai",
		Model:    "gpt-5.4",
		Protocol: ProviderProtocol("xml_reply"),
		BaseURL:  "https://example.test/v1",
		APIKey:   "secret",
	}).Validate()
	if err == nil || !strings.Contains(err.Error(), "protocol is invalid") {
		t.Fatalf("err=%v", err)
	}
}
