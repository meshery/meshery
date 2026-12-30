package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/ai"
	"github.com/meshery/meshery/server/ai/providers/ollama"
	"github.com/meshery/meshery/server/ai/providers/openai"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/schemas/models/core"
)

const (
	aiConnectionKind = "aiProvider"
	aiConnectionType = "ai"
)

type aiModelsCacheEntry struct {
	response  ai.ModelsResponse
	storedAt  time.Time
	expiresAt time.Time
}

type aiModelsCache struct {
	mu      sync.RWMutex
	entries map[string]aiModelsCacheEntry
}

func (c *aiModelsCache) get(userID string, now time.Time) (ai.ModelsResponse, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		return ai.ModelsResponse{}, false
	}
	entry, ok := c.entries[userID]
	if !ok {
		return ai.ModelsResponse{}, false
	}
	if now.After(entry.expiresAt) {
		delete(c.entries, userID)
		return ai.ModelsResponse{}, false
	}
	return cloneModelsResponse(entry.response), true
}

func (c *aiModelsCache) set(userID string, resp ai.ModelsResponse, now time.Time, ttl time.Duration) {
	if ttl <= 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = make(map[string]aiModelsCacheEntry)
	}
	for k, v := range c.entries {
		if now.After(v.expiresAt) {
			delete(c.entries, k)
		}
	}
	if prev, ok := c.entries[userID]; ok && prev.storedAt.After(now) {
		return
	}
	c.entries[userID] = aiModelsCacheEntry{
		response:  cloneModelsResponse(resp),
		storedAt:  now,
		expiresAt: now.Add(ttl),
	}
}

func cloneModelsResponse(src ai.ModelsResponse) ai.ModelsResponse {
	modelsCopy := make([]ai.ModelInfo, len(src.Models))
	for i, m := range src.Models {
		var caps []string
		if len(m.Capabilities) > 0 {
			caps = append([]string(nil), m.Capabilities...)
		}
		modelsCopy[i] = ai.ModelInfo{
			ID:           m.ID,
			Provider:     m.Provider,
			Name:         m.Name,
			Capabilities: caps,
		}
	}
	providersCopy := make(map[string]ai.ProviderStatus, len(src.Providers))
	for k, v := range src.Providers {
		providersCopy[k] = v
	}
	return ai.ModelsResponse{
		Models:    modelsCopy,
		Providers: providersCopy,
	}
}

// GetAIModels handles GET /api/ai/models. It discovers available models across
// the authenticated user's configured AI provider connections (plus local dev
// environment fallbacks when no connection is configured for a provider),
// returning partial-failure status per provider rather than failing the whole
// request when one backend is unreachable or unconfigured.
func (h *Handler) GetAIModels(w http.ResponseWriter, req *http.Request, _ *models.Preference, user *models.User, provider models.Provider) {
	if user == nil {
		writeJSONError(w, "user unauthorized", http.StatusUnauthorized)
		return
	}
	if isNilProvider(provider) {
		if h.log != nil {
			h.log.Error(ErrNilProvider())
		}
		writeMeshkitError(w, ErrNilProvider(), http.StatusInternalServerError)
		return
	}

	userID := user.ID.String()
	refresh := strings.EqualFold(req.URL.Query().Get("refresh"), "true")
	now := time.Now()
	if !refresh {
		if cached, ok := h.aiModelsCache.get(userID, now); ok {
			writeAIModelsJSON(w, cached)
			return
		}
	}

	allConns, err := getAllAIConnections(req, provider, userID)
	if err != nil {
		wrappedErr := ErrGetConnections(err)
		if h.log != nil {
			h.log.Error(wrappedErr)
		}
		writeMeshkitError(w, wrappedErr, http.StatusInternalServerError)
		return
	}

	token, _ := req.Context().Value(models.TokenCtxKey).(string)
	registry := ai.NewRegistry()
	pendingProviders := make(map[string]ai.LLMProvider)
	statusOverrides := make(map[string]ai.ProviderStatus)
	configuredProviders := make(map[string]bool)
	seenProviders := make(map[string]bool)

	for _, conn := range allConns {
		if conn == nil {
			continue
		}
		if conn.Status == connections.DELETED {
			continue
		}
		slug := strings.ToLower(strings.TrimSpace(conn.SubType))
		if slug == "" {
			continue
		}
		// Record non-deleted configured slugs (including IGNORED/DISCONNECTED)
		// so environment fallbacks do not re-enable an inactive provider.
		configuredProviders[slug] = true
		if conn.Status == connections.IGNORED || conn.Status == connections.DISCONNECTED {
			continue
		}
		// Slice 1 keys providers by slug (one active connection per provider).
		if seenProviders[slug] {
			delete(pendingProviders, slug)
			statusOverrides[slug] = ai.ProviderStatus{
				Status: ai.StatusError,
				Code:   "duplicate_connection",
				Error:  "multiple active connections configured for provider; expected at most one",
			}
			continue
		}
		seenProviders[slug] = true

		cfg, cfgErr := h.buildProviderConfigFromConnection(req.Context(), token, user.ID, slug, conn, provider)
		if cfgErr != nil {
			statusOverrides[slug] = ai.ProviderStatus{
				Status: ai.StatusError,
				Code:   ai.ErrorCode(cfgErr),
				Error:  ai.SanitizedMessage(cfgErr),
			}
			continue
		}

		prov, provErr := h.instantiateProvider(slug, cfg)
		if provErr != nil {
			statusOverrides[slug] = ai.ProviderStatus{
				Status: ai.StatusError,
				Code:   ai.ErrorCode(provErr),
				Error:  ai.SanitizedMessage(provErr),
			}
			continue
		}
		pendingProviders[slug] = prov
	}

	for slug, prov := range pendingProviders {
		if regErr := registry.Register(prov); regErr != nil {
			statusOverrides[slug] = ai.ProviderStatus{
				Status: ai.StatusError,
				Code:   ai.ErrorCode(regErr),
				Error:  ai.SanitizedMessage(regErr),
			}
		}
	}

	// Local dev environment variable fallbacks (local provider only, never persisted).
	if provider.GetProviderType() == models.LocalProviderType {
		h.applyEnvProviderFallback(ollama.ProviderName, os.Getenv("OLLAMA_HOST"), configuredProviders, registry, statusOverrides)
		h.applyEnvProviderFallback(openai.ProviderName, os.Getenv("OPENAI_API_KEY"), configuredProviders, registry, statusOverrides)
	}

	resp := registry.ListAllModels(req.Context())
	for k, v := range statusOverrides {
		resp.Providers[k] = v
	}
	for _, slug := range []string{ollama.ProviderName, openai.ProviderName} {
		if _, exists := resp.Providers[slug]; !exists {
			resp.Providers[slug] = ai.ProviderStatus{Status: ai.StatusUnconfigured}
		}
	}

	h.aiModelsCache.set(userID, resp, now, ai.DefaultCacheTTL)
	writeAIModelsJSON(w, resp)
}

