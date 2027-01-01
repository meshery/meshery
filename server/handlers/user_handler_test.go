package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/gorilla/mux"
	"github.com/meshery/meshery/server/models"
)

// userSpyProvider embeds DefaultLocalProvider so we pick up a full Provider
// implementation, then overrides only GetUserByID with a scripted response.
// The handler test uses this to drive each error path independently.
type userSpyProvider struct {
	*models.DefaultLocalProvider
	resp                  []byte
	err                   error
	called                bool
	gotID                 string
	recordPreferencesErr  error
	recordPreferencesCall bool
}

func (m *userSpyProvider) GetUserByID(_ *http.Request, id string) ([]byte, error) {
	m.called = true
	m.gotID = id
	return m.resp, m.err
}

func (m *userSpyProvider) RecordPreferences(_ *http.Request, _ string, _ *models.Preference) error {
	m.recordPreferencesCall = true
	return m.recordPreferencesErr
}

// TestGetUserByIDHandler_CanonicalizesUUID verifies that non-canonical UUID
// spellings accepted by uuid.FromString (such as uppercase hex or braced forms)
// are normalized to their canonical lowercase hyphenated representation before
// reaching the provider.
func TestGetUserByIDHandler_CanonicalizesUUID(t *testing.T) {
	const canonical = "00000000-0000-0000-0000-00000000000a"
	for _, raw := range []string{
		"00000000-0000-0000-0000-00000000000A",
		"{00000000-0000-0000-0000-00000000000A}",
	} {
		t.Run(raw, func(t *testing.T) {
			h := newTestHandler(t, map[string]models.Provider{}, "")
			provider := &userSpyProvider{
				DefaultLocalProvider: &models.DefaultLocalProvider{},
				resp:                 []byte(`{"id":"` + canonical + `"}`),
			}
			provider.Initialize()

			req := httptest.NewRequest(http.MethodGet, "/api/user/profile/test", nil)
			req = mux.SetURLVars(req, map[string]string{"id": raw})
			rec := httptest.NewRecorder()

			h.GetUserByIDHandler(rec, req, nil, nil, provider)

			if rec.Code != http.StatusOK {
				t.Fatalf("expected 200, got %d (body=%q)", rec.Code, rec.Body.String())
			}
			if !provider.called {
				t.Fatal("expected provider to be called")
			}
			if provider.gotID != canonical {
				t.Errorf("provider received id = %q, want %q", provider.gotID, canonical)
			}
		})
	}
}

// TestGetUserByIDHandler_InvalidUUIDReturnsJSON pins the 400 response to a
// JSON envelope so the client's RTK Query parser sees a structured error
// object instead of a plain-text body. It verifies both malformed and zero UUIDs
// are rejected at the boundary and never reach the provider.
func TestGetUserByIDHandler_InvalidUUIDReturnsJSON(t *testing.T) {
	for _, id := range []string{"not-a-uuid", "12345", uuid.Nil.String()} {
		t.Run(id, func(t *testing.T) {
			h := newTestHandler(t, map[string]models.Provider{}, "")
			provider := &userSpyProvider{DefaultLocalProvider: &models.DefaultLocalProvider{}}
			provider.Initialize()

			req := httptest.NewRequest(http.MethodGet, "/api/user/profile/"+id, nil)
			req = mux.SetURLVars(req, map[string]string{"id": id})
			rec := httptest.NewRecorder()

			h.GetUserByIDHandler(rec, req, nil, nil, provider)

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("expected 400, got %d (body=%q)", rec.Code, rec.Body.String())
			}
			assertJSONErrorEnvelope(t, rec.Result())
			if id == uuid.Nil.String() && !strings.Contains(rec.Body.String(), "must not be the nil UUID") {
				t.Errorf("body = %q, want it to contain %q", rec.Body.String(), "must not be the nil UUID")
			}
			if provider.called {
				t.Error("provider was called, want no call at all")
			}
		})
	}
}

// TestGetUserByIDHandler_ProviderErrorReturnsJSON covers the upstream-fetch
// failure path. The handler must emit a structured JSON error body so the
// client does not choke on the meshkit "Unable to fetch data..." string that
// starts with the letter 'U'.
//
// The status is 502, not the 404 this asserted previously: a provider error
// that carries no HTTP status of its own is an upstream failure, and claiming
// "not found" invents a fact about the user record we have no evidence for.
// See providerStatus in handlers/utils.go.
func TestGetUserByIDHandler_ProviderErrorReturnsJSON(t *testing.T) {
	h := newTestHandler(t, map[string]models.Provider{}, "")
	provider := &userSpyProvider{DefaultLocalProvider: &models.DefaultLocalProvider{}, err: fmt.Errorf("remote blew up")}
	provider.Initialize()

	req := httptest.NewRequest(http.MethodGet, "/api/user/profile/00000000-0000-0000-0000-000000000001", nil)
	req = mux.SetURLVars(req, map[string]string{"id": "00000000-0000-0000-0000-000000000001"})
	rec := httptest.NewRecorder()

	h.GetUserByIDHandler(rec, req, nil, nil, provider)

	if rec.Code != http.StatusBadGateway {
		t.Fatalf("expected 502, got %d (body=%q)", rec.Code, rec.Body.String())
	}
	assertJSONErrorEnvelope(t, rec.Result())
}

