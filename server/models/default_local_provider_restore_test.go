package models

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/logger"
	"github.com/spf13/viper"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestDefaultLocalProviderPrepareExtensionInstall_DownloadHappensAfterRestoreAndMetadataValidation(t *testing.T) {
	origSkip := viper.Get(SKIP_DOWNLOAD_EXTENSIONS_ENV)
	defer viper.Set(SKIP_DOWNLOAD_EXTENSIONS_ENV, origSkip)
	viper.Set(SKIP_DOWNLOAD_EXTENSIONS_ENV, false)

	var downloads atomic.Int32
	packageServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		downloads.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer packageServer.Close()

	t.Run("stored copy cannot be restored", func(t *testing.T) {
		db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
		if err != nil {
			t.Fatalf("failed to open in-memory database: %v", err)
		}
		sqlDB, err := db.DB()
		if err != nil {
			t.Fatalf("failed to inspect sqlite handle: %v", err)
		}
		sqlDB.SetMaxOpenConns(1)

		provider := &DefaultLocalProvider{
			UserCapabilitiesPersister: &UserCapabilitiesPersister{DB: &database.Handler{DB: db}},
		}
		provider.Initialize()

		_, err = provider.PrepareExtensionInstall("navigator", packageServer.URL, map[string]interface{}{
			"title": "Kanvas",
		})
		if err == nil {
			t.Fatal("expected restore failure before package preparation")
		}
		if got := downloads.Load(); got != 0 {
			t.Fatalf("package downloaded before restore succeeded: got %d requests", got)
		}
	})

	t.Run("metadata is rejected before download", func(t *testing.T) {
		provider := &DefaultLocalProvider{}
		provider.Initialize()

		_, err := provider.PrepareExtensionInstall("navigator", packageServer.URL, map[string]interface{}{
			"component": "/provider/navigator/meshmap/index.js",
		})
		if err == nil {
			t.Fatal("expected missing navigator title to be rejected")
		}
		if got := downloads.Load(); got != 0 {
			t.Fatalf("package downloaded before metadata validation succeeded: got %d requests", got)
		}
	})
}

func TestDefaultLocalProviderRestoreExtensions_WithoutStoreLeavesProviderUntouched(t *testing.T) {
	provider := &DefaultLocalProvider{}
	provider.Initialize()

	if err := provider.RestoreExtensions(); err != nil {
		t.Fatalf("restoring without a store must not fail: %v", err)
	}

	if len(provider.Extensions.Navigator) != 0 || len(provider.Extensions.Account) != 0 {
		t.Fatalf("expected no extensions without a store, got %+v", provider.Extensions)
	}
}

