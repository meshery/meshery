package models

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/schemas/models/v1beta3/environment"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type paginateRow struct {
	ID int
}

func TestPaginateHugePageReturnsNoRows(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	if err := db.AutoMigrate(&paginateRow{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	for i := 1; i <= 5; i++ {
		if err := db.Create(&paginateRow{ID: i}).Error; err != nil {
			t.Fatalf("seed: %v", err)
		}
	}

	tests := []struct {
		name           string
		page, pageSize uint
		want           int
	}{
		{"first page", 0, 2, 2},
		{"second page", 1, 2, 2},
		{"past the end", 10, 2, 0},
		// page*pageSize is 9.6e18, which fits a uint64 but not an int64. Both
		// values are valid 32-bit unsigned numbers, so they reach Paginate
		// unchanged from the page and pagesize query parameters.
		{"offset beyond int64", 3_100_000_000, 3_100_000_000, 0},
		// A pageSize above math.MaxInt must not wrap to a negative limit.
		{"first page with the largest page size", 0, math.MaxUint, 5},
		{"largest page with a page size of one", math.MaxUint, 1, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var rows []paginateRow
			if err := Paginate(tc.page, tc.pageSize)(db.Model(&paginateRow{}).Order("id")).Find(&rows).Error; err != nil {
				t.Fatalf("query: %v", err)
			}
			if len(rows) != tc.want {
				t.Fatalf("page %d size %d returned %d rows, want %d", tc.page, tc.pageSize, len(rows), tc.want)
			}
		})
	}
}

// gorm treats a negative limit as no limit, so the rows returned for a huge
// page size look the same whether or not the limit was clamped. Check the
// generated statement to prove the limit is a real, positive bound.
func TestPaginateClampsTheLimit(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{DryRun: true})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}

	tests := []struct {
		name     string
		pageSize uint
		wantSQL  string
	}{
		{"page size above math.MaxInt", math.MaxUint, fmt.Sprintf("LIMIT %d", math.MaxInt)},
		{"page size of math.MaxInt", uint(math.MaxInt), fmt.Sprintf("LIMIT %d", math.MaxInt)},
		{"ordinary page size", 25, "LIMIT 25"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var rows []paginateRow
			stmt := db.Model(&paginateRow{}).Scopes(Paginate(0, tc.pageSize)).Find(&rows).Statement
			if sql := stmt.SQL.String(); !strings.Contains(sql, tc.wantSQL) {
				t.Fatalf("statement %q does not contain %q", sql, tc.wantSQL)
			}
		})
	}
}

func TestGetEnvironmentsHugePageReturnsNoEnvironments(t *testing.T) {
	provider := newTestLocalProviderWithEnvironmentDB(t)
	orgID := uuid.Must(uuid.NewV4())
	for _, name := range []string{"one", "two", "three"} {
		if _, err := provider.SaveEnvironment(nil, &environment.EnvironmentPayload{Name: name, OrgID: orgID}, "", false); err != nil {
			t.Fatalf("SaveEnvironment: %v", err)
		}
	}

	data, err := provider.EnvironmentPersister.GetEnvironments("", "", "", "3100000000", "3100000000", "")
	if err != nil {
		t.Fatalf("GetEnvironments: %v", err)
	}
	var page environment.EnvironmentPage
	if err := json.Unmarshal(data, &page); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(page.Environments) != 0 {
		t.Fatalf("got %d environments for a page far past the end, want 0", len(page.Environments))
	}
	if page.TotalCount != 3 {
		t.Fatalf("TotalCount = %d, want 3", page.TotalCount)
	}
}
