package models

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/events"
	"github.com/spf13/viper"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func newTestProviderWithCredentialDB(t *testing.T) *DefaultLocalProvider {
	t.Helper()

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}

	if err := db.AutoMigrate(&Credential{}); err != nil {
		t.Fatalf("failed to migrate credential schema: %v", err)
	}

	return &DefaultLocalProvider{
		GenericPersister: &database.Handler{DB: db},
	}
}

// TestSaveUserCredentialReturnsPopulatedCredential verifies that SaveUserCredential
// returns the saved credential rather than nil. A nil return caused the HTTP handler
// to panic when accessing the returned credential's fields (e.g. .Name).
func TestSaveUserCredentialReturnsPopulatedCredential(t *testing.T) {
	provider := newTestProviderWithCredentialDB(t)

	cred := &Credential{Name: "test-key", Type: "token"}

	got, err := provider.SaveUserCredential("tok", cred)
	if err != nil {
		t.Fatalf("unexpected error saving credential: %v", err)
	}
	if got == nil {
		t.Fatal("SaveUserCredential returned nil credential: callers dereference the return value and will panic")
	}
	if got.Name != cred.Name {
		t.Errorf("got Name=%q, want %q", got.Name, cred.Name)
	}
	if got.Type != cred.Type {
		t.Errorf("got Type=%q, want %q", got.Type, cred.Type)
	}
}

// TestGetUserCredentialsRejectsUnsanitizedOrderInput verifies that GetUserCredentials
// no longer passes the caller-supplied "order" query parameter straight into gorm's
// Order(), which treats a plain string as raw, unescaped SQL. Without sanitization,
// arbitrary attacker-controlled text (e.g. "foobar asc", or a crafted SQL injection
// payload) reaches the database driver directly -- an unpatched sibling of the
// SQL injection vulnerabilities already fixed elsewhere (CVE-2024-35181, CVE-2024-35182)
// via models.SanitizeOrderInput, which this endpoint had been missed by.
func TestGetUserCredentialsRejectsUnsanitizedOrderInput(t *testing.T) {
	provider := newTestProviderWithCredentialDB(t)

	userID, err := uuid.NewV4()
	if err != nil {
		t.Fatalf("failed to generate user id: %v", err)
	}

	for _, name := range []string{"b-cred", "a-cred"} {
		cred := &Credential{Name: name, Type: "token", UserId: userID}
		if _, err := provider.SaveUserCredential("tok", cred); err != nil {
			t.Fatalf("failed to seed credential %q: %v", name, err)
		}
	}

	t.Run("rejects unsanitized order input", func(t *testing.T) {
		// "foobar" is not a real column. Pre-fix, this string was handed straight to
		// gorm's Order(), which built `ORDER BY foobar asc` and the query failed with
		// a driver-level "no such column" error -- proof the raw input reached SQL
		// construction unsanitized. Post-fix, SanitizeOrderInput rejects it outright
		// and Order() becomes a no-op, so the query must still succeed.
		page, err := provider.GetUserCredentials(nil, userID.String(), 0, 10, "", "foobar asc")
		if err != nil {
			t.Fatalf("unsanitized order value reached the query and caused an error: %v", err)
		}
		if page.TotalCount != 2 {
			t.Errorf("got TotalCount=%d, want 2", page.TotalCount)
		}
	})

	t.Run("accepts legitimate order input", func(t *testing.T) {
		// A legitimate, allowlisted order value must still work after sanitization.
		page, err := provider.GetUserCredentials(nil, userID.String(), 0, 10, "", "name asc")
		if err != nil {
			t.Fatalf("unexpected error with legitimate order value: %v", err)
		}
		if len(page.Credentials) != 2 || page.Credentials[0].Name != "a-cred" || page.Credentials[1].Name != "b-cred" {
			t.Fatalf("got order %v, want [a-cred b-cred]", credentialNames(page.Credentials))
		}
	})
}

func credentialNames(creds []Credential) []string {
	names := make([]string, len(creds))
	for i, c := range creds {
		names[i] = c.Name
	}
	return names
}

