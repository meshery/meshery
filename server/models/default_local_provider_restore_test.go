package models

import (
	"errors"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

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

	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}
	packageURL := "https://github.com/meshery-extensions/test-provider/releases/download/v1.0.0/provider.tar.gz"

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

		var downloads atomic.Int32
		provider := &DefaultLocalProvider{
			UserCapabilitiesPersister: &UserCapabilitiesPersister{DB: &database.Handler{DB: db}},
			Log:                       log,
		}
		provider.Initialize()
		provider.SetProviderPackageArchiveFetcher(func(string, string, logger.Handler) error {
			downloads.Add(1)
			return nil
		})

		_, err = provider.PrepareExtensionInstall("navigator", packageURL, map[string]interface{}{
			"title": "Kanvas",
		})
		if err == nil || !strings.Contains(err.Error(), "restore stored extensions:") ||
			!strings.Contains(err.Error(), "no such table: user_capabilities") {
			t.Fatalf("expected stored-extension restore error caused by the missing capabilities table, got %v", err)
		}
		if got := downloads.Load(); got != 0 {
			t.Fatalf("archive fetcher called before restore succeeded: got %d calls", got)
		}
	})

	t.Run("metadata is rejected before download", func(t *testing.T) {
		var downloads atomic.Int32
		provider := &DefaultLocalProvider{Log: log}
		provider.Initialize()
		provider.SetProviderPackageArchiveFetcher(func(string, string, logger.Handler) error {
			downloads.Add(1)
			return nil
		})

		_, err := provider.PrepareExtensionInstall("navigator", packageURL, map[string]interface{}{
			"component": "/provider/navigator/meshmap/index.js",
		})
		if err == nil || err.Error() != "InstallExtension: navigator extension title is required" {
			t.Fatalf("expected navigator title validation error, got %v", err)
		}
		if got := downloads.Load(); got != 0 {
			t.Fatalf("archive fetcher called before metadata validation: got %d calls", got)
		}
	})

	t.Run("valid install reaches archive fetcher", func(t *testing.T) {
		var downloads atomic.Int32
		provider := &DefaultLocalProvider{Log: log}
		provider.Initialize()
		provider.ProviderName = "test-download-observation-" + strings.ReplaceAll(t.Name(), "/", "-")
		if _, err := os.Stat(provider.PackageLocation()); !os.IsNotExist(err) {
			t.Fatalf("expected package location to be absent before positive control, stat error: %v", err)
		}

		var gotURL, gotDestination string
		provider.SetProviderPackageArchiveFetcher(func(srcURL, destination string, _ logger.Handler) error {
			downloads.Add(1)
			gotURL = srcURL
			gotDestination = destination
			return nil
		})

		_, err := provider.PrepareExtensionInstall("navigator", packageURL, map[string]interface{}{
			"title": "Kanvas",
		})
		if err != nil {
			t.Fatalf("valid metadata should reach archive fetcher: %v", err)
		}
		if got := downloads.Load(); got != 1 {
			t.Fatalf("expected one observed archive fetch, got %d", got)
		}
		if gotURL != packageURL {
			t.Fatalf("archive fetcher received URL %q, want %q", gotURL, packageURL)
		}
		if gotDestination != provider.PackageLocation() {
			t.Fatalf("archive fetcher received destination %q, want %q", gotDestination, provider.PackageLocation())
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

func waitGroupWithTimeout(t *testing.T, wg *sync.WaitGroup, timeout time.Duration, label string) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(timeout):
		t.Errorf("timed out waiting for %s", label)
	}
}

func TestDefaultLocalProviderWithExtensionReset_SerializesMutationsAndClearsOnError(t *testing.T) {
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
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	dbHandler := &database.Handler{DB: db}
	if err := AutoMigrateSystemTables(dbHandler); err != nil {
		t.Fatalf("failed to migrate system tables: %v", err)
	}

	persister := &UserCapabilitiesPersister{DB: dbHandler}
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}
	provider := &DefaultLocalProvider{UserCapabilitiesPersister: persister, Log: log}
	provider.Initialize()
	if err := provider.RestoreExtensions(); err != nil {
		t.Fatalf("RestoreExtensions failed: %v", err)
	}

	if err := provider.WithExtensionMutation(func() error {
		if err := provider.InstallExtension("navigator", "", map[string]interface{}{
			"title":     "Kanvas",
			"component": "/provider/navigator/kanvas/index.js",
			"href":      map[string]interface{}{"uri": "/kanvas"},
		}); err != nil {
			return err
		}
		props := provider.GetProviderProperties()
		return provider.WriteCapabilitiesForUser(LocalProviderUserID.String(), &props)
	}); err != nil {
		t.Fatalf("failed to install Kanvas: %v", err)
	}

	insideReset := make(chan struct{})
	releaseReset := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseReset) }) }
	var goroutines sync.WaitGroup
	t.Cleanup(func() {
		release()
		waitGroupWithTimeout(t, &goroutines, 5*time.Second, "extension reset, restore, and mutation goroutines")
	})

	resetDone := make(chan error, 1)
	goroutines.Add(1)
	go func() {
		defer goroutines.Done()
		resetDone <- provider.WithExtensionReset(func() error {
			props := provider.GetProviderProperties()
			if len(props.Extensions.Navigator) != 0 || len(props.Extensions.Account) != 0 {
				return errors.New("expected extensions to be cleared before reset callback runs")
			}
			if err := dbHandler.Migrator().DropTable(&UserCapabilities{}); err != nil {
				return err
			}
			if err := dbHandler.AutoMigrate(&UserCapabilities{}); err != nil {
				return err
			}
			close(insideReset)
			<-releaseReset
			return nil
		})
	}()

	select {
	case <-insideReset:
	case err := <-resetDone:
		t.Fatalf("WithExtensionReset exited before reaching barrier: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for WithExtensionReset to reach barrier")
	}

	if props := provider.GetProviderProperties(); len(props.Extensions.Navigator) != 0 || len(props.Extensions.Account) != 0 {
		t.Fatalf("expected GetProviderProperties to observe cleared extensions during reset, got %+v", props.Extensions)
	}

	restoreStarted := make(chan struct{})
	restoreFinished := make(chan struct{})
	goroutines.Add(1)
	go func() {
		defer goroutines.Done()
		defer close(restoreFinished)
		close(restoreStarted)
		_ = provider.RestoreExtensions()
	}()
	select {
	case <-restoreStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for RestoreExtensions goroutine to start")
	}
	select {
	case <-restoreFinished:
		t.Fatal("RestoreExtensions ran while WithExtensionReset held the reset boundary")
	case <-time.After(30 * time.Millisecond):
	}

	mutationStarted := make(chan struct{})
	mutationErr := make(chan error, 1)
	goroutines.Add(1)
	go func() {
		defer goroutines.Done()
		close(mutationStarted)
		mutationErr <- provider.WithExtensionMutation(func() error {
			if err := provider.InstallExtension("navigator", "", map[string]interface{}{
				"title":     "Snapshot",
				"component": "/provider/navigator/snapshot/index.js",
				"href":      map[string]interface{}{"uri": "/snapshot"},
			}); err != nil {
				return err
			}
			props := provider.GetProviderProperties()
			return provider.WriteCapabilitiesForUser(LocalProviderUserID.String(), &props)
		})
	}()
	select {
	case <-mutationStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for WithExtensionMutation goroutine to start")
	}
	select {
	case err := <-mutationErr:
		t.Fatalf("WithExtensionMutation completed before WithExtensionReset finished: %v", err)
	case <-time.After(30 * time.Millisecond):
	}

	release()
	select {
	case err := <-resetDone:
		if err != nil {
			t.Fatalf("WithExtensionReset failed: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for WithExtensionReset to finish")
	}
	select {
	case <-restoreFinished:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for RestoreExtensions to finish")
	}
	select {
	case err := <-mutationErr:
		if err != nil {
			t.Fatalf("post-reset WithExtensionMutation failed: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for post-reset WithExtensionMutation to finish")
	}

	stored, err := persister.ReadCapabilitiesForUser(LocalProviderUserID.String())
	if err != nil {
		t.Fatalf("failed to read capabilities: %v", err)
	}
	if len(stored.Extensions.Navigator) != 1 || stored.Extensions.Navigator[0].Title != "Snapshot" {
		t.Fatalf("expected only Snapshot after concurrent reset and install, got %+v", stored.Extensions.Navigator)
	}

	injectedErr := errors.New("mid-reset drop failure")
	if err := provider.WithExtensionReset(func() error {
		if err := dbHandler.Migrator().DropTable(&UserCapabilities{}); err != nil {
			return err
		}
		return injectedErr
	}); !errors.Is(err, injectedErr) {
		t.Fatalf("expected injected error, got %v", err)
	}
	if props := provider.GetProviderProperties(); len(props.Extensions.Navigator) != 0 {
		t.Fatalf("expected extensions to stay cleared after failed reset, got %+v", props.Extensions.Navigator)
	}
	if err := provider.RestoreExtensions(); err == nil || !strings.Contains(err.Error(), "no such table: user_capabilities") {
		t.Fatalf("expected RestoreExtensions to retry against DB and fail after failed reset, got %v", err)
	}
}

func TestWithExtensionReset_WaitsForInFlightMutationAndResolvesLocalProvider(t *testing.T) {
	origSkip := viper.Get(SKIP_DOWNLOAD_EXTENSIONS_ENV)
	defer viper.Set(SKIP_DOWNLOAD_EXTENSIONS_ENV, origSkip)
	viper.Set(SKIP_DOWNLOAD_EXTENSIONS_ENV, true)

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open in-memory sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("failed to get sql.DB: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })

	dbHandler := &database.Handler{DB: db, Mutex: &sync.Mutex{}}
	if err := dbHandler.AutoMigrate(&UserCapabilities{}); err != nil {
		t.Fatalf("failed to migrate UserCapabilities: %v", err)
	}

	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}

	persister := &UserCapabilitiesPersister{DB: dbHandler}
	provider := &DefaultLocalProvider{
		UserCapabilitiesPersister: persister,
		Log:                       log,
	}
	provider.Initialize()
	if err := provider.RestoreExtensions(); err != nil {
		t.Fatalf("initial RestoreExtensions failed: %v", err)
	}

	snapshotTaken := make(chan struct{})
	allowWrite := make(chan struct{})
	var allowWriteOnce sync.Once
	unblockWrite := func() { allowWriteOnce.Do(func() { close(allowWrite) }) }
	var goroutines sync.WaitGroup
	t.Cleanup(func() {
		unblockWrite()
		waitGroupWithTimeout(t, &goroutines, 5*time.Second, "extension mutation and reset goroutines")
	})

	mutationDone := make(chan error, 1)
	goroutines.Add(1)
	go func() {
		defer goroutines.Done()
		mutationDone <- provider.WithExtensionMutation(func() error {
			if err := provider.InstallExtension("navigator", "", map[string]interface{}{
				"title":     "Kanvas",
				"component": "/provider/navigator/kanvas/index.js",
				"href":      map[string]interface{}{"uri": "/kanvas"},
			}); err != nil {
				return err
			}
			props := provider.GetProviderProperties()
			close(snapshotTaken)
			<-allowWrite
			return provider.WriteCapabilitiesForUser(LocalProviderUserID.String(), &props)
		})
	}()

	select {
	case <-snapshotTaken:
	case err := <-mutationDone:
		t.Fatalf("WithExtensionMutation exited before taking snapshot: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for WithExtensionMutation to take snapshot")
	}

	resetCallbackEntered := make(chan struct{})
	resetDone := make(chan error, 1)
	goroutines.Add(1)
	go func() {
		defer goroutines.Done()
		resetDone <- provider.WithExtensionReset(func() error {
			close(resetCallbackEntered)
			return dbHandler.Where("1 = 1").Delete(&UserCapabilities{}).Error
		})
	}()

	select {
	case <-resetCallbackEntered:
		t.Fatal("WithExtensionReset entered callback before in-flight WithExtensionMutation finished writing")
	case <-time.After(30 * time.Millisecond):
	}

	unblockWrite()
	select {
	case err := <-mutationDone:
		if err != nil {
			t.Fatalf("WithExtensionMutation failed: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for WithExtensionMutation to finish")
	}
	select {
	case err := <-resetDone:
		if err != nil {
			t.Fatalf("WithExtensionReset failed: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for WithExtensionReset to finish")
	}

	if props := provider.GetProviderProperties(); len(props.Extensions.Navigator) != 0 {
		t.Fatalf("expected WithExtensionReset to clear in-memory extensions after mutation write, got %+v", props.Extensions.Navigator)
	}
	stored, err := persister.ReadCapabilitiesForUser(LocalProviderUserID.String())
	if err == nil {
		if stored != nil && len(stored.Extensions.Navigator) != 0 {
			t.Fatalf("expected reset callback to remove row written by prior mutation, got %+v", stored.Extensions.Navigator)
		}
	} else if !strings.Contains(err.Error(), "record not found") {
		t.Fatalf("unexpected error reading capabilities after reset: %v", err)
	}

	remote := &RemoteProvider{RemoteProviderURL: "https://meshery.layer5.io"}
	resolved := LocalProviderForReset(map[string]Provider{
		"Meshery": remote,
		"None":    provider,
	}, remote)
	if resolved != provider {
		t.Fatalf("expected LocalProviderForReset to return registered DefaultLocalProvider, got %v", resolved)
	}
	if fallback := LocalProviderForReset(nil, provider); fallback != provider {
		t.Fatalf("expected LocalProviderForReset fallback to request DefaultLocalProvider, got %v", fallback)
	}

	// Verify that when a reset fails before dropping user_capabilities, RestoreExtensions
	// reloads the surviving rows so in-memory state stays consistent with SQLite.
	if err := provider.WithExtensionMutation(func() error {
		if err := provider.InstallExtension("navigator", "", map[string]interface{}{
			"title":     "Catalog",
			"component": "/provider/navigator/catalog/index.js",
			"href":      map[string]interface{}{"uri": "/catalog"},
		}); err != nil {
			return err
		}
		props := provider.GetProviderProperties()
		return provider.WriteCapabilitiesForUser(LocalProviderUserID.String(), &props)
	}); err != nil {
		t.Fatalf("failed to persist pre-reset extension: %v", err)
	}

	earlyErr := errors.New("pre-drop reset failure")
	if err := provider.WithExtensionReset(func() error {
		return earlyErr
	}); !errors.Is(err, earlyErr) {
		t.Fatalf("expected early reset error, got %v", err)
	}
	if props := provider.GetProviderProperties(); len(props.Extensions.Navigator) != 0 {
		t.Fatalf("expected in-memory extensions to be cleared before retry, got %+v", props.Extensions.Navigator)
	}
	if err := provider.RestoreExtensions(); err != nil {
		t.Fatalf("expected RestoreExtensions to reload surviving rows after early reset failure, got %v", err)
	}
	if props := provider.GetProviderProperties(); len(props.Extensions.Navigator) != 1 || props.Extensions.Navigator[0].Title != "Catalog" {
		t.Fatalf("expected Catalog to be reloaded from surviving user_capabilities row, got %+v", props.Extensions.Navigator)
	}
}
