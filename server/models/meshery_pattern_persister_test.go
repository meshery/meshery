package models

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	isql "github.com/meshery/meshery/server/internal/sql"
	"github.com/meshery/meshery/server/models/httputil"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/encoding"
	mkerrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/meshkit/models/catalog/v1alpha1"
	"github.com/meshery/meshkit/models/patterns"
	schemasWorkspace "github.com/meshery/schemas/models/v1beta3/workspace"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

const persisterTestDesign = `name: persister-test
id: 00000000-0000-0000-0000-000000000000
schemaVersion: designs.meshery.io/v1beta1
version: 0.0.1
components: []
relationships: []
`

var persisterTestCreatedAt = time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC)

// persisterTestDesignWithoutVersion is a design saved before versioning, or one
// created without a version.
const persisterTestDesignWithoutVersion = `name: persister-test
id: 00000000-0000-0000-0000-000000000000
schemaVersion: designs.meshery.io/v1beta1
components: []
relationships: []
`

// persisterTestDesignJSON is a JSON-submitted design whose metadata carries a
// key the pattern schema does not model.
const persisterTestDesignJSON = `{"name":"persister-test","schemaVersion":"designs.meshery.io/v1beta1","components":[],"metadata":{"owner":"x"}}`

// persisterTestDesignJSONBigNumber is a JSON-submitted design carrying a
// metadata.buildId above float64 precision (2^53+1).
const persisterTestDesignJSONBigNumber = `{"name":"persister-test","schemaVersion":"designs.meshery.io/v1beta1","components":[],"metadata":{"owner":"x","buildId":9007199254740993}}`

func designWithVersion(version string) string {
	return strings.Replace(persisterTestDesign, "version: 0.0.1", "version: "+version, 1)
}

func newPatternPersisterTestDB(t *testing.T) (*gorm.DB, *MesheryPatternPersister) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	// Every pooled connection to ":memory:" is a separate database.
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("get sql.DB: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&MesheryPattern{}); err != nil {
		t.Fatalf("migrate meshery_patterns: %v", err)
	}
	return db, &MesheryPatternPersister{DB: &database.Handler{DB: db}}
}

func TestGetMesheryPatternsUpdatedAfter(t *testing.T) {
	_, persister := newPatternPersisterTestDB(t)
	// Exercise a minute boundary as well as a change of calendar date across zones.
	cutoff := time.Date(2025, 1, 2, 3, 4, 0, 0, time.UTC)
	east := time.FixedZone("east", 5*3600+30*60)
	// Go and the SQLite driver accept offsets beyond SQLite's date parser limit.
	west := time.FixedZone("west", -(15*3600 + 30*60))
	for name, stamp := range map[string]time.Time{
		"before":      cutoff.Add(-time.Nanosecond),
		"equal":       cutoff,
		"equal-east":  cutoff.In(east),
		"microsecond": cutoff.Add(time.Microsecond).In(west),
		"millisecond": cutoff.Add(100 * time.Millisecond),
		"next":        cutoff.Add(time.Second).In(time.FixedZone("east15", 15*3600)),
	} {
		_, err := persister.SaveMesheryPattern(&MesheryPattern{Name: name, PatternFile: persisterTestDesign, UpdatedAt: &stamp})
		if err != nil {
			t.Fatal(err)
		}
	}
	all := []string{"before", "equal", "equal-east", "microsecond", "millisecond", "next"}
	for _, tc := range []struct {
		name, after string
		page, size  uint64
		want        []string
		total       int
	}{
		{"unfiltered", "", 0, 10, all, 6},
		{"before all", "2025-01-02 03:03:59", 0, 10, all, 6},
		{"strict cutoff", "2025-01-02 03:04:00", 0, 10, []string{"microsecond", "millisecond", "next"}, 3},
		{"UTC suffix", "2025-01-02 03:04:00Z", 0, 10, []string{"microsecond", "millisecond", "next"}, 3},
		{"padded cutoff", " \t2025-01-02T03:04:00Z \n", 0, 10, []string{"microsecond", "millisecond", "next"}, 3},
		{"whitespace only", " \t ", 0, 10, nil, 0},
		{"minute cutoff", "2025-01-02T03:04", 0, 10, []string{"microsecond", "millisecond", "next"}, 3},
		{"zoned minute cutoff", "2025-01-01 22:04-05:00", 0, 10, []string{"microsecond", "millisecond", "next"}, 3},
		{"date cutoff", "2025-01-02", 0, 10, all, 6},
		{"malformed cutoff", "2024-02-30", 0, 10, nil, 0},
		{"SQLite cutoff", "2025-01-02 03:04:00+00:00", 0, 2, []string{"microsecond", "millisecond"}, 3},
		{"fractional SQLite cutoff", "2025-01-02 08:34:00.000001+05:30", 0, 10, []string{"millisecond", "next"}, 2},
		{"fractional cutoff", "2025-01-01T22:04:00.000001-05:00", 0, 10, []string{"millisecond", "next"}, 2},
		{"latest", "2025-01-02 03:04:01", 0, 10, nil, 0},
		{"second page", "2025-01-02 03:04:00", 1, 2, []string{"next"}, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, err := persister.GetMesheryPatterns("", "name asc", tc.page, tc.size, tc.after, nil)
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
			if !slices.Equal(names, tc.want) || got.TotalCount != tc.total {
				t.Errorf("designs = %v, totalCount = %d; want %v, %d", names, got.TotalCount, tc.want, tc.total)
			}
		})
	}
}

func TestGetMesheryPatternsUpdatedAfterStoredFormats(t *testing.T) {
	db, persister := newPatternPersisterTestDB(t)
	id, _ := seedImportedPattern(t, db)
	for _, row := range []struct{ name, stored, utc string }{
		{"minute with offset", "2025-01-02 03:04+05:30", "2025-01-01T21:34:00Z"},
		{"UTC suffix", "2025-01-02T03:04:00Z", "2025-01-02T03:04:00Z"},
		{"fractional UTC suffix", "2025-01-02T03:04:00.000001Z", "2025-01-02T03:04:00.000001Z"},
	} {
		t.Run(row.name, func(t *testing.T) {
			// Preserve the stored spelling instead of letting the Go driver format it.
			if err := db.Exec("UPDATE meshery_patterns SET updated_at = ? WHERE id = ?", row.stored, id).Error; err != nil {
				t.Fatal(err)
			}
			instant, err := time.Parse(time.RFC3339Nano, row.utc)
			if err != nil {
				t.Fatal(err)
			}
			for _, tc := range []struct {
				offset time.Duration
				want   int
			}{{-time.Nanosecond, 1}, {0, 0}, {time.Nanosecond, 0}} {
				cutoff := instant.Add(tc.offset).Format(time.RFC3339Nano)
				data, err := persister.GetMesheryPatterns("", "", 0, 10, cutoff, nil)
				if err != nil {
					t.Fatal(err)
				}
				var page MesheryPatternPage
				if err := json.Unmarshal(data, &page); err != nil {
					t.Fatal(err)
				}
				if len(page.Patterns) != tc.want || page.TotalCount != tc.want {
					t.Errorf("cutoff %s: got %d designs, totalCount %d; want %d for both", cutoff, len(page.Patterns), page.TotalCount, tc.want)
				}
			}
		})
	}
}

// seedImportedPattern stores a design as an import leaves it: original source,
// source type, a creation time, visibility and catalog data.
func seedImportedPattern(t *testing.T, db *gorm.DB) (uuid.UUID, MesheryPattern) {
	t.Helper()
	id := uuid.Must(uuid.NewV4())
	created := persisterTestCreatedAt
	seed := MesheryPattern{
		ID:            &id,
		Name:          "persister-test",
		PatternFile:   persisterTestDesign,
		Visibility:    Public,
		CatalogData:   v1alpha1.CatalogData{PatternInfo: "stored info", PatternCaveats: "stored caveats"},
		Type:          sql.NullString{String: string(K8sManifest), Valid: true},
		SourceContent: []byte("apiVersion: v1\nkind: Namespace\nmetadata:\n  name: demo\n"),
		Location:      isql.Map{"host": "github.com", "path": "demo.yaml"},
		CreatedAt:     &created,
		UpdatedAt:     &created,
		ViewCount:     5,
		CloneCount:    2,
	}
	if err := db.Create(&seed).Error; err != nil {
		t.Fatalf("seed pattern: %v", err)
	}
	return id, seed
}

func loadPattern(t *testing.T, db *gorm.DB, id uuid.UUID) MesheryPattern {
	t.Helper()
	var got MesheryPattern
	if err := db.First(&got, "id = ?", id).Error; err != nil {
		t.Fatalf("load pattern %s: %v", id, err)
	}
	return got
}

func countPatterns(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	var n int64
	if err := db.Model(&MesheryPattern{}).Count(&n).Error; err != nil {
		t.Fatalf("count patterns: %v", err)
	}
	return n
}

// storedDesignVersion parses the stored design file's version.
func storedDesignVersion(t *testing.T, db *gorm.DB, id uuid.UUID) string {
	t.Helper()
	pf, err := patterns.GetPatternFormat(loadPattern(t, db, id).PatternFile)
	if err != nil {
		t.Fatalf("parse stored design file: %v", err)
	}
	return string(pf.Version)
}

// assertStoredMetadataOwner checks the stored design file still carries the
// unmodelled metadata.owner key, whichever format it is stored in.
func assertStoredMetadataOwner(t *testing.T, file string) {
	t.Helper()
	var doc map[string]interface{}
	if err := encoding.Unmarshal([]byte(file), &doc); err != nil {
		t.Fatalf("parse stored design file %q: %v", file, err)
	}
	metadata, _ := doc["metadata"].(map[string]interface{})
	owner, _ := metadata["owner"].(string)
	if owner != "x" {
		t.Errorf("stored metadata.owner = %q, want %q (stored file: %s)", owner, "x", file)
	}
}

// postStylePattern is the record handlePatternPOST builds for an existing
// design: only the fields DesignPostPayload carries.
func postStylePattern(id uuid.UUID) *MesheryPattern {
	return &MesheryPattern{
		ID:          &id,
		Name:        "persister-test",
		PatternFile: persisterTestDesign,
	}
}

func TestSaveMesheryPattern_PartialSavePreservesSourceContentAndType(t *testing.T) {
	db, mpp := newPatternPersisterTestDB(t)
	id, seed := seedImportedPattern(t, db)

	if _, err := mpp.SaveMesheryPattern(postStylePattern(id)); err != nil {
		t.Fatalf("save: %v", err)
	}

	got := loadPattern(t, db, id)
	if string(got.SourceContent) != string(seed.SourceContent) {
		t.Errorf("source_content = %q, want %q", got.SourceContent, seed.SourceContent)
	}
	if got.Type != seed.Type {
		t.Errorf("type = %+v, want %+v", got.Type, seed.Type)
	}
	if got.Location["path"] != "demo.yaml" {
		t.Errorf("location = %v, want the stored location", got.Location)
	}
}

func TestSaveMesheryPattern_PartialSavePreservesCreatedAt(t *testing.T) {
	db, mpp := newPatternPersisterTestDB(t)
	id, _ := seedImportedPattern(t, db)

	if _, err := mpp.SaveMesheryPattern(postStylePattern(id)); err != nil {
		t.Fatalf("save: %v", err)
	}

	got := loadPattern(t, db, id)
	if got.CreatedAt == nil || !got.CreatedAt.Equal(persisterTestCreatedAt) {
		t.Errorf("created_at = %v, want %v", got.CreatedAt, persisterTestCreatedAt)
	}
	if got.UpdatedAt == nil || !got.UpdatedAt.After(persisterTestCreatedAt) {
		t.Errorf("updated_at = %v, want it advanced past %v", got.UpdatedAt, persisterTestCreatedAt)
	}
}

// The design editor's save sends neither visibility nor catalogData.
func TestSaveMesheryPattern_PartialSavePreservesVisibilityAndCatalogData(t *testing.T) {
	db, mpp := newPatternPersisterTestDB(t)
	id, seed := seedImportedPattern(t, db)

	if _, err := mpp.SaveMesheryPattern(postStylePattern(id)); err != nil {
		t.Fatalf("save: %v", err)
	}

	got := loadPattern(t, db, id)
	if got.Visibility != seed.Visibility {
		t.Errorf("visibility = %q, want %q", got.Visibility, seed.Visibility)
	}
	if got.CatalogData.PatternInfo != seed.CatalogData.PatternInfo ||
		got.CatalogData.PatternCaveats != seed.CatalogData.PatternCaveats {
		t.Errorf("catalog_data = %+v, want %+v", got.CatalogData, seed.CatalogData)
	}
}

func TestSaveMesheryPattern_AppliesSuppliedFields(t *testing.T) {
	db, mpp := newPatternPersisterTestDB(t)
	id, seed := seedImportedPattern(t, db)

	update := postStylePattern(id)
	update.Name = "renamed"
	update.Visibility = Private
	update.CatalogData = v1alpha1.CatalogData{PatternInfo: "new info"}
	if _, err := mpp.SaveMesheryPattern(update); err != nil {
		t.Fatalf("save: %v", err)
	}

	got := loadPattern(t, db, id)
	if got.Name != "renamed" {
		t.Errorf("name = %q, want %q", got.Name, "renamed")
	}
	if got.Visibility != Private {
		t.Errorf("visibility = %q, want %q", got.Visibility, Private)
	}
	if got.CatalogData.PatternInfo != "new info" || got.CatalogData.PatternCaveats != "" {
		t.Errorf("catalog_data = %+v, want the supplied catalog data written whole", got.CatalogData)
	}
	if got.PatternFile == seed.PatternFile {
		t.Errorf("pattern_file was not rewritten with the next version")
	}
	if string(got.SourceContent) != string(seed.SourceContent) {
		t.Errorf("source_content changed on a save that did not carry it")
	}
}

