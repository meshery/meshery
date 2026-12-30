package machines

import (
	"context"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/errors"
	"github.com/meshery/meshkit/models/events"
	"github.com/meshery/schemas/models/core"
)

// registerActionContext returns a fresh SQLite database and a context that runs
// the register action against the local provider on it.
func registerActionContext(t *testing.T) (*database.Handler, context.Context) {
	t.Helper()
	db, err := database.New(database.Options{Engine: database.SQLITE, Filename: filepath.Join(t.TempDir(), "meshery.db")})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { _ = db.DBClose() })
	if err := db.AutoMigrate(connections.Connection{}, models.Credential{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	provider := &models.DefaultLocalProvider{
		ConnectionPersister: &models.ConnectionPersister{DB: &db},
		GenericPersister:    &db,
	}
	user := &models.User{ID: uuid.Must(uuid.NewV4())}
	ctx := context.WithValue(context.Background(), models.ProviderCtxKey, models.Provider(provider))
	ctx = context.WithValue(ctx, models.UserCtxKey, user)
	ctx = context.WithValue(ctx, models.TokenCtxKey, "")
	return &db, ctx
}

// Auto-registration registers a known connection again without a secret.
func TestDefaultRegisterActionRegisteredAgainWithoutSecretKeepsTheCredential(t *testing.T) {
	for name, noSecret := range map[string]map[string]any{"nil": nil, "empty": {}} {
		t.Run(name, func(t *testing.T) {
			db, ctx := registerActionContext(t)
			connectionID := core.Uuid(uuid.Must(uuid.NewV4()))
			register := func(secret map[string]any) {
				t.Helper()
				payload := connections.ConnectionPayload{
					ID:               connectionID,
					Kind:             "grafana",
					Type:             "telemetry",
					SubType:          "monitoring",
					Name:             "grafana",
					MetaData:         map[string]any{"url": "http://grafana:3000"},
					CredentialSecret: secret,
				}
				if _, _, err := (&DefaultRegisterAction{}).Execute(ctx, nil, payload); err != nil {
					t.Fatalf("register action: %v", err)
				}
			}

			register(map[string]any{"name": "grafana-key", "secret": "first-secret"})
			register(noSecret)

			var credentials []models.Credential
			if err := db.Table("credentials").Find(&credentials).Error; err != nil {
				t.Fatalf("list credentials: %v", err)
			}
			if len(credentials) != 1 {
				t.Fatalf("stored %d credentials, want 1", len(credentials))
			}
			if got := models.CredentialAuthSecret(credentials[0].Secret); got != "first-secret" {
				t.Fatalf("stored secret = %q, want first-secret", got)
			}

			stored := connections.Connection{}
			if err := db.First(&stored, "id = ?", connectionID).Error; err != nil {
				t.Fatalf("read connection: %v", err)
			}
			if stored.CredentialID == nil || *stored.CredentialID != credentials[0].ID {
				t.Fatalf("connection credential_id = %v, want %s", stored.CredentialID, credentials[0].ID)
			}
		})
	}
}

// credentialReadProvider answers every credential read with credential and no
// error.
type credentialReadProvider struct {
	models.Provider
	credential *models.Credential
}

func (p credentialReadProvider) GetCredentialByID(string, core.Uuid) (*models.Credential, int, error) {
	return p.credential, http.StatusOK, nil
}

// A provider that returns no credential for a linked credential ID, and no
// error, must not let the check run without it. The remote provider decodes a
// 200 with null or {} into a zero-value credential.
func TestLinkedSecretRejectsALinkedCredentialThatComesBackEmpty(t *testing.T) {
	for name, credential := range map[string]*models.Credential{
		"nil":        nil,
		"zero value": {},
	} {
		t.Run(name, func(t *testing.T) {
			credentialID := core.Uuid(uuid.Must(uuid.NewV4()))
			connection := &connections.Connection{ID: core.Uuid(uuid.Must(uuid.NewV4())), CredentialID: &credentialID}

			secret, err := LinkedSecret(credentialReadProvider{credential: credential}, "", connection)
			if err == nil {
				t.Fatalf("LinkedSecret() = %v, nil; want ErrReadStoredConnection", secret)
			}
			if got := errors.GetCode(err); got != ErrReadStoredConnectionCode {
				t.Fatalf("error code = %q, want %q", got, ErrReadStoredConnectionCode)
			}
		})
	}
}

// A stored credential without auth material behaves like no credential.
func TestLinkedSecretAcceptsAStoredCredentialWithAnEmptySecret(t *testing.T) {
	for name, stored := range map[string]map[string]any{"nil": nil, "empty": {}} {
		t.Run(name, func(t *testing.T) {
			credentialID := core.Uuid(uuid.Must(uuid.NewV4()))
			connection := &connections.Connection{ID: core.Uuid(uuid.Must(uuid.NewV4())), CredentialID: &credentialID}
			provider := credentialReadProvider{credential: &models.Credential{ID: credentialID, Secret: stored}}

			secret, err := LinkedSecret(provider, "", connection)
			if err != nil {
				t.Fatalf("LinkedSecret() error = %v, want nil", err)
			}
			if len(secret) != 0 {
				t.Fatalf("LinkedSecret() = %v, want an empty secret", secret)
			}
		})
	}
}

// nilConnectionProvider answers a connection read with neither a connection
// nor an error.
type nilConnectionProvider struct{ models.Provider }

func (nilConnectionProvider) GetConnectionByID(string, core.Uuid) (*connections.Connection, int, error) {
	return nil, http.StatusOK, nil
}

func TestStoredConnectionRejectsAConnectionThatComesBackEmpty(t *testing.T) {
	ctx := context.WithValue(context.Background(), models.ProviderCtxKey, models.Provider(nilConnectionProvider{}))

	_, _, err := StoredConnection(ctx, core.Uuid(uuid.Must(uuid.NewV4())))
	if got := errors.GetCode(err); got != ErrReadStoredConnectionCode {
		t.Fatalf("StoredConnection() error = %v, code %q; want code %q", err, got, ErrReadStoredConnectionCode)
	}
	if !strings.Contains(err.Error(), "the provider returned no connection") {
		t.Fatalf("StoredConnection() error = %v; want detail %q", err, "the provider returned no connection")
	}
}

// RFC 3986 ends a URL's authority at the first "/", "?" or "#", so a password
// holding one of them unencoded leaves the user name and the start of the
// password where the host belongs.
func TestURLOriginNamesNoPartOfACredential(t *testing.T) {
	for _, rawURL := range []string{
		"http://admin:2024#Prod@grafana:3000",
		"http://admin:2024/x@grafana:3000",
		"http://admin:2024?x@grafana:3000",
		"http://admin:2024Prod#x@grafana:3000",
		"admin:2024@grafana:3000",
		"http://admin:2024@grafana:3000/path?token=2024",
	} {
		got := URLOrigin(rawURL)
		if strings.Contains(got, "admin") || strings.Contains(got, "2024") {
			t.Errorf("URLOrigin(%q) = %q, want no part of the credential", rawURL, got)
		}
	}
}

func TestURLOriginNamesTheSchemeAndHost(t *testing.T) {
	for rawURL, want := range map[string]string{
		"http://grafana:3000":                             "http://grafana:3000",
		"https://user:p%23ss@grafana.example/sub?token=x": "https://grafana.example",
		"http://[::1]:9090/":                              "http://[::1]:9090",
	} {
		if got := URLOrigin(rawURL); got != want {
			t.Errorf("URLOrigin(%q) = %q, want %q", rawURL, got, want)
		}
	}
}

type registerStubProvider struct {
	models.Provider
	saveCredentialFn    func(token string, credential *models.Credential) (*models.Credential, error)
	saveCredentialCalls int
	saveConnectionCalls int
}

func (s *registerStubProvider) SaveUserCredential(token string, credential *models.Credential) (*models.Credential, error) {
	s.saveCredentialCalls++
	if s.saveCredentialFn != nil {
		return s.saveCredentialFn(token, credential)
	}
	return &models.Credential{ID: core.Uuid(uuid.Must(uuid.NewV4()))}, nil
}

func (s *registerStubProvider) SaveConnection(payload *connections.ConnectionPayload, _ string, _ bool) (*connections.Connection, error) {
	s.saveConnectionCalls++
	return &connections.Connection{ID: payload.ID}, nil
}

func TestDefaultRegisterAction_NilOrTypedNilProviderReturnsError(t *testing.T) {
	var typedNil *models.RemoteProvider

	contexts := []struct {
		name  string
		build func() context.Context
	}{
		{name: "nil context", build: func() context.Context { return nil }},
		{name: "missing provider in context", build: context.Background},
		{
			name: "untyped nil provider in context",
			build: func() context.Context {
				return context.WithValue(context.Background(), models.ProviderCtxKey, nil)
			},
		},
		{
			name: "typed nil provider in context",
			build: func() context.Context {
				return context.WithValue(context.Background(), models.ProviderCtxKey, models.Provider(typedNil))
			},
		},
	}

	payloads := []struct {
		name    string
		payload connections.ConnectionPayload
	}{
		{
			name: "new credential",
			payload: connections.ConnectionPayload{
				Name:             "prom-conn",
				Kind:             "prometheus",
				Type:             "observability",
				CredentialSecret: map[string]interface{}{"url": "http://prometheus:9090"},
			},
		},
		{
			name: "existing credential id",
			payload: connections.ConnectionPayload{
				Name:             "graf-conn",
				Kind:             "grafana",
				Type:             "observability",
				CredentialSecret: map[string]interface{}{"id": uuid.Must(uuid.NewV4()).String()},
			},
		},
		{
			name: "empty connection name",
			payload: connections.ConnectionPayload{
				Kind:             "prometheus",
				Type:             "observability",
				CredentialSecret: map[string]interface{}{"url": "http://prometheus:9090"},
			},
		},
	}

	action := &DefaultRegisterAction{}
	for _, p := range payloads {
		for _, c := range contexts {
			t.Run(p.name+"/"+c.name, func(t *testing.T) {
				nextEvent, ev, err := action.Execute(c.build(), nil, p.payload)
				if err == nil {
					t.Fatalf("expected error for %s with %s, got nil", p.name, c.name)
				}
				if nextEvent != NoOp {
					t.Fatalf("expected next event %q, got %q", NoOp, nextEvent)
				}
				if got := errors.GetCode(err); got != ErrProviderNotFoundCode {
					t.Fatalf("expected error code %q, got %q (err=%v)", ErrProviderNotFoundCode, got, err)
				}
				if ev == nil {
					t.Fatalf("expected non-nil error event")
				}
				wantDesc := "Unable to retrieve provider for connection"
				if p.payload.Name != "" {
					wantDesc = fmt.Sprintf("Unable to retrieve provider for connection %q", p.payload.Name)
				}
				if ev.Description != wantDesc {
					t.Fatalf("expected event description %q, got %q", wantDesc, ev.Description)
				}
				if ev.Severity != events.Error {
					t.Fatalf("expected severity %q, got %q", events.Error, ev.Severity)
				}
				if ev.Metadata == nil || ev.Metadata["error"] == nil {
					t.Fatalf("expected error metadata on event, got %v", ev.Metadata)
				}
			})
		}
	}
}

type zeroValueRegisterProvider struct{ models.Provider }

func (zeroValueRegisterProvider) SaveConnection(payload *connections.ConnectionPayload, _ string, _ bool) (*connections.Connection, error) {
	return &connections.Connection{ID: payload.ID}, nil
}

func TestDefaultRegisterAction_ZeroValueStructProviderIsNotNil(t *testing.T) {
	ctx := context.WithValue(context.Background(), models.ProviderCtxKey, models.Provider(zeroValueRegisterProvider{}))
	payload := connections.ConnectionPayload{
		Name: "zero-struct-conn",
		Kind: "grafana",
		Type: "observability",
	}

	nextEvent, ev, err := (&DefaultRegisterAction{}).Execute(ctx, nil, payload)
	if err != nil {
		t.Fatalf("expected zero-value struct provider to execute, got err=%v", err)
	}
	if nextEvent != NoOp || ev != nil {
		t.Fatalf("expected (%q, nil), got (%q, %+v)", NoOp, nextEvent, ev)
	}
}

func TestDefaultRegisterAction_EmptyCredentialFromProviderReturnsError(t *testing.T) {
	cases := []struct {
		name string
		cred *models.Credential
	}{
		{name: "nil credential", cred: nil},
		{name: "zero credential ID", cred: &models.Credential{}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			provider := &registerStubProvider{
				saveCredentialFn: func(string, *models.Credential) (*models.Credential, error) {
					return tc.cred, nil
				},
			}

			ctx := context.WithValue(context.Background(), models.ProviderCtxKey, models.Provider(provider))
			ctx = context.WithValue(ctx, models.TokenCtxKey, "tok")

			payload := connections.ConnectionPayload{
				Name:             "github-conn",
				Kind:             "github",
				Type:             "registry",
				CredentialSecret: map[string]interface{}{"name": "pat"},
			}

			nextEvent, ev, err := (&DefaultRegisterAction{}).Execute(ctx, nil, payload)
			if err == nil {
				t.Fatalf("expected error when SaveUserCredential returns %s, got nil", tc.name)
			}
			if nextEvent != NoOp {
				t.Fatalf("expected next event %q, got %q", NoOp, nextEvent)
			}
			if got := errors.GetCode(err); got != models.ErrPersistCredentialCode {
				t.Fatalf("expected error code %q, got %q (err=%v)", models.ErrPersistCredentialCode, got, err)
			}
			if ev == nil || ev.Severity != events.Error {
				t.Fatalf("expected error-severity event, got %+v", ev)
			}
			if provider.saveConnectionCalls != 0 {
				t.Fatalf("expected SaveConnection not to be called for %s, got %d calls", tc.name, provider.saveConnectionCalls)
			}
		})
	}
}

