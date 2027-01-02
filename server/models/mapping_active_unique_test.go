package models

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/schemas/models/core"
	"github.com/meshery/schemas/models/v1beta3/environment"
	"gorm.io/gorm"
)

type mappingTableTestCase struct {
	name   string
	table  string
	colA   string
	colB   string
	index  string
	add    func(*database.Handler, core.Uuid, core.Uuid) ([]byte, error)
	remove func(*database.Handler, core.Uuid, core.Uuid) ([]byte, error)
}

func allMappingTableCases() []mappingTableTestCase {
	return []mappingTableTestCase{
		{
			name:  "environment_connection",
			table: "environment_connection_mappings",
			colA:  "environment_id",
			colB:  "connection_id",
			index: "idx_env_conn_mappings_active_unique",
			add: func(db *database.Handler, a, b core.Uuid) ([]byte, error) {
				return (&EnvironmentPersister{DB: db}).AddConnectionToEnvironment(a, b)
			},
			remove: func(db *database.Handler, a, b core.Uuid) ([]byte, error) {
				return (&EnvironmentPersister{DB: db}).DeleteConnectionFromEnvironment(a, b)
			},
		},
		{
			name:  "workspace_environment",
			table: "workspaces_environments_mappings",
			colA:  "workspace_id",
			colB:  "environment_id",
			index: "idx_ws_env_mappings_active_unique",
			add: func(db *database.Handler, a, b core.Uuid) ([]byte, error) {
				return (&WorkspacePersister{DB: db}).AddEnvironmentToWorkspace(a, b)
			},
			remove: func(db *database.Handler, a, b core.Uuid) ([]byte, error) {
				return (&WorkspacePersister{DB: db}).DeleteEnvironmentFromWorkspace(a, b)
			},
		},
		{
			name:  "workspace_design",
			table: "workspaces_designs_mappings",
			colA:  "workspace_id",
			colB:  "design_id",
			index: "idx_ws_design_mappings_active_unique",
			add: func(db *database.Handler, a, b core.Uuid) ([]byte, error) {
				return (&WorkspacePersister{DB: db}).AddDesignToWorkspace(a, b)
			},
			remove: func(db *database.Handler, a, b core.Uuid) ([]byte, error) {
				return (&WorkspacePersister{DB: db}).DeleteDesignFromWorkspace(a, b)
			},
		},
		{
			name:  "workspace_view",
			table: "workspaces_views_mappings",
			colA:  "workspace_id",
			colB:  "view_id",
			index: "idx_ws_view_mappings_active_unique",
			add: func(db *database.Handler, a, b core.Uuid) ([]byte, error) {
				return (&WorkspacePersister{DB: db}).AddViewToWorkspace(a, b)
			},
			remove: func(db *database.Handler, a, b core.Uuid) ([]byte, error) {
				return (&WorkspacePersister{DB: db}).DeleteViewFromWorkspace(a, b)
			},
		},
		{
			name:  "workspace_team",
			table: "workspaces_teams_mappings",
			colA:  "workspace_id",
			colB:  "team_id",
			index: "idx_ws_team_mappings_active_unique",
			add: func(db *database.Handler, a, b core.Uuid) ([]byte, error) {
				return (&WorkspacePersister{DB: db}).AddTeamToWorkspace(a, b)
			},
			remove: func(db *database.Handler, a, b core.Uuid) ([]byte, error) {
				return (&WorkspacePersister{DB: db}).DeleteTeamFromWorkspace(a, b)
			},
		},
	}
}

func extractID(t *testing.T, payload []byte) string {
	t.Helper()
	var obj map[string]any
	if err := json.Unmarshal(payload, &obj); err != nil {
		t.Fatalf("unmarshal mapping json: %v", err)
	}
	id, ok := obj["id"].(string)
	if !ok || id == "" {
		t.Fatalf("missing id in mapping json: %s", string(payload))
	}
	return id
}

// newWALWorkspaceMappingDB opens a file-backed WAL database like the production
// DSN so concurrent Add* calls exercise multiple connections instead of being
// serialized by a single in-memory connection.
func newWALWorkspaceMappingDB(t *testing.T) *database.Handler {
	t.Helper()
	dsn := fmt.Sprintf("file:%s/mesherydb.sql?cache=private&mode=rwc&_busy_timeout=10000&_journal_mode=WAL", t.TempDir())
	db, err := database.New(database.Options{Engine: database.SQLITE, Filename: dsn})
	if err != nil {
		t.Fatalf("open WAL database: %v", err)
	}
	if err := AutoMigrateSystemTables(&db); err != nil {
		t.Fatalf("AutoMigrateSystemTables: %v", err)
	}
	t.Cleanup(func() {
		sqlDB, err := db.DB.DB()
		if err == nil {
			_ = sqlDB.Close()
		}
	})
	return &db
}

