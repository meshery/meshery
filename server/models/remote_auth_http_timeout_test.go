package models

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/meshery/meshkit/logger"
)

func TestRemoteProvider_RemoteAuthBoundedHTTPClients(t *testing.T) {
	if defaultRemoteAuthHTTPClient == nil {
		t.Fatal("expected non-nil defaultRemoteAuthHTTPClient")
	}
	if defaultRemoteAuthHTTPClient.Timeout != defaultRemoteAuthHTTPTimeout {
		t.Fatalf("expected defaultRemoteAuthHTTPClient timeout %v, got %v", defaultRemoteAuthHTTPTimeout, defaultRemoteAuthHTTPClient.Timeout)
	}

	log, err := logger.New("test", logger.Options{Format: logger.SyslogLogFormat})
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}

	var hits atomic.Int32
	stalled := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		select {
		case <-time.After(250 * time.Millisecond):
		case <-r.Context().Done():
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer stalled.Close()

	provider := &RemoteProvider{
		RemoteProviderURL: stalled.URL,
		Log:               log,
		refreshHTTPClient: &http.Client{Timeout: 30 * time.Millisecond},
		requestHTTPClient: &http.Client{Timeout: 30 * time.Millisecond},
	}

	start := time.Now()
	if _, err := provider.refreshToken(context.Background(), "token"); err == nil {
		t.Fatal("expected refreshToken to fail when server exceeds HTTP client timeout")
	}
	if elapsed := time.Since(start); elapsed >= 150*time.Millisecond {
		t.Fatalf("expected refreshToken to time out quickly, took %v", elapsed)
	}

	start = time.Now()
	if err := provider.introspectToken(context.Background(), "token"); err == nil {
		t.Fatal("expected introspectToken to fail when server exceeds HTTP client timeout")
	}
	if elapsed := time.Since(start); elapsed >= 150*time.Millisecond {
		t.Fatalf("expected introspectToken to time out quickly, took %v", elapsed)
	}

	if hits.Load() < 2 {
		t.Fatalf("expected stalled test server to receive HTTP requests, got %d", hits.Load())
	}
}