// TestGetUserByIDHandler_PropagatesProviderStatus is the counterpart: when the
// provider DID report a status, that status must reach the client verbatim
// rather than being flattened to a fabricated 404.
func TestGetUserByIDHandler_PropagatesProviderStatus(t *testing.T) {
	h := newTestHandler(t, map[string]models.Provider{}, "")
	provider := &userSpyProvider{
		DefaultLocalProvider: &models.DefaultLocalProvider{},
		err:                  models.ErrFetch(fmt.Errorf("forbidden"), "User", http.StatusForbidden),
	}
	provider.Initialize()

	req := httptest.NewRequest(http.MethodGet, "/api/user/profile/00000000-0000-0000-0000-000000000001", nil)
	req = mux.SetURLVars(req, map[string]string{"id": "00000000-0000-0000-0000-000000000001"})
	rec := httptest.NewRecorder()

	h.GetUserByIDHandler(rec, req, nil, nil, provider)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d (body=%q)", rec.Code, rec.Body.String())
	}
	assertJSONErrorEnvelope(t, rec.Result())
}

// TestGetUserByIDHandler_NilRespReturnsJSON exercises the "user not found"
// branch (provider returns (nil, nil) for a non-system ID). Both status and
// body shape must be locked in to JSON so the client behaviour is predictable.
func TestGetUserByIDHandler_NilRespReturnsJSON(t *testing.T) {
	h := newTestHandler(t, map[string]models.Provider{}, "")
	provider := &userSpyProvider{DefaultLocalProvider: &models.DefaultLocalProvider{}}
	provider.Initialize()

	req := httptest.NewRequest(http.MethodGet, "/api/user/profile/00000000-0000-0000-0000-000000000002", nil)
	req = mux.SetURLVars(req, map[string]string{"id": "00000000-0000-0000-0000-000000000002"})
	rec := httptest.NewRecorder()

	h.GetUserByIDHandler(rec, req, nil, nil, provider)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d (body=%q)", rec.Code, rec.Body.String())
	}
	assertJSONErrorEnvelope(t, rec.Result())
}

// TestGetUserByIDHandler_SystemInstanceReturns204 verifies that when the
// provider signals ErrUserIsSystemInstance (the requested ID is this
// Meshery instance's own UUID, not a real user), the handler responds with
// 204 No Content. This lets the UI render a "system" placeholder without
// the row re-triggering a failed fetch forever — the original bug surface.
func TestGetUserByIDHandler_SystemInstanceReturns204(t *testing.T) {
	h := newTestHandler(t, map[string]models.Provider{}, "")
	provider := &userSpyProvider{
		DefaultLocalProvider: &models.DefaultLocalProvider{},
		err:                  models.ErrUserIsSystemInstance,
	}
	provider.Initialize()

	req := httptest.NewRequest(http.MethodGet, "/api/user/profile/00000000-0000-0000-0000-000000000003", nil)
	req = mux.SetURLVars(req, map[string]string{"id": "00000000-0000-0000-0000-000000000003"})
	rec := httptest.NewRecorder()

	h.GetUserByIDHandler(rec, req, nil, nil, provider)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("expected 204 for system instance ID, got %d (body=%q)", rec.Code, rec.Body.String())
	}
	if body := rec.Body.Bytes(); len(body) != 0 {
		t.Errorf("expected empty body for 204, got %q", string(body))
	}
}

// assertJSONErrorEnvelope confirms that the handler error contract held:
// Content-Type is application/json (so RTK Query routes to its JSON handler)
// and the body parses to a JSON object with a non-empty "error" field. Some
// paths now use writeMeshkitError, which may additionally serialize MeshKit
// metadata fields like probable_cause as arrays.
func assertJSONErrorEnvelope(t *testing.T, resp *http.Response) {
	t.Helper()
	defer func() { _ = resp.Body.Close() }()

	if ct := resp.Header.Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Errorf("expected Content-Type application/json; charset=utf-8, got %q", ct)
	}
	if nosniff := resp.Header.Get("X-Content-Type-Options"); nosniff != "nosniff" {
		t.Errorf("expected X-Content-Type-Options: nosniff, got %q", nosniff)
	}

	var decoded map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&decoded); err != nil {
		t.Fatalf("expected body to parse as JSON, got %v", err)
	}
	msg, ok := decoded["error"].(string)
	if !ok || msg == "" {
		t.Errorf("expected non-empty error field, got %+v", decoded)
	}
}

