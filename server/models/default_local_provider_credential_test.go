package models

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	serverutils "github.com/meshery/meshery/server/helpers/utils"
	"github.com/meshery/meshkit/errors"
	"github.com/meshery/schemas/models/core"
)

func saveTestCredential(t *testing.T, provider *DefaultLocalProvider, userID uuid.UUID, name string) *Credential {
	t.Helper()
	cred, err := provider.SaveUserCredential("", &Credential{
		Name:   name,
		Type:   "token",
		UserId: userID,
		Secret: core.Map{"token": "old"},
	})
	if err != nil {
		t.Fatalf("save credential: %v", err)
	}
	return cred
}

func credentialDeletedAt(t *testing.T, provider *DefaultLocalProvider, id uuid.UUID) core.NullTime {
	t.Helper()
	var stored Credential
	if err := provider.GetGenericPersister().Where("id = ?", id).First(&stored).Error; err != nil {
		t.Fatalf("read credential %s: %v", id, err)
	}
	return stored.DeletedAt
}

func TestLocalUpdateUserCredential(t *testing.T) {
	userID := uuid.Must(uuid.NewV4())

	t.Run("updates a live credential", func(t *testing.T) {
		provider := newTestProviderWithCredentialDB(t)
		cred := saveTestCredential(t, provider, userID, "before")

		got, err := provider.UpdateUserCredential(nil, &Credential{ID: cred.ID, UserId: userID, Name: "after"})
		if err != nil {
			t.Fatalf("update: %v", err)
		}
		if got.Name != "after" {
			t.Errorf("name = %q, want %q", got.Name, "after")
		}
		if got.Secret["token"] != "old" {
			t.Errorf("secret[token] = %v, want %q", got.Secret["token"], "old")
		}
	})

	t.Run("preserves omitted nested secret keys on partial update", func(t *testing.T) {
		provider := newTestProviderWithCredentialDB(t)
		cred, err := provider.SaveUserCredential("", &Credential{
			Name:   "k8s-cred",
			Type:   "kubernetes",
			UserId: userID,
			Secret: core.Map{
				"clusterName": "prod",
				"auth": map[string]interface{}{
					"clusterUserName": "admin",
					"clusterToken":    "keep-me",
				},
			},
		})
		if err != nil {
			t.Fatalf("save credential: %v", err)
		}

		got, err := provider.UpdateUserCredential(nil, &Credential{
			ID:     cred.ID,
			UserId: userID,
			Name:   "k8s-cred-renamed",
			Type:   "kubernetes",
			Secret: core.Map{
				"clusterName": "prod-2",
				"auth": map[string]interface{}{
					"clusterUserName": "ops",
				},
			},
		})
		if err != nil {
			t.Fatalf("update: %v", err)
		}
		auth, _ := got.Secret["auth"].(map[string]interface{})
		if auth["clusterToken"] != "keep-me" || auth["clusterUserName"] != "ops" {
			t.Errorf("unexpected merged auth secret: %#v", got.Secret)
		}
	})

	t.Run("replaces stale secret keys when credential type changes", func(t *testing.T) {
		provider := newTestProviderWithCredentialDB(t)
		cred := saveTestCredential(t, provider, userID, "prom")

		got, err := provider.UpdateUserCredential(nil, &Credential{
			ID:     cred.ID,
			UserId: userID,
			Name:   "grafana",
			Type:   "grafana",
			Secret: core.Map{},
		})
		if err != nil {
			t.Fatalf("update: %v", err)
		}
		if _, exists := got.Secret["token"]; exists {
			t.Errorf("expected old secret key to be cleared on type change, got %#v", got.Secret)
		}
	})

	t.Run("preserves API key when partially updating a legacy-wrapped credential with canonical fields", func(t *testing.T) {
		provider := newTestProviderWithCredentialDB(t)
		cred, err := provider.SaveUserCredential("", &Credential{
			Name:   "legacy-grafana",
			Type:   "grafana",
			UserId: userID,
			Secret: core.Map{
				"credentialName": "legacy-grafana",
				"secret": map[string]interface{}{
					"grafanaURL":    "https://old.grafana.example",
					"grafanaAPIKey": "keep-api-key",
				},
			},
		})
		if err != nil {
			t.Fatalf("save credential: %v", err)
		}

		got, err := provider.UpdateUserCredential(nil, &Credential{
			ID:     cred.ID,
			UserId: userID,
			Name:   "legacy-grafana-renamed",
			Type:   "grafana",
			Secret: core.Map{
				"grafanaURL": "https://new.grafana.example",
			},
		})
		if err != nil {
			t.Fatalf("update: %v", err)
		}
		if got.Secret["grafanaURL"] != "https://new.grafana.example" {
			t.Errorf("grafanaURL = %v, want %q", got.Secret["grafanaURL"], "https://new.grafana.example")
		}
		if auth := CredentialAuthSecret(got.Secret); auth != "keep-api-key" {
			t.Errorf("CredentialAuthSecret() = %q, want %q (merged=%#v)", auth, "keep-api-key", got.Secret)
		}
	})

	t.Run("migrates legacy string auth when partially updating a credential", func(t *testing.T) {
		provider := newTestProviderWithCredentialDB(t)
		cred, err := provider.SaveUserCredential("", &Credential{
			Name:   "legacy-grafana",
			Type:   "grafana",
			UserId: userID,
			Secret: core.Map{
				"credentialName": "legacy-grafana",
				"secret":         "old-api-key",
			},
		})
		if err != nil {
			t.Fatalf("save credential: %v", err)
		}

		got, err := provider.UpdateUserCredential(nil, &Credential{
			ID:     cred.ID,
			UserId: userID,
			Name:   "legacy-grafana",
			Type:   "grafana",
			Secret: core.Map{
				"grafanaURL": "https://new.grafana.example",
			},
		})
		if err != nil {
			t.Fatalf("update: %v", err)
		}

		if got.Secret["grafanaAPIKey"] != "old-api-key" {
			t.Errorf("grafanaAPIKey = %v, want %q (secret=%#v)", got.Secret["grafanaAPIKey"], "old-api-key", got.Secret)
		}
		if _, exists := got.Secret["secret"]; exists {
			t.Errorf("legacy secret wrapper was retained: %#v", got.Secret)
		}
		if _, exists := got.Secret["credentialName"]; exists {
			t.Errorf("legacy credentialName wrapper was retained: %#v", got.Secret)
		}

		var stored Credential
		if err := provider.GetGenericPersister().Where("id = ?", cred.ID).First(&stored).Error; err != nil {
			t.Fatalf("read persisted credential: %v", err)
		}
		if stored.Secret["grafanaAPIKey"] != "old-api-key" {
			t.Errorf("persisted grafanaAPIKey = %v, want %q (secret=%#v)", stored.Secret["grafanaAPIKey"], "old-api-key", stored.Secret)
		}
	})

	t.Run("preserves non-grafana legacy string secret on partial update", func(t *testing.T) {
		provider := newTestProviderWithCredentialDB(t)
		cred, err := provider.SaveUserCredential("", &Credential{
			Name:   "legacy-prom",
			Type:   "prometheus",
			UserId: userID,
			Secret: core.Map{
				"credentialName": "legacy-prom",
				"secret":         "user:pass",
			},
		})
		if err != nil {
			t.Fatalf("save credential: %v", err)
		}

		got, err := provider.UpdateUserCredential(nil, &Credential{
			ID:     cred.ID,
			UserId: userID,
			Name:   "legacy-prom-renamed",
			Type:   "prometheus",
			Secret: core.Map{},
		})
		if err != nil {
			t.Fatalf("update: %v", err)
		}

		if _, exists := got.Secret["grafanaAPIKey"]; exists {
			t.Errorf("unexpected grafanaAPIKey on prometheus credential: %#v", got.Secret)
		}
		if got.Secret["secret"] != "user:pass" {
			t.Errorf("secret = %v, want %q (secret=%#v)", got.Secret["secret"], "user:pass", got.Secret)
		}

		var stored Credential
		if err := provider.GetGenericPersister().Where("id = ?", cred.ID).First(&stored).Error; err != nil {
			t.Fatalf("read persisted credential: %v", err)
		}
		if _, exists := stored.Secret["grafanaAPIKey"]; exists {
			t.Errorf("persisted unexpected grafanaAPIKey on prometheus credential: %#v", stored.Secret)
		}
		if stored.Secret["secret"] != "user:pass" {
			t.Errorf("persisted secret = %v, want %q (secret=%#v)", stored.Secret["secret"], "user:pass", stored.Secret)
		}
	})

	t.Run("clears empty legacy wrapper in DB when updating with empty secret", func(t *testing.T) {
		for _, tc := range []struct {
			name     string
			secret   core.Map
			incoming core.Map
		}{
			{
				name: "empty legacy string wrapper",
				secret: core.Map{
					"credentialName": "legacy-grafana",
					"secret":         "",
				},
				incoming: core.Map{},
			},
			{
				name: "empty legacy string wrapper with empty incoming secret",
				secret: core.Map{
					"credentialName": "legacy-grafana",
					"secret":         "",
				},
				incoming: core.Map{
					"secret": "",
				},
			},
			{
				name: "empty legacy string wrapper with null incoming secret",
				secret: core.Map{
					"credentialName": "legacy-grafana",
					"secret":         "",
				},
				incoming: core.Map{
					"secret": nil,
				},
			},
			{
				name: "empty legacy nested wrapper",
				secret: core.Map{
					"credentialName": "legacy-grafana",
					"secret":         map[string]interface{}{},
				},
				incoming: core.Map{},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				provider := newTestProviderWithCredentialDB(t)
				cred, err := provider.SaveUserCredential("", &Credential{
					Name:   "legacy-grafana",
					Type:   "grafana",
					UserId: userID,
					Secret: tc.secret,
				})
				if err != nil {
					t.Fatalf("save credential: %v", err)
				}

				got, err := provider.UpdateUserCredential(nil, &Credential{
					ID:     cred.ID,
					UserId: userID,
					Name:   "legacy-grafana-renamed",
					Type:   "grafana",
					Secret: tc.incoming,
				})
				if err != nil {
					t.Fatalf("update: %v", err)
				}
				if got.Name != "legacy-grafana-renamed" {
					t.Errorf("name = %q, want %q", got.Name, "legacy-grafana-renamed")
				}
				if len(got.Secret) != 0 {
					t.Errorf("returned secret = %#v, want empty map", got.Secret)
				}

				var stored Credential
				if err := provider.GetGenericPersister().Where("id = ?", cred.ID).First(&stored).Error; err != nil {
					t.Fatalf("read persisted credential: %v", err)
				}
				if len(stored.Secret) != 0 {
					t.Errorf("persisted secret = %#v, want empty map", stored.Secret)
				}
			})
		}
	})

	t.Run("unknown id is not found", func(t *testing.T) {
		provider := newTestProviderWithCredentialDB(t)

		_, err := provider.UpdateUserCredential(nil, &Credential{ID: uuid.Must(uuid.NewV4()), UserId: userID, Name: "x"})
		if errors.GetCode(err) != ErrResultNotFoundCode {
			t.Fatalf("err = %v, want code %s", err, ErrResultNotFoundCode)
		}
	})

	t.Run("deleted credential is not found and stays unchanged", func(t *testing.T) {
		provider := newTestProviderWithCredentialDB(t)
		cred := saveTestCredential(t, provider, userID, "before")
		req := httptest.NewRequest(http.MethodDelete, "/api/integrations/credentials", nil)
		req = req.WithContext(context.WithValue(req.Context(), UserCtxKey, &User{ID: userID}))
		if _, err := provider.DeleteUserCredential(req, cred.ID); err != nil {
			t.Fatalf("delete: %v", err)
		}

		got, err := provider.UpdateUserCredential(nil, &Credential{ID: cred.ID, UserId: userID, Name: "after"})
		if errors.GetCode(err) != ErrResultNotFoundCode {
			t.Fatalf("err = %v (credential %+v), want code %s", err, got, ErrResultNotFoundCode)
		}
		var stored Credential
		if err := provider.GetGenericPersister().Where("id = ?", cred.ID).First(&stored).Error; err != nil {
			t.Fatalf("read back: %v", err)
		}
		if stored.Name != "before" {
			t.Errorf("deleted credential was renamed to %q", stored.Name)
		}
	})

	t.Run("another user's credential is not found", func(t *testing.T) {
		provider := newTestProviderWithCredentialDB(t)
		cred := saveTestCredential(t, provider, userID, "before")

		_, err := provider.UpdateUserCredential(nil, &Credential{ID: cred.ID, UserId: uuid.Must(uuid.NewV4()), Name: "after"})
		if errors.GetCode(err) != ErrResultNotFoundCode {
			t.Fatalf("err = %v, want code %s", err, ErrResultNotFoundCode)
		}
	})
}

