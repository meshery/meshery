package models

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gofrs/uuid"
)

const userPrefsTestAdapterM3 = "adapter-m3:10002"

// A field-only refresh (stale remote copy, differing RemoteProviderPreferences)
// is not a local edit, so it must not advance the local version. Otherwise a
// later remote copy that is newer than the original local version, but older
// than the refresh, and carries newer Meshery-owned fields, is rejected as
// stale and those fields are lost.
//
// The two GetUserDetails calls are sequential on purpose: each step is correct
// in isolation, and the bug only shows in the version left behind by the first.
func TestGetUserDetails_FieldOnlyRefreshKeepsLocalVersionForLaterNewerRemoteCopy(t *testing.T) {
	userID := uuid.Must(uuid.NewV4()).String()

	var remoteCopy atomic.Value // map[string]interface{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"id":          userID,
			"preferences": remoteCopy.Load(),
		})
	}))
	defer server.Close()

	provider := newTestRemoteProvider(t, server.URL)
	provider.Capabilities = Capabilities{{Feature: UsersProfile, Endpoint: "/user"}}
	provider.SessionPreferencePersister = newTestSessionPreferencePersister(t)

	// The first write creates the row; the second takes the update path,
	// which stamps UpdatedAt, as a real local edit would.
	if err := provider.WriteToPersister(userID, &Preference{}); err != nil {
		t.Fatalf("seed local preferences: %v", err)
	}
	if err := provider.WriteToPersister(userID, &Preference{
		MeshAdapters:              []*Adapter{{Location: userPrefsTestAdapterM1}, {Location: userPrefsTestAdapterM2}},
		RemoteProviderPreferences: map[string]interface{}{"badges": "local"},
	}); err != nil {
		t.Fatalf("record local edit: %v", err)
	}
	original, err := provider.ReadFromPersister(userID)
	if err != nil {
		t.Fatalf("read original local preferences: %v", err)
	}
	originalVersion := original.UpdatedAt
	if originalVersion.IsZero() {
		t.Fatal("local edit left UpdatedAt zero")
	}

	getUserDetails := func() {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/api/user", nil)
		req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "test-token"})
		user, err := provider.GetUserDetails(req)
		if err != nil {
			t.Fatalf("GetUserDetails: %v", err)
		}
		if user == nil || user.ID.String() != userID {
			t.Fatalf("remote user ID was not decoded (got %v)", user)
		}
	}

	// 1. Stale remote copy: older than the local edit, different RemoteProviderPreferences.
	remoteCopy.Store(staleRemoteUserPreferences(map[string]interface{}{"badges": "remote"}))
	getUserDetails()

	refreshed, err := provider.ReadFromPersister(userID)
	if err != nil {
		t.Fatalf("read refreshed local preferences: %v", err)
	}
	if got := refreshed.RemoteProviderPreferences["badges"]; got != "remote" {
		t.Fatalf("RemoteProviderPreferences[badges] = %v, want remote", got)
	}
	if got, want := userPrefsTestAdapterLocations(refreshed), []string{userPrefsTestAdapterM1, userPrefsTestAdapterM2}; !reflect.DeepEqual(got, want) {
		t.Fatalf("local adapters after refresh = %v, want %v", got, want)
	}
	if !refreshed.UpdatedAt.Equal(originalVersion) {
		t.Fatalf("field-only refresh advanced the local version: UpdatedAt = %v, want the original %v", refreshed.UpdatedAt, originalVersion)
	}

	// 2. A remote copy newer than the original local version, carrying newer
	// Meshery-owned fields. It is older than the refresh above ran, so it is
	// only accepted if the refresh did not advance the local version.
	remoteCopy.Store(map[string]interface{}{
		"meshAdapters": []map[string]interface{}{
			{"adapterLocation": userPrefsTestAdapterM1},
			{"adapterLocation": userPrefsTestAdapterM2},
			{"adapterLocation": userPrefsTestAdapterM3},
		},
		"remoteProviderPreferences": map[string]interface{}{"badges": "remote"},
		"updatedAt":                 originalVersion.Add(time.Nanosecond).Format(time.RFC3339Nano),
	})
	getUserDetails()

	after, err := provider.ReadFromPersister(userID)
	if err != nil {
		t.Fatalf("read local preferences after the newer remote copy: %v", err)
	}
	want := []string{userPrefsTestAdapterM1, userPrefsTestAdapterM2, userPrefsTestAdapterM3}
	if got := userPrefsTestAdapterLocations(after); !reflect.DeepEqual(got, want) {
		t.Fatalf("local adapters = %v, want %v: a remote copy newer than the original local version was rejected as stale", got, want)
	}
}

