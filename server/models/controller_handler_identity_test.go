package models

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/internal/sql"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/controllers"
	mesherykube "github.com/meshery/meshkit/utils/kubernetes"
	"github.com/meshery/schemas/models/core"
)

func TestSetOperatorDeployment_RefusesMismatchedClusterHandler(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatal(err)
	}

	ot := NewOperatorTracker(false)
	clusterA := newFakeCluster()
	clusterB := newFakeCluster()

	serverIDA := core.Uuid(uuid.Must(uuid.NewV4()))
	serverIDB := core.Uuid(uuid.Must(uuid.NewV4()))

	ctxA := connectionTo(serverIDA, "moved-conn")
	ctxA.ID = "ctx-a"
	ctxA.Server = "https://cluster-a.example.invalid:6443"
	ctxB := connectionTo(serverIDB, "moved-conn")
	ctxB.ID = "ctx-b"
	ctxB.Server = "https://cluster-b.example.invalid:6443"

	otherA := operatorModeConsumer(t, clusterA)
	otherB := operatorModeConsumer(t, clusterB)
	otherA.DeployUndeployedOperators(ot, connectionTo(serverIDA, "other-a"))
	otherB.DeployUndeployedOperators(ot, connectionTo(serverIDB, "other-b"))

	moved := operatorModeConsumer(t, clusterA)
	moved.log = log
	moved.ctxControllerIdentity = newControllerHandlerIdentity(ctxA)
	moved.DeployUndeployedOperators(ot, ctxA)
	ot.ReleaseOperatorClaimOnRefresh(ctxA, ctxB)
	ot.claimOperator(ctxB)

	published := subscribeSystemEvents(t, moved)

	if err := moved.SetOperatorDeployment(ot, ctxB, false); err == nil {
		t.Fatal("expected uninstall against mismatched cluster handler to fail")
	}
	if err := moved.SetOperatorDeployment(ot, ctxB, true); err == nil {
		t.Fatal("expected deploy against mismatched cluster handler to fail")
	}

	statusA, installsA, uninstallsA, _ := clusterA.snapshot()
	statusB, installsB, uninstallsB, _ := clusterB.snapshot()
	if uninstallsA != 0 || statusA != controllers.Deployed {
		t.Fatalf("Cluster A mutated unexpectedly: status=%v installs=%d uninstalls=%d", statusA, installsA, uninstallsA)
	}
	if uninstallsB != 0 || installsB != 1 || statusB != controllers.Deployed {
		t.Fatalf("Cluster B mutated unexpectedly: status=%v installs=%d uninstalls=%d", statusB, installsB, uninstallsB)
	}
	select {
	case msg := <-published:
		t.Fatalf("expected no warning event on refused mismatch, got %v", msg)
	default:
	}
}

func TestAddCtxControllerHandlers_ClearsForeignHandlersOnEarlyFailure(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatal(err)
	}

	idA := core.Uuid(uuid.Must(uuid.NewV4()))
	ctxA := K8sContext{
		ID:                 "ctx-a",
		Name:               "ctx-a",
		ConnectionID:       "conn-1",
		Server:             "https://cluster-a.example.invalid:6443",
		KubernetesServerID: &idA,
		Cluster: sql.Map{
			"name":    "cluster-a",
			"cluster": map[string]interface{}{"server": "https://cluster-a.example.invalid:6443"},
		},
		Auth: sql.Map{
			"name": "user-a",
			"user": map[string]interface{}{"token": "tok-a"},
		},
	}
	// Missing cluster/auth so GenerateKubeConfig fails for Cluster B.
	idB := core.Uuid(uuid.Must(uuid.NewV4()))
	badCtxB := K8sContext{
		ID:                 "ctx-b",
		Name:               "ctx-b",
		ConnectionID:       "conn-1",
		Server:             "https://cluster-b.example.invalid:6443",
		KubernetesServerID: &idB,
	}

	mch := NewMesheryControllersHelper(log, NewOperatorDeploymentConfig(nil), nil, nil, nil, nil)
	mch.AddCtxControllerHandlers(ctxA)
	if mch.GetControllerHandlersForEachContext() == nil {
		t.Fatal("expected Cluster A handlers to be attached")
	}
	mch.ctxOperatorStatus = controllers.Deployed

	mch.AddCtxControllerHandlers(badCtxB)
	if got := mch.GetControllerHandlersForEachContext(); got != nil {
		t.Fatalf("expected foreign Cluster A handlers to be cleared on Cluster B failure, got %v", got)
	}
	if got := mch.GetOperatorsStatusMap(); got != controllers.Unknown {
		t.Fatalf("expected operator status to reset to %v on foreign handler clear, got %v", controllers.Unknown, got)
	}
}

