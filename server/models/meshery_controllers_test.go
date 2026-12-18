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