func TestDefaultLocalProviderRestoreExtensions_LoadsStoredExtensions(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("failed to inspect sqlite handle: %v", err)
	}
	// An in-memory sqlite database exists per connection, so keep one.
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&UserCapabilities{}); err != nil {
		t.Fatalf("failed to migrate capabilities schema: %v", err)
	}
	persister := &UserCapabilitiesPersister{DB: &database.Handler{DB: db}}

	stored := ProviderProperties{Extensions: Extensions{
		Navigator: NavigatorExtensions{{Title: "Kanvas"}},
		Account:   AccountExtensions{{Title: "Billing"}},
	}}
	if err := persister.WriteCapabilitiesForUser(LocalProviderUserID.String(), &stored); err != nil {
		t.Fatalf("failed to store capabilities: %v", err)
	}

	// A new provider on the same database is a restarted server.
	provider := &DefaultLocalProvider{UserCapabilitiesPersister: persister}
	provider.Initialize()
	if len(provider.Extensions.Navigator) != 0 {
		t.Fatalf("expected Initialize to start empty, got %+v", provider.Extensions.Navigator)
	}

	if err := provider.RestoreExtensions(); err != nil {
		t.Fatalf("RestoreExtensions returned error: %v", err)
	}

	if len(provider.Extensions.Navigator) != 1 || provider.Extensions.Navigator[0].Title != "Kanvas" {
		t.Fatalf("expected the stored navigator extension to be restored, got %+v", provider.Extensions.Navigator)
	}
	if len(provider.Extensions.Account) != 1 || provider.Extensions.Account[0].Title != "Billing" {
		t.Fatalf("expected the stored account extension to be restored, got %+v", provider.Extensions.Account)
	}

	// Reinitializing the same instance must invalidate its restore cache and
	// clear both extension lists so the persisted snapshot can be loaded again.
	provider.Initialize()
	if len(provider.Extensions.Navigator) != 0 || len(provider.Extensions.Account) != 0 {
		t.Fatalf("expected reinitialization to clear both extension lists, got %+v", provider.Extensions)
	}
	if err := provider.RestoreExtensions(); err != nil {
		t.Fatalf("RestoreExtensions after reinitialization returned error: %v", err)
	}
	if len(provider.Extensions.Navigator) != 1 || provider.Extensions.Navigator[0].Title != "Kanvas" {
		t.Fatalf("expected navigator extension to be restored after reinitialization, got %+v", provider.Extensions.Navigator)
	}
	if len(provider.Extensions.Account) != 1 || provider.Extensions.Account[0].Title != "Billing" {
		t.Fatalf("expected account extension to be restored after reinitialization, got %+v", provider.Extensions.Account)
	}

	if err := provider.RemoveExtension("navigator", "Kanvas"); err != nil {
		t.Fatalf("a restored extension must be removable: %v", err)
	}
}

func TestDefaultLocalProviderExtensions_RefuseChangesUntilStoredCopyIsRestored(t *testing.T) {
	origSkip := viper.Get(SKIP_DOWNLOAD_EXTENSIONS_ENV)
	defer viper.Set(SKIP_DOWNLOAD_EXTENSIONS_ENV, origSkip)
	viper.Set(SKIP_DOWNLOAD_EXTENSIONS_ENV, true)

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("failed to inspect sqlite handle: %v", err)
	}
	// An in-memory sqlite database exists per connection, so keep one.
	sqlDB.SetMaxOpenConns(1)
	persister := &UserCapabilitiesPersister{DB: &database.Handler{DB: db}}

	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}
	provider := &DefaultLocalProvider{UserCapabilitiesPersister: persister, Log: log}
	provider.Initialize()

	// The capabilities table does not exist yet, so the stored copy cannot be read.
	if err := provider.RestoreExtensions(); err == nil {
		t.Fatal("expected RestoreExtensions to fail while the stored copy cannot be read")
	}

	err = provider.InstallExtension("navigator", "", map[string]interface{}{
		"title":     "Kanvas",
		"component": "/provider/navigator/meshmap/index.js",
		"href":      map[string]interface{}{"uri": "/meshmap"},
	})
	if err == nil {
		t.Fatal("expected InstallExtension to be refused until the stored copy is restored")
	}
	if len(provider.Extensions.Navigator) != 0 {
		t.Fatalf("a refused install must not change the extensions, got %+v", provider.Extensions.Navigator)
	}

	// The database recovers and holds an extension that was installed earlier.
	if err := db.AutoMigrate(&UserCapabilities{}); err != nil {
		t.Fatalf("failed to migrate capabilities schema: %v", err)
	}
	stored := ProviderProperties{Extensions: Extensions{
		Navigator: NavigatorExtensions{{Title: "Snapshot"}},
	}}
	if err := persister.WriteCapabilitiesForUser(LocalProviderUserID.String(), &stored); err != nil {
		t.Fatalf("failed to store capabilities: %v", err)
	}

	// Removing it works: the restore is retried, not skipped.
	if err := provider.RemoveExtension("navigator", "Snapshot"); err != nil {
		t.Fatalf("expected the restore to be retried and the removal to succeed: %v", err)
	}
}
