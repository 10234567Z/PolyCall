package provider

import (
	"fmt"

	"polycall/internal/config"
)

// Registry retains the enabled provider clients and exposes lookup helpers.
type Registry struct {
	providers map[string]*Client
	order     []string
}

// NewRegistry builds clients for each enabled provider config.
func NewRegistry(configs []config.ProviderConfig) (*Registry, error) {
	if len(configs) == 0 {
		return nil, fmt.Errorf("no providers configured")
	}
	providers := make(map[string]*Client, len(configs))
	order := make([]string, 0, len(configs))
	for _, cfg := range configs {
		if _, exists := providers[cfg.Name]; exists {
			return nil, fmt.Errorf("duplicate provider name %q", cfg.Name)
		}
		providers[cfg.Name] = NewClient(cfg)
		order = append(order, cfg.Name)
	}
	return &Registry{
		providers: providers,
		order:     order,
	}, nil
}

// List returns a deterministic snapshot of registered provider names.
func (r *Registry) List() []string {
	out := make([]string, len(r.order))
	copy(out, r.order)
	return out
}

// Clients returns a filtered list of provider clients.
func (r *Registry) Clients(filter []string) ([]*Client, error) {
	if len(filter) == 0 {
		clients := make([]*Client, 0, len(r.order))
		for _, name := range r.order {
			clients = append(clients, r.providers[name])
		}
		return clients, nil
	}
	clients := make([]*Client, 0, len(filter))
	seen := map[string]struct{}{}
	for _, name := range filter {
		if _, exists := seen[name]; exists {
			continue
		}
		seen[name] = struct{}{}
		client, ok := r.providers[name]
		if !ok {
			return nil, fmt.Errorf("unknown provider %q", name)
		}
		clients = append(clients, client)
	}
	return clients, nil
}
