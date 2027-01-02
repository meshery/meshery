package models

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGetUserDetailsMalformedProviderURL(t *testing.T) {
	provider := newTestRemoteProvider(t, "http://user:s3cret@[::1")
	provider.Capabilities = Capabilities{{Feature: UsersProfile, Endpoint: "/user"}}

	req := httptest.NewRequest(http.MethodGet, "/api/user", nil)
	user, err := provider.GetUserDetails(req)
	if err == nil {
		t.Fatal("expected an error for a malformed provider URL")
	}
	if !strings.Contains(err.Error(), ErrUnreachableRemoteProviderCode) && !strings.Contains(err.Error(), "Could not reach remote provider") {
		t.Fatalf("error would log the user out: %v", err)
	}
	if strings.Contains(err.Error(), "s3cret") {
		t.Fatalf("error leaks the provider password: %v", err)
	}
	if user != nil {
		t.Fatalf("expected nil user, got %v", user)
	}
}
