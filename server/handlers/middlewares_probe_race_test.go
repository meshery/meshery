package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/machines"
	"github.com/meshery/meshery/server/machines/kubernetes"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/controllers"
	"github.com/meshery/meshkit/models/events"
	libmeshsync "github.com/meshery/meshsync/pkg/lib/meshsync"
	"github.com/meshery/schemas/models/core"
	"github.com/spf13/viper"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// probeBarrierK8sServer builds an httptest.Server mimicking a Kubernetes API
// server (/api/v1/namespaces/kube-system, /version, /livez). When pauseOnProbe
// is non-nil, the first /api/v1/namespaces/kube-system request signals
// probeStarted and waits on releaseProbe before replying.
type probeBarrierK8sServer struct {
	server             *httptest.Server
	probeStarted       chan struct{}
	releaseProbe       chan struct{}
	releaseOnce        sync.Once
	reachable          atomic.Bool
	livezCalled        atomic.Int32
	probeCount         atomic.Int32
	registrationCalls  atomic.Int32
	versionUnavailable atomic.Bool
	serveCRD           atomic.Bool
	clusterUID         string
}

func newProbeBarrierK8sServer(t *testing.T, reachable bool, pauseOnCall int32) *probeBarrierK8sServer {
	t.Helper()
	s := &probeBarrierK8sServer{
		probeStarted: make(chan struct{}),
		releaseProbe: make(chan struct{}),
		clusterUID:   uuid.Must(uuid.NewV4()).String(),
	}
	s.reachable.Store(reachable)

	s.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/namespaces/kube-system":
			callNum := s.probeCount.Add(1)
			if pauseOnCall > 0 && callNum == pauseOnCall {
				close(s.probeStarted)
				select {
				case <-s.releaseProbe:
				case <-r.Context().Done():
					return
				}
			}
			w.Header().Set("Content-Type", "application/json")
			if !s.reachable.Load() {
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte("api server unreachable"))
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"metadata": map[string]string{"uid": s.clusterUID},
			})
		case "/api":
			if s.serveCRD.Load() {
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]interface{}{
					"kind":     "APIVersions",
					"versions": []string{},
				})
				return
			}
			http.NotFound(w, r)
		case "/apis":
			if s.serveCRD.Load() {
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]interface{}{
					"kind":       "APIGroupList",
					"apiVersion": "v1",
					"groups": []map[string]interface{}{
						{
							"name": "example.com",
							"versions": []map[string]string{
								{"groupVersion": "example.com/v1", "version": "v1"},
							},
							"preferredVersion": map[string]string{
								"groupVersion": "example.com/v1",
								"version":      "v1",
							},
						},
					},
				})
				return
			}
			http.NotFound(w, r)
		case "/apis/example.com/v1":
			if s.serveCRD.Load() {
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]interface{}{
					"kind":         "APIResourceList",
					"apiVersion":   "v1",
					"groupVersion": "example.com/v1",
					"resources": []map[string]interface{}{
						{
							"name":       "widgets",
							"namespaced": true,
							"kind":       "Widget",
							"verbs":      []string{"get", "list"},
						},
					},
				})
				return
			}
			http.NotFound(w, r)
		case "/apis/apiextensions.k8s.io/v1/customresourcedefinitions":
			s.registrationCalls.Add(1)
			if s.serveCRD.Load() {
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]interface{}{
					"apiVersion": "apiextensions.k8s.io/v1",
					"kind":       "CustomResourceDefinitionList",
					"items": []map[string]interface{}{
						{
							"apiVersion": "apiextensions.k8s.io/v1",
							"kind":       "CustomResourceDefinition",
							"metadata": map[string]interface{}{
								"name": "widgets.example.com",
							},
							"spec": map[string]interface{}{
								"group": "example.com",
								"names": map[string]interface{}{
									"kind":     "Widget",
									"listKind": "WidgetList",
									"plural":   "widgets",
									"singular": "widget",
								},
								"scope": "Namespaced",
								"versions": []map[string]interface{}{
									{
										"name":    "v1",
										"served":  true,
										"storage": true,
										"schema": map[string]interface{}{
											"openAPIV3Schema": map[string]interface{}{
												"type": "object",
											},
										},
									},
								},
							},
						},
					},
				})
				return
			}
			http.NotFound(w, r)
		case "/openapi/v3":
			if s.serveCRD.Load() {
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]interface{}{
					"paths": map[string]interface{}{
						"apis/example.com/v1": map[string]string{
							"serverRelativeURL": "/openapi/v3/apis/example.com/v1",
						},
					},
				})
				return
			}
			http.NotFound(w, r)
		case "/openapi/v3/apis/example.com/v1":
			if s.serveCRD.Load() {
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]interface{}{
					"openapi": "3.0.0",
					"info":    map[string]string{"title": "Kubernetes", "version": "v1.30.0"},
					"components": map[string]interface{}{
						"schemas": map[string]interface{}{
							"com.example.v1.Widget": map[string]interface{}{
								"type": "object",
								"x-kubernetes-group-version-kind": []map[string]string{
									{"group": "example.com", "version": "v1", "kind": "Widget"},
								},
							},
						},
					},
				})
				return
			}
			http.NotFound(w, r)
		case "/version":
			w.Header().Set("Content-Type", "application/json")
			if !s.reachable.Load() || s.versionUnavailable.Load() {
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte("version unavailable"))
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]string{
				"major":      "1",
				"minor":      "30",
				"gitVersion": "v1.30.0",
			})
		case "/livez":
			s.livezCalled.Add(1)
			if !s.reachable.Load() {
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte("not live"))
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("ok"))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(s.server.Close)
	t.Cleanup(s.release)
	return s
}

func (s *probeBarrierK8sServer) release() {
	s.releaseOnce.Do(func() { close(s.releaseProbe) })
}

func completeWhileProbePaused(t *testing.T, operation func() error) {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- operation() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("lifecycle operation blocked while the Kubernetes probe was paused")
	}
}

func newProbeDB(t *testing.T, tables ...any) *database.Handler {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(tables...); err != nil {
		t.Fatal(err)
	}
	return &database.Handler{DB: db, Mutex: &sync.Mutex{}}
}

func installProbeControllers(t *testing.T, m *kubernetes.MachineCtx, log logger.Handler) {
	t.Helper()
	db := newProbeDB(t, &models.SystemSetting{})
	mode := connections.MeshsyncDeploymentModeEmbedded
	if err := models.SetSystemSetting(db, models.ControllersConfigDefaultsSettingKey, fmt.Sprintf(`{"operator":{"deploymentMode":%q}}`, mode)); err != nil {
		t.Fatal(err)
	}
	helper := models.NewMesheryControllersHelper(log, controllers.OperatorDeploymentConfig{}, db, nil, nil, nil)
	helper.SetLibMeshsyncRunner(func(ctx context.Context, _ logger.Handler, _ ...libmeshsync.OptionsSetter) error {
		<-ctx.Done()
		return nil
	})
	m.MesheryCtrlsHelper = helper
	t.Cleanup(func() {
		m.SetDisconnected(true)
		helper.RemoveMeshSyncDataHandler(context.Background(), m.K8sContextSnapshot().ID)
	})
}

