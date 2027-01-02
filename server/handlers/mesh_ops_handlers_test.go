package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"time"
	"testing"

	"github.com/meshery/meshery/server/helpers"
	"github.com/meshery/meshery/server/meshes"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/logger"
	"github.com/spf13/viper"
	"google.golang.org/grpc"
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
			wantStatus:          http.StatusOK,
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

type testMeshServiceServer struct {
	meshes.UnimplementedMeshServiceServer
	name          string
	version       string
	gitSha        string
	applyRequests chan<- *meshes.ApplyRuleRequest
}

func (s *testMeshServiceServer) MeshName(context.Context, *meshes.MeshNameRequest) (*meshes.MeshNameResponse, error) {
	return &meshes.MeshNameResponse{Name: s.name}, nil
}

func (s *testMeshServiceServer) SupportedOperations(context.Context, *meshes.SupportedOperationsRequest) (*meshes.SupportedOperationsResponse, error) {
	return &meshes.SupportedOperationsResponse{
		Ops: []*meshes.SupportedOperation{
			{Key: "test-op", Value: "Test Op"},
		},
	}, nil
}

func (s *testMeshServiceServer) ComponentInfo(context.Context, *meshes.ComponentInfoRequest) (*meshes.ComponentInfoResponse, error) {
	return &meshes.ComponentInfoResponse{
		Name:    s.name,
		Version: s.version,
		GitSha:  s.gitSha,
	}, nil
}

func (s *testMeshServiceServer) ApplyOperation(_ context.Context, req *meshes.ApplyRuleRequest) (*meshes.ApplyRuleResponse, error) {
	if s.applyRequests != nil {
		s.applyRequests <- req
	}
	return &meshes.ApplyRuleResponse{OperationId: req.GetOperationId()}, nil
}

func (s *testMeshServiceServer) StreamEvents(*meshes.EventsRequest, grpc.ServerStreamingServer[meshes.EventsResponse]) error {
	return nil
}

func startTestMeshAdapterServer(t *testing.T, name, version, gitSha string) string {
	return startTestMeshAdapterServerWithApply(t, name, version, gitSha, nil)
}

func startTestMeshAdapterServerWithApply(t *testing.T, name, version, gitSha string, applyRequests chan<- *meshes.ApplyRuleRequest) string {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	srv := grpc.NewServer()
	meshes.RegisterMeshServiceServer(srv, &testMeshServiceServer{
		name:          name,
		version:       version,
		gitSha:        gitSha,
		applyRequests: applyRequests,
	})
	go func() {
		_ = srv.Serve(lis)
	}()
	t.Cleanup(func() {
		srv.Stop()
		_ = lis.Close()
	})
	return lis.Addr().String()
}

func TestMeshAdapterConfigHandlerPostUpdatesTrackerAfterPersistence(t *testing.T) {
	tests := []struct {
		name                 string
		recordPreferencesErr error
		nilTracker           bool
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
			wantTrackerCount:     0,
			wantPreferenceCount:  0,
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
		{
			name:                "nil adapter tracker does not panic",
			nilTracker:          true,
			wantStatus:          http.StatusOK,
			wantPreferenceCount: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			log, err := logger.New("test", logger.Options{})
			if err != nil {
				t.Fatalf("failed to create logger: %v", err)
			}

			adapterAddr := startTestMeshAdapterServer(t, "meshery-istio", "v1.0.0", "abc123")
			var tracker *mockAdaptersTracker
			cfg := &models.HandlerConfig{}
			if !tt.nilTracker {
				tracker = newMockAdaptersTracker()
				cfg.AdapterTracker = tracker
			}

			h := &Handler{
				config: cfg,
				log:    log,
			}
			provider := &userSpyProvider{
				DefaultLocalProvider: &models.DefaultLocalProvider{},
				recordPreferencesErr: tt.recordPreferencesErr,
			}
			pref := &models.Preference{}
			user := &models.User{}

			form := url.Values{}
			form.Set("meshLocationURL", adapterAddr)
			req := httptest.NewRequest(http.MethodPost, "/api/system/adapter/manage", strings.NewReader(form.Encode()))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			rec := httptest.NewRecorder()

			h.MeshAdapterConfigHandler(rec, req, pref, user, provider)

			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d; body: %s", rec.Code, tt.wantStatus, rec.Body.String())
			}
			if !provider.recordPreferencesCall {
				t.Fatal("RecordPreferences was not called")
			}
			if tracker != nil {
				if got := len(tracker.GetAdapters(context.Background())); got != tt.wantTrackerCount {
					t.Errorf("tracker adapter count = %d, want %d", got, tt.wantTrackerCount)
				}
			}
			if got := len(pref.MeshAdapters); got != tt.wantPreferenceCount {
				t.Errorf("preference adapter count = %d, want %d", got, tt.wantPreferenceCount)
			}
		})
	}
}

