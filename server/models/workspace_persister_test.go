package models

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models/httputil"
	"github.com/meshery/meshkit/database"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/schemas/models/core"
	modelv1beta1 "github.com/meshery/schemas/models/v1beta1/model"
	componentv1beta2 "github.com/meshery/schemas/models/v1beta2/component"
	corev1beta2 "github.com/meshery/schemas/models/v1beta2/core"
	teamv1beta2 "github.com/meshery/schemas/models/v1beta2/team"
	viewv1beta2 "github.com/meshery/schemas/models/v1beta2/view"
	designv1beta3 "github.com/meshery/schemas/models/v1beta3/design"
	"github.com/meshery/schemas/models/v1beta3/environment"
	workspace "github.com/meshery/schemas/models/v1beta3/workspace"
	"github.com/sirupsen/logrus"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func newWorkspaceTestDB(t *testing.T) *database.Handler {
	t.Helper()

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to create in-memory database: %v", err)
	}

	return &database.Handler{DB: db}
}

func TestWorkspaceDesignMappingIndexPreservesListings(t *testing.T) {
	db := newWorkspaceTestDB(t)
	if err := db.AutoMigrate(&MesheryPattern{}, &workspace.WorkspacesDesignsMapping{}); err != nil {
		t.Fatal(err)
	}
	ws, otherWS := mustUUID(t), mustUUID(t)
	type mapping struct {
		workspace uuid.UUID
		deleted   interface{}
	}
	for _, name := range []string{"alpha", "beta", "gamma"} {
		id := mustUUID(t)
		if err := db.Create(&MesheryPattern{ID: &id, Name: name}).Error; err != nil {
			t.Fatal(err)
		}
		var mappings []mapping
		switch name {
		case "alpha":
			mappings = []mapping{{ws, nil}, {ws, nil}}
		case "beta":
			mappings = []mapping{{ws, "2026-01-01 00:00:00"}}
		case "gamma":
			mappings = []mapping{{otherWS, nil}}
		}
		for _, mapping := range mappings {
			if err := db.Exec("INSERT INTO workspaces_designs_mappings (id, workspace_id, design_id, deleted_at) VALUES (?, ?, ?, ?)",
				mustUUID(t), mapping.workspace, id, mapping.deleted).Error; err != nil {
				t.Fatal(err)
			}
		}
	}
	wp := &WorkspacePersister{DB: db}
	list := func() []string {
		t.Helper()
		var pages []string
		for _, filter := range []string{`{"assigned":true}`, `{"assigned":false}`} {
			for _, search := range []string{"", "beta"} {
				for _, page := range []string{"0", "1"} {
					raw, err := wp.GetWorkspaceDesigns(ws, search, "name asc", page, "1", filter, nil)
					if err != nil {
						t.Fatal(err)
					}
					pages = append(pages, string(raw))
				}
			}
		}
		return pages
	}
	before := list()
	if err := migrateWorkspaceDesignMappingIndex(db); err != nil {
		t.Fatal(err)
	}
	for _, step := range []string{"indexed", "analyzed"} {
		if step == "analyzed" {
			if err := db.Exec("ANALYZE").Error; err != nil {
				t.Fatal(err)
			}
		}
		if after := list(); !reflect.DeepEqual(after, before) {
			t.Fatalf("workspace design pages changed (%s):\nbefore: %v\nafter: %v", step, before, after)
		}
	}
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

type softDeleteWorkspaceMapping struct {
	ID        core.GeneralId `gorm:"column:id;primaryKey"`
	DeletedAt gorm.DeletedAt `gorm:"column:deleted_at"`
}

func newWorkspaceSubresourceTestDB(t *testing.T) *database.Handler {
	t.Helper()

	db := newWorkspaceMappingDB(t)
	if err := db.AutoMigrate(&viewv1beta2.MesheryView{}, &teamv1beta2.Team{}); err != nil {
		t.Fatalf("auto-migrate workspace subresources: %v", err)
	}
	t.Cleanup(func() {
		if sqlDB, err := db.DB.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	return db
}

type workspaceSubresourceSpec struct {
	name         string
	mappingTable string
	fkColumn     string
	itemsKey     string
	createItem   func(t *testing.T, db *database.Handler) core.Uuid
	assign       func(*WorkspacePersister, core.Uuid, core.Uuid) ([]byte, error)
	unassign     func(*WorkspacePersister, core.Uuid, core.Uuid) ([]byte, error)
	list         func(*WorkspacePersister, core.Uuid, string) ([]byte, error)
}

var workspaceSubresourceSpecs = []workspaceSubresourceSpec{
	{
		name:         "environment",
		mappingTable: "workspaces_environments_mappings",
		fkColumn:     "environment_id",
		itemsKey:     "environments",
		createItem: func(t *testing.T, db *database.Handler) core.Uuid {
			t.Helper()
			env := &environment.Environment{
				ID:   mustUUID(t),
				Name: "test-env",
			}
			if _, err := (&EnvironmentPersister{DB: db}).SaveEnvironment(env); err != nil {
				t.Fatalf("save environment: %v", err)
			}
			return env.ID
		},
		assign:   (*WorkspacePersister).AddEnvironmentToWorkspace,
		unassign: (*WorkspacePersister).DeleteEnvironmentFromWorkspace,
		list: func(wp *WorkspacePersister, wsID core.Uuid, filter string) ([]byte, error) {
			return wp.GetWorkspaceEnvironments(wsID, "", "", "0", "10", filter)
		},
	},
	{
		name:         "design",
		mappingTable: "workspaces_designs_mappings",
		fkColumn:     "design_id",
		itemsKey:     "designs",
		createItem: func(t *testing.T, db *database.Handler) core.Uuid {
			t.Helper()
			id := mustUUID(t)
			pattern := &MesheryPattern{
				ID:          &id,
				Name:        "test-design",
				PatternFile: persisterTestDesign,
			}
			if _, err := (&MesheryPatternPersister{DB: db}).SaveMesheryPattern(pattern); err != nil {
				t.Fatalf("save design: %v", err)
			}
			return id
		},
		assign:   (*WorkspacePersister).AddDesignToWorkspace,
		unassign: (*WorkspacePersister).DeleteDesignFromWorkspace,
		list: func(wp *WorkspacePersister, wsID core.Uuid, filter string) ([]byte, error) {
			return wp.GetWorkspaceDesigns(wsID, "", "", "0", "10", filter, nil)
		},
	},
	{
		name:         "view",
		mappingTable: "workspaces_views_mappings",
		fkColumn:     "view_id",
		itemsKey:     "views",
		createItem: func(t *testing.T, db *database.Handler) core.Uuid {
			t.Helper()
			now := time.Now().UTC()
			view := &viewv1beta2.MesheryView{
				ID:         mustUUID(t),
				Name:       "test-view",
				Visibility: "private",
				Filters:    core.Map{},
				Metadata:   core.Map{},
				CreatedAt:  now,
				UpdatedAt:  now,
			}
			if err := db.Create(view).Error; err != nil {
				t.Fatalf("save view: %v", err)
			}
			return view.ID
		},
		assign:   (*WorkspacePersister).AddViewToWorkspace,
		unassign: (*WorkspacePersister).DeleteViewFromWorkspace,
		list: func(wp *WorkspacePersister, wsID core.Uuid, filter string) ([]byte, error) {
			return wp.GetWorkspaceViews(wsID, "", "", "0", "10", filter)
		},
	},
	{
		name:         "team",
		mappingTable: "workspaces_teams_mappings",
		fkColumn:     "team_id",
		itemsKey:     "teams",
		createItem: func(t *testing.T, db *database.Handler) core.Uuid {
			t.Helper()
			now := time.Now().UTC()
			team := &teamv1beta2.Team{
				ID:        mustUUID(t),
				Name:      "test-team",
				Metadata:  core.Map{},
				CreatedAt: now,
				UpdatedAt: now,
			}
			if err := db.Create(team).Error; err != nil {
				t.Fatalf("save team: %v", err)
			}
			return team.ID
		},
		assign:   (*WorkspacePersister).AddTeamToWorkspace,
		unassign: (*WorkspacePersister).DeleteTeamFromWorkspace,
		list: func(wp *WorkspacePersister, wsID core.Uuid, filter string) ([]byte, error) {
			return wp.GetWorkspaceTeams(wsID, "", "", "0", "10", filter)
		},
	},
}

func assertWorkspaceResourcePage(t *testing.T, raw []byte, itemsKey string, wantIDs ...core.Uuid) {
	t.Helper()

	var payload map[string]json.RawMessage
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatalf("decode page %s: %v", raw, err)
	}

	var totalCount int
	if rawTotal, ok := payload["totalCount"]; ok && len(rawTotal) > 0 && string(rawTotal) != "null" {
		if err := json.Unmarshal(rawTotal, &totalCount); err != nil {
			t.Fatalf("decode totalCount in %s: %v", raw, err)
		}
	}
	if totalCount != len(wantIDs) {
		t.Fatalf("totalCount = %d, want %d (payload=%s)", totalCount, len(wantIDs), raw)
	}

	var items []struct {
		ID core.Uuid `json:"id"`
	}
	if rawItems, ok := payload[itemsKey]; ok && len(rawItems) > 0 && string(rawItems) != "null" {
		if err := json.Unmarshal(rawItems, &items); err != nil {
			t.Fatalf("decode %s in %s: %v", itemsKey, raw, err)
		}
	}
	if len(items) != len(wantIDs) {
		t.Fatalf("len(%s) = %d, want %d (payload=%s)", itemsKey, len(items), len(wantIDs), raw)
	}

	got := make(map[core.Uuid]bool, len(items))
	for _, item := range items {
		got[item.ID] = true
	}
	for _, wantID := range wantIDs {
		if !got[wantID] {
			t.Errorf("%s missing expected ID %s (got=%v)", itemsKey, wantID, items)
		}
	}
}

func insertSoftDeletedWorkspaceMapping(t *testing.T, db *database.Handler, table, fkColumn string, wsID, resourceID core.Uuid) {
	t.Helper()

	now := time.Now().UTC()
	insert := fmt.Sprintf("INSERT INTO %s (id, workspace_id, %s, created_at, updated_at, deleted_at) VALUES (?, ?, ?, ?, ?, ?)", table, fkColumn)
	if err := db.Exec(insert, mustUUID(t), wsID, resourceID, now, now, now).Error; err != nil {
		t.Fatalf("insert soft-deleted %s mapping: %v", table, err)
	}
}

func TestWorkspacePersisterGetUnassignedExcludesSoftDeletedMappings(t *testing.T) {
	for _, spec := range workspaceSubresourceSpecs {
		t.Run(spec.name, func(t *testing.T) {
			db := newWorkspaceSubresourceTestDB(t)
			wp := &WorkspacePersister{DB: db}

			ws := &workspace.Workspace{
				ID:             mustUUID(t),
				Name:           "soft-delete-regression-ws",
				Metadata:       core.Map{},
				OrganizationID: mustUUID(t),
			}
			if _, err := wp.SaveWorkspace(ws); err != nil {
				t.Fatalf("save workspace: %v", err)
			}
			otherWS := &workspace.Workspace{
				ID:             mustUUID(t),
				Name:           "soft-delete-other-ws",
				Metadata:       core.Map{},
				OrganizationID: ws.OrganizationID,
			}
			if _, err := wp.SaveWorkspace(otherWS); err != nil {
				t.Fatalf("save other workspace: %v", err)
			}

			resourceID := spec.createItem(t, db)
			activeResourceID := spec.createItem(t, db)
			if _, err := spec.assign(wp, ws.ID, resourceID); err != nil {
				t.Fatalf("assign %s: %v", spec.name, err)
			}
			if _, err := spec.assign(wp, ws.ID, activeResourceID); err != nil {
				t.Fatalf("assign active %s: %v", spec.name, err)
			}
			if _, err := spec.assign(wp, otherWS.ID, resourceID); err != nil {
				t.Fatalf("assign %s to other workspace: %v", spec.name, err)
			}

			// Active assignment: returned by assigned:true and excluded by assigned:false.
			rawAssigned, err := spec.list(wp, ws.ID, `{"assigned":true}`)
			if err != nil {
				t.Fatalf("list assigned=true: %v", err)
			}
			assertWorkspaceResourcePage(t, rawAssigned, spec.itemsKey, resourceID, activeResourceID)

			rawUnassigned, err := spec.list(wp, ws.ID, `{"assigned":false}`)
			if err != nil {
				t.Fatalf("list assigned=false while assigned: %v", err)
			}
			assertWorkspaceResourcePage(t, rawUnassigned, spec.itemsKey)

			// Soft-delete only the ws mapping row via GORM so deleted_at is populated while the row remains.
			if err := db.Table(spec.mappingTable).
				Where("workspace_id = ? AND "+spec.fkColumn+" = ?", ws.ID, resourceID).
				Delete(&softDeleteWorkspaceMapping{}).Error; err != nil {
				t.Fatalf("soft-delete mapping: %v", err)
			}

			// Add a second soft-deleted mapping for (ws, resourceID) to verify duplicate soft-deleted rows
			// do not duplicate the returned unassigned resource, and add a soft-deleted mapping alongside the
			// active row for (ws, activeResourceID) to verify mixed active + soft-deleted mappings stay assigned.
			insertSoftDeletedWorkspaceMapping(t, db, spec.mappingTable, spec.fkColumn, ws.ID, resourceID)
			insertSoftDeletedWorkspaceMapping(t, db, spec.mappingTable, spec.fkColumn, ws.ID, activeResourceID)

			var softDeletedCount int64
			if err := db.Table(spec.mappingTable).
				Where("workspace_id = ? AND "+spec.fkColumn+" = ? AND deleted_at IS NOT NULL", ws.ID, resourceID).
				Count(&softDeletedCount).Error; err != nil {
				t.Fatalf("count soft-deleted mappings: %v", err)
			}
			if softDeletedCount != 2 {
				t.Fatalf("soft-deleted mapping rows = %d, want 2", softDeletedCount)
			}

			var activeRowCount, mixedDeletedCount int64
			if err := db.Table(spec.mappingTable).
				Where("workspace_id = ? AND "+spec.fkColumn+" = ? AND deleted_at IS NULL", ws.ID, activeResourceID).
				Count(&activeRowCount).Error; err != nil {
				t.Fatalf("count active mappings: %v", err)
			}
			if err := db.Table(spec.mappingTable).
				Where("workspace_id = ? AND "+spec.fkColumn+" = ? AND deleted_at IS NOT NULL", ws.ID, activeResourceID).
				Count(&mixedDeletedCount).Error; err != nil {
				t.Fatalf("count mixed soft-deleted mappings: %v", err)
			}
			if activeRowCount != 1 || mixedDeletedCount != 1 {
				t.Fatalf("mixed mapping counts = (active=%d, deleted=%d), want (1, 1)", activeRowCount, mixedDeletedCount)
			}

			// After soft-delete: excluded by assigned:true and returned once by assigned:false;
			// the resource with mixed active + soft-deleted mappings stays in assigned:true once and is excluded from assigned:false.
			rawAssignedAfter, err := spec.list(wp, ws.ID, `{"assigned":true}`)
			if err != nil {
				t.Fatalf("list assigned=true after soft-delete: %v", err)
			}
			assertWorkspaceResourcePage(t, rawAssignedAfter, spec.itemsKey, activeResourceID)

			rawUnassignedAfter, err := spec.list(wp, ws.ID, `{"assigned":false}`)
			if err != nil {
				t.Fatalf("list assigned=false after soft-delete: %v", err)
			}
			assertWorkspaceResourcePage(t, rawUnassignedAfter, spec.itemsKey, resourceID)

			rawOtherAssigned, err := spec.list(wp, otherWS.ID, `{"assigned":true}`)
			if err != nil {
				t.Fatalf("list other workspace assigned=true: %v", err)
			}
			assertWorkspaceResourcePage(t, rawOtherAssigned, spec.itemsKey, resourceID)
		})
	}
}

func TestWorkspacePersisterGetWorkspaceDesigns_PreservesResolvedAliasesAndComponents(t *testing.T) {
	db := newWorkspaceSubresourceTestDB(t)
	wp := &WorkspacePersister{DB: db}
	mpp := &MesheryPatternPersister{DB: db}

	ws := &workspace.Workspace{
		ID:             mustUUID(t),
		Name:           "design-aliases-ws",
		Metadata:       core.Map{},
		OrganizationID: mustUUID(t),
	}
	if _, err := wp.SaveWorkspace(ws); err != nil {
		t.Fatalf("save workspace: %v", err)
	}

	aliasID := mustUUID(t)
	immediateParentID := mustUUID(t)
	resolvedParentID := mustUUID(t)
	relID := mustUUID(t)
	compID := mustUUID(t)
	designID := mustUUID(t)
	immediateRefPath := []string{"configuration", "spec", "template"}
	resolvedRefPath := []string{"configuration", "spec", "containers", "0"}

	patternDoc := designv1beta3.PatternFile{
		ID:            designID,
		Name:          "aliased-design",
		SchemaVersion: "designs.meshery.io/v1beta1",
		Version:       "0.0.1",
		Metadata: &designv1beta3.PatternFile_Metadata{
			ResolvedAliases: &map[string]corev1beta2.ResolvedAlias{
				aliasID.String(): {
					AliasComponentId:      aliasID,
					ImmediateParentId:     immediateParentID,
					ImmediateRefFieldPath: immediateRefPath,
					RelationshipId:        relID,
					ResolvedParentId:      resolvedParentID,
					ResolvedRefFieldPath:  resolvedRefPath,
				},
			},
		},
		Components: []*componentv1beta2.ComponentDefinition{
			{
				ID:            compID,
				SchemaVersion: "components.meshery.io/v1beta1",
				Version:       "v1.0.0",
				DisplayName:   "nginx",
				ModelReference: modelv1beta1.ModelReference{
					Name: "kubernetes",
				},
				Component: componentv1beta2.Component{
					Kind:    "Deployment",
					Version: "apps/v1",
				},
			},
		},
	}

	rawPatternFile, err := json.Marshal(patternDoc)
	if err != nil {
		t.Fatalf("marshal pattern doc: %v", err)
	}

	if _, err := mpp.SaveMesheryPattern(&MesheryPattern{
		ID:          &designID,
		Name:        "aliased-design",
		PatternFile: string(rawPatternFile),
	}); err != nil {
		t.Fatalf("save pattern: %v", err)
	}

	if _, err := wp.AddDesignToWorkspace(ws.ID, designID); err != nil {
		t.Fatalf("assign design: %v", err)
	}

	wantAlias := core.ResolvedAlias{
		AliasComponentId:      aliasID,
		ImmediateParentId:     immediateParentID,
		ImmediateRefFieldPath: immediateRefPath,
		RelationshipId:        relID,
		ResolvedParentId:      resolvedParentID,
		ResolvedRefFieldPath:  resolvedRefPath,
	}

	assertDesignPage := func(raw []byte) {
		t.Helper()
		var page workspace.MesheryDesignPage
		if err := json.Unmarshal(raw, &page); err != nil {
			t.Fatalf("decode design page %s: %v", raw, err)
		}
		if page.TotalCount != 1 || len(page.Designs) != 1 {
			t.Fatalf("got (totalCount=%d, len=%d), want (1, 1)", page.TotalCount, len(page.Designs))
		}
		gotDesign := page.Designs[0]
		if gotDesign.PatternFile == nil {
			t.Fatal("expected PatternFile to be populated, got nil")
		}
		if len(gotDesign.PatternFile.Components) != 1 {
			t.Fatalf("len(Components) = %d, want 1", len(gotDesign.PatternFile.Components))
		}
		if gotDesign.PatternFile.Components[0].DisplayName != "nginx" || gotDesign.PatternFile.Components[0].Component.Kind != "Deployment" {
			t.Errorf("unexpected component %+v", gotDesign.PatternFile.Components[0])
		}
		if gotDesign.PatternFile.Metadata == nil || gotDesign.PatternFile.Metadata.ResolvedAliases == nil {
			t.Fatal("expected Metadata.ResolvedAliases to be preserved, got nil")
		}
		gotAlias, ok := (*gotDesign.PatternFile.Metadata.ResolvedAliases)[aliasID.String()]
		if !ok {
			t.Fatalf("missing alias key %s in %+v", aliasID, *gotDesign.PatternFile.Metadata.ResolvedAliases)
		}
		if !reflect.DeepEqual(gotAlias, wantAlias) {
			t.Errorf("resolved alias = %#v, want %#v", gotAlias, wantAlias)
		}
	}

	rawAssigned, err := wp.GetWorkspaceDesigns(ws.ID, "", "", "0", "10", `{"assigned":true}`, nil)
	if err != nil {
		t.Fatalf("get assigned designs: %v", err)
	}
	assertDesignPage(rawAssigned)

	if err := db.Table("workspaces_designs_mappings").
		Where("workspace_id = ? AND design_id = ?", ws.ID, designID).
		Delete(&softDeleteWorkspaceMapping{}).Error; err != nil {
		t.Fatalf("soft-delete design mapping: %v", err)
	}

	rawUnassigned, err := wp.GetWorkspaceDesigns(ws.ID, "", "", "0", "10", `{"assigned":false}`, nil)
	if err != nil {
		t.Fatalf("get unassigned designs: %v", err)
	}
	assertDesignPage(rawUnassigned)
}

func TestWorkspacePersisterGetWorkspaceDesigns_VisibilityFilter(t *testing.T) {
	db := newWorkspaceSubresourceTestDB(t)
	wp := &WorkspacePersister{DB: db}
	mpp := &MesheryPatternPersister{DB: db}

	ws := &workspace.Workspace{
		ID:             mustUUID(t),
		Name:           "design-visibility-ws",
		Metadata:       core.Map{},
		OrganizationID: mustUUID(t),
	}
	if _, err := wp.SaveWorkspace(ws); err != nil {
		t.Fatalf("save workspace: %v", err)
	}

	seeded := map[string]string{
		"private-design":   Private,
		"public-design":    Public,
		"published-design": Published,
	}
	for name, visibility := range seeded {
		id := mustUUID(t)
		if _, err := mpp.SaveMesheryPattern(&MesheryPattern{
			ID:          &id,
			Name:        name,
			PatternFile: persisterTestDesign,
			Visibility:  visibility,
		}); err != nil {
			t.Fatalf("save %s design: %v", visibility, err)
		}
		if _, err := wp.AddDesignToWorkspace(ws.ID, id); err != nil {
			t.Fatalf("assign %s design: %v", visibility, err)
		}
	}

	cases := []struct {
		name       string
		visibility []string
		want       int
	}{
		{name: "omitted visibility returns all assigned designs", visibility: nil, want: 3},
		{name: "private only", visibility: []string{Private}, want: 1},
		{name: "public only", visibility: []string{Public}, want: 1},
		{name: "published only", visibility: []string{Published}, want: 1},
		{name: "private and published", visibility: []string{Private, Published}, want: 2},
		{name: "unknown visibility returns none", visibility: []string{"shared"}, want: 0},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := wp.GetWorkspaceDesigns(ws.ID, "", "", "0", "1", `{"assigned":true}`, tc.visibility)
			if err != nil {
				t.Fatalf("get workspace designs: %v", err)
			}
			var page workspace.MesheryDesignPage
			if err := json.Unmarshal(raw, &page); err != nil {
				t.Fatalf("decode design page %s: %v", raw, err)
			}
			if page.TotalCount != tc.want {
				t.Errorf("totalCount = %d, want %d", page.TotalCount, tc.want)
			}
			wantOnPage := tc.want
			if wantOnPage > 1 {
				wantOnPage = 1
			}
			if len(page.Designs) != wantOnPage {
				t.Errorf("len(designs) = %d, want %d", len(page.Designs), wantOnPage)
			}
			for _, d := range page.Designs {
				want, ok := seeded[d.Name]
				if !ok {
					t.Errorf("unexpected design %q", d.Name)
					continue
				}
				if len(tc.visibility) == 0 {
					continue
				}
				allowed := false
				for _, v := range tc.visibility {
					if v == want {
						allowed = true
						break
					}
				}
				if !allowed {
					t.Errorf("design %q with visibility %q returned for visibility filter %v", d.Name, want, tc.visibility)
				}
			}
		})
	}
}

