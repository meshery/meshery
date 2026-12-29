package models

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/internal/sql"
	"github.com/meshery/meshery/server/models/connections"
	meshkitBroker "github.com/meshery/meshkit/broker"
	"github.com/meshery/meshkit/broker/nats"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/controllers"
	"github.com/meshery/meshkit/models/events"
	mesherykube "github.com/meshery/meshkit/utils/kubernetes"
	"github.com/meshery/schemas/models/core"
	k8sclient "k8s.io/client-go/kubernetes"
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
	if got := mch.GetOperatorsStatusMap(); got != controllers.Deployed {
		t.Fatalf("stale call for mismatched context overwrote attached owner's status: got %v, want %v", got, controllers.Deployed)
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

type blockingStatusOperator struct {
	clusterOperator
	started chan struct{}
	release chan struct{}
	status  controllers.MesheryControllerStatus
}

func (b *blockingStatusOperator) GetStatus() controllers.MesheryControllerStatus {
	close(b.started)
	<-b.release
	return b.status
}

func TestUpdateOperatorsStatusMap_DoesNotOverwriteResetDuringGetStatus(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatal(err)
	}

	op := &blockingStatusOperator{
		started: make(chan struct{}),
		release: make(chan struct{}),
		status:  controllers.Deployed,
	}
	mch := NewMesheryControllersHelper(log, controllers.OperatorDeploymentConfig{}, nil, nil, nil, nil)
	mch.SetMeshsyncDeploymentMode(connections.MeshsyncDeploymentModeOperator)
	mch.ctxControllerHandlers = map[MesheryController]controllers.IMesheryController{
		MesheryOperator: op,
	}
	mch.ctxControllerIdentity = controllerHandlerIdentity{
		contextID: "ctx-a",
		server:    "https://cluster-a.example.invalid:6443",
	}
	mch.ctxOperatorStatus = controllers.Deployed

	done := make(chan struct{})
	go func() {
		defer close(done)
		mch.UpdateOperatorsStatusMap(NewOperatorTracker(false), K8sContext{
			ID:           "ctx-a",
			Server:       "https://cluster-a.example.invalid:6443",
			ConnectionID: "conn-a",
		})
	}()

	<-op.started
	mch.RemoveCtxControllerHandler(context.Background(), "ctx-a")
	close(op.release)
	<-done

	if got := mch.GetOperatorsStatusMap(); got != controllers.Unknown {
		t.Fatalf("stale GetStatus overwrote reset: got %v, want %v", got, controllers.Unknown)
	}
}

func TestRebindContextID_TransfersOwnershipForDisconnectCleanup(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatal(err)
	}

	idA := core.Uuid(uuid.Must(uuid.NewV4()))
	makeCtx := func(token string) K8sContext {
		kc := K8sContext{
			ConnectionID:       "conn-1",
			Server:             "https://cluster-a.example.invalid:6443",
			KubernetesServerID: &idA,
			Cluster: sql.Map{
				"name":    "cluster-a",
				"cluster": map[string]interface{}{"server": "https://cluster-a.example.invalid:6443"},
			},
			Auth: sql.Map{
				"name": "user-a",
				"user": map[string]interface{}{"token": token},
			},
		}
		id, genErr := K8sContextGenerateID(kc)
		if genErr != nil {
			t.Fatalf("K8sContextGenerateID: %v", genErr)
		}
		kc.ID = id
		kc.Name = id
		return kc
	}
	ctx1 := makeCtx("token-1")
	ctx2 := makeCtx("token-2")
	if ctx1.ID == ctx2.ID {
		t.Fatalf("expected distinct context IDs after credential rotation, got %q", ctx1.ID)
	}

	mch := NewMesheryControllersHelper(log, controllers.OperatorDeploymentConfig{}, nil, nil, nil, nil)
	var stopCalls atomic.Int64
	mch.ctxMeshsyncDataHandler = NewMeshsyncDataHandler(nil, database.Handler{}, log, nil, uuid.Nil, uuid.Nil, uuid.Nil, "", func() {
		stopCalls.Add(1)
	})
	mch.ctxMeshsyncDataHandlerContextID = ctx1.ID
	mch.pendingRetiredRedrive = &embeddedRedriveArgs{
		ctx: context.Background(),
		k8s: ctx1,
	}
	mch.ctxControllerHandlers = map[MesheryController]controllers.IMesheryController{
		MesheryOperator: &clusterOperator{cluster: newFakeCluster()},
	}
	mch.ctxControllerIdentity = newControllerHandlerIdentity(ctx1)

	mch.RebindContextID(ctx1.ID, ctx2.ID)

	// Old or foreign IDs must not stop the rebound handler.
	mch.RemoveMeshSyncDataHandler(context.Background(), ctx1.ID)
	mch.RemoveCtxControllerHandler(context.Background(), ctx1.ID)
	if mch.GetMeshSyncDataHandlersForEachContext() == nil || stopCalls.Load() != 0 {
		t.Fatalf("old context ID stopped rebound MeshSync handler: attached=%v stopCalls=%d",
			mch.GetMeshSyncDataHandlersForEachContext() != nil, stopCalls.Load())
	}
	mch.ownershipMu.Lock()
	redrive := mch.pendingRetiredRedrive
	mch.ownershipMu.Unlock()
	if redrive == nil || redrive.k8s.ID != ctx2.ID {
		t.Fatalf("old context ID cleared or failed to rebind pendingRetiredRedrive: got %+v, want ID %s", redrive, ctx2.ID)
	}
	if mch.GetControllerHandlersForEachContext() == nil {
		t.Fatal("old context ID cleared rebound controller handlers")
	}

	// Disconnect with the rotated context ID must stop and clear both.
	if got := mch.attachedControllerHandlerFor(MesheryOperator, ctx2); got == nil {
		t.Fatal("rotated context ID was refused by attachedControllerHandlerFor")
	}
	mch.RemoveMeshSyncDataHandler(context.Background(), ctx2.ID)
	mch.RemoveCtxControllerHandler(context.Background(), ctx2.ID)
	if mch.GetMeshSyncDataHandlersForEachContext() != nil || stopCalls.Load() != 1 {
		t.Fatalf("rotated context ID failed to stop retained MeshSync handler: attached=%v stopCalls=%d",
			mch.GetMeshSyncDataHandlersForEachContext() != nil, stopCalls.Load())
	}
	mch.ownershipMu.Lock()
	redrive = mch.pendingRetiredRedrive
	mch.ownershipMu.Unlock()
	if redrive != nil {
		t.Fatalf("rotated context ID failed to clear rebound pendingRetiredRedrive: got %+v", redrive)
	}
	if mch.GetControllerHandlersForEachContext() != nil {
		t.Fatal("rotated context ID failed to clear retained controller handlers")
	}
}