func makeTestK8sContextForURL(connID core.Uuid, name, serverURL string) *models.K8sContext {
	return &models.K8sContext{
		ID:           connID.String(),
		Name:         name,
		Server:       serverURL,
		ConnectionID: connID.String(),
		Cluster: map[string]interface{}{
			"name": name + "-cluster",
			"cluster": map[string]interface{}{
				"server": serverURL,
			},
		},
		Auth: map[string]interface{}{
			"name": name + "-user",
			"user": map[string]interface{}{
				"token": "test-token",
			},
		},
	}
}

// raceProbeProvider is an in-memory Provider for concurrency tests between
// background probing and user Disconnect/Delete/Connect transitions.
type raceProbeProvider struct {
	recordingEventsProvider

	mu               sync.Mutex
	connection       *connections.Connection
	k8sContext       models.K8sContext
	conditionalCalls int
	saveCalls        int
}

func (p *raceProbeProvider) Name() string                           { return "race-test-provider" }
func (p *raceProbeProvider) GetProviderURL() string                 { return "test://race-provider" }
func (p *raceProbeProvider) GetProviderType() models.ProviderType   { return models.LocalProviderType }
func (p *raceProbeProvider) GetGenericPersister() *database.Handler { return nil }

func (p *raceProbeProvider) PersistEvent(event events.Event, token string) (models.PersistedEvent, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.recordingEventsProvider.PersistEvent(event, token)
}

func (p *raceProbeProvider) PersistSystemEvent(event events.Event) (models.PersistedEvent, error) {
	return models.PersistedEvent{Event: &event, Disposition: models.EventCreated}, nil
}

func (p *raceProbeProvider) GetK8sContexts(_, _, _, _, _, withStatus string, _ bool) ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	var contexts []*models.K8sContext
	if p.connection != nil && string(p.connection.Status) == withStatus {
		ctxCopy := p.k8sContext
		contexts = []*models.K8sContext{&ctxCopy}
	}
	return json.Marshal(models.MesheryK8sContextPage{
		Page:       0,
		PageSize:   25,
		TotalCount: len(contexts),
		Contexts:   contexts,
	})
}

func (p *raceProbeProvider) LoadAllK8sContext(token string) ([]*models.K8sContext, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.connection != nil && p.connection.Status == connections.CONNECTED {
		ctxCopy := p.k8sContext
		return []*models.K8sContext{&ctxCopy}, nil
	}
	return []*models.K8sContext{}, nil
}

func (p *raceProbeProvider) GetK8sContext(_ string, _ string) (models.K8sContext, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.k8sContext, nil
}

func (p *raceProbeProvider) SaveK8sContext(_ string, k8sCtx models.K8sContext, _ map[string]any) (connections.Connection, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.saveCalls++
	if p.connection != nil {
		return *p.connection, models.ErrContextAlreadyPersisted
	}
	return connections.Connection{}, nil
}

func (p *raceProbeProvider) GetConnectionByID(_ string, _ core.Uuid) (*connections.Connection, int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.connection == nil {
		return nil, http.StatusNotFound, fmt.Errorf("not found")
	}
	cp := *p.connection
	if p.connection.Metadata != nil {
		cp.Metadata = make(map[string]interface{}, len(p.connection.Metadata))
		for k, v := range p.connection.Metadata {
			cp.Metadata[k] = v
		}
	}
	return &cp, http.StatusOK, nil
}

func (p *raceProbeProvider) UpdateConnectionById(_ string, conn *connections.ConnectionPayload, _ string) (*connections.Connection, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.connection == nil {
		return nil, fmt.Errorf("connection not found")
	}
	updated := *p.connection
	if conn.Status != "" {
		updated.Status = conn.Status
	}
	if conn.MetaData != nil {
		updated.Metadata = conn.MetaData
	}
	p.connection = &updated
	return p.connection, nil
}

func (p *raceProbeProvider) UpdateConnectionStatusIf(_ string, _ core.Uuid, fromStatuses []connections.ConnectionStatus, newStatus connections.ConnectionStatus) (bool, *connections.Connection, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.conditionalCalls++
	if p.connection == nil {
		return false, nil, nil
	}
	for _, s := range fromStatuses {
		if p.connection.Status == s {
			updated := *p.connection
			updated.Status = newStatus
			p.connection = &updated
			cp := updated
			return true, &cp, nil
		}
	}
	return false, nil, nil
}

func (p *raceProbeProvider) status() connections.ConnectionStatus {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.connection.Status
}

func (p *raceProbeProvider) setStatus(status connections.ConnectionStatus) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.connection.Status = status
}

func (p *raceProbeProvider) eventsCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.persisted)
}

func (p *raceProbeProvider) saveCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.saveCalls
}

func (p *raceProbeProvider) serverIDMetadata() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.connection == nil || p.connection.Metadata == nil {
		return ""
	}
	v, _ := p.connection.Metadata["kubernetesServerId"].(string)
	return v
}

func newRaceProbeFixture(t *testing.T, initialStatus connections.ConnectionStatus, initialFSMState machines.StateType, k8sURL string) (*Handler, *raceProbeProvider, *machines.StateMachine, core.Uuid, *models.User) {
	t.Helper()
	connID := uuid.Must(uuid.NewV4())
	user := &models.User{ID: uuid.Must(uuid.NewV4())}
	k8sCtx := makeTestK8sContextForURL(connID, "race-ctx", k8sURL)

	provider := &raceProbeProvider{
		k8sContext: *k8sCtx,
		connection: &connections.Connection{
			ID:       connID,
			Name:     "race-cluster",
			Kind:     "kubernetes",
			Status:   initialStatus,
			Metadata: map[string]interface{}{},
		},
	}

	tracker := &machines.ConnectionToStateMachineInstanceTracker{
		ConnectToInstanceMap: map[uuid.UUID]*machines.StateMachine{},
	}

	broadcaster := models.NewBroadcaster("test")
	h := &Handler{
		config: &models.HandlerConfig{
			EventBroadcaster: broadcaster,
			OperatorTracker:  models.NewOperatorTracker(true),
		},
		log:                                     newTestLogger(t),
		ConnectionToStateMachineInstanceTracker: tracker,
		notFoundProbeThrottle:                   newNotFoundProbeThrottle(time.Now, notFoundProbeInterval),
	}

	inst, err := kubernetes.New(connID.String(), user.ID, h.log)
	if err != nil {
		t.Fatalf("kubernetes.New: %v", err)
	}
	inst.AssignProvider(provider)
	mCtx := &kubernetes.MachineCtx{
		K8sContext:       *k8sCtx,
		EventBroadcaster: broadcaster,
		OperatorTracker:  models.NewOperatorTracker(true),
	}
	if _, err := inst.Start(context.Background(), mCtx, h.log, kubernetes.AssignInitialCtx); err != nil {
		t.Fatalf("inst.Start: %v", err)
	}
	installProbeControllers(t, mCtx, h.log)
	if initialFSMState != machines.InitialState {
		// Seed initial FSM state without driving actions.
		inst.CurrentState = initialFSMState
	}
	tracker.Add(connID, inst)

	return h, provider, inst, connID, user
}