func TestRemoveMeshSyncDataHandler_SkipsMismatchedContextID(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatal(err)
	}

	mch := NewMesheryControllersHelper(log, controllers.OperatorDeploymentConfig{}, nil, nil, nil, nil)
	var stopCalls atomic.Int64
	mch.ctxMeshsyncDataHandler = NewMeshsyncDataHandler(nil, database.Handler{}, log, nil, uuid.Nil, uuid.Nil, uuid.Nil, "", func() {
		stopCalls.Add(1)
	})
	mch.ctxMeshsyncDataHandlerContextID = "ctx-b"

	mch.RemoveMeshSyncDataHandler(context.Background(), "ctx-a")
	if mch.GetMeshSyncDataHandlersForEachContext() == nil || stopCalls.Load() != 0 {
		t.Fatalf("mismatched RemoveMeshSyncDataHandler tore down live handler: attached=%v stopCalls=%d",
			mch.GetMeshSyncDataHandlersForEachContext() != nil, stopCalls.Load())
	}

	mch.RemoveMeshSyncDataHandler(context.Background(), "ctx-b")
	if mch.GetMeshSyncDataHandlersForEachContext() != nil || stopCalls.Load() != 1 {
		t.Fatalf("matching RemoveMeshSyncDataHandler did not tear down handler: attached=%v stopCalls=%d",
			mch.GetMeshSyncDataHandlersForEachContext() != nil, stopCalls.Load())
	}
}

func TestRemoveCtxControllerHandler_SkipsMismatchedContextID(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatal(err)
	}

	mch := NewMesheryControllersHelper(log, controllers.OperatorDeploymentConfig{}, nil, nil, nil, nil)
	mch.ctxControllerHandlers = map[MesheryController]controllers.IMesheryController{
		MesheryOperator: &clusterOperator{cluster: newFakeCluster()},
	}
	mch.ctxControllerIdentity = controllerHandlerIdentity{
		contextID: "ctx-b",
		server:    "https://cluster-b.example.invalid:6443",
	}
	mch.ctxOperatorStatus = controllers.Deployed

	mch.RemoveCtxControllerHandler(context.Background(), "ctx-a")
	if mch.GetControllerHandlersForEachContext() == nil {
		t.Fatal("mismatched RemoveCtxControllerHandler cleared Cluster B's handlers")
	}
	if got := mch.GetOperatorsStatusMap(); got != controllers.Deployed {
		t.Fatalf("mismatched RemoveCtxControllerHandler reset operator status: got %v, want %v", got, controllers.Deployed)
	}

	mch.RemoveCtxControllerHandler(context.Background(), "ctx-b")
	if mch.GetControllerHandlersForEachContext() != nil {
		t.Fatal("matching RemoveCtxControllerHandler did not clear Cluster B's handlers")
	}
	if got := mch.GetOperatorsStatusMap(); got != controllers.Unknown {
		t.Fatalf("matching RemoveCtxControllerHandler did not reset operator status: got %v, want %v", got, controllers.Unknown)
	}
}

func TestUpdateOperatorsStatusMap_IgnoresMismatchedClusterHandler(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatal(err)
	}

	clusterA := newFakeCluster()
	clusterA.status = controllers.Deployed

	mch := operatorModeConsumer(t, clusterA)
	mch.log = log
	mch.SetMeshsyncDeploymentMode(connections.MeshsyncDeploymentModeOperator)
	mch.ctxOperatorStatus = controllers.Deployed
	mch.ctxControllerIdentity = controllerHandlerIdentity{
		contextID: "ctx-a",
		server:    "https://cluster-a.example.invalid:6443",
	}

	ctxB := K8sContext{ID: "ctx-b", Server: "https://cluster-b.example.invalid:6443", ConnectionID: "conn-b"}
	mch.UpdateOperatorsStatusMap(NewOperatorTracker(false), ctxB)
	if got := mch.GetOperatorsStatusMap(); got != controllers.Unknown {
		t.Fatalf("status leaked from Cluster A to Cluster B: got %v, want %v", got, controllers.Unknown)
	}
}

func TestRemoveMeshSyncDataHandler_PreservesMismatchedPendingRetiredRedrive(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatal(err)
	}

	mch := NewMesheryControllersHelper(log, controllers.OperatorDeploymentConfig{}, nil, nil, nil, nil)
	mch.SetMeshsyncDeploymentMode(connections.MeshsyncDeploymentModeEmbedded)
	mch.pendingRetiredRedrive = &embeddedRedriveArgs{
		ctx: context.Background(),
		k8s: K8sContext{ID: "ctx-b"},
	}
	mch.brokerPortForward = &mesherykube.PortForwarder{}
	t.Cleanup(func() { mch.brokerPortForward = nil })

	mch.RemoveMeshSyncDataHandler(context.Background(), "ctx-a")
	mch.meshsyncMutex.Lock()
	redrive := mch.pendingRetiredRedrive
	pf := mch.brokerPortForward
	mch.meshsyncMutex.Unlock()
	if redrive == nil {
		t.Fatal("mismatched RemoveMeshSyncDataHandler cleared ctx-b pendingRetiredRedrive")
	}
	if pf == nil {
		t.Fatal("mismatched RemoveMeshSyncDataHandler cleared brokerPortForward")
	}

	mch.meshsyncMutex.Lock()
	mch.brokerPortForward = nil
	mch.meshsyncMutex.Unlock()

	mch.RemoveMeshSyncDataHandler(context.Background(), "ctx-b")
	mch.meshsyncMutex.Lock()
	redrive = mch.pendingRetiredRedrive
	mch.meshsyncMutex.Unlock()
	if redrive != nil {
		t.Fatal("matching RemoveMeshSyncDataHandler did not clear ctx-b pendingRetiredRedrive")
	}
}

