package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/ai"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/connections"
)

type aiTestProvider struct {
	models.DefaultLocalProvider
	providerType models.ProviderType
	conns        []*connections.Connection
	creds        map[uuid.UUID]*models.Credential
	pages        map[int]*connections.ConnectionPage
	requests     int
	pageFn       func(request, page int) (*connections.ConnectionPage, error)
}

func (p *aiTestProvider) GetProviderType() models.ProviderType {
	if p.providerType != "" {
		return p.providerType
	}
	return models.LocalProviderType
}

func (p *aiTestProvider) GetConnections(_ *http.Request, _ string, page, pageSize int, _, _, _ string, _ []string, _, _ []string, _ string) (*connections.ConnectionPage, error) {
	p.requests++
	if p.pageFn != nil {
		return p.pageFn(p.requests, page)
	}
	if p.pages != nil {
		if result, ok := p.pages[page]; ok {
			return result, nil
		}
		return &connections.ConnectionPage{}, nil
	}
	if pageSize <= 0 {
		pageSize = len(p.conns)
	}
	start := page * pageSize
	if start >= len(p.conns) {
		return &connections.ConnectionPage{
			Connections: nil,
			TotalCount:  len(p.conns),
		}, nil
	}
	end := start + pageSize
	if end > len(p.conns) {
		end = len(p.conns)
	}
	return &connections.ConnectionPage{
		Connections: p.conns[start:end],
		TotalCount:  len(p.conns),
	}, nil
}

func (p *aiTestProvider) GetCredentialByID(_ string, credentialID uuid.UUID) (*models.Credential, int, error) {
	cred, ok := p.creds[credentialID]
	if !ok {
		return nil, http.StatusNotFound, models.ErrResultNotFound(nil)
	}
	return cred, http.StatusOK, nil
}

func TestGetAIModelsAuthAndProviderGuards(t *testing.T) {
	h := &Handler{log: newTestLogger(t)}
	req := httptest.NewRequest(http.MethodGet, "/api/ai/models", nil)

	rec := httptest.NewRecorder()
	h.GetAIModels(rec, req, nil, nil, &aiTestProvider{})
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for nil user, got %d", rec.Code)
	}

	rec = httptest.NewRecorder()
	h.GetAIModels(rec, req, nil, &models.User{ID: uuid.Must(uuid.NewV4())}, nil)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 for nil provider, got %d", rec.Code)
	}
}

func TestAIModelsRouteDisablesClientCaching(t *testing.T) {
	h := &Handler{}
	rec := httptest.NewRecorder()
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	h.NoCacheMiddleware(next).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/ai/models", nil))

	if got := rec.Header().Get("Cache-Control"); got != "no-store, no-cache, must-revalidate, max-age=0" {
		t.Fatalf("expected no-store Cache-Control header, got %q", got)
	}
	if got := rec.Header().Get("Pragma"); got != "no-cache" {
		t.Fatalf("expected no-cache Pragma header, got %q", got)
	}
	if got := rec.Header().Get("Expires"); got != "0" {
		t.Fatalf("expected Expires: 0 header, got %q", got)
	}
}

func makeAIConnections(n int) []*connections.Connection {
	conns := make([]*connections.Connection, n)
	for i := range conns {
		conns[i] = &connections.Connection{
			ID:             uuid.Must(uuid.NewV4()),
			Kind:           aiConnectionKind,
			ConnectionType: aiConnectionType,
			SubType:        "ollama",
			Status:         connections.CONNECTED,
		}
	}
	return conns
}

func TestGetAllAIConnectionsRejectsRepeatedPage(t *testing.T) {
	page := makeAIConnections(100)
	p := &aiTestProvider{pages: map[int]*connections.ConnectionPage{
		0: {Connections: page, TotalCount: 200},
		1: {Connections: page, TotalCount: 200},
	}}

	req := httptest.NewRequest(http.MethodGet, "/api/ai/models", nil)
	_, err := getAllAIConnections(req, p, uuid.Must(uuid.NewV4()).String())
	if err == nil {
		t.Fatal("expected repeated AI connection page to fail")
	}
	if p.requests != 2 {
		t.Fatalf("expected repeated page to be reached on request 2, got %d requests", p.requests)
	}
}

