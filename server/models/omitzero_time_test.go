package models

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestPreferenceOmitsZeroUpdatedAt(t *testing.T) {
	b, err := json.Marshal(Preference{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "updatedAt") {
		t.Errorf("zero Preference serialized updatedAt: %s", b)
	}
}

func TestCatalogRequestOmitsZeroTimes(t *testing.T) {
	b, err := json.Marshal(CatalogRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "createdAt") || strings.Contains(string(b), "updatedAt") {
		t.Errorf("zero CatalogRequest serialized time fields: %s", b)
	}
}
