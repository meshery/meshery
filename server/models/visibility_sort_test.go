package models

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/gofrs/uuid"
)

// The Designs and Filters tables offer a Visibility sort. Each row below is
// updated later than the one before it, so a sort that is dropped and falls
// back to updated_at desc returns them in reverse order instead.
var visibilitySortRows = []struct{ name, visibility string }{
	{"a", Private},
	{"b", Published},
	{"c", Public},
}

var visibilitySortCases = []struct {
	order string
	want  []string
}{
	{"visibility asc", []string{"a", "c", "b"}},
	{"visibility desc", []string{"b", "c", "a"}},
	{"visibility ASC", []string{"a", "c", "b"}},
}

func TestGetMesheryPatternsSortsByVisibility(t *testing.T) {
	db, persister := newPatternPersisterTestDB(t)
	base := time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC)
	for i, row := range visibilitySortRows {
		id := uuid.Must(uuid.NewV4())
		stamp := base.Add(time.Duration(i) * time.Minute)
		if err := db.Create(&MesheryPattern{ID: &id, Name: row.name, PatternFile: persisterTestDesign, Visibility: row.visibility, CreatedAt: &stamp, UpdatedAt: &stamp}).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range visibilitySortCases {
		t.Run(tc.order, func(t *testing.T) {
			b, err := persister.GetMesheryPatterns("", tc.order, 0, 10, "", nil)
			if err != nil {
				t.Fatal(err)
			}
			var got MesheryPatternPage
			if err := json.Unmarshal(b, &got); err != nil {
				t.Fatal(err)
			}
			var names []string
			for _, p := range got.Patterns {
				names = append(names, p.Name)
			}
			if !slices.Equal(names, tc.want) {
				t.Errorf("designs = %v, want %v", names, tc.want)
			}
		})
	}
}

func TestGetMesheryFiltersSortsByVisibility(t *testing.T) {
	db, persister := newFilterPersisterTestDB(t)
	base := time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC)
	for i, row := range visibilitySortRows {
		id := uuid.Must(uuid.NewV4())
		stamp := base.Add(time.Duration(i) * time.Minute)
		if err := db.Create(&MesheryFilter{ID: &id, Name: row.name, FilterFile: filterTestFile, Visibility: row.visibility, Location: localFilterLocation(), CreatedAt: &stamp, UpdatedAt: &stamp}).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range visibilitySortCases {
		t.Run(tc.order, func(t *testing.T) {
			b, err := persister.GetMesheryFilters("", tc.order, 0, 10, nil)
			if err != nil {
				t.Fatal(err)
			}
			var got MesheryFilterPage
			if err := json.Unmarshal(b, &got); err != nil {
				t.Fatal(err)
			}
			var names []string
			for _, f := range got.Filters {
				names = append(names, f.Name)
			}
			if !slices.Equal(names, tc.want) {
				t.Errorf("filters = %v, want %v", names, tc.want)
			}
		})
	}
}