func TestGetAllAIConnectionsRejectsCyclicPages(t *testing.T) {
	first := makeAIConnections(100)
	second := makeAIConnections(100)
	p := &aiTestProvider{pages: map[int]*connections.ConnectionPage{
		0: {Connections: first, TotalCount: 300},
		1: {Connections: second, TotalCount: 300},
		2: {Connections: first, TotalCount: 300},
	}}

	req := httptest.NewRequest(http.MethodGet, "/api/ai/models", nil)
	_, err := getAllAIConnections(req, p, uuid.Must(uuid.NewV4()).String())
	if err == nil {
		t.Fatal("expected cyclic AI connection pages to fail")
	}
	if p.requests != 3 {
		t.Fatalf("expected cycle to be reached on request 3, got %d requests", p.requests)
	}
}

func TestGetAllAIConnectionsRetriesWhenTotalChanges(t *testing.T) {
	first := makeAIConnections(100)
	second := makeAIConnections(100)
	p := &aiTestProvider{pageFn: func(request, page int) (*connections.ConnectionPage, error) {
		switch request {
		case 1:
			return &connections.ConnectionPage{Connections: first, TotalCount: 200}, nil
		case 2:
			// Total changed mid-pagination (concurrent insert).
			return &connections.ConnectionPage{Connections: second, TotalCount: 201}, nil
		case 3:
			return &connections.ConnectionPage{Connections: first, TotalCount: 200}, nil
		default:
			return &connections.ConnectionPage{Connections: second, TotalCount: 200}, nil
		}
	}}

	req := httptest.NewRequest(http.MethodGet, "/api/ai/models", nil)
	all, err := getAllAIConnections(req, p, uuid.Must(uuid.NewV4()).String())
	if err != nil {
		t.Fatalf("expected retry after total change to succeed, got %v", err)
	}
	if len(all) != 200 {
		t.Fatalf("expected 200 connections after retry, got %d", len(all))
	}
}