// WriteToPersister stamps UpdatedAt on update (a local edit); the
// preserving variant, used for remote-originated writes rather than local
// edits, must not.
func TestSessionPreferencePersister_WritePreservingUpdatedAt(t *testing.T) {
	persister := newTestSessionPreferencePersister(t)
	userID := uuid.Must(uuid.NewV4()).String()

	// The first write creates the row; later writes take the update path.
	if err := persister.WriteToPersister(userID, &Preference{}); err != nil {
		t.Fatalf("create row: %v", err)
	}

	fixed := time.Date(2020, time.January, 2, 3, 4, 5, 0, time.UTC)
	if err := persister.writePreservingUpdatedAt(userID, &Preference{UpdatedAt: fixed}); err != nil {
		t.Fatalf("writePreservingUpdatedAt: %v", err)
	}
	got, err := persister.ReadFromPersister(userID)
	if err != nil {
		t.Fatalf("read after preserving write: %v", err)
	}
	if !got.UpdatedAt.Equal(fixed) {
		t.Fatalf("UpdatedAt = %v after a preserving write, want %v", got.UpdatedAt, fixed)
	}

	if err := persister.WriteToPersister(userID, &Preference{UpdatedAt: fixed}); err != nil {
		t.Fatalf("WriteToPersister: %v", err)
	}
	got, err = persister.ReadFromPersister(userID)
	if err != nil {
		t.Fatalf("read after normal write: %v", err)
	}
	if !got.UpdatedAt.After(fixed) {
		t.Fatalf("UpdatedAt = %v after a normal write, want it stamped after %v", got.UpdatedAt, fixed)
	}
}

// Adopting a newer remote copy onto an existing local row must preserve
// remote.UpdatedAt rather than stamping time.Now(), so a subsequent remote copy
// with an intermediate timestamp (newer than the adopted copy, older than
// wall-clock now) is not rejected as stale.
func TestGetUserDetails_NewerRemoteAdoptionPreservesRemoteVersionForLaterRemoteCopy(t *testing.T) {
	userID := uuid.Must(uuid.NewV4()).String()

	var remoteCopy atomic.Value // map[string]interface{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"id":          userID,
			"preferences": remoteCopy.Load(),
		})
	}))
	defer server.Close()

	provider := newTestRemoteProvider(t, server.URL)
	provider.Capabilities = Capabilities{{Feature: UsersProfile, Endpoint: "/user"}}
	provider.SessionPreferencePersister = newTestSessionPreferencePersister(t)

	now := time.Now().UTC()
	t1 := now.Add(-2 * time.Hour)
	t2 := now.Add(-1 * time.Hour)
	t4 := now.Add(-30 * time.Minute)

	if err := provider.WriteToPersister(userID, &Preference{
		UpdatedAt:    t1,
		MeshAdapters: []*Adapter{{Location: userPrefsTestAdapterM1}},
	}); err != nil {
		t.Fatalf("seed local preferences: %v", err)
	}

	getUserDetails := func() {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/api/user", nil)
		req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "test-token"})
		user, err := provider.GetUserDetails(req)
		if err != nil {
			t.Fatalf("GetUserDetails: %v", err)
		}
		if user == nil || user.ID.String() != userID {
			t.Fatalf("remote user ID was not decoded (got %v)", user)
		}
	}

	remoteCopy.Store(map[string]interface{}{
		"meshAdapters":              []map[string]interface{}{{"adapterLocation": userPrefsTestAdapterM2}},
		"remoteProviderPreferences": map[string]interface{}{"badges": "remote-1"},
		"updatedAt":                 t2.Format(time.RFC3339Nano),
	})
	getUserDetails()

	adopted, err := provider.ReadFromPersister(userID)
	if err != nil {
		t.Fatalf("read adopted local preferences: %v", err)
	}
	if got, want := userPrefsTestAdapterLocations(adopted), []string{userPrefsTestAdapterM2}; !reflect.DeepEqual(got, want) {
		t.Fatalf("local adapters after adoption = %v, want %v", got, want)
	}
	if !adopted.UpdatedAt.Equal(t2) {
		t.Fatalf("adopting newer remote copy stamped UpdatedAt = %v, want remote %v", adopted.UpdatedAt, t2)
	}

	remoteCopy.Store(map[string]interface{}{
		"meshAdapters":              []map[string]interface{}{{"adapterLocation": userPrefsTestAdapterM3}},
		"remoteProviderPreferences": map[string]interface{}{"badges": "remote-2"},
		"updatedAt":                 t4.Format(time.RFC3339Nano),
	})
	getUserDetails()

	after, err := provider.ReadFromPersister(userID)
	if err != nil {
		t.Fatalf("read local preferences after later remote copy: %v", err)
	}
	want := []string{userPrefsTestAdapterM3}
	if got := userPrefsTestAdapterLocations(after); !reflect.DeepEqual(got, want) {
		t.Fatalf("local adapters = %v, want %v: remote copy at %v was rejected after adoption at %v", got, want, t4, t2)
	}
	if !after.UpdatedAt.Equal(t4) {
		t.Fatalf("UpdatedAt = %v, want %v", after.UpdatedAt, t4)
	}
}
