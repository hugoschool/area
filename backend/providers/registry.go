package providers

import (
	"fmt"
	"sort"
	"sync"
)

// Registry stores the providers declared by the server.
type Registry struct {
	mu        sync.RWMutex
	providers map[string]Provider
}

// NewRegistry returns an empty registry.
func NewRegistry() *Registry {
	return &Registry{providers: make(map[string]Provider)}
}

// Register adds a provider. It rejects invalid declarations and duplicate IDs.
func (r *Registry) Register(p Provider) error {
	if err := p.Validate(); err != nil {
		return err
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if _, exists := r.providers[p.ID]; exists {
		return fmt.Errorf("providers: %q is already registered", p.ID)
	}

	r.providers[p.ID] = cloneProvider(p)
	return nil
}

// Get returns the provider with the given ID.
func (r *Registry) Get(id string) (Provider, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	p, ok := r.providers[id]
	return cloneProvider(p), ok
}

// List returns every provider sorted by ID.
func (r *Registry) List() []Provider {
	r.mu.RLock()
	defer r.mu.RUnlock()

	list := make([]Provider, 0, len(r.providers))
	for _, p := range r.providers {
		list = append(list, cloneProvider(p))
	}
	sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
	return list
}

// OAuth2Providers returns the providers using OAuth 2.0, sorted by ID.
func (r *Registry) OAuth2Providers() []Provider {
	all := r.List()
	list := make([]Provider, 0, len(all))
	for _, p := range all {
		if p.Auth == AuthOAuth2 {
			list = append(list, p)
		}
	}
	return list
}
