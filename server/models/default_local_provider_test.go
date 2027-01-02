package models

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshery/server/models/httputil"
	"github.com/meshery/meshkit/database"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/events"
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

func TestUpdateEventStatusReportsMissingEvent(t *testing.T) {
	provider, db := newTestProviderWithEventDB(t)
	seeded := events.Event{Status: events.Unread}
	if err := db.Create(&seeded).Error; err != nil {
		t.Fatalf("failed to seed event: %v", err)
	}

	err := provider.UpdateEventStatus("token", uuid.Must(uuid.NewV4()), string(events.Read))
	if got := meshkiterrors.GetCode(err); got != ErrResultNotFoundCode {
		t.Fatalf("error code = %q, want %q; err=%v", got, ErrResultNotFoundCode, err)
	}

	var stored []events.Event
	if err := db.Find(&stored).Error; err != nil {
		t.Fatalf("failed to load events: %v", err)
	}
	if len(stored) != 1 || stored[0].ID != seeded.ID || stored[0].Status != events.Unread {
		t.Errorf("stored events changed: %+v", stored)
	}
}

func TestUpdateEventStatusPersistsStatus(t *testing.T) {
	provider, db := newTestProviderWithEventDB(t)
	seeded := events.Event{Status: events.Unread}
	if err := db.Create(&seeded).Error; err != nil {
		t.Fatalf("failed to seed event: %v", err)
	}

	// The second pass sets the status the event already has, which must not be
	// mistaken for a missing event.
	for range 2 {
		if err := provider.UpdateEventStatus("token", seeded.ID, string(events.Read)); err != nil {
			t.Fatalf("UpdateEventStatus() error = %v", err)
		}

		var stored events.Event
		if err := db.First(&stored, "id = ?", seeded.ID).Error; err != nil {
			t.Fatalf("failed to load event: %v", err)
		}
		if stored.Status != events.Read {
			t.Fatalf("event status = %q, want %q", stored.Status, events.Read)
		}
	}
}

func TestDeleteEventReportsMissingEvent(t *testing.T) {
	provider, db := newTestProviderWithEventDB(t)
	seeded := events.Event{Status: events.Unread}
	if err := db.Create(&seeded).Error; err != nil {
		t.Fatalf("failed to seed event: %v", err)
	}

	err := provider.DeleteEvent("token", uuid.Must(uuid.NewV4()))
	if got := meshkiterrors.GetCode(err); got != ErrResultNotFoundCode {
		t.Fatalf("error code = %q, want %q; err=%v", got, ErrResultNotFoundCode, err)
	}

	var count int64
	if err := db.Model(&events.Event{}).Count(&count).Error; err != nil {
		t.Fatalf("failed to count events: %v", err)
	}
	if count != 1 {
		t.Errorf("event count = %d, want 1", count)
	}

	if err := provider.DeleteEvent("token", seeded.ID); err != nil {
		t.Fatalf("DeleteEvent() on existing event error = %v", err)
	}
	if err := db.Model(&events.Event{}).Count(&count).Error; err != nil {
		t.Fatalf("failed to count events: %v", err)
	}
	if count != 0 {
		t.Errorf("event count after delete = %d, want 0", count)
	}
}