func TestSchemaMesheryPatterns_HandlesNilAndMalformedPatternFile(t *testing.T) {
	var logBuf bytes.Buffer
	prevOut := logrus.StandardLogger().Out
	logrus.SetOutput(&logBuf)
	defer logrus.SetOutput(prevOut)

	emptyID := mustUUID(t)
	badID := mustUUID(t)

	got, err := schemaMesheryPatterns([]*MesheryPattern{
		nil,
		{ID: &emptyID, Name: "empty-file", PatternFile: ""},
		{ID: &badID, Name: "malformed-file", PatternFile: ":::[invalid"},
	})
	if err != nil {
		t.Fatalf("schemaMesheryPatterns unexpected error: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("len(got) = %d, want 2 (nil entry skipped)", len(got))
	}
	if got[0].PatternFile != nil || got[1].PatternFile != nil {
		t.Errorf("expected nil PatternFile for empty/malformed inputs, got %+v", got)
	}
	logs := logBuf.String()
	if !strings.Contains(logs, badID.String()) {
		t.Errorf("expected warning log for malformed design %s, got %q", badID, logs)
	}
	if strings.Contains(logs, emptyID.String()) {
		t.Errorf("did not expect warning log for empty design %s, got %q", emptyID, logs)
	}
}

func TestWorkspacePersisterAssignUnassignLifecycle(t *testing.T) {
	for _, spec := range workspaceSubresourceSpecs {
		t.Run(spec.name, func(t *testing.T) {
			db := newWorkspaceSubresourceTestDB(t)
			wp := &WorkspacePersister{DB: db}

			ws := &workspace.Workspace{
				ID:             mustUUID(t),
				Name:           "lifecycle-ws",
				Metadata:       core.Map{},
				OrganizationID: mustUUID(t),
			}
			if _, err := wp.SaveWorkspace(ws); err != nil {
				t.Fatalf("save workspace: %v", err)
			}

			resourceID := spec.createItem(t, db)
			if _, err := spec.assign(wp, ws.ID, resourceID); err != nil {
				t.Fatalf("assign %s: %v", spec.name, err)
			}

			rawAssigned, err := spec.list(wp, ws.ID, `{"assigned":true}`)
			if err != nil {
				t.Fatalf("list assigned=true: %v", err)
			}
			assertWorkspaceResourcePage(t, rawAssigned, spec.itemsKey, resourceID)

			if _, err := spec.unassign(wp, ws.ID, resourceID); err != nil {
				t.Fatalf("unassign %s: %v", spec.name, err)
			}

			rawAssignedAfter, err := spec.list(wp, ws.ID, `{"assigned":true}`)
			if err != nil {
				t.Fatalf("list assigned=true after unassign: %v", err)
			}
			assertWorkspaceResourcePage(t, rawAssignedAfter, spec.itemsKey)

			rawUnassignedAfter, err := spec.list(wp, ws.ID, `{"assigned":false}`)
			if err != nil {
				t.Fatalf("list assigned=false after unassign: %v", err)
			}
			assertWorkspaceResourcePage(t, rawUnassignedAfter, spec.itemsKey, resourceID)
		})
	}
}

// TestDefaultLocalProviderSaveWorkspace_PersistsMetadata verifies that the
// metadata supplied in the create payload is persisted (regression for #25968).
func TestDefaultLocalProviderSaveWorkspace_PersistsMetadata(t *testing.T) {
	dbHandler := newWorkspaceTestDB(t)
	if err := dbHandler.AutoMigrate(&workspace.Workspace{}); err != nil {
		t.Fatalf("failed to auto-migrate schemas workspace: %v", err)
	}

	organizationID := uuid.Must(uuid.NewV4())
	provider := &DefaultLocalProvider{WorkspacePersister: &WorkspacePersister{DB: dbHandler}}

	raw, err := provider.SaveWorkspace(nil, &workspace.WorkspacePayload{
		Name:           "demo",
		OrganizationID: organizationID,
		Metadata:       core.Map{"team": "blue"},
	}, "", false)
	if err != nil {
		t.Fatalf("expected SaveWorkspace to succeed, got %v", err)
	}

	saved := workspace.Workspace{}
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatalf("failed to unmarshal saved workspace: %v", err)
	}
	if got := saved.Metadata["team"]; got != "blue" {
		t.Fatalf("response metadata[team]: got %v, want %q", got, "blue")
	}

	stored := workspace.Workspace{}
	if err := dbHandler.First(&stored, "id = ?", saved.ID).Error; err != nil {
		t.Fatalf("failed to read persisted workspace: %v", err)
	}
	if got := stored.Metadata["team"]; got != "blue" {
		t.Fatalf("persisted metadata[team]: got %v, want %q", got, "blue")
	}
}

