package models

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshkit/database"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/events"
	"github.com/meshery/schemas/models/core"
	"github.com/meshery/schemas/models/v1beta2/organization"
	"github.com/sirupsen/logrus"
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

func newTestProviderWithEventDB(t *testing.T) (*DefaultLocalProvider, *gorm.DB) {
	t.Helper()

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	if err := db.AutoMigrate(&events.Event{}); err != nil {
		t.Fatalf("failed to migrate event schema: %v", err)
	}

	return &DefaultLocalProvider{
		EventsPersister: &EventsPersister{DB: &database.Handler{DB: db}},
	}, db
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

func TestMarkAllEventsReadUpdatesOnlyAuthenticatedUsersUnreadEvents(t *testing.T) {
	provider, db := newTestProviderWithEventDB(t)
	userID := uuid.Must(uuid.NewV4())
	otherUserID := uuid.Must(uuid.NewV4())

	testEvents := []events.Event{
		{ID: uuid.Must(uuid.NewV4()), Owner: &userID, Status: events.Unread},
		{ID: uuid.Must(uuid.NewV4()), Owner: &userID, Status: events.Read},
		{ID: uuid.Must(uuid.NewV4()), Owner: &otherUserID, Status: events.Unread},
		{ID: uuid.Must(uuid.NewV4()), Owner: nil, Status: events.Unread},
	}
	if err := db.Create(&testEvents).Error; err != nil {
		t.Fatalf("failed to seed events: %v", err)
	}

	if err := provider.MarkAllEventsRead(context.Background(), "test-token", userID); err != nil {
		t.Fatalf("MarkAllEventsRead returned error: %v", err)
	}

	wantStatuses := []events.EventStatus{events.Read, events.Read, events.Unread, events.Unread}
	for i, testEvent := range testEvents {
		var stored events.Event
		if err := db.First(&stored, "id = ?", testEvent.ID).Error; err != nil {
			t.Fatalf("failed to load event %s: %v", testEvent.ID, err)
		}
		if stored.Status != wantStatuses[i] {
			t.Errorf("event %s status = %q, want %q", testEvent.ID, stored.Status, wantStatuses[i])
		}
	}
}

func TestMarkAllEventsReadRejectsMissingEventsPersister(t *testing.T) {
	tests := []struct {
		name     string
		provider *DefaultLocalProvider
	}{
		{
			name:     "nil events persister",
			provider: &DefaultLocalProvider{},
		},
		{
			name: "nil events database",
			provider: &DefaultLocalProvider{
				EventsPersister: &EventsPersister{},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.provider.MarkAllEventsRead(context.Background(), "test-token", uuid.Nil)
			if !errors.Is(err, ErrDBConnection) {
				t.Fatalf("MarkAllEventsRead error = %v, want ErrDBConnection", err)
			}
		})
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

func TestDefaultLocalProviderSaveK8sContextFailsWhenPersisterIsNil(t *testing.T) {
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
		GenericPersister:    dbHandler,
		ConnectionPersister: &ConnectionPersister{DB: dbHandler},
	}
	k8sCtx := K8sContext{
		ID:      "ctx-nil-persister",
		Name:    "nil-persister",
		Server:  "https://127.0.0.1:6443",
		Cluster: map[string]interface{}{"server": "https://127.0.0.1:6443"},
		Auth:    map[string]interface{}{"token": "tok"},
	}

	expectedID, err := K8sContextGenerateID(k8sCtx)
	if err != nil {
		t.Fatalf("failed to derive expected connection id: %v", err)
	}
	conn, err := provider.SaveK8sContext("", k8sCtx, nil)
	if !errors.Is(err, ErrDBConnection) {
		t.Fatalf("expected ErrDBConnection for nil context persister, got %v", err)
	}
	if conn.ID != uuid.FromStringOrNil(expectedID) {
		t.Fatalf("expected saved connection id %s alongside the error, got %s", expectedID, conn.ID)
	}
}

func TestDefaultLocalProviderSaveK8sContextFailsWhenContextPersistFails(t *testing.T) {
	// Main DB for connections table stays healthy; the k8s_contexts persister
	// is pointed at a pre-closed DB so SaveMesheryK8sContext fails. The fix
	// must surface that error rather than returning the saved connection as if
	// the context row had been written.
	mainDB, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open main in-memory database: %v", err)
	}
	mainSQL, err := mainDB.DB()
	if err != nil {
		t.Fatalf("failed to inspect main sqlite handle: %v", err)
	}
	mainSQL.SetMaxOpenConns(1)
	if err := mainDB.AutoMigrate(&connections.Connection{}, &Credential{}, &K8sContext{}); err != nil {
		t.Fatalf("failed to migrate tables on main DB: %v", err)
	}

	brokenDB, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open broken in-memory database: %v", err)
	}
	if err := brokenDB.AutoMigrate(&K8sContext{}); err != nil {
		t.Fatalf("failed to migrate K8sContext on broken DB: %v", err)
	}
	brokenSQL, err := brokenDB.DB()
	if err != nil {
		t.Fatalf("failed to inspect broken sqlite handle: %v", err)
	}
	if err := brokenSQL.Close(); err != nil {
		t.Fatalf("failed to close broken sqlite handle: %v", err)
	}

	mainHandler := &database.Handler{DB: mainDB}
	brokenHandler := &database.Handler{DB: brokenDB}
	provider := &DefaultLocalProvider{
		GenericPersister:           mainHandler,
		ConnectionPersister:        &ConnectionPersister{DB: mainHandler},
		MesheryK8sContextPersister: &MesheryK8sContextPersister{DB: brokenHandler},
	}

	k8sCtx := K8sContext{
		ID:      "ctx-persist-fail",
		Name:    "persist-fail",
		Server:  "https://127.0.0.1:6443",
		Cluster: map[string]interface{}{"server": "https://127.0.0.1:6443"},
		Auth:    map[string]interface{}{"token": "tok"},
	}

	expectedID, derr := K8sContextGenerateID(k8sCtx)
	if derr != nil {
		t.Fatalf("failed to derive expected connection id: %v", derr)
	}
	expectedUUID := uuid.FromStringOrNil(expectedID)

	conn, err := provider.SaveK8sContext("", k8sCtx, nil)
	if err == nil {
		t.Fatalf("expected SaveK8sContext to fail when k8s_contexts persist fails, got nil error (conn=%+v)", conn)
	}
	// The connections row is already committed by SaveConnection before this
	// path fails, so SaveK8sContext returns the orphaned connection alongside
	// the error. Callers rely on that row being surfaced so they can log or
	// reconcile it; a zero-value Connection would leave them no handle.
	if conn.ID != expectedUUID {
		t.Fatalf("expected orphaned connection id %s on persist failure, got %s", expectedUUID, conn.ID)
	}
	// The returned error must identify the connection and be identifiable by
	// its MeshKit code (ErrPersistK8sContextCode) so callers can route it via
	// errors.As on *meshkiterrors.Error / errors.Is on the code. The raw DB
	// diagnostic is kept out of the error text so the handler's per-context
	// JSON outcome does not leak storage internals to the uploading user; the
	// underlying failure is logged server-side in SaveK8sContext itself.
	if !strings.Contains(err.Error(), expectedUUID.String()) {
		t.Fatalf("expected error to mention connection id %s, got %q", expectedUUID, err.Error())
	}
	var mkErr *meshkiterrors.Error
	if !errors.As(err, &mkErr) {
		t.Fatalf("expected error to be identifiable as *meshkiterrors.Error, got %T: %v", err, err)
	}
	if code := mkErr.Code; code != ErrPersistK8sContextCode {
		t.Fatalf("expected MeshKit error code %s, got %s", ErrPersistK8sContextCode, code)
	}
	// Confirm the orphaned row is actually in the main DB: this is the state
	// the retry-heals contract rebuilds from.
	var stored connections.Connection
	if ferr := mainDB.First(&stored, "id = ?", expectedUUID).Error; ferr != nil {
		t.Fatalf("expected orphaned connection row in main DB, got %v", ferr)
	}
}

