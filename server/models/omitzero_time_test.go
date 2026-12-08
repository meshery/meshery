package models

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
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

func TestPreferenceSerializesNonZeroUpdatedAt(t *testing.T) {
	updatedAt := time.Date(2026, time.January, 2, 3, 4, 5, 0, time.UTC)

	b, err := json.Marshal(Preference{UpdatedAt: updatedAt})
	if err != nil {
		t.Fatal(err)
	}

	var got map[string]json.RawMessage
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	var serialized string
	if err := json.Unmarshal(got["updatedAt"], &serialized); err != nil {
		t.Fatalf("updatedAt missing or invalid: %s", b)
	}
	if serialized != "2026-01-02T03:04:05Z" {
		t.Errorf("Preference updatedAt = %q, want %q", serialized, "2026-01-02T03:04:05Z")
	}
}

func TestCatalogRequestSerializesNonZeroTimes(t *testing.T) {
	createdAt := time.Date(2026, time.January, 2, 3, 4, 5, 0, time.UTC)
	updatedAt := time.Date(2026, time.February, 3, 4, 5, 6, 0, time.UTC)

	b, err := json.Marshal(CatalogRequest{CreatedAt: createdAt, UpdatedAt: updatedAt})
	if err != nil {
		t.Fatal(err)
	}

	var got map[string]json.RawMessage
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	for field, want := range map[string]string{
		"createdAt": "2026-01-02T03:04:05Z",
		"updatedAt": "2026-02-03T04:05:06Z",
	} {
		var serialized string
		if err := json.Unmarshal(got[field], &serialized); err != nil {
			t.Errorf("%s missing or invalid: %s", field, b)
			continue
		}
		if serialized != want {
			t.Errorf("CatalogRequest %s = %q, want %q", field, serialized, want)
		}
	}
}
