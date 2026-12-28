package models

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestRemoteProvider_InitiateAnonymousLoginBoundedHTTPClient(t *testing.T) {
	var hits atomic.Int32
	provider, cleanup := newAnonymousFlowProvider(t, func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		select {
		case <-time.After(250 * time.Millisecond):
		case <-r.Context().Done():
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"user_id":"00000000-0000-0000-0000-000000000001","session_token":"tok"}`))
	})
	defer cleanup()

	client := provider.anonymousLoginHTTPClient()
	if client == nil {
		t.Fatal("expected non-nil default HTTP client")
	}
	if client.Timeout != defaultRemoteProviderHTTPTimeout {
		t.Fatalf("expected default HTTP client timeout %v, got %v", defaultRemoteProviderHTTPTimeout, client.Timeout)
	}

	provider.requestHTTPClient = &http.Client{Timeout: 30 * time.Millisecond}

	req := newAnonymousFlowRequest()
	rec := httptest.NewRecorder()
	start := time.Now()
	provider.InterceptLoginAndInitiateAnonymousUserSession(req, rec)
	elapsed := time.Since(start)

	if hits.Load() == 0 {
		t.Fatal("expected stalled test server to receive HTTP request")
	}
	if elapsed >= 150*time.Millisecond {
		t.Fatalf("expected request to time out quickly, took %v", elapsed)
	}
	if rec.Code != http.StatusFound {
		t.Fatalf("expected status %d, got %d", http.StatusFound, rec.Code)
	}
	if loc := rec.Header().Get("Location"); loc != "/error" {
		t.Fatalf("expected redirect to /error, got %q", loc)
	}
}