func TestSessionSyncHandlerUpdatesAdapterTracker(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}

	adapterAddr := startTestMeshAdapterServer(t, "meshery-linkerd", "v2.0.0", "def456")
	tracker := newMockAdaptersTracker(models.Adapter{Location: adapterAddr})
	h := &Handler{
		config: &models.HandlerConfig{AdapterTracker: tracker},
		log:    log,
	}
	provider := &userSpyProvider{
		DefaultLocalProvider: &models.DefaultLocalProvider{},
	}
	pref := &models.Preference{}
	user := &models.User{}

	req := httptest.NewRequest(http.MethodGet, "/api/system/sync", nil)
	rec := httptest.NewRecorder()

	h.SessionSyncHandler(rec, req, pref, user, provider)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body: %s", rec.Code, http.StatusOK, rec.Body.String())
	}
	tracked := tracker.GetAdapters(context.Background())
	if len(tracked) != 1 || tracked[0].Name != "meshery-linkerd" || tracked[0].Version != "v2.0.0" {
		t.Fatalf("tracked adapters = %+v, want refreshed meshery-linkerd v2.0.0", tracked)
	}
	if len(pref.MeshAdapters) != 1 || pref.MeshAdapters[0].Name != "meshery-linkerd" {
		t.Fatalf("preference adapters = %+v, want refreshed meshery-linkerd", pref.MeshAdapters)
	}
}

func TestMeshAdapterConfigHandlerCanonicalizesPreferencesAndTracker(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}

	adapterAddr := startTestMeshAdapterServer(t, "meshery-istio", "v1.0.0", "abc123")
	host, port, err := net.SplitHostPort(adapterAddr)
	if err != nil {
		t.Fatalf("SplitHostPort(%q): %v", adapterAddr, err)
	}
	rawLeadingZero := host + ":0" + port

	tracker := helpers.NewAdaptersTracker(nil)
	h := &Handler{
		config: &models.HandlerConfig{AdapterTracker: tracker},
		log:    log,
	}
	provider := &userSpyProvider{
		DefaultLocalProvider: &models.DefaultLocalProvider{},
	}
	pref := &models.Preference{}
	user := &models.User{}

	// 1. POST with leading-zero port persists canonical host:port in both preferences and tracker.
	form := url.Values{"meshLocationURL": {"  " + rawLeadingZero + "  "}}
	req := httptest.NewRequest(http.MethodPost, "/api/system/adapter/manage", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	h.MeshAdapterConfigHandler(rec, req, pref, user, provider)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST raw status = %d, want %d; body: %s", rec.Code, http.StatusOK, rec.Body.String())
	}
	if len(pref.MeshAdapters) != 1 || pref.MeshAdapters[0].Location != adapterAddr {
		t.Fatalf("pref.MeshAdapters = %+v, want single canonical %q", pref.MeshAdapters, adapterAddr)
	}
	tracked := tracker.GetAdapters(context.Background())
	if len(tracked) != 1 || tracked[0].Location != adapterAddr {
		t.Fatalf("tracker adapters = %+v, want single canonical %q", tracked, adapterAddr)
	}

	// 2. POST with equivalent canonical location does not create a duplicate.
	formDup := url.Values{"meshLocationURL": {adapterAddr}}
	reqDup := httptest.NewRequest(http.MethodPost, "/api/system/adapter/manage", strings.NewReader(formDup.Encode()))
	reqDup.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	recDup := httptest.NewRecorder()
	h.MeshAdapterConfigHandler(recDup, reqDup, pref, user, provider)
	if recDup.Code != http.StatusOK {
		t.Fatalf("POST dup status = %d, want %d; body: %s", recDup.Code, http.StatusOK, recDup.Body.String())
	}
	if len(pref.MeshAdapters) != 1 {
		t.Fatalf("expected no duplicate preference entries, got %d: %+v", len(pref.MeshAdapters), pref.MeshAdapters)
	}

	// 3. DELETE works with raw spelling when canonical entry is stored.
	reqDelRaw := httptest.NewRequest(http.MethodDelete, "/api/system/adapter/manage?adapter="+url.QueryEscape(rawLeadingZero), nil)
	recDelRaw := httptest.NewRecorder()
	h.MeshAdapterConfigHandler(recDelRaw, reqDelRaw, pref, user, provider)
	if recDelRaw.Code != http.StatusOK {
		t.Fatalf("DELETE raw status = %d, want %d; body: %s", recDelRaw.Code, http.StatusOK, recDelRaw.Body.String())
	}
	if len(pref.MeshAdapters) != 0 || len(tracker.GetAdapters(context.Background())) != 0 {
		t.Fatalf("expected empty preferences and tracker after DELETE, got pref=%+v tracker=%+v", pref.MeshAdapters, tracker.GetAdapters(context.Background()))
	}

	// 4. Failed preference persistence does not mutate tracker state.
	failingProvider := &userSpyProvider{
		DefaultLocalProvider: &models.DefaultLocalProvider{},
		recordPreferencesErr: fmt.Errorf("disk write failed"),
	}
	reqFail := httptest.NewRequest(http.MethodPost, "/api/system/adapter/manage", strings.NewReader(form.Encode()))
	reqFail.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	recFail := httptest.NewRecorder()
	h.MeshAdapterConfigHandler(recFail, reqFail, pref, user, failingProvider)
	if recFail.Code != http.StatusInternalServerError {
		t.Fatalf("POST failing persistence status = %d, want %d", recFail.Code, http.StatusInternalServerError)
	}
	if len(pref.MeshAdapters) != 0 || len(tracker.GetAdapters(context.Background())) != 0 {
		t.Fatalf("expected unchanged empty pref/tracker on persistence failure, got pref=%+v tracker=%+v", pref.MeshAdapters, tracker.GetAdapters(context.Background()))
	}
}

