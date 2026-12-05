package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/events"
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

// TestDeleteAdapterRemovesFromAdapterTracker verifies that deleteAdapter removes the adapter
// from both the preference slice and the runtime AdapterTracker to prevent resurrection on session sync.
func TestDeleteAdapterRemovesFromAdapterTracker(t *testing.T) {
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

	// Verify removal from AdapterTracker
	remainingInTracker := tracker.GetAdapters(context.Background())
	if len(remainingInTracker) != 1 {
		t.Fatalf("expected 1 remaining adapter in tracker, got %d", len(remainingInTracker))
	}
	if remainingInTracker[0].Location != "meshery-linkerd:10001" {
		t.Errorf("expected adapter in tracker to be meshery-linkerd:10001, got %q", remainingInTracker[0].Location)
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

// adapterEventsProvider records persisted events. Only the methods a failed adapter
// request reaches are implemented; any other call panics on the nil embedded Provider.
type adapterEventsProvider struct {
	models.Provider
	persisted []events.Event
}

func (p *adapterEventsProvider) GetProviderToken(_ *http.Request) (string, error) {
	return "test-token", nil
}

func (p *adapterEventsProvider) PersistEvent(event events.Event, _ string) (models.PersistedEvent, error) {
	p.persisted = append(p.persisted, event)
	return models.PersistedEvent{Event: &event, Disposition: models.EventCreated}, nil
}

// TestMeshAdapterConfigHandlerRecordsDisconnectFailure verifies that a failed disconnect is
// recorded as an error event for the user, so it shows in the notification center.
func TestMeshAdapterConfigHandlerRecordsDisconnectFailure(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}

	h := &Handler{config: &models.HandlerConfig{AdapterTracker: newMockAdaptersTracker()}, log: log}
	provider := &adapterEventsProvider{}
	user := &models.User{ID: uuid.Must(uuid.NewV4())}
	prefObj := &models.Preference{MeshAdapters: []*models.Adapter{}}

	req := httptest.NewRequest(http.MethodDelete, "/api/system/adapter/manage?adapter=localhost:10000", nil)
	rec := httptest.NewRecorder()
	h.MeshAdapterConfigHandler(rec, req, prefObj, user, provider)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected status %d, got %d", http.StatusBadRequest, rec.Code)
	}
	if len(provider.persisted) != 1 {
		t.Fatalf("expected 1 persisted event, got %d", len(provider.persisted))
	}
	event := provider.persisted[0]
	if event.Category != "adapter" || event.Action != "disconnect" || event.Severity != events.Error {
		t.Errorf("unexpected event category/action/severity: %q/%q/%q", event.Category, event.Action, event.Severity)
	}
	if event.Owner == nil || fmt.Sprint(*event.Owner) != user.ID.String() {
		t.Errorf("expected event owned by %s, got %v", user.ID, event.Owner)
	}
	if !strings.Contains(event.Description, "localhost:10000") {
		t.Errorf("expected description to name the adapter, got %q", event.Description)
	}
}

// TestMeshAdapterConfigHandlerRecordsConnectFailureReason verifies that a failed connect
// stores the same MeshKit error as the HTTP response, in the schemas EventError shape, and
// that the gRPC reason survives JSON serialization instead of becoming an empty object.
func TestMeshAdapterConfigHandlerRecordsConnectFailureReason(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}

	h := &Handler{config: &models.HandlerConfig{AdapterTracker: newMockAdaptersTracker()}, log: log}
	provider := &adapterEventsProvider{}
	user := &models.User{ID: uuid.Must(uuid.NewV4())}
	prefObj := &models.Preference{MeshAdapters: []*models.Adapter{}}

	// Nothing listens on port 1, so the adapter's SupportedOperations call fails
	// with a gRPC Unavailable status.
	form := url.Values{"meshLocationURL": {"127.0.0.1:1"}}
	req := httptest.NewRequest(http.MethodPost, "/api/system/adapter/manage", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	h.MeshAdapterConfigHandler(rec, req, prefObj, user, provider)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected status %d, got %d", http.StatusInternalServerError, rec.Code)
	}
	if len(provider.persisted) != 1 {
		t.Fatalf("expected 1 persisted event, got %d", len(provider.persisted))
	}
	event := provider.persisted[0]
	if event.Action != "connect" || event.Severity != events.Error {
		t.Errorf("unexpected event action/severity: %q/%q", event.Action, event.Severity)
	}
	if _, ok := event.Metadata[events.MetadataErrorKey].(events.EventError); !ok {
		t.Fatalf("metadata.error is %T, want events.EventError", event.Metadata[events.MetadataErrorKey])
	}

	raw, err := json.Marshal(event)
	if err != nil {
		t.Fatalf("marshal event: %v", err)
	}
	var wire struct {
		Metadata struct {
			Error struct {
				Code            string `json:"code"`
				LongDescription string `json:"longDescription"`
			} `json:"error"`
		} `json:"metadata"`
	}
	if err := json.Unmarshal(raw, &wire); err != nil {
		t.Fatalf("unmarshal event: %v", err)
	}
	if wire.Metadata.Error.Code != ErrRetrieveDataCode {
		t.Errorf("expected metadata.error.code %q, got %q in %s", ErrRetrieveDataCode, wire.Metadata.Error.Code, raw)
	}
	if !strings.Contains(wire.Metadata.Error.LongDescription, "Unavailable") {
		t.Errorf("expected the gRPC reason in metadata.error.longDescription, got %s", raw)
	}
}

