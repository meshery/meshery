package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models"
)

// recordingPrefsProvider counts RecordPreferences calls so a test can assert
// that stored preferences were not overwritten.
type recordingPrefsProvider struct {
	*models.DefaultLocalProvider
	recorded int
}

func (p *recordingPrefsProvider) RecordPreferences(req *http.Request, userID string, data *models.Preference) error {
	p.recorded++
	return p.DefaultLocalProvider.RecordPreferences(req, userID, data)
}

func newRecordingPrefsProvider(t *testing.T) *recordingPrefsProvider {
	t.Helper()
	persister, err := models.NewMapPreferencePersister()
	if err != nil {
		t.Fatalf("NewMapPreferencePersister() error = %v", err)
	}
	return &recordingPrefsProvider{DefaultLocalProvider: &models.DefaultLocalProvider{MapPreferencePersister: persister}}
}

func newMeshOpsNilGuardHandler(t *testing.T) *Handler {
	t.Helper()
	return &Handler{
		config: &models.HandlerConfig{AdapterTracker: newMockAdaptersTracker()},
		log:    newTestLogger(t),
	}
}

// meshOpsHandlersWithoutTracker covers both halves of the
// h.config != nil && h.config.AdapterTracker != nil check.
func meshOpsHandlersWithoutTracker(t *testing.T) map[string]*Handler {
	t.Helper()
	return map[string]*Handler{
		"nil config":  {log: newTestLogger(t)},
		"nil tracker": {config: &models.HandlerConfig{}, log: newTestLogger(t)},
	}
}

func meshOpsNilProviders() map[string]models.Provider {
	var typedNil *models.DefaultLocalProvider
	return map[string]models.Provider{"untyped nil": nil, "typed nil": typedNil}
}

func adapterOperationRequest(adapter string) *http.Request {
	form := url.Values{}
	form.Set("adapter", adapter)
	req := httptest.NewRequest(http.MethodPost, "/api/system/adapter/operation", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return req
}

func TestMeshAdapterConfigHandler_NilUser_ReturnsUnauthorized(t *testing.T) {
	h := newMeshOpsNilGuardHandler(t)
	req := httptest.NewRequest(http.MethodDelete, "/api/system/adapter/manage?adapter=localhost:10000", nil)
	rec := httptest.NewRecorder()

	h.MeshAdapterConfigHandler(rec, req, &models.Preference{}, nil, newRecordingPrefsProvider(t))

	assertJSONErrorResponse(t, rec, http.StatusUnauthorized, "user unauthorized", "")
}

func TestMeshAdapterConfigHandler_NilProvider_ReturnsInternalServerError(t *testing.T) {
	for name, provider := range meshOpsNilProviders() {
		t.Run(name, func(t *testing.T) {
			h := newMeshOpsNilGuardHandler(t)
			req := httptest.NewRequest(http.MethodDelete, "/api/system/adapter/manage?adapter=localhost:10000", nil)
			rec := httptest.NewRecorder()

			h.MeshAdapterConfigHandler(rec, req, &models.Preference{}, &models.User{ID: uuid.Must(uuid.NewV4())}, provider)

			assertJSONErrorResponse(t, rec, http.StatusInternalServerError, "", ErrNilProviderCode)
		})
	}
}

func TestMeshAdapterConfigHandler_NilPrefObj_ReturnsInternalServerError(t *testing.T) {
	h := newMeshOpsNilGuardHandler(t)
	provider := newRecordingPrefsProvider(t)
	req := httptest.NewRequest(http.MethodDelete, "/api/system/adapter/manage?adapter=localhost:10000", nil)
	rec := httptest.NewRecorder()

	h.MeshAdapterConfigHandler(rec, req, nil, &models.User{ID: uuid.Must(uuid.NewV4())}, provider)

	assertJSONErrorResponse(t, rec, http.StatusInternalServerError, "preferences unavailable", "")
	if provider.recorded != 0 {
		t.Fatalf("preferences recorded %d times, want 0", provider.recorded)
	}
}

func TestMeshOpsHandler_NilUser_ReturnsUnauthorized(t *testing.T) {
	h := newMeshOpsNilGuardHandler(t)
	rec := httptest.NewRecorder()

	h.MeshOpsHandler(rec, adapterOperationRequest("localhost:10000"), &models.Preference{}, nil, newRecordingPrefsProvider(t))

	assertJSONErrorResponse(t, rec, http.StatusUnauthorized, "user unauthorized", "")
}

func TestMeshOpsHandler_NilProvider_ReturnsInternalServerError(t *testing.T) {
	for name, provider := range meshOpsNilProviders() {
		t.Run(name, func(t *testing.T) {
			h := newMeshOpsNilGuardHandler(t)
			rec := httptest.NewRecorder()

			h.MeshOpsHandler(rec, adapterOperationRequest("localhost:10000"), &models.Preference{}, &models.User{ID: uuid.Must(uuid.NewV4())}, provider)

			assertJSONErrorResponse(t, rec, http.StatusInternalServerError, "", ErrNilProviderCode)
		})
	}
}

// MeshOpsHandler only reads prefObj, so a nil one means no configured adapters.
func TestMeshOpsHandler_NilPrefObj_RejectsUnknownAdapter(t *testing.T) {
	h := newMeshOpsNilGuardHandler(t)
	rec := httptest.NewRecorder()

	h.MeshOpsHandler(rec, adapterOperationRequest("localhost:10000"), nil, &models.User{ID: uuid.Must(uuid.NewV4())}, newRecordingPrefsProvider(t))

	assertJSONErrorResponse(t, rec, http.StatusBadRequest, "", ErrValidAdapterCode)
}

func TestAdapterPingHandler_NilPrefObj_RejectsUnknownAdapter(t *testing.T) {
	h := newMeshOpsNilGuardHandler(t)
	req := httptest.NewRequest(http.MethodGet, "/api/system/adapters?adapter=localhost:10000", nil)
	rec := httptest.NewRecorder()

	h.AdapterPingHandler(rec, req, nil, nil, nil)

	assertJSONErrorResponse(t, rec, http.StatusBadRequest, "", ErrValidAdapterCode)
}

func TestAdaptersHandler_NoAdapterTracker_ReturnsEmptyList(t *testing.T) {
	for name, h := range meshOpsHandlersWithoutTracker(t) {
		t.Run(name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/system/adapters", nil)
			rec := httptest.NewRecorder()

			h.AdaptersHandler(rec, req, nil, nil, nil)

			assertStatus(t, rec, http.StatusOK)
			if got := strings.TrimSpace(rec.Body.String()); got != "[]" {
				t.Fatalf("body = %q, want []", got)
			}
		})
	}
}