func TestDefaultLocalProviderSaveK8sContextIdempotentOnAlreadyPersisted(t *testing.T) {
	// A second SaveK8sContext for the same context ID returns ErrContextAlreadyPersisted
	// from the persister, which must stay idempotent-safe: SaveK8sContext should
	// still return the connection without surfacing an error.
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
		ID:      "ctx-idempotent",
		Name:    "idempotent",
		Server:  "https://127.0.0.1:6443",
		Cluster: map[string]interface{}{"server": "https://127.0.0.1:6443"},
		Auth:    map[string]interface{}{"token": "tok"},
	}

	if _, err := provider.SaveK8sContext("", k8sCtx, nil); err != nil {
		t.Fatalf("first SaveK8sContext failed: %v", err)
	}
	conn, err := provider.SaveK8sContext("", k8sCtx, nil)
	if err != nil {
		t.Fatalf("second SaveK8sContext must be idempotent on ErrContextAlreadyPersisted, got %v", err)
	}
	if conn.ID == uuid.Nil {
		t.Fatal("expected non-nil connection on idempotent save")
	}
}

func TestDefaultLocalProviderSaveK8sContextBackfillsServerIDOnReimport(t *testing.T) {
	// First import happens while the cluster is unreachable, so KubernetesServerID
	// is empty on the stored connection. A later re-import (same context ID) now
	// carries a resolved KubernetesServerID. Because SaveMesheryK8sContext hits
	// ErrContextAlreadyPersisted on the re-save (row already exists), the local
	// provider must still run ReconcileK8sContextServerID so the connection's
	// metadata picks up the real server ID; otherwise MeshSync data ingested
	// under that server ID would never correlate with this connection.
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
		ID:      "ctx-backfill",
		Name:    "backfill",
		Server:  "https://127.0.0.1:6443",
		Cluster: map[string]interface{}{"server": "https://127.0.0.1:6443"},
		Auth:    map[string]interface{}{"token": "tok"},
	}

	first, err := provider.SaveK8sContext("", k8sCtx, nil)
	if err != nil {
		t.Fatalf("first SaveK8sContext failed: %v", err)
	}
	if got, _ := first.Metadata["kubernetesServerId"].(string); got != "" {
		t.Fatalf("expected empty kubernetesServerId on first save, got %q", got)
	}

	serverUUID, err := uuid.NewV4()
	if err != nil {
		t.Fatalf("failed to allocate server uuid: %v", err)
	}
	coreServerUUID := core.Uuid(serverUUID)
	k8sCtx.KubernetesServerID = &coreServerUUID
	k8sCtx.ConnectionID = first.ID.String()

	if _, err := provider.SaveK8sContext("", k8sCtx, nil); err != nil {
		t.Fatalf("re-import SaveK8sContext must swallow ErrContextAlreadyPersisted and reconcile, got %v", err)
	}

	reloaded, _, err := provider.GetConnectionByID("", first.ID)
	if err != nil {
		t.Fatalf("GetConnectionByID failed: %v", err)
	}
	if reloaded == nil {
		t.Fatal("expected a reloaded connection after re-import")
	}
	if got, _ := reloaded.Metadata["kubernetesServerId"].(string); got != serverUUID.String() {
		t.Fatalf("expected kubernetesServerId to be backfilled to %s, got %q", serverUUID.String(), got)
	}
}

