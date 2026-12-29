package models

import (
	"encoding/json"
	"testing"
	"time"

	mkerrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/schemas/models/core"
)

// TestSavePerformanceProfileEditKeepsCreatedAt stores a profile, then saves it
// again with the body the UI's performance form sends when a profile is edited:
// the ID and the form fields, with no createdAt. The creation time must survive
// the edit, in the stored row and in the save response.
func TestSavePerformanceProfileEditKeepsCreatedAt(t *testing.T) {
	db := newMigratedDB(t)
	provider := &DefaultLocalProvider{PerformanceProfilesPersister: &PerformanceProfilePersister{DB: db}}

	id := mustUUID(t)
	created := time.Date(2026, 11, 1, 9, 30, 0, 0, time.UTC)
	stored := PerformanceProfile{
		ID:                id,
		Name:              "original",
		LoadGenerators:    []string{"fortio"},
		Endpoints:         []string{"https://meshery.io"},
		ConcurrentRequest: 1,
		QPS:               5,
		Duration:          "30s",
		Metadata:          core.Map{},
		CreatedAt:         created,
		UpdatedAt:         created,
	}
	if err := db.Create(&stored).Error; err != nil {
		t.Fatalf("seed profile: %v", err)
	}

	// The body built by ui/components/performance/performance-helpers.tsx.
	edit := `{"id":"` + id.String() + `","name":"renamed","loadGenerators":["fortio"],` +
		`"endpoints":["https://meshery.io"],"serviceMesh":"","concurrentRequest":1,"qps":5,"duration":"30s",` +
		`"requestHeaders":"","requestBody":"","requestCookies":"","contentType":"",` +
		`"metadata":{"additional_options":[""],"ca_certificate":{}}}`
	var profile PerformanceProfile
	if err := json.Unmarshal([]byte(edit), &profile); err != nil {
		t.Fatalf("decode edit body: %v", err)
	}

	resp, err := provider.SavePerformanceProfile("", &profile)
	if err != nil {
		t.Fatalf("save: %v", err)
	}

	got, err := provider.PerformanceProfilesPersister.GetPerformanceProfile(id)
	if err != nil {
		t.Fatalf("read profile back: %v", err)
	}
	if got.Name != "renamed" {
		t.Errorf("name = %q, want %q", got.Name, "renamed")
	}
	if !got.CreatedAt.Equal(created) {
		t.Errorf("stored created_at = %v, want %v to survive the edit", got.CreatedAt, created)
	}

	var saved PerformanceProfile
	if err := json.Unmarshal(resp, &saved); err != nil {
		t.Fatalf("decode response %s: %v", resp, err)
	}
	if !saved.CreatedAt.Equal(created) {
		t.Errorf("response createdAt = %v, want %v", saved.CreatedAt, created)
	}
}

func TestSavePerformanceProfileEditPreservesCACertificateFileWhenOmitted(t *testing.T) {
	db := newMigratedDB(t)
	provider := &DefaultLocalProvider{PerformanceProfilesPersister: &PerformanceProfilePersister{DB: db}}

	id := mustUUID(t)
	stored := PerformanceProfile{
		ID:                id,
		Name:              "tls-profile",
		LoadGenerators:    []string{"fortio"},
		Endpoints:         []string{"https://meshery.io"},
		ConcurrentRequest: 1,
		QPS:               5,
		Duration:          "30s",
		Metadata: core.Map{
			"ca_certificate": map[string]interface{}{
				"name": "ca.crt",
				"file": "STORED-CERT-PEM",
			},
		},
	}
	if err := db.Create(&stored).Error; err != nil {
		t.Fatalf("seed profile: %v", err)
	}

	// Edit without re-uploading certificate (carries name only, matching redacted GET output).
	editKeepName := PerformanceProfile{
		ID:                id,
		Name:              "tls-profile-edited",
		LoadGenerators:    []string{"fortio"},
		Endpoints:         []string{"https://meshery.io"},
		ConcurrentRequest: 2,
		QPS:               10,
		Duration:          "30s",
		Metadata: core.Map{
			"ca_certificate": map[string]interface{}{
				"name": "ca.crt",
			},
		},
	}
	if _, err := provider.SavePerformanceProfile("", &editKeepName); err != nil {
		t.Fatalf("save editKeepName: %v", err)
	}
	got, err := provider.PerformanceProfilesPersister.GetPerformanceProfile(id)
	if err != nil {
		t.Fatalf("read back: %v", err)
	}
	caCert, _ := got.Metadata["ca_certificate"].(map[string]interface{})
	if caCert["file"] != "STORED-CERT-PEM" {
		t.Fatalf("expected stored ca_certificate.file preserved on edit, got %+v", caCert)
	}

	// Clearing ca_certificate removes the old certificate file instead of restoring it.
	editCleared := editKeepName
	editCleared.Metadata = core.Map{"ca_certificate": map[string]interface{}{}}
	if _, err := provider.SavePerformanceProfile("", &editCleared); err != nil {
		t.Fatalf("save editCleared: %v", err)
	}
	gotCleared, err := provider.PerformanceProfilesPersister.GetPerformanceProfile(id)
	if err != nil {
		t.Fatalf("read back cleared: %v", err)
	}
	clearedCert, _ := gotCleared.Metadata["ca_certificate"].(map[string]interface{})
	if _, exists := clearedCert["file"]; exists {
		t.Fatalf("expected cleared ca_certificate not to keep old file, got %+v", clearedCert)
	}
}

func TestSavePerformanceProfileLookupFailureAbortsUpdate(t *testing.T) {
	db := newMigratedDB(t)
	provider := &DefaultLocalProvider{PerformanceProfilesPersister: &PerformanceProfilePersister{DB: db}}

	if err := db.Exec("DROP TABLE performance_profiles").Error; err != nil {
		t.Fatalf("drop performance_profiles: %v", err)
	}

	id := mustUUID(t)
	edit := &PerformanceProfile{
		ID:   id,
		Name: "tls-profile",
		Metadata: core.Map{
			"ca_certificate": map[string]interface{}{
				"name": "ca.crt",
			},
		},
	}

	_, err := provider.SavePerformanceProfile("", edit)
	if err == nil {
		t.Fatal("expected lookup failure to abort the save")
	}
	if code := mkerrors.GetCode(err); code != ErrDBReadCode {
		t.Fatalf("error code = %q, want %q (err: %v)", code, ErrDBReadCode, err)
	}
}

func TestSavePerformanceProfileCreatesWhenLookupReportsNotFound(t *testing.T) {
	db := newMigratedDB(t)
	provider := &DefaultLocalProvider{PerformanceProfilesPersister: &PerformanceProfilePersister{DB: db}}

	id := mustUUID(t)
	newProfile := &PerformanceProfile{
		ID:   id,
		Name: "new-tls-profile",
		Metadata: core.Map{
			"ca_certificate": map[string]interface{}{
				"name": "ca.crt",
			},
		},
	}

	if _, err := provider.SavePerformanceProfile("", newProfile); err != nil {
		t.Fatalf("save new profile: %v", err)
	}

	got, err := provider.PerformanceProfilesPersister.GetPerformanceProfile(id)
	if err != nil {
		t.Fatalf("read new profile: %v", err)
	}
	caCert, _ := got.Metadata["ca_certificate"].(map[string]interface{})
	if caCert["name"] != "ca.crt" {
		t.Fatalf("certificate name = %v, want ca.crt", caCert["name"])
	}
	if _, exists := caCert["file"]; exists {
		t.Fatalf("unexpected certificate file on newly created profile: %+v", caCert)
	}
}
