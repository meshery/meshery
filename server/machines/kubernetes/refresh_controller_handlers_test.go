package kubernetes

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/controllers"
	"github.com/meshery/meshkit/models/events"
	libmeshsync "github.com/meshery/meshsync/pkg/lib/meshsync"
	"github.com/meshery/schemas/models/core"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestRefreshK8sContext_ClusterMoveClearsControllerHandlers(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatal(err)
	}

	var clusterAHits atomic.Int64
	clusterA := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		clusterAHits.Add(1)
		http.NotFound(w, r)
	}))
	defer clusterA.Close()

	clusterB := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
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
	mch.UpdateOperatorsStatusMap(ot, ctxB)
	if got := mch.GetOperatorsStatusMap(); got != controllers.Unknown {
		t.Fatalf("expected operator status %v after move, got %v", controllers.Unknown, got)
	}
	if err := mch.SetOperatorDeployment(ot, ctxB, false); err == nil {
		t.Fatal("expected uninstall against detached controller handlers to fail")
	}
	if hits := clusterAHits.Load(); hits != 0 {
		t.Fatalf("expected no API hits to Cluster A on post-move probes/actions, got %d", hits)
	}
}

func TestDiscoverAction_ClusterMoveClearsControllerHandlers(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatal(err)
	}

	idA := core.Uuid(uuid.Must(uuid.NewV4()))
	idB := core.Uuid(uuid.Must(uuid.NewV4()))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/namespaces/kube-system":
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"metadata": map[string]string{"uid": idB.String()},
			})
		case "/version":
			_ = json.NewEncoder(w).Encode(map[string]string{
				"major":      "1",
				"minor":      "30",
				"gitVersion": "v1.30.0",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	ctxA := buildCtx("moved-discover", server.URL, "t1", idA)
	ctxNil := buildCtx("moved-discover", server.URL, "t2", idA)
	ctxNil.KubernetesServerID = nil

	ot := models.NewOperatorTracker(false)
	mch := models.NewMesheryControllersHelper(log, models.NewOperatorDeploymentConfig(nil), nil, nil, nil, nil)
	mch.AddCtxControllerHandlers(ctxA)
	if mch.GetControllerHandlersForEachContext() == nil {
		t.Fatal("expected Cluster A controller handlers to be attached before discovery")
	}
	ot.Undeployed(ctxA.ConnectionID, true)
	mch.UpdateOperatorsStatusMap(ot, ctxA)
	if got := mch.GetOperatorsStatusMap(); got != controllers.Undeployed {
		t.Fatalf("expected non-Unknown operator status before discovery, got %v", got)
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

	if _, err := m.RefreshK8sContext(ctxNil, events.NewEvent(), log); err != nil {
		t.Fatalf("RefreshK8sContext: %v", err)
	}
	if mch.GetControllerHandlersForEachContext() == nil {
		t.Fatal("expected handlers to remain attached until discovery observes the new server ID")
	}

	ctx := context.WithValue(context.Background(), models.ProviderCtxKey, &mockProviderForDiscoverTest{})
	ctx = context.WithValue(ctx, models.TokenCtxKey, "test-token")
	if _, _, err := (&DiscoverAction{}).Execute(ctx, m, nil); err != nil {
		t.Fatalf("DiscoverAction.Execute: %v", err)
	}
	if handlers := mch.GetControllerHandlersForEachContext(); handlers != nil {
		t.Fatalf("expected controller handlers to be cleared on DiscoverAction cluster move, got %v", handlers)
	}
	if got := mch.GetOperatorsStatusMap(); got != controllers.Unknown {
		t.Fatalf("expected operator status %v after DiscoverAction cluster move, got %v", controllers.Unknown, got)
	}
	if len(stopped) != 1 || stopped[0] != ctxA.ID {
		t.Fatalf("stopped = %v, want [%s]", stopped, ctxA.ID)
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
	genID1, err := models.K8sContextGenerateID(ctx1)
	if err != nil {
		t.Fatalf("K8sContextGenerateID(ctx1): %v", err)
	}
	genID2, err := models.K8sContextGenerateID(ctx2)
	if err != nil {
		t.Fatalf("K8sContextGenerateID(ctx2): %v", err)
	}
	if genID1 == genID2 {
		t.Fatalf("expected credential rotation to produce distinct context IDs, both were %q", genID1)
	}
	ctx1.ID = genID1
	ctx2.ID = genID2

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

	// Foreign context ID must still be refused, while the rotated ID must tear down cleanly.
	mch.RemoveCtxControllerHandler(context.Background(), "foreign-ctx")
	if mch.GetControllerHandlersForEachContext() == nil {
		t.Fatal("foreign context ID cleared retained controller handlers")
	}
	mch.RemoveCtxControllerHandler(context.Background(), ctx2.ID)
	if mch.GetControllerHandlersForEachContext() != nil {
		t.Fatal("rotated context ID failed to clear retained controller handlers on disconnect")
	}
}

func TestRefreshK8sContext_QueuedDisconnectRemovesHandlersAfterCredentialRotation(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatal(err)
	}

	idA := core.Uuid(uuid.Must(uuid.NewV4()))
	const url = "https://cluster-a.example.invalid:6443"
	ctx1 := buildCtx("same-cluster", url, "token-1", idA)
	ctx2 := buildCtx("same-cluster", url, "token-2", idA)
	genID1, err := models.K8sContextGenerateID(ctx1)
	if err != nil {
		t.Fatalf("K8sContextGenerateID(ctx1): %v", err)
	}
	genID2, err := models.K8sContextGenerateID(ctx2)
	if err != nil {
		t.Fatalf("K8sContextGenerateID(ctx2): %v", err)
	}
	if genID1 == genID2 {
		t.Fatalf("expected credential rotation to produce distinct context IDs, both were %q", genID1)
	}
	ctx1.ID = genID1
	ctx2.ID = genID2
	ctx1.Name = genID1
	ctx2.Name = genID2

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	if err := db.AutoMigrate(&models.SystemSetting{}); err != nil {
		t.Fatalf("failed to migrate system_settings: %v", err)
	}

	ot := models.NewOperatorTracker(false)
	mch := models.NewMesheryControllersHelper(
		log,
		models.NewOperatorDeploymentConfig(nil),
		&database.Handler{DB: db, Mutex: &sync.Mutex{}},
		nil,
		&mockConnectProvider{},
		nil,
	)
	mch.SetMeshsyncDeploymentMode(connections.MeshsyncDeploymentModeEmbedded)

	libStarted := make(chan struct{}, 1)
	libStopped := make(chan struct{}, 1)
	mch.SetLibMeshsyncRunner(func(ctx context.Context, _ logger.Handler, _ ...libmeshsync.OptionsSetter) error {
		libStarted <- struct{}{}
		<-ctx.Done()
		libStopped <- struct{}{}
		return nil
	})

	mch.AddCtxControllerHandlers(ctx1)
	if mch.GetControllerHandlersForEachContext() == nil {
		t.Fatal("expected controller handlers to be attached before disconnect")
	}
	mch.AddMeshsyncDataHandlers(context.Background(), ctx1, core.Uuid(uuid.Nil), core.Uuid(uuid.Nil), nil)
	if mch.GetMeshSyncDataHandlersForEachContext() == nil {
		t.Fatal("expected MeshSync data handler to be attached before disconnect")
	}
	select {
	case <-libStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for embedded MeshSync runner to start")
	}

	m := &MachineCtx{
		K8sContext:         ctx1,
		OperatorTracker:    ot,
		MesheryCtrlsHelper: mch,
		log:                log,
	}
	m.SetDisconnected(false)

	// Block the queued disconnect teardown so the credential refresh lands in between.
	m.controllerLock.Lock()
	if _, _, err := (&DisconnectAction{}).Execute(context.Background(), m, nil); err != nil {
		m.controllerLock.Unlock()
		t.Fatalf("DisconnectAction.Execute: %v", err)
	}

	changed, err := m.RefreshK8sContext(ctx2, events.NewEvent(), log)
	if err != nil {
		m.controllerLock.Unlock()
		m.detachWG.Wait()
		t.Fatalf("RefreshK8sContext: %v", err)
	}
	if !changed {
		m.controllerLock.Unlock()
		m.detachWG.Wait()
		t.Fatal("expected RefreshK8sContext to report change")
	}
	if got := m.K8sContextSnapshot().ID; got != ctx2.ID {
		m.controllerLock.Unlock()
		m.detachWG.Wait()
		t.Fatalf("K8sContext.ID = %q, want %q", got, ctx2.ID)
	}

	// Let the queued teardown run with its snapshotted ctx1.ID.
	m.controllerLock.Unlock()
	m.detachWG.Wait()

	if handlers := mch.GetControllerHandlersForEachContext(); handlers != nil {
		t.Fatalf("expected queued disconnect to remove controller handlers after disconnected refresh, got %v", handlers)
	}
	if ms := mch.GetMeshSyncDataHandlersForEachContext(); ms != nil {
		t.Fatal("expected queued disconnect to remove MeshSync data handler after disconnected refresh")
	}
	select {
	case <-libStopped:
	case <-time.After(2 * time.Second):
		t.Fatal("expected queued disconnect to stop MeshSync handler after disconnected refresh")
	}
}
