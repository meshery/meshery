package handlers

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/machines"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/models/events"
	meshsyncmodel "github.com/meshery/meshsync/pkg/model"
	"github.com/meshery/schemas/models/core"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type blockingDiscoveryAction struct {
	started chan struct{}
	release chan struct{}
	count   atomic.Int32
}

func (a *blockingDiscoveryAction) ExecuteOnEntry(context.Context, interface{}, interface{}) (machines.EventType, *events.Event, error) {
	return machines.NoOp, nil, nil
}

func (a *blockingDiscoveryAction) Execute(context.Context, interface{}, interface{}) (machines.EventType, *events.Event, error) {
	a.count.Add(1)
	if a.started != nil {
		select {
		case a.started <- struct{}{}:
		default:
		}
	}
	if a.release != nil {
		<-a.release
	}
	return machines.NoOp, nil, nil
}

func (a *blockingDiscoveryAction) ExecuteOnExit(context.Context, interface{}, interface{}) (machines.EventType, *events.Event, error) {
	return machines.NoOp, nil, nil
}

func TestK8sDiscoveryThrottle(t *testing.T) {
	clock := &fakeClock{now: time.Now()}
	throttle := newK8sDiscoveryThrottle(clock.Now, k8sDiscoveryCooldown)

	if !throttle.tryStart("") {
		t.Fatal("empty key must be allowed")
	}

	if !throttle.tryStart("conn-1") {
		t.Fatal("first start for conn-1 must be allowed")
	}
	if throttle.tryStart("conn-1") {
		t.Fatal("concurrent start while conn-1 is in-flight must be rejected")
	}
	if !throttle.tryStart("conn-2") {
		t.Fatal("independent conn-2 must start while conn-1 is in-flight")
	}

	// Advancing past the cooldown must still block conn-1 while it remains in-flight.
	clock.advance(k8sDiscoveryCooldown + time.Second)
	if throttle.tryStart("conn-1") {
		t.Fatal("conn-1 must remain blocked while still in-flight even past cooldown")
	}

	throttle.finish("conn-1")
	throttle.finish("conn-2")

	// Still inside the cooldown starting from finish().
	if throttle.tryStart("conn-1") {
		t.Fatal("conn-1 must stay throttled within cooldown after finish")
	}

	// Advancing past cooldown allows conn-1 and prunes idle conn-2.
	clock.advance(k8sDiscoveryCooldown + time.Second)
	if !throttle.tryStart("conn-1") {
		t.Fatal("conn-1 must be allowed after cooldown elapses")
	}
	throttle.mu.Lock()
	_, hasConn2 := throttle.entries["conn-2"]
	throttle.mu.Unlock()
	if hasConn2 {
		t.Fatal("expired idle entry conn-2 should be pruned")
	}
	throttle.finish("conn-1")
}

func newConnectedDiscoveryFixture(t *testing.T, action machines.Action) (*Handler, *notFoundProbeTestProvider, *fakeClock, core.Uuid, *models.User) {
	t.Helper()
	h, provider, clock, connectionID, user, _ := newNotFoundProbeFixture(t, action)
	h.k8sDiscoveryThrottle = newK8sDiscoveryThrottle(clock.Now, k8sDiscoveryCooldown)

	// Mark the connection as CONNECTED and clear the NOTFOUND page so the test
	// isolates the connected K8sFSMMiddleware discovery loop.
	provider.mu.Lock()
	provider.connection.Status = connections.CONNECTED
	emptyPage, err := json.Marshal(models.MesheryK8sContextPage{Page: 0, PageSize: 25, TotalCount: 0, Contexts: []*models.K8sContext{}})
	if err != nil {
		provider.mu.Unlock()
		t.Fatalf("marshal empty page: %v", err)
	}
	provider.notFoundPage = emptyPage
	provider.mu.Unlock()

	if inst, ok := h.ConnectionToStateMachineInstanceTracker.Get(connectionID); ok {
		inst.CurrentState = machines.CONNECTED
		inst.PreviousState = machines.REGISTERED
	}
	return h, provider, clock, connectionID, user
}

