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
		GenericPersister:      dbHandler,
		EnvironmentPersister:  envPersister,
		OrganizationPersister: &OrganizationPersister{DB: dbHandler},
	}
}

// TestDefaultLocalProvider_SaveEnvironmentDefaultsToUserPurpose tests that
// SaveEnvironment always creates environments with Purpose "user" and that
// IsAdministrative() evaluates to false.
func TestDefaultLocalProvider_SaveEnvironmentDefaultsToUserPurpose(t *testing.T) {
	provider := newTestLocalProviderWithEnvironmentDB(t)

	orgID := seedOrganization(t, provider.GenericPersister)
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

func TestDefaultLocalProvider_SaveEnvironmentMetadata(t *testing.T) {
	tests := []struct {
		name     string
		metadata core.Map
	}{
		{"populated", core.Map{"team": "platform", "region": "eu"}},
		{"omitted", nil},
		{"empty", core.Map{}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			provider := newTestLocalProviderWithEnvironmentDB(t)
			payload := &environment.EnvironmentPayload{
				Name:     "dev-env",
				OrgID:    seedOrganization(t, provider.GenericPersister),
				Metadata: tc.metadata,
			}
			data, err := provider.SaveEnvironment(nil, payload, "", false)
			if err != nil {
				t.Fatalf("SaveEnvironment failed: %v", err)
			}

			var created environment.Environment
			if err := json.Unmarshal(data, &created); err != nil {
				t.Fatalf("unmarshal saved environment: %v", err)
			}
			if !reflect.DeepEqual(created.Metadata, tc.metadata) {
				t.Errorf("response metadata = %#v, want %#v", created.Metadata, tc.metadata)
			}

			reloaded, err := provider.EnvironmentPersister.GetEnvironment(core.Uuid(created.ID))
			if err != nil {
				t.Fatalf("GetEnvironment failed: %v", err)
			}
			if !reflect.DeepEqual(reloaded.Metadata, tc.metadata) {
				t.Errorf("stored metadata = %#v, want %#v", reloaded.Metadata, tc.metadata)
			}
		})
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

// TestDefaultLocalProvider_UpdateEnvironmentPreservesOmittedFields asserts that
// updating only the description keeps the stored name and organization.
func TestDefaultLocalProvider_UpdateEnvironmentPreservesOmittedFields(t *testing.T) {
	provider := newTestLocalProviderWithEnvironmentDB(t)
	orgID := uuid.Must(uuid.NewV4())
	envID := uuid.Must(uuid.NewV4())
	env := &environment.Environment{ID: envID, Name: "dev-env", Description: "before", OrganizationID: core.Uuid(orgID), CreatedAt: time.Now(), UpdatedAt: time.Now()}
	if err := provider.EnvironmentPersister.DB.Create(env).Error; err != nil {
		t.Fatalf("seed environment: %v", err)
	}
	updated, err := provider.UpdateEnvironment(nil, &environment.EnvironmentPayload{Description: "after"}, envID.String())
	if err != nil {
		t.Fatalf("UpdateEnvironment failed: %v", err)
	}
	if updated.Name != "dev-env" || updated.OrganizationID != core.Uuid(orgID) || updated.Description != "after" {
		t.Fatalf("got name=%q org=%s description=%q, want dev-env/%s/after", updated.Name, updated.OrganizationID, updated.Description, orgID)
	}
	reloaded, err := provider.EnvironmentPersister.GetEnvironment(core.Uuid(envID))
	if err != nil {
		t.Fatalf("GetEnvironment: %v", err)
	}
	if reloaded.Name != "dev-env" || reloaded.OrganizationID != core.Uuid(orgID) {
		t.Fatalf("stored name/org blanked: name=%q org=%s", reloaded.Name, reloaded.OrganizationID)
	}
}

// TestDefaultLocalProvider_UpdateEnvironmentMetadata asserts that an update
// keeps the stored metadata when the payload carries none, and stores the
// payload's metadata when it does.
func TestDefaultLocalProvider_UpdateEnvironmentMetadata(t *testing.T) {
	tests := []struct {
		name     string
		metadata core.Map
		want     core.Map
	}{
		{"nil metadata keeps the stored one", nil, core.Map{"team": "platform"}},
		{"empty metadata keeps the stored one", core.Map{}, core.Map{"team": "platform"}},
		{"new metadata is stored", core.Map{"region": "eu"}, core.Map{"region": "eu"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			provider := newTestLocalProviderWithEnvironmentDB(t)
			envID := uuid.Must(uuid.NewV4())
			env := &environment.Environment{
				ID:             envID,
				Name:           "dev-env",
				OrganizationID: core.Uuid(uuid.Must(uuid.NewV4())),
				Metadata:       core.Map{"team": "platform"},
				CreatedAt:      time.Now(),
				UpdatedAt:      time.Now(),
			}
			if err := provider.EnvironmentPersister.DB.Create(env).Error; err != nil {
				t.Fatalf("seed environment: %v", err)
			}

			payload := &environment.EnvironmentPayload{Name: "renamed", Metadata: tc.metadata}
			if _, err := provider.UpdateEnvironment(nil, payload, envID.String()); err != nil {
				t.Fatalf("UpdateEnvironment failed: %v", err)
			}

			reloaded, err := provider.EnvironmentPersister.GetEnvironment(core.Uuid(envID))
			if err != nil {
				t.Fatalf("GetEnvironment: %v", err)
			}
			if reloaded.Name != "renamed" {
				t.Errorf("stored name = %q, want %q", reloaded.Name, "renamed")
			}
			if !reflect.DeepEqual(reloaded.Metadata, tc.want) {
				t.Errorf("stored metadata = %v, want %v", reloaded.Metadata, tc.want)
			}
		})
	}
}