// Conversion re-saves a full record read earlier. Usage counters belong to the
// row, so a stale copy in the struct must not overwrite a newer stored value.
func TestSaveMesheryPattern_FullRecordResaveKeepsStoredCounters(t *testing.T) {
	db, mpp := newPatternPersisterTestDB(t)
	id, _ := seedImportedPattern(t, db)

	stale := loadPattern(t, db, id)
	if err := db.Model(&MesheryPattern{}).Where("id = ?", id).Update("view_count", 9).Error; err != nil {
		t.Fatalf("bump view_count: %v", err)
	}
	stale.PatternFile = persisterTestDesign
	if _, err := mpp.SaveMesheryPattern(&stale); err != nil {
		t.Fatalf("save: %v", err)
	}

	got := loadPattern(t, db, id)
	if got.ViewCount != 9 {
		t.Errorf("view_count = %d, want 9 (a save must not write counters)", got.ViewCount)
	}
	if string(got.SourceContent) != string(stale.SourceContent) {
		t.Errorf("source_content changed on a full-record resave")
	}
}

// Saving a record whose stored values already match must update in place, not
// fall through to an insert.
func TestSaveMesheryPattern_UnchangedResaveUpdatesInPlace(t *testing.T) {
	db, mpp := newPatternPersisterTestDB(t)
	id, _ := seedImportedPattern(t, db)

	for i := 0; i < 2; i++ {
		record := loadPattern(t, db, id)
		if _, err := mpp.SaveMesheryPattern(&record); err != nil {
			t.Fatalf("save %d: %v", i, err)
		}
	}
	if n := countPatterns(t, db); n != 1 {
		t.Errorf("rows = %d, want 1", n)
	}
}

func TestSaveMesheryPattern_UnknownIDInserts(t *testing.T) {
	db, mpp := newPatternPersisterTestDB(t)
	id := uuid.Must(uuid.NewV4())

	if _, err := mpp.SaveMesheryPattern(postStylePattern(id)); err != nil {
		t.Fatalf("save: %v", err)
	}

	got := loadPattern(t, db, id)
	if got.Visibility != Private {
		t.Errorf("visibility = %q, want %q for a new design", got.Visibility, Private)
	}
	if got.CreatedAt == nil {
		t.Errorf("created_at not set on insert")
	}
}

// Import saves a new design (no ID) carrying its source type and content.
func TestSaveMesheryPattern_NewDesignKeepsImportedSource(t *testing.T) {
	db, mpp := newPatternPersisterTestDB(t)
	record := &MesheryPattern{
		Name:          "imported",
		PatternFile:   persisterTestDesign,
		Type:          sql.NullString{String: string(HelmChart), Valid: true},
		SourceContent: []byte("chart-bytes"),
	}

	if _, err := mpp.SaveMesheryPattern(record); err != nil {
		t.Fatalf("save: %v", err)
	}
	if record.ID == nil {
		t.Fatalf("save did not assign an ID")
	}

	got := loadPattern(t, db, *record.ID)
	if got.Type.String != string(HelmChart) || string(got.SourceContent) != "chart-bytes" {
		t.Errorf("type/source = %q/%q, want %q/%q", got.Type.String, got.SourceContent, HelmChart, "chart-bytes")
	}
}

// A design created or imported without a version is stored at 0.0.1. A supplied
// version is kept as given, unless it is not semver, which fails the save.
func TestSaveMesheryPattern_AssignsVersionOnCreate(t *testing.T) {
	tests := []struct {
		name        string
		design      string
		wantVersion string
		wantCode    string
	}{
		{name: "no version", design: persisterTestDesignWithoutVersion, wantVersion: "0.0.1"},
		{name: "supplied version", design: designWithVersion("1.2.3"), wantVersion: "1.2.3"},
		{name: "v-prefixed version", design: designWithVersion("v1.2.3"), wantVersion: "1.2.3"},
		{name: "short version", design: designWithVersion("1.2"), wantVersion: "1.2.0"},
		{name: "invalid version", design: designWithVersion("not-semver"), wantCode: ErrInvalidDesignVersionCode},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			db, mpp := newPatternPersisterTestDB(t)
			record := &MesheryPattern{Name: "new-design", PatternFile: tc.design}

			_, err := mpp.SaveMesheryPattern(record)
			if tc.wantCode != "" {
				if code := mkerrors.GetCode(err); code != tc.wantCode {
					t.Fatalf("error code = %q, want %q (err: %v)", code, tc.wantCode, err)
				}
				if n := countPatterns(t, db); n != 0 {
					t.Errorf("rows = %d, want the invalid design not to be stored", n)
				}
				return
			}

			if err != nil {
				t.Fatalf("save: %v", err)
			}
			if got := storedDesignVersion(t, db, *record.ID); got != tc.wantVersion {
				t.Errorf("stored version = %q, want %q", got, tc.wantVersion)
			}
		})
	}
}

// A JSON design's unmodelled metadata keys (PatternFile_Metadata
// AdditionalProperties) must survive a create, not just receive the version.
func TestSaveMesheryPattern_KeepsSubmittedMetadataOnCreate(t *testing.T) {
	db, mpp := newPatternPersisterTestDB(t)
	record := &MesheryPattern{Name: "new-design", PatternFile: persisterTestDesignJSON}

	if _, err := mpp.SaveMesheryPattern(record); err != nil {
		t.Fatalf("save: %v", err)
	}

	assertStoredMetadataOwner(t, loadPattern(t, db, *record.ID).PatternFile)
	if got := storedDesignVersion(t, db, *record.ID); got != "0.0.1" {
		t.Errorf("stored version = %q, want 0.0.1", got)
	}
}

// An existing design's stored version gets a patch bump.
func TestSaveMesheryPattern_BumpsVersionOnUpdate(t *testing.T) {
	db, mpp := newPatternPersisterTestDB(t)
	id, _ := seedImportedPattern(t, db)

	if _, err := mpp.SaveMesheryPattern(postStylePattern(id)); err != nil {
		t.Fatalf("save: %v", err)
	}

	if got := storedDesignVersion(t, db, id); got != "0.0.2" {
		t.Errorf("stored version = %q, want 0.0.2", got)
	}
}

// Every save of an existing design gets a version above the stored one, also
// when it starts from an older copy, as an open editor or a second tab does.
func TestSaveMesheryPattern_VersionStaysAboveStored(t *testing.T) {
	for _, tc := range []struct {
		name, stored, submitted, want string
	}{
		{"same version", designWithVersion("0.0.5"), designWithVersion("0.0.5"), "0.0.6"},
		{"older copy", designWithVersion("0.0.5"), designWithVersion("0.0.1"), "0.0.6"},
		{"older copy compares as numbers", designWithVersion("0.0.10"), designWithVersion("0.0.9"), "0.0.11"},
		{"newer version supplied", designWithVersion("0.0.5"), designWithVersion("1.2.0"), "1.2.1"},
		{"no version supplied", designWithVersion("0.0.5"), persisterTestDesignWithoutVersion, "0.0.6"},
		{"no version supplied as JSON", designWithVersion("0.0.5"), persisterTestDesignJSON, "0.0.6"},
		{"no version stored", persisterTestDesignWithoutVersion, designWithVersion("0.0.3"), "0.0.4"},
		{"no version on either side", persisterTestDesignWithoutVersion, persisterTestDesignWithoutVersion, "0.0.1"},
		{"stored version is not semver", designWithVersion("not-semver"), designWithVersion("0.0.3"), "0.0.4"},
		{"stored file does not parse", "name: [", designWithVersion("0.0.3"), "0.0.4"},
	} {
		for _, converted := range []bool{false, true} {
			name := tc.name
			if converted {
				name += ", converted"
			}
			t.Run(name, func(t *testing.T) {
				db, mpp := newPatternPersisterTestDB(t)
				id, _ := seedImportedPattern(t, db)
				if err := db.Model(&MesheryPattern{}).Where("id = ?", id).Update("pattern_file", tc.stored).Error; err != nil {
					t.Fatalf("set stored design: %v", err)
				}

				save := mpp.SaveMesheryPattern
				if converted {
					save = mpp.SaveConvertedMesheryPattern
				}
				if _, err := save(&MesheryPattern{ID: &id, Name: "persister-test", PatternFile: tc.submitted}); err != nil {
					t.Fatalf("save: %v", err)
				}
				if got := storedDesignVersion(t, db, id); got != tc.want {
					t.Errorf("stored version = %q, want %q", got, tc.want)
				}
			})
		}
	}
}

// The design configurator sends the version it loaded with every save.
func TestSaveMesheryPattern_RepeatedSavesFromOneCopy(t *testing.T) {
	db, mpp := newPatternPersisterTestDB(t)
	id, _ := seedImportedPattern(t, db)

	for _, want := range []string{"0.0.2", "0.0.3", "0.0.4"} {
		if _, err := mpp.SaveMesheryPattern(postStylePattern(id)); err != nil {
			t.Fatalf("save: %v", err)
		}
		if got := storedDesignVersion(t, db, id); got != want {
			t.Errorf("stored version = %q, want %q", got, want)
		}
	}
}

// Saves running at the same time on separate connections must not read the same
// stored version: each one has to end up with its own.
func TestSaveMesheryPattern_ConcurrentSavesGetDistinctVersions(t *testing.T) {
	dsn := "file:" + filepath.Join(t.TempDir(), "designs.db") + "?cache=private&mode=rwc&_busy_timeout=10000&_journal_mode=WAL"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatalf("get connection pool: %v", err)
	}
	t.Cleanup(func() { _ = pool.Close() })
	if err := db.AutoMigrate(&MesheryPattern{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	id, _ := seedImportedPattern(t, db)
	mpp := &MesheryPatternPersister{DB: &database.Handler{DB: db}}

	const saves = 8
	versions := make([]string, saves)
	errs := make([]error, saves)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < saves; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			body, err := mpp.SaveMesheryPattern(postStylePattern(id))
			if err != nil {
				errs[i] = err
				return
			}
			var saved []MesheryPattern
			if errs[i] = json.Unmarshal(body, &saved); errs[i] != nil || len(saved) != 1 {
				return
			}
			var file struct {
				Version string `yaml:"version"`
			}
			errs[i] = encoding.Unmarshal([]byte(saved[0].PatternFile), &file)
			versions[i] = file.Version
		}()
	}
	close(start)
	wg.Wait()

	seen := map[string]bool{}
	for i, version := range versions {
		if errs[i] != nil {
			t.Fatalf("save %d: %v", i, errs[i])
		}
		if version == "" || seen[version] {
			t.Errorf("save %d got version %q, all versions: %v", i, version, versions)
		}
		seen[version] = true
	}
	if got := storedDesignVersion(t, db, id); got != "0.0.9" {
		t.Errorf("stored version = %q, want 0.0.9 after %d saves", got, saves)
	}
}

// A stored version that is not semver fails the save with a MeshKit error, not
// the raw parse error, and leaves the stored design file alone.
func TestSaveMesheryPattern_InvalidStoredVersionIsMeshKitError(t *testing.T) {
	db, mpp := newPatternPersisterTestDB(t)
	id, _ := seedImportedPattern(t, db)
	invalid := designWithVersion("not-semver")
	if err := db.Model(&MesheryPattern{}).Where("id = ?", id).Update("pattern_file", invalid).Error; err != nil {
		t.Fatalf("set stored version: %v", err)
	}

	// The design editor loads the stored file and saves it back, so the save
	// carries the invalid version.
	_, err := mpp.SaveMesheryPattern(&MesheryPattern{ID: &id, Name: "persister-test", PatternFile: invalid})
	if code := mkerrors.GetCode(err); code != ErrInvalidDesignVersionCode {
		t.Errorf("error code = %q, want %q (err: %v)", code, ErrInvalidDesignVersionCode, err)
	}
	if got := loadPattern(t, db, id).PatternFile; got != invalid {
		t.Errorf("pattern_file = %q, want the stored file left unchanged", got)
	}
}

// The batch save versions designs the same way.
func TestSaveMesheryPatterns_AssignsVersionOnCreate(t *testing.T) {
	db, mpp := newPatternPersisterTestDB(t)

	body, err := mpp.SaveMesheryPatterns([]MesheryPattern{
		{Name: "batch-no-version", PatternFile: persisterTestDesignWithoutVersion},
	})
	if err != nil {
		t.Fatalf("batch save: %v", err)
	}

	var saved []MesheryPattern
	if err := json.Unmarshal(body, &saved); err != nil || len(saved) != 1 {
		t.Fatalf("decode response %s: %v", body, err)
	}
	if got := storedDesignVersion(t, db, *saved[0].ID); got != "0.0.1" {
		t.Errorf("stored version = %q, want 0.0.1", got)
	}
}