func TestSessionSyncHandler_NilUser_ReturnsUnauthorized(t *testing.T) {
	h := newMeshOpsNilGuardHandler(t)
	rec := httptest.NewRecorder()

	h.SessionSyncHandler(rec, httptest.NewRequest(http.MethodGet, "/api/system/sync", nil), &models.Preference{}, nil, newRecordingPrefsProvider(t))

	assertJSONErrorResponse(t, rec, http.StatusUnauthorized, "user unauthorized", "")
}

func TestSessionSyncHandler_NilProvider_ReturnsInternalServerError(t *testing.T) {
	for name, provider := range meshOpsNilProviders() {
		t.Run(name, func(t *testing.T) {
			h := newMeshOpsNilGuardHandler(t)
			rec := httptest.NewRecorder()

			h.SessionSyncHandler(rec, httptest.NewRequest(http.MethodGet, "/api/system/sync", nil), &models.Preference{}, &models.User{ID: uuid.Must(uuid.NewV4())}, provider)

			assertJSONErrorResponse(t, rec, http.StatusInternalServerError, "", ErrNilProviderCode)
		})
	}
}

func TestSessionSyncHandler_NilPrefObj_DoesNotOverwritePreferences(t *testing.T) {
	h := newMeshOpsNilGuardHandler(t)
	provider := newRecordingPrefsProvider(t)
	rec := httptest.NewRecorder()

	h.SessionSyncHandler(rec, httptest.NewRequest(http.MethodGet, "/api/system/sync", nil), nil, &models.User{ID: uuid.Must(uuid.NewV4())}, provider)

	assertJSONErrorResponse(t, rec, http.StatusInternalServerError, "preferences unavailable", "")
	if provider.recorded != 0 {
		t.Fatalf("preferences recorded %d times, want 0", provider.recorded)
	}
}

// Without an adapter tracker there is no live list to sync from, so the
// stored adapters must survive the sync instead of being replaced by [].
func TestSessionSyncHandler_NoAdapterTracker_KeepsStoredAdapters(t *testing.T) {
	for name, h := range meshOpsHandlersWithoutTracker(t) {
		t.Run(name, func(t *testing.T) {
			provider := newRecordingPrefsProvider(t)
			prefObj := &models.Preference{MeshAdapters: []*models.Adapter{{Location: "localhost:10000"}}}
			rec := httptest.NewRecorder()

			h.SessionSyncHandler(rec, httptest.NewRequest(http.MethodGet, "/api/system/sync", nil), prefObj, &models.User{ID: uuid.Must(uuid.NewV4())}, provider)

			assertStatus(t, rec, http.StatusOK)
			if provider.recorded != 0 {
				t.Fatalf("preferences recorded %d times, want 0", provider.recorded)
			}
			if len(prefObj.MeshAdapters) != 1 || prefObj.MeshAdapters[0].Location != "localhost:10000" {
				t.Fatalf("stored adapters changed: %+v", prefObj.MeshAdapters)
			}
			var body struct {
				MeshAdapters []*models.Adapter `json:"meshAdapters"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("decoding response: %v", err)
			}
			if len(body.MeshAdapters) != 1 || body.MeshAdapters[0].Location != "localhost:10000" {
				t.Fatalf("response adapters = %+v, want the stored adapter", body.MeshAdapters)
			}
		})
	}
}
