package handlers

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/logger"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// extensionRestartFixture lets a test restart the server: restart returns a
// freshly initialized local provider that shares the same database, which is
// what happens when the Meshery process starts again with its data volume.
type extensionRestartFixture struct {
	t         *testing.T
	h         *Handler
	persister *models.UserCapabilitiesPersister
	user      *models.User
}

func newExtensionRestartFixture(t *testing.T) *extensionRestartFixture {
	t.Helper()

	original := viper.Get(models.SKIP_DOWNLOAD_EXTENSIONS_ENV)
	t.Cleanup(func() { viper.Set(models.SKIP_DOWNLOAD_EXTENSIONS_ENV, original) })
	viper.Set(models.SKIP_DOWNLOAD_EXTENSIONS_ENV, true)

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	// An in-memory sqlite database exists per connection, so keep one.
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(&models.UserCapabilities{}))

	return &extensionRestartFixture{
		t:         t,
		h:         newTestHandler(t, map[string]models.Provider{}, ""),
		persister: &models.UserCapabilitiesPersister{DB: &database.Handler{DB: db}},
		// The local provider has a single system user; every request carries it.
		user: models.LocalProviderUser(),
	}
}

func (f *extensionRestartFixture) restart() *models.DefaultLocalProvider {
	f.t.Helper()
	log, err := logger.New("test", logger.Options{})
	require.NoError(f.t, err)
	lp := &models.DefaultLocalProvider{UserCapabilitiesPersister: f.persister, Log: log}
	// Same two steps as server startup in cmd/main.go.
	lp.Initialize()
	require.NoError(f.t, lp.RestoreExtensions())
	return lp
}

func (f *extensionRestartFixture) install(lp *models.DefaultLocalProvider, title string) *httptest.ResponseRecorder {
	body := `{"extType":"navigator","packageUrl":"","extensionMetadata":{"title":"` + title +
		`","component":"/provider/navigator/` + title + `/index.js","href":{"uri":"/` + title + `"}}}`
	req := httptest.NewRequest(http.MethodPost, "/api/provider/extension/install", strings.NewReader(body))
	rec := httptest.NewRecorder()
	f.h.InstallExtensionHandler(rec, req, nil, f.user, lp)
	return rec
}

func (f *extensionRestartFixture) remove(lp *models.DefaultLocalProvider, title string) *httptest.ResponseRecorder {
	body := `{"extType":"navigator","title":"` + title + `"}`
	req := httptest.NewRequest(http.MethodPost, "/api/provider/extension/remove", strings.NewReader(body))
	rec := httptest.NewRecorder()
	f.h.RemoveExtensionHandler(rec, req, nil, f.user, lp)
	return rec
}

// shown returns the navigator extensions the capabilities endpoint reports,
// which is what the Extensions page uses to decide what is installed.
func (f *extensionRestartFixture) shown(lp *models.DefaultLocalProvider) []string {
	f.t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/provider/capabilities", nil)
	rec := httptest.NewRecorder()
	f.h.ProviderCapabilityHandler(rec, req, nil, f.user, lp)
	require.Equal(f.t, http.StatusOK, rec.Code)

	var props models.ProviderProperties
	require.NoError(f.t, json.Unmarshal(rec.Body.Bytes(), &props))
	titles := []string{}
	for _, e := range props.Extensions.Navigator {
		titles = append(titles, e.Title)
	}
	return titles
}

func TestRemoveExtensionAfterRestartRemovesInstalledExtension(t *testing.T) {
	f := newExtensionRestartFixture(t)
	require.Equal(t, http.StatusOK, f.install(f.restart(), "kanvas").Code)

	afterRestart := f.restart()
	require.Equal(t, []string{"kanvas"}, f.shown(afterRestart),
		"the installed extension is still reported after a restart")

	rec := f.remove(afterRestart, "kanvas")
	require.Equal(t, http.StatusOK, rec.Code,
		"an extension that is reported as installed must be removable: %s", rec.Body.String())
	require.Empty(t, f.shown(afterRestart))
}

