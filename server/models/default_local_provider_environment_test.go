package models

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshkit/database"
	mkerrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/schemas/models/core"
	"github.com/meshery/schemas/models/v1beta3/environment"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func newTestLocalProviderWithEnvironmentDB(t *testing.T) *DefaultLocalProvider {
	t.Helper()

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}

	dbHandler := &database.Handler{DB: db}
	if err := AutoMigrateSystemTables(dbHandler); err != nil {
		t.Fatalf("failed to auto-migrate system tables: %v", err)
	}

	envPersister := &EnvironmentPersister{DB: dbHandler}
	return &DefaultLocalProvider{
		GenericPersister:     dbHandler,
		EnvironmentPersister: envPersister,
	}
}

// TestDefaultLocalProvider_SaveEnvironmentDefaultsToUserPurpose tests that
// SaveEnvironment always creates environments with Purpose "user" and that
// IsAdministrative() evaluates to false.
func TestDefaultLocalProvider_SaveEnvironmentDefaultsToUserPurpose(t *testing.T) {
	provider := newTestLocalProviderWithEnvironmentDB(t)

	orgID := uuid.Must(uuid.NewV4())
	payload := &environment.EnvironmentPayload{
		Name:        "dev-env",
		Description: "test environment description",
		OrgID:       orgID,
	}

	data, err := provider.SaveEnvironment(nil, payload, "", false)
	if err != nil {
		t.Fatalf("SaveEnvironment failed: %v", err)
	}

	var saved environment.Environment
	if err := json.Unmarshal(data, &saved); err != nil {
		t.Fatalf("unmarshal saved environment: %v", err)
	}

	if saved.Purpose != environment.EnvironmentPurposeUser {
		t.Fatalf("expected Purpose to be %q, got %q", environment.EnvironmentPurposeUser, saved.Purpose)
	}
	if saved.IsAdministrative() {
		t.Fatal("expected IsAdministrative() to be false for saved environment")
	}
	if got := saved.EffectivePurpose(); got != environment.EnvironmentPurposeUser {
		t.Fatalf("expected EffectivePurpose() to be %q, got %q", environment.EnvironmentPurposeUser, got)
	}
}

// TestDefaultLocalProvider_UpdateEnvironmentPreservesPurpose asserts that
// UpdateEnvironment carries forward the stored Purpose value rather than overwriting
// it with a zero value.
func TestDefaultLocalProvider_UpdateEnvironmentPreservesPurpose(t *testing.T) {
	provider := newTestLocalProviderWithEnvironmentDB(t)

	orgID := uuid.Must(uuid.NewV4())

	// 1. Create an administrative environment directly (simulating provisioning by platform / remote provider)
	adminID := uuid.Must(uuid.NewV4())
	adminEnv := &environment.Environment{
		ID:             adminID,
		Name:           "admin-env",
		OrganizationID: core.Uuid(orgID),
		Purpose:        environment.EnvironmentPurposeAdministrative,
		CreatedAt:      time.Now().Add(-1 * time.Hour),
		UpdatedAt:      time.Now().Add(-1 * time.Hour),
	}
	if err := provider.EnvironmentPersister.DB.Create(adminEnv).Error; err != nil {
		t.Fatalf("seed admin environment: %v", err)
	}

	// Update the administrative environment via UpdateEnvironment
	updatePayload := &environment.EnvironmentPayload{
		Name:        "renamed-admin-env",
		Description: "updated description",
		OrgID:       orgID,
	}

	updated, err := provider.UpdateEnvironment(nil, updatePayload, adminID.String())
	if err != nil {
		t.Fatalf("UpdateEnvironment failed: %v", err)
	}

	if updated.Purpose != environment.EnvironmentPurposeAdministrative {
		t.Fatalf("UpdateEnvironment overwrote Purpose! got %q, want %q", updated.Purpose, environment.EnvironmentPurposeAdministrative)
	}
	if !updated.IsAdministrative() {
		t.Fatal("expected updated environment to remain administrative")
	}

	// Verify in database as well
	reloaded, err := provider.EnvironmentPersister.GetEnvironment(core.Uuid(adminID))
	if err != nil {
		t.Fatalf("GetEnvironment: %v", err)
	}
	if reloaded.Purpose != environment.EnvironmentPurposeAdministrative {
		t.Fatalf("database row Purpose was overwritten! got %q, want %q", reloaded.Purpose, environment.EnvironmentPurposeAdministrative)
	}
	if !reloaded.IsAdministrative() {
		t.Fatal("expected reloaded database row to remain administrative")
	}

	// 2. Test that updating an environment with empty Purpose preserves it as empty / user
	legacyID := uuid.Must(uuid.NewV4())
	legacyEnv := &environment.Environment{
		ID:             legacyID,
		Name:           "legacy-env",
		OrganizationID: core.Uuid(orgID),
		Purpose:        "",
		CreatedAt:      time.Now().Add(-2 * time.Hour),
		UpdatedAt:      time.Now().Add(-2 * time.Hour),
	}
	if err := provider.EnvironmentPersister.DB.Create(legacyEnv).Error; err != nil {
		t.Fatalf("seed legacy environment: %v", err)
	}

	legacyUpdated, err := provider.UpdateEnvironment(nil, updatePayload, legacyID.String())
	if err != nil {
		t.Fatalf("UpdateEnvironment for legacy env failed: %v", err)
	}
	if legacyUpdated.IsAdministrative() {
		t.Fatal("legacy environment must not become administrative on update")
	}
	if got := legacyUpdated.EffectivePurpose(); got != environment.EnvironmentPurposeUser {
		t.Fatalf("expected EffectivePurpose() %q, got %q", environment.EnvironmentPurposeUser, got)
	}
}

