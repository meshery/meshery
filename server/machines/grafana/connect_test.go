package grafana

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/errors"
)

func TestCheckHealth_ResolvesAllCredentialShapes(t *testing.T) {
	basicHeader := "Basic " + base64.StdEncoding.EncodeToString([]byte("admin:secret"))

	cases := []struct {
		name       string
		credSecret map[string]interface{}
		wantAuth   string
	}{
		{
			name:       "canonical grafanaAPIKey",
			credSecret: map[string]interface{}{"grafanaURL": "http://grafana:3000", "grafanaAPIKey": "glsa_canonical"},
			wantAuth:   "Bearer glsa_canonical",
		},
		{
			name: "legacy nested with grafanaAPIKey",
			credSecret: map[string]interface{}{
				"credentialName": "my-grafana",
				"secret":         map[string]interface{}{"grafanaAPIKey": "glsa_nested"},
			},
			wantAuth: "Bearer glsa_nested",
		},
		{
			name: "legacy nested with string secret (basic auth)",
			credSecret: map[string]interface{}{
				"name":   "my-grafana",
				"secret": map[string]interface{}{"secret": "admin:secret"},
			},
			wantAuth: basicHeader,
		},
		{
			name:       "legacy flat string secret",
			credSecret: map[string]interface{}{"name": "my-grafana", "secret": "glsa_flat"},
			wantAuth:   "Bearer glsa_flat",
		},
		{
			name:       "anonymous nil credential secret",
			credSecret: nil,
			wantAuth:   "",
		},
		{
			name:       "anonymous empty credential secret",
			credSecret: map[string]interface{}{},
			wantAuth:   "",
		},
		{
			name:       "malformed non-string grafanaAPIKey falls back to anonymous",
			credSecret: map[string]interface{}{"grafanaAPIKey": 123},
			wantAuth:   "",
		},
		{
			name:       "malformed non-string secret falls back to anonymous",
			credSecret: map[string]interface{}{"secret": 123},
			wantAuth:   "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var gotAuth string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/health" {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				gotAuth = r.Header.Get("Authorization")
				if gotAuth != tc.wantAuth {
					w.WriteHeader(http.StatusUnauthorized)
					_, _ = w.Write([]byte(`{"message":"unauthorized"}`))
					return
				}
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"database":"ok","version":"10.4.2"}`))
			}))
			defer srv.Close()

			if err := checkHealth(context.Background(), map[string]interface{}{"url": srv.URL}, tc.credSecret); err != nil {
				t.Fatalf("checkHealth failed: %v", err)
			}
			if gotAuth != tc.wantAuth {
				t.Errorf("Authorization header = %q, want %q", gotAuth, tc.wantAuth)
			}
		})
	}
}

func TestCheckHealth_RejectsUnauthorizedCredential(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"message":"invalid api key"}`))
	}))
	defer srv.Close()

	err := checkHealth(context.Background(), map[string]interface{}{"url": srv.URL}, map[string]interface{}{"grafanaAPIKey": "bad-token"})
	if err == nil {
		t.Fatal("expected error for 401 health response, got nil")
	}
	if code := errors.GetCode(err); code != models.ErrGrafanaScanCode {
		t.Errorf("error code = %q, want %q", code, models.ErrGrafanaScanCode)
	}
}
