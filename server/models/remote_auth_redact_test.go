package models

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDoRequestErrorRedactsProviderCredentials(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	host := strings.TrimPrefix(server.URL, "http://")
	server.Close() // nothing listens here, so the request fails

	provider := newTestRemoteProvider(t, "http://zqxuser:zqxpass@"+host)
	req, err := http.NewRequest(http.MethodGet, provider.RemoteProviderURL+"/user", nil)
	if err != nil {
		t.Fatalf("failed to build request: %v", err)
	}

	resp, err := provider.DoRequest(req, "token")
	if err == nil {
		_ = resp.Body.Close()
		t.Fatal("expected the request to fail")
	}
	for _, secret := range []string{"zqxuser", "zqxpass"} {
		if strings.Contains(err.Error(), secret) {
			t.Fatalf("error leaks %q: %v", secret, err)
		}
	}
}