func TestUserHandlers_NilGuards(t *testing.T) {
	h := newTestHandler(t, map[string]models.Provider{}, "")

	// GetUserByIDHandler nil provider
	{
		req := httptest.NewRequest(http.MethodGet, "/api/user/profile/00000000-0000-0000-0000-000000000001", nil)
		req = mux.SetURLVars(req, map[string]string{"id": "00000000-0000-0000-0000-000000000001"})
		rec := httptest.NewRecorder()
		h.GetUserByIDHandler(rec, req, nil, nil, nil)
		if rec.Code != http.StatusInternalServerError {
			t.Errorf("GetUserByIDHandler status = %d, want 500; body: %s", rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), ErrNilProviderCode) {
			t.Errorf("expected error body to contain %s, got: %s", ErrNilProviderCode, rec.Body.String())
		}
	}

	// GetUsers nil provider (with token in context to isolate nil-provider guard from ErrFetchToken)
	{
		req := httptest.NewRequest(http.MethodGet, "/api/user", nil)
		ctx := context.WithValue(req.Context(), models.TokenCtxKey, "test-token")
		req = req.WithContext(ctx)
		rec := httptest.NewRecorder()
		h.GetUsers(rec, req, nil, nil, nil)
		if rec.Code != http.StatusInternalServerError {
			t.Errorf("GetUsers status = %d, want 500; body: %s", rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), ErrNilProviderCode) {
			t.Errorf("expected error body to contain %s, got: %s", ErrNilProviderCode, rec.Body.String())
		}
	}

	// UserPrefsHandler GET with nil provider succeeds (GET only encodes prefObj and does not require provider)
	{
		req := httptest.NewRequest(http.MethodGet, "/api/user/prefs", nil)
		rec := httptest.NewRecorder()
		h.UserPrefsHandler(rec, req, &models.Preference{}, nil, nil)
		if rec.Code != http.StatusOK {
			t.Errorf("UserPrefsHandler GET with nil provider status = %d, want 200; body: %s", rec.Code, rec.Body.String())
		}
	}

	// UserPrefsHandler POST with nil provider returns 500
	{
		req := httptest.NewRequest(http.MethodPost, "/api/user/prefs", strings.NewReader(`{}`))
		rec := httptest.NewRecorder()
		h.UserPrefsHandler(rec, req, nil, nil, nil)
		if rec.Code != http.StatusInternalServerError {
			t.Errorf("UserPrefsHandler POST nil provider status = %d, want 500; body: %s", rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), ErrNilProviderCode) {
			t.Errorf("expected error body to contain %s, got: %s", ErrNilProviderCode, rec.Body.String())
		}
	}

	// UserPrefsHandler POST with null JSON body returns 400
	{
		mockProv := &models.DefaultLocalProvider{}
		req := httptest.NewRequest(http.MethodPost, "/api/user/prefs", strings.NewReader("null"))
		rec := httptest.NewRecorder()
		h.UserPrefsHandler(rec, req, nil, nil, mockProv)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("UserPrefsHandler POST null body status = %d, want 400; body: %s", rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), ErrRequestBodyCode) {
			t.Errorf("expected error body to contain %s, got: %s", ErrRequestBodyCode, rec.Body.String())
		}
	}

	// UserPrefsHandler POST with nil user returns 400
	{
		mockProv := &models.DefaultLocalProvider{}
		req := httptest.NewRequest(http.MethodPost, "/api/user/prefs", strings.NewReader(`{}`))
		rec := httptest.NewRecorder()
		h.UserPrefsHandler(rec, req, nil, nil, mockProv)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("UserPrefsHandler POST with nil user status = %d, want 400; body: %s", rec.Code, rec.Body.String())
		}
	}

	// ShareDesignHandler nil provider
	{
		req := httptest.NewRequest(http.MethodPost, "/api/user/design/share", nil)
		rec := httptest.NewRecorder()
		h.ShareDesignHandler(rec, req, nil, nil, nil)
		if rec.Code != http.StatusInternalServerError {
			t.Errorf("ShareDesignHandler status = %d, want 500; body: %s", rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), ErrNilProviderCode) {
			t.Errorf("expected error body to contain %s, got: %s", ErrNilProviderCode, rec.Body.String())
		}
	}

	// ShareFilterHandler nil provider
	{
		req := httptest.NewRequest(http.MethodPost, "/api/user/filter/share", nil)
		rec := httptest.NewRecorder()
		h.ShareFilterHandler(rec, req, nil, nil, nil)
		if rec.Code != http.StatusInternalServerError {
			t.Errorf("ShareFilterHandler status = %d, want 500; body: %s", rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), ErrNilProviderCode) {
			t.Errorf("expected error body to contain %s, got: %s", ErrNilProviderCode, rec.Body.String())
		}
	}
}