// TestEventsPersisterPersistEventAcceptsStructValue verifies that PersistEvent
// successfully writes events when called with a struct value (the shape
// callers pass via `PersistSystemEvent(*event)`). The function previously
// passed `event` directly to gorm's `Save`, which requires a pointer; gorm
// returned "invalid value, should be pointer to struct or slice" and every
// system event was silently dropped — visible on /management/connections via
// repeated "failed to persist event" logs whenever the controller emitted a
// connection event.
func TestEventsPersisterPersistEventAcceptsStructValue(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	if err := db.AutoMigrate(&events.Event{}); err != nil {
		t.Fatalf("failed to migrate event schema: %v", err)
	}

	persister := &EventsPersister{DB: &database.Handler{DB: db}}

	eventID, err := uuid.NewV4()
	if err != nil {
		t.Fatalf("failed to generate event id: %v", err)
	}
	systemID, err := uuid.NewV4()
	if err != nil {
		t.Fatalf("failed to generate system id: %v", err)
	}

	built := events.NewEvent().
		FromSystem(systemID).
		WithCategory("connection").
		WithAction("update").
		WithSeverity(events.Informational).
		WithDescription("test event").
		Build()
	built.ID = eventID

	if _, err := persister.PersistEvent(*built, ""); err != nil {
		t.Fatalf("PersistEvent returned error: %v", err)
	}

	var stored events.Event
	if err := db.First(&stored, "id = ?", eventID).Error; err != nil {
		t.Fatalf("event was not persisted: %v", err)
	}
	if stored.Category != "connection" || stored.Action != "update" {
		t.Errorf("stored event mismatch: got category=%q action=%q",
			stored.Category, stored.Action)
	}
}

// TestEventsPersisterPersistSystemEventAcceptsStructValue mirrors the above
// for PersistSystemEvent — the controller helper path called from
// MesheryControllersHelper.emitEvent that surfaced the original bug.
func TestEventsPersisterPersistSystemEventAcceptsStructValue(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	if err := db.AutoMigrate(&events.Event{}); err != nil {
		t.Fatalf("failed to migrate event schema: %v", err)
	}

	persister := &EventsPersister{DB: &database.Handler{DB: db}}

	systemID, err := uuid.NewV4()
	if err != nil {
		t.Fatalf("failed to generate system id: %v", err)
	}
	eventID, err := uuid.NewV4()
	if err != nil {
		t.Fatalf("failed to generate event id: %v", err)
	}

	built := events.NewEvent().
		FromSystem(systemID).
		WithCategory("connection").
		WithAction("update").
		WithSeverity(events.Informational).
		Build()
	built.ID = eventID

	if _, err := persister.PersistSystemEvent(*built); err != nil {
		t.Fatalf("PersistSystemEvent returned error: %v", err)
	}
}

// TestRemoteFilterFileShortGitHubURLReturnsError verifies that RemoteFilterFile
// returns a descriptive error for short GitHub URLs instead of panicking with an
// out-of-bounds index access. Previously parsedPath[3] was accessed before the
// length guard, crashing the server on any URL shorter than 4 path segments.
func TestRemoteFilterFileShortGitHubURLReturnsError(t *testing.T) {
	cases := []struct {
		name        string
		url         string
		wantErrSnip string
	}{
		{
			name:        "host only",
			url:         "https://github.com",
			wantErrSnip: "malformed URL",
		},
		{
			name:        "owner only",
			url:         "https://github.com/owner",
			wantErrSnip: "malformed URL",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			provider := &DefaultLocalProvider{}
			_, err := provider.RemoteFilterFile(nil, tc.url, "", false, "")
			if err == nil {
				t.Errorf("expected error for URL %q, got nil", tc.url)
				return
			}
			if !strings.Contains(err.Error(), tc.wantErrSnip) {
				t.Errorf("error %q does not contain %q", err.Error(), tc.wantErrSnip)
			}
		})
	}
}

