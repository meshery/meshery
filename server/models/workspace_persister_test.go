package models

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models/httputil"
	"github.com/meshery/meshkit/database"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/schemas/models/core"
	workspace "github.com/meshery/schemas/models/v1beta3/workspace"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"net/http"
	"strings"
)

func newWorkspaceTestDB(t *testing.T) *database.Handler {
	t.Helper()

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to create in-memory database: %v", err)
	}

	return &database.Handler{DB: db}
}

func TestSchemasWorkspaceAutoMigrateAndPersistMetadata(t *testing.T) {
	dbHandler := newWorkspaceTestDB(t)
	if err := dbHandler.AutoMigrate(&workspace.Workspace{}); err != nil {
		t.Fatalf("failed to auto-migrate schemas workspace: %v", err)
	}

	workspaceID, err := uuid.NewV4()
	if err != nil {
		t.Fatalf("failed to generate workspace id: %v", err)
	}

	organizationID, err := uuid.NewV4()
	if err != nil {
		t.Fatalf("failed to generate organization id: %v", err)
	}

	now := time.Now().UTC().Round(time.Second)
	ws := workspace.Workspace{
		ID:             workspaceID,
		CreatedAt:      now,
		UpdatedAt:      now,
		Name:           "Regression Workspace",
		Description:    "verifies schemas workspace metadata storage",
		Metadata:       core.Map{"source": "test", "mode": "gorm"},
		OrganizationID: organizationID,
	}

	if err := dbHandler.Create(&ws).Error; err != nil {
		t.Fatalf("failed to persist schemas workspace: %v", err)
	}

	stored := workspace.Workspace{}
	if err := dbHandler.First(&stored, "id = ?", workspaceID).Error; err != nil {
		t.Fatalf("failed to read persisted schemas workspace: %v", err)
	}

	if got := stored.Metadata["source"]; got != "test" {
		t.Fatalf("unexpected metadata[source]: got %q, want %q", got, "test")
	}

	if got := stored.Metadata["mode"]; got != "gorm" {
		t.Fatalf("unexpected metadata[mode]: got %q, want %q", got, "gorm")
	}
}

func TestWorkspacePersisterUpdateWorkspace_PreservesOrganizationIDWhenOmitted(t *testing.T) {
	dbHandler := newWorkspaceTestDB(t)
	if err := dbHandler.AutoMigrate(&workspace.Workspace{}); err != nil {
		t.Fatalf("failed to auto-migrate schemas workspace: %v", err)
	}

	workspaceID, err := uuid.NewV4()
	if err != nil {
		t.Fatalf("failed to generate workspace id: %v", err)
	}

	organizationID, err := uuid.NewV4()
	if err != nil {
		t.Fatalf("failed to generate organization id: %v", err)
	}

	now := time.Now().UTC().Round(time.Second)
	ws := workspace.Workspace{
		ID:             workspaceID,
		CreatedAt:      now,
		UpdatedAt:      now,
		Name:           "Original Workspace",
		Description:    "before update",
		Metadata:       core.Map{},
		OrganizationID: organizationID,
	}

	if err := dbHandler.Create(&ws).Error; err != nil {
		t.Fatalf("failed to persist schemas workspace: %v", err)
	}

	persister := &WorkspacePersister{DB: dbHandler}
	updated, err := persister.UpdateWorkspace(workspaceID, &workspace.WorkspaceUpdatePayload{
		Name: "Updated Workspace",
	})
	if err != nil {
		t.Fatalf("expected update to succeed, got %v", err)
	}

	if updated.Name != "Updated Workspace" {
		t.Fatalf("expected updated name, got %q", updated.Name)
	}
	if updated.OrganizationID != organizationID {
		t.Fatalf("expected organization ID %s to be preserved, got %s", organizationID, updated.OrganizationID)
	}
}

func TestDefaultLocalProviderUpdateWorkspace_ReturnsErrorForInvalidUUID(t *testing.T) {
	provider := &DefaultLocalProvider{}

	_, err := provider.UpdateWorkspace(nil, &workspace.WorkspaceUpdatePayload{}, "not-a-uuid")
	if err == nil {
		t.Fatal("expected invalid workspace ID to return an error")
	}
}

