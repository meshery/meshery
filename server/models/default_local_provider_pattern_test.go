package models

import (
	"strings"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	meshkiterrors "github.com/meshery/meshkit/errors"
)

func TestDefaultLocalProviderSaveMesheryPatternRejectsPublished(t *testing.T) {
	db, persister := newPatternPersisterTestDB(t)
	provider := &DefaultLocalProvider{MesheryPatternPersister: persister}

	for _, visibility := range []string{Published, "Published", " published ", "PUBLISHED", "\tPuBlIsHeD\n"} {
		t.Run(visibility, func(t *testing.T) {
			body, err := provider.SaveMesheryPattern("token", &MesheryPattern{
				Name:        "created-published",
				PatternFile: persisterTestDesign,
				Visibility:  visibility,
			})
			if err == nil {
				t.Fatalf("expected published visibility %q to be rejected", visibility)
			}
			if got := meshkiterrors.GetCode(err); got != ErrPublishedVisibilityCode {
				t.Fatalf("error code = %q, want %q", got, ErrPublishedVisibilityCode)
			}
			if !strings.Contains(string(body), ErrPublishedVisibilityCode) {
				t.Fatalf("error body %q should carry the MeshKit error code %q", body, ErrPublishedVisibilityCode)
			}
		})
	}

	var count int64
	if err := db.Model(&MesheryPattern{}).Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("published save wrote %d rows, want 0", count)
	}
}

func TestDefaultLocalProviderSaveMesheryPatternNormalizesVisibility(t *testing.T) {
	db, persister := newPatternPersisterTestDB(t)
	provider := &DefaultLocalProvider{MesheryPatternPersister: persister}

	cases := []struct {
		name     string
		supplied string
		want     string
	}{
		{name: "private title case", supplied: "Private", want: Private},
		{name: "private padded", supplied: " private ", want: Private},
		{name: "public upper case", supplied: "PUBLIC", want: Public},
		{name: "public padded", supplied: "\tPublic\n", want: Public},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := provider.SaveMesheryPattern("token", &MesheryPattern{
				Name:        tc.name,
				PatternFile: persisterTestDesign,
				Visibility:  tc.supplied,
			}); err != nil {
				t.Fatalf("save with visibility %q: %v", tc.supplied, err)
			}

			var stored MesheryPattern
			if err := db.First(&stored, "name = ?", tc.name).Error; err != nil {
				t.Fatal(err)
			}
			if stored.Visibility != tc.want {
				t.Fatalf("stored visibility = %q, want %q", stored.Visibility, tc.want)
			}
		})
	}
}

func TestDefaultLocalProviderSaveMesheryPatternRejectsPublishedResave(t *testing.T) {
	for _, initial := range []string{Private, Public} {
		t.Run(initial, func(t *testing.T) {
			db, persister := newPatternPersisterTestDB(t)
			provider := &DefaultLocalProvider{MesheryPatternPersister: persister}

			created := &MesheryPattern{
				Name:        "existing-" + initial,
				PatternFile: persisterTestDesign,
				Visibility:  initial,
			}
			if _, err := provider.SaveMesheryPattern("token", created); err != nil {
				t.Fatalf("create: %v", err)
			}

			body, err := provider.SaveMesheryPattern("token", &MesheryPattern{
				ID:          created.ID,
				Name:        "promoted",
				PatternFile: persisterTestDesign,
				Visibility:  " Published ",
			})
			if err == nil {
				t.Fatal("expected re-save as published to be rejected")
			}
			if got := meshkiterrors.GetCode(err); got != ErrPublishedVisibilityCode {
				t.Fatalf("error code = %q, want %q", got, ErrPublishedVisibilityCode)
			}
			if !strings.Contains(string(body), ErrPublishedVisibilityCode) {
				t.Fatalf("error body %q should carry the MeshKit error code %q", body, ErrPublishedVisibilityCode)
			}

			var stored MesheryPattern
			if err := db.First(&stored, "id = ?", *created.ID).Error; err != nil {
				t.Fatal(err)
			}
			if stored.Name != "existing-"+initial || stored.Visibility != initial {
				t.Fatalf("stored name/visibility = %q/%q, want %q/%q", stored.Name, stored.Visibility, "existing-"+initial, initial)
			}
		})
	}
}

// convertedSnapshot loads the stored row and returns the snapshot a conversion
// save must present, including the updated_at the conversion read.
func convertedSnapshot(t *testing.T, persister *MesheryPatternPersister, id uuid.UUID) *MesheryPattern {
	t.Helper()
	var stored MesheryPattern
	if err := persister.DB.First(&stored, "id = ?", id).Error; err != nil {
		t.Fatalf("load conversion snapshot: %v", err)
	}
	if stored.UpdatedAt == nil {
		t.Fatalf("stored design %s has no updated_at", id)
	}
	snapshotID := id
	return &MesheryPattern{
		ID:          &snapshotID,
		Name:        stored.Name,
		PatternFile: stored.PatternFile,
		Visibility:  stored.Visibility,
		UpdatedAt:   stored.UpdatedAt,
	}
}