func TestMappingMigrationDeduplicatesKeepingEarliestActiveRow(t *testing.T) {
	for _, tc := range allMappingTableCases() {
		t.Run(tc.name, func(t *testing.T) {
			db := newWorkspaceMappingDB(t)
			if err := db.Exec("DROP INDEX IF EXISTS " + tc.index).Error; err != nil {
				t.Fatalf("drop index: %v", err)
			}

			a1, b1 := mustUUID(t), mustUUID(t)
			tOld := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
			tMid := tOld.Add(time.Hour)
			tNew := tOld.Add(2 * time.Hour)
			tDeleted := tOld.Add(-time.Hour)

			softDelID := mustUUID(t)
			earliestID := mustUUID(t)
			laterID := mustUUID(t)

			insert := fmt.Sprintf("INSERT INTO %s (id, %s, %s, created_at, updated_at, deleted_at) VALUES (?, ?, ?, ?, ?, ?)", tc.table, tc.colA, tc.colB)
			if err := db.Exec(insert, softDelID, a1, b1, tDeleted, tDeleted, tDeleted).Error; err != nil {
				t.Fatalf("insert soft-deleted row: %v", err)
			}
			if err := db.Exec(insert, laterID, a1, b1, tNew, tNew, nil).Error; err != nil {
				t.Fatalf("insert later active row: %v", err)
			}
			if err := db.Exec(insert, earliestID, a1, b1, tMid, tMid, nil).Error; err != nil {
				t.Fatalf("insert earliest active row: %v", err)
			}

			// Tie-break pair: identical created_at keeps the lexicographically smaller id.
			a2, b2 := mustUUID(t), mustUUID(t)
			id1, id2 := mustUUID(t), mustUUID(t)
			smallerID, largerID := id1, id2
			if smallerID.String() > largerID.String() {
				smallerID, largerID = largerID, smallerID
			}
			if err := db.Exec(insert, largerID, a2, b2, tOld, tOld, nil).Error; err != nil {
				t.Fatalf("insert tie larger row: %v", err)
			}
			if err := db.Exec(insert, smallerID, a2, b2, tOld, tOld, nil).Error; err != nil {
				t.Fatalf("insert tie smaller row: %v", err)
			}

			// Running twice verifies idempotency on repeated boots/resets.
			for run := 1; run <= 2; run++ {
				if err := migrateMappingActiveUniqueIndexes(db); err != nil {
					t.Fatalf("migrate run #%d: %v", run, err)
				}
			}

			var activeIDs []string
			if err := db.Table(tc.table).Where(tc.colA+" = ? AND "+tc.colB+" = ? AND deleted_at IS NULL", a1, b1).Pluck("id", &activeIDs).Error; err != nil {
				t.Fatalf("pluck active ids: %v", err)
			}
			if len(activeIDs) != 1 || activeIDs[0] != earliestID.String() {
				t.Fatalf("pair 1 active ids = %v, want [%s]", activeIDs, earliestID)
			}

			var softDeletedCount int64
			if err := db.Table(tc.table).Where(tc.colA+" = ? AND "+tc.colB+" = ? AND deleted_at IS NOT NULL", a1, b1).Count(&softDeletedCount).Error; err != nil {
				t.Fatalf("count soft-deleted rows: %v", err)
			}
			if softDeletedCount != 2 {
				t.Fatalf("pair 1 soft-deleted count = %d, want 2 (original history + deduplicated later row)", softDeletedCount)
			}

			var tieActiveIDs []string
			if err := db.Table(tc.table).Where(tc.colA+" = ? AND "+tc.colB+" = ? AND deleted_at IS NULL", a2, b2).Pluck("id", &tieActiveIDs).Error; err != nil {
				t.Fatalf("pluck tie active ids: %v", err)
			}
			if len(tieActiveIDs) != 1 || tieActiveIDs[0] != smallerID.String() {
				t.Fatalf("tie pair active ids = %v, want [%s]", tieActiveIDs, smallerID)
			}
		})
	}
}