// The batch save keeps the submitted metadata the same way.
func TestSaveMesheryPatterns_KeepsSubmittedMetadataOnCreate(t *testing.T) {
	db, mpp := newPatternPersisterTestDB(t)

	body, err := mpp.SaveMesheryPatterns([]MesheryPattern{
		{Name: "batch-json", PatternFile: persisterTestDesignJSON},
	})
	if err != nil {
		t.Fatalf("batch save: %v", err)
	}

	var saved []MesheryPattern
	if err := json.Unmarshal(body, &saved); err != nil || len(saved) != 1 {
		t.Fatalf("decode response %s: %v", body, err)
	}

	assertStoredMetadataOwner(t, loadPattern(t, db, *saved[0].ID).PatternFile)
	if got := storedDesignVersion(t, db, *saved[0].ID); got != "0.0.1" {
		t.Errorf("stored version = %q, want 0.0.1", got)
	}
}

func TestSaveMesheryPattern_CreationIdentityPreservesContents(t *testing.T) {
	for _, tc := range []struct {
		name       string
		file       string
		explicitID bool
	}{
		{"JSON", persisterTestDesignJSONBigNumber, false},
		{"YAML", persisterTestDesign, false},
		{"preassigned ID", persisterTestDesignJSONBigNumber, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, mpp := newPatternPersisterTestDB(t)
			row := &MesheryPattern{Name: "persister-test", PatternFile: tc.file}
			if tc.explicitID {
				id := uuid.Must(uuid.NewV4())
				row.ID = &id
			}
			_, err := mpp.SaveMesheryPattern(row)
			if err != nil {
				t.Fatal(err)
			}
			stored := loadPattern(t, db, *row.ID)
			var file struct {
				ID      uuid.UUID `json:"id"`
				Version string    `json:"version"`
				Name    string    `json:"name"`
			}
			if err := encoding.Unmarshal([]byte(stored.PatternFile), &file); err != nil {
				t.Fatal(err)
			}
			if file.ID != *stored.ID || file.Name != "persister-test" {
				t.Errorf("file id/name = %s/%q, row id/name = %s/%q", file.ID, file.Name, stored.ID, stored.Name)
			}
			if file.Version != "0.0.1" {
				t.Errorf("version = %s, want 0.0.1", file.Version)
			}
			if tc.file == persisterTestDesignJSONBigNumber {
				assertStoredMetadataOwner(t, stored.PatternFile)
				if !strings.Contains(stored.PatternFile, `"buildId":9007199254740993`) {
					t.Errorf("large JSON number changed: %s", stored.PatternFile)
				}
			}
		})
	}
}

func TestSaveMesheryPatterns_CreationIdentity(t *testing.T) {
	db, mpp := newPatternPersisterTestDB(t)
	explicitID := uuid.Must(uuid.NewV4())
	catalogID := uuid.Must(uuid.NewV4())
	catalogSourceID := uuid.Must(uuid.NewV4())
	rows := []MesheryPattern{
		{Name: "one", PatternFile: persisterTestDesignJSONBigNumber},
		{ID: &explicitID, Name: "two", PatternFile: persisterTestDesign},
		{ID: &catalogID, Name: "catalog", Visibility: Published,
			PatternFile: strings.Replace(persisterTestDesign, uuid.Nil.String(), catalogSourceID.String(), 1)},
	}
	body, err := mpp.SaveMesheryPatterns(rows)
	if err != nil {
		t.Fatal(err)
	}
	var saved []MesheryPattern
	if err := json.Unmarshal(body, &saved); err != nil {
		t.Fatal(err)
	}
	if len(saved) != 3 {
		t.Fatalf("saved %d designs, want 3", len(saved))
	}
	for _, row := range saved {
		file, err := patterns.GetPatternFormat(loadPattern(t, db, *row.ID).PatternFile)
		if err != nil {
			t.Fatal(err)
		}
		wantID := *row.ID
		if row.Visibility == Published {
			wantID = catalogSourceID
		}
		if file.ID != wantID {
			t.Errorf("%s: file id %s, want %s", row.Name, file.ID, wantID)
		}
	}
	if *saved[0].ID == *saved[1].ID {
		t.Fatal("batch assigned duplicate IDs")
	}
	assertStoredMetadataOwner(t, loadPattern(t, db, *saved[0].ID).PatternFile)
	if got := loadPattern(t, db, *saved[0].ID).PatternFile; !strings.Contains(got, `"buildId":9007199254740993`) {
		t.Errorf("large JSON number changed: %s", got)
	}
}

func TestSaveMesheryPattern_PublishedSeedKeepsCatalogIdentity(t *testing.T) {
	db, mpp := newPatternPersisterTestDB(t)
	id := uuid.Must(uuid.NewV4())
	sourceID := uuid.Must(uuid.NewV4())
	row := &MesheryPattern{
		ID: &id, Name: "catalog", Visibility: Published,
		PatternFile: strings.Replace(persisterTestDesign, uuid.Nil.String(), sourceID.String(), 1),
	}
	if _, err := mpp.SaveMesheryPattern(row); err != nil {
		t.Fatal(err)
	}
	file, err := patterns.GetPatternFormat(loadPattern(t, db, id).PatternFile)
	if err != nil {
		t.Fatal(err)
	}
	if file.ID != sourceID {
		t.Errorf("catalog file id = %s, want the published source id %s (not row id %s)", file.ID, sourceID, id)
	}
}

func TestSaveMesheryPattern_UpdateDoesNotRepairOldIdentity(t *testing.T) {
	db, mpp := newPatternPersisterTestDB(t)
	id := uuid.Must(uuid.NewV4())
	sourceID := uuid.Must(uuid.NewV4())
	file := strings.Replace(persisterTestDesign, uuid.Nil.String(), sourceID.String(), 1)
	if err := db.Create(&MesheryPattern{ID: &id, Name: "old-import", PatternFile: file}).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := mpp.SaveMesheryPattern(&MesheryPattern{ID: &id, Name: "updated", PatternFile: file}); err != nil {
		t.Fatal(err)
	}
	got := loadPattern(t, db, id)
	parsed, err := patterns.GetPatternFormat(got.PatternFile)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.ID != sourceID || got.Name != "updated" || string(parsed.Version) != "0.0.2" {
		t.Errorf("update changed identity/name/version unexpectedly: %s/%q/%s", parsed.ID, got.Name, parsed.Version)
	}
}

func TestSaveMesheryPattern_UpdateKeepsMatchingIdentity(t *testing.T) {
	db, mpp := newPatternPersisterTestDB(t)
	id := uuid.Must(uuid.NewV4())
	file := strings.Replace(persisterTestDesign, uuid.Nil.String(), id.String(), 1)
	if err := db.Create(&MesheryPattern{ID: &id, Name: "existing", PatternFile: file}).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := mpp.SaveMesheryPattern(&MesheryPattern{ID: &id, Name: "updated", PatternFile: file}); err != nil {
		t.Fatal(err)
	}
	got := loadPattern(t, db, id)
	parsed, err := patterns.GetPatternFormat(got.PatternFile)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.ID != id || got.Name != "updated" || string(parsed.Version) != "0.0.2" {
		t.Errorf("update changed identity/name/version unexpectedly: %s/%q/%s", parsed.ID, got.Name, parsed.Version)
	}
}

// A JSON design's numbers above float64 precision keep their submitted form:
// the save stamps the version into the raw JSON instead of decoding through
// map[string]interface{}, which would store buildId as 9.007199254740992e+15.
func TestSaveMesheryPattern_JSONNumbersKeepSubmittedForm(t *testing.T) {
	db, mpp := newPatternPersisterTestDB(t)
	saves := []struct {
		name string
		save func(t *testing.T) uuid.UUID
	}{
		{"single save", func(t *testing.T) uuid.UUID {
			record := &MesheryPattern{Name: "big-number", PatternFile: persisterTestDesignJSONBigNumber}
			if _, err := mpp.SaveMesheryPattern(record); err != nil {
				t.Fatalf("save: %v", err)
			}
			return *record.ID
		}},
		{"batch save", func(t *testing.T) uuid.UUID {
			body, err := mpp.SaveMesheryPatterns([]MesheryPattern{
				{Name: "batch-big-number", PatternFile: persisterTestDesignJSONBigNumber},
			})
			if err != nil {
				t.Fatalf("batch save: %v", err)
			}
			var saved []MesheryPattern
			if err := json.Unmarshal(body, &saved); err != nil || len(saved) != 1 {
				t.Fatalf("decode response %s: %v", body, err)
			}
			return *saved[0].ID
		}},
	}

	for _, tc := range saves {
		t.Run(tc.name, func(t *testing.T) {
			id := tc.save(t)
			assertStoredJSONStamp(t, loadPattern(t, db, id).PatternFile)
		})
	}
}

// assertStoredJSONStamp checks the stored JSON design file: UseNumber keeps
// numbers as json.Number so the buildId above 2^53 reads back exactly.
func assertStoredJSONStamp(t *testing.T, file string) {
	t.Helper()
	var doc map[string]interface{}
	dec := json.NewDecoder(strings.NewReader(file))
	dec.UseNumber()
	if err := dec.Decode(&doc); err != nil {
		t.Fatalf("parse stored design file %q: %v", file, err)
	}
	if got, _ := doc["version"].(string); got != "0.0.1" {
		t.Errorf("stored version = %q, want 0.0.1 (stored file: %s)", got, file)
	}
	metadata, _ := doc["metadata"].(map[string]interface{})
	if owner, _ := metadata["owner"].(string); owner != "x" {
		t.Errorf("stored metadata.owner = %q, want %q (stored file: %s)", owner, "x", file)
	}
	buildID, ok := metadata["buildId"].(json.Number)
	if !ok || buildID.String() != "9007199254740993" {
		t.Errorf("stored metadata.buildId = %v (%T), want number 9007199254740993 (stored file: %s)", metadata["buildId"], metadata["buildId"], file)
	}
}

// The batch save returns the same MeshKit error body as the single save, so an
// import with an invalid version keeps the 1496 code instead of a nil body.
func TestSaveMesheryPatterns_InvalidVersionReturnsErrorBody(t *testing.T) {
	db, mpp := newPatternPersisterTestDB(t)

	body, err := mpp.SaveMesheryPatterns([]MesheryPattern{
		{Name: "batch-bad-version", PatternFile: designWithVersion("not-semver")},
	})
	if code := mkerrors.GetCode(err); code != ErrInvalidDesignVersionCode {
		t.Fatalf("error code = %q, want %q (err: %v)", code, ErrInvalidDesignVersionCode, err)
	}
	if !strings.Contains(string(body), ErrInvalidDesignVersionCode) {
		t.Errorf("body = %s, want the marshaled %s error", body, ErrInvalidDesignVersionCode)
	}
	if n := countPatterns(t, db); n != 0 {
		t.Errorf("rows = %d, want the invalid design not to be stored", n)
	}
}

// A clone is a new design: it takes the source's content, but not its creation
// time, usage counters, catalog data or design-file identity.
func TestCloneMesheryPattern_InsertsNewRow(t *testing.T) {
	db, mpp := newPatternPersisterTestDB(t)
	id, seed := seedImportedPattern(t, db)
	if err := db.Model(&MesheryPattern{}).Where("id = ?", id).
		Updates(map[string]interface{}{"share_count": 3, "download_count": 7, "deployment_count": 4}).Error; err != nil {
		t.Fatalf("set counters: %v", err)
	}

	if _, err := mpp.CloneMesheryPattern(id.String(), &MesheryClonePatternRequestBody{Name: "copy"}); err != nil {
		t.Fatalf("clone: %v", err)
	}

	if n := countPatterns(t, db); n != 2 {
		t.Fatalf("rows = %d, want 2", n)
	}
	var clone MesheryPattern
	if err := db.First(&clone, "name = ?", "copy").Error; err != nil {
		t.Fatalf("load clone: %v", err)
	}
	if clone.Visibility != Private {
		t.Errorf("clone visibility = %q, want %q", clone.Visibility, Private)
	}
	if clone.CreatedAt == nil || clone.CreatedAt.Equal(persisterTestCreatedAt) {
		t.Errorf("clone created_at = %v, want the clone's own creation time", clone.CreatedAt)
	}
	if counts := [5]int{clone.ViewCount, clone.ShareCount, clone.DownloadCount, clone.CloneCount, clone.DeploymentCount}; counts != [5]int{} {
		t.Errorf("clone counters (view, share, download, clone, deploy) = %v, want all zero", counts)
	}
	if clone.CatalogData.PatternInfo != "" || clone.CatalogData.PatternCaveats != "" {
		t.Errorf("clone catalog_data = %+v, want empty", clone.CatalogData)
	}
	if string(clone.SourceContent) != string(seed.SourceContent) || clone.Type != seed.Type {
		t.Errorf("clone type/source = %q/%q, want the source's", clone.Type.String, clone.SourceContent)
	}
	pf, err := patterns.GetPatternFormat(clone.PatternFile)
	if err != nil {
		t.Fatalf("parse clone design file: %v", err)
	}
	if pf.ID != *clone.ID || pf.Name != "copy" || pf.Version != "0.0.1" {
		t.Errorf("clone design file id/name/version = %s/%q/%s, want %s/%q/0.0.1", pf.ID, pf.Name, pf.Version, clone.ID, "copy")
	}
	if original := loadPattern(t, db, id); original.Name != "persister-test" || original.PatternFile != seed.PatternFile {
		t.Errorf("original changed by the clone: name %q, design file %q", original.Name, original.PatternFile)
	}
}