// errAIConnectionTotalChanged signals that the connection total changed
// mid-pagination (a concurrent insert/delete); the caller retries the whole
// page sequence a bounded number of times rather than failing discovery.
var errAIConnectionTotalChanged = errors.New("AI connection total changed during pagination")

func getAllAIConnections(req *http.Request, provider models.Provider, userID string) ([]*connections.Connection, error) {
	const maxAttempts = 3
	var lastErr error
	for attempt := 0; attempt < maxAttempts; attempt++ {
		all, err := getAIConnectionsPageSequence(req, provider, userID)
		if err == nil {
			return all, nil
		}
		if !errors.Is(err, errAIConnectionTotalChanged) {
			return nil, err
		}
		lastErr = err
	}
	return nil, lastErr
}

func getAIConnectionsPageSequence(req *http.Request, provider models.Provider, userID string) ([]*connections.Connection, error) {
	const pageSize = 100
	var all []*connections.Connection
	seenIDs := make(map[string]struct{})
	expectedTotal := -1
	for pageNum := 0; ; pageNum++ {
		page, err := provider.GetConnections(req, userID, pageNum, pageSize, "", "", "", nil, []string{aiConnectionKind}, []string{aiConnectionType}, "")
		if err != nil {
			return nil, err
		}
		if page == nil {
			return nil, fmt.Errorf("provider returned no AI connections page")
		}
		if expectedTotal == -1 {
			expectedTotal = page.TotalCount
		} else if page.TotalCount != expectedTotal {
			return nil, errAIConnectionTotalChanged
		}
		if expectedTotal < 0 {
			return nil, fmt.Errorf("provider returned a negative AI connection total")
		}
		added := 0
		for _, conn := range page.Connections {
			if conn == nil {
				return nil, fmt.Errorf("provider returned a nil AI connection")
			}
			if conn.ID == uuid.Nil {
				return nil, fmt.Errorf("provider returned an AI connection without a stable ID")
			}
			id := conn.ID.String()
			if _, seen := seenIDs[id]; seen {
				continue
			}
			seenIDs[id] = struct{}{}
			added++
			all = append(all, conn)
		}
		if len(seenIDs) > expectedTotal {
			return nil, fmt.Errorf("provider returned more than %d AI connections", expectedTotal)
		}
		if len(seenIDs) >= expectedTotal {
			return all, nil
		}
		if len(page.Connections) < pageSize || added == 0 {
			return nil, fmt.Errorf("provider stopped after %d of %d AI connections: page %d returned %d rows, %d new", len(seenIDs), expectedTotal, pageNum, len(page.Connections), added)
		}
	}
}

