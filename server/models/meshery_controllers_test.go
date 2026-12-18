package models

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/controllers"
	"github.com/meshery/schemas/models/core"
)

func TestControllerEventActedUponPrefersConnectionID(t *testing.T) {
	userID := uuid.Must(uuid.NewV4())
	connectionID := uuid.Must(uuid.NewV4())

	actedUpon := controllerEventActedUpon(userID, map[string]any{
		"connectionID": connectionID.String(),
	})

	if actedUpon != connectionID {
		t.Fatalf("expected actedUpon to use connectionID, got %s", actedUpon)
	}
}

func TestControllerEventActedUponFallsBackToUserID(t *testing.T) {
	userID := uuid.Must(uuid.NewV4())

	actedUpon := controllerEventActedUpon(userID, map[string]any{
		"connectionID": "not-a-uuid",
	})

	if actedUpon != userID {
		t.Fatalf("expected actedUpon to fall back to userID, got %s", actedUpon)
	}
}

func TestControllerEventActedUponReturnsNilWithoutValidIDs(t *testing.T) {
	actedUpon := controllerEventActedUpon(uuid.Nil, map[string]any{
		"connectionID": "",
	})

	if actedUpon != uuid.Nil {
		t.Fatalf("expected actedUpon to be nil UUID, got %s", actedUpon)
	}
}

func TestShouldPersistControllerEvent(t *testing.T) {
	userID := uuid.Must(uuid.NewV4())
	resourceID := uuid.Must(uuid.NewV4())

	if !shouldPersistControllerEvent(userID, resourceID) {
		t.Fatal("expected controller event to be persisted when user and resource IDs are valid")
	}

	if shouldPersistControllerEvent(uuid.Nil, resourceID) {
		t.Fatal("expected controller event persistence to be skipped when user ID is nil")
	}

	if shouldPersistControllerEvent(userID, uuid.Nil) {
		t.Fatal("expected controller event persistence to be skipped when actedUpon is nil")
	}
}

func TestAddCtxControllerHandlersReturnsEarlyOnInvalidConfig(t *testing.T) {
	// Create an empty K8sContext which will result in an invalid kubeconfig
	// and eventually a failure in mesherykube.New()
	ctx := K8sContext{
		ID:   "test-context",
		Name: "test-cluster",
	}

	log, _ := logger.New("test", logger.Options{})

	mch := NewMesheryControllersHelper(
		log,
		controllers.OperatorDeploymentConfig{},
		nil,
		nil,
		nil,
		nil,
	)

	// A successful execution of this function without panicking indicates the fix is working.
	// We wrap in a defer-recover just to explicitly fail the test if a panic occurs.
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("AddCtxControllerHandlers panicked, indicating the nil pointer bug is still present: %v", r)
		}
	}()

	mch.AddCtxControllerHandlers(ctx)

	// Additionally, verify that ctxControllerHandlers is still empty/nil because it should have returned early
	if len(mch.ctxControllerHandlers) != 0 {
		t.Fatalf("expected ctxControllerHandlers to be empty, got %d", len(mch.ctxControllerHandlers))
	}
}

// TestAddMeshsyncDataHandlers_ConcurrentCallsSerialized verifies that concurrent
// invocations of AddMeshsyncDataHandlers are serialized by meshsyncMutex and do
// not cause data races or overwrite handlers.
func TestAddMeshsyncDataHandlers_ConcurrentCallsSerialized(t *testing.T) {
	log, _ := logger.New("test", logger.Options{})
	mch := NewMesheryControllersHelper(
		log,
		controllers.OperatorDeploymentConfig{},
		nil,
		nil,
		nil,
		nil,
	)

	k8sCtx := K8sContext{
		ID:           "test-context-concurrent",
		Name:         "test-cluster",
		ConnectionID: uuid.Must(uuid.NewV4()).String(),
	}

	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			mch.AddMeshsyncDataHandlers(context.Background(), k8sCtx, core.Uuid(uuid.Nil), core.Uuid(uuid.Nil), nil)
		}()
	}
	wg.Wait()

	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			mch.RemoveMeshSyncDataHandler(context.Background(), k8sCtx.ID)
		}()
	}
	wg.Wait()
}