func TestAttachCluster_RebindDuringChartResolutionPublishesNewContextID(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatal(err)
	}

	idA := core.Uuid(uuid.Must(uuid.NewV4()))
	makeCtx := func(token string) K8sContext {
		kc := K8sContext{
			ConnectionID:       "conn-rotate",
			Server:             "https://cluster-a.example.invalid:6443",
			KubernetesServerID: &idA,
			Cluster: sql.Map{
				"name":    "cluster-a",
				"cluster": map[string]interface{}{"server": "https://cluster-a.example.invalid:6443"},
			},
			Auth: sql.Map{
				"name": "user-a",
				"user": map[string]interface{}{"token": token},
			},
		}
		id, genErr := K8sContextGenerateID(kc)
		if genErr != nil {
			t.Fatalf("K8sContextGenerateID: %v", genErr)
		}
		kc.ID = id
		kc.Name = id
		return kc
	}
	ctxA := makeCtx("token-a")
	ctxB := makeCtx("token-b")
	if ctxA.ID == ctxB.ID {
		t.Fatalf("expected distinct context IDs, both were %q", ctxA.ID)
	}

	entered := make(chan struct{})
	release := make(chan struct{})
	depCfg := NewOperatorDeploymentConfig(nil)
	depCfg.MesheryReleaseVersion = "1.0.0"
	mch := NewMesheryControllersHelper(log, depCfg, nil, nil, nil, nil)
	mch.chartVersions = func(_, _ string) ([]string, error) {
		close(entered)
		<-release
		return []string{"1.0.0"}, nil
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		mch.AddCtxControllerHandlers(ctxA)
	}()

	select {
	case <-entered:
	case <-done:
		t.Fatalf("chartVersions was never called; operatorError=%v", mch.GetOperatorError())
	}
	mch.RebindContextID(ctxA.ID, ctxB.ID)
	close(release)
	<-done

	mch.ctrlMu.RLock()
	mch.ownershipMu.Lock()
	publishedID := mch.ctxControllerIdentity.contextID
	mch.ownershipMu.Unlock()
	mch.ctrlMu.RUnlock()
	if publishedID != ctxB.ID {
		t.Fatalf("published contextID = %q, want rebound %q", publishedID, ctxB.ID)
	}

	// Disconnect with the rotated ID must remove the attached handlers.
	mch.RemoveCtxControllerHandler(context.Background(), ctxB.ID)
	if mch.GetControllerHandlersForEachContext() != nil {
		t.Fatal("disconnect with rotated context ID failed to remove handlers published after chart resolution")
	}
}

func TestAddCtxControllerHandlers_ChartResolutionErrorEmitsReboundContextID(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatal(err)
	}

	idA := core.Uuid(uuid.Must(uuid.NewV4()))
	makeCtx := func(token string) K8sContext {
		kc := K8sContext{
			ConnectionID:       "conn-rotate",
			Server:             "https://cluster-a.example.invalid:6443",
			KubernetesServerID: &idA,
			Cluster: sql.Map{
				"name":    "cluster-a",
				"cluster": map[string]interface{}{"server": "https://cluster-a.example.invalid:6443"},
			},
			Auth: sql.Map{
				"name": "user-a",
				"user": map[string]interface{}{"token": token},
			},
		}
		id, genErr := K8sContextGenerateID(kc)
		if genErr != nil {
			t.Fatalf("K8sContextGenerateID: %v", genErr)
		}
		kc.ID = id
		kc.Name = id
		return kc
	}
	ctxA := makeCtx("token-a")
	ctxB := makeCtx("token-b")

	entered := make(chan struct{})
	release := make(chan struct{})
	depCfg := NewOperatorDeploymentConfig(nil)
	depCfg.MesheryReleaseVersion = "1.0.0"
	mch := NewMesheryControllersHelper(log, depCfg, nil, nil, nil, nil)
	published := subscribeSystemEvents(t, mch)
	mch.chartVersions = func(_, _ string) ([]string, error) {
		close(entered)
		<-release
		return nil, errors.New("chart repository unavailable")
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		mch.AddCtxControllerHandlers(ctxA)
	}()

	select {
	case <-entered:
	case <-done:
		t.Fatalf("chartVersions was never called; operatorError=%v", mch.GetOperatorError())
	}
	mch.RebindContextID(ctxA.ID, ctxB.ID)
	close(release)
	<-done

	select {
	case msg := <-published:
		evt, ok := msg.(*events.Event)
		if !ok {
			t.Fatalf("published %T, want *events.Event", msg)
		}
		gotID, _ := evt.Metadata["k8sContextID"].(string)
		if gotID != ctxB.ID {
			t.Fatalf("chart-resolution error event k8sContextID = %q, want rebound %q", gotID, ctxB.ID)
		}
	default:
		t.Fatal("expected chart-resolution error event")
	}
}

func TestClearForeignControllerHandlers_AdoptsReboundInFlightContextID(t *testing.T) {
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
	}
	ctxB := ctxA
	ctxB.ID = "ctx-b"
	ctxB.Name = "ctx-b"

	stub := &stubController{status: controllers.Deployed}
	mch := NewMesheryControllersHelper(log, NewOperatorDeploymentConfig(nil), nil, nil, nil, nil)
	mch.ctxControllerHandlers = map[MesheryController]controllers.IMesheryController{MesheryOperator: stub}
	mch.ctxControllerIdentity = newControllerHandlerIdentity(ctxA)
	mch.attachedOperatorChartVersion = "v1.0.0"
	mch.ctxOperatorStatus = controllers.Deployed
	mch.inFlightControllerContextID = ctxA.ID

	mch.RebindContextID(ctxA.ID, ctxB.ID)
	mch.clearForeignControllerHandlers(ctxA)

	if mch.GetControllerHandlersForEachContext() == nil {
		t.Fatal("expected retained same-cluster handlers to be preserved after rebind")
	}
	if got := mch.getAttachedOperatorChartVersion(); got != "v1.0.0" {
		t.Fatalf("attachedOperatorChartVersion = %q, want %q", got, "v1.0.0")
	}
	if got := mch.GetOperatorsStatusMap(); got != controllers.Deployed {
		t.Fatalf("ctxOperatorStatus = %v, want %v", got, controllers.Deployed)
	}
}