func TestK8sFSMMiddlewareProbeRaceWithDisconnectAndDelete(t *testing.T) {
	cases := []struct {
		name       string
		reachable  bool
		userEvent  machines.EventType
		wantStatus connections.ConnectionStatus
		wantState  machines.StateType
	}{
		{
			name:       "reachable cluster concurrent Disconnect",
			reachable:  true,
			userEvent:  machines.Disconnect,
			wantStatus: connections.DISCONNECTED,
			wantState:  machines.DISCONNECTED,
		},
		{
			name:       "reachable cluster concurrent Delete",
			reachable:  true,
			userEvent:  machines.Delete,
			wantStatus: connections.DELETED,
			wantState:  machines.DELETED,
		},
		{
			name:       "unreachable cluster concurrent Disconnect",
			reachable:  false,
			userEvent:  machines.Disconnect,
			wantStatus: connections.DISCONNECTED,
			wantState:  machines.DISCONNECTED,
		},
		{
			name:       "unreachable cluster concurrent Delete",
			reachable:  false,
			userEvent:  machines.Delete,
			wantStatus: connections.DELETED,
			wantState:  machines.DELETED,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := newProbeBarrierK8sServer(t, tc.reachable, 1)
			defer srv.release()
			h, provider, inst, connID, user := newRaceProbeFixture(t, connections.CONNECTED, machines.CONNECTED, srv.server.URL)

			probeDone := make(chan struct{})
			k8sCtx := makeTestK8sContextForURL(connID, "race-ctx", srv.server.URL)

			ctx := context.WithValue(context.Background(), models.TokenCtxKey, "")
			h.discoverK8sContext(ctx, provider, "", user.ID, k8sCtx, func(_ *events.Event, _ error) {
				close(probeDone)
			}, false)

			// Wait until the probe is actively inside the Kubernetes HTTP call.
			select {
			case <-srv.probeStarted:
			case <-time.After(3 * time.Second):
				t.Fatal("timed out waiting for probe to enter Kubernetes HTTP handler")
			}

			// User triggers Disconnect or Delete while the probe is paused mid-flight.
			provider.setStatus(tc.wantStatus)
			evCtx := context.WithValue(context.Background(), models.TokenCtxKey, "")
			completeWhileProbePaused(t, func() error {
				_, err := inst.SendEvent(evCtx, tc.userEvent, nil)
				return err
			})
			if tc.userEvent == machines.Delete {
				h.ConnectionToStateMachineInstanceTracker.CompareAndDelete(connID, inst)
			}

			// Release the paused probe and wait for it to finish.
			srv.release()
			select {
			case <-probeDone:
			case <-time.After(3 * time.Second):
				t.Fatal("timed out waiting for probe goroutine to finish")
			}

			if got := inst.GetCurrentState(); got != tc.wantState {
				t.Errorf("FSM CurrentState = %q, want %q", got, tc.wantState)
			}
			if got := provider.status(); got != tc.wantStatus {
				t.Errorf("DB status = %q, want %q", got, tc.wantStatus)
			}
			if got := provider.eventsCount(); got != 0 {
				t.Errorf("persisted events = %d, want 0 (no stale condition event)", got)
			}
			if got := provider.saveCount(); got != 0 {
				t.Errorf("SaveK8sContext calls = %d, want 0 (probe must not call SaveK8sContext)", got)
			}
		})
	}
}

func TestKubernetesMiddlewareFallbackProbeDoesNotResetFSM(t *testing.T) {
	// Call 1 hits /api/v1/namespaces/kube-system during synchronous kubeconfig
	// import; Call 2 is the background ProbeReachability goroutine.
	srv := newProbeBarrierK8sServer(t, true, 2)
	defer srv.release()
	connID := uuid.Must(uuid.NewV4())
	user := &models.User{ID: uuid.Must(uuid.NewV4())}

	kubeDir := t.TempDir()
	kubeconfig := fmt.Sprintf(`apiVersion: v1
kind: Config
clusters:
- name: fallback-cluster
  cluster:
    server: %s
contexts:
- name: fallback-ctx
  context:
    cluster: fallback-cluster
    user: fallback-user
current-context: fallback-ctx
users:
- name: fallback-user
  user:
    token: test-token
`, srv.server.URL)
	if err := os.WriteFile(filepath.Join(kubeDir, "config"), []byte(kubeconfig), 0o600); err != nil {
		t.Fatalf("write kubeconfig: %v", err)
	}

	origInstanceID := viper.Get("INSTANCE_ID")
	t.Cleanup(func() { viper.Set("INSTANCE_ID", origInstanceID) })
	instanceID := core.Uuid(uuid.Must(uuid.NewV4()))
	viper.Set("INSTANCE_ID", &instanceID)

	// Compute the ConnectionID that SaveK8sContext/DiscoverK8SContextFromKubeConfig produces.
	k8sCtx := makeTestK8sContextForURL(connID, "fallback-ctx", srv.server.URL)
	k8sCtx.MesheryInstanceID = &instanceID
	genID, err := models.K8sContextGenerateID(*k8sCtx)
	if err != nil {
		t.Fatalf("K8sContextGenerateID: %v", err)
	}
	realConnID := uuid.FromStringOrNil(genID)
	k8sCtx.ConnectionID = realConnID.String()

	provider := &raceProbeProvider{
		k8sContext: *k8sCtx,
		connection: &connections.Connection{
			ID:       realConnID,
			Name:     "fallback-ctx",
			Kind:     "kubernetes",
			Status:   connections.CONNECTED,
			Metadata: map[string]interface{}{},
		},
	}

	tracker := &machines.ConnectionToStateMachineInstanceTracker{
		ConnectToInstanceMap: map[uuid.UUID]*machines.StateMachine{},
	}
	h := &Handler{
		config: &models.HandlerConfig{
			KubeConfigFolder: kubeDir,
			EventBroadcaster: models.NewBroadcaster("test"),
			OperatorTracker:  models.NewOperatorTracker(true),
		},
		log:                                     newTestLogger(t),
		ConnectionToStateMachineInstanceTracker: tracker,
	}

	inst, err := kubernetes.New(realConnID.String(), user.ID, h.log)
	if err != nil {
		t.Fatalf("kubernetes.New: %v", err)
	}
	inst.AssignProvider(provider)
	mCtx := &kubernetes.MachineCtx{K8sContext: *k8sCtx}
	if _, err := inst.Start(context.Background(), mCtx, h.log, kubernetes.AssignInitialCtx); err != nil {
		t.Fatalf("inst.Start: %v", err)
	}
	inst.CurrentState = machines.CONNECTED
	tracker.Add(realConnID, inst)

	probeDone := make(chan struct{})
	var probeDoneOnce sync.Once
	h.onBackgroundProbeDone = func() {
		probeDoneOnce.Do(func() { close(probeDone) })
	}

	// Force fallback by returning empty LoadAllK8sContext when status != CONNECTED?
	// Here LoadAllK8sContext returns empty if connection status is DISCONNECTED, or we can
	// test with a provider whose LoadAllK8sContext returns empty while connection is CONNECTED.
	// Using a wrapper that returns empty LoadAllK8sContext exercises the fallback path.
	fallbackProv := &emptyLoadAllProvider{raceProbeProvider: provider}

	ctx := context.WithValue(context.Background(), models.TokenCtxKey, "")
	completeWhileProbePaused(t, func() error {
		_, err := KubernetesMiddleware(ctx, h, fallbackProv, user, []string{"all"})
		return err
	})

	select {
	case <-srv.probeStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for fallback probe")
	}

	// Disconnect while fallback probe is paused mid-flight.
	provider.setStatus(connections.DISCONNECTED)
	evCtx := context.WithValue(context.Background(), models.TokenCtxKey, "")
	completeWhileProbePaused(t, func() error {
		_, err := inst.SendEvent(evCtx, machines.Disconnect, nil)
		return err
	})
	srv.release()

	// Wait for the background probe (call 2) to finish deterministically.
	// Call 2 sees disconnected == true right after probeK8sReachability and exits
	// without overwriting status.
	select {
	case <-probeDone:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for fallback probe to complete")
	}
	if got := provider.status(); got != connections.DISCONNECTED {
		t.Fatalf("fallback probe overwrote DISCONNECTED status to %q", got)
	}
	if srv.probeCount.Load() < 2 {
		t.Errorf("probeCount = %d, want >= 2 (import + background probe)", srv.probeCount.Load())
	}
	if got := inst.GetCurrentState(); got != machines.DISCONNECTED {
		t.Errorf("FSM CurrentState = %q, want %q", got, machines.DISCONNECTED)
	}
}