func TestMappingPartialUniqueIndexEnforcement(t *testing.T) {
	for _, tc := range allMappingTableCases() {
		t.Run(tc.name, func(t *testing.T) {
			db := newWorkspaceMappingDB(t)
			a, b := mustUUID(t), mustUUID(t)
			now := time.Now().UTC()
			insert := fmt.Sprintf("INSERT INTO %s (id, %s, %s, created_at, updated_at, deleted_at) VALUES (?, ?, ?, ?, ?, ?)", tc.table, tc.colA, tc.colB)

			// Multiple soft-deleted rows are allowed alongside one active row.
			if err := db.Exec(insert, mustUUID(t), a, b, now, now, now).Error; err != nil {
				t.Fatalf("insert soft-deleted #1: %v", err)
			}
			if err := db.Exec(insert, mustUUID(t), a, b, now, now, now).Error; err != nil {
				t.Fatalf("insert soft-deleted #2: %v", err)
			}
			if err := db.Exec(insert, mustUUID(t), a, b, now, now, nil).Error; err != nil {
				t.Fatalf("insert active #1: %v", err)
			}
			err := db.Exec(insert, mustUUID(t), a, b, now, now, nil).Error
			if err == nil || !isUniqueViolation(err) {
				t.Fatalf("second active insert error = %v, want unique violation", err)
			}
		})
	}
}

func TestMappingConcurrentAddReturnsSingleActiveRow(t *testing.T) {
	for _, tc := range allMappingTableCases() {
		t.Run(tc.name, func(t *testing.T) {
			db := newWALWorkspaceMappingDB(t)
			a, b := mustUUID(t), mustUUID(t)
			const workers = 16
			start := make(chan struct{})
			ids := make([]string, workers)
			errs := make([]error, workers)
			var wg sync.WaitGroup
			for i := range workers {
				wg.Add(1)
				go func(idx int) {
					defer wg.Done()
					<-start
					raw, err := tc.add(db, a, b)
					if err != nil {
						errs[idx] = err
						return
					}
					ids[idx] = extractID(t, raw)
				}(i)
			}
			close(start)
			wg.Wait()

			for i, err := range errs {
				if err != nil {
					t.Fatalf("worker %d failed: %v", i, err)
				}
			}
			for i := 1; i < workers; i++ {
				if ids[i] != ids[0] {
					t.Fatalf("worker %d returned id %s, want %s", i, ids[i], ids[0])
				}
			}

			var activeCount int64
			if err := db.Table(tc.table).Where(tc.colA+" = ? AND "+tc.colB+" = ? AND deleted_at IS NULL", a, b).Count(&activeCount).Error; err != nil {
				t.Fatalf("count active rows: %v", err)
			}
			if activeCount != 1 {
				t.Fatalf("active row count = %d, want 1", activeCount)
			}
		})
	}
}