func TestReattachCallers_AdoptReboundContextID(t *testing.T) {
	idA := core.Uuid(uuid.Must(uuid.NewV4()))
	ctxA := K8sContext{
		ID:                 "ctx-a",
		Name:               "ctx-a",
		ConnectionID:       "conn-1",
		Server:             "https://cluster-a.example.invalid:6443",
		KubernetesServerID: &idA,
	}
	ctxB := ctxA
	ctxB.ID = "ctx-b"
	ctxB.Name = "ctx-b"

	t.Run("ReconcileOperatorChartVersion", func(t *testing.T) {
		mch := newTestControllersHelper(t)
		mch.SetMeshsyncDeploymentMode(connections.MeshsyncDeploymentModeOperator)
		mch.SetControllersConfig(operatorVersionConfig("v1.0.52", connections.MeshsyncDeploymentModeOperator))
		mch.attachedOperatorChartVersion = "v1.0.51"
		mch.chartVersions = func(_, _ string) ([]string, error) {
			return []string{"v1.0.52"}, nil
		}

		stub := &stubController{status: controllers.NotDeployed}
		mch.reattachControllerHandlers = func(ctx K8sContext) {
			mch.ownershipMu.Lock()
			mch.inFlightControllerContextID = ctx.ID
			mch.ownershipMu.Unlock()
			mch.RebindContextID(ctxA.ID, ctxB.ID)
			mch.ctrlMu.Lock()
			mch.ownershipMu.Lock()
			ctx.ID = mch.inFlightControllerContextID
			mch.ctxControllerIdentity = newControllerHandlerIdentity(ctx)
			mch.inFlightControllerContextID = ""
			mch.ownershipMu.Unlock()
			mch.ctxControllerHandlers = map[MesheryController]controllers.IMesheryController{MesheryOperator: stub}
			mch.attachedOperatorChartVersion = "v1.0.52"
			mch.ctrlMu.Unlock()
			mch.setOperatorError(nil)
			mch.setOperatorChartError(nil)
		}

		_, redeployed, err := mch.ReconcileOperatorChartVersion(ctxA, NewOperatorTracker(false))
		if err != nil {
			t.Fatalf("ReconcileOperatorChartVersion returned unexpected error: %v", err)
		}
		if !redeployed {
			t.Fatal("expected ReconcileOperatorChartVersion to report redeployed=true")
		}
		if stub.deploys != 1 {
			t.Fatalf("Deploy calls = %d, want 1", stub.deploys)
		}
	})

	t.Run("SetOperatorDeployment", func(t *testing.T) {
		mch := newTestControllersHelper(t)
		mch.SetMeshsyncDeploymentMode(connections.MeshsyncDeploymentModeOperator)
		mch.setOperatorChartError(ErrNoOperatorChartPublished(OperatorChartName, testChartRepo))

		stub := &stubController{status: controllers.NotDeployed}
		mch.reattachControllerHandlers = func(ctx K8sContext) {
			mch.ownershipMu.Lock()
			mch.inFlightControllerContextID = ctx.ID
			mch.ownershipMu.Unlock()
			mch.RebindContextID(ctxA.ID, ctxB.ID)
			mch.ctrlMu.Lock()
			mch.ownershipMu.Lock()
			ctx.ID = mch.inFlightControllerContextID
			mch.ctxControllerIdentity = newControllerHandlerIdentity(ctx)
			mch.inFlightControllerContextID = ""
			mch.ownershipMu.Unlock()
			mch.ctxControllerHandlers = map[MesheryController]controllers.IMesheryController{MesheryOperator: stub}
			mch.ctrlMu.Unlock()
			mch.setOperatorError(nil)
			mch.setOperatorChartError(nil)
		}

		if err := mch.SetOperatorDeployment(NewOperatorTracker(false), ctxA, true); err != nil {
			t.Fatalf("SetOperatorDeployment returned unexpected error: %v", err)
		}
		if stub.deploys != 1 {
			t.Fatalf("Deploy calls = %d, want 1", stub.deploys)
		}
	})
}