func TestDefaultLocalProviderSaveConvertedMesheryPatternAllowsPublished(t *testing.T) {
	db, persister := newPatternPersisterTestDB(t)
	provider := &DefaultLocalProvider{MesheryPatternPersister: persister}

	id := uuid.Must(uuid.NewV4())
	seeded := &MesheryPattern{
		ID:          &id,
		Name:        "catalog-design",
		PatternFile: persisterTestDesign,
		Visibility:  Published,
	}
	if _, err := persister.SaveMesheryPattern(seeded); err != nil {
		t.Fatalf("seed published design through persister: %v", err)
	}
	initialFile := seeded.PatternFile

	snapshot := convertedSnapshot(t, persister, id)
	snapshot.PatternFile = designWithVersion("0.1.0")
	snapshot.Visibility = Private
	if _, err := provider.SaveConvertedMesheryPattern(snapshot); err != nil {
		t.Fatalf("internal conversion save of published design: %v", err)
	}

	var stored MesheryPattern
	if err := db.First(&stored, "id = ?", id).Error; err != nil {
		t.Fatal(err)
	}
	if stored.Visibility != Published {
		t.Fatalf("stored visibility = %q, want %q", stored.Visibility, Published)
	}
	if stored.PatternFile == initialFile {
		t.Fatalf("converted pattern file was not persisted: %q", stored.PatternFile)
	}
}

func TestDefaultLocalProviderSaveConvertedMesheryPatternPreservesStoredVisibility(t *testing.T) {
	for _, visibility := range []string{"Published", " published "} {
		t.Run(visibility, func(t *testing.T) {
			db, persister := newPatternPersisterTestDB(t)
			provider := &DefaultLocalProvider{MesheryPatternPersister: persister}

			id := uuid.Must(uuid.NewV4())
			seeded := &MesheryPattern{
				ID:          &id,
				Name:        "legacy-design",
				PatternFile: persisterTestDesign,
				Visibility:  visibility,
			}
			if _, err := persister.SaveMesheryPattern(seeded); err != nil {
				t.Fatalf("seed design with visibility %q: %v", visibility, err)
			}
			initialFile := seeded.PatternFile

			snapshot := convertedSnapshot(t, persister, id)
			snapshot.PatternFile = designWithVersion("0.1.0")
			snapshot.Visibility = Private
			if _, err := provider.SaveConvertedMesheryPattern(snapshot); err != nil {
				t.Fatalf("conversion save with visibility %q: %v", visibility, err)
			}

			var stored MesheryPattern
			if err := db.First(&stored, "id = ?", id).Error; err != nil {
				t.Fatal(err)
			}
			if stored.Visibility != visibility {
				t.Fatalf("stored visibility = %q, want unchanged %q", stored.Visibility, visibility)
			}
			if stored.PatternFile == initialFile {
				t.Fatalf("converted pattern file was not persisted: %q", stored.PatternFile)
			}
		})
	}
}

func TestDefaultLocalProviderSaveConvertedMesheryPatternRejectsConcurrentEdit(t *testing.T) {
	db, persister := newPatternPersisterTestDB(t)
	provider := &DefaultLocalProvider{MesheryPatternPersister: persister}

	id := uuid.Must(uuid.NewV4())
	seeded := &MesheryPattern{
		ID:          &id,
		Name:        "racing-design",
		PatternFile: persisterTestDesign,
		Visibility:  Private,
	}
	if _, err := persister.SaveMesheryPattern(seeded); err != nil {
		t.Fatalf("seed design: %v", err)
	}
	snapshot := convertedSnapshot(t, persister, id)
	snapshot.PatternFile = designWithVersion("0.1.0")

	newerFile := designWithVersion("0.2.0")
	newerUpdatedAt := snapshot.UpdatedAt.Add(time.Hour)
	if err := db.Model(&MesheryPattern{}).
		Where("id = ?", id).
		UpdateColumns(map[string]interface{}{
			"pattern_file": newerFile,
			"updated_at":   newerUpdatedAt,
		}).Error; err != nil {
		t.Fatalf("simulate concurrent edit: %v", err)
	}

	if _, err := provider.SaveConvertedMesheryPattern(snapshot); err == nil {
		t.Fatal("expected conversion save over a concurrently edited design to fail")
	} else if got := meshkiterrors.GetCode(err); got != ErrDBPutCode {
		t.Fatalf("error code = %q, want %q", got, ErrDBPutCode)
	}

	var stored MesheryPattern
	if err := db.First(&stored, "id = ?", id).Error; err != nil {
		t.Fatal(err)
	}
	if stored.PatternFile != newerFile {
		t.Fatalf("converted save overwrote a concurrent edit: got %q, want %q", stored.PatternFile, newerFile)
	}
	if stored.UpdatedAt == nil || !stored.UpdatedAt.Equal(newerUpdatedAt) {
		t.Fatalf("updated_at = %v, want %v", stored.UpdatedAt, newerUpdatedAt)
	}
}