type emptyLoadAllProvider struct {
	*raceProbeProvider
}

func (p *emptyLoadAllProvider) LoadAllK8sContext(_ string) ([]*models.K8sContext, error) {
	return []*models.K8sContext{}, nil
}

func (p *emptyLoadAllProvider) SaveK8sContext(_ string, _ models.K8sContext, _ map[string]any) (connections.Connection, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.saveCalls++
	if p.connection != nil {
		return *p.connection, nil
	}
	return connections.Connection{}, nil
}

func TestK8sFSMMiddlewareProbeStaleCredentialsOnUnreachableResult(t *testing.T) {
	srv := newProbeBarrierK8sServer(t, false, 1)
	defer srv.release()
	h, provider, inst, connID, user := newRaceProbeFixture(t, connections.CONNECTED, machines.CONNECTED, srv.server.URL)

	probeDone := make(chan struct{})
	k8sCtx := makeTestK8sContextForURL(connID, "race-ctx", srv.server.URL)
	ctx := context.WithValue(context.Background(), models.TokenCtxKey, "")
	h.discoverK8sContext(ctx, provider, "", user.ID, k8sCtx, func(_ *events.Event, _ error) {
		close(probeDone)
	}, false)

	select {
	case <-srv.probeStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for probe to start")
	}

	// Rotate credentials on the tracked MachineCtx while the old probe is in flight.
	completeWhileProbePaused(t, func() error {
		var refreshErr error
		inst.UpdateContext(func(oldCtx interface{}) interface{} {
			stored := oldCtx.(*kubernetes.MachineCtx)
			rotated := makeTestK8sContextForURL(connID, "race-ctx", srv.server.URL)
			rotated.Auth = map[string]interface{}{
				"name": "race-ctx-user",
				"user": map[string]interface{}{
					"token": "rotated-token",
				},
			}
			_, refreshErr = stored.RefreshK8sContext(*rotated, models.NewServerEvent(context.Background()), h.log)
			return stored
		})
		return refreshErr
	})

	srv.release()
	select {
	case <-probeDone:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for probe to finish")
	}

	if got := provider.status(); got != connections.CONNECTED {
		t.Errorf("DB status = %q, want %q (stale unreachable probe must not mark NOTFOUND)", got, connections.CONNECTED)
	}
	if got := provider.eventsCount(); got != 0 {
		t.Errorf("persisted events = %d, want 0 (stale unreachable probe must not emit ConditionUnreachable)", got)
	}
}

func TestK8sFSMMiddlewareProbeCannotCrossReconnect(t *testing.T) {
	srv := newProbeBarrierK8sServer(t, false, 1)
	defer srv.release()
	h, provider, inst, connID, user := newRaceProbeFixture(t, connections.CONNECTED, machines.CONNECTED, srv.server.URL)
	ctx := context.WithValue(context.Background(), models.TokenCtxKey, "")
	done := make(chan struct{})
	h.discoverK8sContext(ctx, provider, "", user.ID, makeTestK8sContextForURL(connID, "race-ctx", srv.server.URL), func(*events.Event, error) {
		close(done)
	}, false)
	select {
	case <-srv.probeStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("probe did not reach Kubernetes")
	}
	completeWhileProbePaused(t, func() error {
		if _, err := inst.SendEvent(ctx, machines.Disconnect, nil); err != nil {
			return err
		}
		_, err := inst.SendEvent(ctx, machines.Connect, nil)
		return err
	})
	srv.release()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("probe did not finish")
	}
	if got := provider.status(); got != connections.CONNECTED {
		t.Errorf("the old probe set the new session to %s", got)
	}
	if got := provider.eventsCount(); got != 0 {
		t.Errorf("the old probe emitted %d condition events for the new session", got)
	}
}

func TestK8sFSMMiddlewareProbeOmitsUnavailableVersion(t *testing.T) {
	srv := newProbeBarrierK8sServer(t, true, 0)
	srv.versionUnavailable.Store(true)
	h, provider, inst, connID, user := newRaceProbeFixture(t, connections.CONNECTED, machines.CONNECTED, srv.server.URL)
	db := newProbeDB(t, &connections.Connection{}, &models.K8sContext{})
	local := &localWithPersisterProvider{raceProbeProvider: provider, db: db}
	oldUID := uuid.Must(uuid.NewV4())
	if err := db.Create(&connections.Connection{
		ID: connID, Name: "race-ctx", Kind: "kubernetes", Status: connections.CONNECTED,
		Metadata: map[string]any{"version": "v1.29.0", "kubernetesServerId": oldUID.String()},
	}).Error; err != nil {
		t.Fatal(err)
	}
	storedContext := models.K8sContext{ID: provider.k8sContext.ID, ConnectionID: connID.String(), Version: "v1.29.0", KubernetesServerID: &oldUID}
	if err := db.Create(&storedContext).Error; err != nil {
		t.Fatal(err)
	}

	m := inst.GetContext().(*kubernetes.MachineCtx)
	m.K8sContext.Version = "v1.28.0"
	m.K8sContext.KubernetesServerID = &oldUID
	ctx := context.WithValue(context.Background(), models.TokenCtxKey, "")
	done := make(chan struct{})
	h.discoverK8sContext(ctx, local, "", user.ID, makeTestK8sContextForURL(connID, "race-ctx", srv.server.URL), func(*events.Event, error) {
		close(done)
	}, false)
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("probe did not finish")
	}

	var stored connections.Connection
	if err := db.First(&stored, "id = ?", connID).Error; err != nil {
		t.Fatal(err)
	}
	if got := stored.Metadata["kubernetesServerId"]; got != srv.clusterUID {
		t.Errorf("stored server ID = %v, want %q", got, srv.clusterUID)
	}
	if got := stored.Metadata["version"]; got != "v1.29.0" {
		t.Errorf("stored version = %v, want the existing v1.29.0", got)
	}
	if err := db.First(&storedContext, "connection_id = ?", connID.String()).Error; err != nil {
		t.Fatal(err)
	}
	if storedContext.Version != "v1.29.0" || storedContext.KubernetesServerID == nil || storedContext.KubernetesServerID.String() != srv.clusterUID {
		t.Errorf("context version = %q and server ID = %v after an unavailable version response", storedContext.Version, storedContext.KubernetesServerID)
	}
}