func TestRemoveMeshSyncDataHandler_PreservesMismatchedBrokerStartupRetry(t *testing.T) {
	mch, broker, _ := supervisedConnection(t)
	broker.recreate(oldBrokerEndpoint, "")

	lifecycle, stop := context.WithCancel(context.Background())
	defer stop()
	ctx := WithLifecycleContext(context.Background(), lifecycle)

	mch.ctrlMu.Lock()
	mch.ctxControllerIdentity = controllerHandlerIdentity{contextID: "ctx-a"}
	mch.ctrlMu.Unlock()
	mch.AddMeshsyncDataHandlers(ctx, K8sContext{ID: "ctx-a", Name: "cluster-a"}, uuid.Nil, uuid.Nil, nil)
	mch.ctrlMu.Lock()
	mch.ctxControllerIdentity = controllerHandlerIdentity{contextID: "ctx-b"}
	mch.ctrlMu.Unlock()
	mch.AddMeshsyncDataHandlers(ctx, K8sContext{ID: "ctx-b", Name: "cluster-b"}, uuid.Nil, uuid.Nil, nil)

	mch.meshsyncMutex.Lock()
	pending := mch.brokerStartupRetry
	mch.brokerPortForward = &mesherykube.PortForwarder{}
	mch.meshsyncMutex.Unlock()
	t.Cleanup(func() {
		mch.meshsyncMutex.Lock()
		mch.brokerPortForward = nil
		mch.meshsyncMutex.Unlock()
	})
	if pending == nil {
		t.Fatal("expected brokerStartupRetry to be active for ctx-b")
	}
	if pending.identity.contextID != "ctx-b" {
		t.Fatalf("brokerStartupRetry.identity.contextID = %q, want %q", pending.identity.contextID, "ctx-b")
	}

	mch.RemoveMeshSyncDataHandler(context.Background(), "ctx-a")
	mch.meshsyncMutex.Lock()
	stillPending := mch.brokerStartupRetry
	pf := mch.brokerPortForward
	mch.meshsyncMutex.Unlock()
	if stillPending != pending || pending.ctx.Err() != nil {
		t.Fatal("mismatched RemoveMeshSyncDataHandler stopped ctx-b brokerStartupRetry")
	}
	if pf == nil {
		t.Fatal("mismatched RemoveMeshSyncDataHandler cleared brokerPortForward")
	}

	mch.meshsyncMutex.Lock()
	mch.brokerPortForward = nil
	mch.meshsyncMutex.Unlock()

	mch.RemoveMeshSyncDataHandler(context.Background(), "ctx-b")
	mch.meshsyncMutex.Lock()
	afterMatch := mch.brokerStartupRetry
	mch.meshsyncMutex.Unlock()
	if afterMatch != nil || pending.ctx.Err() == nil {
		t.Fatal("matching RemoveMeshSyncDataHandler did not stop ctx-b brokerStartupRetry")
	}
}