// userHandlerErrResponseWriter wraps httptest.ResponseRecorder and returns a scripted error
// from Write without committing headers, allowing tests to deterministically
// trigger json.NewEncoder(w).Encode failures while still observing WriteHeader.
type userHandlerErrResponseWriter struct {
	*httptest.ResponseRecorder
	writeErr error
}

func (w *userHandlerErrResponseWriter) Write(_ []byte) (int, error) {
	return 0, w.writeErr
}

// TestUserHandlers_NilLogger_DoesNotPanic verifies that user handlers guard against
// nil logger dereferences when logging is unavailable.
func TestUserHandlers_NilLogger_DoesNotPanic(t *testing.T) {
	h := &Handler{
		config: &models.HandlerConfig{},
	} // nil logger

	provider := &userSpyProvider{DefaultLocalProvider: &models.DefaultLocalProvider{}}
	provider.Initialize()

	t.Run("GetUserByIDHandler invalid UUID", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/user/profile/invalid-uuid", nil)
		req = mux.SetURLVars(req, map[string]string{"id": "invalid-uuid"})
		rec := httptest.NewRecorder()
		h.GetUserByIDHandler(rec, req, nil, nil, provider)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("status = %d, want 400", rec.Code)
		}
	})

	t.Run("GetUserByIDHandler zero UUID", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/user/profile/"+uuid.Nil.String(), nil)
		req = mux.SetURLVars(req, map[string]string{"id": uuid.Nil.String()})
		rec := httptest.NewRecorder()
		h.GetUserByIDHandler(rec, req, nil, nil, provider)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("status = %d, want 400", rec.Code)
		}
	})

	t.Run("GetUserByIDHandler nil provider", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/user/profile/00000000-0000-0000-0000-000000000001", nil)
		req = mux.SetURLVars(req, map[string]string{"id": "00000000-0000-0000-0000-000000000001"})
		rec := httptest.NewRecorder()
		h.GetUserByIDHandler(rec, req, nil, nil, nil)
		if rec.Code != http.StatusInternalServerError {
			t.Errorf("status = %d, want 500", rec.Code)
		}
	})

	t.Run("GetUserByIDHandler provider error", func(t *testing.T) {
		errProvider := &userSpyProvider{DefaultLocalProvider: &models.DefaultLocalProvider{}, err: fmt.Errorf("upstream failed")}
		errProvider.Initialize()
		req := httptest.NewRequest(http.MethodGet, "/api/user/profile/00000000-0000-0000-0000-000000000001", nil)
		req = mux.SetURLVars(req, map[string]string{"id": "00000000-0000-0000-0000-000000000001"})
		rec := httptest.NewRecorder()
		h.GetUserByIDHandler(rec, req, nil, nil, errProvider)
		if rec.Code != http.StatusBadGateway {
			t.Errorf("status = %d, want 502", rec.Code)
		}
	})

	t.Run("GetUsers nil provider", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/user", nil)
		ctx := context.WithValue(req.Context(), models.TokenCtxKey, "test-token")
		req = req.WithContext(ctx)
		rec := httptest.NewRecorder()
		h.GetUsers(rec, req, nil, nil, nil)
		if rec.Code != http.StatusInternalServerError {
			t.Errorf("status = %d, want 500", rec.Code)
		}
	})

	t.Run("UserHandler encoding error", func(t *testing.T) {
		rec := httptest.NewRecorder()
		w := &userHandlerErrResponseWriter{ResponseRecorder: rec, writeErr: fmt.Errorf("write failed")}
		req := httptest.NewRequest(http.MethodGet, "/api/user", nil)
		h.UserHandler(w, req, nil, &models.User{}, nil)
		if rec.Code != http.StatusInternalServerError {
			t.Errorf("status = %d, want 500", rec.Code)
		}
		if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
			t.Errorf("Content-Type = %q, want prefix %q", ct, "application/json")
		}
	})

	t.Run("UserPrefsHandler GET encoding error", func(t *testing.T) {
		rec := httptest.NewRecorder()
		w := &userHandlerErrResponseWriter{ResponseRecorder: rec, writeErr: fmt.Errorf("write failed")}
		req := httptest.NewRequest(http.MethodGet, "/api/user/prefs", nil)
		h.UserPrefsHandler(w, req, &models.Preference{}, nil, nil)
		if rec.Code != http.StatusInternalServerError {
			t.Errorf("status = %d, want 500", rec.Code)
		}
	})

	t.Run("UserPrefsHandler POST nil provider", func(t *testing.T) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/user/prefs", strings.NewReader(`{}`))
		h.UserPrefsHandler(rec, req, nil, nil, nil)
		if rec.Code != http.StatusInternalServerError {
			t.Errorf("status = %d, want 500", rec.Code)
		}
	})

	t.Run("UserPrefsHandler POST invalid JSON", func(t *testing.T) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/user/prefs", strings.NewReader(`{invalid`))
		h.UserPrefsHandler(rec, req, nil, nil, provider)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("status = %d, want 400", rec.Code)
		}
	})

	t.Run("ShareDesignHandler nil provider", func(t *testing.T) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/user/design/share", nil)
		h.ShareDesignHandler(rec, req, nil, nil, nil)
		if rec.Code != http.StatusInternalServerError {
			t.Errorf("status = %d, want 500", rec.Code)
		}
	})

	t.Run("ShareFilterHandler nil provider", func(t *testing.T) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/user/filter/share", nil)
		h.ShareFilterHandler(rec, req, nil, nil, nil)
		if rec.Code != http.StatusInternalServerError {
			t.Errorf("status = %d, want 500", rec.Code)
		}
	})
}

