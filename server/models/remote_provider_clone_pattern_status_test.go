package models

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/meshery/meshery/server/models/httputil"
	"golang.org/x/oauth2"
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

// TestRemoteProviderDesignCloneKeepsRefreshMetadata pins that a failed token
// refresh keeps its status and Retry-After on the design read and on the
// clone. DoRequest returns a nil response for it, and ErrUnreachableRemoteProvider
// alone kept only the text, so the clone handler answered 404 or 500 for a 429.
func TestRemoteProviderDesignCloneKeepsRefreshMetadata(t *testing.T) {
	const patternID = "11111111-1111-1111-1111-111111111111"

	for _, tc := range []struct {
		name string
		call func(*RemoteProvider, *http.Request) error
	}{
		{"design read", func(p *RemoteProvider, req *http.Request) error {
			_, err := p.GetMesheryPattern(req, patternID, "false")
			return err
		}},
		{"design clone", func(p *RemoteProvider, req *http.Request) error {
			_, err := p.CloneMesheryPattern(req, patternID, &MesheryClonePatternRequestBody{Name: "copy"})
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/refresh" {
					w.Header().Set("Retry-After", "29")
					w.WriteHeader(http.StatusTooManyRequests)
					return
				}
				w.WriteHeader(http.StatusUnauthorized)
			}))
			defer server.Close()

			remote := newTestRemoteProvider(t, server.URL)
			remote.Capabilities = Capabilities{
				{Feature: PersistMesheryPatterns, Endpoint: "/api/content/patterns"},
				{Feature: CloneMesheryPatterns, Endpoint: "/api/content/patterns/clone"},
			}
			req := httptest.NewRequest(http.MethodPost, "/api/pattern/clone/x", nil)
			req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: encodeTestToken(t, oauth2.Token{AccessToken: "expired", RefreshToken: "refreshable"})})

			err := tc.call(remote, req)
			if err == nil {
				t.Fatal("expected an error for a failed token refresh")
			}
			if got := httputil.StatusForProviderError(err, http.StatusInternalServerError); got != http.StatusTooManyRequests {
				t.Errorf("error maps to status %d, want the refresh's 429 (err: %v)", got, err)
			}
			if delay, ok := httputil.ProviderRetryAfterSeconds(err); !ok || delay != "29" {
				t.Errorf("retry after = %q (%v), want %q", delay, ok, "29")
			}
		})
	}
}

// TestRemoteProviderCloneMesheryPatternKeepsStatusWhenBodyReadFails pins that
// a 429 whose body is cut short keeps its status and Retry-After.
func TestRemoteProviderCloneMesheryPatternKeepsStatusWhenBodyReadFails(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "7")
		w.Header().Set("Content-Length", "100")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte("short"))
	}))
	defer server.Close()

	remote := newTestRemoteProvider(t, server.URL)
	remote.Capabilities = Capabilities{{Feature: CloneMesheryPatterns, Endpoint: "/api/content/patterns/clone"}}
	req := httptest.NewRequest(http.MethodPost, "/api/pattern/clone/x", nil)
	req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "token"})

	_, err := remote.CloneMesheryPattern(req, "11111111-1111-1111-1111-111111111111", &MesheryClonePatternRequestBody{Name: "copy"})
	if err == nil {
		t.Fatal("expected an error for a truncated body")
	}
	if got := httputil.StatusForProviderError(err, http.StatusInternalServerError); got != http.StatusTooManyRequests {
		t.Errorf("error maps to status %d, want 429 (err: %v)", got, err)
	}
	if delay, ok := httputil.ProviderRetryAfterSeconds(err); !ok || delay != "7" {
		t.Errorf("retry after = %q (%v), want %q", delay, ok, "7")
	}
}
