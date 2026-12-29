package models

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/meshery/meshkit/logger"
	"github.com/stretchr/testify/require"
)

func TestRemoteAuth_BoundedHTTPClient(t *testing.T) {
	t.Run("authHTTPClient defaults to bounded timeout", func(t *testing.T) {
		p := newTestRemoteProvider(t, "http://127.0.0.1:9999")
		client := p.authHTTPClient()
		require.NotNil(t, client)
		require.Equal(t, defaultTokenIntrospectTimeout, client.Timeout)
	})

	t.Run("UpdateJWKs times out when provider stalls", func(t *testing.T) {
		done := make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			<-done
		}))
		defer func() {
			close(done)
			srv.Close()
		}()

		p := newTestRemoteProvider(t, srv.URL)
		p.requestHTTPClient = &http.Client{Timeout: 50 * time.Millisecond}

		err := p.UpdateJWKs()
		require.Error(t, err)
	})

	t.Run("RevokeToken times out when provider stalls", func(t *testing.T) {
		done := make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			<-done
		}))
		defer func() {
			close(done)
			srv.Close()
		}()

		p := newTestRemoteProvider(t, srv.URL)
		p.requestHTTPClient = &http.Client{Timeout: 50 * time.Millisecond}

		err := p.revokeToken("test-refresh-token")
		require.Error(t, err)
	})
}

func TestRemoteProvider_RefreshAndIntrospectNilClientFallbacks(t *testing.T) {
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

	origDefault := defaultRemoteAuthHTTPClient
	defaultRemoteAuthHTTPClient = &http.Client{Timeout: 30 * time.Millisecond}
	t.Cleanup(func() {
		defaultRemoteAuthHTTPClient = origDefault
	})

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
	}

	start := time.Now()
	if _, err := provider.refreshToken(context.Background(), "token"); err == nil {
		t.Fatal("expected refreshToken with nil refreshHTTPClient to time out")
	}
	if elapsed := time.Since(start); elapsed >= 200*time.Millisecond {
		t.Fatalf("expected refreshToken fallback to time out quickly, took %v", elapsed)
	}

	if hits.Load() == 0 {
		t.Fatal("expected stalled test server to receive HTTP request")
	}
}

// TestRemoteProvider_IntrospectNilClientFallbackTimesOut verifies that a
// stalled introspection endpoint is bounded even when no custom HTTP client
// is configured on the provider (issue #27273).
func TestRemoteProvider_IntrospectNilClientFallbackTimesOut(t *testing.T) {
	log, err := logger.New("test", logger.Options{Format: logger.SyslogLogFormat})
	require.NoError(t, err)

	var hits atomic.Int32
	stalled := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/introspect" {
			http.NotFound(w, r)
			return
		}
		hits.Add(1)
		select {
		case <-r.Context().Done():
		case <-time.After(250 * time.Millisecond):
		}
	}))
	defer stalled.Close()

	provider := &RemoteProvider{
		RemoteProviderURL: stalled.URL,
		Log:               log,
		introspectTimeout: 100 * time.Millisecond,
	}
	require.Nil(t, provider.requestHTTPClient)

	start := time.Now()
	err = provider.introspectToken(context.Background(), "test-token")
	elapsed := time.Since(start)

	require.ErrorContains(t, err, "context deadline exceeded")
	require.Less(t, elapsed, 200*time.Millisecond, "introspection took %v; expected the timeout to bound the stalled request", elapsed)
	require.Equal(t, int32(1), hits.Load())
}