func TestRetryBrokerStartup_SkipsMismatchedClusterBrokerHandler(t *testing.T) {
	idA := core.Uuid(uuid.Must(uuid.NewV4()))
	idB := core.Uuid(uuid.Must(uuid.NewV4()))
	ctxA := K8sContext{
		ID:                 "ctx-a",
		Name:               "cluster-a",
		Server:             "https://cluster-a.example.invalid:6443",
		KubernetesServerID: &idA,
	}
	ctxB := K8sContext{
		ID:                 "ctx-b",
		Name:               "cluster-b",
		Server:             "https://cluster-b.example.invalid:6443",
		KubernetesServerID: &idB,
	}
	ctxASameIDMoved := K8sContext{
		ID:                 "ctx-a",
		Name:               "cluster-a",
		Server:             "https://cluster-a.example.invalid:6443",
		KubernetesServerID: &idB,
	}

	mch, brokerA, dialer := supervisedConnection(t)
	brokerA.recreate(oldBrokerEndpoint, "")
	brokerB := &liveBroker{endpoint: newBrokerEndpoint, token: "ready-token", acceptedToken: "ready-token"}
	mch.ctxControllerIdentity = newControllerHandlerIdentity(ctxA)

	lifecycle, stop := context.WithCancel(context.Background())
	defer stop()
	ctx := WithLifecycleContext(context.Background(), lifecycle)
	mch.AddMeshsyncDataHandlers(ctx, ctxA, uuid.Nil, uuid.Nil, nil)

	mch.meshsyncMutex.Lock()
	pending := mch.brokerStartupRetry
	mch.meshsyncMutex.Unlock()
	if pending == nil {
		t.Fatal("expected brokerStartupRetry to be active for ctx-a")
	}

	mch.ctrlMu.Lock()
	mch.ctxControllerHandlers = map[MesheryController]controllers.IMesheryController{MesheryBroker: brokerB}
	mch.ctxControllerIdentity = newControllerHandlerIdentity(ctxB)
	mch.ctrlMu.Unlock()

	if !mch.retryBrokerStartup(pending) {
		t.Fatal("expected mismatched retryBrokerStartup to keep waiting rather than exit")
	}
	if opened := dialer.opened(); len(opened) != 0 {
		t.Fatalf("expected mismatched retryBrokerStartup not to dial cluster B broker, opened %d", len(opened))
	}
	if mch.GetMeshSyncDataHandlersForEachContext() != nil {
		t.Fatal("expected no MeshSync handler attached for mismatched retryBrokerStartup")
	}

	mch.ctrlMu.Lock()
	mch.ctxControllerIdentity = newControllerHandlerIdentity(ctxASameIDMoved)
	mch.ctrlMu.Unlock()
	if !mch.retryBrokerStartup(pending) {
		t.Fatal("expected same-contextID moved retryBrokerStartup to keep waiting")
	}
	if opened := dialer.opened(); len(opened) != 0 {
		t.Fatalf("expected same-contextID moved retryBrokerStartup not to dial cluster B broker, opened %d", len(opened))
	}

	mch.meshsyncMutex.Lock()
	pending.identity = controllerHandlerIdentity{}
	mch.meshsyncMutex.Unlock()
	if !mch.retryBrokerStartup(pending) {
		t.Fatal("expected empty retry identity to be refused when handler identity is set")
	}
	if opened := dialer.opened(); len(opened) != 0 {
		t.Fatalf("expected empty retry identity not to dial cluster B broker, opened %d", len(opened))
	}

	mch.ctrlMu.Lock()
	mch.ctxControllerIdentity = newControllerHandlerIdentity(ctxB)
	mch.ctrlMu.Unlock()
	mch.meshsyncMutex.Lock()
	pending.identity = newControllerHandlerIdentity(ctxB)
	mch.meshsyncMutex.Unlock()

	mch.AddMeshsyncDataHandlers(ctx, ctxA, uuid.Nil, uuid.Nil, nil)
	mch.meshsyncMutex.Lock()
	afterForeign := mch.brokerStartupRetry
	afterIdentity := afterForeign.identity
	mch.meshsyncMutex.Unlock()
	if afterForeign != pending || pending.ctx.Err() != nil {
		t.Fatal("foreign AddMeshsyncDataHandlers stopped ctx-b brokerStartupRetry")
	}
	if !afterIdentity.equal(newControllerHandlerIdentity(ctxB)) {
		t.Fatalf("foreign AddMeshsyncDataHandlers overwrote pending identity: got %+v, want %+v", afterIdentity, newControllerHandlerIdentity(ctxB))
	}
	if opened := dialer.opened(); len(opened) != 0 {
		t.Fatalf("expected foreign AddMeshsyncDataHandlers not to dial cluster B broker, opened %d", len(opened))
	}
	if mch.GetMeshSyncDataHandlersForEachContext() != nil {
		t.Fatal("expected no MeshSync handler attached for foreign AddMeshsyncDataHandlers")
	}

	mch.ctrlMu.Lock()
	mch.ctxControllerHandlers = nil
	mch.ctxControllerIdentity = controllerHandlerIdentity{}
	mch.ctrlMu.Unlock()
	mch.AddMeshsyncDataHandlers(ctx, ctxA, uuid.Nil, uuid.Nil, nil)
	mch.meshsyncMutex.Lock()
	afterForeignNoHandlers := mch.brokerStartupRetry
	afterNoHandlersIdentity := afterForeignNoHandlers.identity
	mch.meshsyncMutex.Unlock()
	if afterForeignNoHandlers != pending || pending.ctx.Err() != nil {
		t.Fatal("foreign AddMeshsyncDataHandlers with nil handlers stopped ctx-b brokerStartupRetry")
	}
	if !afterNoHandlersIdentity.equal(newControllerHandlerIdentity(ctxB)) {
		t.Fatalf("foreign AddMeshsyncDataHandlers with nil handlers overwrote pending identity: got %+v, want %+v", afterNoHandlersIdentity, newControllerHandlerIdentity(ctxB))
	}

	mch.ctrlMu.Lock()
	mch.ctxControllerHandlers = map[MesheryController]controllers.IMesheryController{MesheryBroker: brokerB}
	mch.ctxControllerIdentity = controllerHandlerIdentity{}
	mch.ctrlMu.Unlock()
	foreignLifecycle, foreignStop := context.WithCancel(context.Background())
	defer foreignStop()
	mch.AddMeshsyncDataHandlers(WithLifecycleContext(context.Background(), foreignLifecycle), ctxA, uuid.Nil, uuid.Nil, nil)
	mch.meshsyncMutex.Lock()
	afterForeignEmptyIdentity := mch.brokerStartupRetry
	afterEmptyIdentity := afterForeignEmptyIdentity.identity
	mch.meshsyncMutex.Unlock()
	if afterForeignEmptyIdentity != pending || pending.ctx.Err() != nil {
		t.Fatal("foreign AddMeshsyncDataHandlers with empty handler identity or mismatched lifecycle stopped ctx-b brokerStartupRetry")
	}
	if !afterEmptyIdentity.equal(newControllerHandlerIdentity(ctxB)) {
		t.Fatalf("foreign AddMeshsyncDataHandlers with empty handler identity overwrote pending identity: got %+v, want %+v", afterEmptyIdentity, newControllerHandlerIdentity(ctxB))
	}

	mch.ctrlMu.Lock()
	mch.ctxControllerIdentity = newControllerHandlerIdentity(ctxB)
	mch.ctrlMu.Unlock()
	mch.AddMeshsyncDataHandlers(WithLifecycleContext(context.Background(), foreignLifecycle), ctxA, uuid.Nil, uuid.Nil, nil)
	mch.meshsyncMutex.Lock()
	afterForeignLifecycle := mch.brokerStartupRetry
	mch.meshsyncMutex.Unlock()
	if afterForeignLifecycle != pending || pending.ctx.Err() != nil {
		t.Fatal("foreign AddMeshsyncDataHandlers with mismatched lifecycle canceled ctx-b brokerStartupRetry")
	}
}