func (h *Handler) buildProviderConfigFromConnection(ctx context.Context, token string, userID uuid.UUID, slug string, conn *connections.Connection, provider models.Provider) (ai.ProviderConfig, error) {
	baseURL, _ := conn.Metadata["baseUrl"].(string)
	defaultModel, _ := conn.Metadata["defaultModel"].(string)
	hostingMode, _ := conn.Metadata["hostingMode"].(string)
	localOnly, _ := conn.Metadata["localOnly"].(bool)

	var timeout time.Duration
	switch v := conn.Metadata["timeoutSeconds"].(type) {
	case float64:
		if v > 0 {
			timeout = time.Duration(v * float64(time.Second))
		}
	case int:
		if v > 0 {
			timeout = time.Duration(v) * time.Second
		}
	}
	discoveryTimeout := timeout
	if discoveryTimeout > ai.MaxDiscoveryTimeout {
		discoveryTimeout = ai.MaxDiscoveryTimeout
	}
	completionTimeout := timeout
	if completionTimeout > ai.MaxCompletionTimeout {
		completionTimeout = ai.MaxCompletionTimeout
	}

	apiKey := ""
	if credID := core.UUIDOrUUIDNil(conn.CredentialID); !credID.IsNil() {
		cred, err := getCredentialByIDBounded(ctx, provider, token, credID)
		if err != nil {
			return ai.ProviderConfig{}, &ai.ProviderError{
				Provider: slug,
				Sentinel: ai.ErrInvalidConfig,
				Message:  "failed to resolve provider credential",
			}
		}
		if cred == nil || cred.UserId == uuid.Nil || cred.UserId != userID {
			return ai.ProviderConfig{}, &ai.ProviderError{
				Provider: slug,
				Sentinel: ai.ErrUnauthorized,
				Message:  "credential does not belong to the authenticated user",
			}
		}
		apiKey = resolveAICredentialSecret(cred.Secret)
	}

	return ai.ProviderConfig{
		Name:              slug,
		BaseURL:           baseURL,
		APIKey:            apiKey,
		DefaultModel:      defaultModel,
		HostingMode:       hostingMode,
		LocalOnly:         localOnly,
		DiscoveryTimeout:  discoveryTimeout,
		CompletionTimeout: completionTimeout,
	}, nil
}

// getCredentialByIDBounded bounds the credential lookup with the request
// context and a finite deadline. The Provider interface's GetCredentialByID
// takes no context, so the lookup runs in a goroutine and the handler stops
// waiting on cancellation/timeout instead of blocking discovery indefinitely
// on a stalled remote credential endpoint.
func getCredentialByIDBounded(ctx context.Context, provider models.Provider, token string, credID core.Uuid) (*models.Credential, error) {
	type result struct {
		cred *models.Credential
		err  error
	}
	ctx, cancel := context.WithTimeout(ctx, ai.DefaultDiscoveryTimeout)
	defer cancel()
	results := make(chan result, 1)
	go func() {
		cred, _, err := provider.GetCredentialByID(token, credID)
		results <- result{cred: cred, err: err}
	}()
	select {
	case r := <-results:
		return r.cred, r.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func resolveAICredentialSecret(secret map[string]interface{}) string {
	// Prefer the canonical apiKey field over the legacy secret field: a
	// credential update that writes apiKey can leave a stale secret behind,
	// and discovery must use the replacement key.
	if payload := models.CredentialPayload(secret); payload != nil {
		if apiKey, ok := payload["apiKey"].(string); ok && apiKey != "" {
			return apiKey
		}
	}
	return models.CredentialAuthSecret(secret)
}

func (h *Handler) instantiateProvider(slug string, cfg ai.ProviderConfig) (ai.LLMProvider, error) {
	switch slug {
	case ollama.ProviderName:
		return ollama.New(cfg, h.aiHTTPClient)
	case openai.ProviderName:
		return openai.New(cfg, h.aiHTTPClient)
	default:
		return nil, &ai.ProviderError{
			Provider: slug,
			Sentinel: ai.ErrInvalidConfig,
			Message:  "unsupported AI provider",
		}
	}
}

func (h *Handler) applyEnvProviderFallback(slug, envVal string, seen map[string]bool, registry *ai.Registry, statusOverrides map[string]ai.ProviderStatus) {
	if seen[slug] || strings.TrimSpace(envVal) == "" {
		return
	}
	var cfg ai.ProviderConfig
	switch slug {
	case ollama.ProviderName:
		cfg = ai.ProviderConfig{
			Name:        ollama.ProviderName,
			BaseURL:     strings.TrimSpace(envVal),
			HostingMode: ai.HostingModeLocal,
			LocalOnly:   true,
		}
	case openai.ProviderName:
		cfg = ai.ProviderConfig{
			Name:        openai.ProviderName,
			APIKey:      strings.TrimSpace(envVal),
			HostingMode: ai.HostingModeCloud,
		}
	default:
		return
	}

	prov, err := h.instantiateProvider(slug, cfg)
	if err != nil {
		statusOverrides[slug] = ai.ProviderStatus{
			Status: ai.StatusError,
			Code:   ai.ErrorCode(err),
			Error:  ai.SanitizedMessage(err),
		}
		return
	}
	if err := registry.Register(prov); err != nil {
		statusOverrides[slug] = ai.ProviderStatus{
			Status: ai.StatusError,
			Code:   ai.ErrorCode(err),
			Error:  ai.SanitizedMessage(err),
		}
	}
}

func writeAIModelsJSON(w http.ResponseWriter, resp ai.ModelsResponse) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(resp); err != nil {
		writeJSONError(w, "failed to encode response", http.StatusInternalServerError)
	}
}