// Cloning must keep data the pattern schema leaves unmodelled: design
// metadata, component styles and metadata.dependsOn ordering all live in
// AdditionalProperties, which re-marshalling the parsed design drops.
func TestCloneMesheryPattern_PreservesUnmodelledData(t *testing.T) {
	db, mpp := newPatternPersisterTestDB(t)
	id := uuid.Must(uuid.NewV4())
	source := MesheryPattern{
		ID:         &id,
		Name:       "persister-test",
		Visibility: Private,
		PatternFile: `name: persister-test
id: ` + id.String() + `
schemaVersion: designs.meshery.io/v1beta1
version: 1.2.3
metadata:
  owner: keep-me
components:
  - id: 11111111-1111-1111-1111-111111111111
    displayName: widget
    metadata:
      dependsOn:
        - crd
        - namespace
      styles:
        positionX: 42
relationships: []
`,
	}
	if err := db.Create(&source).Error; err != nil {
		t.Fatalf("seed pattern: %v", err)
	}

	if _, err := mpp.CloneMesheryPattern(id.String(), &MesheryClonePatternRequestBody{Name: "copy"}); err != nil {
		t.Fatalf("clone: %v", err)
	}

	var clone MesheryPattern
	if err := db.First(&clone, "name = ?", "copy").Error; err != nil {
		t.Fatalf("load clone: %v", err)
	}
	for _, want := range []string{"owner: keep-me", "dependsOn", "- crd", "- namespace", "positionX: 42"} {
		if !strings.Contains(clone.PatternFile, want) {
			t.Errorf("clone design file missing %q (file: %s)", want, clone.PatternFile)
		}
	}
	if crd, namespace := strings.Index(clone.PatternFile, "- crd"), strings.Index(clone.PatternFile, "- namespace"); crd < 0 || namespace < 0 || crd > namespace {
		t.Errorf("clone dependsOn order not preserved: - crd at %d, - namespace at %d (file: %s)", crd, namespace, clone.PatternFile)
	}
	pf, err := patterns.GetPatternFormat(clone.PatternFile)
	if err != nil {
		t.Fatalf("parse clone design file: %v", err)
	}
	if pf.ID != *clone.ID || pf.Name != "copy" || pf.Version != "0.0.1" {
		t.Errorf("clone design file id/name/version = %s/%q/%s, want %s/%q/0.0.1", pf.ID, pf.Name, pf.Version, clone.ID, "copy")
	}
}

// A JSON-stored design clones through the same splice, keeping unmodelled
// metadata byte-identical.
func TestCloneMesheryPattern_PreservesUnmodelledDataJSON(t *testing.T) {
	db, mpp := newPatternPersisterTestDB(t)
	id := uuid.Must(uuid.NewV4())
	source := MesheryPattern{
		ID:          &id,
		Name:        "persister-test",
		Visibility:  Private,
		PatternFile: `{"name":"persister-test","id":"` + id.String() + `","schemaVersion":"designs.meshery.io/v1beta1","version":"1.2.3","components":[],"relationships":[],"metadata":{"owner":"keep-me","buildId":9007199254740993}}`,
	}
	if err := db.Create(&source).Error; err != nil {
		t.Fatalf("seed pattern: %v", err)
	}
	if _, err := mpp.CloneMesheryPattern(id.String(), &MesheryClonePatternRequestBody{Name: "copy"}); err != nil {
		t.Fatalf("clone: %v", err)
	}
	var clone MesheryPattern
	if err := db.First(&clone, "name = ?", "copy").Error; err != nil {
		t.Fatalf("load clone: %v", err)
	}
	for _, want := range []string{`"owner":"keep-me"`, `"buildId":9007199254740993`, `"name":"copy"`, `"version":"0.0.1"`, `"id":"` + clone.ID.String() + `"`} {
		if !strings.Contains(clone.PatternFile, want) {
			t.Errorf("clone design file missing %s (file: %s)", want, clone.PatternFile)
		}
	}
}

func TestReplaceSeededPatterns_InsertsSeededDesigns(t *testing.T) {
	db, mpp := newPatternPersisterTestDB(t)

	seeded := make([]*MesheryPattern, 0, 2)
	for _, name := range []string{"seed-a", "seed-b"} {
		id := uuid.Must(uuid.NewV4())
		seeded = append(seeded, &MesheryPattern{ID: &id, Name: name, PatternFile: persisterTestDesign, Visibility: Published})
	}
	for pass := 0; pass < 2; pass++ {
		if err := mpp.ReplaceSeededPatterns(seeded); err != nil {
			t.Fatalf("replace seeded patterns (pass %d): %v", pass, err)
		}
	}

	if n := countPatterns(t, db); n != 2 {
		t.Errorf("rows = %d, want 2", n)
	}
}

// Reseeding the catalog must keep a published design's row ID when its catalog
// name is unchanged, so workspace mappings keyed by design_id still resolve.
func TestReplaceSeededPatterns_PreservesCatalogDesignIDs(t *testing.T) {
	db, mpp := newPatternPersisterTestDB(t)
	if err := db.AutoMigrate(&schemasWorkspace.WorkspacesDesignsMapping{}); err != nil {
		t.Fatalf("migrate workspace design mappings: %v", err)
	}

	firstID := uuid.Must(uuid.NewV4())
	if err := mpp.ReplaceSeededPatterns([]*MesheryPattern{{
		ID:          &firstID,
		Name:        "catalog-demo",
		PatternFile: persisterTestDesign,
		Visibility:  Published,
	}}); err != nil {
		t.Fatalf("initial seed: %v", err)
	}

	workspaceID := uuid.Must(uuid.NewV4())
	wp := &WorkspacePersister{DB: &database.Handler{DB: db}}
	if _, err := wp.AddDesignToWorkspace(workspaceID, firstID); err != nil {
		t.Fatalf("assign seeded design to workspace: %v", err)
	}

	freshID := uuid.Must(uuid.NewV4())
	if err := mpp.ReplaceSeededPatterns([]*MesheryPattern{{
		ID:          &freshID,
		Name:        "catalog-demo",
		PatternFile: persisterTestDesign,
		Visibility:  Published,
	}}); err != nil {
		t.Fatalf("reseed catalog: %v", err)
	}

	if n := countPatterns(t, db); n != 1 {
		t.Fatalf("rows = %d, want 1", n)
	}
	var stored MesheryPattern
	if err := db.First(&stored, "name = ?", "catalog-demo").Error; err != nil {
		t.Fatalf("load reseeded design: %v", err)
	}
	if stored.ID == nil || *stored.ID != firstID {
		t.Fatalf("reseeded design id = %v, want preserved id %s", stored.ID, firstID)
	}
	if *stored.ID == freshID {
		t.Fatalf("reseeded design used fresh id %s instead of preserved id %s", freshID, firstID)
	}

	raw, err := wp.GetWorkspaceDesigns(workspaceID, "", "", "0", "10", `{"assigned":true}`, nil)
	if err != nil {
		t.Fatalf("list workspace designs: %v", err)
	}
	var page schemasWorkspace.MesheryDesignPage
	if err := json.Unmarshal(raw, &page); err != nil {
		t.Fatalf("decode workspace design page %s: %v", raw, err)
	}
	if page.TotalCount != 1 || len(page.Designs) != 1 {
		t.Fatalf("workspace designs after reseed = (totalCount=%d, len=%d), want (1, 1)", page.TotalCount, len(page.Designs))
	}
}

func TestReplaceSeededPatterns_DuplicateSeededNameKeepsDistinctIDs(t *testing.T) {
	db, mpp := newPatternPersisterTestDB(t)

	preservedID := uuid.Must(uuid.NewV4())
	if err := mpp.ReplaceSeededPatterns([]*MesheryPattern{{
		ID:          &preservedID,
		Name:        "catalog-demo",
		PatternFile: persisterTestDesign,
		Visibility:  Published,
	}}); err != nil {
		t.Fatalf("initial seed: %v", err)
	}

	seeded := make([]*MesheryPattern, 0, 2)
	for range 2 {
		id := uuid.Must(uuid.NewV4())
		seeded = append(seeded, &MesheryPattern{
			ID:          &id,
			Name:        "catalog-demo",
			PatternFile: persisterTestDesign,
			Visibility:  Published,
		})
	}
	if err := mpp.ReplaceSeededPatterns(seeded); err != nil {
		t.Fatalf("reseed duplicate catalog names: %v", err)
	}

	var stored []MesheryPattern
	if err := db.Where("visibility = ?", Published).Find(&stored).Error; err != nil {
		t.Fatalf("load reseeded designs: %v", err)
	}
	if len(stored) != 2 {
		t.Fatalf("rows = %d, want 2 duplicate-named catalog designs kept separate", len(stored))
	}
	seen := make(map[uuid.UUID]bool, len(stored))
	for _, pattern := range stored {
		if pattern.ID == nil {
			t.Fatalf("stored design has nil id")
		}
		if seen[*pattern.ID] {
			t.Fatalf("duplicate catalog designs share id %s", *pattern.ID)
		}
		seen[*pattern.ID] = true
	}
	if !seen[preservedID] {
		t.Errorf("stored ids = %v, want preserved id %s retained once", seen, preservedID)
	}
}

func TestReplaceSeededPatterns_DuplicatePublishedNamesPreserveEveryID(t *testing.T) {
	db, mpp := newPatternPersisterTestDB(t)

	wantIDs := []uuid.UUID{uuid.Must(uuid.NewV4()), uuid.Must(uuid.NewV4())}
	for _, id := range wantIDs {
		if err := db.Create(&MesheryPattern{
			ID:          &id,
			Name:        "catalog-demo",
			PatternFile: persisterTestDesign,
			Visibility:  Published,
		}).Error; err != nil {
			t.Fatalf("store duplicate published design: %v", err)
		}
	}

	seeded := make([]*MesheryPattern, 0, 2)
	for range 2 {
		id := uuid.Must(uuid.NewV4())
		seeded = append(seeded, &MesheryPattern{
			ID:          &id,
			Name:        "catalog-demo",
			PatternFile: persisterTestDesign,
			Visibility:  Published,
		})
	}
	if err := mpp.ReplaceSeededPatterns(seeded); err != nil {
		t.Fatalf("reseed duplicate catalog names: %v", err)
	}

	var stored []MesheryPattern
	if err := db.Where("visibility = ?", Published).Find(&stored).Error; err != nil {
		t.Fatalf("load reseeded designs: %v", err)
	}
	if len(stored) != 2 {
		t.Fatalf("rows = %d, want 2", len(stored))
	}
	seen := make(map[uuid.UUID]bool, len(stored))
	for _, pattern := range stored {
		if pattern.ID == nil {
			t.Fatalf("stored design has nil id")
		}
		seen[*pattern.ID] = true
	}
	for _, want := range wantIDs {
		if !seen[want] {
			t.Errorf("stored ids = %v, want preserved id %s", seen, want)
		}
	}
}