func TestResolveAICredentialSecretPrefersAPIKey(t *testing.T) {
	tests := []struct {
		name   string
		secret map[string]interface{}
		want   string
	}{
		{name: "apiKey wins over stale secret", secret: map[string]interface{}{"apiKey": "new-key", "secret": "old-key"}, want: "new-key"},
		{name: "legacy secret only", secret: map[string]interface{}{"secret": "old-key"}, want: "old-key"},
		{name: "nested apiKey wins", secret: map[string]interface{}{"secret": map[string]interface{}{"apiKey": "new-key", "secret": "old-key"}}, want: "new-key"},
		{name: "empty", secret: map[string]interface{}{}, want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := resolveAICredentialSecret(tt.secret); got != tt.want {
				t.Fatalf("resolveAICredentialSecret() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestGetAIModelsUnconfiguredAndPartialFailureAndCache(t *testing.T) {
	t.Setenv("OLLAMA_HOST", "")
	t.Setenv("OPENAI_API_KEY", "")

	var ollamaHits atomic.Int32
	ollamaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ollamaHits.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"models": []map[string]string{{"name": "llama3.2"}},
		})
	}))
	defer ollamaSrv.Close()

	// Closed TLS server simulates an unreachable OpenAI-compatible endpoint.
	openaiSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	openaiURL := openaiSrv.URL
	openaiSrv.Close()

	const sentinelSecret = "sk-secret-never-leak-in-response"
	credID := uuid.Must(uuid.NewV4())
	user := &models.User{ID: uuid.Must(uuid.NewV4())}

	p := &aiTestProvider{
		conns: []*connections.Connection{
			{
				ID:             uuid.Must(uuid.NewV4()),
				Kind:           aiConnectionKind,
				ConnectionType: aiConnectionType,
				SubType:        "ollama",
				Status:         connections.CONNECTED,
				Metadata: map[string]interface{}{
					"baseUrl":     ollamaSrv.URL,
					"hostingMode": ai.HostingModeLocal,
					"localOnly":   true,
				},
			},
			{
				ID:             uuid.Must(uuid.NewV4()),
				Kind:           aiConnectionKind,
				ConnectionType: aiConnectionType,
				SubType:        "openai",
				Status:         connections.CONNECTED,
				CredentialID:   &credID,
				Metadata: map[string]interface{}{
					"baseUrl":     openaiURL,
					"hostingMode": ai.HostingModeCloud,
					"localOnly":   false,
				},
			},
		},
		creds: map[uuid.UUID]*models.Credential{
			credID: {
				ID:     credID,
				UserId: user.ID,
				Secret: map[string]interface{}{"apiKey": sentinelSecret},
			},
		},
	}

	h := &Handler{
		log:          newTestLogger(t),
		aiHTTPClient: ollamaSrv.Client(),
	}

	req := httptest.NewRequest(http.MethodGet, "/api/ai/models", nil)
	rec := httptest.NewRecorder()
	h.GetAIModels(rec, req, nil, user, p)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK on partial failure, got %d: %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), sentinelSecret) {
		t.Fatalf("response leaked credential secret")
	}

	var resp ai.ModelsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(resp.Models) != 1 || resp.Models[0].ID != "llama3.2" {
		t.Fatalf("unexpected models: %+v", resp.Models)
	}
	if resp.Providers["ollama"].Status != ai.StatusOK {
		t.Fatalf("expected ollama status ok, got %+v", resp.Providers["ollama"])
	}
	if resp.Providers["openai"].Status != ai.StatusError || resp.Providers["openai"].Code != "unreachable" {
		t.Fatalf("expected openai unreachable status, got %+v", resp.Providers["openai"])
	}

	// Second request should hit the short-lived cache without hitting Ollama again.
	rec2 := httptest.NewRecorder()
	h.GetAIModels(rec2, httptest.NewRequest(http.MethodGet, "/api/ai/models", nil), nil, user, p)
	if ollamaHits.Load() != 1 {
		t.Fatalf("expected cached response (1 hit), got %d hits", ollamaHits.Load())
	}

	// ?refresh=true bypasses the cache.
	rec3 := httptest.NewRecorder()
	h.GetAIModels(rec3, httptest.NewRequest(http.MethodGet, "/api/ai/models?refresh=true", nil), nil, user, p)
	if ollamaHits.Load() != 2 {
		t.Fatalf("expected refresh=true to bypass cache (2 hits), got %d hits", ollamaHits.Load())
	}
}

func TestGetAIModelsAllUnconfigured(t *testing.T) {
	t.Setenv("OLLAMA_HOST", "")
	t.Setenv("OPENAI_API_KEY", "")

	h := &Handler{log: newTestLogger(t)}
	user := &models.User{ID: uuid.Must(uuid.NewV4())}
	rec := httptest.NewRecorder()
	h.GetAIModels(rec, httptest.NewRequest(http.MethodGet, "/api/ai/models", nil), nil, user, &aiTestProvider{})

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d", rec.Code)
	}
	var resp ai.ModelsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(resp.Models) != 0 {
		t.Fatalf("expected 0 models, got %d", len(resp.Models))
	}
	if resp.Providers["ollama"].Status != ai.StatusUnconfigured || resp.Providers["openai"].Status != ai.StatusUnconfigured {
		t.Fatalf("expected both providers unconfigured, got %+v", resp.Providers)
	}
}