// TestMappingAddSurvivesCommittedWriterAfterRead forces a competing writer to
// commit between Add's initial read and its insert. A deferred SQLite WAL
// transaction cannot upgrade that stale read snapshot, while a transaction
// that takes the write lock first never lets the competing writer interleave.
func TestMappingAddSurvivesCommittedWriterAfterRead(t *testing.T) {
	for _, tc := range allMappingTableCases() {
		t.Run(tc.name, func(t *testing.T) {
			db := newWALWorkspaceMappingDB(t)
			sqlDB, err := db.DB.DB()
			if err != nil {
				t.Fatalf("get sql.DB: %v", err)
			}
			a, b := mustUUID(t), mustUUID(t)
			winnerID := mustUUID(t)
			callbackFired := false

			err = db.Callback().Create().Before("gorm:create").Register("test:inject_committed_winner_"+tc.name, func(tx *gorm.DB) {
				if callbackFired || tx.Statement.Table != tc.table {
					return
				}
				callbackFired = true
				ctx := context.Background()
				conn, err := sqlDB.Conn(ctx)
				if err != nil {
					t.Errorf("competing connection: %v", err)
					return
				}
				defer func() {
					_, _ = conn.ExecContext(ctx, "PRAGMA busy_timeout = 10000")
					_ = conn.Close()
				}()
				if _, err := conn.ExecContext(ctx, "PRAGMA busy_timeout = 0"); err != nil {
					t.Errorf("set busy timeout: %v", err)
					return
				}
				if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
					return
				}
				committed := false
				defer func() {
					if !committed {
						_, _ = conn.ExecContext(ctx, "ROLLBACK")
					}
				}()
				now := time.Now().UTC()
				insert := fmt.Sprintf("INSERT INTO %s (id, %s, %s, created_at, updated_at, deleted_at) VALUES (?, ?, ?, ?, ?, NULL)", tc.table, tc.colA, tc.colB)
				if _, err := conn.ExecContext(ctx, insert, winnerID, a, b, now, now); err != nil {
					t.Errorf("competing insert: %v", err)
					return
				}
				if _, err := conn.ExecContext(ctx, "COMMIT"); err != nil {
					t.Errorf("competing commit: %v", err)
					return
				}
				committed = true
			})
			if err != nil {
				t.Fatalf("register callback: %v", err)
			}
			t.Cleanup(func() {
				_ = db.Callback().Create().Remove("test:inject_committed_winner_" + tc.name)
			})

			raw, err := tc.add(db, a, b)
			if err != nil {
				t.Fatalf("Add failed after competing commit: %v", err)
			}
			if !callbackFired {
				t.Fatal("expected competing insert callback to run")
			}
			if gotID := extractID(t, raw); gotID == "" {
				t.Fatal("missing returned id")
			}
			var activeCount int64
			if err := db.Table(tc.table).Where(tc.colA+" = ? AND "+tc.colB+" = ? AND deleted_at IS NULL", a, b).Count(&activeCount).Error; err != nil {
				t.Fatalf("count active rows: %v", err)
			}
			if activeCount != 1 {
				t.Fatalf("active row count = %d, want 1", activeCount)
			}
		})
	}
}

func TestMappingAddAfterSoftDeleteReturnsActiveMapping(t *testing.T) {
	for _, tc := range allMappingTableCases() {
		t.Run(tc.name, func(t *testing.T) {
			db := newWorkspaceMappingDB(t)
			a, b := mustUUID(t), mustUUID(t)
			now := time.Now().UTC()
			softDelID := mustUUID(t)
			insert := fmt.Sprintf("INSERT INTO %s (id, %s, %s, created_at, updated_at, deleted_at) VALUES (?, ?, ?, ?, ?, ?)", tc.table, tc.colA, tc.colB)
			if err := db.Exec(insert, softDelID, a, b, now, now, now).Error; err != nil {
				t.Fatalf("insert soft-deleted row: %v", err)
			}

			raw, err := tc.add(db, a, b)
			if err != nil {
				t.Fatalf("Add with soft-deleted history: %v", err)
			}
			var payload map[string]any
			if err := json.Unmarshal(raw, &payload); err != nil {
				t.Fatalf("unmarshal mapping json: %v", err)
			}
			if deletedAt, ok := payload["deletedAt"]; !ok || deletedAt != nil {
				t.Fatalf("returned mapping deletedAt = %v, want null", payload["deletedAt"])
			}

			var activeIDs []string
			if err := db.Table(tc.table).Where(tc.colA+" = ? AND "+tc.colB+" = ? AND deleted_at IS NULL", a, b).Pluck("id", &activeIDs).Error; err != nil {
				t.Fatalf("pluck active ids: %v", err)
			}
			if len(activeIDs) != 1 || activeIDs[0] != payload["id"] {
				t.Fatalf("active ids = %v, want only returned id %v", activeIDs, payload["id"])
			}
		})
	}
}