// TestWorkspacePersisterUpdateWorkspace_Metadata verifies that an update replaces
// metadata when supplied and preserves the stored value when omitted (#25968).
func TestWorkspacePersisterUpdateWorkspace_Metadata(t *testing.T) {
	dbHandler := newWorkspaceTestDB(t)
	if err := dbHandler.AutoMigrate(&workspace.Workspace{}); err != nil {
		t.Fatalf("failed to auto-migrate schemas workspace: %v", err)
	}

	workspaceID := uuid.Must(uuid.NewV4())
	now := time.Now().UTC().Round(time.Second)
	ws := workspace.Workspace{
		ID:             workspaceID,
		CreatedAt:      now,
		UpdatedAt:      now,
		Name:           "Original Workspace",
		Metadata:       core.Map{"team": "green", "region": "east"},
		OrganizationID: uuid.Must(uuid.NewV4()),
	}
	if err := dbHandler.Create(&ws).Error; err != nil {
		t.Fatalf("failed to persist schemas workspace: %v", err)
	}

	persister := &WorkspacePersister{DB: dbHandler}

	// Metadata supplied -> replaced wholesale, not merged. The payload omits the
	// stored "region" key, so a replace drops it while a merge would keep it.
	updated, err := persister.UpdateWorkspace(workspaceID, &workspace.WorkspaceUpdatePayload{
		Name:     "renamed",
		Metadata: core.Map{"team": "red"},
	})
	if err != nil {
		t.Fatalf("expected update to succeed, got %v", err)
	}
	if got := updated.Metadata["team"]; got != "red" {
		t.Fatalf("after update with metadata: got %v, want %q", got, "red")
	}
	if _, ok := updated.Metadata["region"]; ok {
		t.Fatalf("after update with metadata: %q should be absent (replace, not merge), got %v", "region", updated.Metadata["region"])
	}

	// Metadata omitted -> preserved.
	preserved, err := persister.UpdateWorkspace(workspaceID, &workspace.WorkspaceUpdatePayload{
		Name: "renamed again",
	})
	if err != nil {
		t.Fatalf("expected update to succeed, got %v", err)
	}
	if got := preserved.Metadata["team"]; got != "red" {
		t.Fatalf("after update without metadata: got %v, want %q (should be preserved)", got, "red")
	}
	if _, ok := preserved.Metadata["region"]; ok {
		t.Fatalf("after update without metadata: %q should still be absent, got %v", "region", preserved.Metadata["region"])
	}
}

