package models

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models/httputil"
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
