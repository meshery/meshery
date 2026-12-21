package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/meshery/meshkit/database"
	"github.com/spf13/viper"
)

func TestRun_InvalidEnforcedProviderReturnsErrorAndCleansUp(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)

	tmpDir := t.TempDir()
	dataDir := filepath.Join(tmpDir, "data")
	kubeDir := filepath.Join(tmpDir, "kube")
	t.Setenv("HOME", tmpDir)
	t.Setenv("USERPROFILE", tmpDir)
	t.Setenv("USER_DATA_FOLDER", dataDir)
	t.Setenv("KUBECONFIG_FOLDER", kubeDir)
	t.Setenv("PROVIDER_BASE_URLS", " ")
	t.Setenv("PROVIDER", "http://127.0.0.1:1/unregistered")
	t.Setenv("OTEL_CONFIG", "")
	t.Setenv("ADAPTER_URLS", "")

	if code := run(); code != 1 {
		t.Fatalf("run() with unregistered PROVIDER returned %d, want 1", code)
	}

	// Verify registry log and database were created and cleanly closed, and
	// SeedContent did not run prior to PROVIDER enforcement failing.
	logPath := filepath.Join(tmpDir, ".meshery", "logs", "registry", "registry-logs.log")
	if _, err := os.Stat(logPath); err != nil {
		t.Fatalf("expected registry log at %s: %v", logPath, err)
	}

	dbPath := filepath.Join(dataDir, "mesherydb.sql")
	db, err := database.New(database.Options{
		Filename: dbPath,
		Engine:   database.SQLITE,
	})
	if err != nil {
		t.Fatalf("reopen sqlite db %s after run() cleanup: %v", dbPath, err)
	}
	defer func() {
		if err := db.DBClose(); err != nil {
			t.Errorf("close db: %v", err)
		}
	}()

	var patternCount int64
	if err := db.Table("meshery_patterns").Count(&patternCount).Error; err != nil {
		t.Fatalf("query meshery_patterns table: %v", err)
	}
	if patternCount != 0 {
		t.Fatalf("meshery_patterns count = %d, want 0 (seeding must not run when PROVIDER fails)", patternCount)
	}
}

func TestRun_MissingHomeForKubeconfigReturnsErrorAndClosesLog(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)

	tmpDir := t.TempDir()
	dataDir := filepath.Join(tmpDir, "data")
	t.Setenv("HOME", "")
	t.Setenv("USERPROFILE", "")
	t.Setenv("USER_DATA_FOLDER", dataDir)
	t.Setenv("KUBECONFIG_FOLDER", "")
	t.Setenv("OTEL_CONFIG", "")

	if code := run(); code != 1 {
		t.Fatalf("run() with missing home dir for KUBECONFIG_FOLDER returned %d, want 1", code)
	}
}