func TestK8sFSMMiddlewareRecoveryRegistersComponentsAndAllowsDisconnect(t *testing.T) {
	srv := newProbeBarrierK8sServer(t, true, 0)
	srv.serveCRD.Store(true)
	h, provider, inst, connID, user := newRaceProbeFixture(t, connections.CONNECTED, machines.CONNECTED, srv.server.URL)
	provider.mu.Lock()
	connections.MaterializeMeshsyncDeploymentMode(provider.connection.Metadata, connections.MeshsyncDeploymentModeEmbedded)
	provider.mu.Unlock()

	regManager, regDB := newTestRegistryDB(t)

	mCtx := inst.GetContext().(*kubernetes.MachineCtx)
	mCtx.RegistryManager = regManager
	mCtx.K8sCompRegHelper = models.NewComponentsRegistrationHelper(h.log)
	mCtx.MesheryCtrlsHelper.SetMeshsyncDeploymentMode(connections.MeshsyncDeploymentModeEmbedded)
	k8sCtx := makeTestK8sContextForURL(connID, "race-ctx", srv.server.URL)

	originalSkip := viper.Get("SKIP_COMP_GEN")
	viper.Set("SKIP_COMP_GEN", false)
	t.Cleanup(func() { viper.Set("SKIP_COMP_GEN", originalSkip) })

	// 1. Real Connect attaches the initial MeshSync session.
	evCtx := context.WithValue(context.Background(), models.TokenCtxKey, "")
	if _, err := inst.SendEvent(evCtx, machines.Connect, nil); err != nil {
		t.Fatalf("initial Connect failed: %v", err)
	}
	var previousSession *models.MeshsyncDataHandler
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if s := mCtx.MesheryCtrlsHelper.GetMeshSyncDataHandlersForEachContext(); s != nil {
			previousSession = s
			break
		}
		runtime.Gosched()
	}
	if previousSession == nil {
		t.Fatal("failed to attach the initial MeshSync session via Connect")
	}

	// 2. Real outage probe moves DB & FSM to NOTFOUND.
	srv.reachable.Store(false)
	outageDone := make(chan struct{})
	ctx := context.WithValue(context.Background(), models.TokenCtxKey, "")
	h.discoverK8sContext(ctx, provider, "", user.ID, k8sCtx, func(_ *events.Event, _ error) {
		close(outageDone)
	}, false)
	select {
	case <-outageDone:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for outage probe")
	}
	if got := provider.status(); got != connections.NOTFOUND {
		t.Fatalf("DB status after outage = %q, want %q", got, connections.NOTFOUND)
	}
	if got := inst.GetCurrentState(); got != machines.NOTFOUND {
		t.Fatalf("FSM CurrentState after outage = %q, want %q", got, machines.NOTFOUND)
	}

	// 3. Recovery probe moves DB & FSM back to CONNECTED, registers CRD components, and replaces MeshSync session.
	srv.reachable.Store(true)
	remote := &remoteWithPersisterProvider{raceProbeProvider: provider}
	probeDone := make(chan struct{})
	h.discoverK8sContext(ctx, remote, "", user.ID, k8sCtx, func(_ *events.Event, _ error) {
		close(probeDone)
	}, true)

	select {
	case <-probeDone:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for recovery probe")
	}

	if got := provider.status(); got != connections.CONNECTED {
		t.Errorf("DB status after recovery = %q, want %q", got, connections.CONNECTED)
	}
	if got := inst.GetCurrentState(); got != machines.CONNECTED {
		t.Errorf("FSM CurrentState after recovery = %q, want %q", got, machines.CONNECTED)
	}
	if srv.livezCalled.Load() == 0 {
		t.Error("expected /livez PingTest to be called on recovery")
	}
	if got := provider.serverIDMetadata(); got != srv.clusterUID {
		t.Errorf("persisted kubernetesServerId = %q, want %q", got, srv.clusterUID)
	}

	deadline = time.Now().Add(5 * time.Second)
	var registeredCount int64
	for time.Now().Before(deadline) {
		session := mCtx.MesheryCtrlsHelper.GetMeshSyncDataHandlersForEachContext()
		_ = regDB.DB.Table("component_definition_dbs").Count(&registeredCount)
		regStatus, _ := mCtx.K8sCompRegHelper.GetContextRegistrationStatus(k8sCtx.ID)
		if session != nil && session != previousSession && registeredCount > 0 && regStatus == models.RegistrationComplete {
			break
		}
		runtime.Gosched()
	}
	if session := mCtx.MesheryCtrlsHelper.GetMeshSyncDataHandlersForEachContext(); session == nil || session == previousSession {
		t.Error("recovery did not attach a new MeshSync session")
	}
	if registeredCount == 0 {
		t.Errorf("recovery did not register Widget CRD component in RegistryManager (regCalls=%d)", srv.registrationCalls.Load())
	}

	// Subsequent user Disconnect must succeed cleanly.
	provider.setStatus(connections.DISCONNECTED)
	if _, err := inst.SendEvent(evCtx, machines.Disconnect, nil); err != nil {
		t.Fatalf("Disconnect after recovery failed: %v", err)
	}
	if got := inst.GetCurrentState(); got != machines.DISCONNECTED {
		t.Errorf("FSM CurrentState after Disconnect = %q, want %q", got, machines.DISCONNECTED)
	}
	if !mCtx.IsDisconnected() {
		t.Error("expected MachineCtx.IsDisconnected() to be true after Disconnect")
	}
}

func TestK8sFSMMiddlewareRecoveryDoesNotBreakQueuedUserConnect(t *testing.T) {
	t.Run("queued Connect succeeds when recovery already moved FSM to CONNECTED", func(t *testing.T) {
		srv := newProbeBarrierK8sServer(t, true, 0)
		h, provider, inst, connID, user := newRaceProbeFixture(t, connections.NOTFOUND, machines.NOTFOUND, srv.server.URL)

		probeDone := make(chan struct{})
		k8sCtx := makeTestK8sContextForURL(connID, "race-ctx", srv.server.URL)
		ctx := context.WithValue(context.Background(), models.TokenCtxKey, "")
		h.discoverK8sContext(ctx, provider, "", user.ID, k8sCtx, func(_ *events.Event, _ error) {
			close(probeDone)
		}, true)

		select {
		case <-probeDone:
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for recovery probe")
		}

		// Now a queued user Connect arrives after FSM is already CONNECTED.
		evCtx := context.WithValue(context.Background(), models.TokenCtxKey, "")
		if _, err := inst.SendEvent(evCtx, machines.Connect, nil); err != nil {
			t.Fatalf("queued user Connect after recovery failed: %v", err)
		}
		if got := inst.GetCurrentState(); got != machines.CONNECTED {
			t.Errorf("FSM CurrentState = %q, want %q", got, machines.CONNECTED)
		}
	})

	t.Run("user Connect and Discovery succeed when probe moved FSM to NOTFOUND", func(t *testing.T) {
		srv := newProbeBarrierK8sServer(t, false, 0)
		h, provider, inst, connID, user := newRaceProbeFixture(t, connections.CONNECTED, machines.CONNECTED, srv.server.URL)

		probeDone := make(chan struct{})
		k8sCtx := makeTestK8sContextForURL(connID, "race-ctx", srv.server.URL)
		ctx := context.WithValue(context.Background(), models.TokenCtxKey, "")
		h.discoverK8sContext(ctx, provider, "", user.ID, k8sCtx, func(_ *events.Event, _ error) {
			close(probeDone)
		}, false)

		select {
		case <-probeDone:
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for unreachable probe")
		}

		if got := provider.status(); got != connections.NOTFOUND {
			t.Fatalf("DB status = %q, want %q", got, connections.NOTFOUND)
		}
		if got := inst.GetCurrentState(); got != machines.NOTFOUND {
			t.Fatalf("FSM CurrentState = %q, want %q", got, machines.NOTFOUND)
		}

		// User-triggered Re-discover (Discovery) must succeed from NOTFOUND.
		srv.reachable.Store(true)
		provider.setStatus(connections.DISCOVERED)
		evCtx := context.WithValue(context.Background(), models.TokenCtxKey, "")
		if _, err := inst.SendEvent(evCtx, machines.Discovery, nil); err != nil {
			t.Fatalf("user Discovery from NOTFOUND failed: %v", err)
		}
	})
}

