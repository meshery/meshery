package models

import (
	"fmt"
	"path/filepath"
	"testing"

	"github.com/meshery/meshkit/database"
)

// BenchmarkPerformanceProfileIndex compares the real persisters on identical
// file-backed WAL fixtures. Seeding and index creation are outside timed reads.
func BenchmarkPerformanceProfileIndex(b *testing.B) {
	for _, size := range []int{1000, 10000, 50000} {
		b.Run(fmt.Sprintf("results=%d", size), func(b *testing.B) {
			db, err := database.New(database.Options{
				Engine: database.SQLITE,
				Filename: fmt.Sprintf("file:%s?cache=private&mode=rwc&_busy_timeout=10000&_journal_mode=WAL",
					filepath.Join(b.TempDir(), "mesherydb.sql")),
			})
			if err != nil {
				b.Fatal(err)
			}
			if err := AutoMigrateSystemTables(&db); err != nil {
				b.Fatal(err)
			}
			ids := make([]string, 100)
			for i := range ids {
				ids[i] = fmt.Sprintf("%08x-0000-4000-8000-000000000001", i+1)
				if err := db.Exec("INSERT INTO performance_profiles (id, name, owner) VALUES (?, ?, ?)",
					ids[i], ids[i], nilUUIDString).Error; err != nil {
					b.Fatal(err)
				}
			}
			tx := db.Begin()
			for i := 0; i < size; i++ {
				if err := tx.Exec("INSERT INTO meshery_results (id, name, performance_profile, test_start_time, result) VALUES (?, ?, ?, ?, ?)",
					fmt.Sprintf("%08x-0000-4000-8000-000000000002", i+1), "run", ids[i%len(ids)], "2026-01-01 00:00:00", `{}`).Error; err != nil {
					tx.Rollback()
					b.Fatal(err)
				}
			}
			if err := tx.Commit().Error; err != nil {
				b.Fatal(err)
			}
			list := &PerformanceProfilePersister{DB: &db}
			results := &MesheryResultsPersister{DB: &db}
			for _, indexed := range []bool{false, true} {
				label := "unindexed"
				if indexed {
					if err := migrateMesheryResultsProfileIndex(&db); err != nil {
						b.Fatal(err)
					}
					label = "indexed"
				} else if err := db.Exec("DROP INDEX idx_meshery_results_performance_profile").Error; err != nil {
					b.Fatal(err)
				}
				for _, pageSize := range []uint64{25, 100} {
					b.Run(fmt.Sprintf("%s/list-%d", label, pageSize), func(b *testing.B) {
						b.ReportAllocs()
						b.ResetTimer()
						for i := 0; i < b.N; i++ {
							if _, err := list.GetPerformanceProfiles("", "", "", 0, pageSize); err != nil {
								b.Fatal(err)
							}
						}
					})
				}
				b.Run(label+"/results-25", func(b *testing.B) {
					b.ReportAllocs()
					b.ResetTimer()
					for i := 0; i < b.N; i++ {
						if _, err := results.GetResults(0, 25, "", "", ids[0], nil); err != nil {
							b.Fatal(err)
						}
					}
				})
			}
		})
	}
}
