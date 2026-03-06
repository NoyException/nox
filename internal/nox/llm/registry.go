package llm

import "fmt"

// Registry holds available providers.
// Runtime uses it to resolve a provider name to a concrete Client.
type Registry struct {
	clients map[Provider]Client
}

func NewRegistry() *Registry {
	return &Registry{clients: map[Provider]Client{}}
}

func (r *Registry) Register(c Client) error {
	if c == nil {
		return fmt.Errorf("llm: nil client")
	}
	p := c.Provider()
	if p == "" {
		return fmt.Errorf("llm: empty provider")
	}
	r.clients[p] = c
	return nil
}

func (r *Registry) Get(p Provider) (Client, bool) {
	c, ok := r.clients[p]
	return c, ok
}