// TestRemotePatternFileShortGitHubURLReturnsError verifies equivalent safe
// behaviour in RemotePatternFile for the same class of short URLs.
func TestRemotePatternFileShortGitHubURLReturnsError(t *testing.T) {
	cases := []struct {
		name        string
		url         string
		wantErrSnip string
	}{
		{
			name:        "host only",
			url:         "https://github.com",
			wantErrSnip: "malformed URL",
		},
		{
			name:        "owner only",
			url:         "https://github.com/owner",
			wantErrSnip: "malformed URL",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			provider := &DefaultLocalProvider{}
			_, err := provider.RemotePatternFile(nil, tc.url, "", false)
			if err == nil {
				t.Errorf("expected error for URL %q, got nil", tc.url)
				return
			}
			if !strings.Contains(err.Error(), tc.wantErrSnip) {
				t.Errorf("error %q does not contain %q", err.Error(), tc.wantErrSnip)
			}
		})
	}
}

func TestDefaultLocalProviderRemoveExtension_RemovesMatchingNavigatorExtension(t *testing.T) {
	provider := &DefaultLocalProvider{}
	provider.Initialize()
	provider.Extensions.Navigator = NavigatorExtensions{
		{Title: "Kanvas"},
		{Title: "MeshMap Snapshot"},
	}

	if err := provider.RemoveExtension("navigator", "Kanvas"); err != nil {
		t.Fatalf("RemoveExtension returned error: %v", err)
	}

	if len(provider.Extensions.Navigator) != 1 {
		t.Fatalf("expected 1 navigator extension after removal, got %d", len(provider.Extensions.Navigator))
	}
	if provider.Extensions.Navigator[0].Title != "MeshMap Snapshot" {
		t.Fatalf("unexpected extension retained: %+v", provider.Extensions.Navigator[0])
	}
}

func TestDefaultLocalProviderRemoveExtension_ReturnsErrorForMissingExtension(t *testing.T) {
	provider := &DefaultLocalProvider{}
	provider.Initialize()
	provider.Extensions.Navigator = NavigatorExtensions{{Title: "MeshMap Snapshot"}}

	err := provider.RemoveExtension("navigator", "Kanvas")
	if err == nil {
		t.Fatal("expected error removing missing navigator extension, got nil")
	}
	if !strings.Contains(err.Error(), "not found") {
		t.Fatalf("expected not found error, got %v", err)
	}
}

func TestDefaultLocalProviderInstallExtension_RequiresPackageWhenAssetsMissing(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	// Exercise the real download path (not skipped) so the missing package URL
	// is surfaced as an error. viper is the source of truth for this flag;
	// capture and restore its original value to avoid leaking state to other tests.
	origSkip := viper.Get(SKIP_DOWNLOAD_EXTENSIONS_ENV)
	defer viper.Set(SKIP_DOWNLOAD_EXTENSIONS_ENV, origSkip)
	viper.Set(SKIP_DOWNLOAD_EXTENSIONS_ENV, false)

	provider := &DefaultLocalProvider{}
	provider.Initialize()
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}
	provider.Log = log

	err = provider.InstallExtension("navigator", "", map[string]interface{}{
		"title":     "Kanvas",
		"component": "/provider/navigator/meshmap/index.js",
		"href": map[string]interface{}{
			"uri": "/meshmap",
		},
	})
	if err == nil {
		t.Fatal("expected install to fail when extension assets are missing and no package URL is provided")
	}
	if !strings.Contains(err.Error(), "package URL is required") {
		t.Fatalf("expected missing package URL error, got %v", err)
	}
	if len(provider.Extensions.Navigator) != 0 {
		t.Fatalf("install should not mutate navigator extensions on failure, got %+v", provider.Extensions.Navigator)
	}
}

