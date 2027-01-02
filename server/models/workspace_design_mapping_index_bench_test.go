package models

import (
	"bytes"
	"fmt"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/schemas/models/v1beta3/workspace"
)

// BenchmarkWorkspaceDesignMappingIndex keeps planner choices out of correctness
// tests while measuring the real assigned/unassigned listing on a fixed fixture.
func BenchmarkWorkspaceDesignMappingIndex(b *testing.B) {
	db, err := database.New(database.Options{Engine: database.SQLITE, Filename: ":memory:"})
	if err != nil {
		b.Fatal(err)
	}
	if err := db.AutoMigrate(&MesheryPattern{}, &workspace.WorkspacesDesignsMapping{}); err != nil {
		b.Fatal(err)
	}
	const ws = "10000000-0000-4000-8000-000000000001"
	for i := 0; i < 2000; i++ {
		id := fmt.Sprintf("%08d-0000-4000-8000-000000000000", i+1)
		if err := db.Exec("INSERT INTO meshery_patterns (id, name) VALUES (?, ?)", id, fmt.Sprintf("design-%04d", i)).Error; err != nil {
			b.Fatal(err)
		}
		mappingWS := "10000000-0000-4000-8000-000000000002"
		if i < 10 {
			mappingWS = ws
		}
		if err := db.Exec("INSERT INTO workspaces_designs_mappings (id, workspace_id, design_id) VALUES (?, ?, ?)",
			fmt.Sprintf("%08d-0000-4000-8000-000000000001", i+1), mappingWS, id).Error; err != nil {
			b.Fatal(err)
		}
	}
	wp := &WorkspacePersister{DB: &db}
	workspaceID := uuid.Must(uuid.FromString(ws))
	for _, assigned := range []string{`{"assigned":true}`, `{"assigned":false}`} {
		// Captured before the index exists so a filtered with-index run still
		// compares against the unindexed response.
		before, err := wp.GetWorkspaceDesigns(workspaceID, "", "name asc", "0", "10", assigned, nil)
		if err != nil {
			b.Fatal(err)
		}
		b.Run(assigned+"/without-index", func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				if _, err := wp.GetWorkspaceDesigns(workspaceID, "", "name asc", "0", "10", assigned, nil); err != nil {
					b.Fatal(err)
				}
			}
		})
		if err := migrateWorkspaceDesignMappingIndex(&db); err != nil {
			b.Fatal(err)
		}
		after, err := wp.GetWorkspaceDesigns(workspaceID, "", "name asc", "0", "10", assigned, nil)
		if err != nil {
			b.Fatal(err)
		}
		if !bytes.Equal(after, before) {
			b.Fatal("index changed the listing response")
		}
		b.Run(assigned+"/with-index", func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				if _, err := wp.GetWorkspaceDesigns(workspaceID, "", "name asc", "0", "10", assigned, nil); err != nil {
					b.Fatal(err)
				}
			}
		})
		// Reset for the next filter's unindexed baseline.
		if err := db.Exec("DROP INDEX IF EXISTS idx_workspaces_designs_mappings_workspace_design").Error; err != nil {
			b.Fatal(err)
		}
	}
}