func TestK8sFSMMiddlewareProbeAndUpdateContextNoDeadlock(t *testing.T) {
	srv := newProbeBarrierK8sServer(t, true, 0)
	h, provider, inst, connID, user := newRaceProbeFixture(t, connections.CONNECTED, machines.CONNECTED, srv.server.URL)

	ctx := context.WithValue(context.Background(), models.TokenCtxKey, "")
	var wg sync.WaitGroup
	wg.Add(2)

	go func() {
		defer wg.Done()
		for i := 0; i < 20; i++ {
			mCtx := inst.GetContext().(*kubernetes.MachineCtx)
			_, _ = mCtx.ProbeReachability(ctx, inst, provider, "", user.ID, uuid.Nil)
		}
	}()

	go func() {
		defer wg.Done()
		for i := 0; i < 20; i++ {
			inst.UpdateContext(func(oldCtx interface{}) interface{} {
				stored := oldCtx.(*kubernetes.MachineCtx)
				rotated := makeTestK8sContextForURL(connID, "race-ctx", srv.server.URL)
				rotated.Auth = map[string]interface{}{
					"name": "race-ctx-user",
					"user": map[string]interface{}{
						"token": fmt.Sprintf("rotated-token-%d", i),
					},
				}
				_, _ = stored.RefreshK8sContext(*rotated, models.NewServerEvent(context.Background()), h.log)
				return stored
			})
		}
	}()

	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("deadlock between ProbeReachability and UpdateContext(RefreshK8sContext)")
	}
}

type remoteWithPersisterProvider struct {
	*raceProbeProvider
	db          *database.Handler
	updateCalls atomic.Int32
}

func (p *remoteWithPersisterProvider) GetProviderType() models.ProviderType {
	return models.RemoteProviderType
}

func (p *remoteWithPersisterProvider) GetGenericPersister() *database.Handler {
	return p.db
}

func (p *remoteWithPersisterProvider) UpdateConnectionById(token string, conn *connections.ConnectionPayload, connId string) (*connections.Connection, error) {
	p.updateCalls.Add(1)
	return p.raceProbeProvider.UpdateConnectionById(token, conn, connId)
}

func TestUpdateK8sContextMetadataIfManaged_RemoteProviderWithGenericPersister(t *testing.T) {
	connID := uuid.Must(uuid.NewV4())
	serverUID := uuid.Must(uuid.NewV4())
	base := &raceProbeProvider{
		connection: &connections.Connection{
			ID:       connID,
			Kind:     "kubernetes",
			Status:   connections.CONNECTED,
			Metadata: map[string]interface{}{},
		},
	}
	db := newProbeDB(t, &connections.Connection{}, &models.K8sContext{})
	localRow := connections.Connection{ID: connID, Name: "local-cluster", Kind: "kubernetes", Status: connections.CONNECTED, Metadata: map[string]any{"version": "local-version"}}
	if err := db.Create(&localRow).Error; err != nil {
		t.Fatal(err)
	}
	prov := &remoteWithPersisterProvider{raceProbeProvider: base, db: db}
	k8sCtx := models.K8sContext{
		ConnectionID:       connID.String(),
		KubernetesServerID: &serverUID,
		Version:            "v1.30.0",
	}
	if err := models.UpdateK8sContextMetadataIfManaged(prov, "tok", k8sCtx); err != nil {
		t.Fatalf("UpdateK8sContextMetadataIfManaged: %v", err)
	}
	if got := prov.updateCalls.Load(); got != 1 {
		t.Errorf("RemoteProvider UpdateConnectionById calls = %d, want 1", got)
	}
	if got := base.serverIDMetadata(); got != serverUID.String() {
		t.Errorf("persisted kubernetesServerId = %q, want %q", got, serverUID.String())
	}
	var stored connections.Connection
	if err := db.First(&stored, "id = ?", connID).Error; err != nil {
		t.Fatal(err)
	}
	if len(stored.Metadata) != 1 || stored.Metadata["version"] != "local-version" {
		t.Errorf("remote backfill changed the local row: %v", stored.Metadata)
	}
}

func TestUpdateK8sContextMetadataIfManaged_RemoteSkipsPutWhenOnlyVersionChanged(t *testing.T) {
	connID := uuid.Must(uuid.NewV4())
	serverUID := uuid.Must(uuid.NewV4())
	base := &raceProbeProvider{
		connection: &connections.Connection{
			ID:     connID,
			Kind:   "kubernetes",
			Status: connections.CONNECTED,
			Metadata: map[string]interface{}{
				"kubernetesServerId": serverUID.String(),
				"version":            "v1.30.0",
			},
		},
	}
	prov := &remoteWithPersisterProvider{
		raceProbeProvider: base,
		db:                &database.Handler{},
	}
	k8sCtx := models.K8sContext{
		ConnectionID:       connID.String(),
		KubernetesServerID: &serverUID,
		Version:            "v1.31.0",
	}
	if err := models.UpdateK8sContextMetadataIfManaged(prov, "tok", k8sCtx); err != nil {
		t.Fatalf("UpdateK8sContextMetadataIfManaged: %v", err)
	}
	if got := prov.updateCalls.Load(); got != 0 {
		t.Errorf("RemoteProvider UpdateConnectionById calls = %d, want 0 when only version changed", got)
	}
}

type localWithPersisterProvider struct {
	*raceProbeProvider
	db *database.Handler
}

func (p *localWithPersisterProvider) GetProviderType() models.ProviderType {
	return models.LocalProviderType
}

func (p *localWithPersisterProvider) GetGenericPersister() *database.Handler {
	return p.db
}

func TestUpdateK8sContextMetadataIfManaged_LocalSQLitePreservesControllersConfig(t *testing.T) {
	db := newProbeDB(t, &connections.Connection{}, &models.K8sContext{})
	gdb := db.DB

	connID := uuid.Must(uuid.NewV4())
	serverUID := uuid.Must(uuid.NewV4())
	initial := connections.Connection{
		ID:     connID,
		Name:   "local-cluster",
		Kind:   "kubernetes",
		Status: connections.CONNECTED,
		Metadata: map[string]interface{}{
			"controllers_config": map[string]interface{}{
				"meshsync": map[string]interface{}{"enabled": true},
			},
		},
	}
	if err := gdb.Create(&initial).Error; err != nil {
		t.Fatalf("create connection: %v", err)
	}

	prov := &localWithPersisterProvider{
		raceProbeProvider: &raceProbeProvider{},
		db:                db,
	}
	k8sCtx := models.K8sContext{
		ConnectionID:       connID.String(),
		KubernetesServerID: &serverUID,
		Version:            "v1.31.0",
	}
	if err := models.UpdateK8sContextMetadataIfManaged(prov, "", k8sCtx); err != nil {
		t.Fatalf("UpdateK8sContextMetadataIfManaged: %v", err)
	}

	var stored connections.Connection
	if err := gdb.Where("id = ?", connID).First(&stored).Error; err != nil {
		t.Fatalf("read connection: %v", err)
	}
	if got, _ := stored.Metadata["kubernetesServerId"].(string); got != serverUID.String() {
		t.Errorf("kubernetesServerId = %q, want %q", got, serverUID.String())
	}
	if got, _ := stored.Metadata["version"].(string); got != "v1.31.0" {
		t.Errorf("version = %q, want %q", got, "v1.31.0")
	}
	if _, ok := stored.Metadata["controllers_config"]; !ok {
		t.Errorf("controllers_config was erased from metadata: %+v", stored.Metadata)
	}
}

