package ollama

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/meshery/meshery/server/ai"
)

func TestProviderHealthListModelsAndComplete(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/version":
			_ = json.NewEncoder(w).Encode(map[string]string{"version": "0.5.1"})
		case "/api/tags":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"models": []map[string]string{
					{"name": "qwen2.5:latest"},
					{"name": "llama3.2:latest"},
					{"name": "nomic-embed-text:latest"},
				},
			})
		case "/api/chat":
			var req chatRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Fatalf("decode chat request: %v", err)
			}
			if req.Stream {
				t.Fatalf("expected stream=false")
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"model":             req.Model,
				"message":           map[string]string{"role": "assistant", "content": "hello from ollama"},
				"done_reason":       "stop",
				"prompt_eval_count": 12,
				"eval_count":        5,
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	p, err := New(ai.ProviderConfig{
		BaseURL:     srv.URL,
		HostingMode: ai.HostingModeLocal,
		LocalOnly:   true,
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
	if len(models) != 3 || models[0].ID != "llama3.2:latest" || models[1].ID != "nomic-embed-text:latest" || models[2].ID != "qwen2.5:latest" {
		t.Fatalf("unexpected sorted models: %+v", models)
	}
	for _, m := range models {
		if len(m.Capabilities) != 0 {
			t.Fatalf("expected omitted capabilities for %s, got %v", m.ID, m.Capabilities)
		}
	}

	resp, err := p.Complete(context.Background(), ai.CompletionRequest{
		Model:    "llama3.2:latest",
		Messages: []ai.Message{{Role: "user", Content: "hi"}},
	})
	if err != nil {
		t.Fatalf("Complete(): %v", err)
	}
	if resp.Content != "hello from ollama" || resp.Usage.TotalTokens != 17 || resp.Provider != ProviderName {
		t.Fatalf("unexpected completion response: %+v", resp)
	}
}

func TestProviderErrorMappingAndCancellation(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			w.WriteHeader(http.StatusServiceUnavailable)
		case "/api/version":
			time.Sleep(150 * time.Millisecond)
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer srv.Close()

	p, err := New(ai.ProviderConfig{
		BaseURL:     srv.URL,
		HostingMode: ai.HostingModeLocal,
		LocalOnly:   true,
	}, srv.Client())
	if err != nil {
		t.Fatalf("New(): %v", err)
	}

	_, err = p.ListModels(context.Background())
	if !errors.Is(err, ai.ErrProviderUnreachable) {
		t.Fatalf("expected ErrProviderUnreachable, got %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	err = p.Health(ctx)
	if !errors.Is(err, ai.ErrContextCanceled) {
		t.Fatalf("expected ErrContextCanceled on timeout, got %v", err)
	}
}
