package models

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

// A provider URL that url.Parse rejects used to leave a nil *url.URL, so
// providerURL.JoinPath panicked inside the login handler. The handler must
// fail closed with the error redirect instead.
func TestInterceptLoginAndInitiateAnonymousUserSessionMalformedProviderURL(t *testing.T) {
	const malformedProviderURL = "http://\x7f"

	provider := newTestRemoteProvider(t, malformedProviderURL)
	provider.ProviderProperties = ProviderProperties{
		ProviderURL: malformedProviderURL,
		Capabilities: Capabilities{
			{Feature: PersistAnonymousUser, Endpoint: "/api/user"},
		},
	}

	req := httptest.NewRequest(http.MethodGet, "/login", nil)
	req = req.WithContext(context.WithValue(context.Background(), MesheryServerURL, "http://meshery.test"))
	res := httptest.NewRecorder()

	defer func() {
		if recovered := recover(); recovered != nil {
			t.Fatalf("handler panicked on malformed provider URL: %v", recovered)
		}
	}()

	provider.InterceptLoginAndInitiateAnonymousUserSession(req, res)

	if res.Code != http.StatusFound {
		t.Fatalf("expected redirect status %d, got %d", http.StatusFound, res.Code)
	}
	if location := res.Header().Get("Location"); location != "/error" {
		t.Fatalf("expected redirect to /error, got %q", location)
	}
}