func TestBrokerStartupRetry_EnrichesNilServerIDOnReattach(t *testing.T) {
	idA := core.Uuid(uuid.Must(uuid.NewV4()))
	const serverURL = "https://cluster-a.example.invalid:6443"
	makeCtx := func(serverID *core.Uuid) K8sContext {
		return K8sContext{
			ID:                 "ctx-1",
			Name:               "ctx-1",
			ConnectionID:       "conn-1",
			Server:             serverURL,
			KubernetesServerID: serverID,
			Cluster: sql.Map{
				"name":    "ctx-1",
				"cluster": map[string]interface{}{"server": serverURL},
			},
			Auth: sql.Map{
				"name": "user-ctx-1",
				"user": map[string]interface{}{"token": "tok-1"},
			},
		}
	}
	ctxNil := makeCtx(nil)
	ctxWithID := makeCtx(&idA)

	mch, broker, dialer := supervisedConnection(t)
	mch.chartVersions = func(_, _ string) ([]string, error) {
		return []string{"1.0.0"}, nil
	}
	mch.oprDepConfig.MesheryReleaseVersion = "1.0.0"
	broker.recreate(oldBrokerEndpoint, "")

	mch.AddCtxControllerHandlers(ctxNil)
	mch.ctrlMu.Lock()
	mch.ctxControllerHandlers[MesheryBroker] = broker
	mch.ctrlMu.Unlock()

	lifecycle, stop := context.WithCancel(context.Background())
	defer stop()
	mch.AddMeshsyncDataHandlers(WithLifecycleContext(context.Background(), lifecycle), ctxNil, uuid.Nil, uuid.Nil, nil)

	mch.meshsyncMutex.Lock()
	pending := mch.brokerStartupRetry
	mch.meshsyncMutex.Unlock()
	if pending == nil {
		t.Fatal("expected brokerStartupRetry to be active before serverID enrichment")
	}

	broker.recreate(oldBrokerEndpoint, "ready-token")
	mch.AddCtxControllerHandlers(ctxWithID)
	mch.ctrlMu.Lock()
	mch.ctxControllerHandlers[MesheryBroker] = broker
	mch.ctrlMu.Unlock()

	mch.meshsyncMutex.Lock()
	enriched := pending.identity
	mch.meshsyncMutex.Unlock()
	if !enriched.equal(newControllerHandlerIdentity(ctxWithID)) {
		t.Fatalf("pending identity after nil->idA reattach = %+v, want %+v", enriched, newControllerHandlerIdentity(ctxWithID))
	}
	if mch.retryBrokerStartup(pending) {
		t.Fatal("expected enriched brokerStartupRetry to attach instead of staying stranded")
	}
	if opened := dialer.opened(); len(opened) != 1 {
		t.Fatalf("expected 1 broker connection after nil->idA enrichment, got %d", len(opened))
	}
}