func TestReplaceSeededPatterns_DuplicatePublishedNamesRemapMappings(t *testing.T) {
	db, mpp := newPatternPersisterTestDB(t)
	if err := db.AutoMigrate(&schemasWorkspace.WorkspacesDesignsMapping{}); err != nil {
		t.Fatalf("migrate workspace design mappings: %v", err)
	}

	duplicateIDs := []uuid.UUID{uuid.Must(uuid.NewV4()), uuid.Must(uuid.NewV4())}
	for _, id := range duplicateIDs {
		if err := db.Create(&MesheryPattern{
			ID:          &id,
			Name:        "catalog-demo",
			PatternFile: persisterTestDesign,
			Visibility:  Published,
		}).Error; err != nil {
			t.Fatalf("store duplicate published design: %v", err)
		}
	}
	removedID := uuid.Must(uuid.NewV4())
	if err := db.Create(&MesheryPattern{
		ID:          &removedID,
		Name:        "removed-demo",
		PatternFile: persisterTestDesign,
		Visibility:  Published,
	}).Error; err != nil {
		t.Fatalf("store removed published design: %v", err)
	}

	wp := &WorkspacePersister{DB: &database.Handler{DB: db}}
	workspaces := []uuid.UUID{uuid.Must(uuid.NewV4()), uuid.Must(uuid.NewV4()), uuid.Must(uuid.NewV4())}
	removedWorkspace := uuid.Must(uuid.NewV4())
	for i, mapping := range []struct {
		workspaceID uuid.UUID
		designID    uuid.UUID
	}{
		{workspaces[0], duplicateIDs[0]},
		{workspaces[1], duplicateIDs[1]},
		{workspaces[2], duplicateIDs[0]},
		{workspaces[2], duplicateIDs[1]},
		{removedWorkspace, removedID},
	} {
		if _, err := wp.AddDesignToWorkspace(mapping.workspaceID, mapping.designID); err != nil {
			t.Fatalf("mapping #%d: %v", i, err)
		}
	}

	seedID := uuid.Must(uuid.NewV4())
	if err := mpp.ReplaceSeededPatterns([]*MesheryPattern{{
		ID:          &seedID,
		Name:        "catalog-demo",
		PatternFile: persisterTestDesign,
		Visibility:  Published,
	}}); err != nil {
		t.Fatalf("reseed catalog: %v", err)
	}

	var stored []MesheryPattern
	if err := db.Where("visibility = ?", Published).Find(&stored).Error; err != nil {
		t.Fatalf("load reseeded designs: %v", err)
	}
	if len(stored) != 1 || stored[0].ID == nil {
		t.Fatalf("stored published designs = %d, want 1 with an id", len(stored))
	}
	retained := *stored[0].ID
	if retained != duplicateIDs[0] && retained != duplicateIDs[1] {
		t.Fatalf("retained id = %s, want one of the duplicate ids", retained)
	}

	for i, workspaceID := range workspaces {
		var mappings []schemasWorkspace.WorkspacesDesignsMapping
		if err := db.Where("workspace_id = ?", workspaceID).Find(&mappings).Error; err != nil {
			t.Fatalf("workspace %d mappings: %v", i, err)
		}
		if len(mappings) != 1 || mappings[0].DesignID != retained {
			t.Errorf("workspace %d mappings = %+v, want one mapping to retained id %s", i, mappings, retained)
		}

		raw, err := wp.GetWorkspaceDesigns(workspaceID, "", "", "0", "10", `{"assigned":true}`, nil)
		if err != nil {
			t.Fatalf("workspace %d designs: %v", i, err)
		}
		var page schemasWorkspace.MesheryDesignPage
		if err := json.Unmarshal(raw, &page); err != nil {
			t.Fatalf("decode workspace %d design page %s: %v", i, raw, err)
		}
		if page.TotalCount != 1 || len(page.Designs) != 1 {
			t.Errorf("workspace %d designs = (totalCount=%d, len=%d), want (1, 1)", i, page.TotalCount, len(page.Designs))
		}
	}

	var removedMappings int64
	if err := db.Model(&schemasWorkspace.WorkspacesDesignsMapping{}).
		Where("design_id = ?", removedID).Count(&removedMappings).Error; err != nil {
		t.Fatalf("count removed design mappings: %v", err)
	}
	if removedMappings != 0 {
		t.Errorf("removed design mappings = %d, want 0", removedMappings)
	}
}

// catalogDesignWithID returns a catalog design whose display name is shared
// with another catalog entry but whose top-level design ID and embedded name
// identify the exact entry.
func catalogDesignWithID(designID uuid.UUID, embeddedName string) string {
	design := strings.Replace(persisterTestDesign, "00000000-0000-0000-0000-000000000000", designID.String(), 1)
	return strings.Replace(design, "name: persister-test", "name: "+embeddedName, 1)
}

func TestReplaceSeededPatterns_DuplicateNamesPairByCatalogDesignID(t *testing.T) {
	db, mpp := newPatternPersisterTestDB(t)
	if err := db.AutoMigrate(&schemasWorkspace.WorkspacesDesignsMapping{}); err != nil {
		t.Fatalf("migrate workspace design mappings: %v", err)
	}

	type catalogEntry struct {
		rowID        uuid.UUID
		designID     uuid.UUID
		embeddedName string
		workspaceID  uuid.UUID
	}
	first := catalogEntry{
		rowID:        uuid.Must(uuid.NewV4()),
		designID:     uuid.Must(uuid.NewV4()),
		embeddedName: "catalog-first",
		workspaceID:  uuid.Must(uuid.NewV4()),
	}
	second := catalogEntry{
		rowID:        uuid.Must(uuid.NewV4()),
		designID:     uuid.Must(uuid.NewV4()),
		embeddedName: "catalog-second",
		workspaceID:  uuid.Must(uuid.NewV4()),
	}

	// Store the entries in the opposite order from the incoming catalog so a
	// name-only pairing would swap their preserved IDs.
	for _, entry := range []catalogEntry{second, first} {
		pattern := MesheryPattern{
			ID:          &entry.rowID,
			Name:        "catalog-demo",
			PatternFile: catalogDesignWithID(entry.designID, entry.embeddedName),
			Visibility:  Published,
		}
		if err := db.Create(&pattern).Error; err != nil {
			t.Fatalf("store %s: %v", entry.embeddedName, err)
		}
	}

	wp := &WorkspacePersister{DB: &database.Handler{DB: db}}
	for _, entry := range []catalogEntry{first, second} {
		if _, err := wp.AddDesignToWorkspace(entry.workspaceID, entry.rowID); err != nil {
			t.Fatalf("assign %s to workspace: %v", entry.embeddedName, err)
		}
	}

	seeded := make([]*MesheryPattern, 0, 2)
	for _, entry := range []catalogEntry{first, second} {
		id := uuid.Must(uuid.NewV4())
		seeded = append(seeded, &MesheryPattern{
			ID:          &id,
			Name:        "catalog-demo",
			PatternFile: catalogDesignWithID(entry.designID, entry.embeddedName),
			Visibility:  Published,
		})
	}
	if err := mpp.ReplaceSeededPatterns(seeded); err != nil {
		t.Fatalf("reseed duplicate catalog names: %v", err)
	}

	for _, entry := range []catalogEntry{first, second} {
		var stored MesheryPattern
		if err := db.First(&stored, "id = ?", entry.rowID).Error; err != nil {
			t.Fatalf("load preserved row for %s: %v", entry.embeddedName, err)
		}
		pf, err := patterns.GetPatternFormat(stored.PatternFile)
		if err != nil {
			t.Fatalf("parse stored design for %s: %v", entry.embeddedName, err)
		}
		if pf.ID != entry.designID || pf.Name != entry.embeddedName {
			t.Errorf("row %s content = (designID=%s, name=%q), want (%s, %q)", entry.rowID, pf.ID, pf.Name, entry.designID, entry.embeddedName)
		}

		raw, err := wp.GetWorkspaceDesigns(entry.workspaceID, "", "", "0", "10", `{"assigned":true}`, nil)
		if err != nil {
			t.Fatalf("list workspace designs for %s: %v", entry.embeddedName, err)
		}
		var page schemasWorkspace.MesheryDesignPage
		if err := json.Unmarshal(raw, &page); err != nil {
			t.Fatalf("decode workspace design page for %s %s: %v", entry.embeddedName, raw, err)
		}
		if page.TotalCount != 1 || len(page.Designs) != 1 {
			t.Fatalf("workspace designs for %s = (totalCount=%d, len=%d), want (1, 1)", entry.embeddedName, page.TotalCount, len(page.Designs))
		}
		design := page.Designs[0]
		if design.ID != entry.rowID || design.PatternFile == nil ||
			design.PatternFile.ID != entry.designID || design.PatternFile.Name != entry.embeddedName {
			t.Errorf("workspace %s resolved to design (rowID=%s, patternFile=%+v), want (rowID=%s, designID=%s, name=%q)",
				entry.workspaceID, design.ID, design.PatternFile, entry.rowID, entry.designID, entry.embeddedName)
		}
	}
}

func TestReplaceSeededPatterns_MixedLegacyAndIDBearingDuplicateNames(t *testing.T) {
	type catalogEntry struct {
		rowID        uuid.UUID
		designID     uuid.UUID
		embeddedName string
		patternFile  string
		workspaceID  uuid.UUID
	}
	legacy := catalogEntry{
		rowID:        uuid.Must(uuid.NewV4()),
		embeddedName: "catalog-legacy",
		patternFile:  strings.Replace(persisterTestDesign, "name: persister-test", "name: catalog-legacy", 1),
		workspaceID:  uuid.Must(uuid.NewV4()),
	}
	idBearing := catalogEntry{
		rowID:        uuid.Must(uuid.NewV4()),
		designID:     uuid.Must(uuid.NewV4()),
		embeddedName: "catalog-id-bearing",
		workspaceID:  uuid.Must(uuid.NewV4()),
	}
	idBearing.patternFile = catalogDesignWithID(idBearing.designID, idBearing.embeddedName)

	tests := []struct {
		name   string
		seeded []catalogEntry
	}{
		{name: "legacy seed first", seeded: []catalogEntry{legacy, idBearing}},
		{name: "ID-bearing seed first", seeded: []catalogEntry{idBearing, legacy}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			db, mpp := newPatternPersisterTestDB(t)
			if err := db.AutoMigrate(&schemasWorkspace.WorkspacesDesignsMapping{}); err != nil {
				t.Fatalf("migrate workspace design mappings: %v", err)
			}

			// Store the ID-bearing row first so a legacy seed that considers
			// every same-name row would claim it instead of the legacy row.
			for _, entry := range []catalogEntry{idBearing, legacy} {
				pattern := MesheryPattern{
					ID:          &entry.rowID,
					Name:        "catalog-demo",
					PatternFile: entry.patternFile,
					Visibility:  Published,
				}
				if err := db.Create(&pattern).Error; err != nil {
					t.Fatalf("store %s: %v", entry.embeddedName, err)
				}
			}

			wp := &WorkspacePersister{DB: &database.Handler{DB: db}}
			for _, entry := range []catalogEntry{legacy, idBearing} {
				if _, err := wp.AddDesignToWorkspace(entry.workspaceID, entry.rowID); err != nil {
					t.Fatalf("assign %s to workspace: %v", entry.embeddedName, err)
				}
			}

			seeded := make([]*MesheryPattern, 0, len(tc.seeded))
			for _, entry := range tc.seeded {
				id := uuid.Must(uuid.NewV4())
				seeded = append(seeded, &MesheryPattern{
					ID:          &id,
					Name:        "catalog-demo",
					PatternFile: entry.patternFile,
					Visibility:  Published,
				})
			}
			if err := mpp.ReplaceSeededPatterns(seeded); err != nil {
				t.Fatalf("reseed mixed legacy and ID-bearing catalog names: %v", err)
			}

			for _, entry := range []catalogEntry{legacy, idBearing} {
				var stored MesheryPattern
				if err := db.First(&stored, "id = ?", entry.rowID).Error; err != nil {
					t.Fatalf("load preserved row for %s: %v", entry.embeddedName, err)
				}
				pf, err := patterns.GetPatternFormat(stored.PatternFile)
				if err != nil {
					t.Fatalf("parse stored design for %s: %v", entry.embeddedName, err)
				}
				if pf.Name != entry.embeddedName || pf.ID != entry.designID {
					t.Errorf("row %s content = (designID=%s, name=%q), want (%s, %q)", entry.rowID, pf.ID, pf.Name, entry.designID, entry.embeddedName)
				}

				var mappings []schemasWorkspace.WorkspacesDesignsMapping
				if err := db.Where("workspace_id = ?", entry.workspaceID).Find(&mappings).Error; err != nil {
					t.Fatalf("load workspace mappings for %s: %v", entry.embeddedName, err)
				}
				if len(mappings) != 1 || mappings[0].DesignID != entry.rowID {
					t.Errorf("workspace %s mappings = %+v, want one mapping to %s", entry.embeddedName, mappings, entry.rowID)
				}

				raw, err := wp.GetWorkspaceDesigns(entry.workspaceID, "", "", "0", "10", `{"assigned":true}`, nil)
				if err != nil {
					t.Fatalf("list workspace designs for %s: %v", entry.embeddedName, err)
				}
				var page schemasWorkspace.MesheryDesignPage
				if err := json.Unmarshal(raw, &page); err != nil {
					t.Fatalf("decode workspace design page for %s %s: %v", entry.embeddedName, raw, err)
				}
				if page.TotalCount != 1 || len(page.Designs) != 1 {
					t.Fatalf("workspace designs for %s = (totalCount=%d, len=%d), want (1, 1)", entry.embeddedName, page.TotalCount, len(page.Designs))
				}
				design := page.Designs[0]
				if design.ID != entry.rowID || design.PatternFile == nil ||
					design.PatternFile.ID != entry.designID || design.PatternFile.Name != entry.embeddedName {
					t.Errorf("workspace %s resolved to design (rowID=%s, patternFile=%+v), want (rowID=%s, designID=%s, name=%q)",
						entry.workspaceID, design.ID, design.PatternFile, entry.rowID, entry.designID, entry.embeddedName)
				}
			}
		})
	}
}

