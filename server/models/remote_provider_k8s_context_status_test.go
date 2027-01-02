package models

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models/httputil"
	"golang.org/x/oauth2"
)

// TestRemoteProviderGetK8sContextPreservesStatusAndRetryAfter pins that a
// failed connection lookup in GetK8sContext keeps the backend HTTP status and
// Retry-After delay so handlers (such as KubernetesPingHandler) do not flatten
// remote errors or lose rate-limit delays.
func TestRemoteProviderGetK8sContextPreservesStatusAndRetryAfter(t *testing.T) {
	connID := uuid.Must(uuid.NewV4()).String()

	for _, tc := range []struct {
		name       string
		code       int
		retryAfter string
	}{
		{"unauthorized", http.StatusUnauthorized, ""},
		{"forbidden", http.StatusForbidden, ""},
		{"not found", http.StatusNotFound, ""},
		{"rate limited", http.StatusTooManyRequests, "7"},
		{"service unavailable", http.StatusServiceUnavailable, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if tc.retryAfter != "" {
					w.Header().Set("Retry-After", tc.retryAfter)
				}
				w.WriteHeader(tc.code)
			}))
			defer srv.Close()

			remote := newTestRemoteProvider(t, srv.URL)
			remote.Capabilities = Capabilities{{Feature: PersistConnection, Endpoint: "/api/integrations/connections"}}

			_, err := remote.GetK8sContext("test-token", connID)
			if err == nil {
				t.Fatalf("expected error for remote status %d", tc.code)
			}
			if got := httputil.StatusForProviderError(err, http.StatusInternalServerError); got != tc.code {
				t.Errorf("status = %d, want %d (err: %v)", got, tc.code, err)
			}
			delay, ok := httputil.ProviderRetryAfterSeconds(err)
			if tc.retryAfter != "" && (!ok || delay != tc.retryAfter) {
				t.Errorf("Retry-After = %q (%v), want %q", delay, ok, tc.retryAfter)
			}
		})
	}
}

// TestRemoteProviderGetK8sContextRefreshAndValidationStatus pins that an
// invalid remote connection ID maps to 400 Bad Request, and a 429 on token
// refresh keeps its status and Retry-After through GetConnectionByID.
func TestRemoteProviderGetK8sContextRefreshAndValidationStatus(t *testing.T) {
	t.Run("invalid connection id tags 400", func(t *testing.T) {
		remote := newTestRemoteProvider(t, "http://127.0.0.1:0")
		remote.Capabilities = Capabilities{{Feature: PersistConnection, Endpoint: "/api/integrations/connections"}}

		_, err := remote.GetK8sContext("test-token", "not-a-uuid")
		if err == nil {
			t.Fatal("expected error for invalid connection id")
		}
		if got := httputil.StatusForProviderError(err, http.StatusInternalServerError); got != http.StatusBadRequest {
			t.Errorf("status = %d, want 400 (err: %v)", got, err)
		}
	})

	t.Run("token refresh 429 keeps status and Retry-After", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/refresh" {
				w.Header().Set("Retry-After", "7")
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
			w.WriteHeader(http.StatusUnauthorized)
		}))
		defer srv.Close()

		remote := newTestRemoteProvider(t, srv.URL)
		remote.Capabilities = Capabilities{{Feature: PersistConnection, Endpoint: "/api/integrations/connections"}}
		token := encodeTestToken(t, oauth2.Token{AccessToken: "expired", RefreshToken: "refreshable"})

		_, err := remote.GetK8sContext(token, uuid.Must(uuid.NewV4()).String())
		if err == nil {
			t.Fatal("expected error for rate-limited token refresh")
		}
		if got := httputil.StatusForProviderError(err, http.StatusInternalServerError); got != http.StatusTooManyRequests {
			t.Errorf("status = %d, want 429 (err: %v)", got, err)
		}
		if delay, ok := httputil.ProviderRetryAfterSeconds(err); !ok || delay != "7" {
			t.Errorf("Retry-After = %q (%v), want %q", delay, ok, "7")
		}
	})
}
