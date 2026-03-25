package llm

import (
	"fmt"
	"strings"
)

// Registry resolves configured provider names to concrete clients.
type Registry struct {
	clients map[string]Client
}

func NewRegistry() *Registry {
	return &Registry{clients: map[string]Client{}}
}

func (r *Registry) Register(name string, c Client) error {
	if c == nil {
		return fmt.Errorf("llm: nil client")
	}
	key := strings.TrimSpace(name)
	if key == "" {
		return fmt.Errorf("llm: empty provider name")
	}
	if _, ok := r.clients[key]; ok {
		return fmt.Errorf("llm: already registered: %s", key)
	}
	r.clients[key] = c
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
