package handlers

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/logger"
)

// errYamlMarshal is a test fixture that implements yaml.Marshaler and returns an error.
type errYamlMarshal struct{}

func (errYamlMarshal) MarshalYAML() (interface{}, error) {
	return nil, fmt.Errorf("forced yaml marshal error for test")
}

// mockAdaptersTracker is an in-memory implementation of models.AdaptersTrackerInterface for testing.
type mockAdaptersTracker struct {
	mu       sync.Mutex
	adapters map[string]models.Adapter
}

func newMockAdaptersTracker(initial ...models.Adapter) *mockAdaptersTracker {
	m := &mockAdaptersTracker{
		adapters: make(map[string]models.Adapter),
	}
	for _, a := range initial {
		m.adapters[a.Location] = a
	}
	return m
}

func (m *mockAdaptersTracker) AddAdapter(_ context.Context, adapter models.Adapter) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.adapters[adapter.Location] = adapter
}

func (m *mockAdaptersTracker) RemoveAdapter(_ context.Context, adapter models.Adapter) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.adapters, adapter.Location)
}

func (m *mockAdaptersTracker) GetAdapters(_ context.Context) []models.Adapter {
	m.mu.Lock()
	defer m.mu.Unlock()
	res := make([]models.Adapter, 0, len(m.adapters))
	for _, a := range m.adapters {
		res = append(res, a)
	}
	return res
}

func (m *mockAdaptersTracker) DeployAdapter(_ context.Context, _ models.Adapter) error {
	return nil
}

func (m *mockAdaptersTracker) UndeployAdapter(_ context.Context, _ models.Adapter) error {
	return nil
}

// TestDeleteAdapterOnlyUpdatesPreferenceSlice verifies that deleteAdapter
// calculates the preference update without mutating the runtime tracker.
func TestDeleteAdapterOnlyUpdatesPreferenceSlice(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}

	adapterA := &models.Adapter{
		Location: "meshery-istio:10000",
		Name:     "meshery-istio",
	}
	adapterB := &models.Adapter{
		Location: "meshery-linkerd:10001",
		Name:     "meshery-linkerd",
	}
	tracker := newMockAdaptersTracker(*adapterA, *adapterB)

	h := &Handler{
		config: &models.HandlerConfig{AdapterTracker: tracker},
		log:    log,
	}

	req := httptest.NewRequest(http.MethodDelete,
		"/api/system/adapter/manage?adapter=meshery-istio:10000", nil)
	rec := httptest.NewRecorder()

	updatedAdapters, err := h.deleteAdapter([]*models.Adapter{adapterA, adapterB}, rec, req)
	if err != nil {
		t.Fatalf("deleteAdapter failed unexpectedly: %v", err)
	}
	if len(updatedAdapters) != 1 || updatedAdapters[0].Location != adapterB.Location {
		t.Fatalf("unexpected updated preference adapters: %#v", updatedAdapters)
	}

	// Tracker mutation is intentionally deferred until RecordPreferences succeeds
	// or returns the typed local-save/remote-queue failure.
	tracked := tracker.GetAdapters(context.Background())
	if len(tracked) != 2 {
		t.Fatalf("deleteAdapter changed tracker; expected 2 entries, got %d", len(tracked))
	}

	reqMissing := httptest.NewRequest(http.MethodDelete,
		"/api/system/adapter/manage?adapter=non-existent:9999", nil)
	recMissing := httptest.NewRecorder()

	_, err = h.deleteAdapter(updatedAdapters, recMissing, reqMissing)
	if err != ErrValidAdapter {
		t.Errorf("expected ErrValidAdapter for missing adapter, got %v", err)
	}
	if recMissing.Code != http.StatusBadRequest {
		t.Errorf("expected status %d for missing adapter, got %d", http.StatusBadRequest, recMissing.Code)
	}
	if got := len(tracker.GetAdapters(context.Background())); got != 2 {
		t.Errorf("missing-adapter request changed tracker; expected 2 entries, got %d", got)
	}
}

type meshAdapterRecordPreferencesProvider struct {
	models.Provider
	recordErr        error
	recordCalls      int
	recordedAdapters []*models.Adapter
}

func (p *meshAdapterRecordPreferencesProvider) RecordPreferences(
	_ *http.Request,
	_ string,
	data *models.Preference,
) error {
	p.recordCalls++
	p.recordedAdapters = append([]*models.Adapter(nil), data.MeshAdapters...)
	return p.recordErr
}

