package models

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/meshery/meshkit/database"
	mkerrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/schemas/models/core"
	"github.com/meshery/schemas/models/v1beta3/environment"
)

const workspaceEnvironmentMappingIndex = "idx_workspaces_environments_mappings_workspace_environment"

func assertWorkspaceEnvironmentMappingIndex(t *testing.T, db *database.Handler) {
	t.Helper()
	var indexes []struct {
		Name   string
		Unique int
	}
	if err := db.Raw("PRAGMA index_list('workspaces_environments_mappings')").Scan(&indexes).Error; err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, idx := range indexes {
		if idx.Name == workspaceEnvironmentMappingIndex {
			found++
			if idx.Unique != 0 {
				t.Fatal("environment mapping index must not be unique")
			}
		}
	}
	if found != 1 {
		t.Fatalf("expected one %s, got %+v", workspaceEnvironmentMappingIndex, indexes)
	}
	var columns []struct{ Name string }
	if err := db.Raw("PRAGMA index_info('" + workspaceEnvironmentMappingIndex + "')").Scan(&columns).Error; err != nil {
		t.Fatal(err)
	}
	if len(columns) != 2 || columns[0].Name != "workspace_id" || columns[1].Name != "environment_id" {
		t.Fatalf("mapping index columns: %+v", columns)
	}
}

