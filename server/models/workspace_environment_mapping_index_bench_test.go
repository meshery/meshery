package models

import (
	"bytes"
	"fmt"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshkit/database"
	"gorm.io/gorm"
)

func seedWorkspaceEnvironmentBenchmarkDB(b *testing.B, size int) (*database.Handler, *WorkspacePersister, uuid.UUID) {
	b.Helper()
	db, err := database.New(database.Options{Engine: database.SQLITE, Filename: ":memory:"})
	if err != nil {
		b.Fatal(err)
	}
	if err := AutoMigrateSystemTables(&db); err != nil {
		b.Fatal(err)
	}
	if err := db.Exec("DROP INDEX IF EXISTS " + workspaceEnvironmentMappingIndex).Error; err != nil {
		b.Fatal(err)
	}
	workspaceID := uuid.Must(uuid.FromString("10000000-0000-4000-8000-000000000001"))
	otherWorkspaceID := uuid.Must(uuid.FromString("10000000-0000-4000-8000-000000000002"))
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	err = db.Transaction(func(tx *gorm.DB) error {
		for i := 0; i < size; i++ {
			envID := uuid.Must(uuid.FromString(fmt.Sprintf("%08d-0000-4000-8000-000000000000", i+1)))
			name := fmt.Sprintf("environment-%05d", i)
			if err := tx.Exec("INSERT INTO environments (id, name, description, created_at, updated_at) VALUES (?, ?, ?, ?, ?)",
				envID, name, name+" description", now, now).Error; err != nil {
				return err
			}
			// Realistic distribution: 10% assigned to the listed workspace, 30%
			// to other workspaces, 60% unassigned.
			var mappingWS uuid.UUID
			switch {
			case i%10 == 0:
				mappingWS = workspaceID
			case i%10 < 4:
				mappingWS = otherWorkspaceID
			default:
				continue
			}
			mappingID := uuid.Must(uuid.FromString(fmt.Sprintf("%08d-1000-4000-8000-000000000000", i+1)))
			if err := tx.Exec("INSERT INTO workspaces_environments_mappings (id, workspace_id, environment_id, created_at, updated_at) VALUES (?, ?, ?, ?, ?)",
				mappingID, mappingWS, envID, now, now).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		b.Fatal(err)
	}
	return &db, &WorkspacePersister{DB: &db}, workspaceID
}

func BenchmarkWorkspaceEnvironmentMappingIndex(b *testing.B) {
	for _, size := range []int{1000, 5000, 10000} {
		b.Run(fmt.Sprintf("environments-%d", size), func(b *testing.B) {
			db, wp, workspaceID := seedWorkspaceEnvironmentBenchmarkDB(b, size)
			for _, filter := range []string{`{"assigned":true}`, `{"assigned":false}`} {
				label := "assigned"
				if filter == `{"assigned":false}` {
					label = "unassigned"
				}
				before, err := wp.GetWorkspaceEnvironments(workspaceID, "", "name asc", "0", "10", filter)
				if err != nil {
					b.Fatal(err)
				}
				b.Run(label+"/without-index", func(b *testing.B) {
					b.ReportAllocs()
					for i := 0; i < b.N; i++ {
						if _, err := wp.GetWorkspaceEnvironments(workspaceID, "", "name asc", "0", "10", filter); err != nil {
							b.Fatal(err)
						}
					}
				})
				start := time.Now()
				if err := migrateWorkspaceEnvironmentMappingIndex(db); err != nil {
					b.Fatal(err)
				}
				b.Logf("CREATE INDEX on %d environments took %s", size, time.Since(start))
				after, err := wp.GetWorkspaceEnvironments(workspaceID, "", "name asc", "0", "10", filter)
				if err != nil {
					b.Fatal(err)
				}
				if !bytes.Equal(before, after) {
					b.Fatal("index changed the listing response")
				}
				b.Run(label+"/with-index", func(b *testing.B) {
					b.ReportAllocs()
					for i := 0; i < b.N; i++ {
						if _, err := wp.GetWorkspaceEnvironments(workspaceID, "", "name asc", "0", "10", filter); err != nil {
							b.Fatal(err)
						}
					}
				})
				if err := db.Exec("DROP INDEX IF EXISTS " + workspaceEnvironmentMappingIndex).Error; err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkWorkspaceEnvironmentMappingWriteOverhead(b *testing.B) {
	for _, withIndex := range []bool{false, true} {
		name := "without-index"
		if withIndex {
			name = "with-index"
		}
		b.Run(name, func(b *testing.B) {
			db, err := database.New(database.Options{Engine: database.SQLITE, Filename: ":memory:"})
			if err != nil {
				b.Fatal(err)
			}
			if err := AutoMigrateSystemTables(&db); err != nil {
				b.Fatal(err)
			}
			if !withIndex {
				if err := db.Exec("DROP INDEX IF EXISTS " + workspaceEnvironmentMappingIndex).Error; err != nil {
					b.Fatal(err)
				}
			}
			workspaceID := uuid.Must(uuid.FromString("10000000-0000-4000-8000-000000000001"))
			now := time.Now()
			environmentIDs := make([]uuid.UUID, b.N)
			for i := range environmentIDs {
				environmentIDs[i] = uuid.Must(uuid.FromString(fmt.Sprintf("20000000-0000-4000-8000-%012x", i+1)))
			}
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				mappingID := uuid.Must(uuid.NewV4())
				if err := db.Exec(
					"INSERT INTO workspaces_environments_mappings (id, workspace_id, environment_id, created_at, updated_at) VALUES (?, ?, ?, ?, ?)",
					mappingID, workspaceID, environmentIDs[i], now, now,
				).Error; err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