// TestAddMeshsyncDataHandlers_EmbeddedModeDoesNotDeadlock verifies that initializing
// MeshSync data handlers in embedded mode does not trigger a recursive mutex deadlock
// when meshsyncDataHandlersStartLibMeshsyncRun reads deployment mode under meshsyncMutex.
func TestAddMeshsyncDataHandlers_EmbeddedModeDoesNotDeadlock(t *testing.T) {
	log, _ := logger.New("test", logger.Options{})
	mch := NewMesheryControllersHelper(
		log,
		controllers.OperatorDeploymentConfig{},
		nil,
		nil,
		nil,
		nil,
	)
	mch.SetMeshsyncDeploymentMode(connections.MeshsyncDeploymentModeEmbedded)

	k8sCtx := K8sContext{
		ID:           "test-context-embedded",
		Name:         "test-cluster",
		ConnectionID: uuid.Must(uuid.NewV4()).String(),
		Cluster:      map[string]interface{}{"name": "test-cluster"},
		Auth:         map[string]interface{}{"name": "test-user"},
	}

	done := make(chan struct{})
	go func() {
		mch.AddMeshsyncDataHandlers(context.Background(), k8sCtx, core.Uuid(uuid.Nil), core.Uuid(uuid.Nil), nil)
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("deadlock: AddMeshsyncDataHandlers blocked in embedded mode")
	}
}

func TestResyncMeshsyncReturnsErrorWhenHandlerIsNil(t *testing.T) {
	log, _ := logger.New("test", logger.Options{})

	mch := NewMesheryControllersHelper(
		log,
		controllers.OperatorDeploymentConfig{},
		nil,
		nil,
		nil,
		nil,
	)

	err := mch.ResyncMeshsync(context.Background())
	if err == nil {
		t.Fatal("expected an error when MeshSync data handler is nil")
	}
}

func TestFlushAndResyncMeshsyncPreservesCacheWhenHandlerIsNil(t *testing.T) {
	log, _ := logger.New("test", logger.Options{})

	mch := NewMesheryControllersHelper(
		log,
		controllers.OperatorDeploymentConfig{},
		nil,
		nil,
		nil,
		nil,
	)

	flushCalled := false
	flushErr, resyncErr := mch.FlushAndResyncMeshsync(func() error {
		flushCalled = true
		return nil
	})

	if flushCalled {
		t.Fatal("cache flush callback must not run when MeshSync handler is nil")
	}
	if flushErr != nil {
		t.Fatalf("flush error = %v, want nil", flushErr)
	}
	if resyncErr == nil {
		t.Fatal("expected an error when MeshSync data handler is nil")
	}
}

func TestFlushAndResyncMeshsyncPreservesCacheWhenBrokerDisconnected(t *testing.T) {
	log, _ := logger.New("test", logger.Options{})
	mch := NewMesheryControllersHelper(log, controllers.OperatorDeploymentConfig{}, nil, nil, nil, nil)

	testBroker := &testMeshsyncBroker{closed: true}
	mch.ctxMeshsyncDataHandler = newTestMeshsyncHandler(t, testBroker, nil)

	flushCalled := false
	flushErr, resyncErr := mch.FlushAndResyncMeshsync(func() error {
		flushCalled = true
		return nil
	})

	if flushCalled {
		t.Fatal("cache flush callback must not run when MeshSync broker is disconnected")
	}
	if flushErr != nil {
		t.Fatalf("flush error = %v, want nil", flushErr)
	}
	if resyncErr == nil {
		t.Fatal("expected an error when MeshSync broker is disconnected")
	}
}

func TestFlushAndResyncMeshsyncFlushesAndPublishesResync(t *testing.T) {
	log, _ := logger.New("test", logger.Options{})
	mch := NewMesheryControllersHelper(log, controllers.OperatorDeploymentConfig{}, nil, nil, nil, nil)

	testBroker := &testMeshsyncBroker{}
	handler := newTestMeshsyncHandler(t, testBroker, nil)
	mch.ctxMeshsyncDataHandler = handler

	flushCalled := false
	flushErr, resyncErr := mch.FlushAndResyncMeshsync(func() error {
		if handler.dbHandler.TryLock() {
			handler.dbHandler.Unlock()
			t.Error("MeshSync event persistence lock was not held during cache flush")
		}
		testBroker.mu.Lock()
		publishedBeforeFlush := testBroker.published
		testBroker.mu.Unlock()
		if publishedBeforeFlush != 1 {
			t.Errorf("broker publish count before cache flush = %d, want 1", publishedBeforeFlush)
		}
		flushCalled = true
		return nil
	})

	if !flushCalled {
		t.Fatal("expected cache flush callback to run")
	}
	if flushErr != nil {
		t.Fatalf("flush error = %v, want nil", flushErr)
	}
	if resyncErr != nil {
		t.Fatalf("resync error = %v, want nil", resyncErr)
	}
	if !handler.dbHandler.TryLock() {
		t.Fatal("MeshSync event persistence lock remained held after cache flush")
	}
	handler.dbHandler.Unlock()

	testBroker.mu.Lock()
	published := testBroker.published
	testBroker.mu.Unlock()
	if published != 1 {
		t.Fatalf("broker publish count = %d, want 1", published)
	}
}