func TestDefaultLocalProviderSaveK8sContextRetryHealsAfterPersistRecovers(t *testing.T) {
	// A broken persister leaves an orphaned connections row but no k8s_contexts
	// row. A retry with a healthy persister (pointed at the same main DB) must
	// reuse the existing connection (ConnectionPersister.SaveConnection returns
	// the existing row for a duplicate deterministic ID) and finally write the
	// context row, rather than creating a second connection or leaving the
	// orphan unresolved. This is the contract SaveK8sContext documents when it
	// returns the connection alongside the error on persist failure.
	mainDB, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open main in-memory database: %v", err)
	}
	mainSQL, err := mainDB.DB()
	if err != nil {
		t.Fatalf("failed to inspect main sqlite handle: %v", err)
	}
	mainSQL.SetMaxOpenConns(1)
	if err := mainDB.AutoMigrate(&connections.Connection{}, &Credential{}, &K8sContext{}); err != nil {
		t.Fatalf("failed to migrate tables on main DB: %v", err)
	}
	mainHandler := &database.Handler{DB: mainDB}

	brokenDB, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open broken in-memory database: %v", err)
	}
	if err := brokenDB.AutoMigrate(&K8sContext{}); err != nil {
		t.Fatalf("failed to migrate K8sContext on broken DB: %v", err)
	}
	brokenSQL, err := brokenDB.DB()
	if err != nil {
		t.Fatalf("failed to inspect broken sqlite handle: %v", err)
	}
	if err := brokenSQL.Close(); err != nil {
		t.Fatalf("failed to close broken sqlite handle: %v", err)
	}
	brokenHandler := &database.Handler{DB: brokenDB}

	provider := &DefaultLocalProvider{
		GenericPersister:           mainHandler,
		ConnectionPersister:        &ConnectionPersister{DB: mainHandler},
		MesheryK8sContextPersister: &MesheryK8sContextPersister{DB: brokenHandler},
	}

	k8sCtx := K8sContext{
		ID:      "ctx-retry-heals",
		Name:    "retry-heals",
		Server:  "https://127.0.0.1:6443",
		Cluster: map[string]interface{}{"server": "https://127.0.0.1:6443"},
		Auth:    map[string]interface{}{"token": "tok"},
	}

	expectedID, derr := K8sContextGenerateID(k8sCtx)
	if derr != nil {
		t.Fatalf("failed to derive expected connection id: %v", derr)
	}
	expectedUUID := uuid.FromStringOrNil(expectedID)

	// First import: persister broken, must fail and leave an orphaned connection.
	orphan, err := provider.SaveK8sContext("", k8sCtx, nil)
	if err == nil {
		t.Fatalf("expected first SaveK8sContext to fail, got nil error (conn=%+v)", orphan)
	}
	if orphan.ID != expectedUUID {
		t.Fatalf("expected orphaned connection id %s, got %s", expectedUUID, orphan.ID)
	}
	// No k8s_contexts row yet.
	var ctxCountBefore int64
	if cerr := mainDB.Model(&K8sContext{}).Where("id = ?", k8sCtx.ID).Count(&ctxCountBefore).Error; cerr != nil {
		t.Fatalf("failed to count k8s_contexts rows before retry: %v", cerr)
	}
	if ctxCountBefore != 0 {
		t.Fatalf("expected 0 k8s_contexts rows after broken-persister save, got %d", ctxCountBefore)
	}

	// Swap in a healthy persister pointed at the main DB and retry.
	provider.MesheryK8sContextPersister = &MesheryK8sContextPersister{DB: mainHandler}

	healed, err := provider.SaveK8sContext("", k8sCtx, nil)
	if err != nil {
		t.Fatalf("expected second SaveK8sContext to heal, got error: %v", err)
	}
	if healed.ID != expectedUUID {
		t.Fatalf("expected healed connection to reuse id %s, got %s", expectedUUID, healed.ID)
	}

	// Total row counts, without a primary-ID filter, so a regression that
	// inserted an extra connection under another ID (or a duplicate context
	// row linked elsewhere) would fail the test. The retry must land exactly
	// one connection and exactly one k8s_contexts row.
	var connCount int64
	if cerr := mainDB.Model(&connections.Connection{}).Count(&connCount).Error; cerr != nil {
		t.Fatalf("failed to count connections rows after retry: %v", cerr)
	}
	if connCount != 1 {
		t.Fatalf("expected exactly 1 connection row after heal, got %d", connCount)
	}
	var ctxCountAfter int64
	if cerr := mainDB.Model(&K8sContext{}).Count(&ctxCountAfter).Error; cerr != nil {
		t.Fatalf("failed to count k8s_contexts rows after retry: %v", cerr)
	}
	if ctxCountAfter != 1 {
		t.Fatalf("expected exactly 1 k8s_contexts row after heal, got %d", ctxCountAfter)
	}
	// The single k8s_contexts row must point at the single connection; a
	// regression that stored a different ConnectionID on the context row
	// would not have been caught by the counts above.
	var storedCtx K8sContext
	if cerr := mainDB.First(&storedCtx, "id = ?", k8sCtx.ID).Error; cerr != nil {
		t.Fatalf("failed to load k8s_contexts row after retry: %v", cerr)
	}
	if storedCtx.ConnectionID != expectedUUID.String() {
		t.Fatalf("expected k8s_contexts.connection_id %s, got %s", expectedUUID.String(), storedCtx.ConnectionID)
	}
}

