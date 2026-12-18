package models

import (
	"strings"
	"testing"
)

func TestDefaultLocalProviderSaveMesheryPatternRejectsPublished(t *testing.T) {
	db, persister := newPatternPersisterTestDB(t)
	provider := &DefaultLocalProvider{MesheryPatternPersister: persister}

	_, err := provider.SaveMesheryPattern("token", &MesheryPattern{
		Name:        "created-published",
		PatternFile: persisterTestDesign,
		Visibility:  Published,
	})
	if err == nil {
		t.Fatal("expected published visibility to be rejected")
	}
	if !strings.Contains(err.Error(), Published) {
		t.Fatalf("error %q should name the reserved visibility %q", err, Published)
	}

	var count int64
	if err := db.Model(&MesheryPattern{}).Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("published save wrote %d rows, want 0", count)
	}

	for _, visibility := range []string{Private, Public} {
		if _, err := provider.SaveMesheryPattern("token", &MesheryPattern{
			Name:        "created-" + visibility,
			PatternFile: persisterTestDesign,
			Visibility:  visibility,
		}); err != nil {
			t.Fatalf("save with visibility %q: %v", visibility, err)
		}
	}
}