func TestFlushAndResyncMeshsyncPreservesCacheWhenResyncPublishFails(t *testing.T) {
	log, _ := logger.New("test", logger.Options{})
	mch := NewMesheryControllersHelper(log, controllers.OperatorDeploymentConfig{}, nil, nil, nil, nil)

	testBroker := &testMeshsyncBroker{publishErr: context.Canceled}
	mch.ctxMeshsyncDataHandler = newTestMeshsyncHandler(t, testBroker, nil)

	flushCalled := false
	flushErr, resyncErr := mch.FlushAndResyncMeshsync(func() error {
		flushCalled = true
		return nil
	})

	if flushCalled {
		t.Fatal("cache flush callback must not run when resync publish fails")
	}
	if flushErr != nil {
		t.Fatalf("flush error = %v, want nil", flushErr)
	}
	if resyncErr == nil {
		t.Fatal("expected a resync error when broker publish fails")
	}
}

func TestMeshsyncDataHandlerResyncReturnsErrorWhenBrokerDisconnected(t *testing.T) {
	testBroker := &testMeshsyncBroker{closed: true}
	handler := newTestMeshsyncHandler(t, testBroker, nil)

	if err := handler.Resync(); err == nil {
		t.Fatal("expected Resync to return an error when broker is disconnected")
	}
}

func TestFlushAndResyncMeshsyncAllowsNilDatabaseMutex(t *testing.T) {
	log, _ := logger.New("test", logger.Options{})
	mch := NewMesheryControllersHelper(log, controllers.OperatorDeploymentConfig{}, nil, nil, nil, nil)

	testBroker := &testMeshsyncBroker{}
	handler := newTestMeshsyncHandler(t, testBroker, nil)
	handler.dbHandler.Mutex = nil
	mch.ctxMeshsyncDataHandler = handler

	flushCalled := false
	flushErr, resyncErr := mch.FlushAndResyncMeshsync(func() error {
		flushCalled = true
		return nil
	})

	if !flushCalled {
		t.Fatal("expected cache flush callback to run")
	}
	if flushErr != nil {
		t.Fatalf("flush error = %v, want nil", flushErr)
	}
	if resyncErr != nil {
		t.Fatalf("resync error = %v, want nil", resyncErr)
	}

	testBroker.mu.Lock()
	published := testBroker.published
	testBroker.mu.Unlock()
	if published != 1 {
		t.Fatalf("broker publish count = %d, want 1", published)
	}
}

func TestMesheryControllersHelper_ConcurrentAttachDetachAndReadsDoNotRace(t *testing.T) {
	log, _ := logger.New("test", logger.Options{})
	mch := NewMesheryControllersHelper(log, controllers.OperatorDeploymentConfig{}, nil, nil, nil, nil)
	mch.chartVersions = func(_, _ string) ([]string, error) {
		return []string{"v1.0.64"}, nil
	}
	ot := NewOperatorTracker(true)
	k8sCtx := K8sContext{
		ID:           "ctx-concurrent-mch",
		Name:         "test-cluster",
		ConnectionID: uuid.Must(uuid.NewV4()).String(),
		Server:       "https://127.0.0.1:1",
		Cluster: map[string]interface{}{
			"name":    "test-cluster",
			"cluster": map[string]interface{}{"server": "https://127.0.0.1:1"},
		},
		Auth: map[string]interface{}{
			"name": "test-user",
			"user": map[string]interface{}{"token": "test-token"},
		},
	}

	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < 10; j++ {
				switch (id + j) % 4 {
				case 0:
					mch.AttachCluster(context.Background(), ot, k8sCtx, nil, connections.MeshsyncDeploymentModeOperator, core.Uuid(uuid.Nil), core.Uuid(uuid.Nil), nil)
				case 1:
					mch.DetachFromCluster(context.Background(), ot, k8sCtx)
				case 2:
					mch.ReconcileDeploymentMode(context.Background(), ot, k8sCtx, nil, connections.MeshsyncDeploymentModeOperator, core.Uuid(uuid.Nil), core.Uuid(uuid.Nil), nil)
				case 3:
					_ = mch.GetControllerHandlersForEachContext()
					_ = mch.GetOperatorsStatusMap()
					_ = mch.GetMeshsyncDeploymentMode()
				}
			}
		}(i)
	}
	wg.Wait()
}