func TestSeedContentSeedsDefaultOrganizationOnCatalogFailures(t *testing.T) {
	tests := []struct {
		name           string
		migratePattern bool
	}{
		{
			name:           "missing catalog directory",
			migratePattern: true,
		},
		{
			name:           "failing pattern cleanup",
			migratePattern: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Chdir(t.TempDir())

			db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
			if err != nil {
				t.Fatalf("failed to open in-memory database: %v", err)
			}
			sqlDB, err := db.DB()
			if err != nil {
				t.Fatalf("failed to get underlying sql.DB: %v", err)
			}
			sqlDB.SetMaxOpenConns(1)
			t.Cleanup(func() {
				_ = sqlDB.Close()
			})
			if err := db.AutoMigrate(&organization.Organization{}); err != nil {
				t.Fatalf("failed to migrate organization schema: %v", err)
			}
			if tc.migratePattern {
				if err := db.AutoMigrate(&MesheryPattern{}); err != nil {
					t.Fatalf("failed to migrate pattern schema: %v", err)
				}
			}

			log, err := logger.New("test", logger.Options{})
			if err != nil {
				t.Fatalf("failed to create logger: %v", err)
			}

			dbHandler := &database.Handler{DB: db}
			provider := &DefaultLocalProvider{
				MesheryPatternPersister: &MesheryPatternPersister{DB: dbHandler},
				OrganizationPersister:   &OrganizationPersister{DB: dbHandler},
			}

			provider.SeedContent(log)
			// A repeat start against the same broken catalog must not
			// create a second default organization.
			provider.SeedContent(log)

			count, err := provider.OrganizationPersister.GetOrganizationsCount()
			if err != nil {
				t.Fatalf("failed to count organizations: %v", err)
			}
			if count != 1 {
				t.Fatalf("expected default organization to be seeded, got count=%d", count)
			}

			var org organization.Organization
			if err := db.First(&org).Error; err != nil {
				t.Fatalf("failed to load seeded organization: %v", err)
			}
			if org.Name != "My Org" {
				t.Fatalf("got organization name=%q, want %q", org.Name, "My Org")
			}
		})
	}
}

