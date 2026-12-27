package models

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/meshery/meshkit/logger"
	"github.com/stretchr/testify/require"
)

func newTestDefaultLocalProvider(t *testing.T, baseURL string) *DefaultLocalProvider {
	t.Helper()
	log, err := logger.New("test", logger.Options{})
	require.NoError(t, err)
	return &DefaultLocalProvider{
		ProviderBaseURL: baseURL,
		Log:             log,
	}
}

func TestDefaultLocalProvider_BoundedHTTPClient(t *testing.T) {
	t.Run("httpClient defaults to shared bounded client", func(t *testing.T) {
		p := newTestDefaultLocalProvider(t, "http://127.0.0.1:9999")
		client := p.httpClient()
		require.Same(t, defaultLocalProviderHTTPClient, client)
		require.Equal(t, defaultLocalProviderHTTPTimeout, client.Timeout)
	})

	t.Run("shipResults times out when provider stalls", func(t *testing.T) {
		var hit atomic.Bool
		done := make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hit.Store(true)
			<-done
		}))
		defer func() {
			close(done)
			srv.Close()
		}()

		p := newTestDefaultLocalProvider(t, srv.URL)
		p.httpClientOverride = &http.Client{Timeout: 50 * time.Millisecond}

		id, err := p.shipResults(nil, []byte("{}"))
		require.True(t, hit.Load(), "expected shipResults to send HTTP request to provider")
		require.Error(t, err)
		require.Empty(t, id)
	})

	t.Run("PublishMetrics times out when provider stalls", func(t *testing.T) {
		var hit atomic.Bool
		done := make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hit.Store(true)
			<-done
		}))
		defer func() {
			close(done)
			srv.Close()
		}()

		p := newTestDefaultLocalProvider(t, srv.URL)
		p.httpClientOverride = &http.Client{Timeout: 50 * time.Millisecond}

		err := p.PublishMetrics("", &MesheryResult{})
		require.True(t, hit.Load(), "expected PublishMetrics to send HTTP request to provider")
		require.Error(t, err)
	})
}
