package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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
	"github.com/meshery/meshkit/models/controllers"
	"github.com/meshery/meshkit/models/events"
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
	server       *httptest.Server
	probeStarted chan struct{}
	releaseProbe chan struct{}
	once         sync.Once
	reachable    atomic.Bool
	livezCalled  atomic.Int32
	probeCount   atomic.Int32
	clusterUID   string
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
				s.once.Do(func() {
					close(s.probeStarted)
					<-s.releaseProbe
				})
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
		case "/version":
			w.Header().Set("Content-Type", "application/json")
			if !s.reachable.Load() {
				w.WriteHeader(http.StatusInternalServerError)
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
	return s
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
			_, err := inst.SendEvent(evCtx, tc.userEvent, nil)
			if err != nil {
				t.Fatalf("user SendEvent(%s) failed: %v", tc.userEvent, err)
			}
			if tc.userEvent == machines.Delete {
				h.ConnectionToStateMachineInstanceTracker.CompareAndDelete(connID, inst)
			}

			// Release the paused probe and wait for it to finish.
			close(srv.releaseProbe)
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

	// Force fallback by returning empty LoadAllK8sContext when status != CONNECTED?
	// Here LoadAllK8sContext returns empty if connection status is DISCONNECTED, or we can
	// test with a provider whose LoadAllK8sContext returns empty while connection is CONNECTED.
	// Using a wrapper that returns empty LoadAllK8sContext exercises the fallback path.
	fallbackProv := &emptyLoadAllProvider{raceProbeProvider: provider}

	ctx := context.WithValue(context.Background(), models.TokenCtxKey, "")
	if _, err := KubernetesMiddleware(ctx, h, fallbackProv, user, []string{"all"}); err != nil {
		t.Fatalf("KubernetesMiddleware: %v", err)
	}

	select {
	case <-srv.probeStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for fallback probe")
	}

	// Disconnect while fallback probe is paused mid-flight.
	provider.setStatus(connections.DISCONNECTED)
	evCtx := context.WithValue(context.Background(), models.TokenCtxKey, "")
	if _, err := inst.SendEvent(evCtx, machines.Disconnect, nil); err != nil {
		t.Fatalf("Disconnect during fallback probe failed: %v", err)
	}
	close(srv.releaseProbe)

	// Wait for the background probe (call 2) to enter its conditional write / exit.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if provider.status() != connections.DISCONNECTED {
			t.Fatalf("fallback probe overwrote DISCONNECTED status to %q", provider.status())
		}
		time.Sleep(10 * time.Millisecond)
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
	inst.UpdateContext(func(oldCtx interface{}) interface{} {
		stored := oldCtx.(*kubernetes.MachineCtx)
		rotated := makeTestK8sContextForURL(connID, "race-ctx", srv.server.URL)
		rotated.Auth = map[string]interface{}{
			"name": "race-ctx-user",
			"user": map[string]interface{}{
				"token": "rotated-token",
			},
		}
		_, _ = stored.RefreshK8sContext(*rotated, models.NewServerEvent(context.Background()), h.log)
		return stored
	})

	close(srv.releaseProbe)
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

