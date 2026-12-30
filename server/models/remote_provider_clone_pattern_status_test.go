package models

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/meshery/meshery/server/models/httputil"
)

// TestRemoteProviderCloneMesheryPatternKeepsProviderStatus pins that a failed
// remote design clone carries the backend's HTTP status on its error, as
// CloneMesheryFilter's does, and a 429 also keeps the backend's Retry-After.
// Without the status the clone handler answered every remote failure with 500.
func TestRemoteProviderCloneMesheryPatternKeepsProviderStatus(t *testing.T) {
	const patternID = "11111111-1111-1111-1111-111111111111"

	cases := []struct {
		name       string
		code       int
		retryAfter string
		wantDelay  string
	}{
		{name: "not found", code: http.StatusNotFound},
		{name: "forbidden", code: http.StatusForbidden},
		{name: "bad gateway", code: http.StatusBadGateway},
		{name: "rate limited", code: http.StatusTooManyRequests, retryAfter: "7", wantDelay: "7"},
		{name: "rate limited without a delay", code: http.StatusTooManyRequests},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if tc.retryAfter != "" {
					w.Header().Set("Retry-After", tc.retryAfter)
				}
				w.WriteHeader(tc.code)
				_, _ = w.Write([]byte(`{"error":"clone failed"}`))
			}))
			defer server.Close()

			remote := newTestRemoteProvider(t, server.URL)
			remote.Capabilities = Capabilities{{Feature: CloneMesheryPatterns, Endpoint: "/api/content/patterns/clone"}}

			req := httptest.NewRequest(http.MethodPost, "/api/pattern/clone/x", nil)
			req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "token"})

			_, err := remote.CloneMesheryPattern(req, patternID, &MesheryClonePatternRequestBody{Name: "copy"})
			if err == nil {
				t.Fatalf("expected an error for remote status %d", tc.code)
			}
			if got := httputil.StatusForProviderError(err, http.StatusInternalServerError); got != tc.code {
				t.Errorf("error maps to status %d, want the backend's %d (err: %v)", got, tc.code, err)
			}
			delay, _ := httputil.ProviderRetryAfterSeconds(err)
			if delay != tc.wantDelay {
				t.Errorf("retry after = %q, want %q", delay, tc.wantDelay)
			}
		})
	}
}