func TestWorkspacePersisterAddEnvironmentToWorkspace_Deduplication(t *testing.T) {
	dbHandler := newWorkspaceTestDB(t)
	if err := dbHandler.AutoMigrate(&workspace.WorkspacesEnvironmentsMapping{}); err != nil {
		t.Fatalf("failed to auto-migrate: %v", err)
	}

	wsID := core.Uuid(uuid.Must(uuid.NewV4()))
	envID := core.Uuid(uuid.Must(uuid.NewV4()))

	persister := &WorkspacePersister{DB: dbHandler}
	_, err := persister.AddEnvironmentToWorkspace(wsID, envID)
	if err != nil {
		t.Fatalf("first add failed: %v", err)
	}

	_, err = persister.AddEnvironmentToWorkspace(wsID, envID)
	if err != nil {
		t.Fatalf("second add failed: %v", err)
	}

	var count int64
	dbHandler.Model(&workspace.WorkspacesEnvironmentsMapping{}).Where("workspace_id = ? AND environment_id = ?", wsID, envID).Count(&count)
	if count != 1 {
		t.Fatalf("expected 1 mapping after adding twice, got %d", count)
	}
}

func TestWorkspacePersisterAddViewToWorkspace_Deduplication(t *testing.T) {
	dbHandler := newWorkspaceTestDB(t)
	if err := dbHandler.AutoMigrate(&workspace.WorkspacesViewsMapping{}); err != nil {
		t.Fatalf("failed to auto-migrate: %v", err)
	}

	wsID := core.Uuid(uuid.Must(uuid.NewV4()))
	viewID := core.Uuid(uuid.Must(uuid.NewV4()))

	persister := &WorkspacePersister{DB: dbHandler}
	_, err := persister.AddViewToWorkspace(wsID, viewID)
	if err != nil {
		t.Fatalf("first add failed: %v", err)
	}

	_, err = persister.AddViewToWorkspace(wsID, viewID)
	if err != nil {
		t.Fatalf("second add failed: %v", err)
	}

	var count int64
	dbHandler.Model(&workspace.WorkspacesViewsMapping{}).Where("workspace_id = ? AND view_id = ?", wsID, viewID).Count(&count)
	if count != 1 {
		t.Fatalf("expected 1 mapping after adding twice, got %d", count)
	}
}

func TestWorkspacePersisterAddTeamToWorkspace_Deduplication(t *testing.T) {
	dbHandler := newWorkspaceTestDB(t)
	if err := dbHandler.AutoMigrate(&workspace.WorkspacesTeamsMapping{}); err != nil {
		t.Fatalf("failed to auto-migrate: %v", err)
	}

	wsID := core.Uuid(uuid.Must(uuid.NewV4()))
	teamID := core.Uuid(uuid.Must(uuid.NewV4()))

	persister := &WorkspacePersister{DB: dbHandler}
	_, err := persister.AddTeamToWorkspace(wsID, teamID)
	if err != nil {
		t.Fatalf("first add failed: %v", err)
	}

	_, err = persister.AddTeamToWorkspace(wsID, teamID)
	if err != nil {
		t.Fatalf("second add failed: %v", err)
	}

	var count int64
	dbHandler.Model(&workspace.WorkspacesTeamsMapping{}).Where("workspace_id = ? AND team_id = ?", wsID, teamID).Count(&count)
	if count != 1 {
		t.Fatalf("expected 1 mapping after adding twice, got %d", count)
	}
}

func TestWorkspacePersisterGetWorkspaces_InvalidPagination(t *testing.T) {
	dbHandler := newWorkspaceTestDB(t)
	if err := dbHandler.AutoMigrate(&workspace.Workspace{}); err != nil {
		t.Fatalf("failed to auto-migrate schemas workspace: %v", err)
	}
	persister := &WorkspacePersister{DB: dbHandler}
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
			_, err := persister.GetWorkspaces(orgID, "", "", tc.page, tc.pageSize, "")
			if err == nil {
				t.Fatalf("expected an error for page=%q pagesize=%q, got nil", tc.page, tc.pageSize)
			}
			if got := meshkiterrors.GetCode(err); got != tc.wantCode {
				t.Errorf("error code = %q, want %q (err: %v)", got, tc.wantCode, err)
			}
		})
	}
}

// invalidPaginationCases is the shared table for the per-function
// invalid-pagination tests: a negative page must surface ErrPageNumberCode and
// a non-numeric pagesize (with a valid page) must surface ErrPageSizeCode.
var invalidPaginationCases = []struct {
	name     string
	page     string
	pageSize string
	wantCode string
}{
	{"invalid page", "-1", "10", ErrPageNumberCode},
	{"invalid pagesize", "0", "abc", ErrPageSizeCode},
}