func TestUserPrefsHandlerReturns503WhenRemoteSyncIsNotQueued(t *testing.T) {
	provider := &userSpyProvider{
		DefaultLocalProvider: &models.DefaultLocalProvider{},
		recordPreferencesErr: &models.PreferenceSavedButRemoteSyncNotQueuedError{
			Err: fmt.Errorf("preference queue is full"),
		},
	}

	req := httptest.NewRequest(http.MethodPost, "/api/user/prefs", strings.NewReader(`{}`))
	rec := httptest.NewRecorder()

	h := &Handler{}
	h.UserPrefsHandler(rec, req, nil, &models.User{}, provider)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d; body: %s", rec.Code, http.StatusServiceUnavailable, rec.Body.String())
	}
	if !provider.recordPreferencesCall {
		t.Fatal("RecordPreferences was not called")
	}
	if !strings.Contains(rec.Body.String(), "preference saved locally") {
		t.Errorf("response does not explain that preferences were saved locally: %s", rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "remote synchronization was not queued") {
		t.Errorf("response does not explain that remote synchronization was not queued: %s", rec.Body.String())
	}
}

type readBackSpyProvider struct {
	*models.DefaultLocalProvider
	readCalls int
	readErr   error
}

func (p *readBackSpyProvider) ReadFromPersister(userID string) (*models.Preference, error) {
	p.readCalls++
	if p.readErr != nil {
		return nil, p.readErr
	}
	return p.DefaultLocalProvider.ReadFromPersister(userID)
}

func TestUserPrefsHandlerReturnsFreshUpdatedAtWithoutMutatingInput(t *testing.T) {
	staleTime := time.Date(2025, time.January, 15, 10, 30, 0, 0, time.UTC)

	tests := []struct {
		name              string
		initialUpdatedAt  time.Time
		expectedUpdatedAt time.Time
	}{
		{
			name:              "zero initial updatedAt",
			initialUpdatedAt:  time.Time{},
			expectedUpdatedAt: time.Time{},
		},
		{
			name:              "stale initial updatedAt",
			initialUpdatedAt:  staleTime,
			expectedUpdatedAt: staleTime,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			persister, err := models.NewMapPreferencePersister()
			if err != nil {
				t.Fatalf("NewMapPreferencePersister() error = %v", err)
			}
			provider := &readBackSpyProvider{
				DefaultLocalProvider: &models.DefaultLocalProvider{MapPreferencePersister: persister},
				readErr:              fmt.Errorf("should not read back after write"),
			}
			user := &models.User{ID: uuid.Must(uuid.NewV4())}
			submitted := &models.Preference{
				AnonymousUsageStats:  true,
				AnonymousPerfResults: true,
				UpdatedAt:            tc.initialUpdatedAt,
			}

			req := httptest.NewRequest(http.MethodPost, "/api/user/prefs", strings.NewReader(`{"anonymousUsageStats":false}`))
			rec := httptest.NewRecorder()
			h := newTestHandler(t, map[string]models.Provider{}, "")

			startedAt := time.Now()
			h.UserPrefsHandler(rec, req, submitted, user, provider)
			finishedAt := time.Now()

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200; body: %s", rec.Code, rec.Body.String())
			}
			if provider.readCalls != 0 {
				t.Errorf("ReadFromPersister called %d times after RecordPreferences, want 0", provider.readCalls)
			}

			var respPref models.Preference
			if err := json.NewDecoder(rec.Body).Decode(&respPref); err != nil {
				t.Fatalf("decode response: %v", err)
			}

			if respPref.AnonymousUsageStats {
				t.Error("expected response anonymousUsageStats to be false")
			}
			if respPref.UpdatedAt.IsZero() {
				t.Fatal("expected response updatedAt to be set")
			}
			if respPref.UpdatedAt.Before(startedAt) || respPref.UpdatedAt.After(finishedAt) {
				t.Errorf("response updatedAt = %v, want between %v and %v", respPref.UpdatedAt, startedAt, finishedAt)
			}

			persisted, err := persister.ReadFromPersister(user.ID.String())
			if err != nil {
				t.Fatalf("ReadFromPersister() error = %v", err)
			}
			if persisted.UpdatedAt.Before(startedAt) || persisted.UpdatedAt.After(finishedAt) {
				t.Errorf("persisted updatedAt = %v, want between %v and %v", persisted.UpdatedAt, startedAt, finishedAt)
			}
			if !submitted.UpdatedAt.Equal(tc.expectedUpdatedAt) {
				t.Errorf("submitted UpdatedAt mutated to %v, want %v", submitted.UpdatedAt, tc.expectedUpdatedAt)
			}
		})
	}
}