func TestRebindContextID_RebuildsSupervisedBrokerAfterRotation(t *testing.T) {
	mch, broker, dialer := supervisedConnection(t)
	idA := core.Uuid(uuid.Must(uuid.NewV4()))
	makeCtx := func(token string) K8sContext {
		kc := K8sContext{
			Name:               "remote",
			ConnectionID:       "conn-1",
			Server:             "https://cluster-a.example.invalid:6443",
			KubernetesServerID: &idA,
			Cluster: sql.Map{
				"name":    "cluster-a",
				"cluster": map[string]interface{}{"server": "https://cluster-a.example.invalid:6443"},
			},
			Auth: sql.Map{
				"name": "user-a",
				"user": map[string]interface{}{"token": token},
			},
		}
		id, err := K8sContextGenerateID(kc)
		if err != nil {
			t.Fatalf("K8sContextGenerateID: %v", err)
		}
		kc.ID = id
		return kc
	}
	ctx1 := makeCtx("token-1")
	ctx2 := makeCtx("token-2")
	if ctx1.ID == ctx2.ID {
		t.Fatalf("expected distinct context IDs after credential rotation, got %q", ctx1.ID)
	}
	t.Cleanup(func() {
		mch.RemoveMeshSyncDataHandler(context.Background(), ctx1.ID)
		mch.RemoveMeshSyncDataHandler(context.Background(), ctx2.ID)
	})

	mch.ownershipMu.Lock()
	mch.ctxControllerIdentity = newControllerHandlerIdentity(ctx1)
	mch.ownershipMu.Unlock()

	mch.AddMeshsyncDataHandlers(context.Background(), ctx1, core.Uuid(uuid.Nil), core.Uuid(uuid.Nil), nil)
	mch.meshsyncMutex.Lock()
	target := mch.brokerTarget
	mch.meshsyncMutex.Unlock()
	if target == nil {
		t.Fatal("expected supervised brokerTarget to be attached")
	}

	mch.RebindContextID(ctx1.ID, ctx2.ID)
	if got := mch.brokerTargetContext(target).ID; got != ctx2.ID {
		t.Fatalf("expected brokerTarget context ID %s after rebind, got %s", ctx2.ID, got)
	}

	opened := dialer.opened()
	if len(opened) != 1 {
		t.Fatalf("expected 1 initial broker connection, got %d", len(opened))
	}
	opened[0].setConnected(false)
	broker.recreate(newBrokerEndpoint, "new-token")

	var disconnectedSince time.Time
	now := time.Now()
	if mch.recheckBroker(target, now, &disconnectedSince) {
		t.Fatal("first down tick unexpectedly finished supervisor")
	}
	if !mch.recheckBroker(target, now.Add(2*time.Minute), &disconnectedSince) {
		t.Fatal("expected broker rebuild to succeed after RebindContextID")
	}

	mch.meshsyncMutex.Lock()
	rebuiltTarget := mch.brokerTarget
	handlerCtxID := mch.ctxMeshsyncDataHandlerContextID
	mch.meshsyncMutex.Unlock()
	if rebuiltTarget == nil || rebuiltTarget == target || rebuiltTarget.token != "new-token" {
		t.Fatalf("expected new brokerTarget with new-token after rebuild, got %+v", rebuiltTarget)
	}
	if got := mch.brokerTargetContext(rebuiltTarget).ID; got != ctx2.ID {
		t.Fatalf("expected rebuilt brokerTarget context ID %s, got %s", ctx2.ID, got)
	}
	if handlerCtxID != ctx2.ID {
		t.Fatalf("expected rebuilt handler context ID %s, got %s", ctx2.ID, handlerCtxID)
	}

	mch.RemoveMeshSyncDataHandler(context.Background(), ctx1.ID)
	if mch.GetMeshSyncDataHandlersForEachContext() == nil {
		t.Fatal("old context ID removed rebuilt handler")
	}
	mch.RemoveMeshSyncDataHandler(context.Background(), ctx2.ID)
	if mch.GetMeshSyncDataHandlersForEachContext() != nil {
		t.Fatal("rotated context ID failed to remove rebuilt handler")
	}
}

type blockingSubscribeBroker struct {
	meshkitBroker.Handler
	once    sync.Once
	entered chan struct{}
	release <-chan struct{}
}

func (b *blockingSubscribeBroker) SubscribeWithChannel(subject, queue string, subscription chan *meshkitBroker.Message) error {
	b.once.Do(func() {
		close(b.entered)
		<-b.release
	})
	return b.Handler.SubscribeWithChannel(subject, queue, subscription)
}

func TestRebindContextID_MidAttachRebindIsNotReverted(t *testing.T) {
	mch, broker, dialer := supervisedConnection(t)
	idA := core.Uuid(uuid.Must(uuid.NewV4()))
	makeCtx := func(token string) K8sContext {
		kc := K8sContext{
			Name:               "remote",
			ConnectionID:       "conn-1",
			Server:             "https://cluster-a.example.invalid:6443",
			KubernetesServerID: &idA,
			Cluster: sql.Map{
				"name":    "cluster-a",
				"cluster": map[string]interface{}{"server": "https://cluster-a.example.invalid:6443"},
			},
			Auth: sql.Map{
				"name": "user-a",
				"user": map[string]interface{}{"token": token},
			},
		}
		id, err := K8sContextGenerateID(kc)
		if err != nil {
			t.Fatalf("K8sContextGenerateID: %v", err)
		}
		kc.ID = id
		return kc
	}
	ctx1 := makeCtx("token-1")
	ctx2 := makeCtx("token-2")
	t.Cleanup(func() {
		mch.RemoveMeshSyncDataHandler(context.Background(), ctx1.ID)
		mch.RemoveMeshSyncDataHandler(context.Background(), ctx2.ID)
	})

	mch.ownershipMu.Lock()
	mch.ctxControllerIdentity = newControllerHandlerIdentity(ctx1)
	mch.ownershipMu.Unlock()

	mch.AddMeshsyncDataHandlers(context.Background(), ctx1, core.Uuid(uuid.Nil), core.Uuid(uuid.Nil), nil)
	mch.meshsyncMutex.Lock()
	target := mch.brokerTarget
	mch.meshsyncMutex.Unlock()
	if target == nil {
		t.Fatal("expected supervised brokerTarget to be attached")
	}

	entered := make(chan struct{})
	release := make(chan struct{})
	origDial := mch.newBrokerConnection
	mch.newBrokerConnection = func(opts nats.Options) (meshkitBroker.Handler, error) {
		conn, err := origDial(opts)
		if err != nil {
			return nil, err
		}
		return &blockingSubscribeBroker{
			Handler: conn,
			entered: entered,
			release: release,
		}, nil
	}

	opened := dialer.opened()
	if len(opened) != 1 {
		t.Fatalf("expected 1 initial broker connection, got %d", len(opened))
	}
	opened[0].setConnected(false)
	broker.recreate(newBrokerEndpoint, "new-token")

	var disconnectedSince time.Time
	now := time.Now()
	if mch.recheckBroker(target, now, &disconnectedSince) {
		t.Fatal("first down tick unexpectedly finished supervisor")
	}

	finishedCh := make(chan bool, 1)
	go func() {
		finishedCh <- mch.recheckBroker(target, now.Add(2*time.Minute), &disconnectedSince)
	}()

	<-entered
	mch.RebindContextID(ctx1.ID, ctx2.ID)
	close(release)

	if !<-finishedCh {
		t.Fatal("expected broker rebuild to succeed while rebinding mid-attach")
	}

	mch.meshsyncMutex.Lock()
	rebuiltTarget := mch.brokerTarget
	mch.meshsyncMutex.Unlock()
	mch.ownershipMu.Lock()
	handlerCtxID := mch.ctxMeshsyncDataHandlerContextID
	mch.ownershipMu.Unlock()
	if rebuiltTarget == nil || rebuiltTarget == target {
		t.Fatalf("expected rebuilt brokerTarget, got %+v", rebuiltTarget)
	}
	if handlerCtxID != ctx2.ID {
		t.Fatalf("mid-attach RebindContextID was reverted on ctxMeshsyncDataHandlerContextID: got %s, want %s", handlerCtxID, ctx2.ID)
	}
	if got := mch.brokerTargetContext(rebuiltTarget).ID; got != ctx2.ID {
		t.Fatalf("mid-attach RebindContextID was reverted on brokerTarget: got %s, want %s", got, ctx2.ID)
	}

	mch.RemoveMeshSyncDataHandler(context.Background(), ctx1.ID)
	if mch.GetMeshSyncDataHandlersForEachContext() == nil {
		t.Fatal("old context ID removed handler after mid-attach rebind")
	}
	mch.RemoveMeshSyncDataHandler(context.Background(), ctx2.ID)
	if mch.GetMeshSyncDataHandlersForEachContext() != nil {
		t.Fatal("rotated context ID failed to remove handler after mid-attach rebind")
	}
}