func TestDefaultLocalProvider_UpdateEnvironmentPartialPayloadKeepsStoredFields(t *testing.T) {
	provider := newTestLocalProviderWithEnvironmentDB(t)

	envID := uuid.Must(uuid.NewV4())
	orgID := uuid.Must(uuid.NewV4())
	metadata := core.Map{"team": "platform"}
	if err := provider.EnvironmentPersister.DB.Create(&environment.Environment{
		ID:             envID,
		Name:           "original",
		Description:    "original description",
		OrganizationID: core.Uuid(orgID),
		Metadata:       metadata,
		Purpose:        environment.EnvironmentPurposeUser,
		CreatedAt:      time.Now().Add(-time.Hour),
		UpdatedAt:      time.Now().Add(-time.Hour),
	}).Error; err != nil {
		t.Fatalf("seed environment: %v", err)
	}

	t.Run("payload that omits fields keeps the stored row", func(t *testing.T) {
		updated, err := provider.UpdateEnvironment(nil, &environment.EnvironmentPayload{}, envID.String())
		if err != nil {
			t.Fatalf("UpdateEnvironment failed: %v", err)
		}
		if updated.Name != "original" {
			t.Errorf("Name = %q, want %q", updated.Name, "original")
		}
		if updated.Description != "original description" {
			t.Errorf("Description = %q, want %q", updated.Description, "original description")
		}
		if updated.OrganizationID != core.Uuid(orgID) {
			t.Errorf("OrganizationID = %v, want %v", updated.OrganizationID, orgID)
		}
		if !reflect.DeepEqual(updated.Metadata, metadata) {
			t.Errorf("Metadata = %v, want %v", updated.Metadata, metadata)
		}

		reloaded, err := provider.EnvironmentPersister.GetEnvironment(core.Uuid(envID))
		if err != nil {
			t.Fatalf("GetEnvironment: %v", err)
		}
		if reloaded.Name != "original" || reloaded.OrganizationID != core.Uuid(orgID) || !reflect.DeepEqual(reloaded.Metadata, metadata) {
			t.Errorf("stored environment changed by partial update: %+v", reloaded)
		}
	})

	t.Run("payload fields that are set are applied", func(t *testing.T) {
		newOrgID := uuid.Must(uuid.NewV4())
		newMetadata := core.Map{"team": "network", "tier": "prod"}
		updated, err := provider.UpdateEnvironment(nil, &environment.EnvironmentPayload{
			Name:        "renamed",
			Description: "updated description",
			OrgID:       newOrgID,
			Metadata:    newMetadata,
		}, envID.String())
		if err != nil {
			t.Fatalf("UpdateEnvironment failed: %v", err)
		}
		if updated.Name != "renamed" {
			t.Errorf("Name = %q, want %q", updated.Name, "renamed")
		}
		if updated.OrganizationID != core.Uuid(newOrgID) {
			t.Errorf("OrganizationID = %v, want %v", updated.OrganizationID, newOrgID)
		}
		if !reflect.DeepEqual(updated.Metadata, newMetadata) {
			t.Errorf("Metadata = %v, want %v", updated.Metadata, newMetadata)
		}
		if updated.Description != "updated description" {
			t.Errorf("Description = %q, want %q", updated.Description, "updated description")
		}
	})

	t.Run("empty metadata map clears stored metadata", func(t *testing.T) {
		updated, err := provider.UpdateEnvironment(nil, &environment.EnvironmentPayload{
			Metadata: core.Map{},
		}, envID.String())
		if err != nil {
			t.Fatalf("UpdateEnvironment failed: %v", err)
		}
		if len(updated.Metadata) != 0 {
			t.Errorf("Metadata = %v, want empty map", updated.Metadata)
		}

		reloaded, err := provider.EnvironmentPersister.GetEnvironment(core.Uuid(envID))
		if err != nil {
			t.Fatalf("GetEnvironment: %v", err)
		}
		if len(reloaded.Metadata) != 0 {
			t.Errorf("stored Metadata = %v, want empty map", reloaded.Metadata)
		}
	})
}

