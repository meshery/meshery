package models

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGetUserDetailsMalformedProviderURL(t *testing.T) {
	tests := []struct {
		name        string
		providerURL string
		secrets     []string
	}{
		{"unclosed host bracket", "http://user:s3cret@[::1", []string{"s3cret"}},
		{"unescaped slash in password", "https://user:zqx/vwk@host.example", []string{"zqx", "vwk"}},
		{"bad escape in password", "https://user:zqx%vwk@host.example", []string{"zqx", "%vw", "vwk"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			provider := newTestRemoteProvider(t, tt.providerURL)
			provider.Capabilities = Capabilities{{Feature: UsersProfile, Endpoint: "/user"}}

			req := httptest.NewRequest(http.MethodGet, "/api/user", nil)
			user, err := provider.GetUserDetails(req)
			if err == nil {
				t.Fatal("expected an error for a malformed provider URL")
			}
			if !strings.Contains(err.Error(), ErrUnreachableRemoteProviderCode) && !strings.Contains(err.Error(), "Could not reach remote provider") {
				t.Fatalf("error would log the user out: %v", err)
			}
			for _, secret := range tt.secrets {
				if strings.Contains(err.Error(), secret) {
					t.Fatalf("error leaks %q from the provider password: %v", secret, err)
				}
			}
			if user != nil {
				t.Fatalf("expected nil user, got %v", user)
			}
		})
	}
}