func TestK8sFSMMiddleware_DebouncesConnectedDiscovery(t *testing.T) {
	probed := make(chan struct{}, 32)
	action := &probeCountingAction{probed: probed}
	h, provider, clock, connectionID, user := newConnectedDiscoveryFixture(t, action)

	connected := []*models.K8sContext{{
		ID:           "ctx-" + connectionID.String(),
		Name:         "connected-ctx",
		ConnectionID: connectionID.String(),
	}}

	// Fire 20 concurrent K8sFSMMiddleware calls simulating an API/sync burst.
	const burst = 20
	start := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(burst)
	for i := 0; i < burst; i++ {
		go func() {
			defer wg.Done()
			<-start
			runFSMWithConnected(t, h, provider, user, connected)
		}()
	}
	close(start)
	wg.Wait()

	waitForProbes(t, probed, 1)
	// Allow the single probe goroutine to finish and clear in-flight state.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		h.k8sDiscoveryThrottle.mu.Lock()
		inFlight := h.k8sDiscoveryThrottle.entries[connectionID.String()].inFlight
		h.k8sDiscoveryThrottle.mu.Unlock()
		if !inFlight {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	// Sequential calls within the cooldown window must not launch extra probes.
	for i := 0; i < 5; i++ {
		runFSMWithConnected(t, h, provider, user, connected)
	}
	select {
	case <-probed:
		t.Fatal("connected cluster was re-probed inside the cooldown window")
	case <-time.After(150 * time.Millisecond):
	}

	// After the cooldown window passes, the next call probes once again.
	clock.advance(k8sDiscoveryCooldown + time.Second)
	runFSMWithConnected(t, h, provider, user, connected)
	waitForProbes(t, probed, 1)
	select {
	case <-probed:
		t.Fatal("expected only one probe after cooldown elapsed")
	case <-time.After(150 * time.Millisecond):
	}
}

func TestK8sFSMMiddleware_SkipsDiscoveryWhileInFlight(t *testing.T) {
	action := &blockingDiscoveryAction{
		started: make(chan struct{}, 4),
		release: make(chan struct{}),
	}
	h, provider, clock, connectionID, user := newConnectedDiscoveryFixture(t, action)

	connected := []*models.K8sContext{{
		ID:           "ctx-" + connectionID.String(),
		Name:         "slow-ctx",
		ConnectionID: connectionID.String(),
	}}

	runFSMWithConnected(t, h, provider, user, connected)
	select {
	case <-action.started:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for first Discovery probe to start")
	}

	// Even if cooldown expires while Discovery is still running, do not reset
	// the state machine or start a concurrent Discovery goroutine.
	clock.advance(k8sDiscoveryCooldown + time.Second)
	runFSMWithConnected(t, h, provider, user, connected)
	time.Sleep(100 * time.Millisecond)
	if got := action.count.Load(); got != 1 {
		close(action.release)
		t.Fatalf("Discovery executions while first was in-flight = %d, want 1", got)
	}

	close(action.release)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		h.k8sDiscoveryThrottle.mu.Lock()
		inFlight := h.k8sDiscoveryThrottle.entries[connectionID.String()].inFlight
		h.k8sDiscoveryThrottle.mu.Unlock()
		if !inFlight {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	clock.advance(k8sDiscoveryCooldown + time.Second)
	runFSMWithConnected(t, h, provider, user, connected)
	select {
	case <-action.started:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for Discovery probe after completion and cooldown")
	}
	if got := action.count.Load(); got != 2 {
		t.Fatalf("Discovery executions after completion and cooldown = %d, want 2", got)
	}
}

type telemetryQueryCheckProvider struct {
	*notFoundProbeTestProvider
	db *database.Handler
}

func (p *telemetryQueryCheckProvider) GetGenericPersister() *database.Handler {
	return p.db
}

func TestK8sFSMMiddleware_NoTelemetryWildcardScanOrQueueFanout(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&meshsyncmodel.KubernetesResource{}, &meshsyncmodel.KubernetesResourceObjectMeta{}); err != nil {
		t.Fatalf("automigrate: %v", err)
	}

	clusterUUID := uuid.Must(uuid.NewV4())
	res := meshsyncmodel.KubernetesResource{
		ID:        "svc-prom-1",
		ClusterID: clusterUUID.String(),
		Kind:      "Service",
		KubernetesResourceMeta: &meshsyncmodel.KubernetesResourceObjectMeta{
			ID:        "svc-prom-1",
			Name:      "prometheus-server",
			Namespace: "monitoring",
		},
	}
	if err := db.Create(&res).Error; err != nil {
		t.Fatalf("seed service: %v", err)
	}

	var wildcardScanQueries atomic.Int32
	if err := db.Callback().Query().Before("gorm:query").Register("test:detect_wildcard_scan", func(tx *gorm.DB) {
		sqlStr := strings.ToLower(tx.Statement.SQL.String())
		if strings.Contains(sqlStr, "grafana") || strings.Contains(sqlStr, "prometheus") || strings.Contains(sqlStr, "kubernetes_resources") {
			wildcardScanQueries.Add(1)
		}
	}); err != nil {
		t.Fatalf("register gorm callback: %v", err)
	}

	probed := make(chan struct{}, 8)
	action := &probeCountingAction{probed: probed}
	h, baseProvider, _, connectionID, user := newConnectedDiscoveryFixture(t, action)
	provider := &telemetryQueryCheckProvider{
		notFoundProbeTestProvider: baseProvider,
		db:                        &database.Handler{DB: db},
	}

	regQueue := models.GetMeshSyncRegistrationQueue()
	for {
		var drained bool
		select {
		case <-regQueue.RegChan:
		default:
			drained = true
		}
		if drained {
			break
		}
	}

	connected := []*models.K8sContext{{
		ID:                 "ctx-" + connectionID.String(),
		Name:               "connected-ctx",
		ConnectionID:       connectionID.String(),
		KubernetesServerID: &clusterUUID,
	}}
	runFSMWithConnected(t, h, provider, user, connected)
	waitForProbes(t, probed, 1)

	if got := wildcardScanQueries.Load(); got != 0 {
		t.Fatalf("expected 0 request-path kubernetes_resources/LIKE telemetry queries, got %d", got)
	}
	select {
	case item := <-regQueue.RegChan:
		t.Fatalf("expected no regQueue.Send from K8sFSMMiddleware request path, got %+v", item.Obj.Kind)
	case <-time.After(100 * time.Millisecond):
	}
}
