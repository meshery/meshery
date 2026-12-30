package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/database"
	"github.com/spf13/viper"
)

type trackedLogFile struct {
	*os.File
	closed bool
}

func (f *trackedLogFile) Close() error {
	if err := f.File.Close(); err != nil {
		return err
	}
	f.closed = true
	return nil
}

func trackRegistryLogFile(t *testing.T) *trackedLogFile {
	t.Helper()

	originalCreate := createRegistryLogFile
	tracked := &trackedLogFile{}
	createRegistryLogFile = func(name string) (io.WriteCloser, error) {
		file, err := os.Create(name)
		if err != nil {
			return nil, err
		}
		tracked.File = file
		return tracked, nil
	}
	t.Cleanup(func() {
		createRegistryLogFile = originalCreate
		if tracked.File != nil && !tracked.closed {
			_ = tracked.Close()
		}
	})
	return tracked
}

func assertRegistryLogClosed(t *testing.T, logFile *trackedLogFile) {
	t.Helper()
	if !logFile.closed {
		t.Fatal("registry log file was not closed when run returned")
	}
	if _, err := logFile.Write([]byte("after shutdown")); err == nil {
		t.Fatal("registry log handle remained writable after run returned")
	}
}

func TestRun_InvalidEnforcedProviderReturnsErrorAndCleansUp(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)
	logFile := trackRegistryLogFile(t)

	tmpDir := t.TempDir()
	dataDir := filepath.Join(tmpDir, "data")
	kubeDir := filepath.Join(tmpDir, "kube")
	t.Setenv("HOME", tmpDir)
	t.Setenv("USERPROFILE", tmpDir)
	t.Setenv("HOMEDRIVE", "")
	t.Setenv("HOMEPATH", "")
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
	assertRegistryLogClosed(t, logFile)

	sqlDB, err := models.GetDBInstance().DB.DB()
	if err != nil {
		t.Fatalf("get database connection pool after run: %v", err)
	}
	if openConnections := sqlDB.Stats().OpenConnections; openConnections != 0 {
		t.Fatalf("database has %d open connections after run, want 0", openConnections)
	}
	if err := sqlDB.Ping(); err == nil {
		t.Fatal("database connection pool remained usable after run")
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
	logFile := trackRegistryLogFile(t)

	tmpDir := t.TempDir()
	dataDir := filepath.Join(tmpDir, "data")
	t.Setenv("HOME", "")
	t.Setenv("USERPROFILE", "")
	t.Setenv("HOMEDRIVE", "")
	t.Setenv("HOMEPATH", "")
	t.Setenv("USER_DATA_FOLDER", dataDir)
	t.Setenv("KUBECONFIG_FOLDER", "")
	t.Setenv("OTEL_CONFIG", "")

	if code := run(); code != 1 {
		t.Fatalf("run() with missing home dir for KUBECONFIG_FOLDER returned %d, want 1", code)
	}

	logPath := filepath.Join(dataDir, ".meshery", "logs", "registry", "registry-logs.log")
	if _, err := os.Stat(logPath); err != nil {
		t.Fatalf("expected registry log at fallback path %s: %v", logPath, err)
	}
	assertRegistryLogClosed(t, logFile)

	dbPath := filepath.Join(dataDir, "mesherydb.sql")
	if _, err := os.Stat(dbPath); !os.IsNotExist(err) {
		t.Fatalf("database was created before missing-home KUBECONFIG_FOLDER validation; stat %s returned %v", dbPath, err)
	}
}

func TestFatalSystemMigrationError(t *testing.T) {
	if fatalSystemMigrationError(nil) {
		t.Fatal("nil error must not be fatal")
	}
	if fatalSystemMigrationError(models.ErrWorkspaceDesignMappingIndex(errors.New("boom"))) {
		t.Fatal("optional workspace design mapping index error must not stop startup")
	}
	if fatalSystemMigrationError(models.ErrWorkspaceEnvironmentMappingIndex(errors.New("boom"))) {
		t.Fatal("optional workspace environment mapping index error must not stop startup")
	}
	if !fatalSystemMigrationError(ErrDatabaseAutoMigration(errors.New("boom"))) {
		t.Fatal("required migration error must stop startup")
	}
}