// failingPreferencesProvider is an adapterEventsProvider whose preference save fails.
type failingPreferencesProvider struct {
	adapterEventsProvider
}

func (p *failingPreferencesProvider) RecordPreferences(_ *http.Request, _ string, _ *models.Preference) error {
	return fmt.Errorf("preference store unavailable")
}

// TestMeshAdapterConfigHandlerRecordsPreferenceSaveFailure verifies that when the adapter is
// removed but saving the preferences fails, the failed disconnect is still recorded as an
// error event carrying the ErrRecordPreferences code, not only returned as HTTP 500.
func TestMeshAdapterConfigHandlerRecordsPreferenceSaveFailure(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}

	adapter := models.Adapter{Location: "localhost:10000", Name: "meshery-istio"}
	h := &Handler{config: &models.HandlerConfig{AdapterTracker: newMockAdaptersTracker(adapter)}, log: log}
	provider := &failingPreferencesProvider{}
	user := &models.User{ID: uuid.Must(uuid.NewV4())}
	prefObj := &models.Preference{MeshAdapters: []*models.Adapter{&adapter}}

	req := httptest.NewRequest(http.MethodDelete, "/api/system/adapter/manage?adapter=localhost:10000", nil)
	rec := httptest.NewRecorder()
	h.MeshAdapterConfigHandler(rec, req, prefObj, user, provider)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected status %d, got %d", http.StatusInternalServerError, rec.Code)
	}
	if len(provider.persisted) != 1 {
		t.Fatalf("expected 1 persisted event, got %d", len(provider.persisted))
	}
	event := provider.persisted[0]
	if event.Action != "disconnect" || event.Severity != events.Error {
		t.Errorf("unexpected event action/severity: %q/%q", event.Action, event.Severity)
	}
	if !strings.Contains(event.Description, "localhost:10000") {
		t.Errorf("expected description to name the adapter, got %q", event.Description)
	}
	stored, ok := event.Metadata[events.MetadataErrorKey].(events.EventError)
	if !ok {
		t.Fatalf("metadata.error is %T, want events.EventError", event.Metadata[events.MetadataErrorKey])
	}
	if stored.Code != ErrRecordPreferencesCode {
		t.Errorf("expected metadata.error code %q, got %q", ErrRecordPreferencesCode, stored.Code)
	}
}

// TestPublishAdapterFailureWithoutUserRecordsNothing verifies that a request with no user
// (and so no owner for the event) does not persist an ownerless event.
func TestPublishAdapterFailureWithoutUserRecordsNothing(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}
	h := &Handler{config: &models.HandlerConfig{}, log: log}
	provider := &adapterEventsProvider{}
	req := httptest.NewRequest(http.MethodPost, "/api/system/adapter/manage", nil)

	h.publishAdapterFailure(req, provider, nil, "connect", "Unable to connect the adapter at localhost:10000", fmt.Errorf("unreachable"))

	if len(provider.persisted) != 0 {
		t.Errorf("expected no persisted events, got %d", len(provider.persisted))
	}
}