func TestDefaultLocalProvider_UpdateEnvironmentNilPayloadReturnsError(t *testing.T) {
	provider := newTestLocalProviderWithEnvironmentDB(t)

	envID := uuid.Must(uuid.NewV4())
	if err := provider.EnvironmentPersister.DB.Create(&environment.Environment{
		ID:        envID,
		Name:      "original",
		CreatedAt: time.Now().Add(-time.Hour),
		UpdatedAt: time.Now().Add(-time.Hour),
	}).Error; err != nil {
		t.Fatalf("seed environment: %v", err)
	}

	if _, err := provider.UpdateEnvironment(nil, nil, envID.String()); err == nil {
		t.Fatal("expected UpdateEnvironment to reject a nil payload")
	}

	reloaded, err := provider.EnvironmentPersister.GetEnvironment(core.Uuid(envID))
	if err != nil {
		t.Fatalf("GetEnvironment: %v", err)
	}
	if reloaded.Name != "original" {
		t.Errorf("stored environment changed by rejected update: %+v", reloaded)
	}
}

func TestEnvironmentPersister_UpdateEnvironmentPartialPayloadKeepsStoredFields(t *testing.T) {
	provider := newTestLocalProviderWithEnvironmentDB(t)
	envID := uuid.Must(uuid.NewV4())
	orgID := uuid.Must(uuid.NewV4())
	metadata := core.Map{"team": "platform"}
	if err := provider.EnvironmentPersister.DB.Create(&environment.Environment{
		ID:             envID,
		Name:           "original",
		Description:    "original description",
		OrganizationID: core.Uuid(orgID),
		Metadata:       metadata,
		Purpose:        environment.EnvironmentPurposeUser,
		CreatedAt:      time.Now().Add(-time.Hour),
		UpdatedAt:      time.Now().Add(-time.Hour),
	}).Error; err != nil {
		t.Fatalf("seed environment: %v", err)
	}

	t.Run("empty payload preserves stored fields", func(t *testing.T) {
		updated, err := provider.EnvironmentPersister.UpdateEnvironment(core.Uuid(envID), &environment.EnvironmentPayload{})
		if err != nil {
			t.Fatalf("UpdateEnvironment failed: %v", err)
		}
		if updated.Name != "original" ||
			updated.Description != "original description" ||
			updated.OrganizationID != core.Uuid(orgID) ||
			!reflect.DeepEqual(updated.Metadata, metadata) {
			t.Errorf("UpdateEnvironment changed stored fields: %+v", updated)
		}
	})

	t.Run("nil payload returns error and leaves stored fields unchanged", func(t *testing.T) {
		_, err := provider.EnvironmentPersister.UpdateEnvironment(core.Uuid(envID), nil)
		if err == nil {
			t.Fatal("expected UpdateEnvironment to reject a nil payload")
		}

		reloaded, err := provider.EnvironmentPersister.GetEnvironment(core.Uuid(envID))
		if err != nil {
			t.Fatalf("GetEnvironment: %v", err)
		}
		if reloaded.Name != "original" ||
			reloaded.Description != "original description" ||
			reloaded.OrganizationID != core.Uuid(orgID) ||
			!reflect.DeepEqual(reloaded.Metadata, metadata) {
			t.Errorf("stored environment changed by rejected update: %+v", reloaded)
		}
	})

	t.Run("set fields are applied", func(t *testing.T) {
		newOrgID := uuid.Must(uuid.NewV4())
		newMetadata := core.Map{"team": "network", "tier": "prod"}
		updated, err := provider.EnvironmentPersister.UpdateEnvironment(core.Uuid(envID), &environment.EnvironmentPayload{
			Name:     "renamed",
			OrgID:    newOrgID,
			Metadata: newMetadata,
		})
		if err != nil {
			t.Fatalf("UpdateEnvironment failed: %v", err)
		}
		if updated.Name != "renamed" ||
			updated.OrganizationID != core.Uuid(newOrgID) ||
			!reflect.DeepEqual(updated.Metadata, newMetadata) ||
			updated.Description != "original description" {
			t.Errorf("UpdateEnvironment returned unexpected row: %+v", updated)
		}
	})

	t.Run("empty metadata map clears stored metadata", func(t *testing.T) {
		updated, err := provider.EnvironmentPersister.UpdateEnvironment(core.Uuid(envID), &environment.EnvironmentPayload{
			Metadata: core.Map{},
		})
		if err != nil {
			t.Fatalf("UpdateEnvironment failed: %v", err)
		}
		if len(updated.Metadata) != 0 {
			t.Errorf("Metadata = %v, want empty map", updated.Metadata)
		}

		reloaded, err := provider.EnvironmentPersister.GetEnvironment(core.Uuid(envID))
		if err != nil {
			t.Fatalf("GetEnvironment: %v", err)
		}
		if len(reloaded.Metadata) != 0 {
			t.Errorf("stored Metadata = %v, want empty map", reloaded.Metadata)
		}
	})
}