func newK8sContextTestDB(t *testing.T, total int) *gorm.DB {
	t.Helper()

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	// Each pooled connection to ":memory:" gets its own empty database.
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("failed to access underlying sql.DB: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(&K8sContext{}, &connections.Connection{}); err != nil {
		t.Fatalf("failed to migrate schemas: %v", err)
	}

	for i := 0; i < total; i++ {
		connID, err := uuid.NewV4()
		if err != nil {
			t.Fatalf("failed to generate connection uuid: %v", err)
		}
		conn := connections.Connection{
			ID:     connID,
			Name:   fmt.Sprintf("conn-%d", i),
			Kind:   "kubernetes",
			Status: connections.CONNECTED,
		}
		if err := db.Create(&conn).Error; err != nil {
			t.Fatalf("failed to seed connection %d: %v", i, err)
		}
		ctx := K8sContext{
			ID:           fmt.Sprintf("ctx-%d", i),
			Name:         fmt.Sprintf("ctx-%d", i),
			ConnectionID: connID.String(),
		}
		if err := db.Create(&ctx).Error; err != nil {
			t.Fatalf("failed to seed k8s context %d: %v", i, err)
		}
	}
	return db
}

func TestLoadAllK8sContext_Pagination(t *testing.T) {
	tests := []struct {
		name        string
		total       int
		wantQueries int
	}{
		{
			name:        "zero contexts fetches one page",
			total:       0,
			wantQueries: 1,
		},
		{
			name:        "single context fetches one page",
			total:       1,
			wantQueries: 1,
		},
		{
			name:        "exact page size fetches one page",
			total:       loadAllK8sContextPageSize,
			wantQueries: 1,
		},
		{
			name:        "one past page size fetches two pages",
			total:       loadAllK8sContextPageSize + 1,
			wantQueries: 2,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			db := newK8sContextTestDB(t, tc.total)

			var findQueries int
			if err := db.Callback().Query().After("gorm:query").Register("count_k8s_context_finds", func(tx *gorm.DB) {
				if tx.Statement != nil && tx.Statement.Table == "k8s_contexts" {
					// Count only the paginated Find queries, not the Count("*") query.
					if _, isPtrSlice := tx.Statement.Dest.(*[]*K8sContext); isPtrSlice {
						findQueries++
					}
				}
			}); err != nil {
				t.Fatalf("failed to register query callback: %v", err)
			}

			provider := &DefaultLocalProvider{
				MesheryK8sContextPersister: &MesheryK8sContextPersister{
					DB: &database.Handler{DB: db},
				},
			}

			got, err := provider.LoadAllK8sContext("")
			if err != nil {
				t.Fatalf("LoadAllK8sContext failed: %v", err)
			}
			if len(got) != tc.total {
				t.Fatalf("got %d contexts, want %d", len(got), tc.total)
			}
			seen := make(map[string]bool, len(got))
			for _, ctx := range got {
				if seen[ctx.ID] {
					t.Fatalf("duplicate context %q in results", ctx.ID)
				}
				seen[ctx.ID] = true
			}
			if findQueries != tc.wantQueries {
				t.Fatalf("executed %d paginated Find queries, want %d", findQueries, tc.wantQueries)
			}
		})
	}
}