type remoteTokenStubProvider struct {
	models.Provider
	token string
}

func (p *remoteTokenStubProvider) GetProviderType() models.ProviderType {
	return models.RemoteProviderType
}

func (p *remoteTokenStubProvider) GetProviderToken(_ *http.Request) (string, error) {
	return p.token, nil
}

func TestMeshOpsHandler_DoesNotWriteGlobalViperOptToken(t *testing.T) {
	// Do not call t.Parallel() here: this test mutates process-global viper state.
	prev := viper.Get("opt-token")
	const sentinel = "sentinel-default-opt-token"
	viper.SetDefault("opt-token", sentinel)
	t.Cleanup(func() { viper.SetDefault("opt-token", prev) })

	h := &Handler{
		config: &models.HandlerConfig{},
		log:    newTestLogger(t),
	}

	const workers = 16
	const iterations = 20
	start := make(chan struct{})
	var wg sync.WaitGroup

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			p := &remoteTokenStubProvider{token: fmt.Sprintf("user-%d-token", id)}
			<-start
			for j := 0; j < iterations; j++ {
				req := httptest.NewRequest(http.MethodPost, "/api/system/adapter/operation", strings.NewReader(""))
				req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				rec := httptest.NewRecorder()
				h.MeshOpsHandler(rec, req, &models.Preference{}, &models.User{}, p)
				if got := viper.GetString("opt-token"); got != sentinel {
					t.Errorf("global viper opt-token mutated: got %q, want %q", got, sentinel)
				}
			}
		}(i)
	}

	close(start)
	wg.Wait()

	if got := viper.GetString("opt-token"); got != sentinel {
		t.Fatalf("final global viper opt-token = %q, want %q", got, sentinel)
	}
}

