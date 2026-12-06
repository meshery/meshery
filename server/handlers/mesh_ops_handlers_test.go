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

// TestDeleteAdapterOnlyUpdatesPreferenceSlice verifies that deleteAdapter does
// not mutate the runtime tracker before preference persistence succeeds.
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
		config: &models.HandlerConfig{
			AdapterTracker: tracker,
		},
		log: log,
	}

	meshAdapters := []*models.Adapter{adapterA, adapterB}

	// Delete adapterA via DELETE request
	req := httptest.NewRequest(http.MethodDelete, "/api/system/adapter/manage?adapter=meshery-istio:10000", nil)
	rec := httptest.NewRecorder()

	updatedAdapters, err := h.deleteAdapter(meshAdapters, rec, req)
	if err != nil {
		t.Fatalf("deleteAdapter failed unexpectedly: %v", err)
	}

	// Verify slice removal
	if len(updatedAdapters) != 1 {
		t.Fatalf("expected 1 remaining adapter in slice, got %d", len(updatedAdapters))
	}
	if updatedAdapters[0].Location != "meshery-linkerd:10001" {
		t.Errorf("expected remaining adapter to be meshery-linkerd:10001, got %q", updatedAdapters[0].Location)
	}

	// deleteAdapter only prepares the new preference slice. The handler
	// removes the adapter from the tracker after persistence succeeds.
	remainingInTracker := tracker.GetAdapters(context.Background())
	if len(remainingInTracker) != 2 {
		t.Fatalf("expected tracker to retain both adapters before persistence, got %d", len(remainingInTracker))
	}

	// Verify non-existent adapter returns error and does not mutate tracker
	reqNonExistent := httptest.NewRequest(http.MethodDelete, "/api/system/adapter/manage?adapter=non-existent:9999", nil)
	recNonExistent := httptest.NewRecorder()

	_, err = h.deleteAdapter(updatedAdapters, recNonExistent, reqNonExistent)
	if err != ErrValidAdapter {
		t.Errorf("expected ErrValidAdapter for non-existent adapter, got %v", err)
	}
	if recNonExistent.Code != http.StatusBadRequest {
		t.Errorf("expected status %d for non-existent adapter, got %d", http.StatusBadRequest, recNonExistent.Code)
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

func TestMeshAdapterConfigHandlerDeleteUpdatesTrackerAfterPersistence(t *testing.T) {
	tests := []struct {
		name                 string
		recordPreferencesErr error
		wantStatus           int
		wantTrackerCount     int
		wantPreferenceCount  int
	}{
		{
			name:                "persistence succeeds",
			wantStatus:          http.StatusOK,
			wantTrackerCount:    1,
			wantPreferenceCount: 1,
		},
		{
			name:                 "persistence fails",
			recordPreferencesErr: fmt.Errorf("database write failed"),
			wantStatus:           http.StatusInternalServerError,
			wantTrackerCount:     2,
			wantPreferenceCount:  2,
		},
		{
			name: "remote sync is not queued after local save",
			recordPreferencesErr: &models.PreferenceSavedButRemoteSyncNotQueuedError{
				Err: fmt.Errorf("remote preference queue is full"),
			},
			wantStatus:          http.StatusServiceUnavailable,
			wantTrackerCount:    1,
			wantPreferenceCount: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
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
			provider := &userSpyProvider{
				DefaultLocalProvider: &models.DefaultLocalProvider{},
				recordPreferencesErr: tt.recordPreferencesErr,
			}
			pref := &models.Preference{
				MeshAdapters: []*models.Adapter{adapterA, adapterB},
			}
			user := &models.User{}

			req := httptest.NewRequest(
				http.MethodDelete,
				"/api/system/adapter/manage?adapter=meshery-istio:10000",
				nil,
			)
			rec := httptest.NewRecorder()

			h.MeshAdapterConfigHandler(rec, req, pref, user, provider)

			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d; body: %s", rec.Code, tt.wantStatus, rec.Body.String())
			}
			if !provider.recordPreferencesCall {
				t.Fatal("RecordPreferences was not called")
			}
			if got := len(tracker.GetAdapters(context.Background())); got != tt.wantTrackerCount {
				t.Errorf("tracker adapter count = %d, want %d", got, tt.wantTrackerCount)
			}
			if got := len(pref.MeshAdapters); got != tt.wantPreferenceCount {
				t.Errorf("preference adapter count = %d, want %d", got, tt.wantPreferenceCount)
			}
		})
	}
}