func TestRebindContextID_UpdatesPendingBrokerStartupRetry(t *testing.T) {
	mch, broker, _ := supervisedConnection(t)
	broker.recreate(oldBrokerEndpoint, "")
	idA := core.Uuid(uuid.Must(uuid.NewV4()))
	makeCtx := func(token string) K8sContext {
		kc := K8sContext{
			Name:               "remote",
			ConnectionID:       "conn-1",
			Server:             "https://cluster-a.example.invalid:6443",
			KubernetesServerID: &idA,
			Cluster: sql.Map{
				"name":    "cluster-a",
				"cluster": map[string]interface{}{"server": "https://cluster-a.example.invalid:6443"},
			},
			Auth: sql.Map{
				"name": "user-a",
				"user": map[string]interface{}{"token": token},
			},
		}
		id, err := K8sContextGenerateID(kc)
		if err != nil {
			t.Fatalf("K8sContextGenerateID: %v", err)
		}
		kc.ID = id
		return kc
	}
	ctx1 := makeCtx("token-1")
	ctx2 := makeCtx("token-2")
	t.Cleanup(func() {
		mch.RemoveMeshSyncDataHandler(context.Background(), ctx1.ID)
		mch.RemoveMeshSyncDataHandler(context.Background(), ctx2.ID)
	})

	mch.ownershipMu.Lock()
	mch.ctxControllerIdentity = newControllerHandlerIdentity(ctx1)
	mch.ownershipMu.Unlock()

	lifecycle, cancel := context.WithCancel(context.Background())
	defer cancel()
	ctxWithLifecycle := WithLifecycleContext(context.Background(), lifecycle)

	mch.AddMeshsyncDataHandlers(ctxWithLifecycle, ctx1, core.Uuid(uuid.Nil), core.Uuid(uuid.Nil), nil)
	mch.meshsyncMutex.Lock()
	pending := mch.brokerStartupRetry
	mch.meshsyncMutex.Unlock()
	if pending == nil {
		t.Fatal("expected brokerStartupRetry to be pending while token is missing")
	}

	mch.RebindContextID(ctx1.ID, ctx2.ID)
	mch.ownershipMu.Lock()
	retryCtxID := pending.contextID
	mch.ownershipMu.Unlock()
	if retryCtxID != ctx2.ID {
		t.Fatalf("expected pending brokerStartupRetry contextID %s after rebind, got %s", ctx2.ID, retryCtxID)
	}

	mch.RemoveMeshSyncDataHandler(context.Background(), ctx1.ID)
	mch.meshsyncMutex.Lock()
	stillPending := mch.brokerStartupRetry
	mch.meshsyncMutex.Unlock()
	if stillPending != pending || pending.ctx.Err() != nil {
		t.Fatalf("old context ID cancelled rebound brokerStartupRetry: current=%v err=%v", stillPending, pending.ctx.Err())
	}

	// A stale ctx1 call with a different lifecycle refused by attachedControllerHandlerForContext
	// must not overwrite or stop the rebound pending retry.
	mch.AddMeshsyncDataHandlers(context.Background(), ctx1, core.Uuid(uuid.Nil), core.Uuid(uuid.Nil), nil)
	mch.ownershipMu.Lock()
	retryCtxID = pending.contextID
	mch.ownershipMu.Unlock()
	if retryCtxID != ctx2.ID || pending.ctx.Err() != nil {
		t.Fatalf("stale ctx1 call overwrote or cancelled rebound brokerStartupRetry: contextID=%s err=%v", retryCtxID, pending.ctx.Err())
	}

	broker.recreate(oldBrokerEndpoint, "ready-token")
	if mch.retryBrokerStartup(pending) {
		t.Fatal("expected broker startup retry to attach once token became available")
	}

	mch.meshsyncMutex.Lock()
	attached := mch.ctxMeshsyncDataHandler != nil
	target := mch.brokerTarget
	mch.meshsyncMutex.Unlock()
	mch.ownershipMu.Lock()
	handlerCtxID := mch.ctxMeshsyncDataHandlerContextID
	mch.ownershipMu.Unlock()
	if !attached || target == nil {
		t.Fatalf("expected attached handler and brokerTarget, got attached=%v target=%v", attached, target)
	}
	if handlerCtxID != ctx2.ID {
		t.Fatalf("expected ctxMeshsyncDataHandlerContextID %s, got %s", ctx2.ID, handlerCtxID)
	}
	if got := mch.brokerTargetContext(target).ID; got != ctx2.ID {
		t.Fatalf("expected brokerTarget context ID %s, got %s", ctx2.ID, got)
	}

	mch.RemoveMeshSyncDataHandler(context.Background(), ctx1.ID)
	if mch.GetMeshSyncDataHandlersForEachContext() == nil {
		t.Fatal("old context ID removed handler attached via rebound retry")
	}
	mch.RemoveMeshSyncDataHandler(context.Background(), ctx2.ID)
	if mch.GetMeshSyncDataHandlersForEachContext() != nil {
		t.Fatal("rotated context ID failed to remove handler attached via rebound retry")
	}
}