func TestGetAIModelsEnvFallbackGatedToLocalProvider(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "sk-env-dev-only")
	t.Setenv("OLLAMA_HOST", "")

	h := &Handler{log: newTestLogger(t)}
	user := &models.User{ID: uuid.Must(uuid.NewV4())}

	// Remote/hosted deployments must NOT pick up operator env keys.
	remoteProvider := &aiTestProvider{providerType: models.RemoteProviderType}
	rec := httptest.NewRecorder()
	h.GetAIModels(rec, httptest.NewRequest(http.MethodGet, "/api/ai/models", nil), nil, user, remoteProvider)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d", rec.Code)
	}
	var remoteResp ai.ModelsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &remoteResp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if remoteResp.Providers["openai"].Status != ai.StatusUnconfigured {
		t.Fatalf("expected openai unconfigured in remote provider mode, got %+v", remoteResp.Providers["openai"])
	}
}

func TestGetAIModelsDuplicateConnectionsError(t *testing.T) {
	t.Setenv("OLLAMA_HOST", "")
	t.Setenv("OPENAI_API_KEY", "")

	var hits atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	user := &models.User{ID: uuid.Must(uuid.NewV4())}
	credID := uuid.Must(uuid.NewV4())
	p := &aiTestProvider{
		conns: []*connections.Connection{
			{
				ID:             uuid.Must(uuid.NewV4()),
				Kind:           aiConnectionKind,
				ConnectionType: aiConnectionType,
				SubType:        "openai",
				Status:         connections.CONNECTED,
				CredentialID:   &credID,
				Metadata:       map[string]interface{}{"baseUrl": srv.URL, "hostingMode": ai.HostingModeCloud},
			},
			{
				ID:             uuid.Must(uuid.NewV4()),
				Kind:           aiConnectionKind,
				ConnectionType: aiConnectionType,
				SubType:        "openai",
				Status:         connections.CONNECTED,
				CredentialID:   &credID,
				Metadata:       map[string]interface{}{"baseUrl": srv.URL, "hostingMode": ai.HostingModeCloud},
			},
		},
		creds: map[uuid.UUID]*models.Credential{
			credID: {ID: credID, UserId: user.ID, Secret: map[string]interface{}{"apiKey": "sk-test"}},
		},
	}

	h := &Handler{log: newTestLogger(t), aiHTTPClient: srv.Client()}
	rec := httptest.NewRecorder()
	h.GetAIModels(rec, httptest.NewRequest(http.MethodGet, "/api/ai/models", nil), nil, user, p)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d", rec.Code)
	}
	if hits.Load() != 0 {
		t.Fatalf("expected duplicate provider not to be queried, got %d hits", hits.Load())
	}
	var resp ai.ModelsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.Providers["openai"].Status != ai.StatusError || resp.Providers["openai"].Code != "duplicate_connection" {
		t.Fatalf("expected duplicate_connection error status, got %+v", resp.Providers["openai"])
	}
}

func TestGetAIModelsTimeoutCappedAndCacheEvictsExpired(t *testing.T) {
	h := &Handler{log: newTestLogger(t)}
	userID := uuid.Must(uuid.NewV4())
	cfg, err := h.buildProviderConfigFromConnection("", userID, "ollama", &connections.Connection{
		Metadata: map[string]interface{}{
			"baseUrl":        "http://localhost:11434",
			"hostingMode":    ai.HostingModeLocal,
			"localOnly":      true,
			"timeoutSeconds": float64(86400),
		},
	}, &aiTestProvider{})
	if err != nil {
		t.Fatalf("buildProviderConfigFromConnection: %v", err)
	}
	if cfg.DiscoveryTimeout != ai.MaxDiscoveryTimeout || cfg.CompletionTimeout != ai.MaxCompletionTimeout {
		t.Fatalf("expected timeouts capped (%v, %v), got (%v, %v)",
			ai.MaxDiscoveryTimeout, ai.MaxCompletionTimeout, cfg.DiscoveryTimeout, cfg.CompletionTimeout)
	}

	var cache aiModelsCache
	t0 := time.Now()
	cache.set("user-a", ai.ModelsResponse{}, t0, 10*time.Millisecond)
	if _, ok := cache.get("user-a", t0.Add(20*time.Millisecond)); ok {
		t.Fatalf("expected expired entry to miss")
	}
	if _, exists := cache.entries["user-a"]; exists {
		t.Fatalf("expected expired entry to be evicted on get")
	}
	cache.set("user-b", ai.ModelsResponse{}, t0, 10*time.Millisecond)
	cache.set("user-c", ai.ModelsResponse{}, t0.Add(20*time.Millisecond), time.Minute)
	if _, exists := cache.entries["user-b"]; exists {
		t.Fatalf("expected expired entry for user-b to be swept on set")
	}

	tNew := t0.Add(30 * time.Millisecond)
	tOld := t0.Add(25 * time.Millisecond)
	cache.set("user-race", ai.ModelsResponse{Models: []ai.ModelInfo{{ID: "newer"}}}, tNew, time.Minute)
	cache.set("user-race", ai.ModelsResponse{Models: []ai.ModelInfo{{ID: "older"}}}, tOld, time.Minute)
	got, ok := cache.get("user-race", tNew.Add(time.Millisecond))
	if !ok || len(got.Models) != 1 || got.Models[0].ID != "newer" {
		t.Fatalf("expected newer cache entry to be preserved, got %+v (ok=%v)", got, ok)
	}
}

