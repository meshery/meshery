package machines

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/errors"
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

// nilCredentialProvider answers a credential read with neither a credential
// nor an error.
type nilCredentialProvider struct{ models.Provider }

func (nilCredentialProvider) GetCredentialByID(string, core.Uuid) (*models.Credential, int, error) {
	return nil, 0, nil
}

// A provider that returns no credential for a linked credential ID, and no
// error, must not let the check run without it.
func TestLinkedSecretRejectsALinkedCredentialThatComesBackEmpty(t *testing.T) {
	credentialID := core.Uuid(uuid.Must(uuid.NewV4()))
	connection := &connections.Connection{ID: core.Uuid(uuid.Must(uuid.NewV4())), CredentialID: &credentialID}

	secret, err := LinkedSecret(nilCredentialProvider{}, "", connection)
	if err == nil {
		t.Fatalf("LinkedSecret() = %v, nil; want ErrReadStoredConnection", secret)
	}
	if got := errors.GetCode(err); got != ErrReadStoredConnectionCode {
		t.Fatalf("error code = %q, want %q", got, ErrReadStoredConnectionCode)
	}
}