func TestAdapterPingHandlerNormalizesAdapterLocation(t *testing.T) {
	adapterAddr := startTestMeshAdapterServer(t, "meshery-istio", "v1.0.0", "abc123")
	host, port, err := net.SplitHostPort(adapterAddr)
	if err != nil {
		t.Fatalf("SplitHostPort(%q): %v", adapterAddr, err)
	}
	rawLeadingZero := "  " + host + ":0" + port + "  "

	tests := []struct {
		name           string
		storedLocation string
		queryAdapter   string
		wantStatus     int
		wantErrCode    string
	}{
		{
			name:           "canonical stored matches http-prefixed query",
			storedLocation: adapterAddr,
			queryAdapter:   "http://" + adapterAddr,
			wantStatus:     http.StatusOK,
		},
		{
			name:           "canonical stored matches padded leading-zero port query",
			storedLocation: adapterAddr,
			queryAdapter:   rawLeadingZero,
			wantStatus:     http.StatusOK,
		},
		{
			name:           "http-prefixed stored matches canonical query",
			storedLocation: "http://" + adapterAddr,
			queryAdapter:   adapterAddr,
			// Lookup matches (not 400 ErrValidAdapter); gRPC dial fails on stored http:// scheme.
			wantStatus:  http.StatusInternalServerError,
			wantErrCode: ErrMeshClientCode,
		},
		{
			name:           "unknown adapter returns ErrValidAdapter",
			storedLocation: adapterAddr,
			queryAdapter:   "localhost:9999",
			wantStatus:     http.StatusBadRequest,
			wantErrCode:    ErrValidAdapterCode,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := &Handler{
				config: &models.HandlerConfig{},
				log:    newTestLogger(t),
			}
			pref := &models.Preference{
				MeshAdapters: []*models.Adapter{{Location: tt.storedLocation, Name: "meshery-istio"}},
			}
			req := httptest.NewRequest(http.MethodGet, "/api/system/adapters?adapter="+url.QueryEscape(tt.queryAdapter), nil)
			rec := httptest.NewRecorder()

			h.AdapterPingHandler(rec, req, pref, &models.User{}, &models.DefaultLocalProvider{})

			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d; body: %s", rec.Code, tt.wantStatus, rec.Body.String())
			}
			if tt.wantErrCode != "" && !strings.Contains(rec.Body.String(), tt.wantErrCode) {
				t.Fatalf("body = %q, want error code %q", rec.Body.String(), tt.wantErrCode)
			}
		})
	}
}

func TestMeshOpsHandlerNormalizesAdapterLocation(t *testing.T) {
	const adapterAddr = "127.0.0.1:10000"
	const rawLeadingZero = "  127.0.0.1:010000  "

	tests := []struct {
		name           string
		storedLocation string
		formAdapter    string
		wantErrCode    string
	}{
		{
			name:           "canonical stored matches http-prefixed form value",
			storedLocation: adapterAddr,
			formAdapter:    "http://" + adapterAddr,
			wantErrCode:    ErrInvalidK8SConfigNilCode,
		},
		{
			name:           "canonical stored matches padded leading-zero port form value",
			storedLocation: adapterAddr,
			formAdapter:    rawLeadingZero,
			wantErrCode:    ErrInvalidK8SConfigNilCode,
		},
		{
			name:           "http-prefixed stored matches canonical form value",
			storedLocation: "http://" + adapterAddr,
			formAdapter:    adapterAddr,
			wantErrCode:    ErrInvalidK8SConfigNilCode,
		},
		{
			name:           "unknown adapter returns ErrValidAdapter",
			storedLocation: adapterAddr,
			formAdapter:    "localhost:9999",
			wantErrCode:    ErrValidAdapterCode,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := &Handler{
				config: &models.HandlerConfig{},
				log:    newTestLogger(t),
			}
			pref := &models.Preference{
				MeshAdapters: []*models.Adapter{{Location: tt.storedLocation, Name: "meshery-istio"}},
			}
			form := url.Values{}
			form.Set("adapter", tt.formAdapter)
			form.Set("query", "test-op")
			req := httptest.NewRequest(http.MethodPost, "/api/system/adapter/operation", strings.NewReader(form.Encode()))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			rec := httptest.NewRecorder()

			h.MeshOpsHandler(rec, req, pref, &models.User{}, &models.DefaultLocalProvider{})

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want %d; body: %s", rec.Code, http.StatusBadRequest, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), tt.wantErrCode) {
				t.Fatalf("body = %q, want error code %q", rec.Body.String(), tt.wantErrCode)
			}
		})
	}
}

func TestFindAdapterIndex(t *testing.T) {
	adapters := []*models.Adapter{
		{Location: "localhost:10000", Name: "canonical"},
		{Location: "http://localhost:10000", Name: "prefixed"},
	}

	tests := []struct {
		name   string
		list   []*models.Adapter
		rawLoc string
		want   int
	}{
		{
			name:   "exact match wins over later normalized match",
			list:   adapters,
			rawLoc: "localhost:10000",
			want:   0,
		},
		{
			name:   "exact prefixed match wins over earlier canonical match",
			list:   adapters,
			rawLoc: "http://localhost:10000",
			want:   1,
		},
		{
			name:   "first normalized match wins when no exact match exists",
			list:   adapters,
			rawLoc: "  localhost:010000  ",
			want:   0,
		},
		{
			name:   "unknown adapter returns -1",
			list:   adapters,
			rawLoc: "localhost:9999",
			want:   -1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := findAdapterIndex(tt.list, tt.rawLoc); got != tt.want {
				t.Fatalf("findAdapterIndex(%q) = %d, want %d", tt.rawLoc, got, tt.want)
			}
		})
	}
}

