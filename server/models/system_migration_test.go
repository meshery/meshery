package models

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshkit/database"
	mkerrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/schemas/models/v1beta3/environment"
)

func assertResultsProfileIndex(t *testing.T, db *database.Handler) {
	t.Helper()
	var indexes []struct {
		Name   string
		Unique int
	}
	if err := db.Raw("PRAGMA index_list('meshery_results')").Scan(&indexes).Error; err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, idx := range indexes {
		if idx.Name == "idx_meshery_results_performance_profile" {
			found++
			if idx.Unique != 0 {
				t.Fatal("performance profile index must not be unique")
			}
		}
	}
	if found != 1 {
		t.Fatalf("expected one performance profile index, found %d: %+v", found, indexes)
	}
	var columns []struct{ Name string }
	if err := db.Raw("PRAGMA index_info('idx_meshery_results_performance_profile')").Scan(&columns).Error; err != nil {
		t.Fatal(err)
	}
	if len(columns) != 1 || columns[0].Name != "performance_profile" {
		t.Fatalf("index columns = %+v, want performance_profile only", columns)
	}
}

func TestMesheryResultsProfileIndexFreshUpgradeAndReset(t *testing.T) {
	db, err := database.New(database.Options{Engine: database.SQLITE, Filename: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	if err := AutoMigrateSystemTables(&db); err != nil {
		t.Fatal(err)
	}
	assertResultsProfileIndex(t, &db)

	// Simulate an existing database created before this index was introduced.
	if err := db.Exec("DROP INDEX idx_meshery_results_performance_profile").Error; err != nil {
		t.Fatal(err)
	}
	profile := &PerformanceProfile{ID: mustUUID(t), Name: "indexed", Owner: mustUUID(t)}
	if err := db.Create(profile).Error; err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := db.Exec("INSERT INTO meshery_results (id, name, performance_profile, test_start_time) VALUES (?, ?, ?, ?)",
			mustUUID(t), "run", profile.ID, time.Date(2026, 1, i+1, 0, 0, 0, 0, time.UTC)).Error; err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 2; i++ {
		if err := AutoMigrateSystemTables(&db); err != nil {
			t.Fatalf("upgrade run %d: %v", i+1, err)
		}
		assertResultsProfileIndex(t, &db)
	}
	var count int64
	if err := db.Table("meshery_results").Where("performance_profile = ?", profile.ID).Count(&count).Error; err != nil || count != 2 {
		t.Fatalf("existing results after upgrade: count=%d err=%v", count, err)
	}
	raw, err := (&PerformanceProfilePersister{DB: &db}).GetPerformanceProfiles("", "", "", 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	var page PerformanceProfilePage
	if err := json.Unmarshal(raw, &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Profiles) != 1 || page.Profiles[0].TotalResults != 2 {
		t.Fatalf("profile aggregates after upgrade: %s", raw)
	}

	var plan []struct{ Detail string }
	if err := db.Raw(`EXPLAIN QUERY PLAN SELECT id,
		(SELECT DATETIME(MAX(meshery_results.test_start_time)) FROM meshery_results WHERE performance_profile = performance_profiles.id),
		(SELECT COUNT(meshery_results.name) FROM meshery_results WHERE performance_profile = performance_profiles.id)
		FROM performance_profiles ORDER BY updated_at DESC LIMIT ?`, 10).Scan(&plan).Error; err != nil {
		t.Fatal(err)
	}
	used := 0
	for _, step := range plan {
		if strings.Contains(step.Detail, "idx_meshery_results_performance_profile") {
			used++
		}
	}
	if used != 2 {
		t.Fatalf("both profile aggregates must use the index: %+v", plan)
	}
	plan = nil
	if err := db.Raw("EXPLAIN QUERY PLAN SELECT * FROM meshery_results WHERE performance_profile = ? LIMIT ? OFFSET ?",
		profile.ID, 10, 0).Scan(&plan).Error; err != nil {
		t.Fatal(err)
	}
	if len(plan) == 0 || !strings.Contains(plan[0].Detail, "idx_meshery_results_performance_profile") {
		t.Fatalf("profile-scoped result page must use the index: %+v", plan)
	}

	// Same drop/re-migrate sequence used by the REST database reset handler.
	tables, err := db.Migrator().GetTables()
	if err != nil {
		t.Fatal(err)
	}
	for _, table := range tables {
		if table != "events" {
			if err := db.Migrator().DropTable(table); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := AutoMigrateSystemTables(&db); err != nil {
		t.Fatalf("re-migrate after reset: %v", err)
	}
	assertResultsProfileIndex(t, &db)
}

func TestMesheryResultsProfileIndexReportsFailure(t *testing.T) {
	db, err := database.New(database.Options{Engine: database.SQLITE, Filename: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	if err := migrateMesheryResultsProfileIndex(&db); err == nil || mkerrors.GetCode(err) != ErrResultsProfileIndexCode {
		t.Fatalf("index creation on a missing table must return ErrResultsProfileIndex, got %v", err)
	}
}

func TestWorkspaceDesignMappingIndexFreshUpgradeAndReset(t *testing.T) {
	db, err := database.New(database.Options{Engine: database.SQLITE, Filename: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	if err := AutoMigrateSystemTables(&db); err != nil {
		t.Fatal(err)
	}
	const index = "idx_workspaces_designs_mappings_workspace_design"
	assertIndex := func() {
		t.Helper()
		var indexes []struct {
			Name   string
			Unique int
		}
		if err := db.Raw("PRAGMA index_list('workspaces_designs_mappings')").Scan(&indexes).Error; err != nil {
			t.Fatal(err)
		}
		found := 0
		for _, idx := range indexes {
			if idx.Name == index {
				found++
				if idx.Unique != 0 {
					t.Fatal("mapping index must not be unique")
				}
			}
		}
		if found != 1 {
			t.Fatalf("expected one %s, got %+v", index, indexes)
		}
		var columns []struct{ Name string }
		if err := db.Raw("PRAGMA index_info('idx_workspaces_designs_mappings_workspace_design')").Scan(&columns).Error; err != nil {
			t.Fatal(err)
		}
		if len(columns) != 2 || columns[0].Name != "workspace_id" || columns[1].Name != "design_id" {
			t.Fatalf("mapping index columns: %+v", columns)
		}
	}
	assertIndex()

	// Simulate an older populated database, including a legacy duplicate and a soft-deleted row.
	if err := db.Exec("DROP INDEX " + index).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("DROP INDEX IF EXISTS idx_ws_design_mappings_active_unique").Error; err != nil {
		t.Fatal(err)
	}
	ws, design, other := mustUUID(t), mustUUID(t), mustUUID(t)
	for _, row := range []struct {
		design  uuid.UUID
		deleted interface{}
	}{{design, nil}, {design, nil}, {other, "2026-01-01 00:00:00"}} {
		if err := db.Exec("INSERT INTO workspaces_designs_mappings (id, workspace_id, design_id, deleted_at) VALUES (?, ?, ?, ?)",
			mustUUID(t), ws, row.design, row.deleted).Error; err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 2; i++ {
		if err := AutoMigrateSystemTables(&db); err != nil {
			t.Fatalf("upgrade %d: %v", i, err)
		}
		assertIndex()
	}
	var count int64
	if err := db.Table("workspaces_designs_mappings").Where("workspace_id = ? AND design_id = ?", ws, design).Count(&count).Error; err != nil || count != 2 {
		t.Fatalf("duplicates after upgrade: count=%d err=%v", count, err)
	}
	if err := db.Table("workspaces_designs_mappings").Where("workspace_id = ?", ws).Count(&count).Error; err != nil || count != 3 {
		t.Fatalf("soft-deleted row after upgrade: count=%d err=%v", count, err)
	}

	// Both REST reset and GraphQL hard reset use this drop/re-migrate entry point.
	tables, err := db.Migrator().GetTables()
	if err != nil {
		t.Fatal(err)
	}
	for _, table := range tables {
		if table != "events" {
			if err := db.Migrator().DropTable(table); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := AutoMigrateSystemTables(&db); err != nil {
		t.Fatal(err)
	}
	assertIndex()
}

func TestWorkspaceDesignMappingIndexReportsFailure(t *testing.T) {
	db, err := database.New(database.Options{Engine: database.SQLITE, Filename: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	if err := migrateWorkspaceDesignMappingIndex(&db); err == nil || mkerrors.GetCode(err) != ErrWorkspaceDesignMappingIndexCode {
		t.Fatalf("index creation on missing table: %v", err)
	}
}

// indirectType returns the struct type behind a model entry, whether it was
// registered as a value or a pointer.
func indirectType(m interface{}) reflect.Type {
	t := reflect.TypeOf(m)
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t
}

// TestSystemDatabaseModelsCoversResetJoinTables pins the invariant that broke
// the database-reset path: the shared migration list MUST include the tables
// ConnectionPersister.GetConnections LEFT JOINs. A reset that re-migrated a
// subset missing environment_connection_mappings left GET
// /api/integrations/connections returning HTTP 500 (meshery-server-1032) until a
// restart. Since all three migration sites now source this one list, asserting
// membership here guards every site at once.
func TestSystemDatabaseModelsCoversResetJoinTables(t *testing.T) {
	present := map[reflect.Type]bool{}
	for _, m := range SystemDatabaseModels() {
		present[indirectType(m)] = true
	}

	required := []reflect.Type{
		reflect.TypeOf(connections.Connection{}),
		reflect.TypeOf(environment.Environment{}),
		reflect.TypeOf(environment.EnvironmentConnectionMapping{}),
	}
	for _, rt := range required {
		if !present[rt] {
			t.Errorf("SystemDatabaseModels() is missing %s; a reset re-migrating this list would drop the table and 500 GetConnections", rt)
		}
	}
}

// TestAutoMigrateSystemTablesSurvivesConnectionsQuery reproduces the reset-path
// regression at the layer the bug lived: after AutoMigrateSystemTables runs on a
// fresh database (exactly what the reset handler now does after dropping every
// table), GetConnections - which LEFT JOINs environment_connection_mappings -
// must succeed rather than error on a missing table. Before the migration list
// was unified this query returned "no such table: environment_connection_mappings".
func TestAutoMigrateSystemTablesSurvivesConnectionsQuery(t *testing.T) {
	db, err := database.New(database.Options{Engine: database.SQLITE, Filename: ":memory:"})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}

	if err := AutoMigrateSystemTables(&db); err != nil {
		t.Fatalf("AutoMigrateSystemTables: %v", err)
	}

	for _, table := range []string{"connections", "environments", "environment_connection_mappings"} {
		if !db.Migrator().HasTable(table) {
			t.Fatalf("AutoMigrateSystemTables did not create the %q table", table)
		}
	}

	if !db.Migrator().HasColumn("environments", "purpose") {
		t.Fatalf("AutoMigrateSystemTables did not create the \"purpose\" column on environments table")
	}

	// The environment_connection_mappings join only runs when the page holds at
	// least one connection, so seed a row - otherwise an empty page short-
	// circuits the join and the missing-table regression would slip through.
	conn := connections.Connection{ID: uuid.Must(uuid.NewV4()), Name: "regression-fixture", Kind: "test"}
	if err := db.Table("connections").Create(&conn).Error; err != nil {
		t.Fatalf("seed a connection row: %v", err)
	}

	cp := &ConnectionPersister{DB: &db}
	page, err := cp.GetConnections("", "", 0, 10, "", nil, nil, nil, "")
	if err != nil {
		t.Fatalf("GetConnections after reset migration errored (the 500 regression): %v", err)
	}
	if page.TotalCount != 1 {
		t.Fatalf("expected the seeded connection on the page, got TotalCount=%d", page.TotalCount)
	}
}

// TestAutoMigrateSystemTablesIndexesEventQueries pins the indexes behind the
// Notification Center queries. events.Event comes from meshkit without these
// index tags, so AutoMigrateSystemTables creates them itself; dropping that
// step would leave GetEvents and getCountBySeverity without them. Migrating
// twice mirrors a boot followed by a reset, which must not fail on indexes
// that already exist.
func TestAutoMigrateSystemTablesIndexesEventQueries(t *testing.T) {
	db, err := database.New(database.Options{Engine: database.SQLITE, Filename: ":memory:"})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}

	for i := 0; i < 2; i++ {
		if err := AutoMigrateSystemTables(&db); err != nil {
			t.Fatalf("AutoMigrateSystemTables run %d: %v", i+1, err)
		}
	}

	for _, index := range []string{"idx_events_owner_created_at", "idx_events_owner_status_severity", "idx_events_open_correlation_key"} {
		if !db.Migrator().HasIndex("events", index) {
			t.Errorf("AutoMigrateSystemTables did not create the %q index", index)
		}
	}

	var plan []struct{ Detail string }
	err = db.Raw("EXPLAIN QUERY PLAN SELECT severity, count(severity) as count FROM events WHERE status = ? AND (owner = ? OR owner = ?) GROUP BY severity",
		"unread", "owner-a", "owner-b").Scan(&plan).Error
	if err != nil {
		t.Fatalf("explain the severity count query: %v", err)
	}
	for _, step := range plan {
		if strings.Contains(step.Detail, "idx_events_owner_status_severity") {
			return
		}
	}
	t.Fatalf("the severity count query does not use idx_events_owner_status_severity; plan: %+v", plan)
}

// TestAutoMigrateSystemTablesMigratesPurposeOnExistingTable reproduces the migration
// scenario where an existing database created before the purpose column was introduced
// (e.g. v1beta1 Environment schema on stable-v1.0.76) undergoes migration. AutoMigrateSystemTables
// must add the purpose column, and pre-existing rows with empty purpose must be read
// without error and evaluate to non-administrative / user.
func TestAutoMigrateSystemTablesMigratesPurposeOnExistingTable(t *testing.T) {
	db, err := database.New(database.Options{Engine: database.SQLITE, Filename: ":memory:"})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}

	// Create legacy environments table without the purpose column (matching stable-v1.0.76 schema)
	legacyDDL := "CREATE TABLE `environments` (`id` text,`name` text,`description` text,`organization_id` text,`owner` text,`created_at` datetime,`metadata` text,`updated_at` datetime,`deleted_at` datetime,PRIMARY KEY (`id`));"
	if err := db.Exec(legacyDDL).Error; err != nil {
		t.Fatalf("create legacy environments table: %v", err)
	}

	// Seed pre-existing environment with no purpose column
	envID := uuid.Must(uuid.NewV4()).String()
	insertSQL := "INSERT INTO `environments` (`id`, `name`, `description`, `organization_id`) VALUES (?, ?, ?, ?);"
	if err := db.Exec(insertSQL, envID, "legacy-env", "legacy description", uuid.Must(uuid.NewV4()).String()).Error; err != nil {
		t.Fatalf("seed legacy environment: %v", err)
	}

	if db.Migrator().HasColumn("environments", "purpose") {
		t.Fatal("expected purpose column to not exist prior to migration")
	}

	// Run migration
	if err := AutoMigrateSystemTables(&db); err != nil {
		t.Fatalf("AutoMigrateSystemTables on legacy database failed: %v", err)
	}

	if !db.Migrator().HasColumn("environments", "purpose") {
		t.Fatal("AutoMigrateSystemTables did not add purpose column to existing environments table")
	}

	// Read back the pre-existing row
	var migratedEnv environment.Environment
	if err := db.Table("environments").Where("id = ?", envID).First(&migratedEnv).Error; err != nil {
		t.Fatalf("read migrated environment: %v", err)
	}

	if migratedEnv.Purpose != "" && migratedEnv.Purpose != environment.EnvironmentPurposeUser {
		t.Fatalf("expected legacy row to read empty or default user Purpose, got %q", migratedEnv.Purpose)
	}
	if migratedEnv.IsAdministrative() {
		t.Fatal("legacy row must not evaluate as administrative")
	}
	if got := migratedEnv.EffectivePurpose(); got != environment.EnvironmentPurposeUser {
		t.Fatalf("expected EffectivePurpose() to be %q, got %q", environment.EnvironmentPurposeUser, got)
	}
}

// TestAutoMigrateSystemTablesIndexesMeshSyncQueries verifies that AutoMigrateSystemTables
// creates the MeshSync composite indexes idempotently across repeated migrations and that
// SQLite's query planner uses them on GraphQL / MeshSync lookup queries.
func TestAutoMigrateSystemTablesIndexesMeshSyncQueries(t *testing.T) {
	db, err := database.New(database.Options{Engine: database.SQLITE, Filename: ":memory:"})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}

	for i := 0; i < 2; i++ {
		if err := AutoMigrateSystemTables(&db); err != nil {
			t.Fatalf("AutoMigrateSystemTables run %d: %v", i+1, err)
		}
	}

	expectedIndexes := []struct {
		table string
		name  string
	}{
		{"kubernetes_resources", "idx_kubernetes_resources_cluster_id_kind"},
		{"kubernetes_resource_object_meta", "idx_kubernetes_resource_object_meta_namespace_name"},
		{"kubernetes_key_values", "idx_kubernetes_key_values_id_kind"},
	}
	for _, idx := range expectedIndexes {
		if !db.Migrator().HasIndex(idx.table, idx.name) {
			t.Errorf("AutoMigrateSystemTables did not create index %q on %q", idx.name, idx.table)
		}
	}

	planQueries := []struct {
		name          string
		sql           string
		expectedIndex string
	}{
		{
			name:          "kubernetes_resources cluster_id and kind lookup",
			sql:           "EXPLAIN QUERY PLAN SELECT id FROM kubernetes_resources WHERE cluster_id IN ('c1', 'c2') AND kind = 'Pod'",
			expectedIndex: "idx_kubernetes_resources_cluster_id_kind",
		},
		{
			name:          "kubernetes_resource_object_meta namespace and name lookup",
			sql:           "EXPLAIN QUERY PLAN SELECT id FROM kubernetes_resource_object_meta WHERE namespace = 'istio-system' AND name = 'istiod'",
			expectedIndex: "idx_kubernetes_resource_object_meta_namespace_name",
		},
		{
			name:          "kubernetes_key_values id and kind lookup",
			sql:           "EXPLAIN QUERY PLAN SELECT id, kind FROM kubernetes_key_values WHERE id = 'res-1' AND kind = 'label'",
			expectedIndex: "idx_kubernetes_key_values_id_kind",
		},
		{
			name:          "joined kubernetes_resources and kubernetes_resource_object_meta lookup",
			sql:           "EXPLAIN QUERY PLAN SELECT kr.id FROM kubernetes_resources kr WHERE kr.cluster_id IN ('c1', 'c2') AND kr.kind = 'Pod' AND EXISTS (SELECT 1 FROM kubernetes_resource_object_meta om WHERE om.id = kr.id AND om.namespace IN ('istio-system'))",
			expectedIndex: "idx_kubernetes_resources_cluster_id_kind",
		},
	}

	for _, pq := range planQueries {
		t.Run(pq.name, func(t *testing.T) {
			var plan []struct{ Detail string }
			if err := db.Raw(pq.sql).Scan(&plan).Error; err != nil {
				t.Fatalf("explain %s: %v", pq.name, err)
			}
			matched := false
			for _, step := range plan {
				if strings.Contains(step.Detail, pq.expectedIndex) {
					matched = true
					break
				}
			}
			if !matched {
				t.Fatalf("%s did not use expected index %q; plan: %+v", pq.name, pq.expectedIndex, plan)
			}
		})
	}
}
