package models

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/gofrs/uuid"
)

func TestContainsLikePattern(t *testing.T) {
	tests := []struct {
		search string
		want   string
	}{
		{"design", `%design%`},
		{"MyDesign", `%mydesign%`},
		{"my_design", `%my\_design%`},
		{"100%", `%100\%%`},
		{`back\slash`, `%back\\slash%`},
		{`\%_`, `%\\\%\_%`},
	}
	for _, tt := range tests {
		if got := containsLikePattern(tt.search); got != tt.want {
			t.Errorf("containsLikePattern(%q) = %q, want %q", tt.search, got, tt.want)
		}
	}
}

// likeSearchNames are stored for every search below. Several differ from
// another only where a LIKE wildcard would match, so an unescaped search
// returns extra rows.
var likeSearchNames = []string{"my_design", "my-design", "myXdesign", "100% coverage", "1000 rps", `back\slash`}

var likeSearchCases = []struct {
	search string
	want   []string
}{
	{"my_design", []string{"my_design"}},
	{"MY_DESIGN", []string{"my_design"}},
	{"100%", []string{"100% coverage"}},
	{"%", []string{"100% coverage"}},
	{"_", []string{"my_design"}},
	{`\`, []string{`back\slash`}},
	{"design", []string{"my_design", "my-design", "myXdesign"}},
}

// likeSearchPage decodes the fields the search tests need from any of the
// filter and design list responses.
type likeSearchPage struct {
	TotalCount int `json:"totalCount"`
	Filters    []struct {
		Name string `json:"name"`
	} `json:"filters"`
	Patterns []struct {
		Name string `json:"name"`
	} `json:"patterns"`
}

func (p likeSearchPage) names() []string {
	var names []string
	for _, f := range p.Filters {
		names = append(names, f.Name)
	}
	for _, d := range p.Patterns {
		names = append(names, d.Name)
	}
	slices.Sort(names)
	return names
}

func assertLiteralSearch(t *testing.T, list func(search string) ([]byte, error)) {
	t.Helper()
	for _, tc := range likeSearchCases {
		out, err := list(tc.search)
		if err != nil {
			t.Fatalf("search %q: %v", tc.search, err)
		}
		var page likeSearchPage
		if err := json.Unmarshal(out, &page); err != nil {
			t.Fatalf("search %q: decode response: %v", tc.search, err)
		}
		want := slices.Clone(tc.want)
		slices.Sort(want)
		if got := page.names(); !slices.Equal(got, want) {
			t.Errorf("search %q returned %q, want %q", tc.search, got, want)
		}
		if page.TotalCount != len(tc.want) {
			t.Errorf("search %q: totalCount = %d, want %d", tc.search, page.TotalCount, len(tc.want))
		}
	}
}

func TestFilterSearchMatchesLiterally(t *testing.T) {
	db, p := newFilterPersisterTestDB(t)
	for _, name := range likeSearchNames {
		id := uuid.Must(uuid.NewV4())
		if err := db.Create(&MesheryFilter{ID: &id, Name: name, Visibility: Published}).Error; err != nil {
			t.Fatalf("seed filter %q: %v", name, err)
		}
	}

	t.Run("GetMesheryFilters", func(t *testing.T) {
		assertLiteralSearch(t, func(search string) ([]byte, error) {
			return p.GetMesheryFilters(search, "", 0, 50, nil)
		})
	})
	t.Run("GetMesheryCatalogFilters", func(t *testing.T) {
		assertLiteralSearch(t, func(search string) ([]byte, error) {
			return p.GetMesheryCatalogFilters("0", "50", search, "")
		})
	})
}

func TestPatternSearchMatchesLiterally(t *testing.T) {
	db, p := newPatternPersisterTestDB(t)
	updated := time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC)
	for _, name := range likeSearchNames {
		id := uuid.Must(uuid.NewV4())
		pattern := MesheryPattern{ID: &id, Name: name, Visibility: Published, CreatedAt: &updated, UpdatedAt: &updated}
		if err := db.Create(&pattern).Error; err != nil {
			t.Fatalf("seed design %q: %v", name, err)
		}
	}

	t.Run("GetMesheryPatterns", func(t *testing.T) {
		assertLiteralSearch(t, func(search string) ([]byte, error) {
			return p.GetMesheryPatterns(search, "", 0, 50, "2000-01-01 00:00:00", nil)
		})
	})
	t.Run("GetMesheryCatalogPatterns", func(t *testing.T) {
		assertLiteralSearch(t, func(search string) ([]byte, error) {
			return p.GetMesheryCatalogPatterns("0", "50", search, "")
		})
	})
}