func TestUserHandlers_NilAndTypedNilProvider(t *testing.T) {
	const testUserID = "00000000-0000-0000-0000-000000000001"
	var localNil *models.DefaultLocalProvider
	var remoteNil *models.RemoteProvider

	providers := []struct {
		name     string
		provider models.Provider
	}{
		{name: "untyped nil", provider: nil},
		{name: "typed-nil DefaultLocalProvider", provider: localNil},
		{name: "typed-nil RemoteProvider", provider: remoteNil},
	}

	handlers := []struct {
		name string
		make func(t *testing.T) *Handler
	}{
		{name: "initialized handler", make: func(t *testing.T) *Handler { return newTestHandler(t, map[string]models.Provider{}, "") }},
		{name: "nil logger", make: func(*testing.T) *Handler { return &Handler{config: &models.HandlerConfig{}} }},
		{name: "nil handler", make: func(*testing.T) *Handler { return nil }},
	}

	userCalls := []struct {
		name string
		call func(h *Handler, w http.ResponseWriter, r *http.Request, p models.Provider)
		req  func() *http.Request
	}{
		{
			name: "GetUserByIDHandler",
			req: func() *http.Request {
				r := httptest.NewRequest(http.MethodGet, "/api/user/profile/"+testUserID, nil)
				return mux.SetURLVars(r, map[string]string{"id": testUserID})
			},
			call: func(h *Handler, w http.ResponseWriter, r *http.Request, p models.Provider) {
				h.GetUserByIDHandler(w, r, nil, nil, p)
			},
		},
		{
			name: "GetUsers",
			req: func() *http.Request {
				r := httptest.NewRequest(http.MethodGet, "/api/user", nil)
				return r.WithContext(context.WithValue(r.Context(), models.TokenCtxKey, "test-token"))
			},
			call: func(h *Handler, w http.ResponseWriter, r *http.Request, p models.Provider) {
				h.GetUsers(w, r, nil, nil, p)
			},
		},
		{
			name: "UserPrefsHandler POST",
			req: func() *http.Request {
				return httptest.NewRequest(http.MethodPost, "/api/user/prefs", strings.NewReader(`{}`))
			},
			call: func(h *Handler, w http.ResponseWriter, r *http.Request, p models.Provider) {
				h.UserPrefsHandler(w, r, nil, nil, p)
			},
		},
		{
			name: "ShareDesignHandler",
			req: func() *http.Request {
				return httptest.NewRequest(http.MethodPost, "/api/user/design/share", nil)
			},
			call: func(h *Handler, w http.ResponseWriter, r *http.Request, p models.Provider) {
				h.ShareDesignHandler(w, r, nil, nil, p)
			},
		},
		{
			name: "ShareFilterHandler",
			req: func() *http.Request {
				return httptest.NewRequest(http.MethodPost, "/api/user/filter/share", nil)
			},
			call: func(h *Handler, w http.ResponseWriter, r *http.Request, p models.Provider) {
				h.ShareFilterHandler(w, r, nil, nil, p)
			},
		},
	}

	for _, tc := range userCalls {
		for _, p := range providers {
			for _, hc := range handlers {
				t.Run(tc.name+"/"+p.name+"/"+hc.name, func(t *testing.T) {
					h := hc.make(t)
					rec := httptest.NewRecorder()
					func() {
						defer func() {
							if r := recover(); r != nil {
								t.Fatalf("handler panicked: %v", r)
							}
						}()
						tc.call(h, rec, tc.req(), p.provider)
					}()
					if rec.Code != http.StatusInternalServerError {
						t.Fatalf("status = %d, want %d (body=%q)", rec.Code, http.StatusInternalServerError, rec.Body.String())
					}
					decoded := decodeErrorBody(t, rec.Body.Bytes())
					if decoded.Code != ErrNilProviderCode {
						t.Fatalf("code = %q, want %q (body=%q)", decoded.Code, ErrNilProviderCode, rec.Body.String())
					}
				})
			}
		}
	}

	// UserPrefsHandler GET returns cached preferences without invoking the provider.
	for _, p := range providers {
		t.Run("UserPrefsHandler GET/"+p.name, func(t *testing.T) {
			h := newTestHandler(t, map[string]models.Provider{}, "")
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, "/api/user/prefs", nil)
			h.UserPrefsHandler(rec, req, &models.Preference{AnonymousUsageStats: true}, nil, p.provider)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d (body=%q)", rec.Code, http.StatusOK, rec.Body.String())
			}
			var got models.Preference
			if err := json.NewDecoder(rec.Body).Decode(&got); err != nil {
				t.Fatalf("decode response: %v", err)
			}
			if !got.AnonymousUsageStats {
				t.Error("expected cached anonymousUsageStats to be true")
			}
		})
	}
}