func TestInstallExtensionAfterRestartKeepsPreviouslyInstalledExtensions(t *testing.T) {
	f := newExtensionRestartFixture(t)
	require.Equal(t, http.StatusOK, f.install(f.restart(), "kanvas").Code)

	afterRestart := f.restart()
	require.Equal(t, http.StatusOK, f.install(afterRestart, "snapshot").Code)

	require.ElementsMatch(t, []string{"kanvas", "snapshot"}, f.shown(afterRestart))
}

func TestInstallExtensionGatesPackageDownload(t *testing.T) {
	packageURL := "https://github.com/meshery-extensions/test-provider/releases/download/v1.0.0/provider.tar.gz"

	t.Run("restore failure happens before download", func(t *testing.T) {
		f := newExtensionRestartFixture(t)
		viper.Set(models.SKIP_DOWNLOAD_EXTENSIONS_ENV, false)

		var downloads atomic.Int32
		log, err := logger.New("test", logger.Options{})
		require.NoError(t, err)

		require.NoError(t, f.persister.DB.DB.Exec("DROP TABLE user_capabilities").Error)
		lp := &models.DefaultLocalProvider{UserCapabilitiesPersister: f.persister, Log: log}
		lp.Initialize()
		lp.SetProviderPackageArchiveFetcher(func(string, string, logger.Handler) error {
			downloads.Add(1)
			return nil
		})

		body := `{"extType":"navigator","packageUrl":"` + packageURL +
			`","extensionMetadata":{"title":"Kanvas","component":"/index.js","href":{"uri":"/kanvas"}}}`
		req := httptest.NewRequest(http.MethodPost, "/api/provider/extension/install", strings.NewReader(body))
		rec := httptest.NewRecorder()
		f.h.InstallExtensionHandler(rec, req, nil, f.user, lp)

		require.Equal(t, http.StatusInternalServerError, rec.Code)
		require.Contains(t, rec.Body.String(), "restore stored extensions:")
		require.Contains(t, rec.Body.String(), "no such table: user_capabilities")
		require.Zero(t, downloads.Load(), "archive fetcher called before stored capabilities could be restored")
	})

	t.Run("metadata failure happens before download", func(t *testing.T) {
		f := newExtensionRestartFixture(t)
		viper.Set(models.SKIP_DOWNLOAD_EXTENSIONS_ENV, false)

		lp := f.restart()
		lp.ProviderName = "test-handler-metadata-validation"
		_, statErr := os.Stat(lp.PackageLocation())
		require.True(t, os.IsNotExist(statErr), "expected package location to be absent, stat error: %v", statErr)
		var downloads atomic.Int32
		lp.SetProviderPackageArchiveFetcher(func(string, string, logger.Handler) error {
			downloads.Add(1)
			return nil
		})

		body := `{"extType":"navigator","packageUrl":"` + packageURL +
			`","extensionMetadata":{"component":"/index.js","href":{"uri":"/kanvas"}}}`
		req := httptest.NewRequest(http.MethodPost, "/api/provider/extension/install", strings.NewReader(body))
		rec := httptest.NewRecorder()
		f.h.InstallExtensionHandler(rec, req, nil, f.user, lp)

		require.Equal(t, http.StatusInternalServerError, rec.Code)
		require.Contains(t, rec.Body.String(), "InstallExtension: navigator extension title is required")
		require.Zero(t, downloads.Load(), "archive fetcher called before navigator metadata was validated")
	})
}

func TestExtensionMutationPersistenceFailureRestoresInMemoryState(t *testing.T) {
	f := newExtensionRestartFixture(t)
	require.Equal(t, http.StatusOK, f.install(f.restart(), "kanvas").Code)
	provider := f.restart()
	db := f.persister.DB.DB
	require.NoError(t, db.Exec(`
		CREATE TRIGGER reject_capabilities_update
		BEFORE UPDATE ON user_capabilities
		BEGIN
			SELECT RAISE(FAIL, 'capabilities write rejected');
		END
	`).Error)

	installResponse := f.install(provider, "snapshot")
	require.Equal(t, http.StatusInternalServerError, installResponse.Code)
	require.Equal(t, []string{"kanvas"}, f.shown(provider),
		"a failed install must leave the restored extension list unchanged")

	removeResponse := f.remove(provider, "kanvas")
	require.Equal(t, http.StatusInternalServerError, removeResponse.Code)
	require.Equal(t, []string{"kanvas"}, f.shown(provider),
		"a failed removal must leave the restored extension list unchanged")

	require.NoError(t, db.Exec("DROP TRIGGER reject_capabilities_update").Error)
	require.Equal(t, http.StatusOK, f.install(provider, "snapshot").Code)
	require.ElementsMatch(t, []string{"kanvas", "snapshot"}, f.shown(provider))
}

