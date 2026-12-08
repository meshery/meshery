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

// TestMesheryControllersHelperConcurrency verifies safe R/W to map under RWMutex.
// Added as part of #21265 lifecycle serialization.
func TestMesheryControllersHelperConcurrency(t *testing.T) {
	mch := &MesheryControllersHelper{
		ctxControllerHandlers: make(map[MesheryController]controllers.IMesheryController),
	}
	var wg sync.WaitGroup
	for i := 0; i < 100; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			mch.GetControllerHandlersForEachContext()
			mch.GetMeshsyncDataHandler()
		}()
		go func() {
			defer wg.Done()
			mch.mu.Lock()
			mch.ctxControllerHandlers = make(map[MesheryController]controllers.IMesheryController)
			mch.mu.Unlock()
		}()
	}
	wg.Wait()
}

// TestMesheryControllersHelperOperatorStatusConcurrency verifies concurrent calls to
// UpdateOperatorsStatusMap, GetOperatorsStatusMap, and operatorStatusObserved
// are safe under the race detector.
func TestMesheryControllersHelperOperatorStatusConcurrency(t *testing.T) {
	stub := &stubController{status: controllers.Deployed}
	mch := &MesheryControllersHelper{
		ctxControllerHandlers: map[MesheryController]controllers.IMesheryController{
			MesheryOperator: stub,
		},
		meshsyncDeploymentMode: connections.MeshsyncDeploymentModeOperator,
	}
	ot := NewOperatorTracker(false)

	var wg sync.WaitGroup
	for i := 0; i < 100; i++ {
		wg.Add(4)
		go func() {
			defer wg.Done()
			mch.UpdateOperatorsStatusMap(ot)
		}()
		go func() {
			defer wg.Done()
			_ = mch.GetOperatorsStatusMap()
		}()
		go func() {
			defer wg.Done()
			_ = mch.operatorStatusObserved()
		}()
		go func() {
			defer wg.Done()
			mch.mu.Lock()
			mch.ctxOperatorStatus = controllers.Undeployed
			mch.mu.Unlock()
		}()
	}
	wg.Wait()
}

// TestMesheryControllersHelper_TeardownReleasesSharedLockBeforeStop verifies that
// RemoveMeshSyncDataHandler releases mch.mu before calling handler.Stop(), allowing
// concurrent readers to acquire mch.mu while Stop() runs.
func TestMesheryControllersHelper_TeardownReleasesSharedLockBeforeStop(t *testing.T) {
	log, _ := logger.New("test", logger.Options{})
	mch := &MesheryControllersHelper{
		ctxControllerHandlers: make(map[MesheryController]controllers.IMesheryController),
		log:                   log,
	}

	stopCalled := make(chan struct{})
	stopUnblock := make(chan struct{})

	handler := &MeshsyncDataHandler{
		StopFunc: func() {
			close(stopCalled)
			<-stopUnblock
		},
	}
	mch.ctxMeshsyncDataHandler = handler

	ctx := context.Background()
	done := make(chan struct{})
	go func() {
		mch.RemoveMeshSyncDataHandler(ctx, "test-ctx")
		close(done)
	}()

	// Wait until handler.Stop() is executing
	<-stopCalled

	// Verify mch.mu is NOT held: GetMeshsyncDataHandler can acquire RLock and returns nil immediately.
	got := mch.GetMeshsyncDataHandler()
	if got != nil {
		t.Fatalf("expected ctxMeshsyncDataHandler to be nil while Stop() runs, got: %v", got)
	}

	// Unblock Stop() and wait for RemoveMeshSyncDataHandler to finish.
	close(stopUnblock)
	<-done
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