// When the existing catalog has only a legacy row, a legacy seed keeps that
// row and its workspace mapping even when an unmatched ID-bearing seed with the
// same name is listed first.
func TestReplaceSeededPatterns_IDBearingFallbackYieldsToLegacySeed(t *testing.T) {
	legacyPattern := strings.Replace(persisterTestDesign, "name: persister-test", "name: catalog-legacy", 1)
	idBearingDesignID := uuid.Must(uuid.NewV4())
	idBearingPattern := catalogDesignWithID(idBearingDesignID, "catalog-id-bearing")

	tests := []struct {
		name   string
		seeded []string
	}{
		{name: "legacy seed first", seeded: []string{legacyPattern, idBearingPattern}},
		{name: "ID-bearing seed first", seeded: []string{idBearingPattern, legacyPattern}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			db, mpp := newPatternPersisterTestDB(t)
			if err := db.AutoMigrate(&schemasWorkspace.WorkspacesDesignsMapping{}); err != nil {
				t.Fatalf("migrate workspace design mappings: %v", err)
			}

			legacyRowID := uuid.Must(uuid.NewV4())
			if err := db.Create(&MesheryPattern{
				ID:          &legacyRowID,
				Name:        "catalog-demo",
				PatternFile: legacyPattern,
				Visibility:  Published,
			}).Error; err != nil {
				t.Fatalf("store legacy published design: %v", err)
			}
			wp := &WorkspacePersister{DB: &database.Handler{DB: db}}
			workspaceID := uuid.Must(uuid.NewV4())
			if _, err := wp.AddDesignToWorkspace(workspaceID, legacyRowID); err != nil {
				t.Fatalf("assign legacy design to workspace: %v", err)
			}

			seeded := make([]*MesheryPattern, 0, len(tc.seeded))
			freshIDs := make(map[string]uuid.UUID, len(tc.seeded))
			for _, patternFile := range tc.seeded {
				id := uuid.Must(uuid.NewV4())
				freshIDs[patternFile] = id
				seeded = append(seeded, &MesheryPattern{
					ID:          &id,
					Name:        "catalog-demo",
					PatternFile: patternFile,
					Visibility:  Published,
				})
			}
			if err := mpp.ReplaceSeededPatterns(seeded); err != nil {
				t.Fatalf("reseed legacy and ID-bearing catalog entries: %v", err)
			}

			var stored []MesheryPattern
			if err := db.Where("visibility = ?", Published).Find(&stored).Error; err != nil {
				t.Fatalf("load reseeded designs: %v", err)
			}
			if len(stored) != 2 {
				t.Fatalf("rows = %d, want 2", len(stored))
			}
			var legacyRow, idBearingRow *MesheryPattern
			for i := range stored {
				pf, err := patterns.GetPatternFormat(stored[i].PatternFile)
				if err != nil {
					t.Fatalf("parse stored design: %v", err)
				}
				if stored[i].ID == nil {
					t.Fatalf("stored design %q has nil id", pf.Name)
				}
				switch pf.ID {
				case uuid.Nil:
					if pf.Name != "catalog-legacy" {
						t.Errorf("legacy design name = %q, want %q", pf.Name, "catalog-legacy")
					}
					legacyRow = &stored[i]
				case idBearingDesignID:
					if pf.Name != "catalog-id-bearing" {
						t.Errorf("ID-bearing design name = %q, want %q", pf.Name, "catalog-id-bearing")
					}
					idBearingRow = &stored[i]
				default:
					t.Errorf("unexpected stored design (id=%s, name=%q)", pf.ID, pf.Name)
				}
			}
			if legacyRow == nil || idBearingRow == nil {
				t.Fatalf("stored designs = (legacy=%v, idBearing=%v), want both", legacyRow, idBearingRow)
			}
			if *legacyRow.ID != legacyRowID {
				t.Errorf("legacy design row id = %s, want preserved %s", *legacyRow.ID, legacyRowID)
			}
			wantFreshID := freshIDs[idBearingPattern]
			if *idBearingRow.ID == legacyRowID {
				t.Errorf("ID-bearing design claimed legacy row id %s", legacyRowID)
			}
			if *idBearingRow.ID != wantFreshID {
				t.Errorf("ID-bearing design row id = %s, want fresh id %s", *idBearingRow.ID, wantFreshID)
			}

			var mappings []schemasWorkspace.WorkspacesDesignsMapping
			if err := db.Where("workspace_id = ?", workspaceID).Find(&mappings).Error; err != nil {
				t.Fatalf("load workspace mappings: %v", err)
			}
			if len(mappings) != 1 || mappings[0].DesignID != legacyRowID {
				t.Errorf("legacy workspace mappings = %+v, want one mapping to preserved legacy row %s", mappings, legacyRowID)
			}
			raw, err := wp.GetWorkspaceDesigns(workspaceID, "", "", "0", "10", `{"assigned":true}`, nil)
			if err != nil {
				t.Fatalf("list workspace designs: %v", err)
			}
			var page schemasWorkspace.MesheryDesignPage
			if err := json.Unmarshal(raw, &page); err != nil {
				t.Fatalf("decode workspace design page %s: %v", raw, err)
			}
			if page.TotalCount != 1 || len(page.Designs) != 1 {
				t.Fatalf("workspace designs = (totalCount=%d, len=%d), want (1, 1)", page.TotalCount, len(page.Designs))
			}
			design := page.Designs[0]
			if design.ID != legacyRowID || design.PatternFile == nil ||
				design.PatternFile.ID != uuid.Nil || design.PatternFile.Name != "catalog-legacy" {
				t.Errorf("workspace resolved to design (rowID=%s, patternFile=%+v), want legacy row %s with legacy content",
					design.ID, design.PatternFile, legacyRowID)
			}
		})
	}
}

func TestReplaceSeededPatterns_MixedDuplicateLegacyRowsKeepLegacyRemap(t *testing.T) {
	type storedEntry struct {
		rowID        uuid.UUID
		designID     uuid.UUID
		embeddedName string
		patternFile  string
		workspaceID  uuid.UUID
	}
	legacyPattern := strings.Replace(persisterTestDesign, "name: persister-test", "name: catalog-legacy", 1)
	idBearing := storedEntry{
		rowID:        uuid.Must(uuid.NewV4()),
		designID:     uuid.Must(uuid.NewV4()),
		embeddedName: "catalog-id-bearing",
		workspaceID:  uuid.Must(uuid.NewV4()),
	}
	idBearing.patternFile = catalogDesignWithID(idBearing.designID, idBearing.embeddedName)
	legacyRows := []storedEntry{
		{
			rowID:        uuid.Must(uuid.NewV4()),
			embeddedName: "catalog-legacy",
			patternFile:  legacyPattern,
			workspaceID:  uuid.Must(uuid.NewV4()),
		},
		{
			rowID:        uuid.Must(uuid.NewV4()),
			embeddedName: "catalog-legacy",
			patternFile:  legacyPattern,
			workspaceID:  uuid.Must(uuid.NewV4()),
		},
	}

	tests := []struct {
		name   string
		seeded []string
	}{
		{name: "legacy seed first", seeded: []string{legacyPattern, idBearing.patternFile}},
		{name: "ID-bearing seed first", seeded: []string{idBearing.patternFile, legacyPattern}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			db, mpp := newPatternPersisterTestDB(t)
			if err := db.AutoMigrate(&schemasWorkspace.WorkspacesDesignsMapping{}); err != nil {
				t.Fatalf("migrate workspace design mappings: %v", err)
			}

			existing := append([]storedEntry{idBearing}, legacyRows...)
			for _, entry := range existing {
				pattern := MesheryPattern{
					ID:          &entry.rowID,
					Name:        "catalog-demo",
					PatternFile: entry.patternFile,
					Visibility:  Published,
				}
				if err := db.Create(&pattern).Error; err != nil {
					t.Fatalf("store %s: %v", entry.embeddedName, err)
				}
			}

			wp := &WorkspacePersister{DB: &database.Handler{DB: db}}
			for _, entry := range existing {
				if _, err := wp.AddDesignToWorkspace(entry.workspaceID, entry.rowID); err != nil {
					t.Fatalf("assign %s to workspace: %v", entry.embeddedName, err)
				}
			}

			seeded := make([]*MesheryPattern, 0, len(tc.seeded))
			for _, patternFile := range tc.seeded {
				id := uuid.Must(uuid.NewV4())
				seeded = append(seeded, &MesheryPattern{
					ID:          &id,
					Name:        "catalog-demo",
					PatternFile: patternFile,
					Visibility:  Published,
				})
			}
			if err := mpp.ReplaceSeededPatterns(seeded); err != nil {
				t.Fatalf("reseed mixed legacy duplicates and ID-bearing catalog names: %v", err)
			}

			var stored []MesheryPattern
			if err := db.Where("visibility = ?", Published).Find(&stored).Error; err != nil {
				t.Fatalf("load reseeded designs: %v", err)
			}
			if len(stored) != 2 {
				t.Fatalf("rows = %d, want 2 (one legacy duplicate and one ID-bearing design)", len(stored))
			}
			var retainedLegacyID uuid.UUID
			for _, pattern := range stored {
				pf, err := patterns.GetPatternFormat(pattern.PatternFile)
				if err != nil {
					t.Fatalf("parse stored design: %v", err)
				}
				switch pf.Name {
				case "catalog-legacy":
					if retainedLegacyID != uuid.Nil {
						t.Fatalf("stored two legacy designs; want one")
					}
					if pattern.ID == nil {
						t.Fatalf("legacy design stored without id")
					}
					retainedLegacyID = *pattern.ID
					if pf.ID != uuid.Nil {
						t.Errorf("legacy design id = %s, want nil", pf.ID)
					}
				case "catalog-id-bearing":
					if pattern.ID == nil || *pattern.ID != idBearing.rowID {
						t.Errorf("ID-bearing row id = %v, want %s", pattern.ID, idBearing.rowID)
					}
					if pf.ID != idBearing.designID {
						t.Errorf("ID-bearing design id = %s, want %s", pf.ID, idBearing.designID)
					}
				default:
					t.Errorf("unexpected stored design name %q", pf.Name)
				}
			}
			if retainedLegacyID == uuid.Nil {
				t.Fatalf("no legacy design retained")
			}
			if retainedLegacyID != legacyRows[0].rowID && retainedLegacyID != legacyRows[1].rowID {
				t.Errorf("retained legacy row id = %s, want one of the existing legacy ids %s or %s", retainedLegacyID, legacyRows[0].rowID, legacyRows[1].rowID)
			}

			for _, entry := range existing {
				wantID := retainedLegacyID
				wantName := "catalog-legacy"
				if entry.embeddedName == "catalog-id-bearing" {
					wantID = idBearing.rowID
					wantName = "catalog-id-bearing"
				}
				var mappings []schemasWorkspace.WorkspacesDesignsMapping
				if err := db.Where("workspace_id = ?", entry.workspaceID).Find(&mappings).Error; err != nil {
					t.Fatalf("load workspace mappings for %s: %v", entry.workspaceID, err)
				}
				if len(mappings) != 1 || mappings[0].DesignID != wantID {
					t.Errorf("workspace %s mappings = %+v, want one mapping to %s", entry.workspaceID, mappings, wantID)
				}
				raw, err := wp.GetWorkspaceDesigns(entry.workspaceID, "", "", "0", "10", `{"assigned":true}`, nil)
				if err != nil {
					t.Fatalf("list workspace designs for %s: %v", entry.workspaceID, err)
				}
				var page schemasWorkspace.MesheryDesignPage
				if err := json.Unmarshal(raw, &page); err != nil {
					t.Fatalf("decode workspace design page %s: %v", raw, err)
				}
				if page.TotalCount != 1 || len(page.Designs) != 1 {
					t.Fatalf("workspace designs for %s = (totalCount=%d, len=%d), want (1, 1)", entry.workspaceID, page.TotalCount, len(page.Designs))
				}
				design := page.Designs[0]
				if design.ID != wantID || design.PatternFile == nil || design.PatternFile.Name != wantName {
					t.Errorf("workspace %s resolved to (rowID=%s, patternFile=%+v), want (rowID=%s, name=%q)", entry.workspaceID, design.ID, design.PatternFile, wantID, wantName)
				}
			}
		})
	}
}

// A legacy seed (no catalog design ID) must not reuse the row ID of an
// existing ID-bearing published design that happens to share its name, nor
// inherit that design's workspace mappings.
func TestReplaceSeededPatterns_LegacySeedDoesNotClaimIDBearingRow(t *testing.T) {
	db, mpp := newPatternPersisterTestDB(t)
	if err := db.AutoMigrate(&schemasWorkspace.WorkspacesDesignsMapping{}); err != nil {
		t.Fatalf("migrate workspace design mappings: %v", err)
	}

	existingRowID := uuid.Must(uuid.NewV4())
	existingDesignID := uuid.Must(uuid.NewV4())
	if err := db.Create(&MesheryPattern{
		ID:          &existingRowID,
		Name:        "catalog-demo",
		PatternFile: catalogDesignWithID(existingDesignID, "catalog-id-bearing"),
		Visibility:  Published,
	}).Error; err != nil {
		t.Fatalf("store ID-bearing published design: %v", err)
	}
	wp := &WorkspacePersister{DB: &database.Handler{DB: db}}
	workspaceID := uuid.Must(uuid.NewV4())
	if _, err := wp.AddDesignToWorkspace(workspaceID, existingRowID); err != nil {
		t.Fatalf("assign ID-bearing design to workspace: %v", err)
	}

	seededID := uuid.Must(uuid.NewV4())
	if err := mpp.ReplaceSeededPatterns([]*MesheryPattern{{
		ID:          &seededID,
		Name:        "catalog-demo",
		PatternFile: strings.Replace(persisterTestDesign, "name: persister-test", "name: catalog-legacy", 1),
		Visibility:  Published,
	}}); err != nil {
		t.Fatalf("reseed legacy catalog with same-name ID-bearing row present: %v", err)
	}

	var stored []MesheryPattern
	if err := db.Where("visibility = ?", Published).Find(&stored).Error; err != nil {
		t.Fatalf("load reseeded designs: %v", err)
	}
	if len(stored) != 1 || stored[0].ID == nil {
		t.Fatalf("stored published designs = %d, want 1 with an id", len(stored))
	}
	if *stored[0].ID == existingRowID {
		t.Errorf("legacy seed reused ID-bearing row id %s", existingRowID)
	}
	pf, err := patterns.GetPatternFormat(stored[0].PatternFile)
	if err != nil {
		t.Fatalf("parse stored legacy design: %v", err)
	}
	if pf.ID != uuid.Nil || pf.Name != "catalog-legacy" {
		t.Errorf("stored design = (id=%s, name=%q), want (nil, %q)", pf.ID, pf.Name, "catalog-legacy")
	}

	var mappings []schemasWorkspace.WorkspacesDesignsMapping
	if err := db.Where("workspace_id = ?", workspaceID).Find(&mappings).Error; err != nil {
		t.Fatalf("load workspace mappings: %v", err)
	}
	if len(mappings) != 0 {
		t.Errorf("workspace mappings = %+v, want none: the legacy seed must not inherit the ID-bearing row's mapping", mappings)
	}
	raw, err := wp.GetWorkspaceDesigns(workspaceID, "", "", "0", "10", `{"assigned":true}`, nil)
	if err != nil {
		t.Fatalf("list workspace designs: %v", err)
	}
	var page schemasWorkspace.MesheryDesignPage
	if err := json.Unmarshal(raw, &page); err != nil {
		t.Fatalf("decode workspace design page %s: %v", raw, err)
	}
	if page.TotalCount != 0 || len(page.Designs) != 0 {
		t.Errorf("workspace designs = (totalCount=%d, len=%d), want (0, 0)", page.TotalCount, len(page.Designs))
	}
}

