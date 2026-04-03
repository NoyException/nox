package llm

import (
	"fmt"
	"strings"

	"github.com/nox/internal/nox/config"
)

// Registry resolves configured provider names to concrete clients.
type Registry struct {
	clients map[string]Client
	configs map[string]config.ProviderConfig
}

func NewRegistry() *Registry {
	return &Registry{clients: map[string]Client{}, configs: map[string]config.ProviderConfig{}}
}

func (r *Registry) Register(name string, c Client) error {
	return r.RegisterConfig(config.ProviderConfig{Name: name, Type: string(c.ProviderType())}, c)
}

func (r *Registry) RegisterConfig(cfg config.ProviderConfig, c Client) error {
	if c == nil {
		return fmt.Errorf("llm: nil client")
	}
	item := cfg.Normalize()
	key := strings.TrimSpace(item.Name)
	if key == "" {
		return fmt.Errorf("llm: empty provider name")
	}
	if _, ok := r.clients[key]; ok {
		return fmt.Errorf("llm: already registered: %s", key)
	}
	r.clients[key] = c
	item.Name = key
	if strings.TrimSpace(item.Type) == "" {
		item.Type = string(c.ProviderType())
	}
	r.configs[key] = item
	return nil
}

func (r *Registry) Get(name string) (Client, bool) {
	if r == nil {
		return nil, false
	}
	key := strings.TrimSpace(name)
	c, ok := r.clients[key]
	return c, ok
}

func (r *Registry) Info(name string) (config.ProviderConfig, bool) {
	if r == nil {
		return config.ProviderConfig{}, false
	}
	key := strings.TrimSpace(name)
	cfg, ok := r.configs[key]
	if !ok {
		return config.ProviderConfig{}, false
	}
	return cfg, true
}
