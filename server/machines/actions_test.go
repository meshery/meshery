package machines

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/schemas/models/core"
)

// connectActionContext returns a fresh SQLite database and a context that runs
// the connect action against the local provider on it.
func connectActionContext(t *testing.T) (*database.Handler, context.Context) {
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

// Running the connect action again for the same connection with a new secret,
// as the wizard does on a retry, must leave the connection linked to the new
// credential and carrying the new details. The test runs the real connect action against the
// local provider on a fresh SQLite database; no row is stored by hand.
func TestDefaultConnectActionRunAgainLinksTheNewCredential(t *testing.T) {
	db, ctx := connectActionContext(t)
	connectionID := core.Uuid(uuid.Must(uuid.NewV4()))
	register := func(secret, url string) {
		t.Helper()
		payload := connections.ConnectionPayload{
			ID:               connectionID,
			Kind:             "grafana",
			Type:             "telemetry",
			SubType:          "monitoring",
			Name:             "grafana",
			MetaData:         map[string]any{"url": url},
			CredentialSecret: map[string]any{"name": "grafana-key", "secret": secret},
		}
		if _, _, err := (&DefaultConnectAction{}).Execute(ctx, nil, payload); err != nil {
			t.Fatalf("connect action: %v", err)
		}
	}

	register("first-secret", "http://grafana-a:3000")
	register("second-secret", "http://grafana-b:3000")

	var credentials []models.Credential
	if err := db.Table("credentials").Order("created_at").Find(&credentials).Error; err != nil {
		t.Fatalf("list credentials: %v", err)
	}
	if len(credentials) != 2 {
		t.Fatalf("stored %d credentials, want 2", len(credentials))
	}
	var second *models.Credential
	for i := range credentials {
		if models.CredentialAuthSecret(credentials[i].Secret) == "second-secret" {
			second = &credentials[i]
		}
	}
	if second == nil {
		t.Fatalf("no stored credential holds the second secret: %+v", credentials)
	}

	stored := connections.Connection{}
	if err := db.First(&stored, "id = ?", connectionID).Error; err != nil {
		t.Fatalf("read connection: %v", err)
	}
	if stored.CredentialID == nil || *stored.CredentialID != second.ID {
		t.Fatalf("connection credential_id = %v, want the second credential %s", stored.CredentialID, second.ID)
	}
	if stored.Metadata["url"] != "http://grafana-b:3000" {
		t.Fatalf("connection url = %v, want http://grafana-b:3000", stored.Metadata["url"])
	}
}

// Auto-registration connects a known connection again without a secret.
func TestDefaultConnectActionRunAgainWithoutSecretKeepsTheCredential(t *testing.T) {
	for name, noSecret := range map[string]map[string]any{"nil": nil, "empty": {}} {
		t.Run(name, func(t *testing.T) {
			db, ctx := connectActionContext(t)
			connectionID := core.Uuid(uuid.Must(uuid.NewV4()))
			connect := func(secret map[string]any) {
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
				if _, _, err := (&DefaultConnectAction{}).Execute(ctx, nil, payload); err != nil {
					t.Fatalf("connect action: %v", err)
				}
			}

			connect(map[string]any{"name": "grafana-key", "secret": "first-secret"})
			connect(noSecret)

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