func TestBrokerStartupRetry_AdmittedContextReplacesStaleRetryOnSameLifecycle(t *testing.T) {
	mch, broker, _ := supervisedConnection(t)
	broker.recreate(oldBrokerEndpoint, "")
	lifecycle, cancel := context.WithCancel(context.Background())
	defer cancel()
	ctx := WithLifecycleContext(context.Background(), lifecycle)

	ctxA := K8sContext{ID: "ctx-a", Name: "cluster-a", ConnectionID: "conn-1", Server: "https://cluster-a.example.invalid:6443"}
	ctxB := K8sContext{ID: "ctx-b", Name: "cluster-b", ConnectionID: "conn-1", Server: "https://cluster-b.example.invalid:6443"}
	t.Cleanup(func() {
		mch.RemoveMeshSyncDataHandler(context.Background(), ctxA.ID)
		mch.RemoveMeshSyncDataHandler(context.Background(), ctxB.ID)
	})

	mch.ownershipMu.Lock()
	mch.ctxControllerIdentity = newControllerHandlerIdentity(ctxA)
	mch.ownershipMu.Unlock()

	mch.AddMeshsyncDataHandlers(ctx, ctxA, core.Uuid(uuid.Nil), core.Uuid(uuid.Nil), nil)
	mch.meshsyncMutex.Lock()
	pending := mch.brokerStartupRetry
	mch.meshsyncMutex.Unlock()
	if pending == nil {
		t.Fatal("expected brokerStartupRetry to be pending for ctx-a")
	}

	mch.ownershipMu.Lock()
	mch.ctxControllerIdentity = newControllerHandlerIdentity(ctxB)
	mch.ownershipMu.Unlock()

	mch.AddMeshsyncDataHandlers(ctx, ctxB, core.Uuid(uuid.Nil), core.Uuid(uuid.Nil), nil)
	mch.ownershipMu.Lock()
	retryCtxID := pending.contextID
	mch.ownershipMu.Unlock()
	if retryCtxID != ctxB.ID {
		t.Fatalf("expected admitted ctx-b to take over pending retry contextID, got %s", retryCtxID)
	}

	mch.RemoveMeshSyncDataHandler(context.Background(), ctxA.ID)
	mch.meshsyncMutex.Lock()
	stillPending := mch.brokerStartupRetry
	mch.meshsyncMutex.Unlock()
	if stillPending != pending || pending.ctx.Err() != nil {
		t.Fatalf("stale ctx-a cleanup cancelled ctx-b retry: current=%v err=%v", stillPending, pending.ctx.Err())
	}

	broker.recreate(oldBrokerEndpoint, "ready-token")
	if mch.retryBrokerStartup(pending) {
		t.Fatal("expected ctx-b retry to attach once token became available")
	}
	mch.ownershipMu.Lock()
	handlerCtxID := mch.ctxMeshsyncDataHandlerContextID
	mch.ownershipMu.Unlock()
	if handlerCtxID != ctxB.ID {
		t.Fatalf("expected handler attached under %s, got %s", ctxB.ID, handlerCtxID)
	}
	mch.meshsyncMutex.Lock()
	target := mch.brokerTarget
	mch.meshsyncMutex.Unlock()
	if target == nil || mch.brokerTargetContext(target).ID != ctxB.ID {
		t.Fatalf("expected brokerTarget context ID %s, got %+v", ctxB.ID, target)
	}
}

func TestBrokerStartupRetry_OwnershipAndLivenessGuards(t *testing.T) {
	t.Run("clears stale retry when handlers are absent instead of refused", func(t *testing.T) {
		mch, broker, _ := supervisedConnection(t)
		broker.recreate(oldBrokerEndpoint, "")
		ctxA := K8sContext{ID: "ctx-a", Name: "cluster-a", ConnectionID: "conn-1"}
		ctxB := K8sContext{ID: "ctx-b", Name: "cluster-b", ConnectionID: "conn-1"}
		mch.ownershipMu.Lock()
		mch.ctxControllerIdentity = newControllerHandlerIdentity(ctxA)
		mch.ownershipMu.Unlock()
		mch.AddMeshsyncDataHandlers(context.Background(), ctxA, core.Uuid(uuid.Nil), core.Uuid(uuid.Nil), nil)

		mch.RemoveCtxControllerHandler(context.Background(), ctxA.ID)
		mch.AddMeshsyncDataHandlers(context.Background(), ctxB, core.Uuid(uuid.Nil), core.Uuid(uuid.Nil), nil)

		mch.meshsyncMutex.Lock()
		pending := mch.brokerStartupRetry
		mch.meshsyncMutex.Unlock()
		if pending != nil {
			t.Fatalf("expected orphaned retry to stop when handlers are absent, got %+v", pending)
		}
	})

	t.Run("retryBrokerStartup skips broker controller belonging to another context", func(t *testing.T) {
		mch, broker, _ := supervisedConnection(t)
		broker.recreate(oldBrokerEndpoint, "")
		ctxA := K8sContext{ID: "ctx-a", Name: "cluster-a", ConnectionID: "conn-1"}
		ctxB := K8sContext{ID: "ctx-b", Name: "cluster-b", ConnectionID: "conn-1"}
		mch.ownershipMu.Lock()
		mch.ctxControllerIdentity = newControllerHandlerIdentity(ctxA)
		mch.ownershipMu.Unlock()
		mch.AddMeshsyncDataHandlers(context.Background(), ctxA, core.Uuid(uuid.Nil), core.Uuid(uuid.Nil), nil)
		mch.meshsyncMutex.Lock()
		pending := mch.brokerStartupRetry
		mch.meshsyncMutex.Unlock()
		if pending == nil {
			t.Fatal("expected pending retry for ctx-a")
		}

		mch.ownershipMu.Lock()
		mch.ctxControllerIdentity = newControllerHandlerIdentity(ctxB)
		mch.ownershipMu.Unlock()
		broker.recreate(oldBrokerEndpoint, "ready-token")

		if !mch.retryBrokerStartup(pending) {
			t.Fatal("expected retryBrokerStartup to skip mismatched ctx-b controller")
		}
		if mch.GetMeshSyncDataHandlersForEachContext() != nil {
			t.Fatal("retryBrokerStartup attached ctx-b broker under ctx-a")
		}
	})

	t.Run("canceled retry does not block RemoveMeshSyncDataHandler cleanup", func(t *testing.T) {
		mch, _, _ := supervisedConnection(t)
		canceled, cancel := context.WithCancel(context.Background())
		cancel()
		pf, err := mesherykube.NewPortForwarder(
			&mesherykube.Client{KubeClient: &k8sclient.Clientset{}},
			mesherykube.PortForwardTarget{PodName: "nats", RemotePort: 4222},
			nil,
		)
		if err != nil {
			t.Fatalf("NewPortForwarder: %v", err)
		}
		mch.meshsyncMutex.Lock()
		mch.brokerStartupRetry = &brokerStartupRetry{
			lifecycle: canceled,
			ctx:       canceled,
			cancel:    cancel,
			contextID: "ctx-a",
		}
		mch.brokerPortForward = pf
		mch.meshsyncMutex.Unlock()
		t.Cleanup(func() {
			mch.meshsyncMutex.Lock()
			mch.brokerPortForward = nil
			mch.meshsyncMutex.Unlock()
		})

		mch.RemoveMeshSyncDataHandler(context.Background(), "ctx-b")

		mch.meshsyncMutex.Lock()
		pending := mch.brokerStartupRetry
		pfAfter := mch.brokerPortForward
		mch.meshsyncMutex.Unlock()
		if pending != nil || pfAfter != nil {
			t.Fatalf("expected canceled retry and port-forward to be cleared, got pending=%v pf=%v", pending, pfAfter)
		}
	})
}