func TestAddMeshsyncDataHandlers_PartialIdentityDoesNotDowngradeRetry(t *testing.T) {
	idA := core.Uuid(uuid.Must(uuid.NewV4()))
	ctxFull := K8sContext{
		ID:                 "ctx-1",
		Name:               "cluster-1",
		Server:             "https://cluster-1.example.invalid:6443",
		KubernetesServerID: &idA,
	}
	ctxPartial := K8sContext{
		ID:   "ctx-1",
		Name: "cluster-1",
	}

	mch, broker, dialer := supervisedConnection(t)
	broker.recreate(oldBrokerEndpoint, "")
	mch.ctrlMu.Lock()
	mch.ctxControllerIdentity = newControllerHandlerIdentity(ctxFull)
	mch.ctrlMu.Unlock()

	lifecycle, stop := context.WithCancel(context.Background())
	defer stop()
	mch.AddMeshsyncDataHandlers(WithLifecycleContext(context.Background(), lifecycle), ctxPartial, uuid.Nil, uuid.Nil, nil)

	mch.meshsyncMutex.Lock()
	pending := mch.brokerStartupRetry
	gotIdentity := pending.identity
	mch.meshsyncMutex.Unlock()
	if !gotIdentity.equal(newControllerHandlerIdentity(ctxFull)) {
		t.Fatalf("partial AddMeshsyncDataHandlers downgraded pending identity: got %+v, want %+v", gotIdentity, newControllerHandlerIdentity(ctxFull))
	}

	broker.recreate(oldBrokerEndpoint, "ready-token")
	if mch.retryBrokerStartup(pending) {
		t.Fatal("expected retryBrokerStartup with non-downgraded identity to attach")
	}
	if opened := dialer.opened(); len(opened) != 1 {
		t.Fatalf("expected 1 broker connection, got %d", len(opened))
	}
}

