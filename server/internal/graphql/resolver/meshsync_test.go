package resolver

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/99designs/gqlgen/graphql"
	"github.com/meshery/meshery/server/handlers"
	"github.com/meshery/meshery/server/internal/graphql/model"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/database"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/meshkit/logger"
	"github.com/spf13/viper"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// resyncAuthProvider is a remote provider for the resyncCluster
// authorization tests. It records whether the resolver reached the database
// persister, so a denied reset or flush can be shown never to have touched
// the database. Unlike stubTestProvider it is a concrete provider, so
// GetProviderType answers instead of panicking on a nil embedded interface.
type resyncAuthProvider struct {
	*models.DefaultLocalProvider
	persisterCalled bool
}

func (p *resyncAuthProvider) GetProviderType() models.ProviderType {
	return models.RemoteProviderType
}

func (p *resyncAuthProvider) GetGenericPersister() *database.Handler {
	p.persisterCalled = true
	return nil
}

// resyncTestUser builds a user the way the remote provider returns one,
// from its wire shape, so the organization/role nesting under test is the
// one SessionInjectorMiddleware actually puts in the context.
func resyncTestUser(t *testing.T, wire string) *models.User {
	t.Helper()
	var user models.User
	if err := json.Unmarshal([]byte(wire), &user); err != nil {
		t.Fatalf("failed to build test user: %v", err)
	}
	return &user
}

func resyncCtxWithUser(user *models.User) context.Context {
	if user == nil {
		return context.Background()
	}
	return context.WithValue(context.Background(), models.UserCtxKey, user)
}

// TestResyncCluster_HardResetNonAdminIsForbidden is the regression test for
// any authenticated member being able to wipe the system database through
// GraphQL: resyncCluster with clearDB+hardReset dropped every table except
// events and re-seeded without ever looking at the caller, who is in the
// context. A non-admin must now be denied before the database is reached.
func TestResyncCluster_HardResetNonAdminIsForbidden(t *testing.T) {
	tests := []struct {
		name string
		user *models.User
	}{
		{
			name: "plain member",
			user: resyncTestUser(t, `{"roleNames":["user"],"organizations":{"organizationsWithRoles":[{"roleNames":["user"]}]}}`),
		},
		{
			name: "team admin is not an org or provider admin",
			user: resyncTestUser(t, `{"roleNames":["user"],"organizations":{"organizationsWithRoles":[{"roleNames":["team admin"]}]}}`),
		},
		{
			name: "workspace admin is not an org or provider admin",
			user: resyncTestUser(t, `{"roleNames":["workspace admin"],"organizations":{"organizationsWithRoles":[{"roleNames":["workspace admin"]}]}}`),
		},
		{
			name: "no roles measured",
			user: resyncTestUser(t, `{}`),
		},
		{
			name: "nil user",
			user: nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := &Resolver{}
			provider := &resyncAuthProvider{DefaultLocalProvider: &models.DefaultLocalProvider{}}
			actions := &model.ReSyncActions{ClearDb: "true", HardReset: "true", ReSync: "true"}

			status, err := r.resyncCluster(resyncCtxWithUser(tc.user), provider, actions, "")

			if err == nil {
				t.Fatalf("expected hard reset to be forbidden, got nil error")
			}
			if code := meshkiterrors.GetCode(err); code != handlers.ErrResetForbiddenCode {
				t.Fatalf("expected code %s, got %s", handlers.ErrResetForbiddenCode, code)
			}
			if status != model.StatusUnknown {
				t.Fatalf("expected StatusUnknown, got %v", status)
			}
			if provider.persisterCalled {
				t.Fatalf("a denied hard reset must not reach the database")
			}
		})
	}
}

