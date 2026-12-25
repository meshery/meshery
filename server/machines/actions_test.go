package machines

import (
	"context"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/connections"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/meshkit/models/events"
	"github.com/meshery/schemas/models/core"
)

type defaultConnectStubProvider struct {
	models.Provider
	saveCredentialFn func(token string, credential *models.Credential) (*models.Credential, error)
	saveConnectionFn func(conn *connections.ConnectionPayload, token string, skipEvent bool) (*connections.Connection, error)

	saveCredentialCalls int
	saveConnectionCalls int
	savedConnectionArg  *connections.ConnectionPayload
}

func (p *defaultConnectStubProvider) SaveUserCredential(token string, credential *models.Credential) (*models.Credential, error) {
	p.saveCredentialCalls++
	if p.saveCredentialFn != nil {
		return p.saveCredentialFn(token, credential)
	}
	return &models.Credential{ID: core.Uuid(uuid.Must(uuid.NewV4()))}, nil
}

func (p *defaultConnectStubProvider) SaveConnection(conn *connections.ConnectionPayload, token string, skipEvent bool) (*connections.Connection, error) {
	p.saveConnectionCalls++
	p.savedConnectionArg = conn
	if p.saveConnectionFn != nil {
		return p.saveConnectionFn(conn, token, skipEvent)
	}
	return &connections.Connection{ID: conn.ID, Status: conn.Status}, nil
}

func TestDefaultConnectAction_NilOrTypedNilProviderReturnsError(t *testing.T) {
	var typedNilProvider *defaultConnectStubProvider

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
	}

	contexts := []struct {
		name  string
		build func() context.Context
	}{
		{
			name: "nil context",
			build: func() context.Context {
				return nil
			},
		},
		{
			name: "missing provider in context",
			build: func() context.Context {
				return context.WithValue(context.Background(), models.TokenCtxKey, "tok")
			},
		},
		{
			name: "untyped nil provider in context",
			build: func() context.Context {
				ctx := context.WithValue(context.Background(), models.TokenCtxKey, "tok")
				return context.WithValue(ctx, models.ProviderCtxKey, nil)
			},
		},
		{
			name: "typed nil provider in context",
			build: func() context.Context {
				ctx := context.WithValue(context.Background(), models.TokenCtxKey, "tok")
				return context.WithValue(ctx, models.ProviderCtxKey, models.Provider(typedNilProvider))
			},
		},
	}

	action := &DefaultConnectAction{}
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
				if got := meshkiterrors.GetCode(err); got != models.ErrPersistConnectionCode {
					t.Fatalf("expected error code %q, got %q (err=%v)", models.ErrPersistConnectionCode, got, err)
				}
				if ev == nil {
					t.Fatalf("expected non-nil error event")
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

func TestDefaultConnectAction_NilCredentialFromProviderReturnsError(t *testing.T) {
	provider := &defaultConnectStubProvider{
		saveCredentialFn: func(string, *models.Credential) (*models.Credential, error) {
			return nil, nil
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

	action := &DefaultConnectAction{}
	nextEvent, ev, err := action.Execute(ctx, nil, payload)
	if err == nil {
		t.Fatalf("expected error when SaveUserCredential returns nil credential, got nil")
	}
	if nextEvent != NoOp {
		t.Fatalf("expected next event %q, got %q", NoOp, nextEvent)
	}
	if got := meshkiterrors.GetCode(err); got != models.ErrPersistCredentialCode {
		t.Fatalf("expected error code %q, got %q (err=%v)", models.ErrPersistCredentialCode, got, err)
	}
	if ev == nil || ev.Severity != events.Error {
		t.Fatalf("expected error-severity event, got %+v", ev)
	}
	if provider.saveConnectionCalls != 0 {
		t.Fatalf("expected SaveConnection not to be called when credential is nil, got %d calls", provider.saveConnectionCalls)
	}
}

func TestDefaultConnectAction_PersistsCredentialAndConnection(t *testing.T) {
	t.Run("creates new credential and links its ID on connection", func(t *testing.T) {
		credID := core.Uuid(uuid.Must(uuid.NewV4()))
		connID := core.Uuid(uuid.Must(uuid.NewV4()))
		provider := &defaultConnectStubProvider{
			saveCredentialFn: func(_ string, credential *models.Credential) (*models.Credential, error) {
				if credential.Type != "prometheus" || credential.Name != "prom-cred" {
					t.Fatalf("unexpected credential payload: %+v", credential)
				}
				return &models.Credential{ID: credID}, nil
			},
		}

		ctx := context.WithValue(context.Background(), models.ProviderCtxKey, models.Provider(provider))
		ctx = context.WithValue(ctx, models.TokenCtxKey, "tok")

		payload := connections.ConnectionPayload{
			ID:               connID,
			Name:             "prom-conn",
			Kind:             "prometheus",
			Type:             "observability",
			CredentialSecret: map[string]interface{}{"name": "prom-cred"},
		}

		nextEvent, ev, err := (&DefaultConnectAction{}).Execute(ctx, nil, payload)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if nextEvent != NoOp || ev != nil {
			t.Fatalf("expected (NoOp, nil), got (%q, %+v)", nextEvent, ev)
		}
		if provider.saveCredentialCalls != 1 || provider.saveConnectionCalls != 1 {
			t.Fatalf("expected 1 credential save and 1 connection save, got %d and %d", provider.saveCredentialCalls, provider.saveConnectionCalls)
		}
		if provider.savedConnectionArg == nil || provider.savedConnectionArg.CredentialID == nil || *provider.savedConnectionArg.CredentialID != credID {
			t.Fatalf("expected saved connection CredentialID %s, got %+v", credID, provider.savedConnectionArg)
		}
		if provider.savedConnectionArg.Status != connections.CONNECTED {
			t.Fatalf("expected saved connection status %q, got %q", connections.CONNECTED, provider.savedConnectionArg.Status)
		}
	})

	t.Run("reuses existing credential ID without saving a duplicate credential", func(t *testing.T) {
		existingID := uuid.Must(uuid.NewV4())
		provider := &defaultConnectStubProvider{}
		ctx := context.WithValue(context.Background(), models.ProviderCtxKey, models.Provider(provider))
		ctx = context.WithValue(ctx, models.TokenCtxKey, "tok")

		payload := connections.ConnectionPayload{
			Name:             "graf-conn",
			Kind:             "grafana",
			Type:             "observability",
			CredentialSecret: map[string]interface{}{"id": existingID.String()},
		}

		nextEvent, ev, err := (&DefaultConnectAction{}).Execute(ctx, nil, payload)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if nextEvent != NoOp || ev != nil {
			t.Fatalf("expected (NoOp, nil), got (%q, %+v)", nextEvent, ev)
		}
		if provider.saveCredentialCalls != 0 {
			t.Fatalf("expected 0 SaveUserCredential calls, got %d", provider.saveCredentialCalls)
		}
		if provider.saveConnectionCalls != 1 || provider.savedConnectionArg.CredentialID == nil || *provider.savedConnectionArg.CredentialID != core.Uuid(existingID) {
			t.Fatalf("expected saved connection CredentialID %s, got %+v", existingID, provider.savedConnectionArg)
		}
	})
}