// TestMeshAdapterConfigHandlerTrackerReconciliation verifies tracker changes
// happen only after successful local persistence, including typed partial success.
func TestMeshAdapterConfigHandlerTrackerReconciliation(t *testing.T) {
	tests := []struct {
		name                 string
		preferenceHasAdapter bool
		trackerHasAdapter    bool
		recordErr            error
		wantStatus           int
		wantTracked          bool
		wantRecordCalls      int
	}{
		{
			name:                 "successful deletion",
			preferenceHasAdapter: true,
			trackerHasAdapter:    true,
			wantStatus:           http.StatusOK,
			wantTracked:          false,
			wantRecordCalls:      1,
		},
		{
			name:                 "local persistence failure keeps tracker entry",
			preferenceHasAdapter: true,
			trackerHasAdapter:    true,
			recordErr:            fmt.Errorf("local persistence failed"),
			wantStatus:           http.StatusInternalServerError,
			wantTracked:          true,
			wantRecordCalls:      1,
		},
		{
			name:                 "remote queue failure after local save removes tracker entry",
			preferenceHasAdapter: true,
			trackerHasAdapter:    true,
			recordErr: &models.PreferenceSavedButRemoteSyncNotQueuedError{
				Err: fmt.Errorf("remote queue full"),
			},
			wantStatus:      http.StatusInternalServerError,
			wantTracked:     false,
			wantRecordCalls: 1,
		},
		{
			name:                 "retry after preference deletion was already saved",
			preferenceHasAdapter: false,
			trackerHasAdapter:    true,
			wantStatus:           http.StatusOK,
			wantTracked:          false,
			wantRecordCalls:      1,
		},
		{
			name:                 "unknown adapter is rejected",
			preferenceHasAdapter: false,
			trackerHasAdapter:    false,
			wantStatus:           http.StatusBadRequest,
			wantTracked:          false,
			wantRecordCalls:      0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			log, err := logger.New("test", logger.Options{})
			if err != nil {
				t.Fatalf("failed to create logger: %v", err)
			}

			adapter := &models.Adapter{
				Location: "meshery-istio:10000",
				Name:     "meshery-istio",
			}

			var preferenceAdapters []*models.Adapter
			if tt.preferenceHasAdapter {
				preferenceAdapters = []*models.Adapter{adapter}
			}

			var initialTracked []models.Adapter
			if tt.trackerHasAdapter {
				initialTracked = append(initialTracked, *adapter)
			}
			tracker := newMockAdaptersTracker(initialTracked...)

			provider := &meshAdapterRecordPreferencesProvider{
				recordErr: tt.recordErr,
			}

			h := &Handler{
				config: &models.HandlerConfig{AdapterTracker: tracker},
				log:    log,
			}

			prefObj := &models.Preference{MeshAdapters: preferenceAdapters}
			user := &models.User{}
			req := httptest.NewRequest(http.MethodDelete,
				"/api/system/adapter/manage?adapter="+adapter.Location, nil)
			rec := httptest.NewRecorder()

			h.MeshAdapterConfigHandler(rec, req, prefObj, user, provider)

			if rec.Code != tt.wantStatus {
				t.Errorf("status = %d, want %d; body = %q", rec.Code, tt.wantStatus, rec.Body.String())
			}
			if got := len(tracker.GetAdapters(context.Background())) > 0; got != tt.wantTracked {
				t.Errorf("adapter tracked = %t, want %t", got, tt.wantTracked)
			}
			if provider.recordCalls != tt.wantRecordCalls {
				t.Errorf("RecordPreferences calls = %d, want %d", provider.recordCalls, tt.wantRecordCalls)
			}
			if tt.wantRecordCalls > 0 && len(provider.recordedAdapters) != 0 {
				t.Errorf("RecordPreferences received %d adapters, want deletion reflected as an empty slice",
					len(provider.recordedAdapters))
			}
		})
	}
}

// TestMeshOpsHandlerFailsGracefullyOnInvalidKubeConfig verifies that MeshOpsHandler writes an
// error response when generating a kubeconfig fails, instead of returning an empty unwritten HTTP response.
func TestMeshOpsHandlerFailsGracefullyOnInvalidKubeConfig(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}

	adapter := &models.Adapter{
		Location: "meshery-istio:10000",
		Name:     "meshery-istio",
	}

	h := &Handler{
		config: &models.HandlerConfig{
			AdapterTracker: newMockAdaptersTracker(*adapter),
		},
		log: log,
	}

	prefObj := &models.Preference{
		MeshAdapters: []*models.Adapter{adapter},
	}
	user := &models.User{
		FirstName: "test",
	}

	form := url.Values{}
	form.Set("adapter", "meshery-istio:10000")
	form.Set("query", "test-op")

	req := httptest.NewRequest(http.MethodPost, "/api/system/adapter/operation", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	// Inject a context with errYamlMarshal so GenerateKubeConfig returns ErrMarshal without panicking
	invalidCluster := models.K8sContext{
		Name: "broken-cluster",
		Cluster: map[string]interface{}{
			"unmarshalable": errYamlMarshal{},
		},
	}
	ctx := context.WithValue(req.Context(), models.KubeClustersKey, []models.K8sContext{invalidCluster})
	req = req.WithContext(ctx)

	rec := httptest.NewRecorder()

	h.MeshOpsHandler(rec, req, prefObj, user, &models.DefaultLocalProvider{})

	if rec.Code != http.StatusBadRequest {
		t.Errorf("expected HTTP %d on invalid kubeconfig, got %d", http.StatusBadRequest, rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "broken-cluster") && !strings.Contains(body, "kube config") {
		t.Errorf("expected error body to reference context or kube config error, got %q", body)
	}
}
