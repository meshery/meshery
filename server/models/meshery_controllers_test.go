package models

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/controllers"
	libmeshsync "github.com/meshery/meshsync/pkg/lib/meshsync"
	"github.com/meshery/schemas/models/core"
	controllersconfig "github.com/meshery/schemas/models/v1alpha1/controllers_config"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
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

func TestGetControllerHandlersForEachContext_ReturnsShallowCopy(t *testing.T) {
	mch := newTestControllersHelper(t)
	mch.AddCtxControllerHandlers(reachableK8sContext())

	handlers := mch.GetControllerHandlersForEachContext()
	if len(handlers) != 3 {
		t.Fatalf("expected 3 controller handlers, got %d", len(handlers))
	}

	// Mutating the caller's returned map must not mutate mch's internal map.
	delete(handlers, MesheryOperator)
	handlers[Meshsync] = nil

	again := mch.GetControllerHandlersForEachContext()
	if again[MesheryOperator] == nil || again[Meshsync] == nil || again[MesheryBroker] == nil {
		t.Fatalf("caller map mutation leaked into MesheryControllersHelper internal handlers: %+v", again)
	}

	mch.RemoveCtxControllerHandler(context.Background(), "ctx-1")
	if cleared := mch.GetControllerHandlersForEachContext(); cleared != nil {
		t.Fatalf("expected nil after RemoveCtxControllerHandler, got %+v", cleared)
	}
}

func TestPinnedOperatorDeploymentConfig_SingleSnapshotConsistent(t *testing.T) {
	mch := newTestControllersHelper(t)
	mch.oprDepConfig.MesheryReleaseVersion = "v98.98.98"
	mch.chartVersions = func(_, _ string) ([]string, error) {
		return []string{"v1.0.64"}, nil
	}

	requestedVersion := "v99.99.99"
	overrideCfg := &controllersconfig.MesheryControllersConfig{
		Operator: &controllersconfig.MesheryOperatorConfig{
			Version: &requestedVersion,
		},
	}

	stop := make(chan struct{})
	var writerWG sync.WaitGroup
	writerWG.Add(1)
	go func() {
		defer writerWG.Done()
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			if i%2 == 0 {
				mch.SetControllersConfig(overrideCfg)
			} else {
				mch.SetControllersConfig(nil)
			}
		}
	}()

	var readerWG sync.WaitGroup
	errCh := make(chan string, 16)
	for g := 0; g < 4; g++ {
		readerWG.Add(1)
		go func() {
			defer readerWG.Done()
			for i := 0; i < 200; i++ {
				depCfg, reason, err := mch.pinnedOperatorDeploymentConfig()
				if err == nil {
					if depCfg.MesheryReleaseVersion != "v1.0.64" {
						select {
						case errCh <- "unexpected resolved version " + depCfg.MesheryReleaseVersion:
						default:
						}
						return
					}
					if strings.Contains(reason, requestedVersion) {
						select {
						case errCh <- "explicit requested version was wrongly treated as derived: " + reason:
						default:
						}
						return
					}
				} else if !strings.Contains(err.Error(), requestedVersion) {
					select {
					case errCh <- "derived version was wrongly treated as requested: " + err.Error():
					default:
					}
					return
				}
			}
		}()
	}

	readerWG.Wait()
	close(stop)
	writerWG.Wait()

	select {
	case msg := <-errCh:
		t.Fatal(msg)
	default:
	}
}

func TestAddMeshsyncDataHandlers_RetiresStaleModeHandlerOnReconnect(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	mch := newTestControllersHelper(t)
	mch.dbHandler = &database.Handler{DB: db}
	mch.hostCluster = newHostCluster("", "", nil)
	mch.brokerRecheckInterval = time.Hour
	mch.brokerStaleAfter = time.Minute

	broker := &liveBroker{endpoint: oldBrokerEndpoint, token: "old-token", acceptedToken: "old-token"}
	broker.setUp(true)
	mch.ctxControllerHandlers = map[MesheryController]controllers.IMesheryController{MesheryBroker: broker}
	mch.brokerReachable = broker.answers
	dialer := &brokerDialer{acceptToken: broker.accepts}
	mch.newBrokerConnection = dialer.dial

	var libRuns atomic.Int32
	libStarted := make(chan struct{})
	libStopped := make(chan struct{}, 2)
	mch.runLibMeshsync = func(ctx context.Context, _ logger.Handler, _ ...libmeshsync.OptionsSetter) error {
		if libRuns.Add(1) == 1 {
			close(libStarted)
		}
		go func() {
			<-ctx.Done()
			libStopped <- struct{}{}
		}()
		return nil
	}

	k8sCtx := reachableK8sContext()
	k8sCtx.ConnectionID = uuid.Must(uuid.NewV4()).String()
	userID := core.Uuid(uuid.Must(uuid.NewV4()))
	sysID := core.Uuid(uuid.Must(uuid.NewV4()))
	ctx := context.Background()

	// 1. Attach in operator mode.
	mch.SetMeshsyncDeploymentMode(connections.MeshsyncDeploymentModeOperator).
		AddMeshsyncDataHandlers(ctx, k8sCtx, userID, sysID, nil)

	conns := dialer.opened()
	if len(conns) != 1 {
		t.Fatalf("expected 1 operator broker connection, got %d", len(conns))
	}
	if conns[0].isClosed() {
		t.Fatal("expected operator broker connection to be open")
	}

	// 2. Reconnect in embedded mode without an explicit RemoveMeshSyncDataHandler:
	// stale operator-mode handler must be retired and replaced.
	mch.SetMeshsyncDeploymentMode(connections.MeshsyncDeploymentModeEmbedded).
		AddMeshsyncDataHandlers(ctx, k8sCtx, userID, sysID, nil)

	if !conns[0].isClosed() {
		t.Fatal("expected stale operator-mode broker connection to be closed on mode switch")
	}
	select {
	case <-libStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("expected embedded libmeshsync to start on mode switch")
	}
	if got := libRuns.Load(); got != 1 {
		t.Fatalf("expected embedded libmeshsync to start once, got %d", got)
	}
	mch.meshsyncMutex.Lock()
	modeAfterEmbedded := mch.ctxMeshsyncDataHandlerMode
	mch.meshsyncMutex.Unlock()
	if modeAfterEmbedded != connections.MeshsyncDeploymentModeEmbedded {
		t.Fatalf("ctxMeshsyncDataHandlerMode = %q, want embedded", modeAfterEmbedded)
	}

	// 3. Reconnect back in operator mode without an explicit RemoveMeshSyncDataHandler:
	// stale embedded-mode handler must be retired and replaced by a new operator handler.
	mch.SetMeshsyncDeploymentMode(connections.MeshsyncDeploymentModeOperator).
		AddMeshsyncDataHandlers(ctx, k8sCtx, userID, sysID, nil)

	select {
	case <-libStopped:
	case <-time.After(2 * time.Second):
		t.Fatal("expected stale embedded-mode libmeshsync run to be stopped on mode switch")
	}
	conns = dialer.opened()
	if len(conns) != 2 {
		t.Fatalf("expected 2 total operator broker connections after reconnect, got %d", len(conns))
	}
	if conns[1].isClosed() {
		t.Fatal("expected new operator broker connection to be open")
	}
	mch.meshsyncMutex.Lock()
	modeAfterOperator := mch.ctxMeshsyncDataHandlerMode
	mch.meshsyncMutex.Unlock()
	if modeAfterOperator != connections.MeshsyncDeploymentModeOperator {
		t.Fatalf("ctxMeshsyncDataHandlerMode = %q, want operator", modeAfterOperator)
	}

	mch.RemoveMeshSyncDataHandler(ctx, k8sCtx.ID)
}