func waitForResetLock() bool {
	deadline := time.Now().Add(20 * time.Second)
	for {
		if models.TryAcquireResetLock() {
			models.ReleaseResetLock()
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(25 * time.Millisecond)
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

func TestExtensionMutationAndPersistenceAreSerialized(t *testing.T) {
	provider := &models.DefaultLocalProvider{}
	provider.Initialize()

	firstMutated := make(chan struct{})
	releaseFirst := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseFirst) }) }
	secondStarted := make(chan struct{})
	secondMutated := make(chan struct{})
	var stored models.ProviderProperties
	var wg sync.WaitGroup
	t.Cleanup(func() {
		release()
		waitGroupWithTimeout(t, &wg, 5*time.Second, "extension mutation goroutines")
	})

	wg.Add(1)
	go func() {
		defer wg.Done()
		require.NoError(t, provider.WithExtensionMutation(func() error {
			if err := provider.InstallExtension("account", "", map[string]interface{}{"title": "first"}); err != nil {
				return err
			}
			snapshot := provider.GetProviderProperties()
			close(firstMutated)
			<-releaseFirst
			stored = snapshot
			return nil
		}))
	}()

	select {
	case <-firstMutated:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for first mutation")
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		close(secondStarted)
		require.NoError(t, provider.WithExtensionMutation(func() error {
			if err := provider.InstallExtension("account", "", map[string]interface{}{"title": "second"}); err != nil {
				return err
			}
			stored = provider.GetProviderProperties()
			close(secondMutated)
			return nil
		}))
	}()

	select {
	case <-secondStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for second mutation to start")
	}
	select {
	case <-secondMutated:
		t.Fatal("second mutation entered before the first snapshot was persisted")
	case <-time.After(20 * time.Millisecond):
	}
	release()
	wg.Wait()

	titles := make([]string, 0, len(stored.Extensions.Account))
	for _, extension := range stored.Extensions.Account {
		titles = append(titles, extension.Title)
	}
	require.ElementsMatch(t, []string{"first", "second"}, titles)
}

