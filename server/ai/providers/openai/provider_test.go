package openai

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/meshery/meshery/server/ai"
)

func TestNewRequiresAPIKey(t *testing.T) {
	_, err := New(ai.ProviderConfig{}, nil)
	if !errors.Is(err, ai.ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig when APIKey is missing, got %v", err)
	}

	_, err = New(ai.ProviderConfig{APIKey: "sk-test", LocalOnly: true}, nil)
	if !errors.Is(err, ai.ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig when LocalOnly is true without BaseURL, got %v", err)
	}
}

func TestCompleteEmptyChoicesReturnsError(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"id": "chatcmpl-empty", "choices": []any{}})
	}))
	defer srv.Close()

	p, err := New(ai.ProviderConfig{BaseURL: srv.URL, APIKey: "sk-test", HostingMode: ai.HostingModeCloud}, srv.Client())
	if err != nil {
		t.Fatalf("New(): %v", err)
	}
	_, err = p.Complete(context.Background(), ai.CompletionRequest{
		Model:    "gpt-4o",
		Messages: []ai.Message{{Role: "user", Content: "hi"}},
	})
	if !errors.Is(err, ai.ErrProviderUnreachable) {
		t.Fatalf("expected ErrProviderUnreachable on empty choices, got %v", err)
	}
}

func TestProviderListModelsAndComplete(t *testing.T) {
	const testKey = "sk-test-openai-key"
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer "+testKey {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/models":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]string{
					{"id": "gpt-4o-mini"},
					{"id": "gpt-4o"},
					{"id": "text-embedding-3-small"},
				},
			})
		case "/chat/completions":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":    "chatcmpl-123",
				"model": "gpt-4o",
				"choices": []map[string]any{
					{
						"message":       map[string]string{"role": "assistant", "content": "hello from openai"},
						"finish_reason": "stop",
					},
				},
				"usage": map[string]int{
					"prompt_tokens":     10,
					"completion_tokens": 4,
					"total_tokens":      14,
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	p, err := New(ai.ProviderConfig{
		BaseURL:     srv.URL,
		APIKey:      testKey,
		HostingMode: ai.HostingModeCloud,
	}, srv.Client())
	if err != nil {
		t.Fatalf("New(): %v", err)
	}

	if err := p.Health(context.Background()); err != nil {
		t.Fatalf("Health(): %v", err)
	}

	models, err := p.ListModels(context.Background())
	if err != nil {
		t.Fatalf("ListModels(): %v", err)
	}
	if len(models) != 3 || models[0].ID != "gpt-4o" || models[1].ID != "gpt-4o-mini" || models[2].ID != "text-embedding-3-small" {
		t.Fatalf("unexpected models: %+v", models)
	}
	for _, m := range models {
		if len(m.Capabilities) != 0 {
			t.Fatalf("expected omitted capabilities for %s, got %v", m.ID, m.Capabilities)
		}
	}

	resp, err := p.Complete(context.Background(), ai.CompletionRequest{
		Model:    "gpt-4o",
		Messages: []ai.Message{{Role: "user", Content: "hi"}},
	})
	if err != nil {
		t.Fatalf("Complete(): %v", err)
	}
	if resp.Content != "hello from openai" || resp.Usage.TotalTokens != 14 || resp.Provider != ProviderName {
		t.Fatalf("unexpected response: %+v", resp)
	}
}

func TestProviderHTTPStatusMapping(t *testing.T) {
	tests := []struct {
		name       string
		statusCode int
		wantErr    error
	}{
		{name: "unauthorized", statusCode: http.StatusUnauthorized, wantErr: ai.ErrUnauthorized},
		{name: "rate limited", statusCode: http.StatusTooManyRequests, wantErr: ai.ErrRateLimited},
		{name: "upstream 502", statusCode: http.StatusBadGateway, wantErr: ai.ErrProviderUnreachable},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.statusCode)
			}))
			defer srv.Close()

			p, err := New(ai.ProviderConfig{
				BaseURL:     srv.URL,
				APIKey:      "sk-test",
				HostingMode: ai.HostingModeCloud,
			}, srv.Client())
			if err != nil {
				t.Fatalf("New(): %v", err)
			}

			_, err = p.ListModels(context.Background())
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("expected %v, got %v", tc.wantErr, err)
			}
		})
	}
}

func TestListModelsRejectsTrailingJSONData(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":[{"id":"gpt-4o"}]} trailing`))
	}))
	defer srv.Close()

	p, err := New(ai.ProviderConfig{
		BaseURL:     srv.URL,
		APIKey:      "sk-test",
		HostingMode: ai.HostingModeCloud,
	}, srv.Client())
	if err != nil {
		t.Fatalf("New(): %v", err)
	}

	_, err = p.ListModels(context.Background())
	if !errors.Is(err, ai.ErrProviderUnreachable) {
		t.Fatalf("expected ErrProviderUnreachable for trailing JSON data, got %v", err)
	}
}

func TestListModelsRejectsTruncatedList(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data":     []map[string]string{{"id": "gpt-4o"}},
			"has_more": true,
		})
	}))
	defer srv.Close()

	p, err := New(ai.ProviderConfig{
		BaseURL:     srv.URL,
		APIKey:      "sk-test",
		HostingMode: ai.HostingModeCloud,
	}, srv.Client())
	if err != nil {
		t.Fatalf("New(): %v", err)
	}
	if _, err := p.ListModels(context.Background()); !errors.Is(err, ai.ErrProviderUnreachable) {
		t.Fatalf("expected ErrProviderUnreachable for truncated model list, got %v", err)
	}
}