// TestResyncCluster_FlushNonAdminIsForbidden covers the clearDB flush
// without a hard reset: deleting a cluster's recorded MeshSync resources
// requires Workspace, Org, or Provider Admin, so plain members, team
// admins, and a missing user are denied before any cluster lookup or
// database access.
func TestResyncCluster_FlushNonAdminIsForbidden(t *testing.T) {
	tests := []struct {
		name string
		user *models.User
	}{
		{
			name: "plain member",
			user: resyncTestUser(t, `{"roleNames":["user"],"organizations":{"organizationsWithRoles":[{"roleNames":["user"]}]}}`),
		},
		{
			name: "team admin is not a workspace, org, or provider admin",
			user: resyncTestUser(t, `{"roleNames":["team admin"],"organizations":{"organizationsWithRoles":[{"roleNames":["team admin"]}]}}`),
		},
		{
			name: "no roles measured",
			user: resyncTestUser(t, `{}`),
		},
		{
			name: "nil user",
			user: nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := &Resolver{}
			provider := &resyncAuthProvider{DefaultLocalProvider: &models.DefaultLocalProvider{}}
			actions := &model.ReSyncActions{ClearDb: "true"}

			status, err := r.resyncCluster(resyncCtxWithUser(tc.user), provider, actions, "ctx-1")

			if err == nil {
				t.Fatalf("expected flush to be forbidden, got nil error")
			}
			if code := meshkiterrors.GetCode(err); code != handlers.ErrFlushMeshSyncForbiddenCode {
				t.Fatalf("expected code %s, got %s", handlers.ErrFlushMeshSyncForbiddenCode, code)
			}
			if status != model.StatusUnknown {
				t.Fatalf("expected StatusUnknown, got %v", status)
			}
			if provider.persisterCalled {
				t.Fatalf("a denied flush must not reach the database")
			}
		})
	}
}

// TestResyncCluster_FlushAllowedRolesReachContextChecks shows callers with
// a flush role pass authorization and reach the existing cluster-context
// validation. The flush itself is never driven: with no matching cluster
// context the resolver stops at ErrEmptyCurrentK8sContext, before any
// deletion. The workspace-admin case also pins the split between the two
// gates: the same caller is denied a hard reset above.
func TestResyncCluster_FlushAllowedRolesReachContextChecks(t *testing.T) {
	tests := []struct {
		name string
		user *models.User
	}{
		{
			name: "workspace admin",
			user: resyncTestUser(t, `{"organizations":{"organizationsWithRoles":[{"roleNames":["workspace admin"]}]}}`),
		},
		{
			name: "org admin",
			user: resyncTestUser(t, `{"organizations":{"organizationsWithRoles":[{"roleNames":["organization admin"]}]}}`),
		},
		{
			name: "provider admin",
			user: resyncTestUser(t, `{"roleNames":["admin"]}`),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := &Resolver{}
			provider := &resyncAuthProvider{DefaultLocalProvider: &models.DefaultLocalProvider{}}
			actions := &model.ReSyncActions{ClearDb: "true"}

			_, err := r.resyncCluster(resyncCtxWithUser(tc.user), provider, actions, "unmatched-id")

			if err == nil {
				t.Fatalf("expected ErrEmptyCurrentK8sContext, got nil error")
			}
			if code := meshkiterrors.GetCode(err); code != ErrEmptyCurrentK8sContextCode {
				t.Fatalf("expected authorized flush to reach context checks with code %s, got %s", ErrEmptyCurrentK8sContextCode, code)
			}
			if provider.persisterCalled {
				t.Fatalf("flush with no matching cluster must not reach the database")
			}
		})
	}
}

// TestResyncCluster_ReSyncOnlyIsNotGated pins the scope of the gates:
// ReSync alone only triggers discovery, so a plain member passes
// authorization and reaches the existing handler/context validation
// (which fails here because no handler is in the context).
func TestResyncCluster_ReSyncOnlyIsNotGated(t *testing.T) {
	r := &Resolver{}
	provider := &resyncAuthProvider{DefaultLocalProvider: &models.DefaultLocalProvider{}}
	user := resyncTestUser(t, `{"roleNames":["user"]}`)
	actions := &model.ReSyncActions{ReSync: "true"}

	_, err := r.resyncCluster(resyncCtxWithUser(user), provider, actions, "ctx-1")

	if err == nil {
		t.Fatalf("expected resync validation error, got nil")
	}
	if code := meshkiterrors.GetCode(err); code != ErrResyncClusterCode {
		t.Fatalf("expected ReSync-only to reach resync validation with code %s, got %s", ErrResyncClusterCode, code)
	}
}