func TestRemoveMeshSyncDataHandler_ScopesGuardsPerResource(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatal(err)
	}

	t.Run("clears own handler while preserving foreign pending redrive", func(t *testing.T) {
		mch := NewMesheryControllersHelper(log, controllers.OperatorDeploymentConfig{}, nil, nil, nil, nil)
		var stopCalls atomic.Int64
		mch.ctxMeshsyncDataHandler = NewMeshsyncDataHandler(nil, database.Handler{}, log, nil, uuid.Nil, uuid.Nil, uuid.Nil, "", func() {
			stopCalls.Add(1)
		})
		mch.ctxMeshsyncDataHandlerContextID = "ctx-a"
		mch.pendingRetiredRedrive = &embeddedRedriveArgs{
			ctx: context.Background(),
			k8s: K8sContext{ID: "ctx-b"},
		}

		mch.RemoveMeshSyncDataHandler(context.Background(), "ctx-a")
		if mch.GetMeshSyncDataHandlersForEachContext() != nil || stopCalls.Load() != 1 {
			t.Fatalf("expected own handler to be stopped: attached=%v stopCalls=%d",
				mch.GetMeshSyncDataHandlersForEachContext() != nil, stopCalls.Load())
		}
		mch.meshsyncMutex.Lock()
		redrive := mch.pendingRetiredRedrive
		mch.meshsyncMutex.Unlock()
		if redrive == nil || redrive.k8s.ID != "ctx-b" {
			t.Fatalf("expected ctx-b pendingRetiredRedrive to be preserved, got %+v", redrive)
		}
	})

	t.Run("clears own pending redrive while preserving foreign attached handler", func(t *testing.T) {
		mch := NewMesheryControllersHelper(log, controllers.OperatorDeploymentConfig{}, nil, nil, nil, nil)
		var stopCalls atomic.Int64
		mch.ctxMeshsyncDataHandler = NewMeshsyncDataHandler(nil, database.Handler{}, log, nil, uuid.Nil, uuid.Nil, uuid.Nil, "", func() {
			stopCalls.Add(1)
		})
		mch.ctxMeshsyncDataHandlerContextID = "ctx-b"
		mch.pendingRetiredRedrive = &embeddedRedriveArgs{
			ctx: context.Background(),
			k8s: K8sContext{ID: "ctx-a"},
		}

		mch.RemoveMeshSyncDataHandler(context.Background(), "ctx-a")
		if mch.GetMeshSyncDataHandlersForEachContext() == nil || stopCalls.Load() != 0 {
			t.Fatalf("expected ctx-b attached handler to be preserved: attached=%v stopCalls=%d",
				mch.GetMeshSyncDataHandlersForEachContext() != nil, stopCalls.Load())
		}
		mch.meshsyncMutex.Lock()
		redrive := mch.pendingRetiredRedrive
		mch.meshsyncMutex.Unlock()
		if redrive != nil {
			t.Fatalf("expected own ctx-a pendingRetiredRedrive to be cleared, got %+v", redrive)
		}
	})
}

func TestAddMeshsyncDataHandlers_AdmittedContextRetiresStaleOperatorHandler(t *testing.T) {
	mch, broker, _ := supervisedConnection(t)
	broker.recreate(oldBrokerEndpoint, "ready-token")

	ctxA := K8sContext{ID: "ctx-a", Name: "cluster-a", ConnectionID: "conn-1", Server: "https://cluster-a.example.invalid:6443"}
	ctxB := K8sContext{ID: "ctx-b", Name: "cluster-b", ConnectionID: "conn-1", Server: "https://cluster-b.example.invalid:6443"}
	t.Cleanup(func() {
		mch.RemoveMeshSyncDataHandler(context.Background(), ctxA.ID)
		mch.RemoveMeshSyncDataHandler(context.Background(), ctxB.ID)
	})

	// Simulate an in-flight setup for ctx-a publishing its operator-mode handler
	// after controller ownership has already moved to ctx-b.
	var staleStops atomic.Int64
	staleHandler := NewMeshsyncDataHandler(nil, database.Handler{}, mch.log, nil, uuid.Nil, uuid.Nil, uuid.Nil, "", func() {
		staleStops.Add(1)
	})
	mch.meshsyncMutex.Lock()
	mch.ctxMeshsyncDataHandler = staleHandler
	mch.ctxMeshsyncDataHandlerMode = connections.MeshsyncDeploymentModeOperator
	mch.meshsyncMutex.Unlock()
	mch.ownershipMu.Lock()
	mch.ctxMeshsyncDataHandlerContextID = ctxA.ID
	mch.ctxControllerIdentity = newControllerHandlerIdentity(ctxB)
	mch.ownershipMu.Unlock()

	// Admitted replacement setup for ctx-b must retire ctx-a's stale handler
	// and attach ctx-b's handler under ctx-b ownership.
	mch.AddMeshsyncDataHandlers(context.Background(), ctxB, core.Uuid(uuid.Nil), core.Uuid(uuid.Nil), nil)
	if staleStops.Load() != 1 {
		t.Fatalf("expected stale ctx-a handler to be stopped once, got %d", staleStops.Load())
	}
	mch.meshsyncMutex.Lock()
	currentHandler := mch.ctxMeshsyncDataHandler
	mch.meshsyncMutex.Unlock()
	if currentHandler == nil || currentHandler == staleHandler {
		t.Fatal("expected ctx-b setup to replace stale ctx-a handler with a new handler")
	}
	mch.ownershipMu.Lock()
	handlerCtxID := mch.ctxMeshsyncDataHandlerContextID
	mch.ownershipMu.Unlock()
	if handlerCtxID != ctxB.ID {
		t.Fatalf("expected ctxMeshsyncDataHandlerContextID %s, got %s", ctxB.ID, handlerCtxID)
	}

	// A delayed ctx-a setup call must not retire ctx-b's live handler.
	mch.AddMeshsyncDataHandlers(context.Background(), ctxA, core.Uuid(uuid.Nil), core.Uuid(uuid.Nil), nil)
	if mch.GetMeshSyncDataHandlersForEachContext() != currentHandler {
		t.Fatal("stale ctx-a setup retired ctx-b's live handler")
	}

	// Disconnecting ctx-b must now cleanly stop and clear the handler.
	mch.RemoveMeshSyncDataHandler(context.Background(), ctxB.ID)
	if mch.GetMeshSyncDataHandlersForEachContext() != nil {
		t.Fatal("disconnecting ctx-b failed to stop its MeshSync handler")
	}
}

