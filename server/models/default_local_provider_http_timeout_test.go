package models

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/meshery/meshkit/logger"
)

func TestDefaultLocalProvider_BoundedHTTPClient(t *testing.T) {
	log, err := logger.New("test", logger.Options{Format: logger.SyslogLogFormat})
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}

	provider := &DefaultLocalProvider{
		Log: log,
	}

	client := provider.httpClient()
	if client == nil {
		t.Fatal("expected non-nil default HTTP client")
	}
	if client.Timeout != defaultLocalProviderHTTPTimeout {
		t.Fatalf("expected default HTTP client timeout %v, got %v", defaultLocalProviderHTTPTimeout, client.Timeout)
	}

	var hits atomic.Int32
	stalled := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		select {
		case <-time.After(250 * time.Millisecond):
		case <-r.Context().Done():
		}
		w.WriteHeader(http.StatusCreated)
	}))
	defer stalled.Close()

	provider.ProviderBaseURL = stalled.URL
	provider.httpClientOverride = &http.Client{Timeout: 30 * time.Millisecond}

	req := httptest.NewRequest(http.MethodPost, "/", nil)
	if _, err := provider.shipResults(req, []byte(`{"name":"test"}`)); err == nil {
		t.Fatal("expected shipResults to fail when server exceeds HTTP client timeout")
	}

	if _, err := provider.PublishResults(req, &MesheryResult{Name: "test"}, "token"); err == nil {
		t.Fatal("expected PublishResults to fail when server exceeds HTTP client timeout")
	}

	if err := provider.PublishMetrics("token", &MesheryResult{Name: "test"}); err == nil {
		t.Fatal("expected PublishMetrics to fail when server exceeds HTTP client timeout")
	}

	if hits.Load() < 2 {
		t.Fatalf("expected stalled test server to receive HTTP requests, got %d", hits.Load())
	}
}