func TestUserHandlers_NilLogger_Safe(t *testing.T) {
	const testUserID = "00000000-0000-0000-0000-000000000001"
	h := &Handler{config: &models.HandlerConfig{}}
	failingProvider := &userSpyProvider{
		DefaultLocalProvider: &models.DefaultLocalProvider{},
		err:                  fmt.Errorf("upstream failed"),
		recordPreferencesErr: fmt.Errorf("persist failed"),
	}
	failingProvider.Initialize()

	t.Run("GetUserByIDHandler invalid UUID", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/user/profile/bad-uuid", nil)
		req = mux.SetURLVars(req, map[string]string{"id": "bad-uuid"})
		rec := httptest.NewRecorder()
		h.GetUserByIDHandler(rec, req, nil, nil, failingProvider)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadRequest)
		}
	})

	t.Run("GetUserByIDHandler provider error", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/user/profile/"+testUserID, nil)
		req = mux.SetURLVars(req, map[string]string{"id": testUserID})
		rec := httptest.NewRecorder()
		h.GetUserByIDHandler(rec, req, nil, nil, failingProvider)
		if rec.Code != http.StatusBadGateway {
			t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadGateway)
		}
	})

	t.Run("GetUsers missing token", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/user", nil)
		rec := httptest.NewRecorder()
		h.GetUsers(rec, req, nil, nil, failingProvider)
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
		}
	})

	t.Run("UserPrefsHandler POST provider error", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/user/prefs", strings.NewReader(`{"anonymousUsageStats":false}`))
		rec := httptest.NewRecorder()
		h.UserPrefsHandler(rec, req, nil, &models.User{ID: uuid.Must(uuid.NewV4())}, failingProvider)
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
		}
	})

	t.Run("ShareDesignHandler invalid provider request", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/user/design/share", nil)
		rec := httptest.NewRecorder()
		h.ShareDesignHandler(rec, req, nil, nil, failingProvider)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want %d (body=%q)", rec.Code, http.StatusForbidden, rec.Body.String())
		}
	})

	t.Run("ShareFilterHandler invalid provider request", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/user/filter/share", nil)
		rec := httptest.NewRecorder()
		h.ShareFilterHandler(rec, req, nil, nil, failingProvider)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want %d (body=%q)", rec.Code, http.StatusForbidden, rec.Body.String())
		}
	})
}