func TestLocalDeleteUserCredential(t *testing.T) {
	userID := uuid.Must(uuid.NewV4())

	t.Run("deletes a live credential", func(t *testing.T) {
		provider := newTestProviderWithCredentialDB(t)
		cred := saveTestCredential(t, provider, userID, "c")

		req := httptest.NewRequest(http.MethodDelete, "/api/integrations/credentials", nil)
		req = req.WithContext(context.WithValue(req.Context(), UserCtxKey, &User{ID: userID}))

		if _, err := provider.DeleteUserCredential(req, cred.ID); err != nil {
			t.Fatalf("delete: %v", err)
		}
		if !credentialDeletedAt(t, provider, cred.ID).Valid {
			t.Fatal("deleted_at was not set")
		}
	})

	t.Run("unknown id is not found", func(t *testing.T) {
		provider := newTestProviderWithCredentialDB(t)

		req := httptest.NewRequest(http.MethodDelete, "/api/integrations/credentials", nil)
		req = req.WithContext(context.WithValue(req.Context(), UserCtxKey, &User{ID: userID}))

		_, err := provider.DeleteUserCredential(req, uuid.Must(uuid.NewV4()))
		if errors.GetCode(err) != ErrResultNotFoundCode {
			t.Fatalf("err = %v, want code %s", err, ErrResultNotFoundCode)
		}
	})

	t.Run("another user's credential is not deleted", func(t *testing.T) {
		provider := newTestProviderWithCredentialDB(t)
		cred := saveTestCredential(t, provider, userID, "c")

		otherUser := &User{ID: uuid.Must(uuid.NewV4())}
		req := httptest.NewRequest(http.MethodDelete, "/api/integrations/credentials", nil)
		req = req.WithContext(context.WithValue(req.Context(), UserCtxKey, otherUser))

		_, err := provider.DeleteUserCredential(req, cred.ID)
		if errors.GetCode(err) != ErrResultNotFoundCode {
			t.Fatalf("err = %v, want code %s", err, ErrResultNotFoundCode)
		}
		if credentialDeletedAt(t, provider, cred.ID).Valid {
			t.Fatal("deleted_at was unexpectedly set for another user's credential")
		}
	})

	t.Run("fails closed when request or user is missing", func(t *testing.T) {
		provider := newTestProviderWithCredentialDB(t)
		cred := saveTestCredential(t, provider, userID, "c")

		// Nil request
		if _, err := provider.DeleteUserCredential(nil, cred.ID); errors.GetCode(err) != ErrResultNotFoundCode {
			t.Fatalf("err = %v, want code %s on nil req", err, ErrResultNotFoundCode)
		}
		// Request without UserCtxKey
		emptyReq := httptest.NewRequest(http.MethodDelete, "/api/integrations/credentials", nil)
		if _, err := provider.DeleteUserCredential(emptyReq, cred.ID); errors.GetCode(err) != ErrResultNotFoundCode {
			t.Fatalf("err = %v, want code %s on unauthenticated req", err, ErrResultNotFoundCode)
		}
		// Request with nil user
		nilUserReq := httptest.NewRequest(http.MethodDelete, "/api/integrations/credentials", nil)
		nilUserReq = nilUserReq.WithContext(context.WithValue(nilUserReq.Context(), UserCtxKey, (*User)(nil)))
		if _, err := provider.DeleteUserCredential(nilUserReq, cred.ID); errors.GetCode(err) != ErrResultNotFoundCode {
			t.Fatalf("err = %v, want code %s on nil user", err, ErrResultNotFoundCode)
		}
		// Request with uuid.Nil user
		zeroUserReq := httptest.NewRequest(http.MethodDelete, "/api/integrations/credentials", nil)
		zeroUserReq = zeroUserReq.WithContext(context.WithValue(zeroUserReq.Context(), UserCtxKey, &User{ID: uuid.Nil}))
		if _, err := provider.DeleteUserCredential(zeroUserReq, cred.ID); errors.GetCode(err) != ErrResultNotFoundCode {
			t.Fatalf("err = %v, want code %s on zero user ID", err, ErrResultNotFoundCode)
		}
		// Live credential was not deleted
		if credentialDeletedAt(t, provider, cred.ID).Valid {
			t.Fatal("deleted_at was unexpectedly set for unauthenticated delete attempt")
		}
	})

	t.Run("second delete is not found and keeps the first deleted_at", func(t *testing.T) {
		provider := newTestProviderWithCredentialDB(t)
		cred := saveTestCredential(t, provider, userID, "c")
		req := httptest.NewRequest(http.MethodDelete, "/api/integrations/credentials", nil)
		req = req.WithContext(context.WithValue(req.Context(), UserCtxKey, &User{ID: userID}))

		if _, err := provider.DeleteUserCredential(req, cred.ID); err != nil {
			t.Fatalf("first delete: %v", err)
		}
		first := credentialDeletedAt(t, provider, cred.ID)

		time.Sleep(10 * time.Millisecond)
		_, err := provider.DeleteUserCredential(req, cred.ID)
		if errors.GetCode(err) != ErrResultNotFoundCode {
			t.Fatalf("err = %v, want code %s", err, ErrResultNotFoundCode)
		}
		if second := credentialDeletedAt(t, provider, cred.ID); !second.Time.Equal(first.Time) {
			t.Errorf("deleted_at moved from %v to %v", first.Time, second.Time)
		}
	})
}