// TestWorkspacePersisterGetWorkspaces_ReturnsMetadata verifies that the listing
// conversion carries metadata into each AvailableWorkspace (#25968).
func TestWorkspacePersisterGetWorkspaces_ReturnsMetadata(t *testing.T) {
	dbHandler := newWorkspaceTestDB(t)
	if err := dbHandler.AutoMigrate(&workspace.Workspace{}); err != nil {
		t.Fatalf("failed to auto-migrate schemas workspace: %v", err)
	}

	organizationID := uuid.Must(uuid.NewV4())
	now := time.Now().UTC().Round(time.Second)
	ws := workspace.Workspace{
		ID:             uuid.Must(uuid.NewV4()),
		CreatedAt:      now,
		UpdatedAt:      now,
		Name:           "demo",
		Metadata:       core.Map{"team": "blue"},
		OrganizationID: organizationID,
	}
	if err := dbHandler.Create(&ws).Error; err != nil {
		t.Fatalf("failed to persist schemas workspace: %v", err)
	}

	persister := &WorkspacePersister{DB: dbHandler}
	raw, err := persister.GetWorkspaces(organizationID.String(), "", "", "0", "10", "")
	if err != nil {
		t.Fatalf("expected GetWorkspaces to succeed, got %v", err)
	}

	page := workspace.WorkspacePage{}
	if err := json.Unmarshal(raw, &page); err != nil {
		t.Fatalf("failed to unmarshal workspace page: %v", err)
	}
	if len(page.Workspaces) != 1 {
		t.Fatalf("expected 1 workspace in listing, got %d", len(page.Workspaces))
	}
	if got := page.Workspaces[0].Metadata["team"]; got != "blue" {
		t.Fatalf("listing metadata[team]: got %v, want %q", got, "blue")
	}
}
