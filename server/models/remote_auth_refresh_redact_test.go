package models

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"golang.org/x/oauth2"
)

func TestDoRequestRefreshErrorRedactsProviderUserinfo(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()

	host := strings.TrimPrefix(server.URL, "http://")
	provider := newTestRemoteProvider(t, "http://zqxuser:zqxpass@"+host)
	provider.refreshHTTPClient = &http.Client{Transport: roundTripperFunc(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("refresh transport failure")
	})}

	req, err := http.NewRequest(http.MethodGet, server.URL+"/resource", nil)
	if err != nil {
		t.Fatalf("failed to build request: %v", err)
	}

	resp, err := provider.DoRequest(req, encodeTestToken(t, oauth2.Token{RefreshToken: "refresh"}))
	if err == nil {
		_ = resp.Body.Close()
		t.Fatal("expected the token refresh to fail")
	}
	if !strings.Contains(err.Error(), "refresh transport failure") {
		t.Fatalf("expected the refresh failure, got: %v", err)
	}
	for _, secret := range []string{"zqxuser", "zqxpass"} {
		if strings.Contains(err.Error(), secret) {
			t.Fatalf("error leaks %q: %v", secret, err)
		}
	}
}
