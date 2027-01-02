package models

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestGetUserDetailsMalformedProviderURL(t *testing.T) {
	provider := newTestRemoteProvider(t, "http://[::1")
	provider.Capabilities = Capabilities{{Feature: UsersProfile, Endpoint: "/user"}}

	req := httptest.NewRequest(http.MethodGet, "/api/user", nil)
	user, err := provider.GetUserDetails(req)
	if err == nil {
		t.Fatal("expected an error for a malformed provider URL")
	}
	if user != nil {
		t.Fatalf("expected nil user, got %v", user)
	}
}
