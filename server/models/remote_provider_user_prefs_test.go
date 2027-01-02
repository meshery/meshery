package models

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"gorm.io/gorm"
)

const (
	userPrefsTestAdapterM1 = "adapter-m1:10000"
	userPrefsTestAdapterM2 = "adapter-m2:10001"
)

// getUserDetailsWithRemoteCopy records localPref in the local persister, then
// calls GetUserDetails against a fake remote provider that serves remotePref,
// and returns what is persisted locally afterwards.
func getUserDetailsWithRemoteCopy(t *testing.T, localPref *Preference, remotePref map[string]interface{}) *Preference {
	t.Helper()
	userID := uuid.Must(uuid.NewV4()).String()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"id":          userID,
			"preferences": remotePref,
		})
	}))
	defer server.Close()

	provider := newTestRemoteProvider(t, server.URL)
	provider.Capabilities = Capabilities{{Feature: UsersProfile, Endpoint: "/user"}}
	provider.SessionPreferencePersister = newTestSessionPreferencePersister(t)

	// The first write creates the row; the second takes the update path,
	// which stamps UpdatedAt = now, as a real local change would.
	if err := provider.WriteToPersister(userID, &Preference{}); err != nil {
		t.Fatalf("seed local preferences: %v", err)
	}
	if err := provider.WriteToPersister(userID, localPref); err != nil {
		t.Fatalf("record local preferences: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/user", nil)
	req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "test-token"})
	user, err := provider.GetUserDetails(req)
	if err != nil {
		t.Fatalf("GetUserDetails: %v", err)
	}
	if user == nil || user.ID.String() != userID {
		t.Fatalf("remote user ID was not decoded (got %v); the test would not exercise the preference write", user)
	}

	after, err := provider.ReadFromPersister(userID)
	if err != nil {
		t.Fatalf("read local preferences: %v", err)
	}
	return after
}

func userPrefsTestAdapterLocations(pref *Preference) []string {
	locations := make([]string, 0, len(pref.MeshAdapters))
	for _, a := range pref.MeshAdapters {
		locations = append(locations, a.Location)
	}
	return locations
}

func staleRemoteUserPreferences(remoteProviderPreferences map[string]interface{}) map[string]interface{} {
	return map[string]interface{}{
		"meshAdapters":              []map[string]interface{}{{"adapterLocation": userPrefsTestAdapterM1}},
		"remoteProviderPreferences": remoteProviderPreferences,
		"updatedAt":                 time.Now().Add(-time.Hour).Format(time.RFC3339Nano),
	}
}

// A remote copy that is older than the local one, but whose
// RemoteProviderPreferences differ (for example a local change whose remote
// sync is still queued), must not overwrite newer Meshery-owned local
// preferences. Only the remote-owned RemoteProviderPreferences are taken.
func TestGetUserDetails_StaleRemoteCopyKeepsNewerLocalPreferences(t *testing.T) {
	after := getUserDetailsWithRemoteCopy(t,
		&Preference{
			MeshAdapters:              []*Adapter{{Location: userPrefsTestAdapterM1}, {Location: userPrefsTestAdapterM2}},
			RemoteProviderPreferences: map[string]interface{}{"badges": "local"},
		},
		staleRemoteUserPreferences(map[string]interface{}{"badges": "remote"}),
	)

	want := []string{userPrefsTestAdapterM1, userPrefsTestAdapterM2}
	if got := userPrefsTestAdapterLocations(after); !reflect.DeepEqual(got, want) {
		t.Fatalf("local adapters = %v, want %v: the stale remote copy overwrote newer local preferences", got, want)
	}
	if got := after.RemoteProviderPreferences["badges"]; got != "remote" {
		t.Fatalf("RemoteProviderPreferences[badges] = %v, want remote: remote-owned preferences must still be taken from the remote copy", got)
	}
}

// A stale remote copy with identical RemoteProviderPreferences changes nothing.
func TestGetUserDetails_StaleRemoteCopyWithSameRemotePrefsChangesNothing(t *testing.T) {
	same := map[string]interface{}{"badges": "same"}
	after := getUserDetailsWithRemoteCopy(t,
		&Preference{
			MeshAdapters:              []*Adapter{{Location: userPrefsTestAdapterM1}, {Location: userPrefsTestAdapterM2}},
			RemoteProviderPreferences: same,
		},
		staleRemoteUserPreferences(same),
	)

	want := []string{userPrefsTestAdapterM1, userPrefsTestAdapterM2}
	if got := userPrefsTestAdapterLocations(after); !reflect.DeepEqual(got, want) {
		t.Fatalf("local adapters = %v, want %v", got, want)
	}
}