func TestAddMeshsyncDataHandlers_PartialCtrlIdentityWithFullerContext(t *testing.T) {
	idA := core.Uuid(uuid.Must(uuid.NewV4()))
	idB := core.Uuid(uuid.Must(uuid.NewV4()))
	ctxNil := K8sContext{
		ID:     "ctx-1",
		Name:   "cluster-1",
		Server: "https://cluster-1.example.invalid:6443",
	}
	ctxFull := K8sContext{
		ID:                 "ctx-1",
		Name:               "cluster-1",
		Server:             "https://cluster-1.example.invalid:6443",
		KubernetesServerID: &idA,
	}
	ctxB := K8sContext{
		ID:                 "ctx-b",
		Name:               "cluster-b",
		ConnectionID:       "conn-1",
		Server:             "https://cluster-b.example.invalid:6443",
		KubernetesServerID: &idB,
		Cluster: sql.Map{
			"name":    "ctx-b",
			"cluster": map[string]interface{}{"server": "https://cluster-b.example.invalid:6443"},
		},
		Auth: sql.Map{
			"name": "user-ctx-b",
			"user": map[string]interface{}{"token": "tok-b"},
		},
	}

	t.Run("retry identity stays aligned with partial ctrlIdentity", func(t *testing.T) {
		mch, broker, dialer := supervisedConnection(t)
		broker.recreate(oldBrokerEndpoint, "")
		mch.ctrlMu.Lock()
		mch.ctxControllerIdentity = newControllerHandlerIdentity(ctxNil)
		mch.ctrlMu.Unlock()

		lifecycle, stop := context.WithCancel(context.Background())
		defer stop()
		mch.AddMeshsyncDataHandlers(WithLifecycleContext(context.Background(), lifecycle), ctxFull, uuid.Nil, uuid.Nil, nil)

		mch.meshsyncMutex.Lock()
		pending := mch.brokerStartupRetry
		gotIdentity := pending.identity
		mch.meshsyncMutex.Unlock()
		if !gotIdentity.equal(newControllerHandlerIdentity(ctxNil)) {
			t.Fatalf("pending identity = %+v, want %+v", gotIdentity, newControllerHandlerIdentity(ctxNil))
		}

		broker.recreate(oldBrokerEndpoint, "ready-token")
		if mch.retryBrokerStartup(pending) {
			t.Fatal("expected retryBrokerStartup aligned with partial ctrlIdentity to attach")
		}
		if opened := dialer.opened(); len(opened) != 1 {
			t.Fatalf("expected 1 broker connection, got %d", len(opened))
		}
	})

	t.Run("reattach stops diverged retry even when handlers were cleared", func(t *testing.T) {
		mch, broker, _ := supervisedConnection(t)
		mch.chartVersions = func(_, _ string) ([]string, error) {
			return []string{"1.0.0"}, nil
		}
		mch.oprDepConfig.MesheryReleaseVersion = "1.0.0"
		broker.recreate(oldBrokerEndpoint, "")
		mch.ctrlMu.Lock()
		mch.ctxControllerIdentity = newControllerHandlerIdentity(ctxNil)
		mch.ctrlMu.Unlock()

		lifecycle, stop := context.WithCancel(context.Background())
		defer stop()
		mch.AddMeshsyncDataHandlers(WithLifecycleContext(context.Background(), lifecycle), ctxNil, uuid.Nil, uuid.Nil, nil)

		mch.meshsyncMutex.Lock()
		pending := mch.brokerStartupRetry
		pending.identity = newControllerHandlerIdentity(ctxFull)
		mch.meshsyncMutex.Unlock()

		mch.RemoveCtxControllerHandler(context.Background(), ctxNil.ID)
		mch.AddCtxControllerHandlers(ctxB)

		mch.meshsyncMutex.Lock()
		after := mch.brokerStartupRetry
		mch.meshsyncMutex.Unlock()
		if after != nil || pending.ctx.Err() == nil {
			t.Fatal("expected AddCtxControllerHandlers for cluster B to stop diverged retry after handler clear")
		}
	})

	t.Run("nil to idB reattach stops retry whose attach captured idA", func(t *testing.T) {
		ctxFullIDB := K8sContext{
			ID:                 "ctx-1",
			Name:               "cluster-1",
			ConnectionID:       "conn-1",
			Server:             "https://cluster-1.example.invalid:6443",
			KubernetesServerID: &idB,
			Cluster: sql.Map{
				"name":    "ctx-1",
				"cluster": map[string]interface{}{"server": "https://cluster-1.example.invalid:6443"},
			},
			Auth: sql.Map{
				"name": "user-ctx-1",
				"user": map[string]interface{}{"token": "tok-1"},
			},
		}

		mch, broker, dialer := supervisedConnection(t)
		mch.chartVersions = func(_, _ string) ([]string, error) {
			return []string{"1.0.0"}, nil
		}
		mch.oprDepConfig.MesheryReleaseVersion = "1.0.0"
		broker.recreate(oldBrokerEndpoint, "")
		mch.ctrlMu.Lock()
		mch.ctxControllerIdentity = newControllerHandlerIdentity(ctxNil)
		mch.ctrlMu.Unlock()

		lifecycle, stop := context.WithCancel(context.Background())
		defer stop()
		mch.AddMeshsyncDataHandlers(WithLifecycleContext(context.Background(), lifecycle), ctxFull, uuid.Nil, uuid.Nil, nil)

		mch.meshsyncMutex.Lock()
		pending := mch.brokerStartupRetry
		mch.meshsyncMutex.Unlock()
		if pending == nil {
			t.Fatal("expected brokerStartupRetry to be active before nil->idB reattach")
		}

		broker.recreate(oldBrokerEndpoint, "ready-token")
		mch.AddCtxControllerHandlers(ctxFullIDB)
		mch.ctrlMu.Lock()
		mch.ctxControllerHandlers[MesheryBroker] = broker
		mch.ctrlMu.Unlock()

		mch.meshsyncMutex.Lock()
		after := mch.brokerStartupRetry
		mch.meshsyncMutex.Unlock()
		if after != nil || pending.ctx.Err() == nil {
			t.Fatal("expected nil->idB reattach to stop retry whose attach captured idA")
		}
		if mch.retryBrokerStartup(pending) {
			t.Fatal("expected stopped retry not to continue")
		}
		if opened := dialer.opened(); len(opened) != 0 {
			t.Fatalf("expected no broker dial against cluster B, got %d", len(opened))
		}
	})
}

