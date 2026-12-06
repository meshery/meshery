package models

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	mkerrors "github.com/meshery/meshkit/errors"
)

// resolveProviderURL is the configuration boundary for the anonymous login
// flow: values that url.Parse accepts but that cannot address a remote
// endpoint must still be rejected here as URL errors, not surfaced later as
// connectivity failures.
func TestResolveProviderURL(t *testing.T) {
	valid := []struct {
		name       string
		url        string
		wantScheme string
		wantString string
	}{
		{name: "https", url: "https://cloud.meshery.io", wantScheme: "https", wantString: "https://cloud.meshery.io"},
		{name: "with path", url: "http://localhost:9081/provider", wantScheme: "http", wantString: "http://localhost:9081/provider"},
		{name: "mixed case http", url: "HTTP://cloud.meshery.io", wantScheme: "http", wantString: "http://cloud.meshery.io"},
		{name: "mixed case https", url: "HtTpS://cloud.meshery.io", wantScheme: "https", wantString: "https://cloud.meshery.io"},
	}
	for _, tc := range valid {
		t.Run("valid/"+tc.name, func(t *testing.T) {
			parsed, err := resolveProviderURL(tc.url)
			if err != nil {
				t.Fatalf("expected %q to resolve, got %v", tc.url, err)
			}
			if parsed.Scheme != tc.wantScheme {
				t.Fatalf("expected scheme %q, got %q", tc.wantScheme, parsed.Scheme)
			}
			if parsed.String() != tc.wantString {
				t.Fatalf("expected %q to resolve as %q, got %q", tc.url, tc.wantString, parsed.String())
			}
		})
	}

	invalid := []struct {
		name string
		url  string
	}{
		{name: "control character", url: "http://\x7f"},
		{name: "empty", url: ""},
		{name: "relative path", url: "/meshery"},
		{name: "hostless scheme", url: "https:"},
		{name: "missing scheme", url: "cloud.meshery.io"},
		{name: "unsupported scheme", url: "ftp://cloud.meshery.io"},
	}
	for _, tc := range invalid {
		t.Run("invalid/"+tc.name, func(t *testing.T) {
			parsed, err := resolveProviderURL(tc.url)
			if err == nil {
				t.Fatalf("expected %q to be rejected, got %v", tc.url, parsed)
			}
			if code := mkerrors.GetCode(err); code != ErrUrlParseCode {
				t.Fatalf("expected error code %q, got %q (%v)", ErrUrlParseCode, code, err)
			}
		})
	}
}

// The rejected provider URL must fail closed with the error redirect and, for
// values url.Parse rejects outright, must not panic the handler.
func TestInterceptLoginAndInitiateAnonymousUserSessionUnusableProviderURL(t *testing.T) {
	for _, providerURL := range []string{"http://\x7f", "", "/meshery"} {
		t.Run(providerURL, func(t *testing.T) {
			provider := newTestRemoteProvider(t, providerURL)
			provider.ProviderProperties = ProviderProperties{
				ProviderURL: providerURL,
				Capabilities: Capabilities{
					{Feature: PersistAnonymousUser, Endpoint: "/api/user"},
				},
			}

			req := httptest.NewRequest(http.MethodGet, "/login", nil)
			req = req.WithContext(context.WithValue(context.Background(), MesheryServerURL, "http://meshery.test"))
			res := httptest.NewRecorder()

			defer func() {
				if recovered := recover(); recovered != nil {
					t.Fatalf("handler panicked on provider URL %q: %v", providerURL, recovered)
				}
			}()

			provider.InterceptLoginAndInitiateAnonymousUserSession(req, res)

			if res.Code != http.StatusFound {
				t.Fatalf("expected redirect status %d, got %d", http.StatusFound, res.Code)
			}
			if location := res.Header().Get("Location"); location != "/error" {
				t.Fatalf("expected redirect to /error, got %q", location)
			}
		})
	}
}