func TestAddMeshsyncDataHandlers_ForeignCallDoesNotEmitConnectedEventOrStopRetry(t *testing.T) {
	mch, broker, dialer := supervisedConnection(t)
	broker.recreate(oldBrokerEndpoint, "ready-token")
	dialer.acceptToken = func(string) bool { return false }

	userA := core.Uuid(uuid.Must(uuid.NewV4()))
	userB := core.Uuid(uuid.Must(uuid.NewV4()))
	ctxA := K8sContext{ID: "ctx-a", Name: "cluster-a", ConnectionID: "conn-a", Server: "https://cluster-a.example.invalid:6443"}
	ctxB := K8sContext{ID: "ctx-b", Name: "cluster-b", ConnectionID: "conn-b", Server: "https://cluster-b.example.invalid:6443"}
	t.Cleanup(func() {
		mch.RemoveMeshSyncDataHandler(context.Background(), ctxA.ID)
		mch.RemoveMeshSyncDataHandler(context.Background(), ctxB.ID)
	})

	mch.ownershipMu.Lock()
	mch.ctxControllerIdentity = newControllerHandlerIdentity(ctxB)
	mch.ownershipMu.Unlock()

	mch.AddMeshsyncDataHandlers(context.Background(), ctxB, userB, core.Uuid(uuid.Nil), nil)
	opened := dialer.opened()
	if len(opened) != 1 {
		t.Fatalf("expected 1 broker connection for ctx-b, got %d", len(opened))
	}
	if mch.meshsyncConnectedEventEmitted.Load() {
		t.Fatal("expected connected event to remain pending while broker connection is disconnected")
	}
	opened[0].setConnected(true)

	published := subscribeSystemEvents(t, mch)
	publishedA, unsubA := mch.eventBroadcaster.Subscribe(userA)
	t.Cleanup(unsubA)
	publishedB, unsubB := mch.eventBroadcaster.Subscribe(userB)
	t.Cleanup(unsubB)

	retryCtx, retryCancel := context.WithCancel(context.Background())
	t.Cleanup(retryCancel)
	pending := &brokerStartupRetry{
		lifecycle: retryCtx,
		ctx:       retryCtx,
		cancel:    retryCancel,
		contextID: ctxB.ID,
	}
	mch.meshsyncMutex.Lock()
	mch.brokerStartupRetry = pending
	mch.meshsyncMutex.Unlock()

	mch.AddMeshsyncDataHandlers(context.Background(), ctxA, userA, core.Uuid(uuid.Nil), nil)

	select {
	case msg := <-published:
		t.Fatalf("foreign ctx-a call emitted unexpected system event: %v", msg)
	case msg := <-publishedA:
		t.Fatalf("foreign ctx-a call emitted unexpected userA event: %v", msg)
	case msg := <-publishedB:
		t.Fatalf("foreign ctx-a call emitted unexpected userB event: %v", msg)
	default:
	}
	if mch.meshsyncConnectedEventEmitted.Load() {
		t.Fatal("foreign ctx-a call consumed ctx-b's connected event flag")
	}
	mch.meshsyncMutex.Lock()
	stillPending := mch.brokerStartupRetry
	mch.meshsyncMutex.Unlock()
	if stillPending != pending || pending.ctx.Err() != nil {
		t.Fatalf("foreign ctx-a call stopped pending retry: current=%v err=%v", stillPending, pending.ctx.Err())
	}

	mch.AddMeshsyncDataHandlers(context.Background(), ctxB, userB, core.Uuid(uuid.Nil), nil)

	select {
	case msg := <-publishedB:
		evt, ok := msg.(*events.Event)
		if !ok {
			t.Fatalf("published %T, want *events.Event", msg)
		}
		if gotID, _ := evt.Metadata["k8sContextID"].(string); gotID != ctxB.ID {
			t.Fatalf("connected event k8sContextID = %q, want %q", gotID, ctxB.ID)
		}
		if gotName, _ := evt.Metadata["k8sContextName"].(string); gotName != ctxB.Name {
			t.Fatalf("connected event k8sContextName = %q, want %q", gotName, ctxB.Name)
		}
		if gotConn, _ := evt.Metadata["connectionID"].(string); gotConn != ctxB.ConnectionID {
			t.Fatalf("connected event connectionID = %q, want %q", gotConn, ctxB.ConnectionID)
		}
		if evt.Owner == nil || *evt.Owner != userB {
			t.Fatalf("connected event owner = %v, want %s", evt.Owner, userB)
		}
	default:
		t.Fatal("expected ctx-b connected event after foreign call was ignored")
	}
}