func TestParseDeleteOp(t *testing.T) {
	tests := []struct {
		value   string
		want    bool
		wantErr bool
	}{
		{"", false, false},
		{"false", false, false},
		{"0", false, false},
		{"off", false, false},
		{"on", true, false},
		{"true", true, false},
		{"1", true, false},
		{"ON", true, false},
		{"False", false, false},
		{"banana", false, true},
		{"flase", false, true},
		{"t", false, true},
		{"f", false, true},
		{" on", false, true},
		{"true ", false, true},
		{" false", false, true},
		{" ", false, true},
	}
	for _, tt := range tests {
		got, err := parseDeleteOp(tt.value)
		if tt.wantErr {
			if err == nil {
				t.Errorf("parseDeleteOp(%q): expected error, got %v", tt.value, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("parseDeleteOp(%q): unexpected error %v", tt.value, err)
		}
		if got != tt.want {
			t.Errorf("parseDeleteOp(%q) = %v, want %v", tt.value, got, tt.want)
		}
	}
}

func TestMeshOpsHandlerPassesDeleteOpToAdapter(t *testing.T) {
	for _, tt := range []struct {
		name      string
		deleteOp  string
		wantDelete bool
	}{
		{name: "omitted", wantDelete: false},
		{name: "false", deleteOp: "false", wantDelete: false},
		{name: "on", deleteOp: "on", wantDelete: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			applyRequests := make(chan *meshes.ApplyRuleRequest, 1)
			adapterAddr := startTestMeshAdapterServerWithApply(t, "meshery-istio", "v1.0.0", "abc123", applyRequests)
			h := &Handler{
				config:           &models.HandlerConfig{},
				log:              newTestLogger(t),
				adapterOperations: newAdapterOperationOwners(),
			}
			form := url.Values{
				"adapter": {adapterAddr},
				"query":   {"test-op"},
			}
			if tt.deleteOp != "" {
				form.Set("deleteOp", tt.deleteOp)
			}
			req := httptest.NewRequest(http.MethodPost, "/api/system/adapter/operation", strings.NewReader(form.Encode()))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			req = req.WithContext(context.WithValue(req.Context(), models.KubeClustersKey, []models.K8sContext{{Name: "test"}}))
			rec := httptest.NewRecorder()
			pref := &models.Preference{MeshAdapters: []*models.Adapter{{Location: adapterAddr}}}

			h.MeshOpsHandler(rec, req, pref, &models.User{}, &models.DefaultLocalProvider{})
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d; body: %s", rec.Code, http.StatusOK, rec.Body.String())
			}

			select {
			case got := <-applyRequests:
				if got.GetDeleteOp() != tt.wantDelete {
					t.Fatalf("adapter DeleteOp = %v, want %v", got.GetDeleteOp(), tt.wantDelete)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("adapter did not receive ApplyOperation")
			}
		})
	}
}

func TestMeshOpsHandlerRejectsInvalidDeleteOp(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}
	h := &Handler{log: log}
	form := url.Values{}
	form.Set("adapter", "meshery-istio:10000")
	form.Set("query", "test-op")
	form.Set("deleteOp", "banana")
	req := httptest.NewRequest(http.MethodPost, "/api/system/adapter/operation", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	h.MeshOpsHandler(rec, req, &models.Preference{}, &models.User{}, &models.DefaultLocalProvider{})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected HTTP %d for invalid deleteOp, got %d; body: %s", http.StatusBadRequest, rec.Code, rec.Body.String())
	}
	// Assert the rejection came from deleteOp validation, not the adapter
	// guard below it, which also answers 400 for this request.
	var resp struct {
		Code                 string   `json:"code"`
		LongDescription      []string `json:"longDescription"`
		SuggestedRemediation []string `json:"suggestedRemediation"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("response is not valid JSON: %v; body: %s", err, rec.Body.String())
	}
	if resp.Code != ErrInvalidDeleteOpCode {
		t.Errorf("error code = %q, want %q; body: %s", resp.Code, ErrInvalidDeleteOpCode, rec.Body.String())
	}
	if !strings.Contains(strings.Join(resp.LongDescription, " "), `"deleteOp"`) {
		t.Errorf("error description does not name deleteOp: %v", resp.LongDescription)
	}
	if remediation := strings.Join(resp.SuggestedRemediation, " "); !strings.Contains(remediation, "on, true, 1") || !strings.Contains(remediation, "false, 0, off") {
		t.Errorf("remediation does not list the accepted deleteOp values: %v", resp.SuggestedRemediation)
	}
}