func TestBrokerStartupRetry_CanceledRetryDoesNotBlockOrEnrichOrSkipRemoval(t *testing.T) {
	idA := core.Uuid(uuid.Must(uuid.NewV4()))
	ctxA := K8sContext{
		ID:                 "ctx-a",
		Name:               "cluster-a",
		Server:             "https://cluster-a.example.invalid:6443",
		KubernetesServerID: &idA,
	}
	ctxB := K8sContext{
		ID:     "ctx-b",
		Name:   "cluster-b",
		Server: "https://cluster-b.example.invalid:6443",
	}

	mch, broker, _ := supervisedConnection(t)
	broker.recreate(oldBrokerEndpoint, "")
	deadCtx, deadCancel := context.WithCancel(context.Background())
	liveCtx, liveCancel := context.WithCancel(context.Background())
	defer liveCancel()

	mch.meshsyncMutex.Lock()
	mch.brokerStartupRetry = &brokerStartupRetry{
		lifecycle: deadCtx,
		ctx:       deadCtx,
		cancel:    deadCancel,
		identity:  newControllerHandlerIdentity(ctxA),
	}
	mch.meshsyncMutex.Unlock()
	deadCancel()

	mch.AddMeshsyncDataHandlers(WithLifecycleContext(context.Background(), liveCtx), ctxB, uuid.Nil, uuid.Nil, nil)
	mch.meshsyncMutex.Lock()
	replaced := mch.brokerStartupRetry
	replacedIdentity := replaced.identity
	mch.meshsyncMutex.Unlock()
	if replaced == nil || replaced.ctx.Err() != nil {
		t.Fatal("expected canceled retry not to block live AddMeshsyncDataHandlers for ctx-b")
	}
	if !replacedIdentity.equal(newControllerHandlerIdentity(ctxB)) {
		t.Fatalf("replaced retry identity = %+v, want %+v", replacedIdentity, newControllerHandlerIdentity(ctxB))
	}

	mch.meshsyncMutex.Lock()
	mch.brokerStartupRetry = &brokerStartupRetry{
		lifecycle: deadCtx,
		ctx:       deadCtx,
		cancel:    deadCancel,
		identity:  newControllerHandlerIdentity(ctxA),
	}
	mch.meshsyncMutex.Unlock()
	mch.AddMeshsyncDataHandlers(WithLifecycleContext(context.Background(), liveCtx), K8sContext{ID: "ctx-a"}, uuid.Nil, uuid.Nil, nil)
	mch.meshsyncMutex.Lock()
	afterEnrich := mch.brokerStartupRetry
	afterEnrichIdentity := afterEnrich.identity
	mch.meshsyncMutex.Unlock()
	if !afterEnrichIdentity.equal(newControllerHandlerIdentity(K8sContext{ID: "ctx-a"})) {
		t.Fatalf("expected canceled retry not to enrich new retry identity, got %+v", afterEnrichIdentity)
	}

	mch.meshsyncMutex.Lock()
	mch.brokerStartupRetry = &brokerStartupRetry{
		lifecycle: deadCtx,
		ctx:       deadCtx,
		cancel:    deadCancel,
		identity:  newControllerHandlerIdentity(ctxA),
	}
	mch.meshsyncMutex.Unlock()
	mch.RemoveMeshSyncDataHandler(context.Background(), "ctx-b")
	mch.meshsyncMutex.Lock()
	afterRemove := mch.brokerStartupRetry
	mch.meshsyncMutex.Unlock()
	if afterRemove != nil {
		t.Fatal("expected RemoveMeshSyncDataHandler not to skip removal due to a canceled retry")
	}
}

func TestAddCtxControllerHandlers_ResetsOperatorStatusOnForeignReplace(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatal(err)
	}

	idA := core.Uuid(uuid.Must(uuid.NewV4()))
	idB := core.Uuid(uuid.Must(uuid.NewV4()))
	makeCtx := func(id, server string, serverID *core.Uuid) K8sContext {
		return K8sContext{
			ID:                 id,
			Name:               id,
			ConnectionID:       "conn-1",
			Server:             server,
			KubernetesServerID: serverID,
			Cluster: sql.Map{
				"name":    id,
				"cluster": map[string]interface{}{"server": server},
			},
			Auth: sql.Map{
				"name": "user-" + id,
				"user": map[string]interface{}{"token": "tok-" + id},
			},
		}
	}
	ctxA := makeCtx("ctx-a", "https://cluster-a.example.invalid:6443", &idA)
	ctxB := makeCtx("ctx-b", "https://cluster-b.example.invalid:6443", &idB)

	tests := []struct {
		name          string
		chartVersions func(repo, chart string) ([]string, error)
	}{
		{
			name: "normal attach path",
			chartVersions: func(_, _ string) ([]string, error) {
				return []string{"1.0.0"}, nil
			},
		},
		{
			name: "chart resolution error path",
			chartVersions: func(_, _ string) ([]string, error) {
				return nil, errors.New("chart lookup failed")
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			depCfg := NewOperatorDeploymentConfig(nil)
			depCfg.MesheryReleaseVersion = "1.0.0"
			mch := NewMesheryControllersHelper(log, depCfg, nil, nil, nil, nil)
			mch.chartVersions = tc.chartVersions

			mch.AddCtxControllerHandlers(ctxA)
			mch.ctxOperatorStatus = controllers.Deployed

			mch.AddCtxControllerHandlers(ctxB)
			if got := mch.GetOperatorsStatusMap(); got != controllers.Unknown {
				t.Fatalf("expected operator status %v after replacing foreign handlers, got %v", controllers.Unknown, got)
			}

			mch.ctxOperatorStatus = controllers.Deployed
			mch.AddCtxControllerHandlers(ctxB)
			if got := mch.GetOperatorsStatusMap(); got != controllers.Deployed {
				t.Fatalf("expected same-cluster reattach to preserve operator status %v, got %v", controllers.Deployed, got)
			}
		})
	}
}