// A remote copy that is newer than the local one still replaces it.
func TestGetUserDetails_NewerRemoteCopyReplacesLocalPreferences(t *testing.T) {
	after := getUserDetailsWithRemoteCopy(t,
		&Preference{
			MeshAdapters:              []*Adapter{{Location: userPrefsTestAdapterM1}},
			RemoteProviderPreferences: map[string]interface{}{"badges": "local"},
		},
		map[string]interface{}{
			"meshAdapters":              []map[string]interface{}{{"adapterLocation": userPrefsTestAdapterM2}},
			"remoteProviderPreferences": map[string]interface{}{"badges": "remote"},
			"updatedAt":                 time.Now().Add(time.Hour).Format(time.RFC3339Nano),
		},
	)

	want := []string{userPrefsTestAdapterM2}
	if got := userPrefsTestAdapterLocations(after); !reflect.DeepEqual(got, want) {
		t.Fatalf("local adapters = %v, want %v: a newer remote copy must replace the local one", got, want)
	}
	if got := after.RemoteProviderPreferences["badges"]; got != "remote" {
		t.Fatalf("RemoteProviderPreferences[badges] = %v, want remote", got)
	}
}

func TestMergeRemoteUserPreferences(t *testing.T) {
	older := time.Now().Add(-time.Hour)
	newer := time.Now()

	if _, write := mergeRemoteUserPreferences(&Preference{}, nil); write {
		t.Error("nil remote copy: want no write")
	}

	remote := &Preference{UpdatedAt: older}
	if got, write := mergeRemoteUserPreferences(nil, remote); !write || got != remote {
		t.Error("no local copy: want the remote copy written")
	}

	remote = &Preference{UpdatedAt: newer}
	if got, write := mergeRemoteUserPreferences(&Preference{UpdatedAt: older}, remote); !write || got != remote {
		t.Error("newer remote copy: want the remote copy written")
	}

	local := &Preference{
		UpdatedAt:                 newer,
		MeshAdapters:              []*Adapter{{Location: userPrefsTestAdapterM2}},
		RemoteProviderPreferences: map[string]interface{}{"badges": "local"},
	}
	remote = &Preference{
		UpdatedAt:                 older,
		MeshAdapters:              []*Adapter{{Location: userPrefsTestAdapterM1}},
		RemoteProviderPreferences: map[string]interface{}{"badges": "remote"},
	}
	got, write := mergeRemoteUserPreferences(local, remote)
	if !write || got != local {
		t.Fatal("stale remote copy with different RemoteProviderPreferences: want the local copy written")
	}
	if !got.UpdatedAt.Equal(newer) {
		t.Errorf("UpdatedAt = %v, want the unchanged local %v", got.UpdatedAt, newer)
	}
	if got.MeshAdapters[0].Location != userPrefsTestAdapterM2 || got.RemoteProviderPreferences["badges"] != "remote" {
		t.Errorf("merged = adapters %v, remote prefs %v; want local adapters and remote RemoteProviderPreferences",
			userPrefsTestAdapterLocations(got), got.RemoteProviderPreferences)
	}

	same := map[string]interface{}{"badges": "same"}
	if _, write := mergeRemoteUserPreferences(
		&Preference{UpdatedAt: newer, RemoteProviderPreferences: same},
		&Preference{UpdatedAt: older, RemoteProviderPreferences: map[string]interface{}{"badges": "same"}},
	); write {
		t.Error("stale remote copy with equal RemoteProviderPreferences: want no write")
	}
}