func TestK8sFSMMiddlewareRecoveryRegistersComponentsAndAllowsDisconnect(t *testing.T) {
	srv := newProbeBarrierK8sServer(t, true, 0)
	h, provider, inst, connID, user := newRaceProbeFixture(t, connections.NOTFOUND, machines.NOTFOUND, srv.server.URL)
	provider.mu.Lock()
	connections.MaterializeMeshsyncDeploymentMode(provider.connection.Metadata, connections.MeshsyncDeploymentModeEmbedded)
	provider.mu.Unlock()

	// Attach a real K8sCompRegHelper and MesheryCtrlsHelper to verify recovery triggers both.
	mCtx := inst.GetContext().(*kubernetes.MachineCtx)
	mCtx.K8sCompRegHelper = models.NewComponentsRegistrationHelper(h.log)
	mCtx.MesheryCtrlsHelper = models.NewMesheryControllersHelper(h.log, controllers.OperatorDeploymentConfig{}, nil, h.config.EventBroadcaster, provider, &user.ID)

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

	if got := provider.status(); got != connections.CONNECTED {
		t.Errorf("DB status after recovery = %q, want %q", got, connections.CONNECTED)
	}
	if got := inst.GetCurrentState(); got != machines.CONNECTED {
		t.Errorf("FSM CurrentState after recovery = %q, want %q", got, machines.CONNECTED)
	}
	if got := provider.eventsCount(); got != 1 {
		t.Fatalf("persisted events = %d, want 1 (ConditionUnreachable resolution)", got)
	}
	if ev := provider.persisted[0]; ev.ResolvedAt == nil {
		t.Error("expected resolution event with non-nil ResolvedAt")
	}
	if srv.livezCalled.Load() == 0 {
		t.Error("expected /livez PingTest to be called on recovery")
	}
	if got := provider.serverIDMetadata(); got != srv.clusterUID {
		t.Errorf("persisted kubernetesServerId = %q, want %q", got, srv.clusterUID)
	}

	// Verify MeshSync attachment/setup ran during NOTFOUND recovery before disconnecting.
	attachDeadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(attachDeadline) {
		if mCtx.MesheryCtrlsHelper.GetMeshsyncDeploymentMode() == connections.MeshsyncDeploymentModeEmbedded {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := mCtx.MesheryCtrlsHelper.GetMeshsyncDeploymentMode(); got != connections.MeshsyncDeploymentModeEmbedded {
		t.Errorf("MeshsyncDeploymentMode after recovery = %q, want %q", got, connections.MeshsyncDeploymentModeEmbedded)
	}

	// Subsequent user Disconnect must succeed cleanly.
	provider.setStatus(connections.DISCONNECTED)
	evCtx := context.WithValue(context.Background(), models.TokenCtxKey, "")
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

	t.Run("user Connect succeeds when probe wrote NOTFOUND while FSM stayed CONNECTED", func(t *testing.T) {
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
		if got := inst.GetCurrentState(); got != machines.CONNECTED {
			t.Fatalf("FSM CurrentState = %q, want %q", got, machines.CONNECTED)
		}

		// User Connect must still succeed from CONNECTED.
		provider.setStatus(connections.CONNECTED)
		evCtx := context.WithValue(context.Background(), models.TokenCtxKey, "")
		if _, err := inst.SendEvent(evCtx, machines.Connect, nil); err != nil {
			t.Fatalf("user Connect when FSM stayed CONNECTED failed: %v", err)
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
	// Non-nil GenericPersister (matching production RemoteProvider initialization).
	prov := &remoteWithPersisterProvider{
		raceProbeProvider: base,
		db:                &database.Handler{},
	}
	k8sCtx := models.K8sContext{
		ConnectionID:       connID.String(),
		KubernetesServerID: &serverUID,
		Version:            "v1.30.0",
	}
	if err := models.UpdateK8sContextMetadataIfManaged(prov, "tok", k8sCtx, machines.DiscoveryManagedStatuses); err != nil {
		t.Fatalf("UpdateK8sContextMetadataIfManaged: %v", err)
	}
	if got := prov.updateCalls.Load(); got != 1 {
		t.Errorf("RemoteProvider UpdateConnectionById calls = %d, want 1", got)
	}
	if got := base.serverIDMetadata(); got != serverUID.String() {
		t.Errorf("persisted kubernetesServerId = %q, want %q", got, serverUID.String())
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
	if err := models.UpdateK8sContextMetadataIfManaged(prov, "tok", k8sCtx, machines.DiscoveryManagedStatuses); err != nil {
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
	gdb, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := gdb.AutoMigrate(&connections.Connection{}); err != nil {
		t.Fatalf("automigrate connections: %v", err)
	}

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
		db:                &database.Handler{DB: gdb},
	}
	k8sCtx := models.K8sContext{
		ConnectionID:       connID.String(),
		KubernetesServerID: &serverUID,
		Version:            "v1.31.0",
	}
	if err := models.UpdateK8sContextMetadataIfManaged(prov, "", k8sCtx, machines.DiscoveryManagedStatuses); err != nil {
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
