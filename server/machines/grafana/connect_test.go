package grafana

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/machines"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshkit/errors"
	"github.com/meshery/schemas/models/core"
)

func connectTestContext() context.Context {
	userID := uuid.Must(uuid.NewV4())
	sysID := uuid.Must(uuid.NewV4())
	ctx := context.WithValue(context.Background(), models.UserCtxKey, &models.User{ID: userID})
	return context.WithValue(ctx, models.SystemIDKey, &sysID)
}

func TestConnectAction_ResolvesAllCredentialShapes(t *testing.T) {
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

			payload := connections.ConnectionPayload{
				Kind:             "grafana",
				Name:             "test-grafana",
				MetaData:         core.Map{"url": srv.URL},
				CredentialSecret: tc.credSecret,
			}

			action := &ConnectAction{}
			eventType, event, err := action.Execute(connectTestContext(), nil, payload)
			if err != nil {
				t.Fatalf("Execute failed: %v (event=%+v)", err, event)
			}
			if eventType != machines.NoOp {
				t.Errorf("eventType = %q, want %q", eventType, machines.NoOp)
			}
			if gotAuth != tc.wantAuth {
				t.Errorf("Authorization header = %q, want %q", gotAuth, tc.wantAuth)
			}
		})
	}
}

func TestConnectAction_RejectsUnauthorizedCredential(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"message":"invalid api key"}`))
	}))
	defer srv.Close()

	payload := connections.ConnectionPayload{
		Kind:             "grafana",
		Name:             "test-grafana",
		MetaData:         core.Map{"url": srv.URL},
		CredentialSecret: map[string]interface{}{"grafanaAPIKey": "bad-token"},
	}

	action := &ConnectAction{}
	eventType, event, err := action.Execute(connectTestContext(), nil, payload)
	if err == nil {
		t.Fatal("expected error for 401 health response, got nil")
	}
	if code := errors.GetCode(err); code != models.ErrGrafanaScanCode {
		t.Errorf("error code = %q, want %q", code, models.ErrGrafanaScanCode)
	}
	if eventType != machines.NoOp {
		t.Errorf("eventType = %q, want %q", eventType, machines.NoOp)
	}
	if event == nil {
		t.Error("expected error event to be returned")
	}
}

// An endpoint that does not answer fails connect, unless the caller chose to
// skip verification.
func TestConnectAction_UnreachableEndpoint(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	url := srv.URL
	srv.Close()

	for _, skip := range []bool{false, true} {
		payload := connections.ConnectionPayload{
			Kind:                       "grafana",
			Name:                       "test-grafana",
			MetaData:                   core.Map{"url": url},
			SkipCredentialVerification: skip,
		}
		eventType, event, err := (&ConnectAction{}).Execute(connectTestContext(), nil, payload)
		if eventType != machines.NoOp {
			t.Errorf("skip=%v: eventType = %q, want %q", skip, eventType, machines.NoOp)
		}
		if skip {
			if err != nil {
				t.Errorf("skip=%v: Execute error = %v, want nil", skip, err)
			}
			continue
		}
		if code := errors.GetCode(err); code != models.ErrGrafanaScanCode {
			t.Errorf("skip=%v: error code = %q, want %q", skip, code, models.ErrGrafanaScanCode)
		}
		if event == nil {
			t.Errorf("skip=%v: expected an error event", skip)
		}
	}
}

// Skipping verification skips the probe itself: the endpoint receives no
// request, so connect succeeds whatever it would have answered.
func TestConnectAction_SkipVerificationSendsNoProbe(t *testing.T) {
	var requests int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		atomic.AddInt32(&requests, 1)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()

	payload := connections.ConnectionPayload{
		Kind:                       "grafana",
		Name:                       "test-grafana",
		MetaData:                   core.Map{"url": srv.URL},
		CredentialSecret:           map[string]interface{}{"secret": "rejected"},
		SkipCredentialVerification: true,
	}
	eventType, _, err := (&ConnectAction{}).Execute(connectTestContext(), nil, payload)
	if err != nil {
		t.Fatalf("Execute error = %v, want nil", err)
	}
	if eventType != machines.NoOp {
		t.Errorf("eventType = %q, want %q", eventType, machines.NoOp)
	}
	if n := atomic.LoadInt32(&requests); n != 0 {
		t.Errorf("endpoint received %d requests, want none", n)
	}
}
