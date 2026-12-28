package kubernetes

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/events"
	"github.com/meshery/schemas/models/core"
)

func TestRefreshK8sContext_ClusterMoveClearsControllerHandlers(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatal(err)
	}

	var clusterAHits atomic.Int64
	clusterA := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		clusterAHits.Add(1)
		http.Error(w, "cluster-a mock", http.StatusNotFound)
	}))
	defer clusterA.Close()

	clusterB := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "cluster-b mock", http.StatusNotFound)
	}))
	defer clusterB.Close()

	idA := core.Uuid(uuid.Must(uuid.NewV4()))
	idB := core.Uuid(uuid.Must(uuid.NewV4()))
	ctxA := buildCtx("moved", clusterA.URL, "token-a", idA)
	ctxA.ID = "ctx-cluster-a"
	ctxB := buildCtx("moved", clusterB.URL, "token-b", idB)
	ctxB.ID = "ctx-cluster-b"

	ot := models.NewOperatorTracker(false)
	mch := models.NewMesheryControllersHelper(log, models.NewOperatorDeploymentConfig(nil), nil, nil, nil, nil)
	mch.AddCtxControllerHandlers(ctxA)
	if mch.GetControllerHandlersForEachContext() == nil {
		t.Fatal("expected Cluster A controller handlers to be attached before refresh")
	}

	var stopped []string
	m := &MachineCtx{
		K8sContext:         ctxA,
		OperatorTracker:    ot,
		MesheryCtrlsHelper: mch,
		log:                log,
		stopMeshSyncFn: func(_ context.Context, connID string) {
			stopped = append(stopped, connID)
		},
	}

	changed, err := m.RefreshK8sContext(ctxB, events.NewEvent(), log)
	if err != nil {
		t.Fatalf("RefreshK8sContext: %v", err)
	}
	if !changed {
		t.Fatal("expected RefreshK8sContext to report change")
	}
	if handlers := mch.GetControllerHandlersForEachContext(); handlers != nil {
		t.Fatalf("expected controller handlers to be cleared on cluster move, got %v", handlers)
	}
	if len(stopped) != 1 || stopped[0] != ctxA.ID {
		t.Fatalf("stopped = %v, want [%s]", stopped, ctxA.ID)
	}
	if hits := clusterAHits.Load(); hits != 0 {
		t.Fatalf("expected no API hits to Cluster A after move, got %d", hits)
	}
}

func TestRefreshK8sContext_FastPathClusterMoveClearsControllerHandlers(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatal(err)
	}

	idA := core.Uuid(uuid.Must(uuid.NewV4()))
	idB := core.Uuid(uuid.Must(uuid.NewV4()))
	const url = "https://cluster.example.invalid:6443"

	ctxA := buildCtx("moved-fast", url, "t1", idA)
	ctxA.ID = "ctx-cluster-a"
	// Current context lost its server ID while lastKnownServerID still remembers idA.
	cur := ctxA
	cur.KubernetesServerID = nil
	next := buildCtx("moved-fast", url, "t1", idB)
	next.ID = "ctx-cluster-a"

	ot := models.NewOperatorTracker(false)
	mch := models.NewMesheryControllersHelper(log, models.NewOperatorDeploymentConfig(nil), nil, nil, nil, nil)
	mch.AddCtxControllerHandlers(ctxA)
	if mch.GetControllerHandlersForEachContext() == nil {
		t.Fatal("expected Cluster A controller handlers to be attached before fast-path refresh")
	}

	m := &MachineCtx{
		K8sContext:         cur,
		lastKnownServerID:  &idA,
		OperatorTracker:    ot,
		MesheryCtrlsHelper: mch,
		log:                log,
	}

	changed, err := m.RefreshK8sContext(next, events.NewEvent(), log)
	if err != nil {
		t.Fatalf("RefreshK8sContext: %v", err)
	}
	if !changed {
		t.Fatal("expected fast-path RefreshK8sContext to report change")
	}
	if handlers := mch.GetControllerHandlersForEachContext(); handlers != nil {
		t.Fatalf("expected controller handlers to be cleared on fast-path cluster move, got %v", handlers)
	}
}

func TestRefreshK8sContext_SameClusterTokenRotationKeepsControllerHandlers(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatal(err)
	}

	idA := core.Uuid(uuid.Must(uuid.NewV4()))
	const url = "https://cluster-a.example.invalid:6443"
	ctx1 := buildCtx("same-cluster", url, "token-1", idA)
	ctx2 := buildCtx("same-cluster", url, "token-2", idA)

	ot := models.NewOperatorTracker(false)
	mch := models.NewMesheryControllersHelper(log, models.NewOperatorDeploymentConfig(nil), nil, nil, nil, nil)
	mch.AddCtxControllerHandlers(ctx1)
	if mch.GetControllerHandlersForEachContext() == nil {
		t.Fatal("expected controller handlers to be attached")
	}

	m := &MachineCtx{
		K8sContext:         ctx1,
		OperatorTracker:    ot,
		MesheryCtrlsHelper: mch,
		log:                log,
	}

	changed, err := m.RefreshK8sContext(ctx2, events.NewEvent(), log)
	if err != nil {
		t.Fatalf("RefreshK8sContext: %v", err)
	}
	if !changed {
		t.Fatal("expected RefreshK8sContext to report change")
	}
	if mch.GetControllerHandlersForEachContext() == nil {
		t.Fatal("expected same-cluster token rotation to keep controller handlers until reconnect")
	}
}
