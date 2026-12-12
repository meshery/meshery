package models

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/schemas/models/v1beta2/organization"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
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

func TestLiteralContainsPatternKeepsCase(t *testing.T) {
	tests := []struct {
		search string
		want   string
	}{
		{"MyDesign", `%MyDesign%`},
		{"My_Design", `%My\_Design%`},
		{"100%", `%100\%%`},
		{`back\slash`, `%back\\slash%`},
	}
	for _, tt := range tests {
		if got := LiteralContainsPattern(tt.search); got != tt.want {
			t.Errorf("LiteralContainsPattern(%q) = %q, want %q", tt.search, got, tt.want)
		}
	}
}

// newLikeSearchTestDB returns an in-memory SQLite database limited to one
// connection, because each connection to ":memory:" opens its own database.
func newLikeSearchTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open in-memory database: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("access sql.DB: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	return db
}

// TestCaseKeepingLikeSearchMatchesLiterally covers the queries that compare
// the column without lower(): the system database table search, the MeshSync
// resource search and the event description search.
func TestCaseKeepingLikeSearchMatchesLiterally(t *testing.T) {
	db := newLikeSearchTestDB(t)
	if err := db.Exec("CREATE TABLE like_search (name TEXT)").Error; err != nil {
		t.Fatalf("create table: %v", err)
	}
	for _, name := range likeSearchNames {
		if err := db.Exec("INSERT INTO like_search (name) VALUES (?)", name).Error; err != nil {
			t.Fatalf("seed %q: %v", name, err)
		}
	}
	for _, tc := range likeSearchCases {
		var got []string
		err := db.Table("like_search").Where(`name LIKE ? ESCAPE '\'`, LiteralContainsPattern(tc.search)).Order("name").Pluck("name", &got).Error
		if err != nil {
			t.Fatalf("search %q: %v", tc.search, err)
		}
		want := slices.Clone(tc.want)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("search %q returned %q, want %q", tc.search, got, want)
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
	Contexts []struct {
		Name string `json:"name"`
	} `json:"contexts"`
	Applications []struct {
		Name string `json:"name"`
	} `json:"applications"`
	Organizations []struct {
		Name string `json:"name"`
	} `json:"organizations"`
}

func (p likeSearchPage) names() []string {
	var names []string
	for _, f := range p.Filters {
		names = append(names, f.Name)
	}
	for _, d := range p.Patterns {
		names = append(names, d.Name)
	}
	for _, c := range p.Contexts {
		names = append(names, c.Name)
	}
	for _, a := range p.Applications {
		names = append(names, a.Name)
	}
	for _, o := range p.Organizations {
		names = append(names, o.Name)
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

func TestK8sContextSearchMatchesLiterally(t *testing.T) {
	p := newK8sContextPersister(t, true)
	for i, name := range likeSearchNames {
		if err := p.DB.Create(&K8sContext{ID: fmt.Sprint(i), Name: name}).Error; err != nil {
			t.Fatalf("seed context %q: %v", name, err)
		}
	}
	assertLiteralSearch(t, func(search string) ([]byte, error) {
		return p.GetMesheryK8sContexts(search, "", 0, 50)
	})
}

func TestApplicationSearchMatchesLiterally(t *testing.T) {
	db := newLikeSearchTestDB(t)
	if err := db.AutoMigrate(&MesheryApplication{}); err != nil {
		t.Fatalf("migrate applications: %v", err)
	}
	updated := time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC)
	for _, name := range likeSearchNames {
		id := uuid.Must(uuid.NewV4())
		if err := db.Create(&MesheryApplication{ID: &id, Name: name, UpdatedAt: &updated, CreatedAt: &updated}).Error; err != nil {
			t.Fatalf("seed application %q: %v", name, err)
		}
	}
	p := &MesheryApplicationPersister{DB: &database.Handler{DB: db}}
	assertLiteralSearch(t, func(search string) ([]byte, error) {
		return p.GetMesheryApplications(search, "", 0, 50, "2000-01-01 00:00:00")
	})
}

func TestOrganizationSearchMatchesLiterally(t *testing.T) {
	db := newLikeSearchTestDB(t)
	if err := db.AutoMigrate(&organization.Organization{}); err != nil {
		t.Fatalf("migrate organizations: %v", err)
	}
	updated := time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC)
	for _, name := range likeSearchNames {
		org := organization.Organization{ID: uuid.Must(uuid.NewV4()), Name: name, CreatedAt: updated, UpdatedAt: updated}
		if err := db.Create(&org).Error; err != nil {
			t.Fatalf("seed organization %q: %v", name, err)
		}
	}
	p := &OrganizationPersister{DB: &database.Handler{DB: db}}
	assertLiteralSearch(t, func(search string) ([]byte, error) {
		return p.GetOrganizations(search, "", 0, 50, false, "2000-01-01 00:00:00")
	})
}
