package models

import (
	"encoding/json"
	"testing"

	"github.com/gofrs/uuid"
)

func TestDeleteMesheryFilterResponseDescribesDeletedFilter(t *testing.T) {
	db, mfp := newFilterPersisterTestDB(t)
	id := seedPublishedFilter(t, db)
	var want MesheryFilter
	if err := db.First(&want, uuid.FromStringOrNil(id.String())).Error; err != nil {
		t.Fatal(err)
	}

	resp, err := mfp.DeleteMesheryFilter(id)
	if err != nil {
		t.Fatal(err)
	}
	var got MesheryFilter
	if err := json.Unmarshal(resp, &got); err != nil {
		t.Fatal(err)
	}
	if got.Name == "" || got.Name != want.Name {
		t.Errorf("delete response name = %q, want %q", got.Name, want.Name)
	}
}