func TestReplaceSeededPatterns_RemovedDuplicateNameDesignDropsMappingsWithoutReassigning(t *testing.T) {
	db, mpp := newPatternPersisterTestDB(t)
	if err := db.AutoMigrate(&schemasWorkspace.WorkspacesDesignsMapping{}); err != nil {
		t.Fatalf("migrate workspace design mappings: %v", err)
	}

	keptRowID := uuid.Must(uuid.NewV4())
	keptDesignID := uuid.Must(uuid.NewV4())
	removedRowID := uuid.Must(uuid.NewV4())
	removedDesignID := uuid.Must(uuid.NewV4())
	for _, entry := range []struct {
		rowID        uuid.UUID
		designID     uuid.UUID
		embeddedName string
	}{
		{removedRowID, removedDesignID, "catalog-removed"},
		{keptRowID, keptDesignID, "catalog-kept"},
	} {
		pattern := MesheryPattern{
			ID:          &entry.rowID,
			Name:        "catalog-demo",
			PatternFile: catalogDesignWithID(entry.designID, entry.embeddedName),
			Visibility:  Published,
		}
		if err := db.Create(&pattern).Error; err != nil {
			t.Fatalf("store %s: %v", entry.embeddedName, err)
		}
	}

	wp := &WorkspacePersister{DB: &database.Handler{DB: db}}
	keptWorkspace := uuid.Must(uuid.NewV4())
	removedWorkspace := uuid.Must(uuid.NewV4())
	if _, err := wp.AddDesignToWorkspace(keptWorkspace, keptRowID); err != nil {
		t.Fatalf("assign kept design to workspace: %v", err)
	}
	if _, err := wp.AddDesignToWorkspace(removedWorkspace, removedRowID); err != nil {
		t.Fatalf("assign removed design to workspace: %v", err)
	}

	seedID := uuid.Must(uuid.NewV4())
	if err := mpp.ReplaceSeededPatterns([]*MesheryPattern{{
		ID:          &seedID,
		Name:        "catalog-demo",
		PatternFile: catalogDesignWithID(keptDesignID, "catalog-kept"),
		Visibility:  Published,
	}}); err != nil {
		t.Fatalf("reseed catalog: %v", err)
	}

	var stored MesheryPattern
	if err := db.First(&stored, "id = ?", keptRowID).Error; err != nil {
		t.Fatalf("load preserved kept row: %v", err)
	}
	pf, err := patterns.GetPatternFormat(stored.PatternFile)
	if err != nil {
		t.Fatalf("parse kept design: %v", err)
	}
	if pf.ID != keptDesignID || pf.Name != "catalog-kept" {
		t.Errorf("kept row content = (designID=%s, name=%q), want (%s, %q)", pf.ID, pf.Name, keptDesignID, "catalog-kept")
	}

	var keptMappings []schemasWorkspace.WorkspacesDesignsMapping
	if err := db.Where("workspace_id = ?", keptWorkspace).Find(&keptMappings).Error; err != nil {
		t.Fatalf("load kept workspace mappings: %v", err)
	}
	if len(keptMappings) != 1 || keptMappings[0].DesignID != keptRowID {
		t.Errorf("kept workspace mappings = %+v, want one mapping to %s", keptMappings, keptRowID)
	}

	var removedMappings []schemasWorkspace.WorkspacesDesignsMapping
	if err := db.Where("workspace_id = ?", removedWorkspace).Find(&removedMappings).Error; err != nil {
		t.Fatalf("load removed workspace mappings: %v", err)
	}
	if len(removedMappings) != 0 {
		t.Errorf("removed workspace mappings = %+v, want none: the removed catalog entry must not be reassigned to a same-name design", removedMappings)
	}
}

