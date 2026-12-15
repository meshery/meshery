package prometheus

import (
	"context"
	"encoding/base64"
	"fmt"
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

// storedProvider serves one stored connection and its credential, as
// register would have stored them.
type storedProvider struct {
	models.Provider
	connection *connections.Connection
	credential *models.Credential
}

func (p *storedProvider) GetConnectionByID(_ string, _ uuid.UUID) (*connections.Connection, int, error) {
	return p.connection, http.StatusOK, nil
}

func (p *storedProvider) GetCredentialByID(_ string, _ uuid.UUID) (*models.Credential, int, error) {
	if p.credential == nil {
		return nil, http.StatusNotFound, fmt.Errorf("credential not found")
	}
	return p.credential, http.StatusOK, nil
}

// connectTestContext returns a context whose provider has stored the
// connection payload describes - its url and credential secret - the way
// register stores them.
func connectTestContext(payload connections.ConnectionPayload) context.Context {
	userID := uuid.Must(uuid.NewV4())
	sysID := uuid.Must(uuid.NewV4())
	ctx := context.WithValue(context.Background(), models.UserCtxKey, &models.User{ID: userID})
	ctx = context.WithValue(ctx, models.SystemIDKey, &sysID)
	stored := &storedProvider{connection: &connections.Connection{ID: payload.ID, Kind: payload.Kind, Metadata: core.Map(payload.MetaData)}}
	if len(payload.CredentialSecret) > 0 {
		credID := uuid.Must(uuid.NewV4())
		stored.connection.CredentialID = &credID
		stored.credential = &models.Credential{ID: credID, Secret: payload.CredentialSecret}
	}
	return context.WithValue(ctx, models.ProviderCtxKey, models.Provider(stored))
}

func TestConnectAction_ResolvesAllCredentialShapes(t *testing.T) {
	basicHeader := "Basic " + base64.StdEncoding.EncodeToString([]byte("prom:secret"))

	cases := []struct {
		name       string
		credSecret map[string]interface{}
		wantAuth   string
	}{
		{
			name:       "canonical anonymous prometheusURL",
			credSecret: map[string]interface{}{"prometheusURL": "http://prometheus:9090"},
			wantAuth:   "",
		},
		{
			name: "legacy nested anonymous prometheusURL",
			credSecret: map[string]interface{}{
				"credentialName": "my-prom",
				"secret":         map[string]interface{}{"prometheusURL": "http://prometheus:9090"},
			},
			wantAuth: "",
		},
		{
			name: "legacy nested with string secret (basic auth)",
			credSecret: map[string]interface{}{
				"name":   "my-prom",
				"secret": map[string]interface{}{"secret": "prom:secret"},
			},
			wantAuth: basicHeader,
		},
		{
			name:       "legacy flat string secret (bearer token)",
			credSecret: map[string]interface{}{"name": "my-prom", "secret": "prom_token"},
			wantAuth:   "Bearer prom_token",
		},
		{
			name:       "anonymous nil credential secret",
			credSecret: nil,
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
				if r.URL.Path != "/api/v1/status/buildinfo" {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				gotAuth = r.Header.Get("Authorization")
				if gotAuth != tc.wantAuth {
					w.WriteHeader(http.StatusUnauthorized)
					_, _ = w.Write([]byte(`{"status":"error"}`))
					return
				}
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"status":"success","data":{"version":"2.50.0"}}`))
			}))
			defer srv.Close()

			payload := connections.ConnectionPayload{
				Kind:             "prometheus",
				Name:             "test-prom",
				MetaData:         core.Map{"url": srv.URL},
				CredentialSecret: tc.credSecret,
			}

			action := &ConnectAction{}
			eventType, event, err := action.Execute(connectTestContext(payload), nil, payload)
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
		_, _ = w.Write([]byte(`{"status":"error"}`))
	}))
	defer srv.Close()

	payload := connections.ConnectionPayload{
		Kind:             "prometheus",
		Name:             "test-prom",
		MetaData:         core.Map{"url": srv.URL},
		CredentialSecret: map[string]interface{}{"secret": "bad-token"},
	}

	action := &ConnectAction{}
	eventType, event, err := action.Execute(connectTestContext(payload), nil, payload)
	if err == nil {
		t.Fatal("expected error for 401 health response, got nil")
	}
	if code := errors.GetCode(err); code != models.ErrPrometheusScanCode {
		t.Errorf("error code = %q, want %q", code, models.ErrPrometheusScanCode)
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
			Kind:                       "prometheus",
			Name:                       "test-prometheus",
			MetaData:                   core.Map{"url": url},
			SkipCredentialVerification: skip,
		}
		eventType, event, err := (&ConnectAction{}).Execute(connectTestContext(payload), nil, payload)
		if eventType != machines.NoOp {
			t.Errorf("skip=%v: eventType = %q, want %q", skip, eventType, machines.NoOp)
		}
		if skip {
			if err != nil {
				t.Errorf("skip=%v: Execute error = %v, want nil", skip, err)
			}
			continue
		}
		if code := errors.GetCode(err); code != models.ErrPrometheusScanCode {
			t.Errorf("skip=%v: error code = %q, want %q", skip, code, models.ErrPrometheusScanCode)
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
		Kind:                       "prometheus",
		Name:                       "test-prometheus",
		MetaData:                   core.Map{"url": srv.URL},
		CredentialSecret:           map[string]interface{}{"secret": "rejected"},
		SkipCredentialVerification: true,
	}
	eventType, _, err := (&ConnectAction{}).Execute(connectTestContext(payload), nil, payload)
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

// Connect probes the URL and credential register stored, not the copy in the
// connect request: those are what later telemetry requests use. A request
// naming a healthy endpoint or a working key cannot connect a connection whose
// stored endpoint or key fails, and the reverse connects.
func TestConnectAction_VerifiesStoredDetailsNotTheRequest(t *testing.T) {
	healthy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/status/buildinfo" || r.Header.Get("Authorization") != "Bearer good-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"status":"success","data":{"version":"2.50.0"}}`))
	}))
	defer healthy.Close()
	down := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	downURL := down.URL
	down.Close()

	payload := func(url, key string) connections.ConnectionPayload {
		return connections.ConnectionPayload{
			Kind:             "prometheus",
			Name:             "test-prometheus",
			MetaData:         core.Map{"url": url},
			CredentialSecret: map[string]interface{}{"secret": key},
		}
	}
	cases := []struct {
		name            string
		stored, request connections.ConnectionPayload
		wantErr         bool
	}{
		{name: "stored endpoint down, request names a healthy one", stored: payload(downURL, "good-key"), request: payload(healthy.URL, "good-key"), wantErr: true},
		{name: "stored key rejected, request carries a working one", stored: payload(healthy.URL, "bad-key"), request: payload(healthy.URL, "good-key"), wantErr: true},
		{name: "stored details work, request differs", stored: payload(healthy.URL, "good-key"), request: payload(downURL, "bad-key")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := (&ConnectAction{}).Execute(connectTestContext(tc.stored), nil, tc.request)
			if (err != nil) != tc.wantErr {
				t.Fatalf("Execute error = %v, want error: %v", err, tc.wantErr)
			}
		})
	}
}
