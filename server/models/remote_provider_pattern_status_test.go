package models

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/meshery/meshery/server/models/httputil"
)

// TestRemoteProviderGetMesheryPatternKeepsProviderStatus pins that a failed
// remote design read carries the backend's HTTP status on its error. The
// handlers answer with httputil.StatusForProviderError, so without the status
// a design the backend reports missing (404) was answered 500 on the remote
// provider, while the local provider answers 404 for the same request.
//
// The status is joined onto the error, as ErrFetch does for the other remote
// reads, so the message gains a "remote provider responded with HTTP ..."
// line after the original text. The body is returned unchanged: the design
// view handler reads a MeshKit error out of it.
func TestRemoteProviderGetMesheryPatternKeepsProviderStatus(t *testing.T) {
	const patternID = "11111111-1111-1111-1111-111111111111"

	cases := []struct {
		name    string
		code    int
		body    string
		wantErr string
	}{
		{
			name:    "not found with a body",
			code:    http.StatusNotFound,
			body:    `{"error":"design not found"}`,
			wantErr: "{\"error\":\"design not found\"}\nremote provider responded with HTTP 404 Not Found",
		},
		{
			name:    "not found without a body",
			code:    http.StatusNotFound,
			wantErr: "failed to get the design with id " + patternID + ": \nremote provider responded with HTTP 404 Not Found",
		},
		{
			name:    "not found with a null body",
			code:    http.StatusNotFound,
			body:    "null",
			wantErr: "failed to get the design with id " + patternID + ": null\nremote provider responded with HTTP 404 Not Found",
		},
		{
			name:    "forbidden",
			code:    http.StatusForbidden,
			body:    `{"error":"forbidden"}`,
			wantErr: "{\"error\":\"forbidden\"}\nremote provider responded with HTTP 403 Forbidden",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.code)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer server.Close()

			remote := newTestRemoteProvider(t, server.URL)
			remote.Capabilities = Capabilities{{Feature: PersistMesheryPatterns, Endpoint: "/api/content/patterns"}}

			req := httptest.NewRequest(http.MethodGet, "/api/pattern/x", nil)
			req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "token"})

			body, err := remote.GetMesheryPattern(req, patternID, "false")
			if err == nil {
				t.Fatalf("expected an error for remote status %d", tc.code)
			}
			if got := httputil.StatusForProviderError(err, http.StatusInternalServerError); got != tc.code {
				t.Errorf("error maps to status %d, want the backend's %d (err: %v)", got, tc.code, err)
			}
			if string(body) != tc.body {
				t.Errorf("body = %q, want %q", body, tc.body)
			}
			if err.Error() != tc.wantErr {
				t.Errorf("error = %q, want %q", err.Error(), tc.wantErr)
			}
		})
	}
}

// TestRemoteProviderGetMesheryPatternKeepsProviderRetryAfter pins that a remote
// 429 keeps the backend's Retry-After on the error, so the design view handler
// forwards the backend's delay instead of the default.
func TestRemoteProviderGetMesheryPatternKeepsProviderRetryAfter(t *testing.T) {
	const patternID = "11111111-1111-1111-1111-111111111111"

	cases := []struct {
		name       string
		body       string
		retryAfter string
		wantDelay  string
		wantOK     bool
	}{
		{name: "rate limited with a body", body: `{"error":"slow down"}`, retryAfter: "7", wantDelay: "7", wantOK: true},
		{name: "rate limited without a body", retryAfter: "7", wantDelay: "7", wantOK: true},
		{name: "rate limited without a delay", body: `{"error":"slow down"}`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if tc.retryAfter != "" {
					w.Header().Set("Retry-After", tc.retryAfter)
				}
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer server.Close()

			remote := newTestRemoteProvider(t, server.URL)
			remote.Capabilities = Capabilities{{Feature: PersistMesheryPatterns, Endpoint: "/api/content/patterns"}}

			req := httptest.NewRequest(http.MethodGet, "/api/pattern/x", nil)
			req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "token"})

			body, err := remote.GetMesheryPattern(req, patternID, "false")
			if err == nil {
				t.Fatal("expected an error for a remote 429")
			}
			if got := httputil.StatusForProviderError(err, http.StatusInternalServerError); got != http.StatusTooManyRequests {
				t.Errorf("error maps to status %d, want 429 (err: %v)", got, err)
			}
			if string(body) != tc.body {
				t.Errorf("body = %q, want %q", body, tc.body)
			}
			delay, ok := httputil.ProviderRetryAfterSeconds(err)
			if ok != tc.wantOK || delay != tc.wantDelay {
				t.Errorf("retry after = %q (%v), want %q (%v)", delay, ok, tc.wantDelay, tc.wantOK)
			}
		})
	}
}
