package models

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models/httputil"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/schemas/models/v1beta2/organization"
	"github.com/meshery/schemas/models/v1beta3/environment"
	"github.com/meshery/schemas/models/v1beta3/workspace"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// newTestLocalProviderWithKeysDB builds a DefaultLocalProvider backed by an
// in-memory database with the system tables migrated, so the organization
// lookup in GetUsersKeys exercises a real persister.
func newTestLocalProviderWithKeysDB(t *testing.T) *DefaultLocalProvider {
	t.Helper()

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}

	dbHandler := &database.Handler{DB: db}
	if err := AutoMigrateSystemTables(dbHandler); err != nil {
		t.Fatalf("failed to auto-migrate system tables: %v", err)
	}

	return &DefaultLocalProvider{
		GenericPersister:      dbHandler,
		OrganizationPersister: &OrganizationPersister{DB: dbHandler},
		KeyPersister:          &KeyPersister{DB: dbHandler},
	}
}

// seedOrganization stores an organization for tests that create records in one.
func seedOrganization(t *testing.T, db *database.Handler) uuid.UUID {
	t.Helper()
	if err := db.AutoMigrate(&organization.Organization{}); err != nil {
		t.Fatalf("failed to auto-migrate organizations: %v", err)
	}
	id := uuid.Must(uuid.NewV4())
	if _, err := (&OrganizationPersister{DB: db}).SaveOrganization(&organization.Organization{ID: id, Name: "Test Org"}); err != nil {
		t.Fatalf("SaveOrganization failed: %v", err)
	}
	return id
}

// Creating an environment or a workspace in an organization that does not exist
// must fail with the 404-tagged error and store nothing: the record would not
// show in any organization's list.
func TestDefaultLocalProvider_CreateInUnknownOrgIsNotFound(t *testing.T) {
	provider := newTestLocalProviderWithKeysDB(t)
	db := provider.GenericPersister
	provider.EnvironmentPersister = &EnvironmentPersister{DB: db}
	provider.WorkspacePersister = &WorkspacePersister{DB: db}
	known, unknown := seedOrganization(t, db), uuid.Must(uuid.NewV4())

	for name, tc := range map[string]struct {
		create func(orgID uuid.UUID) error
		model  any
	}{
		"environment": {func(orgID uuid.UUID) error {
			_, err := provider.SaveEnvironment(nil, &environment.EnvironmentPayload{Name: "prod", OrgID: orgID}, "", false)
			return err
		}, &environment.Environment{}},
		"workspace": {func(orgID uuid.UUID) error {
			_, err := provider.SaveWorkspace(nil, &workspace.WorkspacePayload{Name: "prod", OrganizationID: orgID}, "", false)
			return err
		}, &workspace.Workspace{}},
	} {
		t.Run(name, func(t *testing.T) {
			err := tc.create(unknown)
			if status := httputil.StatusForProviderError(err, http.StatusBadGateway); err == nil || status != http.StatusNotFound {
				t.Errorf("unknown organization: status = %d, want %d (err=%v)", status, http.StatusNotFound, err)
			}
			if err := tc.create(known); err != nil {
				t.Errorf("known organization: %v", err)
			}
			var stored int64
			if err := db.Model(tc.model).Count(&stored).Error; err != nil || stored != 1 {
				t.Errorf("stored records = %d, want 1 (err=%v)", stored, err)
			}
		})
	}
}

// TestDefaultLocalProvider_GetUsersKeys_UnknownOrgIsNotFound pins the
// organization-existence check: naming an organization that does not exist
// must fail with the 404-tagged error instead of silently returning the
// whole catalogue.
func TestDefaultLocalProvider_GetUsersKeys_UnknownOrgIsNotFound(t *testing.T) {
	provider := newTestLocalProviderWithKeysDB(t)

	unknownOrgID := uuid.Must(uuid.NewV4()).String()
	_, err := provider.GetUsersKeys("", "", "", "", "", "", unknownOrgID)
	if err == nil {
		t.Fatal("expected an error for an unknown organization, got nil")
	}
	if status := httputil.StatusForProviderError(err, http.StatusBadGateway); status != http.StatusNotFound {
		t.Errorf("status = %d, want %d (err=%v)", status, http.StatusNotFound, err)
	}
}

// TestDefaultLocalProvider_GetUsersKeys_KnownOrgReturnsCatalogue pins the
// other side: an organization that exists returns the keys catalogue
// without error.
func TestDefaultLocalProvider_GetUsersKeys_KnownOrgReturnsCatalogue(t *testing.T) {
	provider := newTestLocalProviderWithKeysDB(t)

	orgID := uuid.Must(uuid.NewV4())
	if _, err := provider.OrganizationPersister.SaveOrganization(&organization.Organization{ID: orgID, Name: "Test Org"}); err != nil {
		t.Fatalf("SaveOrganization failed: %v", err)
	}

	resp, err := provider.GetUsersKeys("", "", "", "", "", "", orgID.String())
	if err != nil {
		t.Fatalf("GetUsersKeys failed: %v", err)
	}

	var page KeysPage
	if err := json.Unmarshal(resp, &page); err != nil {
		t.Fatalf("unmarshal keys page: %v", err)
	}
	if page.TotalCount != 0 {
		t.Errorf("TotalCount = %d, want 0 (no keys seeded)", page.TotalCount)
	}
}

// TestDefaultLocalProvider_GetUsersKeys_EmptyOrNilOrgIsRejected pins the
// provider-layer contract matching the handler: an empty or nil-UUID
// organization ID must not return the whole catalogue unscoped.
func TestDefaultLocalProvider_GetUsersKeys_EmptyOrNilOrgIsRejected(t *testing.T) {
	provider := newTestLocalProviderWithKeysDB(t)

	for _, orgID := range []string{"", uuid.Nil.String()} {
		if _, err := provider.GetUsersKeys("", "", "", "", "", "", orgID); err == nil {
			t.Errorf("expected an error for organization ID %q, got nil", orgID)
		}
	}
}