func newWorkspaceEnvironmentIndexTestDB(t *testing.T) *database.Handler {
	t.Helper()
	db, err := database.New(database.Options{Engine: database.SQLITE, Filename: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if sqlDB, err := db.DB.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	return &db
}

func saveIndexTestEnvironment(t *testing.T, db *database.Handler, name string, deletedAt *time.Time) core.Uuid {
	t.Helper()
	env := &environment.Environment{
		ID:          mustUUID(t),
		Name:        name,
		Description: name + " description",
		CreatedAt:   time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		UpdatedAt:   time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
	}
	if deletedAt != nil {
		env.DeletedAt = core.NullTime{Time: *deletedAt, Valid: true}
	}
	if _, err := (&EnvironmentPersister{DB: db}).SaveEnvironment(env); err != nil {
		t.Fatalf("save environment %q: %v", name, err)
	}
	return env.ID
}

func insertIndexTestMapping(t *testing.T, db *database.Handler, workspaceID, environmentID core.Uuid, deletedAt *time.Time) {
	t.Helper()
	if err := db.Exec(
		"INSERT INTO workspaces_environments_mappings (id, workspace_id, environment_id, created_at, updated_at, deleted_at) VALUES (?, ?, ?, ?, ?, ?)",
		mustUUID(t), workspaceID, environmentID, time.Now(), time.Now(), deletedAt,
	).Error; err != nil {
		t.Fatalf("insert mapping: %v", err)
	}
}

type workspaceEnvironmentIndexFixture struct {
	db        *database.Handler
	wp        *WorkspacePersister
	workspace core.Uuid
	otherWS   core.Uuid

	alphaAssigned  core.Uuid
	betaAssigned   core.Uuid
	gammaUnassign  core.Uuid
	deltaSoftDel   core.Uuid
	epsilonOtherWS core.Uuid
	zetaDeletedEnv core.Uuid
}

func seedWorkspaceEnvironmentIndexFixture(t *testing.T) *workspaceEnvironmentIndexFixture {
	t.Helper()
	db := newWorkspaceEnvironmentIndexTestDB(t)
	if err := AutoMigrateSystemTables(db); err != nil {
		t.Fatal(err)
	}
	// Build the pre-index database layout this issue upgrades from.
	if err := db.Exec("DROP INDEX IF EXISTS " + workspaceEnvironmentMappingIndex).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("DROP INDEX IF EXISTS idx_ws_env_mappings_active_unique").Error; err != nil {
		t.Fatal(err)
	}
	f := &workspaceEnvironmentIndexFixture{
		db:        db,
		wp:        &WorkspacePersister{DB: db},
		workspace: mustUUID(t),
		otherWS:   mustUUID(t),
	}
	f.alphaAssigned = saveIndexTestEnvironment(t, db, "alpha assigned", nil)
	f.betaAssigned = saveIndexTestEnvironment(t, db, "beta assigned", nil)
	f.gammaUnassign = saveIndexTestEnvironment(t, db, "gamma unassigned", nil)
	f.deltaSoftDel = saveIndexTestEnvironment(t, db, "delta soft-deleted mapping", nil)
	f.epsilonOtherWS = saveIndexTestEnvironment(t, db, "epsilon other workspace", nil)
	softDeleted := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	f.zetaDeletedEnv = saveIndexTestEnvironment(t, db, "zeta deleted environment", &softDeleted)

	insertIndexTestMapping(t, db, f.workspace, f.alphaAssigned, nil)
	// Legacy duplicate active mapping, permissible because this fixture drops both mapping indexes to model the pre-index schema.
	insertIndexTestMapping(t, db, f.workspace, f.betaAssigned, nil)
	insertIndexTestMapping(t, db, f.workspace, f.betaAssigned, nil)
	insertIndexTestMapping(t, db, f.workspace, f.deltaSoftDel, &softDeleted)
	insertIndexTestMapping(t, db, f.otherWS, f.epsilonOtherWS, nil)
	return f
}

type workspaceEnvironmentListing struct {
	Page         int                       `json:"page"`
	PageSize     int                       `json:"pageSize"`
	TotalCount   int                       `json:"totalCount"`
	Environments []environment.Environment `json:"environments"`
}

func decodeWorkspaceEnvironmentListing(t *testing.T, raw []byte) workspaceEnvironmentListing {
	t.Helper()
	var listing workspaceEnvironmentListing
	if err := json.Unmarshal(raw, &listing); err != nil {
		t.Fatalf("decode listing %s: %v", raw, err)
	}
	return listing
}

func environmentIDs(listing workspaceEnvironmentListing) []string {
	ids := make([]string, len(listing.Environments))
	for i, env := range listing.Environments {
		ids[i] = env.ID.String()
	}
	return ids
}

func TestWorkspaceEnvironmentMappingIndexMigration(t *testing.T) {
	db := newWorkspaceEnvironmentIndexTestDB(t)
	if err := AutoMigrateSystemTables(db); err != nil {
		t.Fatal(err)
	}
	assertWorkspaceEnvironmentMappingIndex(t, db)

	// Upgrade a populated pre-index database that contains duplicate and soft-deleted rows.
	f := seedWorkspaceEnvironmentIndexFixture(t)
	var activeDuplicates int64
	if err := f.db.Table("workspaces_environments_mappings").
		Where("workspace_id = ? AND environment_id = ? AND deleted_at IS NULL", f.workspace, f.betaAssigned).
		Count(&activeDuplicates).Error; err != nil || activeDuplicates != 2 {
		t.Fatalf("pre-upgrade duplicate rows: count=%d err=%v", activeDuplicates, err)
	}
	for i := 0; i < 2; i++ {
		if err := AutoMigrateSystemTables(f.db); err != nil {
			t.Fatalf("upgrade %d: %v", i+1, err)
		}
		assertWorkspaceEnvironmentMappingIndex(t, f.db)
	}
	var count int64
	if err := f.db.Table("workspaces_environments_mappings").
		Where("workspace_id = ? AND environment_id = ?", f.workspace, f.betaAssigned).
		Count(&count).Error; err != nil || count != 2 {
		t.Fatalf("duplicates after upgrade: count=%d err=%v", count, err)
	}
	if err := f.db.Table("workspaces_environments_mappings").
		Where("workspace_id = ?", f.workspace).Count(&count).Error; err != nil || count != 4 {
		t.Fatalf("mappings after upgrade: count=%d err=%v", count, err)
	}
	if err := f.db.Table("workspaces_environments_mappings").
		Where("workspace_id = ? AND deleted_at IS NOT NULL", f.workspace).Count(&count).Error; err != nil || count != 2 {
		t.Fatalf("soft-deleted mappings after upgrade: count=%d err=%v", count, err)
	}
	// The partial unique index rejects a second active mapping row for the same pair.
	err := f.db.Exec(
		"INSERT INTO workspaces_environments_mappings (id, workspace_id, environment_id, created_at, updated_at, deleted_at) VALUES (?, ?, ?, ?, ?, NULL)",
		mustUUID(t), f.workspace, f.betaAssigned, time.Now(), time.Now(),
	).Error
	if err == nil || !isUniqueViolation(err) {
		t.Fatalf("duplicate active insert error = %v, want unique violation", err)
	}

	// Both database reset paths drop every table and re-migrate through AutoMigrateSystemTables.
	tables, err := f.db.Migrator().GetTables()
	if err != nil {
		t.Fatal(err)
	}
	for _, table := range tables {
		if table != "events" {
			if err := f.db.Migrator().DropTable(table); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := AutoMigrateSystemTables(f.db); err != nil {
		t.Fatalf("re-migrate after reset: %v", err)
	}
	assertWorkspaceEnvironmentMappingIndex(t, f.db)
}

func TestWorkspaceEnvironmentMappingIndexQuerySemantics(t *testing.T) {
	f := seedWorkspaceEnvironmentIndexFixture(t)
	type listingCase struct {
		name      string
		filter    string
		search    string
		order     string
		page      string
		pageSize  string
		wantIDs   []string
		wantTotal int
	}
	assignedIDs := map[string]bool{f.alphaAssigned.String(): true, f.betaAssigned.String(): true}
	unassignedIDs := map[string]bool{f.gammaUnassign.String(): true, f.deltaSoftDel.String(): true, f.epsilonOtherWS.String(): true}
	ordered := func(names ...string) []string { return names }
	cases := []listingCase{
		{name: "assigned", filter: `{"assigned":true}`, search: "", order: "name asc", page: "0", pageSize: "10", wantTotal: 2, wantIDs: ordered(f.alphaAssigned.String(), f.betaAssigned.String())},
		{name: "unassigned", filter: `{"assigned":false}`, search: "", order: "name asc", page: "0", pageSize: "10", wantTotal: 3, wantIDs: ordered(f.deltaSoftDel.String(), f.epsilonOtherWS.String(), f.gammaUnassign.String())},
		{name: "default assigned", filter: "", search: "", order: "name asc", page: "0", pageSize: "10", wantTotal: 2, wantIDs: ordered(f.alphaAssigned.String(), f.betaAssigned.String())},
		{name: "search", filter: `{"assigned":false}`, search: "gamma", order: "name asc", page: "0", pageSize: "10", wantTotal: 1, wantIDs: ordered(f.gammaUnassign.String())},
		{name: "sort desc paginated", filter: `{"assigned":false}`, search: "", order: "name desc", page: "1", pageSize: "1", wantTotal: 3, wantIDs: ordered(f.epsilonOtherWS.String())},
		{name: "all", filter: `{"assigned":false}`, search: "", order: "name asc", page: "0", pageSize: "all", wantTotal: 3, wantIDs: ordered(f.deltaSoftDel.String(), f.epsilonOtherWS.String(), f.gammaUnassign.String())},
		{name: "deleted environments", filter: `{"assigned":false,"deletedAt":true}`, search: "", order: "name asc", page: "0", pageSize: "10", wantTotal: 1, wantIDs: ordered(f.zetaDeletedEnv.String())},
	}

	baseline := map[string][]byte{}
	for _, tc := range cases {
		raw, err := f.wp.GetWorkspaceEnvironments(f.workspace, tc.search, tc.order, tc.page, tc.pageSize, tc.filter)
		if err != nil {
			t.Fatalf("%s without index: %v", tc.name, err)
		}
		baseline[tc.name] = raw
	}

	if err := migrateWorkspaceEnvironmentMappingIndex(f.db); err != nil {
		t.Fatal(err)
	}
	assertWorkspaceEnvironmentMappingIndex(t, f.db)

	for _, tc := range cases {
		raw, err := f.wp.GetWorkspaceEnvironments(f.workspace, tc.search, tc.order, tc.page, tc.pageSize, tc.filter)
		if err != nil {
			t.Fatalf("%s with index: %v", tc.name, err)
		}
		if !bytes.Equal(raw, baseline[tc.name]) {
			t.Fatalf("%s response changed after indexing:\nbefore: %s\nafter:  %s", tc.name, baseline[tc.name], raw)
		}
		listing := decodeWorkspaceEnvironmentListing(t, raw)
		if listing.TotalCount != tc.wantTotal {
			t.Fatalf("%s total count = %d, want %d", tc.name, listing.TotalCount, tc.wantTotal)
		}
		got := environmentIDs(listing)
		if len(got) != len(tc.wantIDs) {
			t.Fatalf("%s ids = %v, want %v", tc.name, got, tc.wantIDs)
		}
		for i := range got {
			if got[i] != tc.wantIDs[i] {
				t.Fatalf("%s ids = %v, want %v", tc.name, got, tc.wantIDs)
			}
		}
		if len(listing.Environments) > 0 {
			for _, env := range listing.Environments {
				if tc.name == "assigned" && !assignedIDs[env.ID.String()] {
					t.Fatalf("assigned listing included unassigned environment %s", env.ID)
				}
				if tc.name == "unassigned" && !unassignedIDs[env.ID.String()] {
					t.Fatalf("unassigned listing included assigned environment %s", env.ID)
				}
			}
		}
	}
}

func TestWorkspaceEnvironmentMappingIndexQueryPlan(t *testing.T) {
	f := seedWorkspaceEnvironmentIndexFixture(t)
	if err := migrateWorkspaceEnvironmentMappingIndex(f.db); err != nil {
		t.Fatal(err)
	}
	queries := map[string]string{
		"assigned": `EXPLAIN QUERY PLAN SELECT * FROM environments AS e
			WHERE EXISTS (SELECT 1 FROM workspaces_environments_mappings AS wem WHERE e.id = wem.environment_id AND wem.workspace_id = ? AND wem.deleted_at IS NULL)
			AND e.deleted_at IS NULL ORDER BY updated_at DESC LIMIT 10`,
		"unassigned": `EXPLAIN QUERY PLAN SELECT * FROM environments AS e
			WHERE NOT EXISTS (SELECT 1 FROM workspaces_environments_mappings AS wem WHERE e.id = wem.environment_id AND wem.workspace_id = ? AND wem.deleted_at IS NULL)
			AND e.deleted_at IS NULL ORDER BY updated_at DESC LIMIT 10`,
	}
	for name, sql := range queries {
		var plan []struct{ Detail string }
		if err := f.db.Raw(sql, f.workspace).Scan(&plan).Error; err != nil {
			t.Fatalf("%s plan query: %v", name, err)
		}
		found := false
		for _, step := range plan {
			t.Logf("%s plan: %s", name, step.Detail)
			if strings.Contains(step.Detail, workspaceEnvironmentMappingIndex) {
				found = true
			}
		}
		if !found {
			t.Fatalf("%s query must use %s: %+v", name, workspaceEnvironmentMappingIndex, plan)
		}
	}
}

func TestWorkspaceEnvironmentMappingIndexStillCreatedWhenDesignIndexFails(t *testing.T) {
	db := newWorkspaceEnvironmentIndexTestDB(t)
	if err := AutoMigrateSystemTables(db); err != nil {
		t.Fatal(err)
	}
	const designIndex = "idx_workspaces_designs_mappings_workspace_design"
	for _, stmt := range []string{
		"DROP INDEX " + workspaceEnvironmentMappingIndex,
		"DROP INDEX " + designIndex,
		"CREATE TABLE " + designIndex + " (x INTEGER)",
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatal(err)
		}
	}

	err := AutoMigrateSystemTables(db)
	if err == nil || mkerrors.GetCode(err) != ErrWorkspaceDesignMappingIndexCode {
		t.Fatalf("AutoMigrateSystemTables must return ErrWorkspaceDesignMappingIndex, got %v", err)
	}
	assertWorkspaceEnvironmentMappingIndex(t, db)
}

func TestWorkspaceEnvironmentMappingIndexReportsFailure(t *testing.T) {
	db := newWorkspaceEnvironmentIndexTestDB(t)
	if err := migrateWorkspaceEnvironmentMappingIndex(db); err == nil || mkerrors.GetCode(err) != ErrWorkspaceEnvironmentMappingIndexCode {
		t.Fatalf("index creation on missing table: err=%v", err)
	}

	populated := newWorkspaceEnvironmentIndexTestDB(t)
	if err := AutoMigrateSystemTables(populated); err != nil {
		t.Fatal(err)
	}
	// A table sharing the index name makes CREATE INDEX fail during the full
	// migration, exercising the AutoMigrateSystemTables error propagation.
	if err := populated.Exec("DROP INDEX " + workspaceEnvironmentMappingIndex).Error; err != nil {
		t.Fatal(err)
	}
	if err := populated.Exec("CREATE TABLE " + workspaceEnvironmentMappingIndex + " (x INTEGER)").Error; err != nil {
		t.Fatal(err)
	}
	if err := AutoMigrateSystemTables(populated); err == nil || mkerrors.GetCode(err) != ErrWorkspaceEnvironmentMappingIndexCode {
		t.Fatalf("AutoMigrateSystemTables must propagate ErrWorkspaceEnvironmentMappingIndex, got %v", err)
	}
}