func TestAddMeshsyncDataHandlers_RestartsEmbeddedHandlerOnSameModeReconnect(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	mch := newTestControllersHelper(t)
	mch.dbHandler = &database.Handler{DB: db}
	mch.hostCluster = newHostCluster("", "", nil)
	mch.brokerRecheckInterval = time.Hour
	mch.brokerStaleAfter = time.Minute

	var libRuns atomic.Int32
	libStarted := make(chan int32, 4)
	libStopped := make(chan int32, 4)
	var eventsMu sync.Mutex
	var events []string
	recordEvent := func(ev string) {
		eventsMu.Lock()
		events = append(events, ev)
		eventsMu.Unlock()
	}

	mch.runLibMeshsync = func(ctx context.Context, _ logger.Handler, _ ...libmeshsync.OptionsSetter) error {
		n := libRuns.Add(1)
		recordEvent(fmt.Sprintf("start:%d", n))
		libStarted <- n
		<-ctx.Done()
		recordEvent(fmt.Sprintf("stop:%d", n))
		libStopped <- n
		return nil
	}

	k8sCtx := reachableK8sContext()
	k8sCtx.ConnectionID = uuid.Must(uuid.NewV4()).String()
	userID := core.Uuid(uuid.Must(uuid.NewV4()))
	sysID := core.Uuid(uuid.Must(uuid.NewV4()))
	ctx := context.Background()

	// 1. Initial attach in embedded mode.
	mch.SetMeshsyncDeploymentMode(connections.MeshsyncDeploymentModeEmbedded).
		SetMeshsyncSessionEpoch(1).
		AddMeshsyncDataHandlers(ctx, k8sCtx, userID, sysID, nil)

	select {
	case run := <-libStarted:
		if run != 1 {
			t.Fatalf("expected initial run = 1, got %d", run)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for initial embedded libmeshsync start")
	}
	if got := libRuns.Load(); got != 1 {
		t.Fatalf("expected initial embedded libmeshsync run = 1, got %d", got)
	}
	mch.meshsyncMutex.Lock()
	firstHandler := mch.ctxMeshsyncDataHandler
	mch.meshsyncMutex.Unlock()
	if firstHandler == nil {
		t.Fatal("expected firstHandler to be stored after initial embedded attach")
	}

	// 2. Routine same-mode reconcile with unchanged epoch, live run, and unchanged inputs
	// must keep the running embedded handler untouched.
	mch.SetMeshsyncDeploymentMode(connections.MeshsyncDeploymentModeEmbedded).
		SetMeshsyncSessionEpoch(1).
		AddMeshsyncDataHandlers(ctx, k8sCtx, userID, sysID, nil)

	if got := libRuns.Load(); got != 1 {
		t.Fatalf("expected routine sync to keep embedded libmeshsync runs = 1, got %d", got)
	}
	select {
	case stopped := <-libStopped:
		t.Fatalf("unexpected stop of embedded run %d on routine reconcile", stopped)
	default:
	}
	mch.meshsyncMutex.Lock()
	keptHandler := mch.ctxMeshsyncDataHandler
	mch.meshsyncMutex.Unlock()
	if keptHandler != firstHandler {
		t.Fatal("expected routine same-mode reconcile to preserve firstHandler")
	}

	// 3. Reconnect in the same embedded mode (new session epoch) without an explicit RemoveMeshSyncDataHandler:
	// first run must stop before the replacement starts.
	mch.SetMeshsyncDeploymentMode(connections.MeshsyncDeploymentModeEmbedded).
		SetMeshsyncSessionEpoch(2).
		AddMeshsyncDataHandlers(ctx, k8sCtx, userID, sysID, nil)

	select {
	case stopped := <-libStopped:
		if stopped != 1 {
			t.Fatalf("expected run 1 to stop, got %d", stopped)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("expected previous embedded libmeshsync run to be stopped on same-mode reconnect")
	}
	select {
	case started := <-libStarted:
		if started != 2 {
			t.Fatalf("expected run 2 to start, got %d", started)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for restarted embedded libmeshsync run")
	}
	if got := libRuns.Load(); got != 2 {
		t.Fatalf("expected embedded libmeshsync to restart (runs=2), got %d", got)
	}
	select {
	case <-firstHandler.stopSignal():
	default:
		t.Fatal("expected firstHandler to be stopped on same-mode embedded reconnect")
	}
	mch.meshsyncMutex.Lock()
	secondHandler := mch.ctxMeshsyncDataHandler
	mch.meshsyncMutex.Unlock()
	if secondHandler == nil || secondHandler == firstHandler {
		t.Fatal("expected a new MeshSync data handler instance after same-mode embedded reconnect")
	}

	eventsMu.Lock()
	gotEvents := append([]string(nil), events...)
	eventsMu.Unlock()
	wantEvents := []string{"start:1", "stop:1", "start:2"}
	if len(gotEvents) != len(wantEvents) {
		t.Fatalf("events = %v, want %v", gotEvents, wantEvents)
	}
	for i := range wantEvents {
		if gotEvents[i] != wantEvents[i] {
			t.Fatalf("events[%d] = %q, want %q (all=%v)", i, gotEvents[i], wantEvents[i], gotEvents)
		}
	}

	mch.RemoveMeshSyncDataHandler(ctx, k8sCtx.ID)
	select {
	case stopped := <-libStopped:
		if stopped != 2 {
			t.Fatalf("expected run 2 to stop on cleanup, got %d", stopped)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for run 2 cleanup stop")
	}
}

func TestAddMeshsyncDataHandlers_RestartsEmbeddedHandlerWhenRunExitsOrInputsChange(t *testing.T) {
	t.Run("restarts_exited_run", func(t *testing.T) {
		db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
		if err != nil {
			t.Fatalf("failed to open in-memory database: %v", err)
		}
		mch := newTestControllersHelper(t)
		mch.dbHandler = &database.Handler{DB: db}
		mch.hostCluster = newHostCluster("", "", nil)
		mch.brokerRecheckInterval = time.Hour
		mch.brokerStaleAfter = time.Minute

		var libRuns atomic.Int32
		libStarted := make(chan int32, 4)
		libStopped := make(chan int32, 4)
		exitRun1 := make(chan struct{})

		mch.runLibMeshsync = func(ctx context.Context, _ logger.Handler, _ ...libmeshsync.OptionsSetter) error {
			n := libRuns.Add(1)
			libStarted <- n
			if n == 1 {
				select {
				case <-exitRun1:
				case <-ctx.Done():
				}
			} else {
				<-ctx.Done()
			}
			libStopped <- n
			return nil
		}

		k8sCtx := reachableK8sContext()
		k8sCtx.ConnectionID = uuid.Must(uuid.NewV4()).String()
		userID := core.Uuid(uuid.Must(uuid.NewV4()))
		sysID := core.Uuid(uuid.Must(uuid.NewV4()))
		ctx := context.Background()

		mch.SetMeshsyncDeploymentMode(connections.MeshsyncDeploymentModeEmbedded).
			SetMeshsyncSessionEpoch(1).
			AddMeshsyncDataHandlers(ctx, k8sCtx, userID, sysID, nil)

		if got := <-libStarted; got != 1 {
			t.Fatalf("expected run 1, got %d", got)
		}
		mch.meshsyncMutex.Lock()
		firstHandler := mch.ctxMeshsyncDataHandler
		mch.meshsyncMutex.Unlock()

		close(exitRun1)
		select {
		case stopped := <-libStopped:
			if stopped != 1 {
				t.Fatalf("expected run 1 to exit, got %d", stopped)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for run 1 to exit")
		}
		// Wait until meshsyncDataHandlersStartLibMeshsyncRun's defer closes embeddedRunDone.
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			mch.meshsyncMutex.Lock()
			exited := mch.embeddedRunExitedLocked()
			mch.meshsyncMutex.Unlock()
			if exited {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}

		mch.SetMeshsyncDeploymentMode(connections.MeshsyncDeploymentModeEmbedded).
			SetMeshsyncSessionEpoch(1).
			AddMeshsyncDataHandlers(ctx, k8sCtx, userID, sysID, nil)

		select {
		case started := <-libStarted:
			if started != 2 {
				t.Fatalf("expected run 2 after exited run, got %d", started)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for run 2 after exited run")
		}
		mch.meshsyncMutex.Lock()
		secondHandler := mch.ctxMeshsyncDataHandler
		mch.meshsyncMutex.Unlock()
		if secondHandler == nil || secondHandler == firstHandler {
			t.Fatal("expected replacement handler after embedded run exited")
		}

		mch.RemoveMeshSyncDataHandler(ctx, k8sCtx.ID)
		<-libStopped
	})

	t.Run("restarts_on_config_change", func(t *testing.T) {
		db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
		if err != nil {
			t.Fatalf("failed to open in-memory database: %v", err)
		}
		mch := newTestControllersHelper(t)
		mch.dbHandler = &database.Handler{DB: db}
		mch.hostCluster = newHostCluster("", "", nil)
		mch.brokerRecheckInterval = time.Hour
		mch.brokerStaleAfter = time.Minute

		var libRuns atomic.Int32
		libStarted := make(chan int32, 4)
		libStopped := make(chan int32, 4)
		mch.runLibMeshsync = func(ctx context.Context, _ logger.Handler, _ ...libmeshsync.OptionsSetter) error {
			n := libRuns.Add(1)
			libStarted <- n
			<-ctx.Done()
			libStopped <- n
			return nil
		}

		k8sCtx := reachableK8sContext()
		k8sCtx.ConnectionID = uuid.Must(uuid.NewV4()).String()
		userID := core.Uuid(uuid.Must(uuid.NewV4()))
		sysID := core.Uuid(uuid.Must(uuid.NewV4()))
		ctx := context.Background()

		mch.SetMeshsyncDeploymentMode(connections.MeshsyncDeploymentModeEmbedded).
			SetMeshsyncSessionEpoch(1).
			AddMeshsyncDataHandlers(ctx, k8sCtx, userID, sysID, nil)

		if got := <-libStarted; got != 1 {
			t.Fatalf("expected run 1, got %d", got)
		}
		mch.meshsyncMutex.Lock()
		firstHandler := mch.ctxMeshsyncDataHandler
		mch.meshsyncMutex.Unlock()

		mch.SetControllersConfig(&controllersconfig.MesheryControllersConfig{
			Meshsync: &controllersconfig.MeshSyncConfig{
				OutputNamespaces: []string{"prod"},
			},
		})
		mch.SetMeshsyncDeploymentMode(connections.MeshsyncDeploymentModeEmbedded).
			SetMeshsyncSessionEpoch(1).
			AddMeshsyncDataHandlers(ctx, k8sCtx, userID, sysID, nil)

		select {
		case stopped := <-libStopped:
			if stopped != 1 {
				t.Fatalf("expected run 1 to stop on config change, got %d", stopped)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for run 1 stop on config change")
		}
		select {
		case started := <-libStarted:
			if started != 2 {
				t.Fatalf("expected run 2 after config change, got %d", started)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for run 2 after config change")
		}
		mch.meshsyncMutex.Lock()
		secondHandler := mch.ctxMeshsyncDataHandler
		mch.meshsyncMutex.Unlock()
		if secondHandler == nil || secondHandler == firstHandler {
			t.Fatal("expected replacement handler after embedded config change")
		}

		mch.RemoveMeshSyncDataHandler(ctx, k8sCtx.ID)
		<-libStopped
	})

	t.Run("restarts_on_kubeconfig_change_and_hashes_signature", func(t *testing.T) {
		db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
		if err != nil {
			t.Fatalf("failed to open in-memory database: %v", err)
		}
		mch := newTestControllersHelper(t)
		mch.dbHandler = &database.Handler{DB: db}
		mch.hostCluster = newHostCluster("", "", nil)
		mch.brokerRecheckInterval = time.Hour
		mch.brokerStaleAfter = time.Minute

		var libRuns atomic.Int32
		libStarted := make(chan int32, 4)
		libStopped := make(chan int32, 4)
		mch.runLibMeshsync = func(ctx context.Context, _ logger.Handler, _ ...libmeshsync.OptionsSetter) error {
			n := libRuns.Add(1)
			libStarted <- n
			<-ctx.Done()
			libStopped <- n
			return nil
		}

		k8sCtx := reachableK8sContext()
		k8sCtx.ConnectionID = uuid.Must(uuid.NewV4()).String()
		k8sCtx.Auth = map[string]interface{}{
			"name": "test-user",
			"user": map[string]interface{}{"token": "secret-token-v1"},
		}
		userID := core.Uuid(uuid.Must(uuid.NewV4()))
		sysID := core.Uuid(uuid.Must(uuid.NewV4()))
		ctx := context.Background()

		mch.SetMeshsyncDeploymentMode(connections.MeshsyncDeploymentModeEmbedded).
			SetMeshsyncSessionEpoch(1).
			AddMeshsyncDataHandlers(ctx, k8sCtx, userID, sysID, nil)

		if got := <-libStarted; got != 1 {
			t.Fatalf("expected run 1, got %d", got)
		}
		mch.meshsyncMutex.Lock()
		firstHandler := mch.ctxMeshsyncDataHandler
		firstSig := mch.embeddedRunSignature
		mch.meshsyncMutex.Unlock()

		decoded, err := hex.DecodeString(firstSig)
		if err != nil || len(decoded) != 32 {
			t.Fatalf("expected 32-byte SHA-256 hex digest for embeddedRunSignature, got %q (err=%v)", firstSig, err)
		}
		if strings.Contains(firstSig, "secret-token-v1") {
			t.Fatal("expected embeddedRunSignature not to contain raw kubeconfig secrets")
		}

		// Rotating the kubeconfig token with identical epoch must retire run 1 and start run 2.
		k8sCtx.Auth = map[string]interface{}{
			"name": "test-user",
			"user": map[string]interface{}{"token": "secret-token-v2"},
		}
		mch.SetMeshsyncDeploymentMode(connections.MeshsyncDeploymentModeEmbedded).
			SetMeshsyncSessionEpoch(1).
			AddMeshsyncDataHandlers(ctx, k8sCtx, userID, sysID, nil)

		select {
		case stopped := <-libStopped:
			if stopped != 1 {
				t.Fatalf("expected run 1 to stop on kubeconfig change, got %d", stopped)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for run 1 stop on kubeconfig change")
		}
		select {
		case started := <-libStarted:
			if started != 2 {
				t.Fatalf("expected run 2 after kubeconfig change, got %d", started)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for run 2 after kubeconfig change")
		}
		mch.meshsyncMutex.Lock()
		secondHandler := mch.ctxMeshsyncDataHandler
		secondSig := mch.embeddedRunSignature
		mch.meshsyncMutex.Unlock()
		if secondHandler == nil || secondHandler == firstHandler {
			t.Fatal("expected replacement handler after kubeconfig change")
		}
		if secondSig == firstSig || len(secondSig) != 64 {
			t.Fatalf("expected updated 64-char SHA-256 signature after kubeconfig change, got %q (prev %q)", secondSig, firstSig)
		}

		mch.RemoveMeshSyncDataHandler(ctx, k8sCtx.ID)
		<-libStopped
	})
}

func TestAddMeshsyncDataHandlers_SlowExitingRetiredRunBlocksRestartUntilDone(t *testing.T) {
	t.Run("retired_handler_blocks_restart_until_exited_and_survives_operator_retirement", func(t *testing.T) {
		db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
		if err != nil {
			t.Fatalf("failed to open in-memory database: %v", err)
		}
		mch := newTestControllersHelper(t)
		mch.dbHandler = &database.Handler{DB: db}
		mch.hostCluster = newHostCluster("", "", nil)
		mch.brokerRecheckInterval = time.Hour
		mch.brokerStaleAfter = time.Minute

		broker := &liveBroker{endpoint: oldBrokerEndpoint, token: "old-token", acceptedToken: "old-token"}
		broker.setUp(true)
		mch.ctxControllerHandlers = map[MesheryController]controllers.IMesheryController{MesheryBroker: broker}
		mch.brokerReachable = broker.answers
		dialer := &brokerDialer{acceptToken: broker.accepts}
		mch.newBrokerConnection = dialer.dial

		var libRuns atomic.Int32
		libStarted := make(chan int32, 4)
		libStopped := make(chan int32, 4)
		releaseRun1 := make(chan struct{})

		mch.runLibMeshsync = func(ctx context.Context, _ logger.Handler, _ ...libmeshsync.OptionsSetter) error {
			n := libRuns.Add(1)
			libStarted <- n
			if n == 1 {
				<-releaseRun1
			} else {
				<-ctx.Done()
			}
			libStopped <- n
			return nil
		}

		k8sCtx := reachableK8sContext()
		k8sCtx.ConnectionID = uuid.Must(uuid.NewV4()).String()
		userID := core.Uuid(uuid.Must(uuid.NewV4()))
		sysID := core.Uuid(uuid.Must(uuid.NewV4()))
		ctx := context.Background()

		mch.SetMeshsyncDeploymentMode(connections.MeshsyncDeploymentModeEmbedded).
			SetMeshsyncSessionEpoch(1).
			AddMeshsyncDataHandlers(ctx, k8sCtx, userID, sysID, nil)

		if got := <-libStarted; got != 1 {
			t.Fatalf("expected run 1, got %d", got)
		}

		// Reconnect in embedded mode while run 1 ignores cancellation beyond stopFunc's 2s wait:
		// retirement must record pendingRetiredEmbeddedRunDone and skip starting run 2.
		mch.SetMeshsyncDeploymentMode(connections.MeshsyncDeploymentModeEmbedded).
			SetMeshsyncSessionEpoch(2).
			AddMeshsyncDataHandlers(ctx, k8sCtx, userID, sysID, nil)

		if got := libRuns.Load(); got != 1 {
			t.Fatalf("expected slow-exiting run 1 to block run 2 start, got runs=%d", got)
		}
		mch.meshsyncMutex.Lock()
		handlerAfterSkip := mch.ctxMeshsyncDataHandler
		pendingDone := mch.pendingRetiredEmbeddedRunDone
		mch.meshsyncMutex.Unlock()
		if handlerAfterSkip != nil {
			t.Fatal("expected no embedded handler attached while retired run 1 is still exiting")
		}
		if pendingDone == nil {
			t.Fatal("expected pendingRetiredEmbeddedRunDone to record still-exiting run 1")
		}

		// Attaching and retiring an operator-mode handler while run 1 is still exiting
		// must not clobber pendingRetiredEmbeddedRunDone.
		mch.SetMeshsyncDeploymentMode(connections.MeshsyncDeploymentModeOperator).
			AddMeshsyncDataHandlers(ctx, k8sCtx, userID, sysID, nil)
		mch.SetMeshsyncDeploymentMode(connections.MeshsyncDeploymentModeEmbedded).
			AddMeshsyncDataHandlers(ctx, k8sCtx, userID, sysID, nil)

		if got := libRuns.Load(); got != 1 {
			t.Fatalf("expected operator retirement not to unblock embedded restart while run 1 is still exiting, got runs=%d", got)
		}
		mch.meshsyncMutex.Lock()
		handlerAfterOperatorRetire := mch.ctxMeshsyncDataHandler
		pendingDoneAfterOperatorRetire := mch.pendingRetiredEmbeddedRunDone
		mch.meshsyncMutex.Unlock()
		if handlerAfterOperatorRetire != nil {
			t.Fatal("expected embedded restart to remain blocked after operator handler retirement")
		}
		if pendingDoneAfterOperatorRetire != pendingDone {
			t.Fatal("expected pendingRetiredEmbeddedRunDone to remain preserved across operator handler retirement")
		}

		close(releaseRun1)
		select {
		case stopped := <-libStopped:
			if stopped != 1 {
				t.Fatalf("expected run 1 to stop after release, got %d", stopped)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for run 1 to exit after release")
		}
		select {
		case <-pendingDone:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for pendingRetiredEmbeddedRunDone to close")
		}

		mch.SetMeshsyncDeploymentMode(connections.MeshsyncDeploymentModeEmbedded).
			SetMeshsyncSessionEpoch(2).
			AddMeshsyncDataHandlers(ctx, k8sCtx, userID, sysID, nil)

		select {
		case started := <-libStarted:
			if started != 2 {
				t.Fatalf("expected run 2 after retired run 1 exited, got %d", started)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for run 2 after retired run 1 exited")
		}
		mch.meshsyncMutex.Lock()
		secondHandler := mch.ctxMeshsyncDataHandler
		pendingAfterRestart := mch.pendingRetiredEmbeddedRunDone
		mch.meshsyncMutex.Unlock()
		if secondHandler == nil {
			t.Fatal("expected replacement handler to attach after retired run 1 exited")
		}
		if pendingAfterRestart != nil {
			t.Fatal("expected pendingRetiredEmbeddedRunDone to be cleared once run 1 exited")
		}

		mch.RemoveMeshSyncDataHandler(ctx, k8sCtx.ID)
		<-libStopped
	})

	t.Run("nil_db_cleanup_blocks_restart_until_exited", func(t *testing.T) {
		db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
		if err != nil {
			t.Fatalf("failed to open in-memory database: %v", err)
		}
		mch := newTestControllersHelper(t)
		mch.dbHandler = nil
		mch.hostCluster = newHostCluster("", "", nil)
		mch.brokerRecheckInterval = time.Hour
		mch.brokerStaleAfter = time.Minute

		var libRuns atomic.Int32
		libStarted := make(chan int32, 4)
		libStopped := make(chan int32, 4)
		releaseRun1 := make(chan struct{})

		mch.runLibMeshsync = func(ctx context.Context, _ logger.Handler, _ ...libmeshsync.OptionsSetter) error {
			n := libRuns.Add(1)
			libStarted <- n
			if n == 1 {
				<-releaseRun1
			} else {
				<-ctx.Done()
			}
			libStopped <- n
			return nil
		}

		k8sCtx := reachableK8sContext()
		k8sCtx.ConnectionID = uuid.Must(uuid.NewV4()).String()
		userID := core.Uuid(uuid.Must(uuid.NewV4()))
		sysID := core.Uuid(uuid.Must(uuid.NewV4()))
		ctx := context.Background()

		mch.SetMeshsyncDeploymentMode(connections.MeshsyncDeploymentModeEmbedded).
			SetMeshsyncSessionEpoch(1).
			AddMeshsyncDataHandlers(ctx, k8sCtx, userID, sysID, nil)

		if got := <-libStarted; got != 1 {
			t.Fatalf("expected run 1, got %d", got)
		}
		mch.meshsyncMutex.Lock()
		pendingDone := mch.pendingRetiredEmbeddedRunDone
		mch.meshsyncMutex.Unlock()
		if pendingDone == nil {
			t.Fatal("expected pendingRetiredEmbeddedRunDone after slow-exiting nil-db cleanup")
		}

		mch.dbHandler = &database.Handler{DB: db}
		mch.AddMeshsyncDataHandlers(ctx, k8sCtx, userID, sysID, nil)
		if got := libRuns.Load(); got != 1 {
			t.Fatalf("expected slow-exiting nil-db cleanup to block restart, got runs=%d", got)
		}

		close(releaseRun1)
		select {
		case stopped := <-libStopped:
			if stopped != 1 {
				t.Fatalf("expected run 1 to stop after release, got %d", stopped)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for run 1 to exit after release")
		}
		select {
		case <-pendingDone:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for pendingRetiredEmbeddedRunDone to close")
		}

		mch.AddMeshsyncDataHandlers(ctx, k8sCtx, userID, sysID, nil)
		select {
		case started := <-libStarted:
			if started != 2 {
				t.Fatalf("expected run 2 after slow-exiting nil-db cleanup finished, got %d", started)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for run 2 after nil-db cleanup finished")
		}
		mch.meshsyncMutex.Lock()
		attached := mch.ctxMeshsyncDataHandler
		mch.meshsyncMutex.Unlock()
		if attached == nil {
			t.Fatal("expected handler to attach after slow-exiting nil-db run exited")
		}

		mch.RemoveMeshSyncDataHandler(ctx, k8sCtx.ID)
		<-libStopped
	})
}

type failingYAMLMarshaler struct{}

func (failingYAMLMarshaler) MarshalYAML() (interface{}, error) {
	return nil, errors.New("broken kubeconfig field")
}

func TestAddMeshsyncDataHandlers_RetiresEmbeddedHandlerOnInputError(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	mch := newTestControllersHelper(t)
	mch.dbHandler = &database.Handler{DB: db}
	mch.hostCluster = newHostCluster("", "", nil)
	mch.brokerRecheckInterval = time.Hour
	mch.brokerStaleAfter = time.Minute

	var libRuns atomic.Int32
	libStarted := make(chan int32, 4)
	libStopped := make(chan int32, 4)
	mch.runLibMeshsync = func(ctx context.Context, _ logger.Handler, _ ...libmeshsync.OptionsSetter) error {
		n := libRuns.Add(1)
		libStarted <- n
		<-ctx.Done()
		libStopped <- n
		return nil
	}

	k8sCtx := reachableK8sContext()
	k8sCtx.ConnectionID = uuid.Must(uuid.NewV4()).String()
	userID := core.Uuid(uuid.Must(uuid.NewV4()))
	sysID := core.Uuid(uuid.Must(uuid.NewV4()))
	ctx := context.Background()

	mch.SetMeshsyncDeploymentMode(connections.MeshsyncDeploymentModeEmbedded).
		SetMeshsyncSessionEpoch(1).
		AddMeshsyncDataHandlers(ctx, k8sCtx, userID, sysID, nil)

	if got := <-libStarted; got != 1 {
		t.Fatalf("expected run 1, got %d", got)
	}
	mch.meshsyncMutex.Lock()
	firstHandler := mch.ctxMeshsyncDataHandler
	mch.meshsyncMutex.Unlock()
	if firstHandler == nil {
		t.Fatal("expected firstHandler to be attached")
	}

	// Corrupt the kubeconfig input so embeddedRunInputs fails during reconcile.
	badCtx := k8sCtx
	badCtx.Cluster = map[string]interface{}{
		"name":    "broken-cluster",
		"cluster": failingYAMLMarshaler{},
	}
	mch.SetMeshsyncDeploymentMode(connections.MeshsyncDeploymentModeEmbedded).
		SetMeshsyncSessionEpoch(1).
		AddMeshsyncDataHandlers(ctx, badCtx, userID, sysID, nil)

	select {
	case stopped := <-libStopped:
		if stopped != 1 {
			t.Fatalf("expected run 1 to stop on input error, got %d", stopped)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for run 1 to stop on input error")
	}
	select {
	case <-firstHandler.stopSignal():
	default:
		t.Fatal("expected firstHandler to be stopped on input error")
	}
	if got := libRuns.Load(); got != 1 {
		t.Fatalf("expected no replacement run when inputs are invalid, got runs=%d", got)
	}
	mch.meshsyncMutex.Lock()
	handlerAfterErr := mch.ctxMeshsyncDataHandler
	mch.meshsyncMutex.Unlock()
	if handlerAfterErr != nil {
		t.Fatal("expected ctxMeshsyncDataHandler to be cleared after input error retirement")
	}
}

func TestAddMeshsyncDataHandlers_RedriveLifecycleAndInputs(t *testing.T) {
	newHelper := func(t *testing.T) *MesheryControllersHelper {
		t.Helper()
		db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
		if err != nil {
			t.Fatalf("failed to open in-memory database: %v", err)
		}
		mch := newTestControllersHelper(t)
		mch.dbHandler = &database.Handler{DB: db}
		mch.hostCluster = newHostCluster("", "", nil)
		mch.brokerRecheckInterval = time.Hour
		mch.brokerStaleAfter = time.Minute
		return mch
	}

	t.Run("disconnect_cancels_pending_redrive_without_resurrection", func(t *testing.T) {
		mch := newHelper(t)
		var libRuns atomic.Int32
		libStarted := make(chan int32, 4)
		libStopped := make(chan int32, 4)
		releaseRun1 := make(chan struct{})

		mch.runLibMeshsync = func(ctx context.Context, _ logger.Handler, _ ...libmeshsync.OptionsSetter) error {
			n := libRuns.Add(1)
			libStarted <- n
			if n == 1 {
				<-releaseRun1
			} else {
				<-ctx.Done()
			}
			libStopped <- n
			return nil
		}

		k8sCtx := reachableK8sContext()
		k8sCtx.ConnectionID = uuid.Must(uuid.NewV4()).String()
		userID := core.Uuid(uuid.Must(uuid.NewV4()))
		sysID := core.Uuid(uuid.Must(uuid.NewV4()))
		ctx := context.Background()

		mch.SetMeshsyncDeploymentMode(connections.MeshsyncDeploymentModeEmbedded).
			SetMeshsyncSessionEpoch(1).
			AddMeshsyncDataHandlers(ctx, k8sCtx, userID, sysID, nil)
		if got := <-libStarted; got != 1 {
			t.Fatalf("expected run 1, got %d", got)
		}

		mch.SetMeshsyncSessionEpoch(2).
			AddMeshsyncDataHandlers(ctx, k8sCtx, userID, sysID, nil)

		mch.meshsyncMutex.Lock()
		pendingDone := mch.pendingRetiredEmbeddedRunDone
		activeBeforeDetach := mch.pendingRetiredRedriveActive
		mch.meshsyncMutex.Unlock()
		if pendingDone == nil || !activeBeforeDetach {
			t.Fatalf("expected pending redrive before detach, done=%v active=%v", pendingDone != nil, activeBeforeDetach)
		}

		mch.DetachFromCluster(ctx, NewOperatorTracker(false), k8sCtx)

		mch.meshsyncMutex.Lock()
		activeAfterDetach := mch.pendingRetiredRedriveActive
		pendingAfterDetach := mch.pendingRetiredEmbeddedRunDone
		argsAfterDetach := mch.pendingRetiredRedrive
		mch.meshsyncMutex.Unlock()
		if !activeAfterDetach || argsAfterDetach != nil {
			t.Fatalf("expected detach to clear redrive args while keeping single waiter active, active=%v args=%v", activeAfterDetach, argsAfterDetach != nil)
		}
		if pendingAfterDetach != pendingDone {
			t.Fatal("expected detach to keep pendingRetiredEmbeddedRunDone until run 1 exits")
		}

		close(releaseRun1)
		select {
		case stopped := <-libStopped:
			if stopped != 1 {
				t.Fatalf("expected run 1 to stop, got %d", stopped)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for run 1 to exit")
		}
		select {
		case <-pendingDone:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for pendingDone to close")
		}

		select {
		case started := <-libStarted:
			t.Fatalf("expected no resurrected run after detach, got run %d", started)
		case <-time.After(100 * time.Millisecond):
		}

		mch.meshsyncMutex.Lock()
		handler := mch.ctxMeshsyncDataHandler
		mch.meshsyncMutex.Unlock()
		if handler != nil {
			t.Fatal("expected no handler attached after detach")
		}
	})

	t.Run("restart_and_refresh_redrive_preserves_token_and_latest_inputs", func(t *testing.T) {
		mch := newHelper(t)
		var libRuns atomic.Int32
		libStarted := make(chan int32, 4)
		libStopped := make(chan int32, 4)
		releaseRun1 := make(chan struct{})

		mch.runLibMeshsync = func(ctx context.Context, _ logger.Handler, _ ...libmeshsync.OptionsSetter) error {
			n := libRuns.Add(1)
			libStarted <- n
			if n == 1 {
				<-releaseRun1
			} else {
				<-ctx.Done()
			}
			libStopped <- n
			return nil
		}

		k8sCtx1 := reachableK8sContext()
		k8sCtx1.ConnectionID = uuid.Must(uuid.NewV4()).String()
		k8sCtx1.Auth = map[string]interface{}{"name": "test-user", "user": map[string]interface{}{"token": "kube-v1"}}
		k8sCtx2 := k8sCtx1
		k8sCtx2.Auth = map[string]interface{}{"name": "test-user", "user": map[string]interface{}{"token": "kube-v2"}}
		k8sCtx3 := k8sCtx1
		k8sCtx3.Auth = map[string]interface{}{"name": "test-user", "user": map[string]interface{}{"token": "kube-v3"}}

		userID := core.Uuid(uuid.Must(uuid.NewV4()))
		sysID := core.Uuid(uuid.Must(uuid.NewV4()))
		ctx1 := context.WithValue(context.Background(), TokenCtxKey, "token-stale")
		ctx2 := context.WithValue(context.Background(), TokenCtxKey, "token-restarted")
		ctx3 := context.WithValue(context.Background(), TokenCtxKey, "token-latest")

		_, _, sig1, err := mch.embeddedRunInputs(k8sCtx1, userID)
		if err != nil {
			t.Fatalf("unexpected embeddedRunInputs error for k8sCtx1: %v", err)
		}
		_, _, sig3, err := mch.embeddedRunInputs(k8sCtx3, userID)
		if err != nil {
			t.Fatalf("unexpected embeddedRunInputs error for k8sCtx3: %v", err)
		}

		mch.SetMeshsyncDeploymentMode(connections.MeshsyncDeploymentModeEmbedded).
			SetMeshsyncSessionEpoch(1).
			AddMeshsyncDataHandlers(ctx1, k8sCtx1, userID, sysID, nil)
		if got := <-libStarted; got != 1 {
			t.Fatalf("expected run 1, got %d", got)
		}

		mch.SetMeshsyncSessionEpoch(2).
			AddMeshsyncDataHandlers(ctx1, k8sCtx1, userID, sysID, nil)

		if attached := mch.RestartMeshSyncDataHandlers(ctx2, k8sCtx2, nil, userID, sysID, nil); attached {
			t.Fatal("expected RestartMeshSyncDataHandlers to report false while prior run is exiting")
		}
		mch.AddMeshsyncDataHandlers(ctx3, k8sCtx3, userID, sysID, nil)

		close(releaseRun1)
		select {
		case stopped := <-libStopped:
			if stopped != 1 {
				t.Fatalf("expected run 1 to stop, got %d", stopped)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for run 1 to exit")
		}
		select {
		case started := <-libStarted:
			if started != 2 {
				t.Fatalf("expected run 2 from redrive, got %d", started)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for run 2 from redrive")
		}

		mch.meshsyncMutex.Lock()
		handler := mch.ctxMeshsyncDataHandler
		sig := mch.embeddedRunSignature
		mch.meshsyncMutex.Unlock()
		if handler == nil {
			t.Fatal("expected handler attached after redrive")
		}
		if handler.Token != "token-latest" {
			t.Fatalf("expected redriven handler token %q, got %q", "token-latest", handler.Token)
		}
		if sig != sig3 || sig == sig1 {
			t.Fatalf("expected redriven signature %q (distinct from %q), got %q", sig3, sig1, sig)
		}

		mch.RemoveMeshSyncDataHandler(ctx3, k8sCtx3.ID)
		<-libStopped
	})

	t.Run("stale_generation_does_not_clobber_newer_active_flag", func(t *testing.T) {
		mch := newHelper(t)
		var libRuns atomic.Int32
		libStarted := make(chan int32, 4)
		libStopped := make(chan int32, 4)
		releaseRun1 := make(chan struct{})
		releaseRun2 := make(chan struct{})

		mch.runLibMeshsync = func(ctx context.Context, _ logger.Handler, _ ...libmeshsync.OptionsSetter) error {
			n := libRuns.Add(1)
			libStarted <- n
			switch n {
			case 1:
				<-releaseRun1
			case 2:
				<-releaseRun2
			default:
				<-ctx.Done()
			}
			libStopped <- n
			return nil
		}

		k8sCtx := reachableK8sContext()
		k8sCtx.ConnectionID = uuid.Must(uuid.NewV4()).String()
		userID := core.Uuid(uuid.Must(uuid.NewV4()))
		sysID := core.Uuid(uuid.Must(uuid.NewV4()))
		ctx := context.Background()

		mch.SetMeshsyncDeploymentMode(connections.MeshsyncDeploymentModeEmbedded).
			SetMeshsyncSessionEpoch(1).
			AddMeshsyncDataHandlers(ctx, k8sCtx, userID, sysID, nil)
		if got := <-libStarted; got != 1 {
			t.Fatalf("expected run 1, got %d", got)
		}

		mch.SetMeshsyncSessionEpoch(2).
			AddMeshsyncDataHandlers(ctx, k8sCtx, userID, sysID, nil)

		mch.meshsyncMutex.Lock()
		done1 := mch.pendingRetiredEmbeddedRunDone
		mch.meshsyncMutex.Unlock()
		if done1 == nil {
			t.Fatal("expected pendingRetiredEmbeddedRunDone for run 1")
		}

		mch.lifecycleMu.Lock()
		close(releaseRun1)
		select {
		case stopped := <-libStopped:
			if stopped != 1 {
				t.Fatalf("expected run 1 to stop, got %d", stopped)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for run 1 to exit")
		}
		select {
		case <-done1:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for done1 to close")
		}

		mch.AddMeshsyncDataHandlers(ctx, k8sCtx, userID, sysID, nil)
		if got := <-libStarted; got != 2 {
			t.Fatalf("expected run 2, got %d", got)
		}
		mch.SetMeshsyncSessionEpoch(3).
			AddMeshsyncDataHandlers(ctx, k8sCtx, userID, sysID, nil)

		mch.meshsyncMutex.Lock()
		done2 := mch.pendingRetiredEmbeddedRunDone
		activeBefore := mch.pendingRetiredRedriveActive
		mch.meshsyncMutex.Unlock()
		if done2 == nil || !activeBefore {
			mch.lifecycleMu.Unlock()
			t.Fatalf("expected pending redrive for run 2, done2=%v active=%v", done2 != nil, activeBefore)
		}

		mch.lifecycleMu.Unlock()
		time.Sleep(100 * time.Millisecond)

		mch.meshsyncMutex.Lock()
		activeAfter := mch.pendingRetiredRedriveActive
		doneAfter := mch.pendingRetiredEmbeddedRunDone
		mch.meshsyncMutex.Unlock()
		if !activeAfter || doneAfter != done2 {
			t.Fatalf("expected stale redrive not to clobber run 2 redrive, active=%v sameDone=%v", activeAfter, doneAfter == done2)
		}

		close(releaseRun2)
		select {
		case stopped := <-libStopped:
			if stopped != 2 {
				t.Fatalf("expected run 2 to stop, got %d", stopped)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for run 2 to exit")
		}
		select {
		case started := <-libStarted:
			if started != 3 {
				t.Fatalf("expected run 3, got %d", started)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for run 3")
		}

		mch.RemoveMeshSyncDataHandler(ctx, k8sCtx.ID)
		<-libStopped
	})

	t.Run("cancelled_lifecycle_skips_redrive_before_detach", func(t *testing.T) {
		mch := newHelper(t)
		var libRuns atomic.Int32
		libStarted := make(chan int32, 4)
		libStopped := make(chan int32, 4)
		releaseRun1 := make(chan struct{})

		mch.runLibMeshsync = func(ctx context.Context, _ logger.Handler, _ ...libmeshsync.OptionsSetter) error {
			n := libRuns.Add(1)
			libStarted <- n
			if n == 1 {
				<-releaseRun1
			} else {
				<-ctx.Done()
			}
			libStopped <- n
			return nil
		}

		k8sCtx := reachableK8sContext()
		k8sCtx.ConnectionID = uuid.Must(uuid.NewV4()).String()
		userID := core.Uuid(uuid.Must(uuid.NewV4()))
		sysID := core.Uuid(uuid.Must(uuid.NewV4()))
		lifecycleCtx, cancelLifecycle := context.WithCancel(context.Background())
		reqCtx := WithLifecycleContext(context.WithValue(context.Background(), TokenCtxKey, "token-live"), lifecycleCtx)

		mch.SetMeshsyncDeploymentMode(connections.MeshsyncDeploymentModeEmbedded).
			SetMeshsyncSessionEpoch(1).
			AddMeshsyncDataHandlers(reqCtx, k8sCtx, userID, sysID, nil)
		if got := <-libStarted; got != 1 {
			t.Fatalf("expected run 1, got %d", got)
		}

		mch.SetMeshsyncSessionEpoch(2).
			AddMeshsyncDataHandlers(reqCtx, k8sCtx, userID, sysID, nil)

		mch.meshsyncMutex.Lock()
		pendingDone := mch.pendingRetiredEmbeddedRunDone
		mch.meshsyncMutex.Unlock()
		if pendingDone == nil {
			t.Fatal("expected pendingRetiredEmbeddedRunDone for run 1")
		}

		cancelLifecycle()
		close(releaseRun1)
		select {
		case stopped := <-libStopped:
			if stopped != 1 {
				t.Fatalf("expected run 1 to stop, got %d", stopped)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for run 1 to exit")
		}
		select {
		case <-pendingDone:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for pendingDone to close")
		}

		select {
		case started := <-libStarted:
			t.Fatalf("expected cancelled lifecycle to skip redrive, got run %d", started)
		case <-time.After(100 * time.Millisecond):
		}

		mch.meshsyncMutex.Lock()
		handler := mch.ctxMeshsyncDataHandler
		pendingAfter := mch.pendingRetiredEmbeddedRunDone
		activeAfter := mch.pendingRetiredRedriveActive
		mch.meshsyncMutex.Unlock()
		if handler != nil {
			t.Fatal("expected no handler attached after lifecycle cancellation")
		}
		if pendingAfter != nil || activeAfter {
			t.Fatalf("expected pending state cleared after waiter exit, pending=%v active=%v", pendingAfter != nil, activeAfter)
		}
	})

	t.Run("stale_cancelled_caller_does_not_wipe_live_redrive", func(t *testing.T) {
		mch := newHelper(t)
		var libRuns atomic.Int32
		libStarted := make(chan int32, 4)
		libStopped := make(chan int32, 4)
		releaseRun1 := make(chan struct{})

		mch.runLibMeshsync = func(ctx context.Context, _ logger.Handler, _ ...libmeshsync.OptionsSetter) error {
			n := libRuns.Add(1)
			libStarted <- n
			if n == 1 {
				<-releaseRun1
			} else {
				<-ctx.Done()
			}
			libStopped <- n
			return nil
		}

		k8sCtx := reachableK8sContext()
		k8sCtx.ConnectionID = uuid.Must(uuid.NewV4()).String()
		userID := core.Uuid(uuid.Must(uuid.NewV4()))
		sysID := core.Uuid(uuid.Must(uuid.NewV4()))

		staleLifecycleCtx, cancelStale := context.WithCancel(context.Background())
		staleCtx := WithLifecycleContext(context.WithValue(context.Background(), TokenCtxKey, "token-stale-epoch1"), staleLifecycleCtx)
		liveLifecycleCtx, cancelLive := context.WithCancel(context.Background())
		defer cancelLive()
		liveCtx := WithLifecycleContext(context.WithValue(context.Background(), TokenCtxKey, "token-live-epoch2"), liveLifecycleCtx)

		mch.SetMeshsyncDeploymentMode(connections.MeshsyncDeploymentModeEmbedded).
			SetMeshsyncSessionEpoch(1).
			AddMeshsyncDataHandlers(staleCtx, k8sCtx, userID, sysID, nil)
		if got := <-libStarted; got != 1 {
			t.Fatalf("expected run 1, got %d", got)
		}

		cancelStale()
		mch.SetMeshsyncSessionEpoch(2).
			AddMeshsyncDataHandlers(liveCtx, k8sCtx, userID, sysID, nil)

		mch.AddMeshsyncDataHandlers(staleCtx, k8sCtx, userID, sysID, nil)

		close(releaseRun1)
		select {
		case stopped := <-libStopped:
			if stopped != 1 {
				t.Fatalf("expected run 1 to stop, got %d", stopped)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for run 1 to exit")
		}
		select {
		case started := <-libStarted:
			if started != 2 {
				t.Fatalf("expected live redrive to start run 2, got %d", started)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for live redrive to start run 2")
		}

		mch.meshsyncMutex.Lock()
		handler := mch.ctxMeshsyncDataHandler
		mch.meshsyncMutex.Unlock()
		if handler == nil || handler.Token != "token-live-epoch2" {
			gotToken := ""
			if handler != nil {
				gotToken = handler.Token
			}
			t.Fatalf("expected live epoch 2 handler token %q, got %q", "token-live-epoch2", gotToken)
		}

		mch.RemoveMeshSyncDataHandler(liveCtx, k8sCtx.ID)
		<-libStopped
	})

	t.Run("stale_cancelled_caller_does_not_retire_live_handler", func(t *testing.T) {
		mch := newHelper(t)
		var libRuns atomic.Int32
		libStarted := make(chan int32, 4)
		libStopped := make(chan int32, 4)

		mch.runLibMeshsync = func(ctx context.Context, _ logger.Handler, _ ...libmeshsync.OptionsSetter) error {
			n := libRuns.Add(1)
			libStarted <- n
			<-ctx.Done()
			libStopped <- n
			return nil
		}

		k8sCtxLive := reachableK8sContext()
		k8sCtxLive.ConnectionID = uuid.Must(uuid.NewV4()).String()
		k8sCtxLive.Auth = map[string]interface{}{"name": "test-user", "user": map[string]interface{}{"token": "kube-live"}}
		k8sCtxStale := k8sCtxLive
		k8sCtxStale.Auth = map[string]interface{}{"name": "test-user", "user": map[string]interface{}{"token": "kube-stale"}}

		userID := core.Uuid(uuid.Must(uuid.NewV4()))
		sysID := core.Uuid(uuid.Must(uuid.NewV4()))
		liveLifecycleCtx, cancelLive := context.WithCancel(context.Background())
		defer cancelLive()
		liveCtx := WithLifecycleContext(context.WithValue(context.Background(), TokenCtxKey, "token-live"), liveLifecycleCtx)
		staleLifecycleCtx, cancelStale := context.WithCancel(context.Background())
		cancelStale()
		staleCtx := WithLifecycleContext(context.WithValue(context.Background(), TokenCtxKey, "token-stale"), staleLifecycleCtx)

		mch.SetMeshsyncDeploymentMode(connections.MeshsyncDeploymentModeEmbedded).
			SetMeshsyncSessionEpoch(2).
			AddMeshsyncDataHandlers(liveCtx, k8sCtxLive, userID, sysID, nil)
		if got := <-libStarted; got != 1 {
			t.Fatalf("expected run 1, got %d", got)
		}

		mch.meshsyncMutex.Lock()
		liveHandler := mch.ctxMeshsyncDataHandler
		liveSig := mch.embeddedRunSignature
		mch.meshsyncMutex.Unlock()

		mch.SetMeshsyncSessionEpoch(1).
			AddMeshsyncDataHandlers(staleCtx, k8sCtxStale, userID, sysID, nil)
		if restarted := mch.RestartMeshSyncDataHandlers(staleCtx, k8sCtxStale, nil, userID, sysID, nil); restarted {
			t.Fatal("expected RestartMeshSyncDataHandlers with cancelled lifecycle to return false")
		}

		mch.meshsyncMutex.Lock()
		handlerAfter := mch.ctxMeshsyncDataHandler
		sigAfter := mch.embeddedRunSignature
		mch.meshsyncMutex.Unlock()
		if handlerAfter != liveHandler || sigAfter != liveSig || libRuns.Load() != 1 {
			t.Fatalf("expected live handler untouched, sameHandler=%v sameSig=%v runs=%d", handlerAfter == liveHandler, sigAfter == liveSig, libRuns.Load())
		}
		select {
		case stopped := <-libStopped:
			t.Fatalf("expected live run 1 not to be stopped by stale cancelled caller, got %d", stopped)
		default:
		}

		mch.RemoveMeshSyncDataHandler(liveCtx, k8sCtxLive.ID)
		<-libStopped
	})
}

// A routine sync (same session epoch, same kubeconfig and filters) must not
// restart the embedded run just because a different authorized user triggered
// it. The user is kept for handler attribution but is not part of the
// retention signature.
func TestAddMeshsyncDataHandlers_RoutineSyncByDifferentUserKeepsEmbeddedHandler(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	mch := newTestControllersHelper(t)
	mch.dbHandler = &database.Handler{DB: db}
	mch.hostCluster = newHostCluster("", "", nil)
	mch.brokerRecheckInterval = time.Hour
	mch.brokerStaleAfter = time.Minute

	var libRuns atomic.Int32
	libStarted := make(chan int32, 4)
	libStopped := make(chan int32, 4)
	mch.runLibMeshsync = func(ctx context.Context, _ logger.Handler, _ ...libmeshsync.OptionsSetter) error {
		n := libRuns.Add(1)
		libStarted <- n
		<-ctx.Done()
		libStopped <- n
		return nil
	}

	k8sCtx := reachableK8sContext()
	k8sCtx.ConnectionID = uuid.Must(uuid.NewV4()).String()
	userA := core.Uuid(uuid.Must(uuid.NewV4()))
	userB := core.Uuid(uuid.Must(uuid.NewV4()))
	sysID := core.Uuid(uuid.Must(uuid.NewV4()))
	ctx := context.Background()

	mch.SetMeshsyncDeploymentMode(connections.MeshsyncDeploymentModeEmbedded).
		SetMeshsyncSessionEpoch(1).
		AddMeshsyncDataHandlers(ctx, k8sCtx, userA, sysID, nil)
	if got := <-libStarted; got != 1 {
		t.Fatalf("expected run 1, got %d", got)
	}
	mch.meshsyncMutex.Lock()
	firstHandler := mch.ctxMeshsyncDataHandler
	firstSig := mch.embeddedRunSignature
	mch.meshsyncMutex.Unlock()

	// The signature itself must not depend on who asked.
	_, _, sigB, err := mch.embeddedRunInputs(k8sCtx, userB)
	if err != nil {
		t.Fatalf("unexpected embeddedRunInputs error: %v", err)
	}
	if sigB != firstSig {
		t.Fatalf("expected the signature to ignore the user, got %q and %q", firstSig, sigB)
	}

	// Alternating users syncing a connected connection keep the same run.
	mch.AddMeshsyncDataHandlers(ctx, k8sCtx, userB, sysID, nil)
	mch.AddMeshsyncDataHandlers(ctx, k8sCtx, userA, sysID, nil)
	mch.AddMeshsyncDataHandlers(ctx, k8sCtx, userB, sysID, nil)

	select {
	case n := <-libStarted:
		t.Fatalf("expected no restart for a routine sync by another user, got run %d", n)
	case n := <-libStopped:
		t.Fatalf("expected the run to keep running for a routine sync by another user, run %d stopped", n)
	case <-time.After(100 * time.Millisecond):
	}
	mch.meshsyncMutex.Lock()
	handler := mch.ctxMeshsyncDataHandler
	sig := mch.embeddedRunSignature
	mch.meshsyncMutex.Unlock()
	if handler != firstHandler {
		t.Fatal("expected the original handler to stay attached")
	}
	if sig != firstSig {
		t.Fatalf("expected the signature to stay %q, got %q", firstSig, sig)
	}
	if got := libRuns.Load(); got != 1 {
		t.Fatalf("expected one embedded run, got %d", got)
	}

	mch.RemoveMeshSyncDataHandler(ctx, k8sCtx.ID)
	<-libStopped
}

// A connect pass whose lifecycle context is already cancelled must not move the
// session epoch: a live handler attached by a newer lifecycle is compared
// against it, so advancing it would make the next routine sync retire a healthy
// run.
func TestAttachClusterAtEpoch_CancelledLifecycleLeavesEpochUnchanged(t *testing.T) {
	mch := newTestControllersHelper(t)
	mch.SetMeshsyncSessionEpoch(2)

	lifecycleCtx, cancel := context.WithCancel(context.Background())
	cancel()
	ctx := WithLifecycleContext(context.Background(), lifecycleCtx)

	k8sCtx := reachableK8sContext()
	userID := core.Uuid(uuid.Must(uuid.NewV4()))
	sysID := core.Uuid(uuid.Must(uuid.NewV4()))
	mch.AttachClusterAtEpoch(ctx, nil, k8sCtx, nil, true, connections.MeshsyncDeploymentModeEmbedded, 1, userID, sysID, nil)

	mch.meshsyncMutex.Lock()
	got := mch.meshsyncSessionEpoch
	mch.meshsyncMutex.Unlock()
	if got != 2 {
		t.Fatalf("expected a cancelled lifecycle to leave the session epoch at 2, got %d", got)
	}
}

func TestAttachClusterAtEpoch_UnresolvedConfigPreservesLiveMode(t *testing.T) {
	newHelperWithDB := func(t *testing.T) *MesheryControllersHelper {
		t.Helper()
		db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
		if err != nil {
			t.Fatalf("failed to open in-memory database: %v", err)
		}
		mch := newTestControllersHelper(t)
		mch.dbHandler = &database.Handler{DB: db}
		return mch
	}

	t.Run("keeps_live_embedded_mode", func(t *testing.T) {
		mch := newHelperWithDB(t)
		var libRuns atomic.Int32
		libStarted := make(chan int32, 4)
		libStopped := make(chan int32, 4)
		mch.SetLibMeshsyncRunner(func(ctx context.Context, _ logger.Handler, _ ...libmeshsync.OptionsSetter) error {
			n := libRuns.Add(1)
			libStarted <- n
			<-ctx.Done()
			libStopped <- n
			return nil
		})

		k8sCtx := reachableK8sContext()
		k8sCtx.ConnectionID = uuid.Must(uuid.NewV4()).String()
		userID := core.Uuid(uuid.Must(uuid.NewV4()))
		sysID := core.Uuid(uuid.Must(uuid.NewV4()))
		ot := NewOperatorTracker(true)
		ctx := context.Background()
		cfg := &controllersconfig.MesheryControllersConfig{
			Meshsync: &controllersconfig.MeshSyncConfig{
				OutputNamespaces: []string{"default"},
			},
		}

		mch.AttachClusterAtEpoch(ctx, ot, k8sCtx, cfg, true, connections.MeshsyncDeploymentModeEmbedded, 1, userID, sysID, nil)
		if got := <-libStarted; got != 1 {
			t.Fatalf("expected run 1 to start, got %d", got)
		}
		mch.meshsyncMutex.Lock()
		firstHandler := mch.ctxMeshsyncDataHandler
		mch.meshsyncMutex.Unlock()

		mch.AttachClusterAtEpoch(ctx, ot, k8sCtx, nil, false, connections.MeshsyncDeploymentModeOperator, 1, userID, sysID, nil)

		if got := mch.GetMeshsyncDeploymentMode(); got != connections.MeshsyncDeploymentModeEmbedded {
			t.Fatalf("expected live embedded mode to be preserved, got %q", got)
		}
		gotCfg := mch.getControllersConfig()
		if gotCfg == nil || gotCfg.Meshsync == nil || len(gotCfg.Meshsync.OutputNamespaces) != 1 || gotCfg.Meshsync.OutputNamespaces[0] != "default" {
			t.Fatalf("expected outputNamespaces filter to be preserved, got %+v", gotCfg)
		}
		select {
		case n := <-libStarted:
			t.Fatalf("expected no restart on unresolved config, got run %d", n)
		case n := <-libStopped:
			t.Fatalf("expected run 1 to stay running on unresolved config, run %d stopped", n)
		case <-time.After(100 * time.Millisecond):
		}
		mch.meshsyncMutex.Lock()
		afterHandler := mch.ctxMeshsyncDataHandler
		afterMode := mch.ctxMeshsyncDataHandlerMode
		mch.meshsyncMutex.Unlock()
		if afterHandler != firstHandler {
			t.Fatal("expected the original embedded handler to stay attached")
		}
		if afterMode != connections.MeshsyncDeploymentModeEmbedded {
			t.Fatalf("expected handler mode embedded, got %q", afterMode)
		}

		mch.RemoveMeshSyncDataHandler(ctx, k8sCtx.ID)
		<-libStopped
	})

	t.Run("keeps_live_operator_mode", func(t *testing.T) {
		mch := newHelperWithDB(t)
		mch.hostCluster = newHostCluster("", "", nil)
		mch.brokerRecheckInterval = time.Hour
		mch.brokerStaleAfter = time.Minute

		broker := &liveBroker{endpoint: oldBrokerEndpoint, token: "old-token", acceptedToken: "old-token"}
		broker.setUp(true)
		mch.ctxControllerHandlers = map[MesheryController]controllers.IMesheryController{MesheryBroker: broker}
		mch.brokerReachable = broker.answers
		dialer := &brokerDialer{acceptToken: broker.accepts}
		mch.newBrokerConnection = dialer.dial

		var libRuns atomic.Int32
		mch.SetLibMeshsyncRunner(func(ctx context.Context, _ logger.Handler, _ ...libmeshsync.OptionsSetter) error {
			libRuns.Add(1)
			<-ctx.Done()
			return nil
		})

		k8sCtx := reachableK8sContext()
		k8sCtx.ConnectionID = uuid.Must(uuid.NewV4()).String()
		userID := core.Uuid(uuid.Must(uuid.NewV4()))
		sysID := core.Uuid(uuid.Must(uuid.NewV4()))
		ot := NewOperatorTracker(true)
		ctx := context.Background()

		mch.SetMeshsyncDeploymentMode(connections.MeshsyncDeploymentModeOperator).
			AddMeshsyncDataHandlers(ctx, k8sCtx, userID, sysID, nil)
		conns := dialer.opened()
		if len(conns) != 1 || conns[0].isClosed() {
			t.Fatalf("expected 1 open operator broker connection, got %d", len(conns))
		}
		mch.meshsyncMutex.Lock()
		firstHandler := mch.ctxMeshsyncDataHandler
		mch.meshsyncMutex.Unlock()

		mch.AttachClusterAtEpoch(ctx, ot, k8sCtx, nil, false, connections.MeshsyncDeploymentModeEmbedded, 0, userID, sysID, nil)

		if got := mch.GetMeshsyncDeploymentMode(); got != connections.MeshsyncDeploymentModeOperator {
			t.Fatalf("expected live operator mode to be preserved, got %q", got)
		}
		if conns[0].isClosed() {
			t.Fatal("expected live operator broker connection to stay open")
		}
		if got := libRuns.Load(); got != 0 {
			t.Fatalf("expected no embedded run to start, got %d", got)
		}
		mch.meshsyncMutex.Lock()
		afterHandler := mch.ctxMeshsyncDataHandler
		afterMode := mch.ctxMeshsyncDataHandlerMode
		mch.meshsyncMutex.Unlock()
		if afterHandler != firstHandler {
			t.Fatal("expected the original operator handler to stay attached")
		}
		if afterMode != connections.MeshsyncDeploymentModeOperator {
			t.Fatalf("expected handler mode operator, got %q", afterMode)
		}

		mch.RemoveMeshSyncDataHandler(ctx, k8sCtx.ID)
	})

	t.Run("keeps_embedded_mode_while_prior_run_is_exiting", func(t *testing.T) {
		mch := newHelperWithDB(t)
		libStarted := make(chan int32, 2)
		libStopped := make(chan int32, 2)
		var libRuns atomic.Int32
		mch.SetLibMeshsyncRunner(func(ctx context.Context, _ logger.Handler, _ ...libmeshsync.OptionsSetter) error {
			n := libRuns.Add(1)
			libStarted <- n
			<-ctx.Done()
			libStopped <- n
			return nil
		})

		openDone := make(chan struct{})
		mch.SetMeshsyncDeploymentMode(connections.MeshsyncDeploymentModeEmbedded)
		mch.meshsyncMutex.Lock()
		mch.pendingRetiredEmbeddedRunDone = openDone
		mch.meshsyncMutex.Unlock()

		k8sCtx := reachableK8sContext()
		k8sCtx.ConnectionID = uuid.Must(uuid.NewV4()).String()
		userID := core.Uuid(uuid.Must(uuid.NewV4()))
		sysID := core.Uuid(uuid.Must(uuid.NewV4()))
		ot := NewOperatorTracker(true)
		ctx := context.Background()

		mch.AttachClusterAtEpoch(ctx, ot, k8sCtx, nil, false, connections.MeshsyncDeploymentModeOperator, 1, userID, sysID, nil)

		if got := mch.GetMeshsyncDeploymentMode(); got != connections.MeshsyncDeploymentModeEmbedded {
			t.Fatalf("expected embedded mode to be preserved while prior run exits, got %q", got)
		}
		mch.meshsyncMutex.Lock()
		handlerBeforeExit := mch.ctxMeshsyncDataHandler
		mch.meshsyncMutex.Unlock()
		if handlerBeforeExit != nil {
			t.Fatal("expected deferred restart not to attach a handler before prior run exits")
		}

		close(openDone)
		select {
		case got := <-libStarted:
			if got != 1 {
				t.Fatalf("expected deferred embedded run 1 to start after exit, got %d", got)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for deferred embedded run to start after prior run exited")
		}

		mch.RemoveMeshSyncDataHandler(ctx, k8sCtx.ID)
		<-libStopped
	})

	t.Run("uses_fallback_mode_on_initial_connect", func(t *testing.T) {
		mch := newHelperWithDB(t)
		libStarted := make(chan int32, 2)
		libStopped := make(chan int32, 2)
		var libRuns atomic.Int32
		mch.SetLibMeshsyncRunner(func(ctx context.Context, _ logger.Handler, _ ...libmeshsync.OptionsSetter) error {
			n := libRuns.Add(1)
			libStarted <- n
			<-ctx.Done()
			libStopped <- n
			return nil
		})

		k8sCtx := reachableK8sContext()
		k8sCtx.ConnectionID = uuid.Must(uuid.NewV4()).String()
		userID := core.Uuid(uuid.Must(uuid.NewV4()))
		sysID := core.Uuid(uuid.Must(uuid.NewV4()))
		ot := NewOperatorTracker(true)
		ctx := context.Background()

		mch.AttachClusterAtEpoch(ctx, ot, k8sCtx, nil, false, connections.MeshsyncDeploymentModeEmbedded, 1, userID, sysID, nil)

		if got := mch.GetMeshsyncDeploymentMode(); got != connections.MeshsyncDeploymentModeEmbedded {
			t.Fatalf("expected initial connect to use fallback mode embedded, got %q", got)
		}
		select {
		case got := <-libStarted:
			if got != 1 {
				t.Fatalf("expected embedded run 1 to start on initial connect, got %d", got)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for embedded run 1 on initial connect")
		}

		mch.RemoveMeshSyncDataHandler(ctx, k8sCtx.ID)
		<-libStopped
	})

	t.Run("keeps_operator_mode_when_handler_not_attached_yet", func(t *testing.T) {
		mch := newHelperWithDB(t)
		var libRuns atomic.Int32
		mch.SetLibMeshsyncRunner(func(ctx context.Context, _ logger.Handler, _ ...libmeshsync.OptionsSetter) error {
			libRuns.Add(1)
			<-ctx.Done()
			return nil
		})

		k8sCtx := reachableK8sContext()
		k8sCtx.ConnectionID = uuid.Must(uuid.NewV4()).String()
		userID := core.Uuid(uuid.Must(uuid.NewV4()))
		sysID := core.Uuid(uuid.Must(uuid.NewV4()))
		ot := NewOperatorTracker(true)
		ctx := context.Background()

		mch.SetMeshsyncDeploymentMode(connections.MeshsyncDeploymentModeOperator)
		mch.AttachClusterAtEpoch(ctx, ot, k8sCtx, nil, false, connections.MeshsyncDeploymentModeEmbedded, 1, userID, sysID, nil)

		if got := mch.GetMeshsyncDeploymentMode(); got != connections.MeshsyncDeploymentModeOperator {
			t.Fatalf("expected operator mode to be preserved without an attached handler, got %q", got)
		}
		if got := libRuns.Load(); got != 0 {
			t.Fatalf("expected no embedded run to start, got %d", got)
		}
	})

	t.Run("keeps_embedded_mode_after_handler_removed", func(t *testing.T) {
		mch := newHelperWithDB(t)
		var libRuns atomic.Int32
		libStarted := make(chan int32, 4)
		libStopped := make(chan int32, 4)
		mch.SetLibMeshsyncRunner(func(ctx context.Context, _ logger.Handler, _ ...libmeshsync.OptionsSetter) error {
			n := libRuns.Add(1)
			libStarted <- n
			<-ctx.Done()
			libStopped <- n
			return nil
		})

		k8sCtx := reachableK8sContext()
		k8sCtx.ConnectionID = uuid.Must(uuid.NewV4()).String()
		userID := core.Uuid(uuid.Must(uuid.NewV4()))
		sysID := core.Uuid(uuid.Must(uuid.NewV4()))
		ot := NewOperatorTracker(true)
		ctx := context.Background()
		cfg := &controllersconfig.MesheryControllersConfig{
			Meshsync: &controllersconfig.MeshSyncConfig{
				OutputNamespaces: []string{"default"},
			},
		}

		mch.AttachClusterAtEpoch(ctx, ot, k8sCtx, cfg, true, connections.MeshsyncDeploymentModeEmbedded, 1, userID, sysID, nil)
		if got := <-libStarted; got != 1 {
			t.Fatalf("expected run 1 to start, got %d", got)
		}

		mch.RemoveMeshSyncDataHandler(ctx, k8sCtx.ID)
		<-libStopped

		mch.AttachClusterAtEpoch(ctx, ot, k8sCtx, nil, false, connections.MeshsyncDeploymentModeOperator, 2, userID, sysID, nil)

		if got := mch.GetMeshsyncDeploymentMode(); got != connections.MeshsyncDeploymentModeEmbedded {
			t.Fatalf("expected embedded mode to be preserved after clean handler removal, got %q", got)
		}
		gotCfg := mch.getControllersConfig()
		if gotCfg == nil || gotCfg.Meshsync == nil || len(gotCfg.Meshsync.OutputNamespaces) != 1 || gotCfg.Meshsync.OutputNamespaces[0] != "default" {
			t.Fatalf("expected outputNamespaces filter to be preserved, got %+v", gotCfg)
		}
		select {
		case got := <-libStarted:
			if got != 2 {
				t.Fatalf("expected embedded run 2 to start on reconnect, got %d", got)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for embedded run 2 on reconnect")
		}

		mch.RemoveMeshSyncDataHandler(ctx, k8sCtx.ID)
		<-libStopped
	})
}