func TestGetUserDetails_FirstRecordPreferencesKeepsNewerLocalPreferences(t *testing.T) {
	userID := uuid.Must(uuid.NewV4()).String()
	var serveStalePrefs atomic.Bool

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/user":
			w.Header().Set("Content-Type", "application/json")
			var prefs interface{}
			if serveStalePrefs.Load() {
				prefs = staleRemoteUserPreferences(map[string]interface{}{"badges": "remote"})
			}
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"id":          userID,
				"preferences": prefs,
			})
		case r.Method == http.MethodPut && r.URL.Path == "/preferences":
			w.WriteHeader(http.StatusServiceUnavailable)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	provider := newTestRemoteProvider(t, server.URL)
	provider.Capabilities = Capabilities{
		{Feature: UsersProfile, Endpoint: "/user"},
		{Feature: SyncPrefs, Endpoint: "/preferences"},
	}
	provider.SessionPreferencePersister = newTestSessionPreferencePersister(t)
	t.Cleanup(provider.StopSyncPreferences)

	getReq := httptest.NewRequest(http.MethodGet, "/api/user", nil)
	getReq.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "test-token"})
	if _, err := provider.GetUserDetails(getReq); err != nil {
		t.Fatalf("initial GetUserDetails: %v", err)
	}

	postReq := httptest.NewRequest(http.MethodPost, "/api/system/adapter/manage", nil)
	postReq.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "test-token"})
	err := provider.RecordPreferences(postReq, userID, &Preference{
		MeshAdapters:              []*Adapter{{Location: userPrefsTestAdapterM1}, {Location: userPrefsTestAdapterM2}},
		RemoteProviderPreferences: map[string]interface{}{"badges": "local"},
	})
	if err != nil {
		t.Fatalf("RecordPreferences: %v", err)
	}

	recorded, err := provider.ReadFromPersister(userID)
	if err != nil {
		t.Fatalf("read recorded preferences: %v", err)
	}
	if recorded.UpdatedAt.IsZero() {
		t.Fatal("first RecordPreferences write left UpdatedAt zero")
	}

	serveStalePrefs.Store(true)
	if _, err := provider.GetUserDetails(getReq); err != nil {
		t.Fatalf("subsequent GetUserDetails: %v", err)
	}

	after, err := provider.ReadFromPersister(userID)
	if err != nil {
		t.Fatalf("read local preferences after GetUserDetails: %v", err)
	}
	want := []string{userPrefsTestAdapterM1, userPrefsTestAdapterM2}
	if got := userPrefsTestAdapterLocations(after); !reflect.DeepEqual(got, want) {
		t.Fatalf("local adapters = %v, want %v: stale remote copy overwrote first local write", got, want)
	}
	if got := after.RemoteProviderPreferences["badges"]; got != "remote" {
		t.Fatalf("RemoteProviderPreferences[badges] = %v, want remote", got)
	}
}

func TestRecordPreferencesQueuesPersistedUpdatedAt(t *testing.T) {
	userID := uuid.Must(uuid.NewV4()).String()

	type syncResult struct {
		pref Preference
		err  error
	}
	synced := make(chan syncResult, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut || r.URL.Path != "/preferences" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var pref Preference
		err := json.NewDecoder(r.Body).Decode(&pref)
		synced <- syncResult{pref: pref, err: err}
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusCreated)
	}))
	defer server.Close()

	provider := newTestRemoteProvider(t, server.URL)
	provider.Capabilities = Capabilities{
		{Feature: SyncPrefs, Endpoint: "/preferences"},
	}
	provider.SessionPreferencePersister = newTestSessionPreferencePersister(t)
	t.Cleanup(provider.StopSyncPreferences)

	req := httptest.NewRequest(http.MethodPost, "/api/user/prefs", nil)
	req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "test-token"})

	awaitSync := func() Preference {
		t.Helper()
		select {
		case result := <-synced:
			if result.err != nil {
				t.Fatalf("decode queued preference: %v", result.err)
			}
			return result.pref
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for preference sync")
			return Preference{}
		}
	}

	initialTS := time.Date(2025, 2, 3, 4, 5, 6, 0, time.UTC)
	initial := NewDefaultPreference()
	initial.UpdatedAt = initialTS
	if err := provider.RecordPreferences(req, userID, initial); err != nil {
		t.Fatalf("initial RecordPreferences: %v", err)
	}
	_ = awaitSync()
	if !initial.UpdatedAt.Equal(initialTS) {
		t.Fatalf("initial RecordPreferences mutated caller UpdatedAt = %v, want %v", initial.UpdatedAt, initialTS)
	}

	edited := NewDefaultPreference()
	edited.SelectedOrganizationID = "org-edited"
	edited.UpdatedAt = initialTS
	if err := provider.RecordPreferences(req, userID, edited); err != nil {
		t.Fatalf("update RecordPreferences: %v", err)
	}
	queued := awaitSync()

	persisted, err := provider.ReadFromPersister(userID)
	if err != nil {
		t.Fatalf("read persisted preferences: %v", err)
	}
	if !queued.UpdatedAt.Equal(persisted.UpdatedAt) {
		t.Fatalf("queued UpdatedAt = %v, persisted UpdatedAt = %v", queued.UpdatedAt, persisted.UpdatedAt)
	}
	if !edited.UpdatedAt.Equal(initialTS) {
		t.Fatalf("RecordPreferences mutated caller UpdatedAt = %v, want %v", edited.UpdatedAt, initialTS)
	}
}

