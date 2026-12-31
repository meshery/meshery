package models

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestProviderPackageDownloadHTTPClient_HasBoundedTimeout(t *testing.T) {
	origTimeout := providerPackageDownloadTimeout
	providerPackageDownloadTimeout = 30 * time.Millisecond
	t.Cleanup(func() {
		providerPackageDownloadTimeout = origTimeout
	})

	client := providerPackageDownloadClient()
	if client == nil {
		t.Fatal("expected non-nil providerPackageDownloadClient")
	}
	if client == http.DefaultClient {
		t.Fatal("expected providerPackageDownloadClient not to return http.DefaultClient")
	}
	if client.Timeout != providerPackageDownloadTimeout {
		t.Fatalf("expected client timeout %v, got %v", providerPackageDownloadTimeout, client.Timeout)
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

	start := time.Now()
	err := TarXZF(stalled.URL+"/pkg.tar.gz", t.TempDir(), nil)
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("expected TarXZF to fail when server exceeds providerPackageDownloadTimeout")
	}
	if hits.Load() == 0 {
		t.Fatal("expected stalled test server to receive HTTP request")
	}
	if elapsed >= 200*time.Millisecond {
		t.Fatalf("expected TarXZF to time out quickly, took %v", elapsed)
	}
}
