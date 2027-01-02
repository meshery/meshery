package models

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/schemas/models/v1beta2/organization"
)

func TestOrganizationPersister_GetOrganizations_NilGuards(t *testing.T) {
	var nilPersister *OrganizationPersister
	if _, err := nilPersister.GetOrganizations("", "", 0, 10, false, ""); !errors.Is(err, ErrDBConnection) {
		t.Fatalf("nil persister: expected ErrDBConnection, got %v", err)
	}

	emptyPersister := &OrganizationPersister{}
	if _, err := emptyPersister.GetOrganizations("", "", 0, 10, false, ""); !errors.Is(err, ErrDBConnection) {
		t.Fatalf("nil DB: expected ErrDBConnection, got %v", err)
	}

	emptyHandlerPersister := &OrganizationPersister{DB: &database.Handler{}}
	if _, err := emptyHandlerPersister.GetOrganizations("", "", 0, 10, false, ""); !errors.Is(err, ErrDBConnection) {
		t.Fatalf("nil underlying DB: expected ErrDBConnection, got %v", err)
	}
}

func TestOrganizationPersister_GetOrganizations_DBError(t *testing.T) {
	db := newMigratedDB(t)
	sqlDB, err := db.DB.DB()
	if err != nil {
		t.Fatalf("getting underlying sql.DB: %v", err)
	}
	if err := sqlDB.Close(); err != nil {
		t.Fatalf("closing sql.DB: %v", err)
	}

	op := &OrganizationPersister{DB: db}
	if _, err := op.GetOrganizations("", "", 0, 10, false, ""); err == nil {
		t.Fatalf("expected error on closed DB (paginated), got nil")
	}
	if _, err := op.GetOrganizations("", "", 0, 10, true, ""); err == nil {
		t.Fatalf("expected error on closed DB (all=true), got nil")
	}
}

func TestOrganizationPersister_GetOrganizations_FindError(t *testing.T) {
	db := newMigratedDB(t)
	// Seed a malformed UUID so Count(&count) succeeds while Find(&organizations)
	// fails scanning Organization.ID on both paginated and all=true paths.
	if err := db.Exec(`INSERT INTO organizations (id, name, created_at, updated_at) VALUES (?, ?, CURRENT_TIMESTAMP, ?)`,
		"not-a-uuid", "broken-org", "2026-01-01T00:00:00Z").Error; err != nil {
		t.Fatalf("seeding invalid organization row: %v", err)
	}

	op := &OrganizationPersister{DB: db}
	if _, err := op.GetOrganizations("", "", 0, 10, false, ""); err == nil {
		t.Fatalf("expected Find error on invalid row (paginated), got nil")
	}
	if _, err := op.GetOrganizations("", "", 0, 10, true, ""); err == nil {
		t.Fatalf("expected Find error on invalid row (all=true), got nil")
	}
}

func TestOrganizationPersister_GetOrganizations_Success(t *testing.T) {
	db := newMigratedDB(t)
	op := &OrganizationPersister{DB: db}

	org := &organization.Organization{
		ID:   uuid.Must(uuid.NewV4()),
		Name: "test-org",
	}
	if err := db.Create(org).Error; err != nil {
		t.Fatalf("seeding organization: %v", err)
	}

	raw, err := op.GetOrganizations("test-org", "name asc", 0, 10, false, "")
	if err != nil {
		t.Fatalf("GetOrganizations returned unexpected error: %v", err)
	}

	var page OrganizationsPage
	if err := json.Unmarshal(raw, &page); err != nil {
		t.Fatalf("unmarshaling organizations page: %v", err)
	}
	if page.TotalCount != 1 || len(page.Organizations) != 1 {
		t.Fatalf("expected 1 organization, got total=%d len=%d", page.TotalCount, len(page.Organizations))
	}
	if page.Organizations[0].Name != "test-org" {
		t.Errorf("organization name = %q, want %q", page.Organizations[0].Name, "test-org")
	}

	rawAll, err := op.GetOrganizations("test-org", "name asc", 0, 0, true, "")
	if err != nil {
		t.Fatalf("GetOrganizations(all=true) returned unexpected error: %v", err)
	}
	var allPage OrganizationsPage
	if err := json.Unmarshal(rawAll, &allPage); err != nil {
		t.Fatalf("unmarshaling organizations page (all=true): %v", err)
	}
	if allPage.TotalCount != 1 || allPage.PageSize != 1 || len(allPage.Organizations) != 1 {
		t.Fatalf("all=true expected TotalCount=1 PageSize=1 len=1, got total=%d pageSize=%d len=%d",
			allPage.TotalCount, allPage.PageSize, len(allPage.Organizations))
	}
	if allPage.Organizations[0].Name != "test-org" {
		t.Errorf("all=true organization name = %q, want %q", allPage.Organizations[0].Name, "test-org")
	}
}