func newWorkspacePaginationTestPersister(t *testing.T) *WorkspacePersister {
	t.Helper()
	dbHandler := newWorkspaceTestDB(t)
	if err := dbHandler.AutoMigrate(&workspace.Workspace{}); err != nil {
		t.Fatalf("failed to auto-migrate schemas workspace: %v", err)
	}
	return &WorkspacePersister{DB: dbHandler}
}

func TestWorkspacePersisterGetWorkspaceEnvironments_InvalidPagination(t *testing.T) {
	persister := newWorkspacePaginationTestPersister(t)
	workspaceID := uuid.Must(uuid.NewV4())

	for _, tc := range invalidPaginationCases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := persister.GetWorkspaceEnvironments(workspaceID, "", "", tc.page, tc.pageSize, "")
			if err == nil {
				t.Fatalf("expected an error for page=%q pagesize=%q, got nil", tc.page, tc.pageSize)
			}
			if got := meshkiterrors.GetCode(err); got != tc.wantCode {
				t.Errorf("error code = %q, want %q (err: %v)", got, tc.wantCode, err)
			}
		})
	}
}

func TestWorkspacePersisterGetWorkspaceDesigns_InvalidPagination(t *testing.T) {
	persister := newWorkspacePaginationTestPersister(t)
	workspaceID := uuid.Must(uuid.NewV4())

	for _, tc := range invalidPaginationCases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := persister.GetWorkspaceDesigns(workspaceID, "", "", tc.page, tc.pageSize, "", nil)
			if err == nil {
				t.Fatalf("expected an error for page=%q pagesize=%q, got nil", tc.page, tc.pageSize)
			}
			if got := meshkiterrors.GetCode(err); got != tc.wantCode {
				t.Errorf("error code = %q, want %q (err: %v)", got, tc.wantCode, err)
			}
		})
	}
}

func TestWorkspacePersisterGetWorkspaceViews_InvalidPagination(t *testing.T) {
	persister := newWorkspacePaginationTestPersister(t)
	workspaceID := uuid.Must(uuid.NewV4())

	for _, tc := range invalidPaginationCases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := persister.GetWorkspaceViews(workspaceID, "", "", tc.page, tc.pageSize, "")
			if err == nil {
				t.Fatalf("expected an error for page=%q pagesize=%q, got nil", tc.page, tc.pageSize)
			}
			if got := meshkiterrors.GetCode(err); got != tc.wantCode {
				t.Errorf("error code = %q, want %q (err: %v)", got, tc.wantCode, err)
			}
		})
	}
}

func TestWorkspacePersisterGetWorkspaceTeams_InvalidPagination(t *testing.T) {
	persister := newWorkspacePaginationTestPersister(t)
	workspaceID := uuid.Must(uuid.NewV4())

	for _, tc := range invalidPaginationCases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := persister.GetWorkspaceTeams(workspaceID, "", "", tc.page, tc.pageSize, "")
			if err == nil {
				t.Fatalf("expected an error for page=%q pagesize=%q, got nil", tc.page, tc.pageSize)
			}
			if got := meshkiterrors.GetCode(err); got != tc.wantCode {
				t.Errorf("error code = %q, want %q (err: %v)", got, tc.wantCode, err)
			}
		})
	}
}

