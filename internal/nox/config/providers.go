package config

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/nox/internal/nox/llmreply"
)

const providersFileRelativePath = ".nox/providers.toml"

type ProviderConfig struct {
	Name     string
	Type     string
	Model    string
	Protocol ProviderProtocol
	BaseURL  string
	APIKey   string
}

type ProviderProtocol string

const (
	ProviderProtocolChatCompletions ProviderProtocol = "chat.completions"
	ProviderProtocolResponses       ProviderProtocol = "responses"
)

func (p ProviderConfig) Normalize() ProviderConfig {
	out := p
	out.Name = strings.TrimSpace(out.Name)
	out.Type = strings.TrimSpace(out.Type)
	out.Model = strings.TrimSpace(out.Model)
	out.Protocol = p.Protocol.Normalize()
	out.BaseURL = strings.TrimSpace(out.BaseURL)
	out.APIKey = strings.TrimSpace(out.APIKey)
	return out
}

func (p ProviderProtocol) Normalize() ProviderProtocol {
	switch strings.ToLower(strings.TrimSpace(string(p))) {
	case "", "chat.completions":
		return ProviderProtocolChatCompletions
	case "responses":
		return ProviderProtocolResponses
	default:
		return ProviderProtocol(strings.TrimSpace(string(p)))
	}
}

func (p ProviderProtocol) ReplyProtocol() (llmreply.Protocol, error) {
	switch p.Normalize() {
	case ProviderProtocolChatCompletions:
		return llmreply.ProtocolXMLReply, nil
	case ProviderProtocolResponses:
		return llmreply.ProtocolResponsesJSON, nil
	default:
		return "", fmt.Errorf("invalid provider protocol %q", p)
	}
}

func (p ProviderConfig) Validate() error {
	p = p.Normalize()
	if p.Name == "" {
		return fmt.Errorf("provider name is required")
	}
	if p.Type == "" {
		return fmt.Errorf("provider %q type is required", p.Name)
	}
	if p.Model == "" && strings.ToLower(p.Type) != "human" {
		return fmt.Errorf("provider %q model is required", p.Name)
	}
	if _, err := p.Protocol.ReplyProtocol(); err != nil {
		return fmt.Errorf("provider %q protocol is invalid: %w", p.Name, err)
	}
	switch strings.ToLower(p.Type) {
	case "mock", "human":
		return nil
	}
	if p.BaseURL == "" {
		return fmt.Errorf("provider %q base_url is required", p.Name)
	}
	if p.APIKey == "" {
		return fmt.Errorf("provider %q api key is required", p.Name)
	}
	return nil
}

func ProvidersFilePath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve user home: %w", err)
	}
	home = strings.TrimSpace(home)
	if home == "" {
		return "", fmt.Errorf("resolve user home: empty home directory")
	}
	return filepath.Join(home, filepath.FromSlash(providersFileRelativePath)), nil
}

func LoadUserProviders() ([]ProviderConfig, error) {
	path, err := ProvidersFilePath()
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("read providers file %q: %w", path, err)
	}
	return ParseProvidersTOML(string(data))
}

func SaveUserProviders(providers []ProviderConfig) error {
	path, err := ProvidersFilePath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create providers dir for %q: %w", path, err)
	}
	content, err := MarshalProvidersTOML(providers)
	if err != nil {
		return err
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		return fmt.Errorf("write providers file %q: %w", path, err)
	}
	return nil
}

