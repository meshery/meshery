package models

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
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

func TestPerformTokenRefreshRedactsURLQuotedInsideErrorChain(t *testing.T) {
	provider := newTestRemoteProvider(t, "http://zqxuser:zqxpass@provider.invalid")
	provider.refreshHTTPClient = &http.Client{Transport: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		return nil, &net.OpError{Op: "dial", Err: &url.Error{
			Op:  "proxyconnect",
			URL: r.URL.String(),
			Err: fmt.Errorf("dial %s: refused", r.URL),
		}}
	})}

	_, err := provider.performTokenRefresh(context.Background(), "token")
	if err == nil {
		t.Fatal("expected the token refresh to fail")
	}
	var opErr *net.OpError
	if !errors.As(err, &opErr) {
		t.Fatalf("typed error chain was lost: %v", err)
	}
	assertNoUserinfo(t, err)
}

func TestPerformTokenRefreshUnparseableURLRedactsUserinfo(t *testing.T) {
	provider := newTestRemoteProvider(t, "http://zqxuser:zqxpass@[::1]:namedport")

	_, err := provider.performTokenRefresh(context.Background(), "token")
	if err == nil {
		t.Fatal("expected an error for an unparseable provider URL")
	}
	assertNoUserinfo(t, err)
}

func assertNoUserinfo(t *testing.T, err error) {
	t.Helper()
	for _, secret := range []string{"zqxuser", "zqxpass"} {
		if strings.Contains(err.Error(), secret) {
			t.Fatalf("error leaks %q: %v", secret, err)
		}
	}
}
