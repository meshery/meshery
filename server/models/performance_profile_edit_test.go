package models

import (
	"encoding/json"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/meshery/meshkit/database"
	mkerrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/schemas/models/core"
	"gorm.io/gorm"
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

	if err := db.Model(&PerformanceProfile{}).Where("id = ?", id).Update("metadata", stored.Metadata).Error; err != nil {
		t.Fatalf("reseed certificate: %v", err)
	}
	editChangedName := editKeepName
	editChangedName.Metadata = core.Map{
		"ca_certificate": map[string]interface{}{
			"name": "new-ca.crt",
		},
	}
	if _, err := provider.SavePerformanceProfile("", &editChangedName); err != nil {
		t.Fatalf("save editChangedName: %v", err)
	}
	gotChangedName, err := provider.PerformanceProfilesPersister.GetPerformanceProfile(id)
	if err != nil {
		t.Fatalf("read back changed certificate name: %v", err)
	}
	changedNameCert, _ := gotChangedName.Metadata["ca_certificate"].(map[string]interface{})
	if changedNameCert["name"] != "new-ca.crt" {
		t.Fatalf("certificate name = %v, want new-ca.crt", changedNameCert["name"])
	}
	if _, exists := changedNameCert["file"]; exists {
		t.Fatalf("changed certificate name restored the old file: %+v", changedNameCert)
	}

	if err := db.Model(&PerformanceProfile{}).Where("id = ?", id).Update("metadata", stored.Metadata).Error; err != nil {
		t.Fatalf("reseed certificate: %v", err)
	}
	editExplicitClear := editKeepName
	editExplicitClear.Metadata = core.Map{
		"ca_certificate": map[string]interface{}{
			"name": "ca.crt",
			"file": "",
		},
	}
	if _, err := provider.SavePerformanceProfile("", &editExplicitClear); err != nil {
		t.Fatalf("save editExplicitClear: %v", err)
	}
	gotExplicitClear, err := provider.PerformanceProfilesPersister.GetPerformanceProfile(id)
	if err != nil {
		t.Fatalf("read back explicit certificate clear: %v", err)
	}
	explicitClearCert, _ := gotExplicitClear.Metadata["ca_certificate"].(map[string]interface{})
	if file, exists := explicitClearCert["file"]; exists && file != "" {
		t.Fatalf("explicitly cleared certificate restored the old file: %+v", explicitClearCert)
	}
}

func TestSavePerformanceProfileEditPreservesLatestConcurrentCACertificate(t *testing.T) {
	db, err := database.New(database.Options{
		Engine:   database.SQLITE,
		Filename: filepath.Join(t.TempDir(), "performance-profiles.db"),
	})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	sqlDB, err := db.DB.DB()
	if err != nil {
		t.Fatalf("get SQL database: %v", err)
	}
	sqlDB.SetMaxOpenConns(4)
	t.Cleanup(func() {
		if err := db.DBClose(); err != nil {
			t.Errorf("close database: %v", err)
		}
	})
	if err := AutoMigrateSystemTables(&db); err != nil {
		t.Fatalf("AutoMigrateSystemTables: %v", err)
	}

	id := mustUUID(t)
	stored := PerformanceProfile{
		ID:       id,
		Name:     "tls-profile",
		Metadata: core.Map{"ca_certificate": map[string]interface{}{"name": "ca.crt", "file": "INITIAL-CERT"}},
	}
	if err := db.Create(&stored).Error; err != nil {
		t.Fatalf("seed profile: %v", err)
	}

	const callbackName = "test:performance_profile_certificate_race"
	var concurrentUpdate sync.Once
	var concurrentUpdateErr error
	if err := db.Callback().Query().After("gorm:query").Register(callbackName, func(tx *gorm.DB) {
		if tx.Statement.Table != "performance_profiles" {
			return
		}
		concurrentUpdate.Do(func() {
			metadata := core.Map{"ca_certificate": map[string]interface{}{"name": "ca.crt", "file": "LATEST-CERT"}}
			concurrentUpdateErr = db.Model(&PerformanceProfile{}).
				Where("id = ?", id).
				Update("metadata", metadata).Error
		})
	}); err != nil {
		t.Fatalf("register concurrent update callback: %v", err)
	}
	t.Cleanup(func() {
		if err := db.Callback().Query().Remove(callbackName); err != nil {
			t.Errorf("remove concurrent update callback: %v", err)
		}
	})

	provider := &DefaultLocalProvider{PerformanceProfilesPersister: &PerformanceProfilePersister{DB: &db}}
	edit := &PerformanceProfile{
		ID:   id,
		Name: "tls-profile-edited",
		Metadata: core.Map{
			"ca_certificate": map[string]interface{}{
				"name": "ca.crt",
			},
		},
	}
	if _, err := provider.SavePerformanceProfile("", edit); err != nil {
		t.Fatalf("save concurrent edit: %v", err)
	}
	if concurrentUpdateErr != nil {
		t.Fatalf("concurrent certificate update: %v", concurrentUpdateErr)
	}

	got, err := provider.PerformanceProfilesPersister.GetPerformanceProfile(id)
	if err != nil {
		t.Fatalf("read profile back: %v", err)
	}
	caCert, _ := got.Metadata["ca_certificate"].(map[string]interface{})
	if caCert["file"] != "LATEST-CERT" {
		t.Fatalf("certificate file = %v, want latest concurrent certificate", caCert["file"])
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