func TestGetAIModelsRejectsForeignCredentialOwnership(t *testing.T) {
	t.Setenv("OLLAMA_HOST", "")
	t.Setenv("OPENAI_API_KEY", "")

	var hits atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	caller := &models.User{ID: uuid.Must(uuid.NewV4())}
	foreignOwner := uuid.Must(uuid.NewV4())
	credID := uuid.Must(uuid.NewV4())
	p := &aiTestProvider{
		conns: []*connections.Connection{
			{
				ID:             uuid.Must(uuid.NewV4()),
				Kind:           aiConnectionKind,
				ConnectionType: aiConnectionType,
				SubType:        "openai",
				Status:         connections.CONNECTED,
				CredentialID:   &credID,
				Metadata:       map[string]interface{}{"baseUrl": srv.URL, "hostingMode": ai.HostingModeCloud},
			},
		},
		creds: map[uuid.UUID]*models.Credential{
			credID: {ID: credID, UserId: foreignOwner, Secret: map[string]interface{}{"apiKey": "sk-foreign-secret"}},
		},
	}

	h := &Handler{log: newTestLogger(t), aiHTTPClient: srv.Client()}
	rec := httptest.NewRecorder()
	h.GetAIModels(rec, httptest.NewRequest(http.MethodGet, "/api/ai/models", nil), nil, caller, p)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d", rec.Code)
	}
	if hits.Load() != 0 {
		t.Fatalf("expected foreign credential not to be sent to upstream, got %d hits", hits.Load())
	}
	var resp ai.ModelsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.Providers["openai"].Status != ai.StatusError || resp.Providers["openai"].Code != "unauthorized" {
		t.Fatalf("expected unauthorized status for foreign credential, got %+v", resp.Providers["openai"])
	}
}

func TestGetAIModelsDisconnectedConnectionBlocksEnvFallback(t *testing.T) {
	t.Setenv("OLLAMA_HOST", "")
	t.Setenv("OPENAI_API_KEY", "sk-env-should-not-be-used")

	caller := &models.User{ID: uuid.Must(uuid.NewV4())}
	p := &aiTestProvider{
		conns: []*connections.Connection{
			{
				ID:             uuid.Must(uuid.NewV4()),
				Kind:           aiConnectionKind,
				ConnectionType: aiConnectionType,
				SubType:        "openai",
				Status:         connections.DISCONNECTED,
			},
		},
	}

	h := &Handler{log: newTestLogger(t)}
	rec := httptest.NewRecorder()
	h.GetAIModels(rec, httptest.NewRequest(http.MethodGet, "/api/ai/models", nil), nil, caller, p)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d", rec.Code)
	}
	var resp ai.ModelsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.Providers["openai"].Status != ai.StatusUnconfigured {
		t.Fatalf("expected disconnected openai not to fall back to env, got %+v", resp.Providers["openai"])
	}
}