func TestDefaultLocalProviderSaveConvertedMesheryPatternDoesNotRecreateDeletedDesign(t *testing.T) {
	db, persister := newPatternPersisterTestDB(t)
	provider := &DefaultLocalProvider{MesheryPatternPersister: persister}

	id := uuid.Must(uuid.NewV4())
	seeded := &MesheryPattern{
		ID:          &id,
		Name:        "deleted-design",
		PatternFile: persisterTestDesign,
		Visibility:  Private,
	}
	if _, err := persister.SaveMesheryPattern(seeded); err != nil {
		t.Fatalf("seed design: %v", err)
	}
	snapshot := convertedSnapshot(t, persister, id)
	snapshot.PatternFile = designWithVersion("0.1.0")

	if err := db.Delete(&MesheryPattern{}, "id = ?", id).Error; err != nil {
		t.Fatalf("delete design: %v", err)
	}

	if _, err := provider.SaveConvertedMesheryPattern(snapshot); err == nil {
		t.Fatal("expected conversion save of a deleted design to fail")
	} else if got := meshkiterrors.GetCode(err); got != ErrDBPutCode {
		t.Fatalf("error code = %q, want %q", got, ErrDBPutCode)
	}

	var count int64
	if err := db.Model(&MesheryPattern{}).Where("id = ?", id).Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("converted save recreated a deleted design (%d rows)", count)
	}
}

func TestDefaultLocalProviderSaveConvertedMesheryPatternRequiresSnapshotTimestamp(t *testing.T) {
	db, persister := newPatternPersisterTestDB(t)
	provider := &DefaultLocalProvider{MesheryPatternPersister: persister}

	id := uuid.Must(uuid.NewV4())
	seeded := &MesheryPattern{
		ID:          &id,
		Name:        "snapshotless-design",
		PatternFile: persisterTestDesign,
		Visibility:  Private,
	}
	if _, err := persister.SaveMesheryPattern(seeded); err != nil {
		t.Fatalf("seed design: %v", err)
	}

	_, err := provider.SaveConvertedMesheryPattern(&MesheryPattern{
		ID:          &id,
		Name:        seeded.Name,
		PatternFile: designWithVersion("0.1.0"),
		Visibility:  Private,
	})
	if err == nil {
		t.Fatal("expected conversion save without snapshot updated_at to fail")
	}
	if got := meshkiterrors.GetCode(err); got != ErrDBPutCode {
		t.Fatalf("error code = %q, want %q", got, ErrDBPutCode)
	}

	var stored MesheryPattern
	if err := db.First(&stored, "id = ?", id).Error; err != nil {
		t.Fatal(err)
	}
	if stored.PatternFile != seeded.PatternFile {
		t.Fatalf("snapshotless save changed pattern_file: got %q, want %q", stored.PatternFile, seeded.PatternFile)
	}
}

func TestDefaultLocalProviderSaveMesheryPatternRejectsNilPattern(t *testing.T) {
	db, persister := newPatternPersisterTestDB(t)
	provider := &DefaultLocalProvider{MesheryPatternPersister: persister}

	body, err := provider.SaveMesheryPattern("token", nil)
	if err == nil {
		t.Fatal("expected nil pattern to be rejected")
	}
	if got := meshkiterrors.GetCode(err); got != ErrNilPatternCode {
		t.Fatalf("error code = %q, want %q", got, ErrNilPatternCode)
	}
	if !strings.Contains(string(body), ErrNilPatternCode) {
		t.Fatalf("error body %q should carry the MeshKit error code %q", body, ErrNilPatternCode)
	}

	var count int64
	if err := db.Model(&MesheryPattern{}).Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("nil pattern save wrote %d rows, want 0", count)
	}

	if _, err := provider.SaveConvertedMesheryPattern(nil); err == nil {
		t.Fatal("expected nil pattern conversion save to be rejected")
	} else if got := meshkiterrors.GetCode(err); got != ErrNilPatternCode {
		t.Fatalf("error code = %q, want %q", got, ErrNilPatternCode)
	}

	if _, err := persister.SaveMesheryPattern(nil); err == nil {
		t.Fatal("expected nil pattern persister save to be rejected")
	} else if got := meshkiterrors.GetCode(err); got != ErrNilPatternCode {
		t.Fatalf("error code = %q, want %q", got, ErrNilPatternCode)
	}
}