func TestReplaceSeededPatterns_ConcurrentWriterDoesNotFailReseed(t *testing.T) {
	path := filepath.ToSlash(filepath.Join(t.TempDir(), "reseed.db"))
	db, err := gorm.Open(sqlite.Open("file:"+path+"?_busy_timeout=10000&_journal_mode=WAL"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("sql db: %v", err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(&MesheryPattern{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	writer, err := gorm.Open(sqlite.Open("file:"+path+"?_busy_timeout=0&_journal_mode=WAL"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open concurrent sqlite writer: %v", err)
	}
	writerSQL, err := writer.DB()
	if err != nil {
		t.Fatalf("concurrent writer sql db: %v", err)
	}
	t.Cleanup(func() { _ = writerSQL.Close() })

	initialID := uuid.Must(uuid.NewV4())
	if err := db.Create(&MesheryPattern{
		ID:          &initialID,
		Name:        "catalog-demo",
		PatternFile: persisterTestDesign,
		Visibility:  Published,
	}).Error; err != nil {
		t.Fatalf("store published design: %v", err)
	}

	fired := false
	var concurrentWriteErr error
	if err := db.Callback().Query().After("gorm:query").Register("test:reseed_concurrent_writer", func(tx *gorm.DB) {
		if fired {
			return
		}
		fired = true
		writerID := uuid.Must(uuid.NewV4())
		concurrentWriteErr = writer.Exec(
			"INSERT INTO meshery_patterns (id, name, pattern_file, visibility, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)",
			writerID, "concurrent", persisterTestDesign, Published, time.Now(), time.Now()).Error
	}); err != nil {
		t.Fatalf("register callback: %v", err)
	}

	mpp := &MesheryPatternPersister{DB: &database.Handler{DB: db, Mutex: &sync.Mutex{}}}
	freshID := uuid.Must(uuid.NewV4())
	if err := mpp.ReplaceSeededPatterns([]*MesheryPattern{{
		ID:          &freshID,
		Name:        "catalog-demo",
		PatternFile: persisterTestDesign,
		Visibility:  Published,
	}}); err != nil {
		t.Fatalf("reseed catalog while another writer is active: %v", err)
	}
	if !fired {
		t.Fatal("concurrent writer callback did not fire")
	}
	if concurrentWriteErr == nil {
		t.Errorf("concurrent writer succeeded while reseed held the write lock; want it blocked")
	}
	var stored []MesheryPattern
	if err := db.Find(&stored).Error; err != nil {
		t.Fatalf("load stored designs: %v", err)
	}
	if len(stored) != 1 || stored[0].ID == nil || *stored[0].ID != initialID {
		t.Errorf("stored designs = %d, want only the reseeded design with preserved id %s", len(stored), initialID)
	}
}

func TestSaveMesheryPattern_DatabaseErrorIsMeshKitError(t *testing.T) {
	db, mpp := newPatternPersisterTestDB(t)
	id, _ := seedImportedPattern(t, db)
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("get sql.DB: %v", err)
	}
	_ = sqlDB.Close()

	// The save opens with a write, so nothing was read yet.
	_, err = mpp.SaveMesheryPattern(postStylePattern(id))
	if code := mkerrors.GetCode(err); code != ErrDBPutCode {
		t.Errorf("error code = %q, want %q (err: %v)", code, ErrDBPutCode, err)
	}
}

func TestSaveMesheryPattern_FailedReadIsReadError(t *testing.T) {
	db, mpp := newPatternPersisterTestDB(t)
	id, _ := seedImportedPattern(t, db)
	if err := db.Callback().Query().Before("gorm:query").Register("test:fail_read", func(tx *gorm.DB) {
		_ = tx.AddError(errors.New("read failed"))
	}); err != nil {
		t.Fatalf("register callback: %v", err)
	}

	_, err := mpp.SaveMesheryPattern(postStylePattern(id))
	if code := mkerrors.GetCode(err); code != ErrDBReadCode {
		t.Errorf("error code = %q, want %q (err: %v)", code, ErrDBReadCode, err)
	}
}

// Only a save that has a stored version to compare with takes the write lock
// early, and only once its file is known to parse.
func TestSaveMesheryPattern_TakesWriteLockOnlyForAnID(t *testing.T) {
	id := uuid.Must(uuid.NewV4())
	for _, tc := range []struct {
		name    string
		pattern *MesheryPattern
		want    int
		wantErr bool
	}{
		{"new design", &MesheryPattern{Name: "new", PatternFile: persisterTestDesign}, 0, false},
		{"design with an ID", postStylePattern(id), 1, false},
		{"file does not parse", &MesheryPattern{ID: &id, PatternFile: "name: ["}, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, mpp := newPatternPersisterTestDB(t)
			locks := 0
			if err := db.Callback().Raw().After("gorm:raw").Register("test:count_locks", func(tx *gorm.DB) {
				if strings.Contains(tx.Statement.SQL.String(), "WHERE 1 = 0") {
					locks++
				}
			}); err != nil {
				t.Fatalf("register callback: %v", err)
			}
			if _, err := mpp.SaveMesheryPattern(tc.pattern); (err != nil) != tc.wantErr {
				t.Fatalf("save error = %v, want an error: %v", err, tc.wantErr)
			}
			if locks != tc.want {
				t.Errorf("early write locks = %d, want %d", locks, tc.want)
			}
		})
	}
}

// The highest patch number cannot be bumped. It would wrap around to 0.0.0.
func TestSaveMesheryPattern_VersionDoesNotWrapAround(t *testing.T) {
	highest := designWithVersion("0.0.18446744073709551615")
	for name, submitted := range map[string]string{"older copy": designWithVersion("0.0.1"), "same copy": highest} {
		t.Run(name, func(t *testing.T) {
			db, mpp := newPatternPersisterTestDB(t)
			id, _ := seedImportedPattern(t, db)
			if err := db.Model(&MesheryPattern{}).Where("id = ?", id).Update("pattern_file", highest).Error; err != nil {
				t.Fatalf("set stored design: %v", err)
			}
			_, err := mpp.SaveMesheryPattern(&MesheryPattern{ID: &id, Name: "persister-test", PatternFile: submitted})
			if code := mkerrors.GetCode(err); code != ErrInvalidDesignVersionCode {
				t.Errorf("error code = %q, want %q (err: %v)", code, ErrInvalidDesignVersionCode, err)
			}
			if got := loadPattern(t, db, id).PatternFile; got != highest {
				t.Errorf("pattern_file = %q, want the stored file left unchanged", got)
			}
		})
	}
}

// A save without a design file does not write it, so the highest patch number
// must not get it refused.
func TestSaveMesheryPattern_OmittedFileAtHighestPatchNumber(t *testing.T) {
	highest := designWithVersion("0.0.18446744073709551615")
	db, mpp := newPatternPersisterTestDB(t)
	id, _ := seedImportedPattern(t, db)
	if err := db.Model(&MesheryPattern{}).Where("id = ?", id).Update("pattern_file", highest).Error; err != nil {
		t.Fatalf("set stored design: %v", err)
	}

	if _, err := mpp.SaveMesheryPattern(&MesheryPattern{ID: &id, Name: "renamed", PatternFileOmitted: true}); err != nil {
		t.Fatalf("save: %v", err)
	}

	got := loadPattern(t, db, id)
	if got.Name != "renamed" || got.PatternFile != highest {
		t.Errorf("name = %q, pattern_file = %q, want the new name and the stored file", got.Name, got.PatternFile)
	}
}

// A concurrent first save can insert the same ID between the existence check
// and the insert. The losing save must then update the winner's row like any
// existing row: no zero-valued overwrite and no visibility default.
func TestSaveMesheryPattern_ConcurrentFirstSaveKeepsWinnerFields(t *testing.T) {
	db, mpp := newPatternPersisterTestDB(t)
	id := uuid.Must(uuid.NewV4())
	source := "apiVersion: v1\nkind: Namespace\n"

	fired := false
	if err := db.Callback().Create().Before("gorm:create").Register("test:concurrent_insert", func(tx *gorm.DB) {
		if fired {
			return
		}
		fired = true
		tx.Session(&gorm.Session{NewDB: true}).Exec(
			"INSERT INTO meshery_patterns (id, name, pattern_file, visibility, type, source_content, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)",
			id, "winner", persisterTestDesign, Public, string(K8sManifest), []byte(source), persisterTestCreatedAt)
	}); err != nil {
		t.Fatalf("register callback: %v", err)
	}

	if _, err := mpp.SaveMesheryPattern(postStylePattern(id)); err != nil {
		t.Fatalf("save: %v", err)
	}
	if !fired {
		t.Fatalf("insert path was not taken")
	}

	got := loadPattern(t, db, id)
	if got.Name != "persister-test" {
		t.Errorf("name = %q, want the losing save's name applied", got.Name)
	}
	if got.Visibility != Public {
		t.Errorf("visibility = %q, want %q", got.Visibility, Public)
	}
	if string(got.SourceContent) != source || got.Type.String != string(K8sManifest) {
		t.Errorf("type/source = %q/%q, want the winner's values", got.Type.String, got.SourceContent)
	}
	if got.CreatedAt == nil || !got.CreatedAt.Equal(persisterTestCreatedAt) {
		t.Errorf("created_at = %v, want %v", got.CreatedAt, persisterTestCreatedAt)
	}
	if n := countPatterns(t, db); n != 1 {
		t.Errorf("rows = %d, want 1", n)
	}
}

func TestSaveMesheryPattern_ConcurrentFirstSaveKeepsStampedIdentity(t *testing.T) {
	db, mpp := newPatternPersisterTestDB(t)
	id := uuid.Must(uuid.NewV4())

	fired := false
	if err := db.Callback().Create().Before("gorm:create").Register("test:concurrent_insert_identity", func(tx *gorm.DB) {
		if fired {
			return
		}
		fired = true
		tx.Session(&gorm.Session{NewDB: true}).Exec(
			"INSERT INTO meshery_patterns (id, name, pattern_file, visibility, created_at) VALUES (?, ?, ?, ?, ?)",
			id, "winner", persisterTestDesign, Public, persisterTestCreatedAt)
	}); err != nil {
		t.Fatalf("register callback: %v", err)
	}

	if _, err := mpp.SaveMesheryPattern(postStylePattern(id)); err != nil {
		t.Fatalf("save: %v", err)
	}
	if !fired {
		t.Fatalf("insert path was not taken")
	}

	got := loadPattern(t, db, id)
	file, err := patterns.GetPatternFormat(got.PatternFile)
	if err != nil {
		t.Fatal(err)
	}
	if file.ID != id {
		t.Errorf("file id = %s, want row id %s (conflict fallback must keep the stamped identity)", file.ID, id)
	}
	if string(file.Version) != "0.0.2" {
		t.Errorf("version = %s, want 0.0.2", file.Version)
	}
}

func TestSaveMesheryPattern_DeletedDuringSaveIsError(t *testing.T) {
	db, mpp := newPatternPersisterTestDB(t)
	id, _ := seedImportedPattern(t, db)

	if err := db.Callback().Update().Before("gorm:update").Register("test:concurrent_delete", func(tx *gorm.DB) {
		tx.Session(&gorm.Session{NewDB: true}).Exec("DELETE FROM meshery_patterns WHERE id = ?", id)
	}); err != nil {
		t.Fatalf("register callback: %v", err)
	}

	_, err := mpp.SaveMesheryPattern(postStylePattern(id))
	if code := mkerrors.GetCode(err); code != ErrDBPutCode {
		t.Errorf("error code = %q, want %q (err: %v)", code, ErrDBPutCode, err)
	}
	// The simulated delete uses the save's transaction, so it rolls back too.
	if n := countPatterns(t, db); n != 1 {
		t.Errorf("rows = %d, want 1 after rollback", n)
	}
}

// The save response must show the stored row, not the sparse request.
func TestSaveMesheryPattern_ResponseShowsStoredRow(t *testing.T) {
	db, mpp := newPatternPersisterTestDB(t)
	id, seed := seedImportedPattern(t, db)

	resp, err := mpp.SaveMesheryPattern(postStylePattern(id))
	if err != nil {
		t.Fatalf("save: %v", err)
	}

	var saved []MesheryPattern
	if err := json.Unmarshal(resp, &saved); err != nil || len(saved) != 1 {
		t.Fatalf("decode response %s: %v", resp, err)
	}
	got := saved[0]
	if string(got.SourceContent) != string(seed.SourceContent) || got.Type != seed.Type {
		t.Errorf("response type/source = %+v/%q, want the stored values", got.Type, got.SourceContent)
	}
	if got.CreatedAt == nil || !got.CreatedAt.Equal(persisterTestCreatedAt) {
		t.Errorf("response createdAt = %v, want %v", got.CreatedAt, persisterTestCreatedAt)
	}
	if got.Visibility != seed.Visibility || got.ViewCount != seed.ViewCount {
		t.Errorf("response visibility/viewCount = %q/%d, want %q/%d", got.Visibility, got.ViewCount, seed.Visibility, seed.ViewCount)
	}
	if got.UserID == nil {
		t.Errorf("response is missing the stamped owner")
	}
}

// TestGetMesheryPatterns_OrderByVisibility pins that the designs list really
// honours order=visibility: the seeded updated_at values make the fallback
// order (updated_at desc) differ from both visibility orders, so the test
// fails if visibility is dropped from the getter's order whitelist.
func TestGetMesheryPatterns_OrderByVisibility(t *testing.T) {
	db, mpp := newPatternPersisterTestDB(t)

	seeds := []struct {
		name       string
		visibility string
		updatedAt  time.Time
	}{
		{name: "vis-public", visibility: Public, updatedAt: persisterTestCreatedAt.Add(2 * time.Hour)},
		{name: "vis-published", visibility: Published, updatedAt: persisterTestCreatedAt.Add(time.Hour)},
		{name: "vis-private", visibility: Private, updatedAt: persisterTestCreatedAt},
	}
	for _, s := range seeds {
		id := uuid.Must(uuid.NewV4())
		stamp := s.updatedAt
		record := MesheryPattern{
			ID:          &id,
			Name:        s.name,
			PatternFile: persisterTestDesign,
			Visibility:  s.visibility,
			CreatedAt:   &stamp,
			UpdatedAt:   &stamp,
		}
		if err := db.Create(&record).Error; err != nil {
			t.Fatalf("seed pattern %s: %v", s.name, err)
		}
	}

	tests := []struct {
		order string
		want  []string
	}{
		{order: "visibility asc", want: []string{Private, Public, Published}},
		{order: "visibility desc", want: []string{Published, Public, Private}},
	}
	for _, tc := range tests {
		t.Run(tc.order, func(t *testing.T) {
			body, err := mpp.GetMesheryPatterns("", tc.order, 0, 10, "", nil)
			if err != nil {
				t.Fatalf("GetMesheryPatterns: %v", err)
			}
			var page MesheryPatternPage
			if err := json.Unmarshal(body, &page); err != nil {
				t.Fatalf("unmarshal page: %v", err)
			}
			if page.TotalCount != len(seeds) {
				t.Fatalf("totalCount = %d, want %d", page.TotalCount, len(seeds))
			}
			got := make([]string, 0, len(page.Patterns))
			for _, p := range page.Patterns {
				got = append(got, p.Visibility)
			}
			if len(got) != len(tc.want) {
				t.Fatalf("visibilities = %v, want %v", got, tc.want)
			}
			for i := range tc.want {
				if got[i] != tc.want[i] {
					t.Errorf("visibilities = %v, want %v", got, tc.want)
					break
				}
			}
		})
	}
}

// TestGetMesheryPattern_MissingDesignReturnsResultNotFound pins that a lookup
// for a design that is not stored fails with ErrResultNotFound and no body,
// so a handler cannot mistake an empty design for a result.
func TestGetMesheryPattern_MissingDesignReturnsResultNotFound(t *testing.T) {
	db, persister := newPatternPersisterTestDB(t)
	storedID, _ := seedImportedPattern(t, db)

	tests := []struct {
		name     string
		id       uuid.UUID
		wantCode string
	}{
		{name: "stored design", id: storedID},
		{name: "missing design", id: uuid.Must(uuid.NewV4()), wantCode: ErrResultNotFoundCode},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			body, err := persister.GetMesheryPattern(tc.id)

			if tc.wantCode == "" {
				if err != nil {
					t.Fatalf("GetMesheryPattern: %v", err)
				}
				var got MesheryPattern
				if err := json.Unmarshal(body, &got); err != nil {
					t.Fatalf("unmarshal design: %v", err)
				}
				if got.ID == nil || *got.ID != tc.id {
					t.Errorf("design id = %v, want %s", got.ID, tc.id)
				}
				return
			}

			if got := mkerrors.GetCode(err); got != tc.wantCode {
				t.Errorf("error code = %q, want %q (err: %v)", got, tc.wantCode, err)
			}
			if got := httputil.StatusForProviderError(err, 0); got != http.StatusNotFound {
				t.Errorf("provider status = %d, want %d", got, http.StatusNotFound)
			}
			if body != nil {
				t.Errorf("body = %q, want none", body)
			}
		})
	}
}

// Deleting a design ID that matches no row must report not found, as
// DeleteMesheryFilter does, instead of succeeding. The handler maps
// the 404 status ErrResultNotFound carries.
func TestDeleteMesheryPattern_UnknownIDIsNotFound(t *testing.T) {
	db, p := newPatternPersisterTestDB(t)
	_, _ = seedImportedPattern(t, db)

	unknown := uuid.Must(uuid.NewV4())
	_, err := p.DeleteMesheryPattern(unknown)
	if err == nil {
		t.Fatalf("DeleteMesheryPattern(%s) on an unknown design returned no error; want not found", unknown)
	}
	if code := mkerrors.GetCode(err); code != ErrResultNotFoundCode {
		t.Fatalf("DeleteMesheryPattern(%s) error code = %q, want %q", unknown, code, ErrResultNotFoundCode)
	}
	if got := countPatterns(t, db); got != 1 {
		t.Fatalf("stored designs = %d, want 1", got)
	}
}

// The delete response is what the handler reads the design name from for the
// "Pattern <name> deleted." event, so it must describe the deleted design.
func TestDeleteMesheryPattern_ResponseDescribesDeletedDesign(t *testing.T) {
	db, p := newPatternPersisterTestDB(t)
	id, seed := seedImportedPattern(t, db)

	resp, err := p.DeleteMesheryPattern(id)
	if err != nil {
		t.Fatalf("DeleteMesheryPattern: %v", err)
	}
	var got MesheryPattern
	if err := json.Unmarshal(resp, &got); err != nil {
		t.Fatalf("unmarshal delete response: %v", err)
	}
	if got.Name != seed.Name {
		t.Fatalf("delete response name = %q, want %q", got.Name, seed.Name)
	}
	if n := countPatterns(t, db); n != 0 {
		t.Fatalf("stored designs after delete = %d, want 0", n)
	}
}

// Overlapping deletes on a file-backed SQLite database must not fail with
// "database is locked": every stored design is deleted, and of several deletes
// of the same design exactly one succeeds and the rest report not found.
func TestDeleteMesheryPattern_ConcurrentDeletes(t *testing.T) {
	const workers, rounds = 8, 20

	tests := []struct {
		name          string
		designs       int
		wantSucceeded int
	}{
		{name: "different designs", designs: workers, wantSucceeded: workers},
		{name: "same design", designs: 1, wantSucceeded: 1},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "designs.db")), &gorm.Config{})
			if err != nil {
				t.Fatalf("open sqlite: %v", err)
			}
			sqlDB, err := db.DB()
			if err != nil {
				t.Fatalf("sql db: %v", err)
			}
			t.Cleanup(func() { _ = sqlDB.Close() })
			if err := db.AutoMigrate(&MesheryPattern{}, &schemasWorkspace.WorkspacesDesignsMapping{}); err != nil {
				t.Fatalf("migrate: %v", err)
			}
			p := &MesheryPatternPersister{DB: &database.Handler{DB: db, Mutex: &sync.Mutex{}}}

			for round := 0; round < rounds; round++ {
				ids := make([]uuid.UUID, tc.designs)
				for i := range ids {
					ids[i], _ = seedImportedPattern(t, db)
				}

				errs := make([]error, workers)
				start := make(chan struct{})
				var wg sync.WaitGroup
				for i := 0; i < workers; i++ {
					wg.Add(1)
					go func(i int) {
						defer wg.Done()
						<-start
						_, errs[i] = p.DeleteMesheryPattern(ids[i%len(ids)])
					}(i)
				}
				close(start)
				wg.Wait()

				succeeded := 0
				for _, err := range errs {
					if err == nil {
						succeeded++
					} else if code := mkerrors.GetCode(err); code != ErrResultNotFoundCode {
						t.Fatalf("round %d: error code = %q, want %q (err: %v)", round, code, ErrResultNotFoundCode, err)
					}
				}
				if succeeded != tc.wantSucceeded {
					t.Fatalf("round %d: succeeded = %d, want %d", round, succeeded, tc.wantSucceeded)
				}
				if n := countPatterns(t, db); n != 0 {
					t.Fatalf("round %d: stored designs = %d, want 0", round, n)
				}
			}
		})
	}
}