// TestMappingUnassignReturnsActiveMapping covers the upgrade path where the
// active unique-index migration retires duplicate rows. Unassign must report
// the surviving active mapping, not a soft-deleted loser that sorts first by
// primary key.
func TestMappingUnassignReturnsActiveMapping(t *testing.T) {
	for _, tc := range allMappingTableCases() {
		t.Run(tc.name, func(t *testing.T) {
			db := newWorkspaceMappingDB(t)
			a, b := mustUUID(t), mustUUID(t)
			now := time.Now().UTC()
			activeID, retiredID := mustUUID(t), mustUUID(t)
			if retiredID.String() > activeID.String() {
				activeID, retiredID = retiredID, activeID
			}

			insert := fmt.Sprintf("INSERT INTO %s (id, %s, %s, created_at, updated_at, deleted_at) VALUES (?, ?, ?, ?, ?, ?)", tc.table, tc.colA, tc.colB)
			if err := db.Exec(insert, retiredID, a, b, now, now, now).Error; err != nil {
				t.Fatalf("insert retired mapping: %v", err)
			}
			if err := db.Exec(insert, activeID, a, b, now, now, nil).Error; err != nil {
				t.Fatalf("insert active mapping: %v", err)
			}

			raw, err := tc.remove(db, a, b)
			if err != nil {
				t.Fatalf("unassign: %v", err)
			}
			if gotID := extractID(t, raw); gotID != activeID.String() {
				t.Fatalf("returned id = %s, want active id %s", gotID, activeID)
			}
			var payload map[string]any
			if err := json.Unmarshal(raw, &payload); err != nil {
				t.Fatalf("unmarshal mapping json: %v", err)
			}
			if deletedAt, ok := payload["deletedAt"]; !ok || deletedAt != nil {
				t.Fatalf("returned mapping deletedAt = %v, want null", payload["deletedAt"])
			}

			var remaining int64
			if err := db.Table(tc.table).
				Where(tc.colA+" = ? AND "+tc.colB+" = ?", a, b).
				Count(&remaining).Error; err != nil {
				t.Fatalf("count remaining mappings: %v", err)
			}
			if remaining != 0 {
				t.Fatalf("remaining mappings = %d, want 0", remaining)
			}
		})
	}
}

// TestMappingOnConflictReReadDeterministically simulates another connection
// winning the active-row insert between the initial lookup and Create(),
// confirming OnConflict{DoNothing: true} triggers a re-read of the winning row.
func TestMappingOnConflictReReadDeterministically(t *testing.T) {
	for _, tc := range allMappingTableCases() {
		t.Run(tc.name, func(t *testing.T) {
			db := newWorkspaceMappingDB(t)
			competingDB := db
			a, b := mustUUID(t), mustUUID(t)
			winnerID := mustUUID(t)
			injected := false

			err := db.Callback().Create().Before("gorm:create").Register("test:inject_winner_"+tc.name, func(tx *gorm.DB) {
				if injected || tx.Statement.Table != tc.table {
					return
				}
				injected = true
				now := time.Now().UTC()
				insert := fmt.Sprintf("INSERT INTO %s (id, %s, %s, created_at, updated_at, deleted_at) VALUES (?, ?, ?, ?, ?, NULL)", tc.table, tc.colA, tc.colB)
				if err := tx.Session(&gorm.Session{NewDB: true}).Exec(insert, winnerID, a, b, now, now).Error; err != nil {
					t.Errorf("competing insert failed: %v", err)
				}
			})
			if err != nil {
				t.Fatalf("register callback: %v", err)
			}
			t.Cleanup(func() {
				_ = db.Callback().Create().Remove("test:inject_winner_" + tc.name)
			})

			raw, err := tc.add(db, a, b)
			if err != nil {
				t.Fatalf("Add failed on conflict: %v", err)
			}
			if !injected {
				t.Fatal("expected competing insert callback to fire")
			}
			if gotID := extractID(t, raw); gotID != winnerID.String() {
				t.Fatalf("returned id = %s, want winning id %s", gotID, winnerID)
			}

			var activeCount int64
			if err := competingDB.Table(tc.table).Where(tc.colA+" = ? AND "+tc.colB+" = ? AND deleted_at IS NULL", a, b).Count(&activeCount).Error; err != nil {
				t.Fatalf("count active rows: %v", err)
			}
			if activeCount != 1 {
				t.Fatalf("active row count = %d, want 1", activeCount)
			}
		})
	}
}

