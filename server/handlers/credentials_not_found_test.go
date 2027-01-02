package handlers

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/gorilla/mux"
	serverutils "github.com/meshery/meshery/server/helpers/utils"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/schemas/models/core"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// credentialErrProvider fails credential updates and deletes with err.
type credentialErrProvider struct {
	*models.DefaultLocalProvider
	err error
}

func (p *credentialErrProvider) UpdateUserCredential(_ *http.Request, _ *models.Credential) (*models.Credential, error) {
	return nil, p.err
}

func (p *credentialErrProvider) DeleteUserCredential(_ *http.Request, _ uuid.UUID) (*models.Credential, error) {
	return nil, p.err
}

func newCredentialErrProvider(err error) *credentialErrProvider {
	base := &models.DefaultLocalProvider{}
	base.Initialize()
	return &credentialErrProvider{DefaultLocalProvider: base, err: err}
}

var credentialErrCases = []struct {
	name     string
	err      error
	wantCode int
}{
	{"local provider not found", models.ErrResultNotFound(fmt.Errorf("credential not found")), http.StatusNotFound},
	{"remote provider 404", models.ErrFetch(fmt.Errorf("failed to update the credential"), "not found", http.StatusNotFound), http.StatusNotFound},
	{"other failure", fmt.Errorf("database is locked"), http.StatusInternalServerError},
}

func TestUpdateUserCredential_NotFoundIs404(t *testing.T) {
	for _, tc := range credentialErrCases {
		t.Run(tc.name, func(t *testing.T) {
			h := newTestHandler(t, map[string]models.Provider{}, "")
			body := `{"id":"abcdefab-abcd-abcd-abcd-abcdefabcdef","name":"renamed","type":"token"}`
			req := httptest.NewRequest(http.MethodPut, "/api/integrations/credentials", bytes.NewBufferString(body))
			rec := httptest.NewRecorder()

			h.UpdateUserCredential(rec, req, nil, &models.User{ID: uuid.Must(uuid.NewV4())}, newCredentialErrProvider(tc.err))

			if rec.Code != tc.wantCode {
				t.Fatalf("status = %d, want %d (body=%q)", rec.Code, tc.wantCode, rec.Body.String())
			}
		})
	}
}

func TestDeleteUserCredential_NotFoundIs404(t *testing.T) {
	for _, tc := range credentialErrCases {
		t.Run(tc.name, func(t *testing.T) {
			h := newTestHandler(t, map[string]models.Provider{}, "")
			req := httptest.NewRequest(http.MethodDelete, "/api/integrations/credentials?credentialId="+uuid.Must(uuid.NewV4()).String(), nil)
			rec := httptest.NewRecorder()

			h.DeleteUserCredential(rec, req, nil, &models.User{}, newCredentialErrProvider(tc.err))

			if rec.Code != tc.wantCode {
				t.Fatalf("status = %d, want %d (body=%q)", rec.Code, tc.wantCode, rec.Body.String())
			}
		})
	}
}

func TestGetUserCredentialByID_DecryptionFailureMasksNonOwnerAs404(t *testing.T) {
	t.Setenv(serverutils.EnvDatastoreEncryptionKey, "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=")
	t.Setenv(serverutils.EnvDatastoreEncryptionKeyFile, "")

	h := newTestHandler(t, map[string]models.Provider{}, "")
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&models.Credential{}); err != nil {
		t.Fatalf("automigrate: %v", err)
	}
	provider := &models.DefaultLocalProvider{
		GenericPersister: &database.Handler{DB: db},
	}

	ownerID := uuid.Must(uuid.NewV4())
	otherUserID := uuid.Must(uuid.NewV4())
	cred, err := provider.SaveUserCredential("", &models.Credential{
		Name:   "secret-cred",
		Type:   "token",
		UserId: ownerID,
		Secret: core.Map{"token": "s3cr3t"},
	})
	if err != nil {
		t.Fatalf("SaveUserCredential: %v", err)
	}

	// Remove key so decryption fails on GetCredentialByID.
	t.Setenv(serverutils.EnvDatastoreEncryptionKey, "")

	for _, tc := range []struct {
		name     string
		user     *models.User
		wantCode int
	}{
		{"nil user", nil, http.StatusNotFound},
		{"non-owner", &models.User{ID: otherUserID}, http.StatusNotFound},
		{"owner", &models.User{ID: ownerID}, http.StatusInternalServerError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, "/api/integrations/credentials/"+cred.ID.String(), nil)
			req = mux.SetURLVars(req, map[string]string{"credentialID": cred.ID.String()})

			h.GetUserCredentialByID(rec, req, nil, tc.user, provider)
			if rec.Code != tc.wantCode {
				t.Fatalf("status = %d, want %d (body=%q)", rec.Code, tc.wantCode, rec.Body.String())
			}
		})
	}

	foreignResponse := httptest.NewRecorder()
	foreignRequest := httptest.NewRequest(http.MethodGet, "/api/integrations/credentials/"+cred.ID.String(), nil)
	foreignRequest = mux.SetURLVars(foreignRequest, map[string]string{"credentialID": cred.ID.String()})
	h.GetUserCredentialByID(foreignResponse, foreignRequest, nil, &models.User{ID: otherUserID}, provider)

	if err := db.Delete(&models.Credential{}, "id = ?", cred.ID).Error; err != nil {
		t.Fatalf("delete credential for not-found comparison: %v", err)
	}
	missingResponse := httptest.NewRecorder()
	missingRequest := httptest.NewRequest(http.MethodGet, "/api/integrations/credentials/"+cred.ID.String(), nil)
	missingRequest = mux.SetURLVars(missingRequest, map[string]string{"credentialID": cred.ID.String()})
	h.GetUserCredentialByID(missingResponse, missingRequest, nil, &models.User{ID: otherUserID}, provider)

	if foreignResponse.Code != http.StatusNotFound || missingResponse.Code != http.StatusNotFound {
		t.Fatalf("foreign/missing status codes = (%d, %d), want (404, 404)", foreignResponse.Code, missingResponse.Code)
	}
	if foreignResponse.Body.String() != missingResponse.Body.String() {
		t.Errorf("foreign credential response %q differs from missing credential response %q", foreignResponse.Body.String(), missingResponse.Body.String())
	}
}