func TestHardResetClearsInMemoryLocalProviderExtensions(t *testing.T) {
	originalSkip := viper.Get(models.SKIP_DOWNLOAD_EXTENSIONS_ENV)
	t.Cleanup(func() { viper.Set(models.SKIP_DOWNLOAD_EXTENSIONS_ENV, originalSkip) })
	viper.Set(models.SKIP_DOWNLOAD_EXTENSIONS_ENV, true)
	originalModelsPath := models.ModelsPath
	t.Cleanup(func() { models.ModelsPath = originalModelsPath })
	models.ModelsPath = t.TempDir()

	originalUserDataFolder := viper.Get("USER_DATA_FOLDER")
	t.Cleanup(func() { viper.Set("USER_DATA_FOLDER", originalUserDataFolder) })
	viper.Set("USER_DATA_FOLDER", "")

	tempHome := t.TempDir()
	origWD, wdErr := os.Getwd()
	if wdErr == nil {
		_ = os.Chdir(tempHome)
		t.Cleanup(func() { _ = os.Chdir(origWD) })
	}
	t.Setenv("HOME", tempHome)
	t.Setenv("USERPROFILE", tempHome)
	configDir := filepath.Join(tempHome, ".meshery", "config")
	archiveDir := filepath.Join(configDir, ".archive")
	require.NoError(t, os.MkdirAll(archiveDir, 0o755))
	require.NoError(t, os.Chmod(archiveDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(configDir, "mesherydb.sql"), []byte("sqlite-backup"), 0o600))

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	t.Cleanup(func() {
		if !waitForResetLock() {
			t.Error("timed out waiting for background reset seeding to finish")
		}
	})

	dbHandler := &database.Handler{DB: db, Mutex: &sync.Mutex{}}
	require.NoError(t, models.AutoMigrateSystemTables(dbHandler))

	log, err := logger.New("test", logger.Options{})
	require.NoError(t, err)

	persister := &models.UserCapabilitiesPersister{DB: dbHandler}
	lp := &models.DefaultLocalProvider{
		UserCapabilitiesPersister: persister,
		OrganizationPersister:     &models.OrganizationPersister{DB: dbHandler},
		MesheryPatternPersister:   &models.MesheryPatternPersister{DB: dbHandler},
		GenericPersister:          dbHandler,
		Log:                       log,
	}
	lp.Initialize()
	require.NoError(t, lp.RestoreExtensions())

	h := newTestHandler(t, map[string]models.Provider{lp.Name(): lp}, "")
	h.dbHandler = dbHandler
	user := models.LocalProviderUser()

	// Install Kanvas (navigator) and an account extension, and verify persistence.
	navBody := `{"extType":"navigator","packageUrl":"","extensionMetadata":{"title":"Kanvas","component":"/provider/navigator/kanvas/index.js","href":{"uri":"/kanvas"}}}`
	navReq := httptest.NewRequest(http.MethodPost, "/api/provider/extension/install", strings.NewReader(navBody))
	navRec := httptest.NewRecorder()
	h.InstallExtensionHandler(navRec, navReq, nil, user, lp)
	require.Equal(t, http.StatusOK, navRec.Code)

	accBody := `{"extType":"account","packageUrl":"","extensionMetadata":{"title":"Cloud Account","component":"/provider/account/cloud/index.js","href":{"uri":"/account"}}}`
	accReq := httptest.NewRequest(http.MethodPost, "/api/provider/extension/install", strings.NewReader(accBody))
	accRec := httptest.NewRecorder()
	h.InstallExtensionHandler(accRec, accReq, nil, user, lp)
	require.Equal(t, http.StatusOK, accRec.Code)

	storedBeforeReset, err := persister.ReadCapabilitiesForUser(models.LocalProviderUserID.String())
	require.NoError(t, err)
	require.Len(t, storedBeforeReset.Extensions.Navigator, 1)
	require.Equal(t, "Kanvas", storedBeforeReset.Extensions.Navigator[0].Title)
	require.Len(t, storedBeforeReset.Extensions.Account, 1)
	require.Equal(t, "Cloud Account", storedBeforeReset.Extensions.Account[0].Title)

	// Trigger a real REST hard reset without restarting the server.
	resetReq := httptest.NewRequest(http.MethodDelete, "/api/system/database/reset", nil)
	resetRec := httptest.NewRecorder()
	h.ResetSystemDatabase(resetRec, resetReq, nil, user, lp)
	require.Equal(t, http.StatusOK, resetRec.Code, "hard reset failed: %s", resetRec.Body.String())
	require.True(t, dbHandler.Migrator().HasIndex("meshery_results", "idx_meshery_results_performance_profile"),
		"REST hard reset must recreate the saved-results profile index")

	archiveInfo, err := os.Stat(archiveDir)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o700), archiveInfo.Mode().Perm())
	archiveEntries, err := os.ReadDir(archiveDir)
	require.NoError(t, err)
	require.NotEmpty(t, archiveEntries)
	entryInfo, err := archiveEntries[0].Info()
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o600), entryInfo.Mode().Perm())

	// Wait for the asynchronous post-reset seeding goroutine to finish.
	require.True(t, waitForResetLock(), "timed out waiting for background reset seeding to finish")

	// Database capabilities were wiped by the hard reset.
	_, err = persister.ReadCapabilitiesForUser(models.LocalProviderUserID.String())
	require.Error(t, err)

	// Capabilities endpoint must immediately reflect empty extensions on the live provider.
	capReq := httptest.NewRequest(http.MethodGet, "/api/provider/capabilities", nil)
	capRec := httptest.NewRecorder()
	h.ProviderCapabilityHandler(capRec, capReq, nil, user, lp)
	require.Equal(t, http.StatusOK, capRec.Code)
	var afterResetProps models.ProviderProperties
	require.NoError(t, json.Unmarshal(capRec.Body.Bytes(), &afterResetProps))
	require.Empty(t, afterResetProps.Extensions.Navigator)
	require.Empty(t, afterResetProps.Extensions.Account)

	// Installing a new extension must not resurrect pre-reset extensions into memory or DB.
	snapBody := `{"extType":"navigator","packageUrl":"","extensionMetadata":{"title":"Snapshot","component":"/provider/navigator/snapshot/index.js","href":{"uri":"/snapshot"}}}`
	snapReq := httptest.NewRequest(http.MethodPost, "/api/provider/extension/install", strings.NewReader(snapBody))
	snapRec := httptest.NewRecorder()
	h.InstallExtensionHandler(snapRec, snapReq, nil, user, lp)
	require.Equal(t, http.StatusOK, snapRec.Code)

	storedAfterInstall, err := persister.ReadCapabilitiesForUser(models.LocalProviderUserID.String())
	require.NoError(t, err)
	require.Len(t, storedAfterInstall.Extensions.Navigator, 1)
	require.Equal(t, "Snapshot", storedAfterInstall.Extensions.Navigator[0].Title)
	require.Empty(t, storedAfterInstall.Extensions.Account)
}