func TestDefaultLocalProvider_UpdateNonExistentEnvironmentReturnsNotFound(t *testing.T) {
	provider := newTestLocalProviderWithEnvironmentDB(t)
	nonExistentID := uuid.Must(uuid.NewV4()).String()
	payload := &environment.EnvironmentPayload{
		Name:  "updated",
		OrgID: core.Uuid(uuid.Must(uuid.NewV4())),
	}
	_, err := provider.UpdateEnvironment(nil, payload, nonExistentID)
	if err == nil {
		t.Fatal("expected error when updating non-existent environment, got nil")
	}
	if mkerrors.GetCode(err) != ErrResultNotFoundCode {
		t.Fatalf("expected ErrResultNotFoundCode (%s), got: %v", ErrResultNotFoundCode, err)
	}
}

func TestDefaultLocalProvider_GetEnvironments_InvalidPagination(t *testing.T) {
	provider := newTestLocalProviderWithEnvironmentDB(t)
	orgID := uuid.Must(uuid.NewV4()).String()

	tests := []struct {
		name     string
		page     string
		pageSize string
		wantCode string
	}{
		{"invalid page", "-1", "10", ErrPageNumberCode},
		{"invalid pagesize", "0", "abc", ErrPageSizeCode},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := provider.GetEnvironments("", tc.page, tc.pageSize, "", "", "", orgID)
			if err == nil {
				t.Fatalf("expected an error for page=%q pagesize=%q, got nil", tc.page, tc.pageSize)
			}
			if got := mkerrors.GetCode(err); got != tc.wantCode {
				t.Errorf("error code = %q, want %q (err: %v)", got, tc.wantCode, err)
			}
		})
	}
}

func TestDefaultLocalProvider_GetConnectionsOfEnvironment_InvalidPagination(t *testing.T) {
	provider := newTestLocalProviderWithEnvironmentDB(t)
	environmentID := uuid.Must(uuid.NewV4()).String()

	tests := []struct {
		name     string
		page     string
		pageSize string
		wantCode string
	}{
		{"invalid page", "-1", "10", ErrPageNumberCode},
		{"invalid pagesize", "0", "abc", ErrPageSizeCode},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := provider.GetConnectionsOfEnvironment(nil, environmentID, tc.page, tc.pageSize, "", "", "")
			if err == nil {
				t.Fatalf("expected an error for page=%q pagesize=%q, got nil", tc.page, tc.pageSize)
			}
			if got := mkerrors.GetCode(err); got != tc.wantCode {
				t.Errorf("error code = %q, want %q (err: %v)", got, tc.wantCode, err)
			}
		})
	}
}