func TestDefaultLocalProviderInstallExtension_ReplacesMatchingNavigatorExtension(t *testing.T) {
	// viper, not the OS environment, is the source of truth for this flag, and
	// the test binary never calls viper.AutomaticEnv(); set it via viper so the
	// package download is deterministically skipped without network access.
	// Capture and restore the original value to avoid leaking state to other tests.
	origSkip := viper.Get(SKIP_DOWNLOAD_EXTENSIONS_ENV)
	defer viper.Set(SKIP_DOWNLOAD_EXTENSIONS_ENV, origSkip)
	viper.Set(SKIP_DOWNLOAD_EXTENSIONS_ENV, true)

	provider := &DefaultLocalProvider{}
	provider.Initialize()
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}
	provider.Log = log
	provider.Extensions.Navigator = NavigatorExtensions{
		{Title: "Kanvas", Component: "/provider/navigator/meshmap/index.js?packageVersion=old"},
	}

	err = provider.InstallExtension("navigator", "", map[string]interface{}{
		"title":     "Kanvas",
		"component": "/provider/navigator/meshmap/index.js?packageVersion=new",
		"href": map[string]interface{}{
			"uri": "/meshmap",
		},
	})
	if err != nil {
		t.Fatalf("InstallExtension returned error: %v", err)
	}

	if len(provider.Extensions.Navigator) != 1 {
		t.Fatalf("expected navigator extension to be replaced in place, got %d entries", len(provider.Extensions.Navigator))
	}
	if provider.Extensions.Navigator[0].Component != "/provider/navigator/meshmap/index.js?packageVersion=new" {
		t.Fatalf("expected replacement component to be stored, got %q", provider.Extensions.Navigator[0].Component)
	}
}

