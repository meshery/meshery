package models

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// SessionInjectorMiddleware calls Logout with the request the provider just
// refused, which can be an upload or any other write. Logout must send the
// provider's /logout a plain GET, not that request's method and body.
func TestLogoutSendsNoPayloadToProvider(t *testing.T) {
	var gotMethod, gotBody, gotSession string
	logoutCalls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/logout" {
			w.WriteHeader(http.StatusOK)
			return
		}
		logoutCalls++
		gotMethod = r.Method
		body, _ := io.ReadAll(r.Body)
		gotBody = string(body)
		if c, err := r.Cookie(ProviderSessionCookieName); err == nil {
			gotSession = c.Value
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	provider := newTestRemoteProvider(t, server.URL)

	const payload = "apiVersion: v1\nkind: Config\nusers:\n- name: admin\n  user:\n    token: secret-cluster-token\n"
	req := httptest.NewRequest(http.MethodPost, "/api/system/kubernetes", strings.NewReader(payload))
	req.Header.Set("Content-Type", "application/yaml")
	req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "test-token"})
	req.AddCookie(&http.Cookie{Name: ProviderSessionCookieName, Value: "provider-session"})

	if err := provider.Logout(httptest.NewRecorder(), req); err != nil {
		t.Fatalf("Logout returned an error: %v", err)
	}
	if logoutCalls != 1 {
		t.Fatalf("provider /logout was called %d times, want 1", logoutCalls)
	}
	if gotMethod != http.MethodGet {
		t.Errorf("provider /logout got method %s, want GET", gotMethod)
	}
	if gotBody != "" {
		t.Errorf("provider /logout got a body of %d bytes, want none: %q", len(gotBody), gotBody)
	}
	if gotSession != "provider-session" {
		t.Errorf("provider /logout got session cookie %q, want %q", gotSession, "provider-session")
	}
}
