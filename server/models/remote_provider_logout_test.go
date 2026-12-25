package models

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// SessionInjectorMiddleware calls Logout with the request the provider just
// refused, which can be an upload or any other write. Logout must send the
// provider's /logout a plain GET, not that request's method and body.
func TestLogoutSendsNoPayloadToProvider(t *testing.T) {
	var gotMethod, gotBody, gotSession, gotAuth string
	logoutCalls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/logout" {
			w.WriteHeader(http.StatusOK)
			return
		}
		logoutCalls++
		gotMethod = r.Method
		gotAuth = r.Header.Get("Authorization")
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
	if gotAuth != "bearer test-token" {
		t.Errorf("provider /logout got Authorization %q, want %q", gotAuth, "bearer test-token")
	}
}

// A provider that never answers /logout must not hold the request that logs
// out open: Logout gives up after its time limit and reports the failure.
func TestLogoutGivesUpOnASilentProvider(t *testing.T) {
	release := make(chan struct{})
	reached := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/logout" {
			w.WriteHeader(http.StatusOK)
			return
		}
		select {
		case reached <- struct{}{}:
		default:
		}
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer server.Close()
	defer close(release)

	provider := newTestRemoteProvider(t, server.URL)
	provider.logoutTimeout = 50 * time.Millisecond

	req := httptest.NewRequest(http.MethodGet, "/user/logout", nil)
	req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "test-token"})
	req.AddCookie(&http.Cookie{Name: ProviderSessionCookieName, Value: "provider-session"})

	done := make(chan error, 1)
	go func() {
		done <- provider.Logout(httptest.NewRecorder(), req)
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("Logout returned no error for a provider that never answered")
		}
		if !strings.Contains(err.Error(), context.DeadlineExceeded.Error()) {
			t.Errorf("Logout failed for another reason than its time limit: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Logout still waits for a provider that never answers")
	}
	select {
	case <-reached:
	default:
		t.Fatal("the provider's /logout was never called")
	}
}

// Once /logout answers, Logout revokes the token at /revoke. A provider that
// never answers that call must not hold the request open either.
func TestLogoutGivesUpOnASilentRevoke(t *testing.T) {
	release := make(chan struct{})
	reached := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/revoke" {
			w.WriteHeader(http.StatusOK)
			return
		}
		select {
		case reached <- struct{}{}:
		default:
		}
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer server.Close()
	defer close(release)

	provider := newTestRemoteProvider(t, server.URL)
	provider.logoutTimeout = 50 * time.Millisecond

	req := httptest.NewRequest(http.MethodGet, "/user/logout", nil)
	req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "test-token"})
	req.AddCookie(&http.Cookie{Name: ProviderSessionCookieName, Value: "provider-session"})

	done := make(chan error, 1)
	go func() {
		done <- provider.Logout(httptest.NewRecorder(), req)
	}()
	select {
	case err := <-done:
		// A failed revoke is logged; the logout itself has succeeded.
		if err != nil {
			t.Fatalf("Logout returned an error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Logout still waits for a provider that never answers /revoke")
	}
	select {
	case <-reached:
	default:
		t.Fatal("the provider's /revoke was never called")
	}
}
