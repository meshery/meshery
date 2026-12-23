package ai

import (
	"context"
	"fmt"
	"sort"
	"sync"
)

// Registry manages configured LLMProvider instances in a thread-safe manner.
type Registry struct {
	mu        sync.RWMutex
	providers map[string]LLMProvider
}

// NewRegistry returns an empty provider registry.
func NewRegistry() *Registry {
	return &Registry{
		providers: make(map[string]LLMProvider),
	}
}

// Register adds a provider by its Name(). Duplicate registrations are rejected
// rather than silently overwriting an existing provider.
func (r *Registry) Register(p LLMProvider) error {
	if p == nil || p.Name() == "" {
		return &ProviderError{Provider: "registry", Sentinel: ErrInvalidConfig, Message: "provider and name must be non-empty"}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.providers[p.Name()]; exists {
		return &ProviderError{Provider: p.Name(), Sentinel: ErrInvalidConfig, Message: fmt.Sprintf("provider %q is already registered", p.Name())}
	}
	r.providers[p.Name()] = p
	return nil
}

// Get returns the provider registered under name.
func (r *Registry) Get(name string) (LLMProvider, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	p, ok := r.providers[name]
	if !ok {
		return nil, &ProviderError{Provider: name, Sentinel: ErrProviderNotFound, Message: fmt.Sprintf("provider %q is not registered", name)}
	}
	return p, nil
}

// List returns all registered providers sorted deterministically by Name().
func (r *Registry) List() []LLMProvider {
	r.mu.RLock()
	defer r.mu.RUnlock()
	names := make([]string, 0, len(r.providers))
	for name := range r.providers {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]LLMProvider, 0, len(names))
	for _, name := range names {
		out = append(out, r.providers[name])
	}
	return out
}

// ListAllModels queries all registered providers concurrently and aggregates
// their models and sanitized per-provider statuses. A failure in one provider
// does not fail the overall response.
func (r *Registry) ListAllModels(ctx context.Context) ModelsResponse {
	providers := r.List()
	resp := ModelsResponse{
		Models:    make([]ModelInfo, 0),
		Providers: make(map[string]ProviderStatus, len(providers)),
	}
	if len(providers) == 0 {
		return resp
	}

	type result struct {
		name   string
		models []ModelInfo
		err    error
	}

	ch := make(chan result, len(providers))
	var wg sync.WaitGroup
	for _, p := range providers {
		wg.Add(1)
		go func(prov LLMProvider) {
			defer wg.Done()
			models, err := prov.ListModels(ctx)
			ch <- result{name: prov.Name(), models: models, err: err}
		}(p)
	}
	wg.Wait()
	close(ch)

	for res := range ch {
		if res.err != nil {
			resp.Providers[res.name] = ProviderStatus{
				Status: StatusError,
				Code:   ErrorCode(res.err),
				Error:  SanitizedMessage(res.err),
			}
			continue
		}
		resp.Providers[res.name] = ProviderStatus{Status: StatusOK}
		resp.Models = append(resp.Models, res.models...)
	}

	sort.Slice(resp.Models, func(i, j int) bool {
		if resp.Models[i].Provider != resp.Models[j].Provider {
			return resp.Models[i].Provider < resp.Models[j].Provider
		}
		return resp.Models[i].ID < resp.Models[j].ID
	})

	return resp
}