type blockingStatusProvider struct {
	*raceProbeProvider
	inWrite      chan struct{}
	releaseWrite chan struct{}
	writeOnce    sync.Once
}

func (p *blockingStatusProvider) UpdateConnectionStatusIf(token string, connectionID core.Uuid, fromStatuses []connections.ConnectionStatus, newStatus connections.ConnectionStatus) (bool, *connections.Connection, error) {
	p.writeOnce.Do(func() { close(p.inWrite) })
	<-p.releaseWrite
	return p.raceProbeProvider.UpdateConnectionStatusIf(token, connectionID, fromStatuses, newStatus)
}

func TestProbeReachabilityDoesNotHoldFSMMutexAcrossStatusWrite(t *testing.T) {
	srv := newProbeBarrierK8sServer(t, true, 0)
	h, base, inst, connID, user := newRaceProbeFixture(t, connections.CONNECTED, machines.CONNECTED, srv.server.URL)
	prov := &blockingStatusProvider{
		raceProbeProvider: base,
		inWrite:           make(chan struct{}),
		releaseWrite:      make(chan struct{}),
	}
	t.Cleanup(func() {
		select {
		case <-prov.releaseWrite:
		default:
			close(prov.releaseWrite)
		}
	})

	probeDone := make(chan struct{})
	k8sCtx := makeTestK8sContextForURL(connID, "race-ctx", srv.server.URL)
	ctx := context.WithValue(context.Background(), models.TokenCtxKey, "")
	h.discoverK8sContext(ctx, prov, "", user.ID, k8sCtx, func(_ *events.Event, _ error) {
		close(probeDone)
	}, false)

	select {
	case <-prov.inWrite:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for UpdateConnectionStatusIf")
	}

	// inst.mx must not be held while UpdateConnectionStatusIf is blocked.
	completeWhileProbePaused(t, func() error {
		_ = inst.GetCurrentState()
		return nil
	})
	close(prov.releaseWrite)
	select {
	case <-probeDone:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for probe to finish")
	}
}

func TestProbeReachabilityInvalidatedAcrossIgnoreAndRegister(t *testing.T) {
	srv := newProbeBarrierK8sServer(t, false, 1)
	defer srv.release()
	h, provider, inst, connID, user := newRaceProbeFixture(t, connections.CONNECTED, machines.CONNECTED, srv.server.URL)

	probeDone := make(chan struct{})
	k8sCtx := makeTestK8sContextForURL(connID, "race-ctx", srv.server.URL)
	ctx := context.WithValue(context.Background(), models.TokenCtxKey, "")
	h.discoverK8sContext(ctx, provider, "", user.ID, k8sCtx, func(_ *events.Event, _ error) {
		close(probeDone)
	}, false)

	select {
	case <-srv.probeStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for paused probe")
	}

	// Ignore -> Register -> Connect with cluster now reachable.
	evCtx := context.WithValue(context.Background(), models.TokenCtxKey, "")
	provider.setStatus(connections.IGNORED)
	if _, err := inst.SendEvent(evCtx, machines.Ignore, nil); err != nil {
		t.Fatalf("Ignore failed: %v", err)
	}
	srv.reachable.Store(true)
	provider.setStatus(connections.REGISTERED)
	if _, err := inst.SendEvent(evCtx, machines.Register, nil); err != nil {
		t.Fatalf("Register failed: %v", err)
	}
	provider.setStatus(connections.CONNECTED)
	if got := inst.GetCurrentState(); got != machines.CONNECTED {
		t.Fatalf("FSM CurrentState after Register->Connect = %q, want %q", got, machines.CONNECTED)
	}

	srv.release()
	select {
	case <-probeDone:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for stale probe")
	}

	if got := provider.status(); got != connections.CONNECTED {
		t.Errorf("stale probe overwrote CONNECTED to %q", got)
	}
}

func TestProbeReachabilityRecoversWhenVersionStalls(t *testing.T) {
	clusterUID := uuid.Must(uuid.NewV4()).String()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/namespaces/kube-system":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"metadata": map[string]string{"uid": clusterUID},
			})
		case "/version":
			<-r.Context().Done()
		case "/livez":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("ok"))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	_, provider, inst, connID, user := newRaceProbeFixture(t, connections.NOTFOUND, machines.NOTFOUND, srv.URL)
	mCtx := inst.GetContext().(*kubernetes.MachineCtx)
	probeCtx, cancel := context.WithTimeout(context.Background(), 600*time.Millisecond)
	defer cancel()

	ev, err := mCtx.ProbeReachability(probeCtx, inst, provider, "", user.ID, uuid.Nil)
	if err != nil {
		t.Fatalf("ProbeReachability failed when /version stalled: %v", err)
	}
	if ev == nil || ev.ResolvedAt == nil {
		t.Fatalf("expected resolution event, got %+v", ev)
	}
	if got := provider.status(); got != connections.CONNECTED {
		t.Errorf("status = %q, want %q", got, connections.CONNECTED)
	}
	if got := inst.GetCurrentState(); got != machines.CONNECTED {
		t.Errorf("FSM state = %q, want %q", got, machines.CONNECTED)
	}
	_ = connID
}

func TestUpdateK8sContextMetadataIfManaged_SkipsRetypedAndPreservesUpdatedAt(t *testing.T) {
	db := newProbeDB(t, &connections.Connection{}, &models.K8sContext{})
	gdb := db.DB

	connID := uuid.Must(uuid.NewV4())
	serverUID := uuid.Must(uuid.NewV4())
	oldTime := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)

	retypedID := uuid.Must(uuid.NewV4())
	if err := gdb.Create(&connections.Connection{
		ID:     retypedID,
		Name:   "retyped",
		Kind:   "prometheus",
		Status: connections.CONNECTED,
	}).Error; err != nil {
		t.Fatal(err)
	}

	if err := gdb.Create(&connections.Connection{
		ID:     connID,
		Name:   "k8s-cluster",
		Kind:   "kubernetes",
		Status: connections.CONNECTED,
	}).Error; err != nil {
		t.Fatal(err)
	}
	if err := gdb.Create(&models.K8sContext{
		ID:           "ctx-1",
		ConnectionID: connID.String(),
		Name:         "k8s-cluster",
		UpdatedAt:    &oldTime,
	}).Error; err != nil {
		t.Fatal(err)
	}

	prov := &localWithPersisterProvider{
		raceProbeProvider: &raceProbeProvider{},
		db:                db,
	}

	if err := models.UpdateK8sContextMetadataIfManaged(prov, "", models.K8sContext{
		ConnectionID:       retypedID.String(),
		KubernetesServerID: &serverUID,
		Version:            "v1.31.0",
	}); err != nil {
		t.Fatal(err)
	}
	var retyped connections.Connection
	if err := gdb.First(&retyped, "id = ?", retypedID).Error; err != nil {
		t.Fatal(err)
	}
	if len(retyped.Metadata) != 0 {
		t.Errorf("retyped connection metadata was modified: %+v", retyped.Metadata)
	}

	if err := models.UpdateK8sContextMetadataIfManaged(prov, "", models.K8sContext{
		ConnectionID:       connID.String(),
		KubernetesServerID: &serverUID,
		Version:            "v1.31.0",
	}); err != nil {
		t.Fatal(err)
	}
	var storedCtx models.K8sContext
	if err := gdb.First(&storedCtx, "connection_id = ?", connID.String()).Error; err != nil {
		t.Fatal(err)
	}
	if storedCtx.UpdatedAt == nil || !storedCtx.UpdatedAt.Equal(oldTime) {
		t.Errorf("k8s_contexts.updated_at advanced from %v to %v", oldTime, storedCtx.UpdatedAt)
	}
}