func TestGetUserDetails_TransientReadErrorKeepsLocalPreferences(t *testing.T) {
	userID := uuid.Must(uuid.NewV4()).String()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"id":          userID,
			"preferences": staleRemoteUserPreferences(map[string]interface{}{"badges": "remote"}),
		})
	}))
	defer server.Close()

	provider := newTestRemoteProvider(t, server.URL)
	provider.Capabilities = Capabilities{{Feature: UsersProfile, Endpoint: "/user"}}
	provider.SessionPreferencePersister = newTestSessionPreferencePersister(t)

	if err := provider.WriteToPersister(userID, &Preference{}); err != nil {
		t.Fatalf("seed local preferences: %v", err)
	}
	if err := provider.WriteToPersister(userID, &Preference{
		MeshAdapters:              []*Adapter{{Location: userPrefsTestAdapterM1}, {Location: userPrefsTestAdapterM2}},
		RemoteProviderPreferences: map[string]interface{}{"badges": "local"},
	}); err != nil {
		t.Fatalf("record local preferences: %v", err)
	}
	before, err := provider.ReadFromPersister(userID)
	if err != nil {
		t.Fatalf("read local preferences before GetUserDetails: %v", err)
	}

	var failedOnce atomic.Bool
	if err := provider.SessionPreferencePersister.DB.Callback().Query().Before("gorm:query").Register("test:fail_first_pref_read", func(tx *gorm.DB) {
		if tx.Statement.Table == "user_preferences" && failedOnce.CompareAndSwap(false, true) {
			_ = tx.AddError(errors.New("database is locked"))
		}
	}); err != nil {
		t.Fatalf("register query callback: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/user", nil)
	req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "test-token"})
	user, err := provider.GetUserDetails(req)
	if err != nil {
		t.Fatalf("GetUserDetails: %v", err)
	}
	if user == nil || user.ID.String() != userID {
		t.Fatalf("remote user ID was not decoded (got %v)", user)
	}
	if !failedOnce.Load() {
		t.Fatal("query callback did not fire during GetUserDetails")
	}

	after, err := provider.ReadFromPersister(userID)
	if err != nil {
		t.Fatalf("read local preferences after GetUserDetails: %v", err)
	}
	want := []string{userPrefsTestAdapterM1, userPrefsTestAdapterM2}
	if got := userPrefsTestAdapterLocations(after); !reflect.DeepEqual(got, want) {
		t.Fatalf("local adapters = %v, want %v", got, want)
	}
	if got := after.RemoteProviderPreferences["badges"]; got != "local" {
		t.Fatalf("RemoteProviderPreferences[badges] = %v, want local", got)
	}
	if !after.UpdatedAt.Equal(before.UpdatedAt) {
		t.Fatalf("UpdatedAt = %v, want %v", after.UpdatedAt, before.UpdatedAt)
	}
}

func TestGetUserDetails_UnmarshalErrorReplacesCorruptLocalPreferences(t *testing.T) {
	userID := uuid.Must(uuid.NewV4()).String()
	remoteUpdatedAt := time.Now().UTC().Add(-time.Hour).Truncate(time.Nanosecond)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"id": userID,
			"preferences": map[string]interface{}{
				"meshAdapters":              []map[string]interface{}{{"adapterLocation": userPrefsTestAdapterM1}},
				"remoteProviderPreferences": map[string]interface{}{"badges": "remote"},
				"updatedAt":                 remoteUpdatedAt.Format(time.RFC3339Nano),
			},
		})
	}))
	defer server.Close()

	provider := newTestRemoteProvider(t, server.URL)
	provider.Capabilities = Capabilities{{Feature: UsersProfile, Endpoint: "/user"}}
	provider.SessionPreferencePersister = newTestSessionPreferencePersister(t)

	if err := provider.SessionPreferencePersister.DB.Model(&UserPreference{}).Create(&UserPreference{
		ID:              userID,
		PreferenceBytes: []byte("{not-json"),
	}).Error; err != nil {
		t.Fatalf("seed corrupt local preferences: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/user", nil)
	req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "test-token"})
	if _, err := provider.GetUserDetails(req); err != nil {
		t.Fatalf("GetUserDetails: %v", err)
	}

	after, err := provider.ReadFromPersister(userID)
	if err != nil {
		t.Fatalf("read local preferences after GetUserDetails: %v", err)
	}
	want := []string{userPrefsTestAdapterM1}
	if got := userPrefsTestAdapterLocations(after); !reflect.DeepEqual(got, want) {
		t.Fatalf("local adapters = %v, want %v", got, want)
	}
	if got := after.RemoteProviderPreferences["badges"]; got != "remote" {
		t.Fatalf("RemoteProviderPreferences[badges] = %v, want remote", got)
	}
	if !after.UpdatedAt.Equal(remoteUpdatedAt) {
		t.Fatalf("UpdatedAt = %v, want %v", after.UpdatedAt, remoteUpdatedAt)
	}
}