func TestStoredConnection_NilContextAndTypedNilProviderReturnsError(t *testing.T) {
	var typedNil *models.RemoteProvider
	connID := core.Uuid(uuid.Must(uuid.NewV4()))

	for name, ctx := range map[string]context.Context{
		"nil context": nil,
		"typed nil provider": context.WithValue(
			context.Background(),
			models.ProviderCtxKey,
			models.Provider(typedNil),
		),
	} {
		t.Run(name, func(t *testing.T) {
			_, _, err := StoredConnection(ctx, connID)
			if err == nil {
				t.Fatalf("expected error for %s, got nil", name)
			}
			if got := errors.GetCode(err); got != ErrReadStoredConnectionCode {
				t.Fatalf("StoredConnection() error = %v, code %q; want code %q", err, got, ErrReadStoredConnectionCode)
			}
		})
	}
}

func TestHealthCheckedConnectAction_NilContextReturnsErrorInsteadOfPanicking(t *testing.T) {
	//nolint:staticcheck // SA1012: intentionally testing nil context fallback
	nextEvent, ev, err := (&HealthCheckedConnectAction{}).Execute(nil, nil, nil)
	if err == nil {
		t.Fatalf("expected error for nil context, got nil")
	}
	if nextEvent != NoOp {
		t.Fatalf("expected next event %q, got %q", NoOp, nextEvent)
	}
	if ev == nil || ev.Severity != events.Error {
		t.Fatalf("expected error-severity event, got %+v", ev)
	}
}