func TestLoadAllK8sContext_EmptyPageGuard(t *testing.T) {
	tests := []struct {
		name           string
		initialTotal   int
		triggerOnCount int
		wantLoaded     int
		wantQueries    int
		wantWarnSubstr string
	}{
		{
			name:           "warns and stops when concurrent disconnect empties page 0 with higher total",
			initialTotal:   loadAllK8sContextPageSize + 5,
			triggerOnCount: 1,
			wantLoaded:     0,
			wantQueries:    1,
			wantWarnSubstr: fmt.Sprintf("LoadAllK8sContext stopped early on empty page 0 (loaded 0 of %d)", loadAllK8sContextPageSize+5),
		},
		{
			name:           "warns and stops when concurrent disconnect empties page 1 with higher total",
			initialTotal:   2*loadAllK8sContextPageSize + 5,
			triggerOnCount: 2,
			wantLoaded:     loadAllK8sContextPageSize,
			wantQueries:    2,
			wantWarnSubstr: fmt.Sprintf("LoadAllK8sContext stopped early on empty page 1 (loaded %d of %d)", loadAllK8sContextPageSize, 2*loadAllK8sContextPageSize+5),
		},
		{
			name:           "stops silently when shrinkage happens before page 1 count",
			initialTotal:   loadAllK8sContextPageSize + 1,
			triggerOnCount: 2,
			wantLoaded:     loadAllK8sContextPageSize,
			wantQueries:    2,
			wantWarnSubstr: "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			db := newK8sContextTestDB(t, tc.initialTotal)

			var countQueries int
			var findQueries int
			if err := db.Callback().Query().After("gorm:query").Register("simulate_concurrent_disconnect", func(tx *gorm.DB) {
				if tx.Statement == nil || tx.Statement.Table != "k8s_contexts" {
					return
				}
				if _, isPtrSlice := tx.Statement.Dest.(*[]*K8sContext); isPtrSlice {
					findQueries++
					return
				}
				if _, isCount := tx.Statement.Dest.(*int64); isCount {
					countQueries++
					if countQueries == tc.triggerOnCount {
						// Disconnect all remaining rows after Count (or before Find) so the Find query sees 0 rows.
						if err := db.Session(&gorm.Session{NewDB: true}).
							Model(&connections.Connection{}).
							Where("kind = ?", "kubernetes").
							Update("status", connections.DISCONNECTED).Error; err != nil {
							t.Errorf("failed to disconnect contexts: %v", err)
						}
					}
				}
			}); err != nil {
				t.Fatalf("failed to register query callback: %v", err)
			}

			var logBuf bytes.Buffer
			log, err := logger.New("test", logger.Options{
				Output:      &logBuf,
				ErrorOutput: &logBuf,
				LogLevel:    int(logrus.WarnLevel),
			})
			if err != nil {
				t.Fatalf("failed to initialize logger: %v", err)
			}

			provider := &DefaultLocalProvider{
				Log: log,
				MesheryK8sContextPersister: &MesheryK8sContextPersister{
					DB: &database.Handler{DB: db},
				},
			}

			got, err := provider.LoadAllK8sContext("")
			if err != nil {
				t.Fatalf("LoadAllK8sContext failed: %v", err)
			}
			if len(got) != tc.wantLoaded {
				t.Fatalf("got %d contexts, want %d", len(got), tc.wantLoaded)
			}
			if findQueries != tc.wantQueries {
				t.Fatalf("executed %d paginated Find queries, want %d", findQueries, tc.wantQueries)
			}

			logs := logBuf.String()
			if tc.wantWarnSubstr == "" {
				if strings.Contains(logs, "LoadAllK8sContext stopped early") {
					t.Fatalf("expected no early-stop warning, got logs: %s", logs)
				}
			} else if !strings.Contains(logs, tc.wantWarnSubstr) {
				t.Fatalf("expected warning %q in logs, got: %s", tc.wantWarnSubstr, logs)
			}
		})
	}
}
