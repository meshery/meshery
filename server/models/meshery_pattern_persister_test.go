package models

import (
	"database/sql"
	"encoding/json"
	"fmt"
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
	if err := db.AutoMigrate(&MesheryPattern{}, &MesheryPatternVersion{}); err != nil {
		t.Fatalf("migrate design tables: %v", err)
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

// Seeding mints a fresh ID per catalog file on every pass, so the previous
// pass's designs are deleted rather than overwritten. Their revision rows must
// go with them, otherwise every reseed leaves another full copy of the catalog
// behind pointing at a design that no longer exists.
func TestReplaceSeededPatterns_DropsHistoryOfReplacedDesigns(t *testing.T) {
	db, mpp := newPatternPersisterTestDB(t)

	var latest uuid.UUID
	for pass := 0; pass < 2; pass++ {
		id := uuid.Must(uuid.NewV4())
		latest = id
		seeded := []*MesheryPattern{{
			ID: &id, Name: "seed", PatternFile: persisterTestDesign, Visibility: Published,
		}}
		if err := mpp.ReplaceSeededPatterns(seeded); err != nil {
			t.Fatalf("replace seeded patterns (pass %d): %v", pass+1, err)
		}
	}

	var revisions []MesheryPatternVersion
	if err := db.Find(&revisions).Error; err != nil {
		t.Fatalf("load revisions: %v", err)
	}
	if len(revisions) != 1 {
		t.Fatalf("revisions after two seeding passes = %d, want 1 (only the surviving design)", len(revisions))
	}
	if revisions[0].DesignID != latest {
		t.Errorf("revision design id = %s, want the surviving design %s", revisions[0].DesignID, latest)
	}
}

// A closed database fails when the save reads whether the design exists.
func TestSaveMesheryPattern_DatabaseErrorIsMeshKitError(t *testing.T) {
	db, mpp := newPatternPersisterTestDB(t)
	id, _ := seedImportedPattern(t, db)
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("get sql.DB: %v", err)
	}
	_ = sqlDB.Close()

	_, err = mpp.SaveMesheryPattern(postStylePattern(id))
	if code := mkerrors.GetCode(err); code != ErrDBReadCode {
		t.Errorf("error code = %q, want %q (err: %v)", code, ErrDBReadCode, err)
	}
}

func TestSaveMesheryPattern_InsertErrorIsCreateError(t *testing.T) {
	db, mpp := newPatternPersisterTestDB(t)
	_, _ = seedImportedPattern(t, db)
	// Fail only the insert: an unknown ID passes the existence check, so the
	// save reaches its insert and reports that failure.
	if err := db.Exec(`CREATE TRIGGER test_fail_insert BEFORE INSERT ON meshery_patterns
		BEGIN SELECT RAISE(ABORT, 'insert rejected'); END`).Error; err != nil {
		t.Fatalf("create insert trigger: %v", err)
	}

	id := uuid.Must(uuid.NewV4())
	_, err := mpp.SaveMesheryPattern(postStylePattern(id))
	if code := mkerrors.GetCode(err); code != ErrDBCreateCode {
		t.Errorf("error code = %q, want %q (err: %v)", code, ErrDBCreateCode, err)
	}
}

// A concurrent insert's stored fields must survive the update on conflict.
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
	// The simulated delete uses the save transaction, so it rolls back too.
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
			if err := db.AutoMigrate(&MesheryPattern{}, &MesheryPatternVersion{}, &schemasWorkspace.WorkspacesDesignsMapping{}); err != nil {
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

func loadPatternVersions(t *testing.T, db *gorm.DB, id uuid.UUID) []MesheryPatternVersion {
	t.Helper()
	var revisions []MesheryPatternVersion
	if err := db.Where("design_id = ?", id).Order("version").Find(&revisions).Error; err != nil {
		t.Fatalf("load versions for %s: %v", id, err)
	}
	return revisions
}

func loadPatternVersionsByAge(t *testing.T, db *gorm.DB, id uuid.UUID) []MesheryPatternVersion {
	t.Helper()
	var revisions []MesheryPatternVersion
	if err := db.Where("design_id = ?", id).Order("created_at, id").Find(&revisions).Error; err != nil {
		t.Fatalf("load versions for %s: %v", id, err)
	}
	return revisions
}

func TestSaveMesheryPattern_OverlappingSavesOnSeparateConnections(t *testing.T) {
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
	pool.SetMaxOpenConns(2)
	if err := db.AutoMigrate(&MesheryPattern{}, &MesheryPatternVersion{}); err != nil {
		t.Fatalf("migrate design tables: %v", err)
	}
	id, _ := seedImportedPattern(t, db)
	persister := &MesheryPatternPersister{DB: &database.Handler{DB: db}}
	first := &MesheryPattern{ID: &id, Name: "first save", PatternFile: persisterTestDesign}
	second := &MesheryPattern{ID: &id, Name: "second save", PatternFile: designWithVersion("0.0.2")}

	var secondErr error
	fired := false
	// Run the second save from the first save's first write inside its
	// transaction, so the two transactions overlap.
	commitSecond := func(tx *gorm.DB) {
		if fired {
			return
		}
		if _, ok := tx.Statement.ConnPool.(*sql.Tx); !ok {
			return
		}
		fired = true
		// The first transaction holds its connection, so this uses the other one.
		_, secondErr = persister.SaveMesheryPattern(second)
	}
	if err := db.Callback().Update().Before("gorm:update").Register("test:save_before_update", commitSecond); err != nil {
		t.Fatalf("register update callback: %v", err)
	}
	if err := db.Callback().Create().Before("gorm:create").Register("test:save_before_insert", commitSecond); err != nil {
		t.Fatalf("register create callback: %v", err)
	}
	_, firstErr := persister.SaveMesheryPattern(first)
	if !fired || secondErr != nil {
		t.Fatalf("overlapping save ran = %t, error = %v", fired, secondErr)
	}
	if firstErr != nil {
		t.Fatalf("first save failed after overlapping save committed: %v", firstErr)
	}

	revisions := loadPatternVersions(t, db, id)
	if len(revisions) != 2 {
		t.Fatalf("revision count = %d, want 2", len(revisions))
	}
	wantVersions := []string{"0.0.2", "0.0.3"}
	for i, saved := range []*MesheryPattern{first, second} {
		if revisions[i].Version != wantVersions[i] || revisions[i].PatternFile != saved.PatternFile {
			t.Errorf("revision %d = %q / %q, want %q / %q", i, revisions[i].Version, revisions[i].PatternFile, wantVersions[i], saved.PatternFile)
		}
	}
}

func TestSaveMesheryPattern_RecordsVersionHistory(t *testing.T) {
	db, mpp := newPatternPersisterTestDB(t)
	record := MesheryPattern{Name: "history", PatternFile: persisterTestDesignWithoutVersion}
	want := []string{"0.0.1", "0.0.2", "0.0.3"}

	for i := range want {
		if _, err := mpp.SaveMesheryPattern(&record); err != nil {
			t.Fatalf("save %d: %v", i+1, err)
		}
		revisions := loadPatternVersions(t, db, *record.ID)
		if len(revisions) != i+1 {
			t.Fatalf("save %d left %d revisions, want %d", i+1, len(revisions), i+1)
		}
		for j, revision := range revisions {
			file, err := patterns.GetPatternFormat(revision.PatternFile)
			if err != nil {
				t.Fatalf("parse revision %s: %v", revision.ID, err)
			}
			if revision.Version != want[j] || file.Version != want[j] {
				t.Errorf("revision %d row/file versions = %q/%q, want %q", j+1, revision.Version, file.Version, want[j])
			}
		}
		record = loadPattern(t, db, *record.ID)
	}
}

func TestSaveMesheryPattern_KeepsLatestRevisions(t *testing.T) {
	db, mpp := newPatternPersisterTestDB(t)
	record := MesheryPattern{Name: "retention", PatternFile: persisterTestDesignWithoutVersion}

	for save := 1; save <= maxPatternVersions+1; save++ {
		if _, err := mpp.SaveMesheryPattern(&record); err != nil {
			t.Fatalf("save %d: %v", save, err)
		}
		record = loadPattern(t, db, *record.ID)
	}

	revisions := loadPatternVersions(t, db, *record.ID)
	if len(revisions) != maxPatternVersions {
		t.Fatalf("revision count = %d, want %d", len(revisions), maxPatternVersions)
	}
	// Saves within the same clock tick share created_at, so which revision is
	// pruned first is not deterministic; compare the retained set instead.
	got := make([]string, 0, len(revisions))
	for _, revision := range revisions {
		got = append(got, revision.Version)
	}
	want := make([]string, 0, maxPatternVersions)
	for v := 2; v <= maxPatternVersions+1; v++ {
		want = append(want, fmt.Sprintf("0.0.%d", v))
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("retained versions = %v, want %v", got, want)
	}
}

func TestSaveConvertedMesheryPattern_RecordsVersion(t *testing.T) {
	db, mpp := newPatternPersisterTestDB(t)
	record := &MesheryPattern{Name: "converted", PatternFile: persisterTestDesign}
	if _, err := mpp.SaveMesheryPattern(record); err != nil {
		t.Fatalf("create: %v", err)
	}
	revisions := loadPatternVersions(t, db, *record.ID)

	converted := &MesheryPattern{ID: record.ID, PatternFile: designWithVersion("2.0.0")}
	if _, err := mpp.SaveConvertedMesheryPattern(converted); err != nil {
		t.Fatalf("converted save: %v", err)
	}
	after := loadPatternVersions(t, db, *record.ID)
	if len(after) != len(revisions)+1 {
		t.Fatalf("converted save left %d revisions, want %d", len(after), len(revisions)+1)
	}
	stored := loadPattern(t, db, *record.ID)
	pf, err := patterns.GetPatternFormat(stored.PatternFile)
	if err != nil {
		t.Fatalf("parse stored design: %v", err)
	}
	latest := after[len(after)-1]
	if latest.Version != pf.Version || latest.PatternFile != stored.PatternFile {
		t.Errorf("latest revision = %q, want the stored design at %q", latest.Version, pf.Version)
	}

	// A converted save for a design deleted since the conversion read adds none.
	deleted := &MesheryPattern{Name: "deleted", PatternFile: persisterTestDesign}
	if _, err := mpp.SaveMesheryPattern(deleted); err != nil {
		t.Fatalf("create deleted: %v", err)
	}
	if _, err := mpp.DeleteMesheryPattern(*deleted.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := mpp.SaveConvertedMesheryPattern(&MesheryPattern{ID: deleted.ID, PatternFile: designWithVersion("3.0.0")}); err == nil {
		t.Fatal("converted save of a deleted design returned no error")
	}
	if revisions := loadPatternVersions(t, db, *deleted.ID); len(revisions) != 0 {
		t.Errorf("deleted design has %d revisions, want 0", len(revisions))
	}
}

func TestSaveMesheryPattern_PruneLeavesOtherDesignsHistory(t *testing.T) {
	db, mpp := newPatternPersisterTestDB(t)
	designA := MesheryPattern{Name: "design-a", PatternFile: persisterTestDesignWithoutVersion}
	designB := MesheryPattern{Name: "design-b", PatternFile: designWithVersion("0.0.1")}

	for save := 1; save <= maxPatternVersions+1; save++ {
		if _, err := mpp.SaveMesheryPattern(&designA); err != nil {
			t.Fatalf("save design A (%d): %v", save, err)
		}
		designA = loadPattern(t, db, *designA.ID)

		if save <= 3 {
			if _, err := mpp.SaveMesheryPattern(&designB); err != nil {
				t.Fatalf("save design B (%d): %v", save, err)
			}
			designB = loadPattern(t, db, *designB.ID)
		}
	}

	if revisions := loadPatternVersionsByAge(t, db, *designA.ID); len(revisions) != maxPatternVersions {
		t.Errorf("design A has %d revisions, want %d", len(revisions), maxPatternVersions)
	}
	if revisions := loadPatternVersionsByAge(t, db, *designB.ID); len(revisions) != 3 {
		t.Errorf("design B has %d revisions, want 3", len(revisions))
	}
}

func TestSaveMesheryPattern_OmittedFileRecordsNoVersion(t *testing.T) {
	db, mpp := newPatternPersisterTestDB(t)
	record := &MesheryPattern{Name: "original", PatternFile: designWithVersion("1.2.3")}
	if _, err := mpp.SaveMesheryPattern(record); err != nil {
		t.Fatalf("create: %v", err)
	}
	update := &MesheryPattern{
		ID: record.ID, Name: "renamed", PatternFile: record.PatternFile, PatternFileOmitted: true,
	}
	if _, err := mpp.SaveMesheryPattern(update); err != nil {
		t.Fatalf("rename: %v", err)
	}
	got := loadPattern(t, db, *record.ID)
	if got.Name != update.Name || got.PatternFile != record.PatternFile {
		t.Errorf("rename stored name %q and file %q", got.Name, got.PatternFile)
	}
	if revisions := loadPatternVersions(t, db, *record.ID); len(revisions) != 1 {
		t.Errorf("rename left %d revisions, want 1", len(revisions))
	}
}

func TestSaveMesheryPatterns_RecordsVersionPerDesign(t *testing.T) {
	db, mpp := newPatternPersisterTestDB(t)
	body, err := mpp.SaveMesheryPatterns([]MesheryPattern{
		{Name: "first", PatternFile: persisterTestDesignWithoutVersion},
		{Name: "second", PatternFile: designWithVersion("1.2.3")},
	})
	if err != nil {
		t.Fatalf("batch save: %v", err)
	}
	var saved []MesheryPattern
	want := []string{"0.0.1", "1.2.3"}
	if err := json.Unmarshal(body, &saved); err != nil || len(saved) != len(want) {
		t.Fatalf("decode response %s: %v", body, err)
	}
	for i, record := range saved {
		if got := storedDesignVersion(t, db, *record.ID); got != want[i] {
			t.Errorf("%s stored version = %q, want %q", record.Name, got, want[i])
		}
		revisions := loadPatternVersions(t, db, *record.ID)
		if len(revisions) != 1 || revisions[0].Version != want[i] || revisions[0].PatternFile != record.PatternFile {
			t.Errorf("%s revisions = %+v, want one matching the saved file at %s", record.Name, revisions, want[i])
		}
	}
}

func TestDeleteMesheryPattern_RemovesVersionHistory(t *testing.T) {
	db, mpp := newPatternPersisterTestDB(t)
	deleted := &MesheryPattern{Name: "deleted", PatternFile: persisterTestDesign}
	kept := &MesheryPattern{Name: "kept", PatternFile: persisterTestDesign}
	for _, record := range []*MesheryPattern{deleted, kept} {
		if _, err := mpp.SaveMesheryPattern(record); err != nil {
			t.Fatalf("save %s: %v", record.Name, err)
		}
	}
	if _, err := mpp.DeleteMesheryPattern(*deleted.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if revisions := loadPatternVersions(t, db, *deleted.ID); len(revisions) != 0 {
		t.Errorf("deleted design has %d revisions, want 0", len(revisions))
	}
	if revisions := loadPatternVersions(t, db, *kept.ID); len(revisions) != 1 {
		t.Errorf("kept design has %d revisions, want 1", len(revisions))
	}
}

func TestSaveMesheryPattern_VersionInsertFailureRollsBack(t *testing.T) {
	db, mpp := newPatternPersisterTestDB(t)
	before := countPatterns(t, db)
	if err := db.Migrator().DropTable(&MesheryPatternVersion{}); err != nil {
		t.Fatalf("drop versions table: %v", err)
	}
	record := &MesheryPattern{Name: "failed save", PatternFile: persisterTestDesign}
	if _, err := mpp.SaveMesheryPattern(record); mkerrors.GetCode(err) != ErrDBCreateCode {
		t.Errorf("save error = %v, want ErrDBCreate", err)
	}
	if after := countPatterns(t, db); after != before {
		t.Errorf("design count changed from %d to %d", before, after)
	}
}
