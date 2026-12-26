package models

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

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