func TestUserPrefsHandler_LoadTestDurationValidation(t *testing.T) {
	h := newTestHandler(t, map[string]models.Provider{}, "")
	user := &models.User{ID: uuid.Must(uuid.NewV4())}

	for _, tc := range []struct {
		name          string
		savedDuration string
		body          string
		wantStatus    int
		wantSaved     bool
		wantDuration  string
	}{
		{name: "zero duration rejected", body: `{"loadTestPrefs":{"t":"0s"}}`, wantStatus: http.StatusBadRequest, wantSaved: false},
		{name: "negative seconds rejected", body: `{"loadTestPrefs":{"t":"-10s"}}`, wantStatus: http.StatusBadRequest, wantSaved: false},
		{name: "negative minutes rejected", body: `{"loadTestPrefs":{"t":"-1m"}}`, wantStatus: http.StatusBadRequest, wantSaved: false},
		{name: "positive duration accepted", body: `{"loadTestPrefs":{"t":"10s"}}`, wantStatus: http.StatusOK, wantSaved: true, wantDuration: "10s"},
		{name: "unrelated update preserves saved zero duration", savedDuration: "0s", body: `{"anonymousUsageStats":false}`, wantStatus: http.StatusOK, wantSaved: true, wantDuration: "0s"},
		{name: "unrelated update preserves saved negative duration", savedDuration: "-10s", body: `{"anonymousUsageStats":false}`, wantStatus: http.StatusOK, wantSaved: true, wantDuration: "-10s"},
		{name: "unchanged saved zero duration accepted when editing other load test fields", savedDuration: "0s", body: `{"loadTestPrefs":{"qps":20,"c":5,"t":"0s","gen":"fortio"}}`, wantStatus: http.StatusOK, wantSaved: true, wantDuration: "0s"},
		{name: "changing saved positive duration to zero rejected", savedDuration: "30s", body: `{"loadTestPrefs":{"t":"0s"}}`, wantStatus: http.StatusBadRequest, wantSaved: false},
		{name: "changing saved zero duration to different zero representation rejected", savedDuration: "0s", body: `{"loadTestPrefs":{"t":"0m"}}`, wantStatus: http.StatusBadRequest, wantSaved: false},
		{name: "changing saved zero duration to negative rejected", savedDuration: "0s", body: `{"loadTestPrefs":{"t":"-10s"}}`, wantStatus: http.StatusBadRequest, wantSaved: false},
		{name: "updating saved zero duration to positive accepted", savedDuration: "0s", body: `{"loadTestPrefs":{"t":"10s"}}`, wantStatus: http.StatusOK, wantSaved: true, wantDuration: "10s"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var saved *models.Preference
			if tc.savedDuration != "" {
				saved = &models.Preference{
					AnonymousUsageStats: true,
					LoadTestPreferences: &models.LoadTestPreferences{
						ConcurrentRequests: 5,
						QueriesPerSecond:   10,
						Duration:           tc.savedDuration,
						LoadGenerator:      models.FortioLG.Name(),
					},
				}
			}
			provider := &userSpyProvider{}
			req := httptest.NewRequest(http.MethodPost, "/api/user/prefs", strings.NewReader(tc.body))
			rec := httptest.NewRecorder()

			h.UserPrefsHandler(rec, req, saved, user, provider)

			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d (body=%q)", rec.Code, tc.wantStatus, rec.Body.String())
			}
			if provider.recordPreferencesCall != tc.wantSaved {
				t.Fatalf("recordPreferencesCall = %v, want %v", provider.recordPreferencesCall, tc.wantSaved)
			}
			if tc.wantStatus == http.StatusBadRequest {
				errBody := decodeErrorBody(t, rec.Body.Bytes())
				if errBody.Code != ErrSavingUserPreferenceCode {
					t.Fatalf("error code = %q, want %q", errBody.Code, ErrSavingUserPreferenceCode)
				}
				if saved != nil && saved.LoadTestPreferences.Duration != tc.savedDuration {
					t.Fatalf("saved duration mutated to %q, want %q", saved.LoadTestPreferences.Duration, tc.savedDuration)
				}
				return
			}
			var got models.Preference
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatalf("decode response: %v", err)
			}
			if got.LoadTestPreferences == nil || got.LoadTestPreferences.Duration != tc.wantDuration {
				t.Fatalf("response loadTestPrefs = %+v, want duration %q", got.LoadTestPreferences, tc.wantDuration)
			}
		})
	}
}

func TestUserPrefsHandler_RejectedDurationDoesNotMutateSavedPreferenceMaps(t *testing.T) {
	h := newTestHandler(t, map[string]models.Provider{}, "")
	user := &models.User{ID: uuid.Must(uuid.NewV4())}
	saved := &models.Preference{
		AnonymousUsageStats: true,
		LoadTestPreferences: &models.LoadTestPreferences{
			ConcurrentRequests: 5,
			QueriesPerSecond:   10,
			Duration:           "30s",
			LoadGenerator:      models.FortioLG.Name(),
		},
		SelectedWorkspaceForOrganizations: map[string]string{
			"org-1": "old-workspace",
		},
		DashboardPreferences: map[string]interface{}{
			"theme": "light",
		},
	}
	provider := &userSpyProvider{}

	body := `{"loadTestPrefs":{"t":"0s"},"selectedWorkspaceForOrganizations":{"org-1":"new-workspace"},"dashboardPreferences":{"theme":"dark"}}`
	req := httptest.NewRequest(http.MethodPost, "/api/user/prefs", strings.NewReader(body))
	rec := httptest.NewRecorder()

	h.UserPrefsHandler(rec, req, saved, user, provider)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d (body=%q)", rec.Code, http.StatusBadRequest, rec.Body.String())
	}
	if provider.recordPreferencesCall {
		t.Fatalf("expected RecordPreferences not to be called on rejected duration update")
	}
	if saved.LoadTestPreferences.Duration != "30s" {
		t.Fatalf("saved duration mutated to %q, want %q", saved.LoadTestPreferences.Duration, "30s")
	}
	if got := saved.SelectedWorkspaceForOrganizations["org-1"]; got != "old-workspace" {
		t.Fatalf("saved selectedWorkspaceForOrganizations[org-1] mutated to %q, want %q", got, "old-workspace")
	}
	if got := saved.DashboardPreferences["theme"]; got != "light" {
		t.Fatalf("saved dashboardPreferences[theme] mutated to %v, want %q", got, "light")
	}
}
