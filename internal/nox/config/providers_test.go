package config

import (
	"strings"
	"testing"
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