func TestDefaultLocalProviderSaveK8sContextNilMesheryInstanceID(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("failed to inspect sqlite handle: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)

	if err := db.AutoMigrate(&connections.Connection{}, &Credential{}, &K8sContext{}); err != nil {
		t.Fatalf("failed to migrate k8s context tables: %v", err)
	}

	dbHandler := &database.Handler{DB: db}
	provider := &DefaultLocalProvider{
		GenericPersister:           dbHandler,
		ConnectionPersister:        &ConnectionPersister{DB: dbHandler},
		MesheryK8sContextPersister: &MesheryK8sContextPersister{DB: dbHandler},
	}

	k8sCtx := K8sContext{
		ID:      "ctx-1",
		Name:    "unreachable-without-instance-id",
		Server:  "https://127.0.0.1:6443",
		Cluster: map[string]interface{}{"server": "https://127.0.0.1:6443"},
		Auth:    map[string]interface{}{"token": "tok"},
	}

	conn, err := provider.SaveK8sContext("", k8sCtx, nil)
	if err != nil {
		t.Fatalf("SaveK8sContext failed with nil MesheryInstanceID: %v", err)
	}
	if conn.ID == uuid.Nil {
		t.Fatal("expected persisted connection to receive a non-nil UUID")
	}
	if got, _ := conn.Metadata["mesheryInstanceId"].(string); got != "" {
		t.Fatalf("expected empty mesheryInstanceId metadata for nil MesheryInstanceID, got %q", got)
	}
	if got, _ := conn.Metadata["kubernetesServerId"].(string); got != "" {
		t.Fatalf("expected empty kubernetesServerId metadata for nil KubernetesServerID, got %q", got)
	}
}

func newTestLocalProviderWithCapabilitiesDB(t *testing.T) (*DefaultLocalProvider, *database.Handler) {
	t.Helper()

	db, err := database.New(database.Options{
		Engine:   database.SQLITE,
		Filename: filepath.Join(t.TempDir(), "capabilities.db"),
	})
	if err != nil {
		t.Fatalf("open sqlite db: %v", err)
	}
	t.Cleanup(func() {
		if sqlDB, err := db.DB.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	if err := db.Exec("PRAGMA journal_mode=WAL; PRAGMA busy_timeout=5000;").Error; err != nil {
		t.Fatalf("configure sqlite pragmas: %v", err)
	}
	if err := db.AutoMigrate(&UserCapabilities{}); err != nil {
		t.Fatalf("migrate UserCapabilities: %v", err)
	}

	provider := &DefaultLocalProvider{
		UserCapabilitiesPersister: &UserCapabilitiesPersister{DB: &db},
	}
	provider.Initialize()
	return provider, &db
}

func accountTitles(exts AccountExtensions) []string {
	titles := make([]string, len(exts))
	for i, ext := range exts {
		titles[i] = ext.Title
	}
	sort.Strings(titles)
	return titles
}

func TestDefaultLocalProvider_ConcurrentInstallRemoveAndPersist_NoRaceAndSynced(t *testing.T) {
	provider, _ := newTestLocalProviderWithCapabilitiesDB(t)
	userID := uuid.Must(uuid.NewV4()).String()

	const count = 8
	for i := 0; i < count; i++ {
		if err := provider.InstallExtension("account", "", map[string]interface{}{
			"title": fmt.Sprintf("old-%d", i),
		}); err != nil {
			t.Fatalf("seed old-%d: %v", i, err)
		}
	}
	if err := provider.PersistCapabilitiesForUser(userID); err != nil {
		t.Fatalf("seed PersistCapabilitiesForUser: %v", err)
	}

	start := make(chan struct{})
	var wg sync.WaitGroup
	errs := make(chan error, count*2)

	for i := 0; i < count; i++ {
		wg.Add(2)
		go func(idx int) {
			defer wg.Done()
			<-start
			if err := provider.InstallExtension("account", "", map[string]interface{}{
				"title": fmt.Sprintf("new-%d", idx),
			}); err != nil {
				errs <- fmt.Errorf("install new-%d: %w", idx, err)
				return
			}
			if err := provider.PersistCapabilitiesForUser(userID); err != nil {
				errs <- fmt.Errorf("persist after install new-%d: %w", idx, err)
			}
		}(i)

		go func(idx int) {
			defer wg.Done()
			<-start
			if err := provider.RemoveExtension("account", fmt.Sprintf("old-%d", idx)); err != nil {
				errs <- fmt.Errorf("remove old-%d: %w", idx, err)
				return
			}
			if err := provider.PersistCapabilitiesForUser(userID); err != nil {
				errs <- fmt.Errorf("persist after remove old-%d: %w", idx, err)
			}
		}(i)
	}

	close(start)
	wg.Wait()
	close(errs)

	for err := range errs {
		t.Fatalf("concurrent operation failed: %v", err)
	}

	want := []string{"new-0", "new-1", "new-2", "new-3", "new-4", "new-5", "new-6", "new-7"}
	inMem := accountTitles(provider.GetProviderProperties().Extensions.Account)
	if strings.Join(inMem, ",") != strings.Join(want, ",") {
		t.Fatalf("in-memory account extensions = %v, want %v", inMem, want)
	}

	persisted, err := provider.ReadCapabilitiesForUser(userID)
	if err != nil {
		t.Fatalf("ReadCapabilitiesForUser: %v", err)
	}
	got := accountTitles(persisted.Extensions.Account)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("persisted account extensions = %v, want %v", got, want)
	}
}

func TestDefaultLocalProvider_PersistCapabilitiesForUser_ReconcilesOverlappingWrite(t *testing.T) {
	provider, db := newTestLocalProviderWithCapabilitiesDB(t)
	userID := uuid.Must(uuid.NewV4()).String()

	firstWriteStarted := make(chan struct{})
	releaseFirstWrite := make(chan struct{})
	var writes atomic.Int32

	if err := db.Callback().Create().Before("gorm:create").Register("test:hold_first_cap_write", func(tx *gorm.DB) {
		if tx.Statement != nil && tx.Statement.Table == "user_capabilities" {
			if writes.Add(1) == 1 {
				close(firstWriteStarted)
				<-releaseFirstWrite
			}
		}
	}); err != nil {
		t.Fatalf("register gorm callback: %v", err)
	}

	if err := provider.InstallExtension("account", "", map[string]interface{}{"title": "first"}); err != nil {
		t.Fatalf("install first: %v", err)
	}

	firstDone := make(chan error, 1)
	go func() {
		firstDone <- provider.PersistCapabilitiesForUser(userID)
	}()

	<-firstWriteStarted

	// Second install must complete without deadlocking even while the first DB write is held.
	if err := provider.InstallExtension("account", "", map[string]interface{}{"title": "second"}); err != nil {
		close(releaseFirstWrite)
		t.Fatalf("install second: %v", err)
	}
	if err := provider.PersistCapabilitiesForUser(userID); err != nil {
		close(releaseFirstWrite)
		t.Fatalf("persist second: %v", err)
	}

	close(releaseFirstWrite)
	if err := <-firstDone; err != nil {
		t.Fatalf("persist first failed: %v", err)
	}

	persisted, err := provider.ReadCapabilitiesForUser(userID)
	if err != nil {
		t.Fatalf("ReadCapabilitiesForUser: %v", err)
	}
	got := accountTitles(persisted.Extensions.Account)
	want := []string{"first", "second"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("persisted account extensions = %v, want %v (provider has %d)", got, want, len(provider.GetProviderProperties().Extensions.Account))
	}
}

func TestDefaultLocalProvider_PersistAndWriteCapabilities_NilSafety(t *testing.T) {
	var nilLP *DefaultLocalProvider
	if err := nilLP.PersistCapabilitiesForUser("user-1"); err != ErrDBConnection {
		t.Fatalf("nil receiver PersistCapabilitiesForUser got %v, want ErrDBConnection", err)
	}
	if err := nilLP.WriteCapabilitiesForUser("user-1", &ProviderProperties{}); err != ErrDBConnection {
		t.Fatalf("nil receiver WriteCapabilitiesForUser got %v, want ErrDBConnection", err)
	}

	lp := &DefaultLocalProvider{}
	if err := lp.WriteCapabilitiesForUser("user-1", nil); err != ErrNilConfigData {
		t.Fatalf("nil data WriteCapabilitiesForUser got %v, want ErrNilConfigData", err)
	}
	if err := lp.PersistCapabilitiesForUser("user-1"); err != ErrDBConnection {
		t.Fatalf("nil persister PersistCapabilitiesForUser got %v, want ErrDBConnection", err)
	}
}

func TestDefaultLocalProvider_GetProviderProperties_DeepCopiesNestedExtensions(t *testing.T) {
	linkTrue := true
	showTrue := true
	betaFalse := false
	extTrue := true

	lp := &DefaultLocalProvider{}
	lp.SetProviderProperties(ProviderProperties{
		Extensions: Extensions{
			Navigator: NavigatorExtensions{
				{
					Title:  "ParentNav",
					Link:   &linkTrue,
					Show:   &showTrue,
					IsBeta: &betaFalse,
					Href:   Href{URI: "/parent", External: &extTrue},
					Children: NavigatorExtensions{
						{Title: "ChildNav", Show: &showTrue},
					},
				},
			},
			Account: AccountExtensions{
				{
					Title: "ParentAcc",
					Link:  &linkTrue,
					Show:  &showTrue,
					Href:  Href{URI: "/acc", External: &extTrue},
					Children: AccountExtensions{
						{Title: "ChildAcc", Link: &linkTrue},
					},
				},
			},
		},
	})

	cloned := lp.GetProviderProperties()
	*cloned.Extensions.Navigator[0].Link = false
	*cloned.Extensions.Navigator[0].IsBeta = true
	*cloned.Extensions.Navigator[0].Href.External = false
	cloned.Extensions.Navigator[0].Children[0].Title = "MutatedChildNav"
	*cloned.Extensions.Navigator[0].Children[0].Show = false

	*cloned.Extensions.Account[0].Show = false
	cloned.Extensions.Account[0].Children[0].Title = "MutatedChildAcc"
	*cloned.Extensions.Account[0].Children[0].Link = false

	original := lp.GetProviderProperties()
	if !*original.Extensions.Navigator[0].Link || *original.Extensions.Navigator[0].IsBeta || !*original.Extensions.Navigator[0].Href.External {
		t.Fatal("mutating cloned navigator pointers affected provider state")
	}
	if original.Extensions.Navigator[0].Children[0].Title != "ChildNav" || !*original.Extensions.Navigator[0].Children[0].Show {
		t.Fatal("mutating cloned navigator Children affected provider state")
	}
	if !*original.Extensions.Account[0].Show || original.Extensions.Account[0].Children[0].Title != "ChildAcc" || !*original.Extensions.Account[0].Children[0].Link {
		t.Fatal("mutating cloned account Children/pointers affected provider state")
	}
}