func TestWorkspacePersister_MissingWorkspace_ReturnsResultNotFound(t *testing.T) {
	dbHandler := newWorkspaceTestDB(t)
	if err := dbHandler.AutoMigrate(&workspace.Workspace{}); err != nil {
		t.Fatalf("failed to auto-migrate schemas workspace: %v", err)
	}

	persister := &WorkspacePersister{DB: dbHandler}
	missingID := core.Uuid(uuid.Must(uuid.NewV4()))

	assertNotFound := func(t *testing.T, err error) {
		t.Helper()
		if err == nil {
			t.Fatal("expected an error for a missing workspace, got nil")
		}
		if got := meshkiterrors.GetCode(err); got != ErrResultNotFoundCode {
			t.Errorf("MeshKit code = %q, want %q (err=%v)", got, ErrResultNotFoundCode, err)
		}
		if got := httputil.StatusForProviderError(err, http.StatusBadGateway); got != http.StatusNotFound {
			t.Errorf("status = %d, want %d", got, http.StatusNotFound)
		}
	}

	t.Run("GetWorkspaceByID", func(t *testing.T) {
		_, err := persister.GetWorkspaceByID(missingID)
		assertNotFound(t, err)
	})

	t.Run("UpdateWorkspace", func(t *testing.T) {
		_, err := persister.UpdateWorkspace(missingID, &workspace.WorkspaceUpdatePayload{})
		assertNotFound(t, err)
	})

	t.Run("DeleteWorkspaceByID", func(t *testing.T) {
		_, err := persister.DeleteWorkspaceByID(missingID)
		assertNotFound(t, err)
	})

	t.Run("existing workspace is still returned", func(t *testing.T) {
		workspaceID := core.Uuid(uuid.Must(uuid.NewV4()))
		now := time.Now().UTC().Round(time.Second)
		ws := workspace.Workspace{
			ID:             workspaceID,
			CreatedAt:      now,
			UpdatedAt:      now,
			Name:           "Present Workspace",
			Metadata:       core.Map{},
			OrganizationID: core.Uuid(uuid.Must(uuid.NewV4())),
		}
		if err := dbHandler.Create(&ws).Error; err != nil {
			t.Fatalf("failed to persist workspace: %v", err)
		}

		got, err := persister.GetWorkspaceByID(workspaceID)
		if err != nil {
			t.Fatalf("expected no error for an existing workspace, got %v", err)
		}
		if !strings.Contains(string(got), workspaceID.String()) {
			t.Errorf("returned JSON %s does not contain workspace ID %s", got, workspaceID)
		}
	})
}

func TestWorkspacePersisterGetWorkspaces_OwnerOrder(t *testing.T) {
	dbHandler := newWorkspaceTestDB(t)
	if err := dbHandler.AutoMigrate(&workspace.Workspace{}); err != nil {
		t.Fatalf("failed to auto-migrate schemas workspace: %v", err)
	}
	persister := &WorkspacePersister{DB: dbHandler}
	orgID := uuid.Must(uuid.NewV4())
	now := time.Now().UTC().Round(time.Second)

	seed := []struct {
		name      string
		owner     string
		updatedAt time.Time
	}{
		{"owner-aaaa", "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa", now},
		{"owner-1111", "11111111-1111-4111-8111-111111111111", now.Add(-time.Hour)},
		{"owner-1111-b", "11111111-1111-4111-8111-111111111111", now.Add(-3 * time.Hour)},
		{"owner-5555", "55555555-5555-4555-8555-555555555555", now.Add(-2 * time.Hour)},
		{"no-owner", "", now.Add(-4 * time.Hour)},
	}
	for _, s := range seed {
		ws := workspace.Workspace{
			ID:             uuid.Must(uuid.NewV4()),
			CreatedAt:      now,
			UpdatedAt:      s.updatedAt,
			Name:           s.name,
			Metadata:       core.Map{},
			OrganizationID: orgID,
		}
		if s.owner != "" {
			owner := core.Uuid(uuid.Must(uuid.FromString(s.owner)))
			ws.Owner = &owner
		}
		if err := dbHandler.Create(&ws).Error; err != nil {
			t.Fatalf("failed to persist workspace %s: %v", s.name, err)
		}
	}

	for _, tc := range []struct {
		order string
		want  []string
	}{
		{"owner asc", []string{"owner-1111", "owner-1111-b", "owner-5555", "owner-aaaa", "no-owner"}},
		{"owner desc", []string{"owner-aaaa", "owner-5555", "owner-1111", "owner-1111-b", "no-owner"}},
	} {
		got, err := persister.GetWorkspaces(orgID.String(), "", tc.order, "0", "10", "")
		if err != nil {
			t.Fatalf("GetWorkspaces(%q): %v", tc.order, err)
		}
		var page workspace.WorkspacePage
		if err := json.Unmarshal(got, &page); err != nil {
			t.Fatalf("order %q: decode response: %v", tc.order, err)
		}
		names := make([]string, 0, len(page.Workspaces))
		for _, ws := range page.Workspaces {
			names = append(names, ws.Name)
		}
		if !reflect.DeepEqual(names, tc.want) {
			t.Errorf("order %q: got %v, want %v", tc.order, names, tc.want)
		}
	}
}