func ParseProvidersTOML(content string) ([]ProviderConfig, error) {
	scanner := bufio.NewScanner(strings.NewReader(content))
	seen := map[string]struct{}{}
	var (
		out     []ProviderConfig
		current *ProviderConfig
		lineNo  int
	)
	flush := func() error {
		if current == nil {
			return nil
		}
		item := current.Normalize()
		if err := item.Validate(); err != nil {
			return err
		}
		if _, ok := seen[item.Name]; ok {
			return fmt.Errorf("duplicate provider name %q", item.Name)
		}
		seen[item.Name] = struct{}{}
		out = append(out, item)
		current = nil
		return nil
	}
	for scanner.Scan() {
		lineNo++
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if line == "[[providers]]" {
			if err := flush(); err != nil {
				return nil, err
			}
			current = &ProviderConfig{}
			continue
		}
		if current == nil {
			return nil, fmt.Errorf("providers.toml line %d: expected [[providers]]", lineNo)
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			return nil, fmt.Errorf("providers.toml line %d: invalid assignment", lineNo)
		}
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		unquoted, err := parseProvidersTOMLString(value)
		if err != nil {
			return nil, fmt.Errorf("providers.toml line %d: %w", lineNo, err)
		}
		switch key {
		case "name":
			current.Name = unquoted
		case "type":
			current.Type = unquoted
		case "model":
			current.Model = unquoted
		case "protocol":
			current.Protocol = ProviderProtocol(unquoted)
		case "base_url":
			current.BaseURL = unquoted
		case "api_key":
			current.APIKey = unquoted
		default:
			return nil, fmt.Errorf("providers.toml line %d: unknown key %q", lineNo, key)
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("scan providers.toml: %w", err)
	}
	if err := flush(); err != nil {
		return nil, err
	}
	return out, nil
}

func MarshalProvidersTOML(providers []ProviderConfig) (string, error) {
	items := make([]ProviderConfig, 0, len(providers))
	seen := map[string]struct{}{}
	for _, provider := range providers {
		item := provider.Normalize()
		if err := item.Validate(); err != nil {
			return "", err
		}
		if _, ok := seen[item.Name]; ok {
			return "", fmt.Errorf("duplicate provider name %q", item.Name)
		}
		seen[item.Name] = struct{}{}
		items = append(items, item)
	}
	var b strings.Builder
	for i, item := range items {
		if i > 0 {
			b.WriteString("\n")
		}
		b.WriteString("[[providers]]\n")
		b.WriteString("name = ")
		b.WriteString(quoteProvidersTOMLString(item.Name))
		b.WriteString("\n")
		b.WriteString("type = ")
		b.WriteString(quoteProvidersTOMLString(item.Type))
		b.WriteString("\n")
		b.WriteString("model = ")
		b.WriteString(quoteProvidersTOMLString(item.Model))
		b.WriteString("\n")
		b.WriteString("protocol = ")
		b.WriteString(quoteProvidersTOMLString(string(item.Protocol)))
		b.WriteString("\n")
		b.WriteString("base_url = ")
		b.WriteString(quoteProvidersTOMLString(item.BaseURL))
		b.WriteString("\n")
		b.WriteString("api_key = ")
		b.WriteString(quoteProvidersTOMLString(item.APIKey))
		b.WriteString("\n")
	}
	return b.String(), nil
}

func parseProvidersTOMLString(value string) (string, error) {
	if len(value) < 2 || value[0] != '"' || value[len(value)-1] != '"' {
		return "", fmt.Errorf("value must be a quoted string")
	}
	value = value[1 : len(value)-1]
	value = strings.ReplaceAll(value, `\\`, `\`)
	value = strings.ReplaceAll(value, `\"`, `"`)
	value = strings.ReplaceAll(value, `\n`, "\n")
	value = strings.ReplaceAll(value, `\r`, "\r")
	value = strings.ReplaceAll(value, `\t`, "\t")
	return value, nil
}

func quoteProvidersTOMLString(value string) string {
	value = strings.ReplaceAll(value, `\`, `\\`)
	value = strings.ReplaceAll(value, `"`, `\"`)
	value = strings.ReplaceAll(value, "\n", `\n`)
	value = strings.ReplaceAll(value, "\r", `\r`)
	value = strings.ReplaceAll(value, "\t", `\t`)
	return `"` + value + `"`
}