func TestHardResetSerializesConcurrentExtensionMutationsAndClearsOnMidResetError(t *testing.T) {
	originalSkip := viper.Get(models.SKIP_DOWNLOAD_EXTENSIONS_ENV)
	t.Cleanup(func() { viper.Set(models.SKIP_DOWNLOAD_EXTENSIONS_ENV, originalSkip) })
	viper.Set(models.SKIP_DOWNLOAD_EXTENSIONS_ENV, true)
	originalModelsPath := models.ModelsPath
	t.Cleanup(func() { models.ModelsPath = originalModelsPath })
	models.ModelsPath = t.TempDir()

	originalUserDataFolder := viper.Get("USER_DATA_FOLDER")
	t.Cleanup(func() { viper.Set("USER_DATA_FOLDER", originalUserDataFolder) })
	viper.Set("USER_DATA_FOLDER", "")

	tempHome := t.TempDir()
	origWD, wdErr := os.Getwd()
	if wdErr == nil {
		_ = os.Chdir(tempHome)
		t.Cleanup(func() { _ = os.Chdir(origWD) })
	}
	t.Setenv("HOME", tempHome)
	t.Setenv("USERPROFILE", tempHome)
	configDir := filepath.Join(tempHome, ".meshery", "config")
	require.NoError(t, os.MkdirAll(configDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(configDir, "mesherydb.sql"), []byte("sqlite-backup"), 0o600))

	setupEnv := func(t *testing.T) (*Handler, *models.DefaultLocalProvider, *models.UserCapabilitiesPersister, *database.Handler, *models.User) {
		t.Helper()
		db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
		require.NoError(t, err)
		sqlDB, err := db.DB()
		require.NoError(t, err)
		sqlDB.SetMaxOpenConns(1)
		t.Cleanup(func() { _ = sqlDB.Close() })
		t.Cleanup(func() {
			if !waitForResetLock() {
				t.Error("timed out waiting for background reset seeding to finish")
			}
		})

		dbHandler := &database.Handler{DB: db, Mutex: &sync.Mutex{}}
		require.NoError(t, models.AutoMigrateSystemTables(dbHandler))

		log, err := logger.New("test", logger.Options{})
		require.NoError(t, err)

		persister := &models.UserCapabilitiesPersister{DB: dbHandler}
		lp := &models.DefaultLocalProvider{
			UserCapabilitiesPersister: persister,
			OrganizationPersister:     &models.OrganizationPersister{DB: dbHandler},
			MesheryPatternPersister:   &models.MesheryPatternPersister{DB: dbHandler},
			GenericPersister:          dbHandler,
			Log:                       log,
		}
		lp.Initialize()
		require.NoError(t, lp.RestoreExtensions())

		h := newTestHandler(t, map[string]models.Provider{lp.Name(): lp}, "")
		h.dbHandler = dbHandler
		user := models.LocalProviderUser()

		navBody := `{"extType":"navigator","packageUrl":"","extensionMetadata":{"title":"Kanvas","component":"/provider/navigator/kanvas/index.js","href":{"uri":"/kanvas"}}}`
		navReq := httptest.NewRequest(http.MethodPost, "/api/provider/extension/install", strings.NewReader(navBody))
		navRec := httptest.NewRecorder()
		h.InstallExtensionHandler(navRec, navReq, nil, user, lp)
		require.Equal(t, http.StatusOK, navRec.Code)
		return h, lp, persister, dbHandler, user
	}

	t.Run("concurrent install during migrated reset does not resurrect pre-reset extensions", func(t *testing.T) {
		h, lp, persister, dbHandler, user := setupEnv(t)

		enteredPostMigrate := make(chan struct{})
		releaseReset := make(chan struct{})
		var releaseOnce sync.Once
		release := func() { releaseOnce.Do(func() { close(releaseReset) }) }
		var goroutines sync.WaitGroup
		t.Cleanup(func() {
			release()
			waitGroupWithTimeout(t, &goroutines, 5*time.Second, "reset and install goroutines")
		})
		var hooked atomic.Bool
		require.NoError(t, dbHandler.DB.Callback().Raw().Before("gorm:raw").Register("test:pause_after_migrating_tables", func(tx *gorm.DB) {
			if strings.Contains(tx.Statement.SQL.String(), "idx_events_open_correlation") && hooked.CompareAndSwap(false, true) {
				close(enteredPostMigrate)
				<-releaseReset
			}
		}))

		resetDone := make(chan *httptest.ResponseRecorder, 1)
		goroutines.Add(1)
		go func() {
			defer goroutines.Done()
			resetReq := httptest.NewRequest(http.MethodDelete, "/api/system/database/reset", nil)
			resetRec := httptest.NewRecorder()
			h.ResetSystemDatabase(resetRec, resetReq, nil, user, lp)
			resetDone <- resetRec
		}()

		select {
		case <-enteredPostMigrate:
		case resetRec := <-resetDone:
			t.Fatalf("hard reset returned before reaching migration boundary (status=%d body=%s)", resetRec.Code, resetRec.Body.String())
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for hard reset to reach migration boundary")
		}

		// Capabilities fallback during the reset window must not serve stale extensions.
		capReq := httptest.NewRequest(http.MethodGet, "/api/provider/capabilities", nil)
		capRec := httptest.NewRecorder()
		h.ProviderCapabilityHandler(capRec, capReq, nil, user, lp)
		require.Equal(t, http.StatusOK, capRec.Code)
		var duringResetProps models.ProviderProperties
		require.NoError(t, json.Unmarshal(capRec.Body.Bytes(), &duringResetProps))
		require.Empty(t, duringResetProps.Extensions.Navigator)

		// Concurrent install must wait until the reset finishes instead of writing stale extensions.
		installStarted := make(chan struct{})
		installDone := make(chan *httptest.ResponseRecorder, 1)
		goroutines.Add(1)
		go func() {
			defer goroutines.Done()
			close(installStarted)
			snapBody := `{"extType":"navigator","packageUrl":"","extensionMetadata":{"title":"Snapshot","component":"/provider/navigator/snapshot/index.js","href":{"uri":"/snapshot"}}}`
			snapReq := httptest.NewRequest(http.MethodPost, "/api/provider/extension/install", strings.NewReader(snapBody))
			snapRec := httptest.NewRecorder()
			h.InstallExtensionHandler(snapRec, snapReq, nil, user, lp)
			installDone <- snapRec
		}()

		select {
		case <-installStarted:
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for concurrent install goroutine to start")
		}
		select {
		case rec := <-installDone:
			t.Fatalf("install completed while hard reset was still in progress (status=%d body=%s)", rec.Code, rec.Body.String())
		case <-time.After(40 * time.Millisecond):
		}

		release()
		var resetRec *httptest.ResponseRecorder
		select {
		case resetRec = <-resetDone:
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for hard reset to finish")
		}
		require.Equal(t, http.StatusOK, resetRec.Code, "hard reset failed: %s", resetRec.Body.String())
		require.True(t, waitForResetLock(), "timed out waiting for background reset seeding to finish")

		var installRec *httptest.ResponseRecorder
		select {
		case installRec = <-installDone:
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for concurrent install to finish")
		}
		require.Equal(t, http.StatusOK, installRec.Code, "post-reset install failed: %s", installRec.Body.String())

		stored, err := persister.ReadCapabilitiesForUser(models.LocalProviderUserID.String())
		require.NoError(t, err)
		require.Len(t, stored.Extensions.Navigator, 1)
		require.Equal(t, "Snapshot", stored.Extensions.Navigator[0].Title)
	})

	t.Run("mid-reset error after table drop leaves in-memory extensions cleared", func(t *testing.T) {
		h, lp, persister, dbHandler, user := setupEnv(t)

		var injected atomic.Bool
		require.NoError(t, dbHandler.DB.Callback().Raw().Before("gorm:raw").Register("test:fail_after_migrating_tables", func(tx *gorm.DB) {
			if strings.Contains(tx.Statement.SQL.String(), "idx_events_open_correlation") && injected.CompareAndSwap(false, true) {
				_ = tx.AddError(errors.New("injected migration error"))
			}
		}))

		resetReq := httptest.NewRequest(http.MethodDelete, "/api/system/database/reset", nil)
		resetRec := httptest.NewRecorder()
		h.ResetSystemDatabase(resetRec, resetReq, nil, user, lp)
		require.Equal(t, http.StatusInternalServerError, resetRec.Code)

		capReq := httptest.NewRequest(http.MethodGet, "/api/provider/capabilities", nil)
		capRec := httptest.NewRecorder()
		h.ProviderCapabilityHandler(capRec, capReq, nil, user, lp)
		require.Equal(t, http.StatusOK, capRec.Code)
		var afterFailedReset models.ProviderProperties
		require.NoError(t, json.Unmarshal(capRec.Body.Bytes(), &afterFailedReset))
		require.Empty(t, afterFailedReset.Extensions.Navigator)

		snapBody := `{"extType":"navigator","packageUrl":"","extensionMetadata":{"title":"Snapshot","component":"/provider/navigator/snapshot/index.js","href":{"uri":"/snapshot"}}}`
		snapReq := httptest.NewRequest(http.MethodPost, "/api/provider/extension/install", strings.NewReader(snapBody))
		snapRec := httptest.NewRecorder()
		h.InstallExtensionHandler(snapRec, snapReq, nil, user, lp)
		require.Equal(t, http.StatusOK, snapRec.Code)

		stored, err := persister.ReadCapabilitiesForUser(models.LocalProviderUserID.String())
		require.NoError(t, err)
		require.Len(t, stored.Extensions.Navigator, 1)
		require.Equal(t, "Snapshot", stored.Extensions.Navigator[0].Title)
	})

	t.Run("workspace index failure preserves reset acknowledgment and restores local provider state", func(t *testing.T) {
		h, lp, _, dbHandler, user := setupEnv(t)
		require.NoError(t, lp.SeedDefaultOrganization())
		var injected atomic.Bool
		require.NoError(t, dbHandler.DB.Callback().Raw().Before("gorm:raw").Register("test:fail_workspace_index", func(tx *gorm.DB) {
			if strings.Contains(tx.Statement.SQL.String(), "CREATE INDEX IF NOT EXISTS idx_workspaces_designs_mappings_workspace_design") && injected.CompareAndSwap(false, true) {
				_ = tx.AddError(errors.New("injected workspace index failure"))
			}
		}))

		rec := httptest.NewRecorder()
		h.ResetSystemDatabase(rec, httptest.NewRequest(http.MethodDelete, "/api/system/database/reset", nil), nil, user, lp)
		require.True(t, injected.Load(), "reset did not attempt the workspace index")
		require.Equal(t, http.StatusOK, rec.Code)
		require.Contains(t, rec.Body.String(), "Database reset successful")
		require.True(t, waitForResetLock(), "background seeding did not finish")
		var count int64
		require.NoError(t, dbHandler.Table("organizations").Count(&count).Error)
		require.EqualValues(t, 1, count, "default organization was not restored")
		require.False(t, dbHandler.Migrator().HasIndex("workspaces_designs_mappings", "idx_workspaces_designs_mappings_workspace_design"))
		require.True(t, dbHandler.Migrator().HasIndex("events", "idx_events_open_correlation"), "required migration must finish")
		require.NoError(t, models.AutoMigrateSystemTables(dbHandler), "restart must retry the index")
		require.True(t, dbHandler.Migrator().HasIndex("workspaces_designs_mappings", "idx_workspaces_designs_mappings_workspace_design"))
	})

	t.Run("workspace environment index failure preserves reset acknowledgment and restores local provider state", func(t *testing.T) {
		h, lp, _, dbHandler, user := setupEnv(t)
		require.NoError(t, lp.SeedDefaultOrganization())
		var injected atomic.Bool
		require.NoError(t, dbHandler.DB.Callback().Raw().Before("gorm:raw").Register("test:fail_workspace_environment_index", func(tx *gorm.DB) {
			if strings.Contains(tx.Statement.SQL.String(), "CREATE INDEX IF NOT EXISTS idx_workspaces_environments_mappings_workspace_environment") && injected.CompareAndSwap(false, true) {
				_ = tx.AddError(errors.New("injected workspace environment index failure"))
			}
		}))

		rec := httptest.NewRecorder()
		h.ResetSystemDatabase(rec, httptest.NewRequest(http.MethodDelete, "/api/system/database/reset", nil), nil, user, lp)
		require.True(t, injected.Load(), "reset did not attempt the workspace environment index")
		require.Equal(t, http.StatusOK, rec.Code)
		require.Contains(t, rec.Body.String(), "Database reset successful")
		require.True(t, waitForResetLock(), "background seeding did not finish")
		var count int64
		require.NoError(t, dbHandler.Table("organizations").Count(&count).Error)
		require.EqualValues(t, 1, count, "default organization was not restored")
		require.False(t, dbHandler.Migrator().HasIndex("workspaces_environments_mappings", "idx_workspaces_environments_mappings_workspace_environment"))
		require.True(t, dbHandler.Migrator().HasIndex("events", "idx_events_open_correlation"), "required migration must finish")
		require.NoError(t, models.AutoMigrateSystemTables(dbHandler), "restart must retry the index")
		require.True(t, dbHandler.Migrator().HasIndex("workspaces_environments_mappings", "idx_workspaces_environments_mappings_workspace_environment"))
	})

	t.Run("hard reset from remote admin session clears shared local provider extensions", func(t *testing.T) {
		h, lp, persister, dbHandler, localUser := setupEnv(t)

		remote := &models.RemoteProvider{RemoteProviderURL: "https://meshery.layer5.io", GenericPersister: dbHandler}
		h.config.Providers["Meshery"] = remote
		remoteAdmin := resetTestUser(t, `{"roleNames":["Provider Admin"]}`)

		resetReq := httptest.NewRequest(http.MethodDelete, "/api/system/database/reset", nil)
		resetRec := httptest.NewRecorder()
		h.ResetSystemDatabase(resetRec, resetReq, nil, remoteAdmin, remote)
		require.Equal(t, http.StatusOK, resetRec.Code, "remote hard reset failed: %s", resetRec.Body.String())

		require.True(t, waitForResetLock(), "timed out waiting for background reset seeding to finish")

		capReq := httptest.NewRequest(http.MethodGet, "/api/provider/capabilities", nil)
		capRec := httptest.NewRecorder()
		h.ProviderCapabilityHandler(capRec, capReq, nil, localUser, lp)
		require.Equal(t, http.StatusOK, capRec.Code)
		var afterReset models.ProviderProperties
		require.NoError(t, json.Unmarshal(capRec.Body.Bytes(), &afterReset))
		require.Empty(t, afterReset.Extensions.Navigator)

		snapBody := `{"extType":"navigator","packageUrl":"","extensionMetadata":{"title":"Snapshot","component":"/provider/navigator/snapshot/index.js","href":{"uri":"/snapshot"}}}`
		snapReq := httptest.NewRequest(http.MethodPost, "/api/provider/extension/install", strings.NewReader(snapBody))
		snapRec := httptest.NewRecorder()
		h.InstallExtensionHandler(snapRec, snapReq, nil, localUser, lp)
		require.Equal(t, http.StatusOK, snapRec.Code)

		stored, err := persister.ReadCapabilitiesForUser(models.LocalProviderUserID.String())
		require.NoError(t, err)
		require.Len(t, stored.Extensions.Navigator, 1)
		require.Equal(t, "Snapshot", stored.Extensions.Navigator[0].Title)
	})
}
