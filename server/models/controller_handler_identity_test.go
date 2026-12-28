package models

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/internal/sql"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/controllers"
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

	mch.AddCtxControllerHandlers(badCtxB)
	if got := mch.GetControllerHandlersForEachContext(); got != nil {
		t.Fatalf("expected foreign Cluster A handlers to be cleared on Cluster B failure, got %v", got)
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

	mch.RemoveCtxControllerHandler(context.Background(), "ctx-a")
	if mch.GetControllerHandlersForEachContext() == nil {
		t.Fatal("mismatched RemoveCtxControllerHandler cleared Cluster B's handlers")
	}

	mch.RemoveCtxControllerHandler(context.Background(), "ctx-b")
	if mch.GetControllerHandlersForEachContext() != nil {
		t.Fatal("matching RemoveCtxControllerHandler did not clear Cluster B's handlers")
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
	mch.ctxOperatorStatus = controllers.Unknown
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
