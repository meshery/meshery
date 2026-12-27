package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/helpers"
	"github.com/meshery/meshery/server/models"
)

func TestSessionSyncHandlerReturnsFreshUpdatedAtWithoutMutatingInput(t *testing.T) {
	staleTime := time.Date(2025, time.January, 15, 10, 30, 0, 0, time.UTC)

	tests := []struct {
		name             string
		initialUpdatedAt time.Time
	}{
		{
			name:             "zero initial updatedAt",
			initialUpdatedAt: time.Time{},
		},
		{
			name:             "stale initial updatedAt",
			initialUpdatedAt: staleTime,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			persister, err := models.NewMapPreferencePersister()
			if err != nil {
				t.Fatalf("NewMapPreferencePersister() error = %v", err)
			}
			provider := &models.DefaultLocalProvider{MapPreferencePersister: persister}
			h := &Handler{
				config: &models.HandlerConfig{AdapterTracker: helpers.NewAdaptersTracker(nil)},
				log:    newTestLogger(t),
			}
			user := &models.User{ID: uuid.Must(uuid.NewV4())}
			submitted := &models.Preference{
				AnonymousUsageStats:  true,
				AnonymousPerfResults: true,
				UpdatedAt:            tc.initialUpdatedAt,
			}

			req := httptest.NewRequest(http.MethodGet, "/api/system/sync", nil)
			rec := httptest.NewRecorder()

			startedAt := time.Now()
			h.SessionSyncHandler(rec, req, submitted, user, provider)
			finishedAt := time.Now()

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200; body: %s", rec.Code, rec.Body.String())
			}

			var respPref models.Preference
			if err := json.NewDecoder(rec.Body).Decode(&respPref); err != nil {
				t.Fatalf("decode response: %v", err)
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
			if !submitted.UpdatedAt.Equal(tc.initialUpdatedAt) {
				t.Errorf("submitted UpdatedAt mutated to %v, want %v", submitted.UpdatedAt, tc.initialUpdatedAt)
			}
		})
	}
}

func TestSessionSyncHandlerPreservesInputWhenRecordPreferencesFails(t *testing.T) {
	staleTime := time.Date(2025, time.January, 15, 10, 30, 0, 0, time.UTC)

	provider := &userSpyProvider{
		DefaultLocalProvider: &models.DefaultLocalProvider{},
		recordPreferencesErr: fmt.Errorf("persist failed"),
	}
	h := &Handler{
		config: &models.HandlerConfig{AdapterTracker: helpers.NewAdaptersTracker(nil)},
		log:    newTestLogger(t),
	}
	user := &models.User{ID: uuid.Must(uuid.NewV4())}
	submitted := &models.Preference{
		AnonymousUsageStats: true,
		UpdatedAt:           staleTime,
	}

	req := httptest.NewRequest(http.MethodGet, "/api/system/sync", nil)
	rec := httptest.NewRecorder()

	h.SessionSyncHandler(rec, req, submitted, user, provider)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body: %s", rec.Code, rec.Body.String())
	}
	if !provider.recordPreferencesCall {
		t.Fatal("RecordPreferences was not called")
	}

	var respPref models.Preference
	if err := json.NewDecoder(rec.Body).Decode(&respPref); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !respPref.UpdatedAt.Equal(staleTime) {
		t.Errorf("response updatedAt = %v, want unchanged %v on failed save", respPref.UpdatedAt, staleTime)
	}
	if !submitted.UpdatedAt.Equal(staleTime) {
		t.Errorf("submitted UpdatedAt mutated to %v, want %v", submitted.UpdatedAt, staleTime)
	}
}

func TestSessionSyncHandlerSetsJSONContentType(t *testing.T) {
	persister, err := models.NewMapPreferencePersister()
	if err != nil {
		t.Fatalf("NewMapPreferencePersister() error = %v", err)
	}
	provider := &models.DefaultLocalProvider{MapPreferencePersister: persister}
	h := &Handler{
		config: &models.HandlerConfig{AdapterTracker: helpers.NewAdaptersTracker(nil)},
		log:    newTestLogger(t),
	}
	user := &models.User{ID: uuid.Must(uuid.NewV4())}
	submitted := &models.Preference{}

	req := httptest.NewRequest(http.MethodGet, "/api/system/sync", nil)
	rec := httptest.NewRecorder()

	h.SessionSyncHandler(rec, req, submitted, user, provider)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body: %s", rec.Code, rec.Body.String())
	}
	if got := rec.Result().Header.Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type = %q, want %q", got, "application/json")
	}
}