// TestResyncCluster_PanickingProviderFailsClosed covers odd providers: a
// stub embedding a nil models.Provider interface panics on
// GetProviderType, and authorization must deny rather than crash.
func TestResyncCluster_PanickingProviderFailsClosed(t *testing.T) {
	r := &Resolver{}
	admin := resyncTestUser(t, `{"roleNames":["admin"]}`)

	for _, actions := range []*model.ReSyncActions{
		{ClearDb: "true", HardReset: "true"},
		{ClearDb: "true"},
	} {
		status, err := r.resyncCluster(resyncCtxWithUser(admin), &stubTestProvider{}, actions, "")
		if err == nil {
			t.Fatalf("expected denial for panicking provider with actions %+v, got nil error", actions)
		}
		if status != model.StatusUnknown {
			t.Fatalf("expected StatusUnknown, got %v", status)
		}
	}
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
		time.Sleep(10 * time.Millisecond)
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

// TestResyncCluster_HardResetClearsLocalProviderExtensions verifies that a
// GraphQL hard reset (clearDB + hardReset) clears the in-memory extension
// state and restore cache on the live DefaultLocalProvider instance so stale
// extensions are neither reported nor resurrected on subsequent installs.
func TestResyncCluster_HardResetClearsLocalProviderExtensions(t *testing.T) {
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
	if err := os.MkdirAll(archiveDir, 0o755); err != nil {
		t.Fatalf("failed to create archive dir: %v", err)
	}
	if err := os.Chmod(archiveDir, 0o755); err != nil {
		t.Fatalf("failed to set archive dir permissions: %v", err)
	}
	stalePath := filepath.Join(archiveDir, "mesherydb.sql")
	if err := os.WriteFile(stalePath, []byte("stale-backup"), 0o644); err != nil {
		t.Fatalf("failed to create stale snapshot file: %v", err)
	}
	if err := os.Chmod(stalePath, 0o644); err != nil {
		t.Fatalf("failed to set stale snapshot permissions: %v", err)
	}
	if err := os.WriteFile(filepath.Join(configDir, "mesherydb.sql"), []byte("sqlite-backup"), 0o600); err != nil {
		t.Fatalf("failed to create mock db file: %v", err)
	}

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open sqlite db: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("failed to get sql.DB: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	t.Cleanup(func() {
		if !waitForResetLock() {
			t.Error("timed out waiting for background reset seeding to finish")
		}
	})

	dbHandler := &database.Handler{DB: db, Mutex: &sync.Mutex{}}
	if err := models.AutoMigrateSystemTables(dbHandler); err != nil {
		t.Fatalf("failed to migrate system tables: %v", err)
	}

	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}

	persister := &models.UserCapabilitiesPersister{DB: dbHandler}
	lp := &models.DefaultLocalProvider{
		UserCapabilitiesPersister: persister,
		OrganizationPersister:     &models.OrganizationPersister{DB: dbHandler},
		MesheryPatternPersister:   &models.MesheryPatternPersister{DB: dbHandler},
		GenericPersister:          dbHandler,
		Log:                       log,
	}
	lp.Initialize()
	if err := lp.RestoreExtensions(); err != nil {
		t.Fatalf("RestoreExtensions failed: %v", err)
	}

	// Install and persist Kanvas before the hard reset.
	err = lp.WithExtensionMutation(func() error {
		if err := lp.InstallExtension("navigator", "", map[string]interface{}{
			"title":     "Kanvas",
			"component": "/provider/navigator/kanvas/index.js",
			"href":      map[string]interface{}{"uri": "/kanvas"},
		}); err != nil {
			return err
		}
		props := lp.GetProviderProperties()
		return lp.WriteCapabilitiesForUser(models.LocalProviderUserID.String(), &props)
	})
	if err != nil {
		t.Fatalf("failed to install Kanvas: %v", err)
	}

	r := &Resolver{Log: log, Config: &models.HandlerConfig{}}
	actions := &model.ReSyncActions{ClearDb: "true", HardReset: "true"}
	status, err := r.resyncCluster(resyncCtxWithUser(models.LocalProviderUser()), lp, actions, "")
	if err != nil {
		t.Fatalf("resyncCluster hard reset failed: %v", err)
	}
	if status != model.StatusProcessing {
		t.Fatalf("expected StatusProcessing, got %v", status)
	}
	archiveInfo, err := os.Stat(archiveDir)
	if err != nil {
		t.Fatalf("expected archived dir in temp config dir, got %v", err)
	}
	if perm := archiveInfo.Mode().Perm(); perm != 0o700 {
		t.Fatalf("expected archive dir permissions 0700, got %04o", perm)
	}
	snapshots, err := filepath.Glob(filepath.Join(archiveDir, "mesherydb-*.sql"))
	if err != nil || len(snapshots) != 1 {
		t.Fatalf("expected one new archive, got %v (err=%v)", snapshots, err)
	}
	snapshotPath := snapshots[0]
	staleBytes, err := os.ReadFile(stalePath)
	if err != nil || string(staleBytes) != "stale-backup" {
		t.Fatalf("previous archive was overwritten: %q (err=%v)", staleBytes, err)
	}
	snapshotInfo, err := os.Stat(snapshotPath)
	if err != nil {
		t.Fatalf("expected archived database backup in temp config dir, got %v", err)
	}
	if perm := snapshotInfo.Mode().Perm(); perm != 0o600 {
		t.Fatalf("expected archived snapshot permissions 0600, got %04o", perm)
	}
	snapshotBytes, err := os.ReadFile(snapshotPath)
	if err != nil {
		t.Fatalf("failed to read archived snapshot: %v", err)
	}
	if string(snapshotBytes) != "sqlite-backup" {
		t.Fatalf("expected archived snapshot contents %q, got %q", "sqlite-backup", string(snapshotBytes))
	}

	if !waitForResetLock() {
		t.Fatal("timed out waiting for background reset seeding to finish")
	}

	if err := os.WriteFile(filepath.Join(configDir, "mesherydb.sql"), []byte("post-reset-state"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := r.resyncCluster(resyncCtxWithUser(models.LocalProviderUser()), lp, actions, ""); err != nil {
		t.Fatalf("second hard reset failed: %v", err)
	}
	if !waitForResetLock() {
		t.Fatal("timed out waiting for second reset seeding to finish")
	}
	snapshots, err = filepath.Glob(filepath.Join(archiveDir, "mesherydb-*.sql"))
	if err != nil || len(snapshots) != 2 {
		t.Fatalf("expected two distinct archives, got %v (err=%v)", snapshots, err)
	}
	snapshotBytes, err = os.ReadFile(snapshotPath)
	if err != nil || string(snapshotBytes) != "sqlite-backup" {
		t.Fatalf("first reset archive was overwritten: %q (err=%v)", snapshotBytes, err)
	}
	secondArchive := snapshots[0]
	if secondArchive == snapshotPath {
		secondArchive = snapshots[1]
	}
	secondBytes, err := os.ReadFile(secondArchive)
	if err != nil || string(secondBytes) != "post-reset-state" {
		t.Fatalf("second archive does not hold the new snapshot: %q (err=%v)", secondBytes, err)
	}

	propsAfterReset := lp.GetProviderProperties()
	if len(propsAfterReset.Extensions.Navigator) != 0 || len(propsAfterReset.Extensions.Account) != 0 {
		t.Fatalf("expected in-memory extensions to be cleared after hard reset, got %+v", propsAfterReset.Extensions)
	}

	// Subsequent install must persist only the newly installed extension.
	err = lp.WithExtensionMutation(func() error {
		if err := lp.InstallExtension("navigator", "", map[string]interface{}{
			"title":     "Snapshot",
			"component": "/provider/navigator/snapshot/index.js",
			"href":      map[string]interface{}{"uri": "/snapshot"},
		}); err != nil {
			return err
		}
		props := lp.GetProviderProperties()
		return lp.WriteCapabilitiesForUser(models.LocalProviderUserID.String(), &props)
	})
	if err != nil {
		t.Fatalf("failed to install Snapshot after hard reset: %v", err)
	}

	stored, err := persister.ReadCapabilitiesForUser(models.LocalProviderUserID.String())
	if err != nil {
		t.Fatalf("failed to read capabilities after post-reset install: %v", err)
	}
	if len(stored.Extensions.Navigator) != 1 || stored.Extensions.Navigator[0].Title != "Snapshot" {
		t.Fatalf("expected only Snapshot to be persisted, got %+v", stored.Extensions.Navigator)
	}
}

// TestResyncCluster_RefusedHardResetKeepsArchive is the regression test for a
// concurrent hard reset truncating the only pre-reset archive before the reset
// lock refused it: the archive copy must happen after the lock is acquired.
func TestResyncCluster_RefusedHardResetKeepsArchive(t *testing.T) {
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
	if err := os.MkdirAll(archiveDir, 0o700); err != nil {
		t.Fatalf("failed to create archive dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(configDir, "mesherydb.sql"), []byte("post-reset-state"), 0o600); err != nil {
		t.Fatalf("failed to create mock db file: %v", err)
	}
	archivePath := filepath.Join(archiveDir, "mesherydb.sql")
	if err := os.WriteFile(archivePath, []byte("pre-reset-backup"), 0o600); err != nil {
		t.Fatalf("failed to create pre-reset archive: %v", err)
	}

	if !models.TryAcquireResetLock() {
		t.Fatal("reset lock was already held")
	}
	defer models.ReleaseResetLock()

	r := &Resolver{Config: &models.HandlerConfig{}}
	actions := &model.ReSyncActions{ClearDb: "true", HardReset: "true"}
	_, err := r.resyncCluster(resyncCtxWithUser(models.LocalProviderUser()), &models.DefaultLocalProvider{}, actions, "")

	got, readErr := os.ReadFile(archivePath)
	if readErr != nil {
		t.Fatalf("failed to read archive: %v", readErr)
	}
	if string(got) != "pre-reset-backup" {
		t.Fatalf("refused reset overwrote the archive: got %q", string(got))
	}
	if code := meshkiterrors.GetCode(err); code != handlers.ErrResetInProgressCode {
		t.Fatalf("expected code %s, got %v", handlers.ErrResetInProgressCode, err)
	}
}

func TestResyncCluster_FailedArchiveCopyCleansUpAndUnlocks(t *testing.T) {
	dir := t.TempDir()
	original := viper.Get("USER_DATA_FOLDER")
	t.Cleanup(func() { viper.Set("USER_DATA_FOLDER", original) })
	viper.Set("USER_DATA_FOLDER", dir)

	// Opening a directory succeeds, but copying it as a database file fails.
	if err := os.Mkdir(filepath.Join(dir, "mesherydb.sql"), 0o700); err != nil {
		t.Fatal(err)
	}
	r := &Resolver{}
	actions := &model.ReSyncActions{ClearDb: "true", HardReset: "true"}
	if _, err := r.resyncCluster(resyncCtxWithUser(models.LocalProviderUser()), &models.DefaultLocalProvider{}, actions, ""); err == nil {
		t.Fatal("expected archive copy to fail")
	}
	files, err := os.ReadDir(filepath.Join(dir, ".archive"))
	if err != nil || len(files) != 0 {
		t.Fatalf("failed copy left an incomplete archive: %v (err=%v)", files, err)
	}
	if !models.TryAcquireResetLock() {
		t.Fatal("failed archive copy kept the reset lock")
	}
	models.ReleaseResetLock()
}

func TestResyncCluster_HardResetSerializesConcurrentMutationAndClearsOnError(t *testing.T) {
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
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		t.Fatalf("failed to create config dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(configDir, "mesherydb.sql"), []byte("sqlite-backup"), 0o600); err != nil {
		t.Fatalf("failed to create mock db file: %v", err)
	}

	setupEnv := func(t *testing.T) (*Resolver, *models.DefaultLocalProvider, *models.UserCapabilitiesPersister, *database.Handler) {
		t.Helper()
		db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
		if err != nil {
			t.Fatalf("failed to open sqlite db: %v", err)
		}
		sqlDB, err := db.DB()
		if err != nil {
			t.Fatalf("failed to get sql.DB: %v", err)
		}
		sqlDB.SetMaxOpenConns(1)
		t.Cleanup(func() { _ = sqlDB.Close() })
		t.Cleanup(func() {
			if !waitForResetLock() {
				t.Error("timed out waiting for background reset seeding to finish")
			}
		})

		dbHandler := &database.Handler{DB: db, Mutex: &sync.Mutex{}}
		if err := models.AutoMigrateSystemTables(dbHandler); err != nil {
			t.Fatalf("failed to migrate system tables: %v", err)
		}

		log, err := logger.New("test", logger.Options{})
		if err != nil {
			t.Fatalf("failed to create logger: %v", err)
		}

		persister := &models.UserCapabilitiesPersister{DB: dbHandler}
		lp := &models.DefaultLocalProvider{
			UserCapabilitiesPersister: persister,
			OrganizationPersister:     &models.OrganizationPersister{DB: dbHandler},
			MesheryPatternPersister:   &models.MesheryPatternPersister{DB: dbHandler},
			GenericPersister:          dbHandler,
			Log:                       log,
		}
		lp.Initialize()
		if err := lp.RestoreExtensions(); err != nil {
			t.Fatalf("RestoreExtensions failed: %v", err)
		}

		if err := lp.WithExtensionMutation(func() error {
			if err := lp.InstallExtension("navigator", "", map[string]interface{}{
				"title":     "Kanvas",
				"component": "/provider/navigator/kanvas/index.js",
				"href":      map[string]interface{}{"uri": "/kanvas"},
			}); err != nil {
				return err
			}
			props := lp.GetProviderProperties()
			return lp.WriteCapabilitiesForUser(models.LocalProviderUserID.String(), &props)
		}); err != nil {
			t.Fatalf("failed to install Kanvas: %v", err)
		}

		return &Resolver{Log: log, Config: &models.HandlerConfig{Providers: map[string]models.Provider{lp.Name(): lp}}}, lp, persister, dbHandler
	}

	t.Run("concurrent mutation waits for resyncCluster reset boundary", func(t *testing.T) {
		r, lp, persister, dbHandler := setupEnv(t)

		enteredPostMigrate := make(chan struct{})
		releaseReset := make(chan struct{})
		var releaseOnce sync.Once
		release := func() { releaseOnce.Do(func() { close(releaseReset) }) }
		var goroutines sync.WaitGroup
		t.Cleanup(func() {
			release()
			waitGroupWithTimeout(t, &goroutines, 5*time.Second, "resyncCluster reset and mutation goroutines")
		})
		var hooked atomic.Bool
		if err := dbHandler.DB.Callback().Raw().Before("gorm:raw").Register("test:pause_graphql_reset", func(tx *gorm.DB) {
			if strings.Contains(tx.Statement.SQL.String(), "idx_events_open_correlation") && hooked.CompareAndSwap(false, true) {
				close(enteredPostMigrate)
				<-releaseReset
			}
		}); err != nil {
			t.Fatalf("failed to register callback: %v", err)
		}

		resetErrCh := make(chan error, 1)
		goroutines.Add(1)
		go func() {
			defer goroutines.Done()
			actions := &model.ReSyncActions{ClearDb: "true", HardReset: "true"}
			_, err := r.resyncCluster(resyncCtxWithUser(models.LocalProviderUser()), lp, actions, "")
			resetErrCh <- err
		}()

		select {
		case <-enteredPostMigrate:
		case err := <-resetErrCh:
			t.Fatalf("resyncCluster returned before reaching migration boundary: %v", err)
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for resyncCluster to reach migration boundary")
		}

		if props := lp.GetProviderProperties(); len(props.Extensions.Navigator) != 0 {
			t.Fatalf("expected in-memory extensions cleared during reset, got %+v", props.Extensions.Navigator)
		}

		mutationStarted := make(chan struct{})
		mutationErrCh := make(chan error, 1)
		goroutines.Add(1)
		go func() {
			defer goroutines.Done()
			close(mutationStarted)
			mutationErrCh <- lp.WithExtensionMutation(func() error {
				if err := lp.InstallExtension("navigator", "", map[string]interface{}{
					"title":     "Snapshot",
					"component": "/provider/navigator/snapshot/index.js",
					"href":      map[string]interface{}{"uri": "/snapshot"},
				}); err != nil {
					return err
				}
				props := lp.GetProviderProperties()
				return lp.WriteCapabilitiesForUser(models.LocalProviderUserID.String(), &props)
			})
		}()

		select {
		case <-mutationStarted:
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for concurrent mutation goroutine to start")
		}
		select {
		case err := <-mutationErrCh:
			t.Fatalf("extension mutation completed before resyncCluster reset finished: %v", err)
		case <-time.After(40 * time.Millisecond):
		}

		release()
		select {
		case err := <-resetErrCh:
			if err != nil {
				t.Fatalf("resyncCluster hard reset failed: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for resyncCluster hard reset to finish")
		}

		if !waitForResetLock() {
			t.Fatal("timed out waiting for background reset seeding to finish")
		}

		select {
		case err := <-mutationErrCh:
			if err != nil {
				t.Fatalf("concurrent post-reset install failed: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for concurrent post-reset install to finish")
		}

		stored, err := persister.ReadCapabilitiesForUser(models.LocalProviderUserID.String())
		if err != nil {
			t.Fatalf("failed to read capabilities: %v", err)
		}
		if len(stored.Extensions.Navigator) != 1 || stored.Extensions.Navigator[0].Title != "Snapshot" {
			t.Fatalf("expected only Snapshot persisted after concurrent resyncCluster reset, got %+v", stored.Extensions.Navigator)
		}
	})

	t.Run("mid-reset error leaves in-memory extensions cleared", func(t *testing.T) {
		r, lp, persister, dbHandler := setupEnv(t)

		var injected atomic.Bool
		if err := dbHandler.DB.Callback().Raw().Before("gorm:raw").Register("test:fail_graphql_reset", func(tx *gorm.DB) {
			if strings.Contains(tx.Statement.SQL.String(), "idx_events_open_correlation") && injected.CompareAndSwap(false, true) {
				_ = tx.AddError(errors.New("injected graphql migration failure"))
			}
		}); err != nil {
			t.Fatalf("failed to register callback: %v", err)
		}

		actions := &model.ReSyncActions{ClearDb: "true", HardReset: "true"}
		if _, err := r.resyncCluster(resyncCtxWithUser(models.LocalProviderUser()), lp, actions, ""); err == nil {
			t.Fatal("expected resyncCluster to fail on injected migration error")
		}

		if props := lp.GetProviderProperties(); len(props.Extensions.Navigator) != 0 {
			t.Fatalf("expected in-memory extensions cleared after failed reset, got %+v", props.Extensions.Navigator)
		}

		if err := lp.WithExtensionMutation(func() error {
			if err := lp.InstallExtension("navigator", "", map[string]interface{}{
				"title":     "Snapshot",
				"component": "/provider/navigator/snapshot/index.js",
				"href":      map[string]interface{}{"uri": "/snapshot"},
			}); err != nil {
				return err
			}
			props := lp.GetProviderProperties()
			return lp.WriteCapabilitiesForUser(models.LocalProviderUserID.String(), &props)
		}); err != nil {
			t.Fatalf("post-failed-reset install failed: %v", err)
		}

		stored, err := persister.ReadCapabilitiesForUser(models.LocalProviderUserID.String())
		if err != nil {
			t.Fatalf("failed to read capabilities: %v", err)
		}
		if len(stored.Extensions.Navigator) != 1 || stored.Extensions.Navigator[0].Title != "Snapshot" {
			t.Fatalf("expected only Snapshot persisted after failed reset, got %+v", stored.Extensions.Navigator)
		}
	})

	t.Run("workspace index failure reports error but restores local provider state", func(t *testing.T) {
		r, lp, _, dbHandler := setupEnv(t)
		if err := lp.SeedDefaultOrganization(); err != nil {
			t.Fatal(err)
		}
		var injected atomic.Bool
		if err := dbHandler.DB.Callback().Raw().Before("gorm:raw").Register("test:fail_graphql_workspace_index", func(tx *gorm.DB) {
			if strings.Contains(tx.Statement.SQL.String(), "CREATE INDEX IF NOT EXISTS idx_workspaces_designs_mappings_workspace_design") && injected.CompareAndSwap(false, true) {
				_ = tx.AddError(errors.New("injected workspace index failure"))
			}
		}); err != nil {
			t.Fatal(err)
		}
		actions := &model.ReSyncActions{ClearDb: "true", HardReset: "true"}
		_, err := r.resyncCluster(resyncCtxWithUser(models.LocalProviderUser()), lp, actions, "")
		if err == nil ||
			!strings.Contains(err.Error(), models.ErrWorkspaceDesignMappingIndexCode) ||
			meshkiterrors.GetCode(err) != models.ErrWorkspaceDesignMappingIndexCode {
			t.Fatalf("reset must report the workspace index code: %v", err)
		}
		wireError, marshalErr := json.Marshal(graphql.DefaultErrorPresenter(context.Background(), err))
		if marshalErr != nil || !strings.Contains(string(wireError), models.ErrWorkspaceDesignMappingIndexCode) {
			t.Fatalf("GraphQL error does not expose the index code: %s (err=%v)", wireError, marshalErr)
		}
		if !injected.Load() {
			t.Fatal("reset did not attempt the workspace index")
		}
		if !waitForResetLock() {
			t.Fatal("background seeding did not finish")
		}
		var count int64
		if err := dbHandler.Table("organizations").Count(&count).Error; err != nil || count != 1 {
			t.Fatalf("default organization after index failure: count=%d err=%v", count, err)
		}
		if dbHandler.Migrator().HasIndex("workspaces_designs_mappings", "idx_workspaces_designs_mappings_workspace_design") {
			t.Fatal("failed index unexpectedly exists")
		}
		if !dbHandler.Migrator().HasIndex("events", "idx_events_open_correlation") {
			t.Fatal("required event index was skipped")
		}
		if err := models.AutoMigrateSystemTables(dbHandler); err != nil {
			t.Fatalf("restart must retry the index: %v", err)
		}
		if !dbHandler.Migrator().HasIndex("workspaces_designs_mappings", "idx_workspaces_designs_mappings_workspace_design") {
			t.Fatal("restart did not create the workspace design mapping index")
		}
	})

	t.Run("hard reset from remote admin session clears shared local provider extensions", func(t *testing.T) {
		r, lp, persister, dbHandler := setupEnv(t)

		remote := &models.RemoteProvider{
			RemoteProviderURL: "https://meshery.layer5.io",
			GenericPersister:  dbHandler,
		}
		r.Config.Providers["Meshery"] = remote
		remoteAdmin := resyncTestUser(t, `{"roleNames":["Provider Admin"]}`)

		actions := &model.ReSyncActions{ClearDb: "true", HardReset: "true"}
		if _, err := r.resyncCluster(resyncCtxWithUser(remoteAdmin), remote, actions, ""); err != nil {
			t.Fatalf("remote resyncCluster hard reset failed: %v", err)
		}

		if !waitForResetLock() {
			t.Fatal("timed out waiting for background reset seeding to finish")
		}

		if props := lp.GetProviderProperties(); len(props.Extensions.Navigator) != 0 {
			t.Fatalf("expected local in-memory extensions cleared after remote hard reset, got %+v", props.Extensions.Navigator)
		}

		if err := lp.WithExtensionMutation(func() error {
			if err := lp.InstallExtension("navigator", "", map[string]interface{}{
				"title":     "Snapshot",
				"component": "/provider/navigator/snapshot/index.js",
				"href":      map[string]interface{}{"uri": "/snapshot"},
			}); err != nil {
				return err
			}
			props := lp.GetProviderProperties()
			return lp.WriteCapabilitiesForUser(models.LocalProviderUserID.String(), &props)
		}); err != nil {
			t.Fatalf("post-remote-reset local install failed: %v", err)
		}

		stored, err := persister.ReadCapabilitiesForUser(models.LocalProviderUserID.String())
		if err != nil {
			t.Fatalf("failed to read capabilities: %v", err)
		}
		if len(stored.Extensions.Navigator) != 1 || stored.Extensions.Navigator[0].Title != "Snapshot" {
			t.Fatalf("expected only Snapshot persisted after remote hard reset, got %+v", stored.Extensions.Navigator)
		}
	})
}