func TestAddConnectionToEnvironmentRestoreConflictReReadsActive(t *testing.T) {
	db := newWorkspaceMappingDB(t)
	envID, connID := mustUUID(t), mustUUID(t)
	oldTime := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	softDelID := mustUUID(t)
	winnerID := mustUUID(t)

	insert := "INSERT INTO environment_connection_mappings (id, environment_id, connection_id, created_at, updated_at, deleted_at) VALUES (?, ?, ?, ?, ?, ?)"
	if err := db.Exec(insert, softDelID, envID, connID, oldTime, oldTime, oldTime).Error; err != nil {
		t.Fatalf("insert soft-deleted row: %v", err)
	}

	// Simulate another writer inserting an active mapping right before the restore update.
	injected := false
	err := db.Callback().Update().Before("gorm:update").Register("test:inject_active_before_restore", func(tx *gorm.DB) {
		if injected || tx.Statement.Table != "environment_connection_mappings" {
			return
		}
		injected = true
		now := time.Now().UTC()
		if err := tx.Session(&gorm.Session{NewDB: true}).Exec(insert, winnerID, envID, connID, now, now, nil).Error; err != nil {
			t.Errorf("competing active insert failed: %v", err)
		}
	})
	if err != nil {
		t.Fatalf("register callback: %v", err)
	}
	t.Cleanup(func() {
		_ = db.Callback().Update().Remove("test:inject_active_before_restore")
	})

	raw, err := (&EnvironmentPersister{DB: db}).AddConnectionToEnvironment(envID, connID)
	if err != nil {
		t.Fatalf("AddConnectionToEnvironment failed on restore conflict: %v", err)
	}
	if !injected {
		t.Fatal("expected competing active insert callback to fire")
	}
	if gotID := extractID(t, raw); gotID != winnerID.String() {
		t.Fatalf("returned id = %s, want winning active id %s", gotID, winnerID)
	}
}

// TestGetConnectionsOmitsDeduplicatedSoftDeletedMappings covers the upgrade path
// where the migration keeps one active mapping and soft-deletes the duplicate:
// the connection's environment list must show that environment only once.
func TestGetConnectionsOmitsDeduplicatedSoftDeletedMappings(t *testing.T) {
	db := newWorkspaceMappingDB(t)

	now := time.Now().UTC()
	env := &environment.Environment{
		ID:             mustUUID(t),
		Name:           "dev",
		OrganizationID: mustUUID(t),
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	if err := db.Create(env).Error; err != nil {
		t.Fatalf("seed environment: %v", err)
	}

	cp := &ConnectionPersister{DB: db}
	saved, err := cp.SaveConnection(&connections.Connection{
		ID:             mustUUID(t),
		Name:           "grafana",
		Kind:           "grafana",
		ConnectionType: "observability",
		Status:         connections.CONNECTED,
	})
	if err != nil {
		t.Fatalf("save connection: %v", err)
	}

	if err := db.Exec("DROP INDEX IF EXISTS idx_env_conn_mappings_active_unique").Error; err != nil {
		t.Fatalf("drop active unique index: %v", err)
	}

	earlier := now.Add(-time.Hour)
	later := now.Add(-time.Minute)
	insert := "INSERT INTO environment_connection_mappings (id, environment_id, connection_id, created_at, updated_at, deleted_at) VALUES (?, ?, ?, ?, ?, ?)"
	if err := db.Exec(insert, mustUUID(t), env.ID, saved.ID, earlier, earlier, nil).Error; err != nil {
		t.Fatalf("insert earliest active mapping: %v", err)
	}
	if err := db.Exec(insert, mustUUID(t), env.ID, saved.ID, later, later, nil).Error; err != nil {
		t.Fatalf("insert later active mapping: %v", err)
	}

	if err := migrateMappingActiveUniqueIndexes(db); err != nil {
		t.Fatalf("migrate active unique indexes: %v", err)
	}

	var activeCount, softDeletedCount int64
	if err := db.Table("environment_connection_mappings").
		Where("environment_id = ? AND connection_id = ? AND deleted_at IS NULL", env.ID, saved.ID).
		Count(&activeCount).Error; err != nil {
		t.Fatalf("count active mappings: %v", err)
	}
	if err := db.Table("environment_connection_mappings").
		Where("environment_id = ? AND connection_id = ? AND deleted_at IS NOT NULL", env.ID, saved.ID).
		Count(&softDeletedCount).Error; err != nil {
		t.Fatalf("count soft-deleted mappings: %v", err)
	}
	if activeCount != 1 || softDeletedCount != 1 {
		t.Fatalf("mappings after dedupe: active=%d soft-deleted=%d, want 1/1", activeCount, softDeletedCount)
	}

	page, err := cp.GetConnections("", "", 0, 10, "", nil, nil, nil, "")
	if err != nil {
		t.Fatalf("GetConnections: %v", err)
	}
	if len(page.Connections) != 1 {
		t.Fatalf("listed %d connections, want 1", len(page.Connections))
	}
	envs := page.Connections[0].Environments
	if len(envs) != 1 {
		t.Fatalf("connection environments = %d, want 1 (soft-deleted duplicate must not be listed)", len(envs))
	}
	if envs[0].ID != env.ID {
		t.Fatalf("connection environment id = %s, want %s", envs[0].ID, env.ID)
	}
}