func TestLocalCredentialAtRestEncryption(t *testing.T) {
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 7)
	}
	encodedKey := base64.StdEncoding.EncodeToString(key)

	rawSecretFromDB := func(t *testing.T, provider *DefaultLocalProvider, id uuid.UUID) core.Map {
		t.Helper()
		var stored Credential
		if err := provider.GetGenericPersister().Where("id = ?", id).First(&stored).Error; err != nil {
			t.Fatalf("read raw credential %s: %v", id, err)
		}
		return stored.Secret
	}

	t.Run("save, get, list, update, and clear encrypt in DB and decrypt on read", func(t *testing.T) {
		t.Setenv(serverutils.EnvDatastoreEncryptionKey, encodedKey)
		t.Setenv(serverutils.EnvDatastoreEncryptionKeyFile, "")

		provider := newTestProviderWithCredentialDB(t)
		userID := uuid.Must(uuid.NewV4())
		inputSecret := core.Map{"grafanaAPIKey": "glsa_initial_secret", "extra": "keep"}
		cred, err := provider.SaveUserCredential("", &Credential{
			Name:   "grafana",
			Type:   "grafana",
			UserId: userID,
			Secret: inputSecret,
		})
		if err != nil {
			t.Fatalf("SaveUserCredential: %v", err)
		}
		if cred.Secret["grafanaAPIKey"] != "glsa_initial_secret" {
			t.Fatalf("expected returned credential secret to remain plaintext, got %#v", cred.Secret)
		}
		if inputSecret["grafanaAPIKey"] != "glsa_initial_secret" {
			t.Fatalf("caller input secret map was mutated: %#v", inputSecret)
		}

		stored := rawSecretFromDB(t, provider, cred.ID)
		if _, hasPlain := stored["grafanaAPIKey"]; hasPlain || len(stored) != 1 {
			t.Fatalf("expected encrypted envelope in DB, got %#v", stored)
		}
		if encVal, ok := stored["__enc_v1"].(string); !ok || !serverutils.IsEncryptedValue(encVal) {
			t.Fatalf("expected valid enc:v1 envelope in DB, got %#v", stored)
		}

		byID, status, err := provider.GetCredentialByID("", cred.ID)
		if err != nil || status != http.StatusOK {
			t.Fatalf("GetCredentialByID: (%d, %v)", status, err)
		}
		if byID.Secret["grafanaAPIKey"] != "glsa_initial_secret" {
			t.Fatalf("GetCredentialByID secret = %#v", byID.Secret)
		}

		page, err := provider.GetUserCredentials(nil, userID.String(), 0, 10, "", "")
		if err != nil {
			t.Fatalf("GetUserCredentials: %v", err)
		}
		if len(page.Credentials) != 1 || page.Credentials[0].Secret["grafanaAPIKey"] != "glsa_initial_secret" {
			t.Fatalf("GetUserCredentials secret = %#v", page.Credentials)
		}

		// Same-type update must merge against decrypted existing secret and re-encrypt.
		updated, err := provider.UpdateUserCredential(nil, &Credential{
			ID:     cred.ID,
			UserId: userID,
			Type:   "grafana",
			Secret: core.Map{"grafanaAPIKey": "glsa_rotated"},
		})
		if err != nil {
			t.Fatalf("UpdateUserCredential same-type: %v", err)
		}
		if updated.Secret["grafanaAPIKey"] != "glsa_rotated" {
			t.Fatalf("updated secret = %#v", updated.Secret)
		}
		storedAfterUpdate := rawSecretFromDB(t, provider, cred.ID)
		if _, hasPlain := storedAfterUpdate["grafanaAPIKey"]; hasPlain || len(storedAfterUpdate) != 1 {
			t.Fatalf("expected encrypted envelope in DB after update, got %#v", storedAfterUpdate)
		}

		// Type-change update with explicit empty secret must clear stored keys.
		cleared, err := provider.UpdateUserCredential(nil, &Credential{
			ID:     cred.ID,
			UserId: userID,
			Type:   "prometheus",
			Secret: core.Map{},
		})
		if err != nil {
			t.Fatalf("UpdateUserCredential clear: %v", err)
		}
		if len(cleared.Secret) != 0 {
			t.Fatalf("expected cleared secret, got %#v", cleared.Secret)
		}
		if storedCleared := rawSecretFromDB(t, provider, cred.ID); len(storedCleared) != 0 {
			t.Fatalf("expected empty secret in DB after clear, got %#v", storedCleared)
		}
	})

	t.Run("backward compatibility with plaintext rows and failure without key", func(t *testing.T) {
		t.Setenv(serverutils.EnvDatastoreEncryptionKey, "")
		t.Setenv(serverutils.EnvDatastoreEncryptionKeyFile, "")

		provider := newTestProviderWithCredentialDB(t)
		userID := uuid.Must(uuid.NewV4())
		legacy, err := provider.SaveUserCredential("", &Credential{
			Name:   "legacy-plain",
			Type:   "token",
			UserId: userID,
			Secret: core.Map{"token": "legacy-secret"},
		})
		if err != nil {
			t.Fatalf("SaveUserCredential legacy: %v", err)
		}

		// Enable encryption: legacy plaintext row is still readable and upgrades on update.
		t.Setenv(serverutils.EnvDatastoreEncryptionKey, encodedKey)
		got, _, err := provider.GetCredentialByID("", legacy.ID)
		if err != nil || got.Secret["token"] != "legacy-secret" {
			t.Fatalf("expected legacy plaintext read to succeed, got (%#v, %v)", got, err)
		}
		if _, err := provider.UpdateUserCredential(nil, &Credential{
			ID:     legacy.ID,
			UserId: userID,
			Name:   "legacy-upgraded",
		}); err != nil {
			t.Fatalf("UpdateUserCredential legacy upgrade: %v", err)
		}
		stored := rawSecretFromDB(t, provider, legacy.ID)
		if _, hasPlain := stored["token"]; hasPlain || len(stored) != 1 {
			t.Fatalf("expected legacy row to be encrypted after update, got %#v", stored)
		}

		// Removing key must fail both GetCredentialByID and GetUserCredentials.
		t.Setenv(serverutils.EnvDatastoreEncryptionKey, "")
		credMeta, status, err := provider.GetCredentialByID("", legacy.ID)
		if err == nil || status != http.StatusInternalServerError {
			t.Fatalf("expected 500 decryption error without key, got (%d, %v)", status, err)
		}
		if credMeta == nil || credMeta.UserId != userID || credMeta.Secret != nil {
			t.Fatalf("expected metadata with nil secret on decryption error, got %#v", credMeta)
		}
		if _, err := provider.GetUserCredentials(nil, userID.String(), 0, 10, "", ""); err == nil {
			t.Fatal("expected GetUserCredentials error when encrypted row cannot be decrypted")
		}
	})

	t.Run("type change can clear encrypted secret without key", func(t *testing.T) {
		t.Setenv(serverutils.EnvDatastoreEncryptionKey, encodedKey)
		t.Setenv(serverutils.EnvDatastoreEncryptionKeyFile, "")

		provider := newTestProviderWithCredentialDB(t)
		userID := uuid.Must(uuid.NewV4())
		cred, err := provider.SaveUserCredential("", &Credential{
			Name:   "encrypted-credential",
			Type:   "grafana",
			UserId: userID,
			Secret: core.Map{"grafanaAPIKey": "glsa_secret"},
		})
		if err != nil {
			t.Fatalf("SaveUserCredential: %v", err)
		}

		t.Setenv(serverutils.EnvDatastoreEncryptionKey, "")
		cleared, err := provider.UpdateUserCredential(nil, &Credential{
			ID:     cred.ID,
			UserId: userID,
			Type:   "prometheus",
			Secret: core.Map{},
		})
		if err != nil {
			t.Fatalf("UpdateUserCredential type change without key: %v", err)
		}
		if len(cleared.Secret) != 0 {
			t.Fatalf("expected cleared secret, got %#v", cleared.Secret)
		}
		if stored := rawSecretFromDB(t, provider, cred.ID); len(stored) != 0 {
			t.Fatalf("expected empty secret in DB after clear, got %#v", stored)
		}
	})
}