func TestReportMachineOutcomeBroadcastsRecurrenceWhenCreated(t *testing.T) {
	broadcaster := models.NewBroadcaster("test")
	userID := core.Uuid(uuid.Must(uuid.NewV4()))
	ch, unsub := broadcaster.Subscribe(userID)
	t.Cleanup(unsub)

	h := &Handler{
		config: &models.HandlerConfig{EventBroadcaster: broadcaster},
		log:    newTestLogger(t),
	}
	prov := &recordingEventsProvider{}
	key := "k8s-connection-unreachable"
	ev := events.NewEvent().WithDescription("unreachable").Build()
	ev.CorrelationKey = &key

	h.reportMachineOutcome(prov, "", userID, ev, nil)

	select {
	case <-ch:
	case <-time.After(time.Second):
		t.Fatal("expected recurrence with EventCreated disposition to be broadcast")
	}
}

func TestK8sFSMMiddlewareProbeCommitSerializesCredentialRotation(t *testing.T) {
	srv := newProbeBarrierK8sServer(t, false, 1)
	h, provider, inst, connID, user := newRaceProbeFixture(t, connections.CONNECTED, machines.CONNECTED, srv.server.URL)

	probeDone := make(chan struct{})
	k8sCtx := makeTestK8sContextForURL(connID, "race-ctx", srv.server.URL)
	ctx := context.WithValue(context.Background(), models.TokenCtxKey, "")
	h.discoverK8sContext(ctx, provider, "", user.ID, k8sCtx, func(_ *events.Event, _ error) {
		close(probeDone)
	}, false)

	select {
	case <-srv.probeStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for probe to enter Kubernetes HTTP handler")
	}

	// Rotate credentials while the old unreachable probe is paused in flight,
	// before it reaches the probeCommitLock-guarded status write.
	rotated := makeTestK8sContextForURL(connID, "race-ctx", srv.server.URL)
	rotated.Auth = map[string]interface{}{
		"name": "race-ctx-user",
		"user": map[string]interface{}{"token": "rotated-token"},
	}
	inst.UpdateContext(func(oldCtx interface{}) interface{} {
		stored := oldCtx.(*kubernetes.MachineCtx)
		if _, err := stored.RefreshK8sContext(*rotated, models.NewServerEvent(context.Background()), h.log); err != nil {
			t.Errorf("RefreshK8sContext: %v", err)
		}
		return stored
	})

	srv.release()
	select {
	case <-probeDone:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for probe to finish")
	}

	if got := provider.status(); got != connections.CONNECTED {
		t.Errorf("DB status = %q, want %q (rotated credentials must block stale commit)", got, connections.CONNECTED)
	}
	if got := inst.GetCurrentState(); got != machines.CONNECTED {
		t.Errorf("FSM CurrentState = %q, want %q", got, machines.CONNECTED)
	}
}

type failingStatusUpdateProvider struct {
	*raceProbeProvider
}

func (p *failingStatusUpdateProvider) UpdateConnectionStatusIf(_ string, _ core.Uuid, _ []connections.ConnectionStatus, _ connections.ConnectionStatus) (bool, *connections.Connection, error) {
	return false, nil, fmt.Errorf("simulated status write failure")
}

func TestReportBackgroundDiscovery_ReportsStatusUpdateFailureEvent(t *testing.T) {
	srv := newProbeBarrierK8sServer(t, false, 0)
	h, baseProvider, inst, connID, user := newRaceProbeFixture(t, connections.CONNECTED, machines.CONNECTED, srv.server.URL)

	broadcaster := models.NewBroadcaster("test")
	h.config.EventBroadcaster = broadcaster
	ch, unsub := broadcaster.Subscribe(user.ID)
	t.Cleanup(unsub)

	prov := &failingStatusUpdateProvider{raceProbeProvider: baseProvider}
	mCtx := inst.GetContext().(*kubernetes.MachineCtx)
	ev, err := mCtx.ProbeReachability(context.Background(), inst, prov, "", user.ID, uuid.Nil)
	if err == nil {
		t.Fatal("expected ProbeReachability to return status update error")
	}

	h.reportBackgroundDiscovery(prov, "", user.ID, ev, err)

	if got := baseProvider.eventsCount(); got != 1 {
		t.Fatalf("persisted events = %d, want 1 (status update failure must not be swallowed)", got)
	}
	select {
	case <-ch:
	case <-time.After(time.Second):
		t.Fatal("expected status update failure event to be broadcast")
	}
	_ = connID
}

func TestK8sFSMMiddlewareIgnoredThenRegisterNotFoundRecovers(t *testing.T) {
	srv := newProbeBarrierK8sServer(t, false, 0)
	h, provider, inst, connID, user := newRaceProbeFixture(t, connections.CONNECTED, machines.CONNECTED, srv.server.URL)

	evCtx := context.WithValue(context.Background(), models.TokenCtxKey, "")
	if _, err := inst.SendEvent(evCtx, machines.Ignore, nil); err != nil {
		t.Fatalf("Ignore failed: %v", err)
	}

	// Explicit user Register while cluster is unreachable moves IGNORED -> NOTFOUND
	// and must reopen the lifecycle so background recovery can succeed later.
	if _, err := inst.SendEvent(evCtx, machines.Register, nil); err == nil {
		t.Fatal("expected Register while cluster is unreachable to return ping error")
	}
	if got := inst.GetCurrentState(); got != machines.NOTFOUND {
		t.Fatalf("FSM CurrentState = %q, want %q", got, machines.NOTFOUND)
	}
	mCtx := inst.GetContext().(*kubernetes.MachineCtx)
	if mCtx.IsDisconnected() {
		t.Fatal("expected Register to clear disconnected flag even when ping fails")
	}

	srv.reachable.Store(true)
	provider.setStatus(connections.NOTFOUND)
	probeDone := make(chan struct{})
	k8sCtx := makeTestK8sContextForURL(connID, "race-ctx", srv.server.URL)
	h.discoverK8sContext(evCtx, provider, "", user.ID, k8sCtx, func(_ *events.Event, _ error) {
		close(probeDone)
	}, true)

	select {
	case <-probeDone:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for recovery probe after Ignore->Register")
	}

	if got := provider.status(); got != connections.CONNECTED {
		t.Errorf("DB status = %q, want %q", got, connections.CONNECTED)
	}
	if got := inst.GetCurrentState(); got != machines.CONNECTED {
		t.Errorf("FSM CurrentState = %q, want %q", got, machines.CONNECTED)
	}
}
