package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
)

type stubProvider struct {
	name   string
	models []ModelInfo
	err    error
}

func (s *stubProvider) Name() string                 { return s.name }
func (s *stubProvider) Health(context.Context) error { return s.err }
func (s *stubProvider) ListModels(context.Context) ([]ModelInfo, error) {
	if s.err != nil {
		return nil, s.err
	}
	return s.models, nil
}
func (s *stubProvider) Complete(context.Context, CompletionRequest) (*CompletionResponse, error) {
	return nil, s.err
}

func TestProviderConfigRedactsAPIKey(t *testing.T) {
	const sentinelSecret = "sk-test-super-secret-value-12345"
	cfg := ProviderConfig{
		Name:        "openai",
		BaseURL:     "https://api.openai.com/v1",
		APIKey:      sentinelSecret,
		HostingMode: HostingModeCloud,
	}

	if strings.Contains(cfg.String(), sentinelSecret) {
		t.Fatalf("String() leaked APIKey: %s", cfg.String())
	}
	if strings.Contains(fmt.Sprintf("%#v", cfg), sentinelSecret) {
		t.Fatalf("GoString() leaked APIKey")
	}

	raw, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	if strings.Contains(string(raw), sentinelSecret) {
		t.Fatalf("json.Marshal leaked APIKey: %s", string(raw))
	}
}

func TestValidateBaseURL(t *testing.T) {
	tests := []struct {
		name        string
		rawURL      string
		hostingMode string
		localOnly   bool
		wantErr     bool
	}{
		{name: "cloud https", rawURL: "https://api.openai.com/v1", hostingMode: HostingModeCloud, localOnly: false, wantErr: false},
		{name: "cloud http rejected", rawURL: "http://api.openai.com/v1", hostingMode: HostingModeCloud, localOnly: false, wantErr: true},
		{name: "selfhosted http rejected", rawURL: "http://127.0.0.1:8080", hostingMode: HostingModeSelfHosted, localOnly: true, wantErr: true},
		{name: "local non-localOnly http rejected", rawURL: "http://localhost:11434", hostingMode: HostingModeLocal, localOnly: false, wantErr: true},
		{name: "local non-loopback http rejected", rawURL: "http://192.168.1.50:11434", hostingMode: HostingModeLocal, localOnly: true, wantErr: true},
		{name: "local localhost http allowed", rawURL: "http://localhost:11434", hostingMode: HostingModeLocal, localOnly: true, wantErr: false},
		{name: "local 127.0.0.1 http allowed", rawURL: "http://127.0.0.1:11434", hostingMode: HostingModeLocal, localOnly: true, wantErr: false},
		{name: "local ipv6 loopback http allowed", rawURL: "http://[::1]:11434", hostingMode: HostingModeLocal, localOnly: true, wantErr: false},
		{name: "empty url rejected", rawURL: "", hostingMode: HostingModeLocal, localOnly: true, wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ValidateBaseURL(tc.rawURL, tc.hostingMode, tc.localOnly)
			if (err != nil) != tc.wantErr {
				t.Fatalf("ValidateBaseURL() error = %v, wantErr %v", err, tc.wantErr)
			}
			if tc.wantErr && !errors.Is(err, ErrInvalidConfig) {
				t.Fatalf("expected ErrInvalidConfig, got %v", err)
			}
		})
	}
}

func TestRegistryListAllModelsPartialFailure(t *testing.T) {
	reg := NewRegistry()
	if err := reg.Register(&stubProvider{
		name:   "ollama",
		models: []ModelInfo{{ID: "llama3.2", Provider: "ollama", Capabilities: []string{"chat"}}},
	}); err != nil {
		t.Fatalf("register ollama: %v", err)
	}
	if err := reg.Register(&stubProvider{
		name: "openai",
		err:  &ProviderError{Provider: "openai", Sentinel: ErrUnauthorized, StatusCode: 401, Message: "HTTP 401"},
	}); err != nil {
		t.Fatalf("register openai: %v", err)
	}

	resp := reg.ListAllModels(context.Background())
	if len(resp.Models) != 1 || resp.Models[0].ID != "llama3.2" {
		t.Fatalf("unexpected models: %+v", resp.Models)
	}
	if resp.Providers["ollama"].Status != StatusOK {
		t.Fatalf("expected ollama status ok, got %+v", resp.Providers["ollama"])
	}
	if resp.Providers["openai"].Status != StatusError || resp.Providers["openai"].Code != "unauthorized" {
		t.Fatalf("expected openai unauthorized error status, got %+v", resp.Providers["openai"])
	}
}