func TestBulkDeleteEventContract(t *testing.T) {
	unknown := func() *uuid.UUID {
		id := uuid.Must(uuid.NewV4())
		return &id
	}

	t.Run("all unknown returns not found", func(t *testing.T) {
		provider, db := newTestProviderWithEventDB(t)
		seeded := events.Event{Status: events.Unread}
		if err := db.Create(&seeded).Error; err != nil {
			t.Fatalf("failed to seed event: %v", err)
		}

		err := provider.BulkDeleteEvent("token", []*uuid.UUID{unknown(), unknown()})
		if got := meshkiterrors.GetCode(err); got != ErrResultNotFoundCode {
			t.Fatalf("error code = %q, want %q; err=%v", got, ErrResultNotFoundCode, err)
		}
		var count int64
		if err := db.Model(&events.Event{}).Count(&count).Error; err != nil {
			t.Fatalf("failed to count events: %v", err)
		}
		if count != 1 {
			t.Errorf("event count = %d, want 1", count)
		}
	})

	t.Run("mixed deletes existing and succeeds", func(t *testing.T) {
		provider, db := newTestProviderWithEventDB(t)
		seeded := events.Event{Status: events.Unread}
		kept := events.Event{Status: events.Unread}
		if err := db.Create(&[]*events.Event{&seeded, &kept}).Error; err != nil {
			t.Fatalf("failed to seed events: %v", err)
		}

		if err := provider.BulkDeleteEvent("token", []*uuid.UUID{&seeded.ID, unknown()}); err != nil {
			t.Fatalf("BulkDeleteEvent() error = %v", err)
		}
		var stored []events.Event
		if err := db.Find(&stored).Error; err != nil {
			t.Fatalf("failed to load events: %v", err)
		}
		if len(stored) != 1 || stored[0].ID != kept.ID {
			t.Errorf("stored events = %+v, want only %s", stored, kept.ID)
		}
	})

	t.Run("invalid lists return bad request without deleting events", func(t *testing.T) {
		provider, db := newTestProviderWithEventDB(t)
		seeded := events.Event{Status: events.Unread}
		if err := db.Create(&seeded).Error; err != nil {
			t.Fatalf("failed to seed event: %v", err)
		}
		for _, tc := range []struct {
			name string
			ids  []*uuid.UUID
		}{
			{"empty", []*uuid.UUID{}},
			{"nil", nil},
			{"nil entry", []*uuid.UUID{nil}},
			{"valid ID and nil entry", []*uuid.UUID{&seeded.ID, nil}},
		} {
			err := provider.BulkDeleteEvent("token", tc.ids)
			if got := meshkiterrors.GetCode(err); got != ErrInvalidEventDataCode {
				t.Errorf("%s: error code = %q, want %q; err=%v", tc.name, got, ErrInvalidEventDataCode, err)
			}
			if got := httputil.StatusForProviderError(err, http.StatusInternalServerError); got != http.StatusBadRequest {
				t.Errorf("%s: status = %d, want 400", tc.name, got)
			}
		}
		var count int64
		if err := db.Model(&events.Event{}).Count(&count).Error; err != nil {
			t.Fatalf("failed to count events: %v", err)
		}
		if count != 1 {
			t.Errorf("event count = %d, want 1", count)
		}
	})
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

const (
	stubMainCommit = "1111111111111111111111111111111111111111"
	stubDevCommit  = "2222222222222222222222222222222222222222"
)

// stubGitHub points GitHub imports at a local git server. Its repo has the default branch main and a branch named
// dev. The returned function gives the commit the clone asked for; the server refuses to send it, so the clone
// ends there. It changes githubBaseURL, so its tests must not run in parallel.
func stubGitHub(t *testing.T) func() string {
	t.Helper()

	pkt := func(line string) string { return fmt.Sprintf("%04x%s", len(line)+4, line) }
	refs := pkt("# service=git-upload-pack\n") + "0000" +
		pkt(stubMainCommit+" HEAD\x00symref=HEAD:refs/heads/main shallow agent=git/stub\n") +
		pkt(stubDevCommit+" refs/heads/dev\n") +
		pkt(stubMainCommit+" refs/heads/main\n") + "0000"

	var wanted atomic.Value
	wanted.Store("")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/owner/repo/info/refs" {
			w.Header().Set("Content-Type", "application/x-git-upload-pack-advertisement")
			_, _ = io.WriteString(w, refs)
			return
		}
		body, _ := io.ReadAll(r.Body)
		if _, after, found := strings.Cut(string(body), "want "); found && len(after) >= len(stubMainCommit) {
			wanted.Store(after[:len(stubMainCommit)])
		}
		w.WriteHeader(http.StatusTeapot)
	}))
	t.Cleanup(server.Close)

	original := githubBaseURL
	githubBaseURL = server.URL
	t.Cleanup(func() { githubBaseURL = original })

	return func() string { return wanted.Load().(string) }
}

// TestRemoteFileGitHubBranch verifies which branch a GitHub import clones. A link without a branch used to ask for
// "master", so it failed for every repo without a branch of that name.
func TestRemoteFileGitHubBranch(t *testing.T) {
	provider := &DefaultLocalProvider{}
	imports := map[string]func(url string) error{
		"filter": func(url string) error {
			_, err := provider.RemoteFilterFile(nil, url, "", false, "")
			return err
		},
		"pattern": func(url string) error {
			_, err := provider.RemotePatternFile(nil, url, "", false)
			return err
		},
	}

	cases := []struct {
		name       string
		url        string
		wantCommit string
		wantErr    string // empty: any error, the local server never sends the commit
	}{
		{"no branch", "https://github.com/owner/repo", stubMainCommit, ""},
		{"no branch, trailing slash", "https://github.com/owner/repo/", stubMainCommit, ""},
		{"default branch named", "https://github.com/owner/repo/tree/main", stubMainCommit, ""},
		{"other branch", "https://github.com/owner/repo/tree/dev", stubDevCommit, ""},
		{"other branch without tree", "https://github.com/owner/repo/dev", stubDevCommit, ""},
		{"other branch with a path", "https://github.com/owner/repo/tree/dev/filters", stubDevCommit, ""},
		{"missing branch is still an error", "https://github.com/owner/repo/tree/master", "", `couldn't find remote ref "refs/heads/master"`},
	}

	for kind, importFrom := range imports {
		for _, tc := range cases {
			t.Run(kind+"/"+tc.name, func(t *testing.T) {
				wantedCommit := stubGitHub(t)

				err := importFrom(tc.url)
				if got := wantedCommit(); got != tc.wantCommit {
					t.Errorf("clone asked for commit %q, want %q", got, tc.wantCommit)
				}
				if err == nil {
					t.Fatal("expected an error, got nil")
				}
				if got := meshkiterrors.GetLDescription(err); !strings.Contains(got, tc.wantErr) {
					t.Errorf("error %q does not contain %q", got, tc.wantErr)
				}
			})
		}
	}
}
