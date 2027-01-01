package kubernetes

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/meshery/meshery/server/models/httputil"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/machines"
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

type mockConnectProvider struct {
	models.Provider
	connection       *connections.Connection
	providerType     models.ProviderType
	onLookup         func()
	lookup           func() (*connections.Connection, error)
	lookupWithStatus func() (*connections.Connection, int, error)
	onSystemEvent    func(events.Event)
}

func (m *mockConnectProvider) GetProviderType() models.ProviderType {
	if m.providerType == "" {
		return models.LocalProviderType
	}
	return m.providerType
}

func (m *mockConnectProvider) GetConnectionByID(token string, id core.Uuid) (*connections.Connection, int, error) {
	if m.lookupWithStatus != nil {
		return m.lookupWithStatus()
	}
	if m.lookup != nil {
		conn, err := m.lookup()
		return conn, 1, err
	}
	if m.onLookup != nil {
		m.onLookup()
	}
	return m.connection, 1, nil
}

func (m *mockConnectProvider) PersistSystemEvent(event events.Event) (models.PersistedEvent, error) {
	if m.onSystemEvent != nil {
		m.onSystemEvent(event)
	}
	return models.PersistedEvent{}, nil
}

// TestConnectAction_OverlappingConnectAttemptsSerialized verifies that when a
// Connect transition initiates background setup, an overlapping second Connect attempt
// (such as during a retry after database persistence failure while setup is still in flight)
// does not launch a duplicate concurrent setup goroutine.
func TestConnectAction_OverlappingConnectAttemptsSerialized(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to create test logger: %v", err)
	}

	connID := uuid.Must(uuid.NewV4())
	userUUID := core.Uuid(uuid.Must(uuid.NewV4()))

	provider := &mockConnectProvider{
		connection: &connections.Connection{
			ID:   connID,
			Kind: "kubernetes",
		},
	}

	mch := models.NewMesheryControllersHelper(
		log,
		controllers.OperatorDeploymentConfig{},
		nil,
		nil,
		provider,
		nil,
	)

	machinectx := &MachineCtx{
		K8sContext: models.K8sContext{
			ID:           "test-ctx-1",
			Name:         "test-cluster",
			ConnectionID: connID.String(),
		},
		MesheryCtrlsHelper: mch,
		log:                log,
		OperatorTracker:    models.NewOperatorTracker(true),
	}

	ctx := context.Background()
	ctx = context.WithValue(ctx, models.ProviderCtxKey, models.Provider(provider))
	ctx = context.WithValue(ctx, models.TokenCtxKey, "test-token")
	ctx = context.WithValue(ctx, models.UserCtxKey, &models.User{ID: userUUID})

	ca := &ConnectAction{}

	// Manually set setupInProgress to simulate an active in-flight setup from a previous attempt.
	machinectx.setupLock.Lock()
	machinectx.setupInProgress = true
	machinectx.setupLock.Unlock()

	// An overlapping retry while setup is running must return NoOp and queue the retry.
	nextEvent, event, err := ca.Execute(ctx, machinectx, nil)
	if err != nil {
		t.Fatalf("expected overlapping Connect to return nil error, got: %v", err)
	}
	if nextEvent != machines.NoOp {
		t.Fatalf("expected nextEvent NoOp, got %v", nextEvent)
	}
	if event != nil {
		t.Fatalf("expected nil event for overlapping attempt, got: %v", event)
	}

	if !machinectx.IsRetryPending() {
		t.Fatal("expected overlapping Connect to set retryPending to true")
	}

	// Once the first setup finishes and resets the flag, setupInProgress becomes false.
	machinectx.setupLock.Lock()
	machinectx.setupInProgress = false
	machinectx.setupLock.Unlock()

	if machinectx.IsSetupInProgress() {
		t.Fatal("expected setup to be available after in-flight setup clears")
	}
}

// TestConnectAction_ConcurrentConnectAttemptsDoNotRace drives concurrent Connect
// transitions on the same connection machine and verifies that setup in progress guards
// prevent racing setups without panics or data races.
func TestConnectAction_ConcurrentConnectAttemptsDoNotRace(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to create test logger: %v", err)
	}

	connID := uuid.Must(uuid.NewV4())
	userUUID := core.Uuid(uuid.Must(uuid.NewV4()))

	provider := &mockConnectProvider{
		connection: &connections.Connection{
			ID:   connID,
			Kind: "kubernetes",
		},
	}

	mch := models.NewMesheryControllersHelper(
		log,
		controllers.OperatorDeploymentConfig{},
		nil,
		nil,
		provider,
		nil,
	)

	machinectx := &MachineCtx{
		K8sContext: models.K8sContext{
			ID:           "test-ctx-concurrent",
			Name:         "test-cluster-concurrent",
			ConnectionID: connID.String(),
		},
		MesheryCtrlsHelper: mch,
		log:                log,
		OperatorTracker:    models.NewOperatorTracker(true),
	}

	ctx := context.Background()
	ctx = context.WithValue(ctx, models.ProviderCtxKey, models.Provider(provider))
	ctx = context.WithValue(ctx, models.TokenCtxKey, "test-token")
	ctx = context.WithValue(ctx, models.UserCtxKey, &models.User{ID: userUUID})

	ca := &ConnectAction{}

	var wg sync.WaitGroup
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _, _ = ca.Execute(ctx, machinectx, nil)
		}()
	}
	wg.Wait()
}

// TestConnectAction_QueuedRetryAbortsWhenDisconnected verifies that if a connection
// transitions to DISCONNECTED while setup is running with a queued retry, the queued
// retry is canceled and does not re-run connection setup.
func TestConnectAction_QueuedRetryAbortsWhenDisconnected(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to create test logger: %v", err)
	}

	connID := uuid.Must(uuid.NewV4())
	userUUID := core.Uuid(uuid.Must(uuid.NewV4()))

	provider := &mockConnectProvider{
		connection: &connections.Connection{
			ID:     connID,
			Kind:   "kubernetes",
			Status: connections.DISCONNECTED,
		},
	}

	mch := models.NewMesheryControllersHelper(
		log,
		controllers.OperatorDeploymentConfig{},
		nil,
		nil,
		provider,
		nil,
	)

	machinectx := &MachineCtx{
		K8sContext: models.K8sContext{
			ID:           "test-ctx-disconnect",
			Name:         "test-cluster-disconnect",
			ConnectionID: connID.String(),
		},
		MesheryCtrlsHelper: mch,
		log:                log,
		OperatorTracker:    models.NewOperatorTracker(true),
	}

	ctx := context.Background()
	ctx = context.WithValue(ctx, models.ProviderCtxKey, models.Provider(provider))
	ctx = context.WithValue(ctx, models.TokenCtxKey, "test-token")
	ctx = context.WithValue(ctx, models.UserCtxKey, &models.User{ID: userUUID})

	// Manually simulate a queued retry
	machinectx.setupLock.Lock()
	machinectx.retryPending = true
	machinectx.setupLock.Unlock()

	// Execute disconnect
	da := &DisconnectAction{}
	_, _, err = da.Execute(ctx, machinectx, nil)
	if err != nil {
		t.Fatalf("unexpected disconnect error: %v", err)
	}

	if machinectx.IsRetryPending() {
		t.Fatal("expected DisconnectAction to cancel pending retry")
	}

	if !machinectx.IsDisconnected() {
		t.Fatal("expected DisconnectAction to set disconnected flag to true")
	}

	// Also verify helper reports false for disconnected status
	if isConnectionMeantToBeConnected(provider.connection) {
		t.Fatal("expected isConnectionMeantToBeConnected to return false for DISCONNECTED connection")
	}
}

// TestDeleteAction_SetsDisconnectedAndCancelsRetry verifies that DeleteAction marks
// the machine context as disconnected and cancels any pending retry.
func TestDeleteAction_SetsDisconnectedAndCancelsRetry(t *testing.T) {
	connID := uuid.Must(uuid.NewV4())
	machinectx := &MachineCtx{
		K8sContext: models.K8sContext{
			ID:           "test-ctx-delete",
			Name:         "test-cluster-delete",
			ConnectionID: connID.String(),
		},
	}
	machinectx.setupLock.Lock()
	machinectx.retryPending = true
	machinectx.setupLock.Unlock()

	da := &DeleteAction{}
	_, _, err := da.Execute(context.Background(), machinectx, nil)
	if err != nil {
		t.Fatalf("unexpected delete error: %v", err)
	}

	if machinectx.IsRetryPending() {
		t.Fatal("expected DeleteAction to cancel pending retry")
	}

	if !machinectx.IsDisconnected() {
		t.Fatal("expected DeleteAction to set disconnected flag to true")
	}
}

// TestConnectAction_RetryLoopsWhenPending verifies that when setup finishes with
// a retryPending flag set, it loops and executes the second setup pass unless
// disconnected.
func TestConnectAction_RetryLoopsWhenPending(t *testing.T) {
	log, _ := logger.New("test", logger.Options{})
	connID := uuid.Must(uuid.NewV4())
	userUUID := core.Uuid(uuid.Must(uuid.NewV4()))

	provider := &mockConnectProvider{
		connection: &connections.Connection{
			ID:     connID,
			Kind:   "kubernetes",
			Status: connections.CONNECTED,
		},
	}

	mch := models.NewMesheryControllersHelper(
		log,
		controllers.OperatorDeploymentConfig{},
		nil,
		nil,
		provider,
		nil,
	)

	machinectx := &MachineCtx{
		K8sContext: models.K8sContext{
			ID:           "test-ctx-retry-loop",
			Name:         "test-cluster",
			ConnectionID: connID.String(),
		},
		MesheryCtrlsHelper: mch,
		log:                log,
		OperatorTracker:    models.NewOperatorTracker(true),
	}

	ctx := context.Background()
	ctx = context.WithValue(ctx, models.ProviderCtxKey, models.Provider(provider))
	ctx = context.WithValue(ctx, models.TokenCtxKey, "test-token")
	ctx = context.WithValue(ctx, models.UserCtxKey, &models.User{ID: userUUID})

	ca := &ConnectAction{}

	// Execute connect: this launches the background setup goroutine
	_, _, err := ca.Execute(ctx, machinectx, nil)
	if err != nil {
		t.Fatalf("unexpected connect error: %v", err)
	}

	// While it runs (or immediately after), queue a retry
	_, _, _ = ca.Execute(ctx, machinectx, nil)

	// Disconnect should cleanly cancel and prevent further setup
	da := &DisconnectAction{}
	_, _, err = da.Execute(ctx, machinectx, nil)
	if err != nil {
		t.Fatalf("unexpected disconnect error: %v", err)
	}

	if !machinectx.IsDisconnected() {
		t.Fatal("expected machinectx to be disconnected")
	}
	if machinectx.IsRetryPending() {
		t.Fatal("expected pending retry to be canceled by disconnect")
	}
}

// TestConnectAction_ControlledRetryInterleaving verifies that an overlapping Connect
// executes a second setup pass, confirming handler registration and lookup synchronization.
func TestConnectAction_ControlledRetryInterleaving(t *testing.T) {
	log, _ := logger.New("test", logger.Options{})
	connID := uuid.Must(uuid.NewV4())
	userUUID := core.Uuid(uuid.Must(uuid.NewV4()))

	lookupCalled := make(chan struct{}, 1)
	provider := &mockConnectProvider{
		connection: &connections.Connection{
			ID:     connID,
			Kind:   "kubernetes",
			Status: connections.CONNECTED,
		},
		onLookup: func() {
			select {
			case lookupCalled <- struct{}{}:
			default:
			}
		},
	}

	mch := models.NewMesheryControllersHelper(
		log,
		controllers.OperatorDeploymentConfig{},
		nil,
		nil,
		provider,
		nil,
	)

	machinectx := &MachineCtx{
		K8sContext: models.K8sContext{
			ID:           "test-ctx-controlled-retry",
			Name:         "test-cluster",
			ConnectionID: connID.String(),
		},
		MesheryCtrlsHelper: mch,
		log:                log,
		OperatorTracker:    models.NewOperatorTracker(true),
	}

	ctx := context.Background()
	ctx = context.WithValue(ctx, models.ProviderCtxKey, models.Provider(provider))
	ctx = context.WithValue(ctx, models.TokenCtxKey, "test-token")
	ctx = context.WithValue(ctx, models.UserCtxKey, &models.User{ID: userUUID})

	ca := &ConnectAction{}

	// Initial connect starts setup pass 1
	_, _, err := ca.Execute(ctx, machinectx, nil)
	if err != nil {
		t.Fatalf("first connect failed: %v", err)
	}

	// Queue an overlapping retry while pass 1 is in progress
	_, _, err = ca.Execute(ctx, machinectx, nil)
	if err != nil {
		t.Fatalf("second connect failed: %v", err)
	}

	// Verify worker evaluates retryPending and triggers pass 2 lookup check
	select {
	case <-lookupCalled:
		// Passed: worker recognized queued retry and checked eligibility
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for second setup pass lookup")
	}

	// Worker eventually finishes and releases setup ownership
	for i := 0; i < 50; i++ {
		if !machinectx.IsSetupInProgress() {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if machinectx.IsSetupInProgress() {
		t.Fatal("expected setupInProgress to be released once setup completes")
	}
}

// TestConnectAction_DisconnectPreventsSecondSetupPass verifies that when DisconnectAction
// runs while a retry is pending, the second setup pass is aborted and no handlers remain.
func TestConnectAction_DisconnectPreventsSecondSetupPass(t *testing.T) {
	log, _ := logger.New("test", logger.Options{})
	connID := uuid.Must(uuid.NewV4())
	userUUID := core.Uuid(uuid.Must(uuid.NewV4()))

	provider := &mockConnectProvider{
		connection: &connections.Connection{
			ID:     connID,
			Kind:   "kubernetes",
			Status: connections.DISCONNECTED,
		},
	}

	mch := models.NewMesheryControllersHelper(
		log,
		controllers.OperatorDeploymentConfig{},
		nil,
		nil,
		provider,
		nil,
	)

	machinectx := &MachineCtx{
		K8sContext: models.K8sContext{
			ID:           "test-ctx-disconnect-prevent",
			Name:         "test-cluster",
			ConnectionID: connID.String(),
		},
		MesheryCtrlsHelper: mch,
		log:                log,
		OperatorTracker:    models.NewOperatorTracker(true),
	}

	ctx := context.Background()
	ctx = context.WithValue(ctx, models.ProviderCtxKey, models.Provider(provider))
	ctx = context.WithValue(ctx, models.TokenCtxKey, "test-token")
	ctx = context.WithValue(ctx, models.UserCtxKey, &models.User{ID: userUUID})

	ca := &ConnectAction{}

	// Initial connect starts setup
	_, _, _ = ca.Execute(ctx, machinectx, nil)

	// Queue overlapping retry
	_, _, _ = ca.Execute(ctx, machinectx, nil)

	// Disconnect immediately
	da := &DisconnectAction{}
	_, _, err := da.Execute(ctx, machinectx, nil)
	if err != nil {
		t.Fatalf("disconnect failed: %v", err)
	}

	if !machinectx.IsDisconnected() {
		t.Fatal("expected disconnected=true")
	}
	if machinectx.IsRetryPending() {
		t.Fatal("expected retryPending=false after disconnect")
	}

	for i := 0; i < 50; i++ {
		if !machinectx.IsSetupInProgress() {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if machinectx.IsSetupInProgress() {
		t.Fatal("expected setupInProgress=false")
	}
}

func TestConnectAction_LostRetryDuringGetConnectionByID(t *testing.T) {
	cases := []struct {
		name      string
		lookupErr error
	}{
		{
			name: "disconnected_then_reconnected",
		},
		{
			name:      "lookup_error_then_reconnected",
			lookupErr: errors.New("transient lookup error"),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			log, _ := logger.New("test", logger.Options{})
			connID := uuid.Must(uuid.NewV4())
			userUUID := core.Uuid(uuid.Must(uuid.NewV4()))
			systemID := core.Uuid(uuid.Must(uuid.NewV4()))

			connectedConn := &connections.Connection{
				ID:     connID,
				Kind:   "kubernetes",
				Status: connections.CONNECTED,
			}
			disconnectedConn := &connections.Connection{
				ID:     connID,
				Kind:   "kubernetes",
				Status: connections.DISCONNECTED,
			}

			lookupEntered := make(chan struct{}, 1)
			releaseLookup := make(chan struct{})
			var mu sync.Mutex
			var callNum int
			var workerLookups int
			var setupPasses int
			var machinectx *MachineCtx

			provider := &mockConnectProvider{
				lookup: func() (*connections.Connection, error) {
					mu.Lock()
					callNum++
					n := callNum
					if n == 1 {
						machinectx.setupLock.Lock()
						machinectx.retryPending = true
						machinectx.setupLock.Unlock()
						mu.Unlock()
						return connectedConn, nil
					}
					if n == 2 {
						workerLookups++
						mu.Unlock()
						lookupEntered <- struct{}{}
						<-releaseLookup
						if tc.lookupErr != nil {
							return nil, tc.lookupErr
						}
						return disconnectedConn, nil
					}
					if n >= 4 {
						workerLookups++
					}
					mu.Unlock()
					return connectedConn, nil
				},
				onSystemEvent: func(ev events.Event) {
					if ev.Description == "Failed to create Kubernetes client" {
						mu.Lock()
						setupPasses++
						mu.Unlock()
					}
				},
			}

			mch := models.NewMesheryControllersHelper(
				log,
				controllers.OperatorDeploymentConfig{},
				nil, models.NewBroadcaster("test"), provider, &systemID,
			)

			machinectx = &MachineCtx{
				K8sContext: models.K8sContext{
					ID:           "test-ctx-lost-retry",
					Name:         "test-cluster",
					ConnectionID: connID.String(),
				},
				MesheryCtrlsHelper: mch,
				log:                log,
				OperatorTracker:    models.NewOperatorTracker(true),
			}

			ctx := context.Background()
			ctx = context.WithValue(ctx, models.ProviderCtxKey, models.Provider(provider))
			ctx = context.WithValue(ctx, models.TokenCtxKey, "test-token")
			ctx = context.WithValue(ctx, models.UserCtxKey, &models.User{ID: userUUID})

			ca := &ConnectAction{}

			_, _, err := ca.Execute(ctx, machinectx, nil)
			if err != nil {
				t.Fatalf("first connect failed: %v", err)
			}

			select {
			case <-lookupEntered:
			case <-time.After(2 * time.Second):
				t.Fatal("timed out waiting for worker GetConnectionByID")
			}

			_, _, err = ca.Execute(ctx, machinectx, nil)
			if err != nil {
				t.Fatalf("overlapping connect failed: %v", err)
			}
			if !machinectx.IsRetryPending() {
				t.Fatal("expected overlapping ConnectAction to set retryPending = true")
			}

			close(releaseLookup)

			for i := 0; i < 100; i++ {
				if !machinectx.IsSetupInProgress() {
					break
				}
				time.Sleep(10 * time.Millisecond)
			}

			if machinectx.IsSetupInProgress() {
				t.Fatal("expected setupInProgress to be false after worker exits")
			}
			if machinectx.IsRetryPending() {
				t.Fatal("expected retryPending to be false after worker exits")
			}

			mu.Lock()
			gotLookups := workerLookups
			gotPasses := setupPasses
			mu.Unlock()
			if gotLookups != 2 {
				t.Fatalf("expected 2 worker GetConnectionByID lookups, got %d", gotLookups)
			}
			if gotPasses != 2 {
				t.Fatalf("expected 2 setup passes after retry recovery, got %d", gotPasses)
			}
		})
	}
}

func TestConnectAction_EmbeddedSameModeRoutineSyncPreservedAndReconnectRestarts(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to create test logger: %v", err)
	}
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	if err := db.AutoMigrate(&models.SystemSetting{}); err != nil {
		t.Fatalf("failed to migrate system_settings: %v", err)
	}

	connID := uuid.Must(uuid.NewV4())
	userUUID := core.Uuid(uuid.Must(uuid.NewV4()))

	var statusMu sync.Mutex
	conn := &connections.Connection{
		ID:     connID,
		Kind:   "kubernetes",
		Status: connections.CONNECTED,
		Metadata: core.Map{
			connections.MeshsyncDeploymentModeMetadataKey: string(connections.MeshsyncDeploymentModeEmbedded),
		},
	}
	provider := &mockConnectProvider{
		lookup: func() (*connections.Connection, error) {
			statusMu.Lock()
			defer statusMu.Unlock()
			copyConn := *conn
			return &copyConn, nil
		},
	}

	mch := models.NewMesheryControllersHelper(
		log,
		controllers.OperatorDeploymentConfig{},
		&database.Handler{DB: db, Mutex: &sync.Mutex{}},
		nil,
		provider,
		nil,
	)

	var libRuns atomic.Int32
	libStarted := make(chan int32, 4)
	libStopped := make(chan int32, 4)
	var eventsMu sync.Mutex
	var runEvents []string
	recordEvent := func(ev string) {
		eventsMu.Lock()
		runEvents = append(runEvents, ev)
		eventsMu.Unlock()
	}

	mch.SetLibMeshsyncRunner(func(ctx context.Context, _ logger.Handler, _ ...libmeshsync.OptionsSetter) error {
		n := libRuns.Add(1)
		recordEvent(fmt.Sprintf("start:%d", n))
		libStarted <- n
		<-ctx.Done()
		recordEvent(fmt.Sprintf("stop:%d", n))
		libStopped <- n
		return nil
	})

	machinectx := &MachineCtx{
		K8sContext: models.K8sContext{
			ID:           "test-ctx-embedded-lifecycle",
			Name:         "test-cluster",
			ConnectionID: connID.String(),
			Cluster: map[string]interface{}{
				"name":    "test-cluster",
				"cluster": map[string]interface{}{"server": "https://127.0.0.1:6443"},
			},
			Auth: map[string]interface{}{
				"name": "test-user",
				"user": map[string]interface{}{"token": "test-token"},
			},
			Server: "https://127.0.0.1:6443",
		},
		MesheryCtrlsHelper: mch,
		log:                log,
		OperatorTracker:    models.NewOperatorTracker(true),
	}

	ctx := context.Background()
	ctx = context.WithValue(ctx, models.ProviderCtxKey, models.Provider(provider))
	ctx = context.WithValue(ctx, models.TokenCtxKey, "test-token")
	ctx = context.WithValue(ctx, models.UserCtxKey, &models.User{ID: userUUID})

	ca := &ConnectAction{}
	da := &DisconnectAction{}

	waitSetupDone := func() {
		t.Helper()
		for i := 0; i < 200; i++ {
			if !machinectx.IsSetupInProgress() {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatal("timed out waiting for ConnectAction setup to finish")
	}

	// 1. Initial connect in embedded mode.
	if _, _, err := ca.Execute(ctx, machinectx, nil); err != nil {
		t.Fatalf("initial connect failed: %v", err)
	}
	select {
	case run := <-libStarted:
		if run != 1 {
			t.Fatalf("expected run 1 to start, got %d", run)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for initial embedded run")
	}
	waitSetupDone()
	firstHandler := mch.GetMeshSyncDataHandlersForEachContext()
	if firstHandler == nil {
		t.Fatal("expected initial handler to be attached")
	}

	// 2. Routine background discovery/sync re-drive while already CONNECTED must
	// not stop or restart the running embedded handler.
	if _, _, err := ca.Execute(ctx, machinectx, nil); err != nil {
		t.Fatalf("routine connect failed: %v", err)
	}
	waitSetupDone()
	if got := libRuns.Load(); got != 1 {
		t.Fatalf("expected routine sync to keep embedded run count = 1, got %d", got)
	}
	select {
	case stopped := <-libStopped:
		t.Fatalf("unexpected stop of run %d during routine sync", stopped)
	default:
	}
	if got := mch.GetMeshSyncDataHandlersForEachContext(); got != firstHandler {
		t.Fatal("expected routine sync to keep firstHandler")
	}

	// 3. Rapid Disconnect -> Connect in the same embedded mode while controllerLock
	// delays async detach so the old epoch's detach is superseded and skipped.
	machinectx.controllerLock.Lock()
	if _, _, err := da.Execute(ctx, machinectx, nil); err != nil {
		machinectx.controllerLock.Unlock()
		t.Fatalf("disconnect failed: %v", err)
	}
	if _, _, err := ca.Execute(ctx, machinectx, nil); err != nil {
		machinectx.controllerLock.Unlock()
		t.Fatalf("reconnect failed: %v", err)
	}
	machinectx.controllerLock.Unlock()

	select {
	case stopped := <-libStopped:
		if stopped != 1 {
			t.Fatalf("expected run 1 to stop on reconnect, got %d", stopped)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for run 1 to stop on reconnect")
	}
	select {
	case started := <-libStarted:
		if started != 2 {
			t.Fatalf("expected run 2 to start on reconnect, got %d", started)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for run 2 to start on reconnect")
	}
	waitSetupDone()
	machinectx.detachWG.Wait()

	secondHandler := mch.GetMeshSyncDataHandlersForEachContext()
	if secondHandler == nil || secondHandler == firstHandler {
		t.Fatal("expected a fresh MeshSync handler after same-mode embedded reconnect")
	}
	select {
	case stopped := <-libStopped:
		t.Fatalf("superseded detach unexpectedly stopped run %d", stopped)
	default:
	}

	// 4. NOTFOUND -> CONNECTED recovery must also retire and restart the handler.
	statusMu.Lock()
	conn.Status = connections.NOTFOUND
	statusMu.Unlock()
	if _, _, err := ca.Execute(ctx, machinectx, nil); err != nil {
		t.Fatalf("NOTFOUND recovery connect failed: %v", err)
	}
	select {
	case stopped := <-libStopped:
		if stopped != 2 {
			t.Fatalf("expected run 2 to stop on NOTFOUND recovery, got %d", stopped)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for run 2 stop on NOTFOUND recovery")
	}
	select {
	case started := <-libStarted:
		if started != 3 {
			t.Fatalf("expected run 3 to start on NOTFOUND recovery, got %d", started)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for run 3 start on NOTFOUND recovery")
	}
	waitSetupDone()

	// 5. Manual reconnect via WithPriorStatus(NOTFOUND) after Status=CONNECTED
	// was already persisted must also retire and restart the handler.
	statusMu.Lock()
	conn.Status = connections.CONNECTED
	statusMu.Unlock()
	manualReconnectCtx := machines.WithPriorStatus(ctx, connections.NOTFOUND)
	if _, _, err := ca.Execute(manualReconnectCtx, machinectx, nil); err != nil {
		t.Fatalf("manual WithPriorStatus reconnect failed: %v", err)
	}
	select {
	case stopped := <-libStopped:
		if stopped != 3 {
			t.Fatalf("expected run 3 to stop on manual reconnect, got %d", stopped)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for run 3 stop on manual reconnect")
	}
	select {
	case started := <-libStarted:
		if started != 4 {
			t.Fatalf("expected run 4 to start on manual reconnect, got %d", started)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for run 4 start on manual reconnect")
	}
	waitSetupDone()

	// 6. Overlapping reconnect while a routine CONNECTED setup is in flight must
	// bump sessionEpoch for the queued retry without double-restarting.
	machinectx.controllerLock.Lock()
	if _, _, err := ca.Execute(ctx, machinectx, nil); err != nil {
		machinectx.controllerLock.Unlock()
		t.Fatalf("in-flight routine connect failed: %v", err)
	}
	if _, _, err := ca.Execute(manualReconnectCtx, machinectx, nil); err != nil {
		machinectx.controllerLock.Unlock()
		t.Fatalf("overlapping manual reconnect failed: %v", err)
	}
	machinectx.controllerLock.Unlock()

	select {
	case stopped := <-libStopped:
		if stopped != 4 {
			t.Fatalf("expected run 4 to stop on overlapping reconnect, got %d", stopped)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for run 4 stop on overlapping reconnect")
	}
	select {
	case started := <-libStarted:
		if started != 5 {
			t.Fatalf("expected run 5 to start on overlapping reconnect, got %d", started)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for run 5 start on overlapping reconnect")
	}
	waitSetupDone()
	if got := libRuns.Load(); got != 5 {
		t.Fatalf("expected overlapping reconnect to restart once (runs=5), got %d", got)
	}

	// 7. Duplicate overlapping non-CONNECTED connect while an already-bumped setup
	// is in flight must not bump sessionEpoch a second time or double-restart.
	statusMu.Lock()
	conn.Status = connections.NOTFOUND
	statusMu.Unlock()
	machinectx.controllerLock.Lock()
	if _, _, err := ca.Execute(ctx, machinectx, nil); err != nil {
		machinectx.controllerLock.Unlock()
		t.Fatalf("first NOTFOUND connect failed: %v", err)
	}
	if _, _, err := ca.Execute(ctx, machinectx, nil); err != nil {
		machinectx.controllerLock.Unlock()
		t.Fatalf("overlapping NOTFOUND connect failed: %v", err)
	}
	machinectx.controllerLock.Unlock()

	select {
	case stopped := <-libStopped:
		if stopped != 5 {
			t.Fatalf("expected run 5 to stop on NOTFOUND connect, got %d", stopped)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for run 5 stop on NOTFOUND connect")
	}
	select {
	case started := <-libStarted:
		if started != 6 {
			t.Fatalf("expected run 6 to start on NOTFOUND connect, got %d", started)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for run 6 start on NOTFOUND connect")
	}
	waitSetupDone()
	if got := libRuns.Load(); got != 6 {
		t.Fatalf("expected duplicate overlapping NOTFOUND connect not to double-restart (runs=6), got %d", got)
	}

	eventsMu.Lock()
	gotEvents := append([]string(nil), runEvents...)
	eventsMu.Unlock()
	wantEvents := []string{
		"start:1", "stop:1", "start:2", "stop:2", "start:3",
		"stop:3", "start:4", "stop:4", "start:5", "stop:5", "start:6",
	}
	if len(gotEvents) != len(wantEvents) {
		t.Fatalf("events = %v, want %v", gotEvents, wantEvents)
	}
	for i := range wantEvents {
		if gotEvents[i] != wantEvents[i] {
			t.Fatalf("events[%d] = %q, want %q (all=%v)", i, gotEvents[i], wantEvents[i], gotEvents)
		}
	}

	if _, _, err := da.Execute(ctx, machinectx, nil); err != nil {
		t.Fatalf("cleanup disconnect failed: %v", err)
	}
	select {
	case stopped := <-libStopped:
		if stopped != 6 {
			t.Fatalf("expected run 6 to stop on cleanup disconnect, got %d", stopped)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for run 6 cleanup stop")
	}
	machinectx.detachWG.Wait()
}

func TestConnectAction_ReconnectDuringRetryLookupRestartsEmbeddedHandler(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to create test logger: %v", err)
	}
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	if err := db.AutoMigrate(&models.SystemSetting{}); err != nil {
		t.Fatalf("failed to migrate system_settings: %v", err)
	}

	connID := uuid.Must(uuid.NewV4())
	userUUID := core.Uuid(uuid.Must(uuid.NewV4()))
	systemID := core.Uuid(uuid.Must(uuid.NewV4()))

	var statusMu sync.Mutex
	conn := &connections.Connection{
		ID:     connID,
		Kind:   "kubernetes",
		Status: connections.NOTFOUND,
		Metadata: core.Map{
			connections.MeshsyncDeploymentModeMetadataKey: string(connections.MeshsyncDeploymentModeEmbedded),
		},
	}

	var lookupCalls atomic.Int32
	retryLookupEntered := make(chan struct{}, 1)
	releaseRetryLookup := make(chan struct{})
	pass1Attached := make(chan struct{}, 1)
	releasePass1 := make(chan struct{})
	var pass1Held atomic.Bool

	provider := &mockConnectProvider{
		lookup: func() (*connections.Connection, error) {
			call := lookupCalls.Add(1)
			if call == 3 {
				select {
				case retryLookupEntered <- struct{}{}:
				default:
				}
				<-releaseRetryLookup
			}
			statusMu.Lock()
			defer statusMu.Unlock()
			copyConn := *conn
			return &copyConn, nil
		},
		onSystemEvent: func(ev events.Event) {
			if ev.Description == "MeshSync connected in embedded mode" && pass1Held.CompareAndSwap(false, true) {
				select {
				case pass1Attached <- struct{}{}:
				default:
				}
				<-releasePass1
			}
		},
	}

	mch := models.NewMesheryControllersHelper(
		log,
		controllers.OperatorDeploymentConfig{},
		&database.Handler{DB: db, Mutex: &sync.Mutex{}},
		models.NewBroadcaster("test"),
		provider,
		&systemID,
	)

	var libRuns atomic.Int32
	libStarted := make(chan int32, 4)
	libStopped := make(chan int32, 4)
	var eventsMu sync.Mutex
	var runEvents []string
	recordEvent := func(ev string) {
		eventsMu.Lock()
		runEvents = append(runEvents, ev)
		eventsMu.Unlock()
	}

	mch.SetLibMeshsyncRunner(func(ctx context.Context, _ logger.Handler, _ ...libmeshsync.OptionsSetter) error {
		n := libRuns.Add(1)
		recordEvent(fmt.Sprintf("start:%d", n))
		libStarted <- n
		<-ctx.Done()
		recordEvent(fmt.Sprintf("stop:%d", n))
		libStopped <- n
		return nil
	})

	machinectx := &MachineCtx{
		K8sContext: models.K8sContext{
			ID:           "test-ctx-retry-lookup-reconnect",
			Name:         "test-cluster",
			ConnectionID: connID.String(),
			Cluster: map[string]interface{}{
				"name":    "test-cluster",
				"cluster": map[string]interface{}{"server": "https://127.0.0.1:6443"},
			},
			Auth: map[string]interface{}{
				"name": "test-user",
				"user": map[string]interface{}{"token": "test-token"},
			},
			Server: "https://127.0.0.1:6443",
		},
		MesheryCtrlsHelper: mch,
		log:                log,
		OperatorTracker:    models.NewOperatorTracker(true),
	}

	ctx := context.Background()
	ctx = context.WithValue(ctx, models.ProviderCtxKey, models.Provider(provider))
	ctx = context.WithValue(ctx, models.TokenCtxKey, "test-token")
	ctx = context.WithValue(ctx, models.UserCtxKey, &models.User{ID: userUUID})

	ca := &ConnectAction{}
	da := &DisconnectAction{}

	// 1. Initial NOTFOUND recovery connect bumps sessionEpoch and enters Pass 1.
	if _, _, err := ca.Execute(ctx, machinectx, nil); err != nil {
		t.Fatalf("initial NOTFOUND connect failed: %v", err)
	}
	select {
	case <-pass1Attached:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for pass 1 embedded attach")
	}
	select {
	case run := <-libStarted:
		if run != 1 {
			t.Fatalf("expected run 1 to start, got %d", run)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for run 1 start")
	}

	// 2. While Pass 1 is still inside controllerLock (after snapshotting sessionEpoch),
	// a routine CONNECTED sync queues retryPending without bumping sessionEpoch.
	statusMu.Lock()
	conn.Status = connections.CONNECTED
	statusMu.Unlock()
	if _, _, err := ca.Execute(ctx, machinectx, nil); err != nil {
		close(releasePass1)
		t.Fatalf("routine sync during pass 1 failed: %v", err)
	}
	close(releasePass1)

	// 3. Pass 1 enters provider.GetConnectionByID in the retry loop. While that
	// lookup is in flight, a manual reconnect arrives via WithPriorStatus(NOTFOUND).
	select {
	case <-retryLookupEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for worker retry GetConnectionByID")
	}
	manualReconnectCtx := machines.WithPriorStatus(ctx, connections.NOTFOUND)
	if _, _, err := ca.Execute(manualReconnectCtx, machinectx, nil); err != nil {
		close(releaseRetryLookup)
		t.Fatalf("manual reconnect during retry lookup failed: %v", err)
	}
	close(releaseRetryLookup)

	// 4. Pass 2 must observe the bumped sessionEpoch and restart run 1 -> run 2.
	select {
	case stopped := <-libStopped:
		if stopped != 1 {
			t.Fatalf("expected run 1 to stop on pass 2 reconnect, got %d", stopped)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for run 1 stop on pass 2")
	}
	select {
	case started := <-libStarted:
		if started != 2 {
			t.Fatalf("expected run 2 to start on pass 2 reconnect, got %d", started)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for run 2 start on pass 2")
	}
	for i := 0; i < 200; i++ {
		if !machinectx.IsSetupInProgress() {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if machinectx.IsSetupInProgress() {
		t.Fatal("expected setupInProgress to be false after pass 2 completes")
	}

	eventsMu.Lock()
	gotEvents := append([]string(nil), runEvents...)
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

	if _, _, err := da.Execute(ctx, machinectx, nil); err != nil {
		t.Fatalf("cleanup disconnect failed: %v", err)
	}
	select {
	case stopped := <-libStopped:
		if stopped != 2 {
			t.Fatalf("expected run 2 to stop on cleanup disconnect, got %d", stopped)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for run 2 cleanup stop")
	}
	machinectx.detachWG.Wait()
}

// A queued retry pass must resolve the controllers configuration again from the
// connection as it is stored then, not re-attach with the snapshot taken when
// Execute first ran. A routine sync queues the retry without bumping the
// session epoch, so the only thing that can make pass 2 restart the embedded
// run here is the configuration it re-resolved.
func TestConnectAction_RetryPassResolvesLatestControllersConfig(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to create test logger: %v", err)
	}
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	if err := db.AutoMigrate(&models.SystemSetting{}); err != nil {
		t.Fatalf("failed to migrate system_settings: %v", err)
	}

	connID := uuid.Must(uuid.NewV4())
	userUUID := core.Uuid(uuid.Must(uuid.NewV4()))
	systemID := core.Uuid(uuid.Must(uuid.NewV4()))

	var statusMu sync.Mutex
	conn := &connections.Connection{
		ID:     connID,
		Kind:   "kubernetes",
		Status: connections.CONNECTED,
		Metadata: core.Map{
			connections.MeshsyncDeploymentModeMetadataKey: string(connections.MeshsyncDeploymentModeEmbedded),
		},
	}

	// Once set, the stored connection carries a per-connection filter that the
	// snapshot taken by the first Execute did not have.
	var narrowed atomic.Bool
	pass1Attached := make(chan struct{}, 1)
	releasePass1 := make(chan struct{})
	var pass1Held atomic.Bool

	provider := &mockConnectProvider{
		lookup: func() (*connections.Connection, error) {
			statusMu.Lock()
			defer statusMu.Unlock()
			copyConn := *conn
			copyConn.Metadata = core.Map{}
			for k, v := range conn.Metadata {
				copyConn.Metadata[k] = v
			}
			if narrowed.Load() {
				copyConn.Metadata[connections.ControllersConfigMetadataKey] = `{"meshsync":{"outputNamespaces":["default"]}}`
			}
			return &copyConn, nil
		},
		onSystemEvent: func(ev events.Event) {
			if ev.Description == "MeshSync connected in embedded mode" && pass1Held.CompareAndSwap(false, true) {
				select {
				case pass1Attached <- struct{}{}:
				default:
				}
				<-releasePass1
			}
		},
	}

	mch := models.NewMesheryControllersHelper(
		log,
		controllers.OperatorDeploymentConfig{},
		&database.Handler{DB: db, Mutex: &sync.Mutex{}},
		models.NewBroadcaster("test"),
		provider,
		&systemID,
	)

	var libRuns atomic.Int32
	libStarted := make(chan int32, 4)
	libStopped := make(chan int32, 4)
	var eventsMu sync.Mutex
	var runEvents []string
	recordEvent := func(ev string) {
		eventsMu.Lock()
		runEvents = append(runEvents, ev)
		eventsMu.Unlock()
	}

	mch.SetLibMeshsyncRunner(func(ctx context.Context, _ logger.Handler, _ ...libmeshsync.OptionsSetter) error {
		n := libRuns.Add(1)
		recordEvent(fmt.Sprintf("start:%d", n))
		libStarted <- n
		<-ctx.Done()
		recordEvent(fmt.Sprintf("stop:%d", n))
		libStopped <- n
		return nil
	})

	machinectx := &MachineCtx{
		K8sContext: models.K8sContext{
			ID:           "test-ctx-retry-reresolve-config",
			Name:         "test-cluster",
			ConnectionID: connID.String(),
			Cluster: map[string]interface{}{
				"name":    "test-cluster",
				"cluster": map[string]interface{}{"server": "https://127.0.0.1:6443"},
			},
			Auth: map[string]interface{}{
				"name": "test-user",
				"user": map[string]interface{}{"token": "test-token"},
			},
			Server: "https://127.0.0.1:6443",
		},
		MesheryCtrlsHelper: mch,
		log:                log,
		OperatorTracker:    models.NewOperatorTracker(true),
	}

	ctx := context.Background()
	ctx = context.WithValue(ctx, models.ProviderCtxKey, models.Provider(provider))
	ctx = context.WithValue(ctx, models.TokenCtxKey, "test-token")
	ctx = context.WithValue(ctx, models.UserCtxKey, &models.User{ID: userUUID})

	ca := &ConnectAction{}
	da := &DisconnectAction{}

	// 1. First connect starts run 1 with no per-connection filter, and pass 1 is
	// held right after the embedded handler attaches.
	if _, _, err := ca.Execute(ctx, machinectx, nil); err != nil {
		t.Fatalf("initial connect failed: %v", err)
	}
	select {
	case <-pass1Attached:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for pass 1 embedded attach")
	}
	select {
	case run := <-libStarted:
		if run != 1 {
			t.Fatalf("expected run 1 to start, got %d", run)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for run 1 start")
	}

	// 2. A routine sync queues a retry without bumping the session epoch, then
	// the stored connection gains the filter before the retry pass looks it up.
	if _, _, err := ca.Execute(ctx, machinectx, nil); err != nil {
		close(releasePass1)
		t.Fatalf("routine sync during pass 1 failed: %v", err)
	}
	narrowed.Store(true)
	close(releasePass1)

	// 3. Pass 2 re-resolves the configuration, so the run restarts with it.
	select {
	case stopped := <-libStopped:
		if stopped != 1 {
			t.Fatalf("expected run 1 to stop for the changed configuration, got %d", stopped)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for run 1 to stop: the retry pass did not pick up the changed configuration")
	}
	select {
	case started := <-libStarted:
		if started != 2 {
			t.Fatalf("expected run 2 to start with the changed configuration, got %d", started)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for run 2 start")
	}
	for i := 0; i < 200; i++ {
		if !machinectx.IsSetupInProgress() {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if machinectx.IsSetupInProgress() {
		t.Fatal("expected setupInProgress to be false after pass 2 completes")
	}

	eventsMu.Lock()
	gotEvents := append([]string(nil), runEvents...)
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

	if _, _, err := da.Execute(ctx, machinectx, nil); err != nil {
		t.Fatalf("cleanup disconnect failed: %v", err)
	}
	select {
	case stopped := <-libStopped:
		if stopped != 2 {
			t.Fatalf("expected run 2 to stop on cleanup disconnect, got %d", stopped)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for run 2 cleanup stop")
	}
	machinectx.detachWG.Wait()
}

// A routine sync that cannot read the server-wide defaults must keep the
// configuration the running embedded handler already has. Treating the failed
// read as "no configuration" would drop the output filters from the signature
// and restart the run without them.
func TestConnectAction_RoutineSyncKeepsRunningFiltersWhenConfigResolutionFails(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to create test logger: %v", err)
	}
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("failed to get SQL database: %v", err)
	}
	// An in-memory sqlite database exists per connection, so keep one.
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&models.SystemSetting{}); err != nil {
		t.Fatalf("failed to migrate system_settings: %v", err)
	}

	connID := uuid.Must(uuid.NewV4())
	userUUID := core.Uuid(uuid.Must(uuid.NewV4()))
	systemID := core.Uuid(uuid.Must(uuid.NewV4()))

	conn := &connections.Connection{
		ID:     connID,
		Kind:   "kubernetes",
		Status: connections.CONNECTED,
		Metadata: core.Map{
			connections.MeshsyncDeploymentModeMetadataKey: string(connections.MeshsyncDeploymentModeEmbedded),
			connections.ControllersConfigMetadataKey:      `{"meshsync":{"outputNamespaces":["default"]}}`,
		},
	}
	provider := &mockConnectProvider{
		lookup: func() (*connections.Connection, error) {
			copyConn := *conn
			return &copyConn, nil
		},
	}

	mch := models.NewMesheryControllersHelper(
		log,
		controllers.OperatorDeploymentConfig{},
		&database.Handler{DB: db, Mutex: &sync.Mutex{}},
		models.NewBroadcaster("test"),
		provider,
		&systemID,
	)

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

	machinectx := &MachineCtx{
		K8sContext: models.K8sContext{
			ID:           "test-ctx-config-read-failure",
			Name:         "test-cluster",
			ConnectionID: connID.String(),
			Cluster: map[string]interface{}{
				"name":    "test-cluster",
				"cluster": map[string]interface{}{"server": "https://127.0.0.1:6443"},
			},
			Auth: map[string]interface{}{
				"name": "test-user",
				"user": map[string]interface{}{"token": "test-token"},
			},
			Server: "https://127.0.0.1:6443",
		},
		MesheryCtrlsHelper: mch,
		log:                log,
		OperatorTracker:    models.NewOperatorTracker(true),
	}

	ctx := context.Background()
	ctx = context.WithValue(ctx, models.ProviderCtxKey, models.Provider(provider))
	ctx = context.WithValue(ctx, models.TokenCtxKey, "test-token")
	ctx = context.WithValue(ctx, models.UserCtxKey, &models.User{ID: userUUID})

	ca := &ConnectAction{}
	da := &DisconnectAction{}
	waitSetupDone := func() {
		t.Helper()
		for i := 0; i < 200; i++ {
			if !machinectx.IsSetupInProgress() {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatal("timed out waiting for setup to finish")
	}

	// 1. The first connect starts run 1 with the per-connection filter.
	if _, _, err := ca.Execute(ctx, machinectx, nil); err != nil {
		t.Fatalf("initial connect failed: %v", err)
	}
	select {
	case run := <-libStarted:
		if run != 1 {
			t.Fatalf("expected run 1 to start, got %d", run)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for run 1 start")
	}
	waitSetupDone()

	// 2. The defaults store becomes unreadable, then a routine sync arrives.
	if err := db.Migrator().DropTable(&models.SystemSetting{}); err != nil {
		t.Fatalf("failed to drop system_settings: %v", err)
	}
	if _, _, err := ca.Execute(ctx, machinectx, nil); err != nil {
		t.Fatalf("routine sync with unreadable defaults failed: %v", err)
	}
	waitSetupDone()

	// 3. The running handler keeps its filters: no restart.
	select {
	case n := <-libStarted:
		t.Fatalf("expected a failed configuration read not to restart the run, got run %d", n)
	case n := <-libStopped:
		t.Fatalf("expected the run to keep running when the configuration could not be read, run %d stopped", n)
	case <-time.After(100 * time.Millisecond):
	}
	if got := libRuns.Load(); got != 1 {
		t.Fatalf("expected one embedded run, got %d", got)
	}

	if _, _, err := da.Execute(ctx, machinectx, nil); err != nil {
		t.Fatalf("cleanup disconnect failed: %v", err)
	}
	select {
	case stopped := <-libStopped:
		if stopped != 1 {
			t.Fatalf("expected run 1 to stop on cleanup disconnect, got %d", stopped)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for run 1 cleanup stop")
	}
	machinectx.detachWG.Wait()
}

// An override that cannot be parsed is unknown intent, not absent intent. A
// routine sync must keep the run it already has, with its output filters,
// instead of replacing it with a run resolved from the server-wide defaults.
func TestConnectAction_RoutineSyncKeepsRunningFiltersWhenOverrideIsUnreadable(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to create test logger: %v", err)
	}
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("failed to get SQL database: %v", err)
	}
	// An in-memory sqlite database exists per connection, so keep one.
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&models.SystemSetting{}); err != nil {
		t.Fatalf("failed to migrate system_settings: %v", err)
	}

	connID := uuid.Must(uuid.NewV4())
	userUUID := core.Uuid(uuid.Must(uuid.NewV4()))
	systemID := core.Uuid(uuid.Must(uuid.NewV4()))

	conn := &connections.Connection{
		ID:     connID,
		Kind:   "kubernetes",
		Status: connections.CONNECTED,
		Metadata: core.Map{
			connections.MeshsyncDeploymentModeMetadataKey: string(connections.MeshsyncDeploymentModeEmbedded),
			connections.ControllersConfigMetadataKey:      `{"meshsync":{"outputNamespaces":["default"]}}`,
		},
	}
	provider := &mockConnectProvider{
		lookup: func() (*connections.Connection, error) {
			copyConn := *conn
			return &copyConn, nil
		},
	}

	mch := models.NewMesheryControllersHelper(
		log,
		controllers.OperatorDeploymentConfig{},
		&database.Handler{DB: db, Mutex: &sync.Mutex{}},
		models.NewBroadcaster("test"),
		provider,
		&systemID,
	)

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

	machinectx := &MachineCtx{
		K8sContext: models.K8sContext{
			ID:           "test-ctx-unreadable-override",
			Name:         "test-cluster",
			ConnectionID: connID.String(),
			Cluster: map[string]interface{}{
				"name":    "test-cluster",
				"cluster": map[string]interface{}{"server": "https://127.0.0.1:6443"},
			},
			Auth: map[string]interface{}{
				"name": "test-user",
				"user": map[string]interface{}{"token": "test-token"},
			},
			Server: "https://127.0.0.1:6443",
		},
		MesheryCtrlsHelper: mch,
		log:                log,
		OperatorTracker:    models.NewOperatorTracker(true),
	}

	ctx := context.Background()
	ctx = context.WithValue(ctx, models.ProviderCtxKey, models.Provider(provider))
	ctx = context.WithValue(ctx, models.TokenCtxKey, "test-token")
	ctx = context.WithValue(ctx, models.UserCtxKey, &models.User{ID: userUUID})

	ca := &ConnectAction{}
	da := &DisconnectAction{}
	waitSetupDone := func() {
		t.Helper()
		for i := 0; i < 200; i++ {
			if !machinectx.IsSetupInProgress() {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatal("timed out waiting for setup to finish")
	}

	// 1. The first connect starts run 1 with the per-connection filter.
	if _, _, err := ca.Execute(ctx, machinectx, nil); err != nil {
		t.Fatalf("initial connect failed: %v", err)
	}
	select {
	case run := <-libStarted:
		if run != 1 {
			t.Fatalf("expected run 1 to start, got %d", run)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for run 1 start")
	}
	waitSetupDone()

	// 2. The stored override becomes unreadable, then a routine sync arrives.
	conn.Metadata[connections.ControllersConfigMetadataKey] = "{not json"
	if _, _, err := ca.Execute(ctx, machinectx, nil); err != nil {
		t.Fatalf("routine sync with an unreadable override failed: %v", err)
	}
	waitSetupDone()

	// 3. The running handler keeps its filters: no restart.
	select {
	case n := <-libStarted:
		t.Fatalf("expected an unreadable override not to restart the run, got run %d", n)
	case n := <-libStopped:
		t.Fatalf("expected the run to keep running when the override could not be read, run %d stopped", n)
	case <-time.After(100 * time.Millisecond):
	}
	if got := libRuns.Load(); got != 1 {
		t.Fatalf("expected one embedded run, got %d", got)
	}

	if _, _, err := da.Execute(ctx, machinectx, nil); err != nil {
		t.Fatalf("cleanup disconnect failed: %v", err)
	}
	select {
	case stopped := <-libStopped:
		if stopped != 1 {
			t.Fatalf("expected run 1 to stop on cleanup disconnect, got %d", stopped)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for run 1 cleanup stop")
	}
	machinectx.detachWG.Wait()
}

type nextEventAction struct {
	next machines.EventType
}

func (a *nextEventAction) ExecuteOnEntry(context.Context, interface{}, interface{}) (machines.EventType, *events.Event, error) {
	return machines.NoOp, nil, nil
}

func (a *nextEventAction) Execute(context.Context, interface{}, interface{}) (machines.EventType, *events.Event, error) {
	return a.next, nil, nil
}

func (a *nextEventAction) ExecuteOnExit(context.Context, interface{}, interface{}) (machines.EventType, *events.Event, error) {
	return machines.NoOp, nil, nil
}

type mockConnectStatusProvider struct {
	*mockConnectProvider
	updateIfFromStatuses [][]connections.ConnectionStatus
	beforeUpdateIf       func()
	beforeUpdate         func()
	updateIfErr          error
}

func (m *mockConnectStatusProvider) UpdateConnectionById(_ string, payload *connections.ConnectionPayload, _ string) (*connections.Connection, error) {
	if m.beforeUpdate != nil {
		m.beforeUpdate()
	}
	m.connection.Status = payload.Status
	updated := *m.connection
	return &updated, nil
}

func (m *mockConnectStatusProvider) UpdateConnectionStatusIf(_ string, _ core.Uuid, fromStatuses []connections.ConnectionStatus, newStatus connections.ConnectionStatus) (bool, *connections.Connection, error) {
	m.updateIfFromStatuses = append(m.updateIfFromStatuses, append([]connections.ConnectionStatus(nil), fromStatuses...))
	if m.beforeUpdateIf != nil && len(m.updateIfFromStatuses) == 2 {
		m.beforeUpdateIf()
	}
	if m.updateIfErr != nil {
		return false, nil, m.updateIfErr
	}
	if m.connection == nil {
		return false, nil, nil
	}
	for _, fromStatus := range fromStatuses {
		if m.connection.Status == fromStatus {
			m.connection.Status = newStatus
			copyConn := *m.connection
			return true, &copyConn, nil
		}
	}
	return false, nil, nil
}

func TestConnectAction_DiscoverySetupCASIsLocalOnly(t *testing.T) {
	providerTypes := []models.ProviderType{models.LocalProviderType, models.RemoteProviderType}
	for _, providerType := range providerTypes {
		t.Run(string(providerType), func(t *testing.T) {
			log, err := logger.New("test", logger.Options{})
			if err != nil {
				t.Fatalf("failed to create test logger: %v", err)
			}

			connID := uuid.Must(uuid.NewV4())
			userUUID := core.Uuid(uuid.Must(uuid.NewV4()))
			provider := &mockConnectStatusProvider{
				mockConnectProvider: &mockConnectProvider{
					providerType: providerType,
					connection: &connections.Connection{
						ID:     connID,
						Kind:   "kubernetes",
						Status: connections.CONNECTED,
						Metadata: core.Map{
							connections.MeshsyncDeploymentModeMetadataKey: string(connections.MeshsyncDeploymentModeEmbedded),
						},
					},
				},
			}

			mch := models.NewMesheryControllersHelper(
				log,
				controllers.OperatorDeploymentConfig{},
				nil,
				nil,
				provider,
				nil,
			)
			started := make(chan struct{}, 1)
			stopped := make(chan struct{}, 1)
			mch.SetLibMeshsyncRunner(func(ctx context.Context, _ logger.Handler, _ ...libmeshsync.OptionsSetter) error {
				select {
				case started <- struct{}{}:
				default:
				}
				<-ctx.Done()
				select {
				case stopped <- struct{}{}:
				default:
				}
				return nil
			})

			machinectx := &MachineCtx{
				K8sContext: models.K8sContext{
					ID:           "test-ctx-discovery-provider-type",
					Name:         "test-cluster",
					ConnectionID: connID.String(),
					Cluster: map[string]interface{}{
						"name":    "test-cluster",
						"cluster": map[string]interface{}{"server": "https://127.0.0.1:6443"},
					},
					Auth: map[string]interface{}{
						"name": "test-user",
						"user": map[string]interface{}{"token": "test-token"},
					},
					Server: "https://127.0.0.1:6443",
				},
				MesheryCtrlsHelper: mch,
				log:                log,
				OperatorTracker:    models.NewOperatorTracker(true),
			}

			inst := &machines.StateMachine{
				ID:           connID,
				UserID:       userUUID,
				Name:         "kubernetes",
				InitialState: machines.InitialState,
				CurrentState: machines.InitialState,
				Context:      machinectx,
				Log:          log,
				Provider:     provider,
				States: machines.States{
					machines.InitialState: {
						Events: machines.Events{machines.Discovery: machines.DISCOVERED},
					},
					machines.DISCOVERED: {
						Events: machines.Events{machines.Connect: machines.CONNECTED},
						Action: &nextEventAction{next: machines.Connect},
					},
					machines.CONNECTED: {
						Action: &ConnectAction{},
					},
				},
			}

			ctx := context.Background()
			ctx = context.WithValue(ctx, models.ProviderCtxKey, models.Provider(provider))
			ctx = context.WithValue(ctx, models.TokenCtxKey, "test-token")
			ctx = context.WithValue(ctx, models.UserCtxKey, &models.User{ID: userUUID})

			if _, err := inst.SendEvent(ctx, machines.Discovery, nil); err != nil {
				t.Fatalf("expected Discovery to complete, got: %v", err)
			}
			select {
			case <-started:
			case <-time.After(2 * time.Second):
				t.Fatal("timed out waiting for Discovery setup to start")
			}

			expectedCalls := 1
			if providerType == models.LocalProviderType {
				expectedCalls++
			}
			if got := len(provider.updateIfFromStatuses); got != expectedCalls {
				t.Fatalf("expected %d conditional status checks, got %d", expectedCalls, got)
			}
			if providerType == models.LocalProviderType && len(provider.updateIfFromStatuses[0]) != 1 {
				t.Fatalf("expected local setup check to compare the observed status, got %v", provider.updateIfFromStatuses[0])
			}

			da := &DisconnectAction{}
			if _, _, err := da.Execute(ctx, machinectx, nil); err != nil {
				t.Fatalf("cleanup disconnect failed: %v", err)
			}
			select {
			case <-stopped:
			case <-time.After(2 * time.Second):
				t.Fatal("timed out waiting for Discovery setup to stop")
			}
			machinectx.detachWG.Wait()
		})
	}
}

func TestConnectAction_DiscoveryRejectsStatusChangedDuringConfigResolution(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to create test logger: %v", err)
	}

	db, err := database.New(database.Options{Engine: database.SQLITE, Filename: ":memory:"})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { _ = db.DBClose() })
	if err := db.AutoMigrate(&models.SystemSetting{}); err != nil {
		t.Fatalf("create system settings table: %v", err)
	}

	connID := uuid.Must(uuid.NewV4())
	userUUID := core.Uuid(uuid.Must(uuid.NewV4()))
	provider := &mockConnectStatusProvider{
		mockConnectProvider: &mockConnectProvider{
			connection: &connections.Connection{
				ID:     connID,
				Kind:   "kubernetes",
				Status: connections.CONNECTED,
			},
		},
	}
	provider.lookup = func() (*connections.Connection, error) {
		connection := *provider.connection
		return &connection, nil
	}
	var disconnectPersisted atomic.Bool
	if err := db.Callback().Query().After("gorm:query").Register("test:disconnect_after_config_read", func(tx *gorm.DB) {
		if tx.Statement != nil && tx.Statement.Table == "system_settings" {
			provider.connection.Status = connections.DISCONNECTED
			disconnectPersisted.Store(true)
		}
	}); err != nil {
		t.Fatalf("register settings query callback: %v", err)
	}

	mch := models.NewMesheryControllersHelper(
		log,
		controllers.OperatorDeploymentConfig{},
		&db,
		nil,
		provider,
		nil,
	)
	var libRuns atomic.Int32
	mch.SetLibMeshsyncRunner(func(ctx context.Context, _ logger.Handler, _ ...libmeshsync.OptionsSetter) error {
		libRuns.Add(1)
		<-ctx.Done()
		return nil
	})
	machinectx := &MachineCtx{
		K8sContext: models.K8sContext{
			ID:           "test-ctx-discovery-status-change",
			Name:         "test-cluster",
			ConnectionID: connID.String(),
		},
		MesheryCtrlsHelper: mch,
		log:                log,
		OperatorTracker:    models.NewOperatorTracker(true),
	}
	inst := &machines.StateMachine{
		ID:           connID,
		UserID:       userUUID,
		Name:         "kubernetes",
		InitialState: machines.InitialState,
		CurrentState: machines.InitialState,
		Context:      machinectx,
		Log:          log,
		Provider:     provider,
		States: machines.States{
			machines.InitialState: {
				Events: machines.Events{machines.Discovery: machines.DISCOVERED},
			},
			machines.DISCOVERED: {
				Events: machines.Events{machines.Connect: machines.CONNECTED},
				Action: &nextEventAction{next: machines.Connect},
			},
			machines.CONNECTED: {
				Action: &ConnectAction{},
			},
		},
	}
	ctx := context.Background()
	ctx = context.WithValue(ctx, models.ProviderCtxKey, models.Provider(provider))
	ctx = context.WithValue(ctx, models.TokenCtxKey, "test-token")
	ctx = context.WithValue(ctx, models.UserCtxKey, &models.User{ID: userUUID})

	event, err := inst.SendEvent(ctx, machines.Discovery, nil)
	if err != nil {
		t.Fatalf("Discovery returned error: %v", err)
	}
	if event != nil {
		t.Fatalf("expected nil event after rejected Discovery, got %+v", event)
	}
	if !disconnectPersisted.Load() {
		t.Fatal("expected config resolution to persist a disconnect")
	}
	if provider.connection.Status != connections.DISCONNECTED {
		t.Fatalf("connection status = %s, want %s", provider.connection.Status, connections.DISCONNECTED)
	}
	if inst.CurrentState != machines.InitialState {
		t.Fatalf("machine state = %s, want rollback to %s", inst.CurrentState, machines.InitialState)
	}
	if machinectx.IsSetupInProgress() {
		t.Fatal("expected Discovery not to mark setup in progress")
	}
	if got := libRuns.Load(); got != 0 {
		t.Fatalf("embedded attach runs = %d, want 0", got)
	}
}

func TestConnectAction_DiscoveryDisconnectInterleavingPreservesDisconnectedState(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to create test logger: %v", err)
	}

	connID := uuid.Must(uuid.NewV4())
	userUUID := core.Uuid(uuid.Must(uuid.NewV4()))
	casStarted := make(chan struct{})
	releaseCAS := make(chan struct{})
	provider := &mockConnectStatusProvider{
		mockConnectProvider: &mockConnectProvider{
			connection: &connections.Connection{
				ID:     connID,
				Kind:   "kubernetes",
				Status: connections.CONNECTED,
			},
		},
	}
	provider.beforeUpdateIf = func() {
		close(casStarted)
		<-releaseCAS
	}

	mch := models.NewMesheryControllersHelper(
		log,
		controllers.OperatorDeploymentConfig{},
		nil,
		nil,
		provider,
		nil,
	)
	mch.SetLibMeshsyncRunner(func(ctx context.Context, _ logger.Handler, _ ...libmeshsync.OptionsSetter) error {
		<-ctx.Done()
		return nil
	})

	machinectx := &MachineCtx{
		K8sContext: models.K8sContext{
			ID:           "test-ctx-discovery-disconnect-race",
			Name:         "test-cluster",
			ConnectionID: connID.String(),
		},
		MesheryCtrlsHelper: mch,
		log:                log,
		OperatorTracker:    models.NewOperatorTracker(true),
	}

	inst := &machines.StateMachine{
		ID:           connID,
		UserID:       userUUID,
		Name:         "kubernetes",
		InitialState: machines.InitialState,
		CurrentState: machines.InitialState,
		Context:      machinectx,
		Log:          log,
		Provider:     provider,
		States: machines.States{
			machines.InitialState: {
				Events: machines.Events{machines.Discovery: machines.DISCOVERED},
			},
			machines.DISCOVERED: {
				Events: machines.Events{machines.Connect: machines.CONNECTED},
				Action: &nextEventAction{next: machines.Connect},
			},
			machines.CONNECTED: {
				Action: &ConnectAction{},
			},
		},
	}

	ctx := context.Background()
	ctx = context.WithValue(ctx, models.ProviderCtxKey, models.Provider(provider))
	ctx = context.WithValue(ctx, models.TokenCtxKey, "test-token")
	ctx = context.WithValue(ctx, models.UserCtxKey, &models.User{ID: userUUID})

	sendDone := make(chan error, 1)
	go func() {
		_, err := inst.SendEvent(ctx, machines.Discovery, nil)
		sendDone <- err
	}()

	select {
	case <-casStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for Discovery CAS")
	}

	disconnectDone := make(chan struct{})
	go func() {
		_, _, _ = (&DisconnectAction{}).Execute(ctx, machinectx, nil)
		close(disconnectDone)
	}()
	close(releaseCAS)

	select {
	case err := <-sendDone:
		if err != nil {
			t.Fatalf("Discovery returned error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for Discovery to finish")
	}
	select {
	case <-disconnectDone:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for DisconnectAction")
	}

	if !machinectx.IsDisconnected() {
		t.Fatal("expected disconnect to remain effective")
	}
}

func TestConnectAction_SkipsDisabledConnectionsAndPreservesDisconnectedState(t *testing.T) {
	statuses := []connections.ConnectionStatus{
		connections.DISCONNECTED,
		connections.DELETED,
		connections.IGNORED,
		connections.MAINTENANCE,
	}

	for _, status := range statuses {
		t.Run(string(status), func(t *testing.T) {
			log, err := logger.New("test", logger.Options{})
			if err != nil {
				t.Fatalf("failed to create test logger: %v", err)
			}

			connID := uuid.Must(uuid.NewV4())
			userUUID := core.Uuid(uuid.Must(uuid.NewV4()))
			provider := &mockConnectStatusProvider{
				mockConnectProvider: &mockConnectProvider{
					connection: &connections.Connection{
						ID:     connID,
						Kind:   "kubernetes",
						Status: status,
					},
				},
			}

			mch := models.NewMesheryControllersHelper(
				log,
				controllers.OperatorDeploymentConfig{},
				nil,
				nil,
				provider,
				nil,
			)
			var libRuns atomic.Int32
			mch.SetLibMeshsyncRunner(func(ctx context.Context, _ logger.Handler, _ ...libmeshsync.OptionsSetter) error {
				libRuns.Add(1)
				<-ctx.Done()
				return nil
			})

			machinectx := &MachineCtx{
				K8sContext: models.K8sContext{
					ID:           "test-ctx-disabled",
					Name:         "test-cluster",
					ConnectionID: connID.String(),
				},
				MesheryCtrlsHelper: mch,
				log:                log,
				OperatorTracker:    models.NewOperatorTracker(true),
			}
			machinectx.SetDisconnected(true)
			machinectx.setupLock.Lock()
			epochBefore := machinectx.lifecycleEpoch
			machinectx.setupLock.Unlock()

			ctx := context.Background()
			ctx = context.WithValue(ctx, models.ProviderCtxKey, models.Provider(provider))
			ctx = context.WithValue(ctx, models.TokenCtxKey, "test-token")
			ctx = context.WithValue(ctx, models.UserCtxKey, &models.User{ID: userUUID})

			inst := &machines.StateMachine{
				ID:           connID,
				UserID:       userUUID,
				Name:         "kubernetes",
				InitialState: machines.InitialState,
				CurrentState: machines.InitialState,
				Context:      machinectx,
				Log:          log,
				Provider:     provider,
				States: machines.States{
					machines.InitialState: {
						Events: machines.Events{machines.Discovery: machines.DISCOVERED},
					},
					machines.DISCOVERED: {
						Events: machines.Events{machines.Connect: machines.CONNECTED},
						Action: &nextEventAction{next: machines.Connect},
					},
					machines.CONNECTED: {
						Action: &ConnectAction{},
					},
				},
			}

			evt, execErr := inst.SendEvent(ctx, machines.Discovery, nil)
			if execErr != nil {
				t.Fatalf("expected nil error for %s connection, got: %v", status, execErr)
			}
			if evt != nil {
				t.Fatalf("expected nil event for %s connection, got: %+v", status, evt)
			}

			// Give any erroneously launched goroutine a chance to run before checking.
			time.Sleep(50 * time.Millisecond)

			if !machinectx.IsDisconnected() {
				t.Fatalf("expected disconnected flag to remain true for %s connection", status)
			}
			if machinectx.LifecycleContext().Err() == nil {
				t.Fatalf("expected lifecycle context to remain canceled for %s connection", status)
			}
			if machinectx.IsSetupInProgress() {
				t.Fatalf("expected setupInProgress to remain false for %s connection", status)
			}
			machinectx.setupLock.Lock()
			epochAfter := machinectx.lifecycleEpoch
			machinectx.setupLock.Unlock()
			if epochAfter != epochBefore {
				t.Fatalf("lifecycleEpoch changed from %d to %d for %s connection", epochBefore, epochAfter, status)
			}
			if got := libRuns.Load(); got != 0 {
				t.Fatalf("expected 0 embedded attaches for %s connection, got %d", status, got)
			}
			if inst.CurrentState != machines.InitialState {
				t.Fatalf("expected Discovery transition to roll back for %s connection, got %s", status, inst.CurrentState)
			}
		})
	}
}

func TestConnectAction_ManualConnectReconnectsDisconnectedConnection(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to create test logger: %v", err)
	}

	connID := uuid.Must(uuid.NewV4())
	userUUID := core.Uuid(uuid.Must(uuid.NewV4()))
	provider := &mockConnectStatusProvider{
		mockConnectProvider: &mockConnectProvider{
			connection: &connections.Connection{
				ID:     connID,
				Kind:   "kubernetes",
				Status: connections.DISCONNECTED,
				Metadata: core.Map{
					connections.MeshsyncDeploymentModeMetadataKey: string(connections.MeshsyncDeploymentModeEmbedded),
				},
			},
		},
	}

	mch := models.NewMesheryControllersHelper(
		log,
		controllers.OperatorDeploymentConfig{},
		nil,
		nil,
		provider,
		nil,
	)
	started := make(chan struct{}, 1)
	stopped := make(chan struct{}, 1)
	mch.SetLibMeshsyncRunner(func(ctx context.Context, _ logger.Handler, _ ...libmeshsync.OptionsSetter) error {
		select {
		case started <- struct{}{}:
		default:
		}
		<-ctx.Done()
		select {
		case stopped <- struct{}{}:
		default:
		}
		return nil
	})

	machinectx := &MachineCtx{
		K8sContext: models.K8sContext{
			ID:           "test-ctx-manual-reconnect",
			Name:         "test-cluster",
			ConnectionID: connID.String(),
			Cluster: map[string]interface{}{
				"name":    "test-cluster",
				"cluster": map[string]interface{}{"server": "https://127.0.0.1:6443"},
			},
			Auth: map[string]interface{}{
				"name": "test-user",
				"user": map[string]interface{}{"token": "test-token"},
			},
			Server: "https://127.0.0.1:6443",
		},
		MesheryCtrlsHelper: mch,
		log:                log,
		OperatorTracker:    models.NewOperatorTracker(true),
	}
	machinectx.SetDisconnected(true)
	setupWasStartedBeforePersist := false
	provider.beforeUpdate = func() {
		setupWasStartedBeforePersist = !machinectx.IsDisconnected() &&
			machinectx.LifecycleContext().Err() == nil &&
			machinectx.IsSetupInProgress()
	}

	inst := &machines.StateMachine{
		ID:           connID,
		UserID:       userUUID,
		Name:         "kubernetes",
		InitialState: machines.InitialState,
		CurrentState: machines.InitialState,
		Context:      machinectx,
		Log:          log,
		Provider:     provider,
		States: machines.States{
			machines.InitialState: {
				Events: machines.Events{machines.Connect: machines.CONNECTED},
			},
			machines.CONNECTED: {
				Action: &ConnectAction{},
			},
		},
	}

	ctx := context.Background()
	ctx = context.WithValue(ctx, models.ProviderCtxKey, models.Provider(provider))
	ctx = context.WithValue(ctx, models.TokenCtxKey, "test-token")
	ctx = context.WithValue(ctx, models.UserCtxKey, &models.User{ID: userUUID})

	if _, err := inst.SendEvent(ctx, machines.Connect, nil); err != nil {
		t.Fatalf("manual Connect failed: %v", err)
	}
	if !setupWasStartedBeforePersist {
		t.Fatal("expected manual Connect to clear disconnected state and start setup before persisting CONNECTED")
	}
	if provider.connection.Status != connections.CONNECTED {
		t.Fatalf("expected manual Connect to persist CONNECTED, got %s", provider.connection.Status)
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for manual reconnect attach to start")
	}

	da := &DisconnectAction{}
	if _, _, err := da.Execute(ctx, machinectx, nil); err != nil {
		t.Fatalf("cleanup disconnect failed: %v", err)
	}
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for manual reconnect stop")
	}
	machinectx.detachWG.Wait()
}

func TestConnectAction_NotFoundRecoveryStillStartsSetup(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to create test logger: %v", err)
	}
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	if err := db.AutoMigrate(&models.SystemSetting{}); err != nil {
		t.Fatalf("failed to migrate system_settings: %v", err)
	}

	connID := uuid.Must(uuid.NewV4())
	userUUID := core.Uuid(uuid.Must(uuid.NewV4()))
	systemID := core.Uuid(uuid.Must(uuid.NewV4()))
	provider := &mockConnectStatusProvider{
		mockConnectProvider: &mockConnectProvider{
			connection: &connections.Connection{
				ID:     connID,
				Kind:   "kubernetes",
				Status: connections.NOTFOUND,
				Metadata: core.Map{
					connections.MeshsyncDeploymentModeMetadataKey: string(connections.MeshsyncDeploymentModeEmbedded),
				},
			},
		},
	}

	mch := models.NewMesheryControllersHelper(
		log,
		controllers.OperatorDeploymentConfig{},
		&database.Handler{DB: db, Mutex: &sync.Mutex{}},
		models.NewBroadcaster("test"),
		provider,
		&systemID,
	)
	started := make(chan struct{}, 1)
	stopped := make(chan struct{}, 1)
	mch.SetLibMeshsyncRunner(func(ctx context.Context, _ logger.Handler, _ ...libmeshsync.OptionsSetter) error {
		select {
		case started <- struct{}{}:
		default:
		}
		<-ctx.Done()
		select {
		case stopped <- struct{}{}:
		default:
		}
		return nil
	})

	machinectx := &MachineCtx{
		K8sContext: models.K8sContext{
			ID:           "test-ctx-notfound-recovery",
			Name:         "test-cluster",
			ConnectionID: connID.String(),
			Cluster: map[string]interface{}{
				"name":    "test-cluster",
				"cluster": map[string]interface{}{"server": "https://127.0.0.1:6443"},
			},
			Auth: map[string]interface{}{
				"name": "test-user",
				"user": map[string]interface{}{"token": "test-token"},
			},
			Server: "https://127.0.0.1:6443",
		},
		MesheryCtrlsHelper: mch,
		log:                log,
		OperatorTracker:    models.NewOperatorTracker(true),
	}
	machinectx.SetDisconnected(true)

	inst := &machines.StateMachine{
		ID:           connID,
		UserID:       userUUID,
		Name:         "kubernetes",
		InitialState: machines.InitialState,
		CurrentState: machines.InitialState,
		Context:      machinectx,
		Log:          log,
		Provider:     provider,
		States: machines.States{
			machines.InitialState: {
				Events: machines.Events{machines.Discovery: machines.DISCOVERED},
			},
			machines.DISCOVERED: {
				Events: machines.Events{machines.Connect: machines.CONNECTED},
				Action: &nextEventAction{next: machines.Connect},
			},
			machines.CONNECTED: {
				Action: &ConnectAction{},
			},
		},
	}

	ctx := context.Background()
	ctx = context.WithValue(ctx, models.ProviderCtxKey, models.Provider(provider))
	ctx = context.WithValue(ctx, models.TokenCtxKey, "test-token")
	ctx = context.WithValue(ctx, models.UserCtxKey, &models.User{ID: userUUID})

	da := &DisconnectAction{}
	if _, err := inst.SendEvent(ctx, machines.Discovery, nil); err != nil {
		t.Fatalf("expected NOTFOUND recovery Discovery to succeed, got: %v", err)
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for NOTFOUND recovery attach to start")
	}
	if machinectx.IsDisconnected() {
		t.Fatal("expected NOTFOUND recovery Discovery to clear disconnected flag")
	}
	if machinectx.LifecycleContext().Err() != nil {
		t.Fatal("expected NOTFOUND recovery Discovery to activate lifecycle context")
	}
	if provider.connection.Status != connections.CONNECTED {
		t.Fatalf("expected NOTFOUND recovery Discovery to persist %s, got %s", connections.CONNECTED, provider.connection.Status)
	}

	if _, _, err := da.Execute(ctx, machinectx, nil); err != nil {
		t.Fatalf("cleanup disconnect failed: %v", err)
	}
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for cleanup disconnect stop")
	}
	machinectx.detachWG.Wait()
}

func TestConnectAction_NilConnectionReturnsError(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to create test logger: %v", err)
	}

	connID := uuid.Must(uuid.NewV4())
	userUUID := core.Uuid(uuid.Must(uuid.NewV4()))
	provider := &mockConnectProvider{connection: nil}

	machinectx := &MachineCtx{
		K8sContext: models.K8sContext{
			ID:           "test-ctx-nil-conn",
			Name:         "test-cluster",
			ConnectionID: connID.String(),
		},
		log:             log,
		OperatorTracker: models.NewOperatorTracker(true),
	}

	ctx := context.Background()
	ctx = context.WithValue(ctx, models.ProviderCtxKey, models.Provider(provider))
	ctx = context.WithValue(ctx, models.TokenCtxKey, "test-token")
	ctx = context.WithValue(ctx, models.UserCtxKey, &models.User{ID: userUUID})

	ca := &ConnectAction{}
	nextEvent, evt, execErr := ca.Execute(ctx, machinectx, nil)
	if execErr == nil {
		t.Fatal("expected error when provider returns nil connection, got nil")
	}
	if nextEvent != machines.NoOp {
		t.Fatalf("expected nextEvent NoOp, got %v", nextEvent)
	}
	if evt == nil {
		t.Fatal("expected non-nil error event")
	}
}

func TestSendEvent_DiscoveryAfterDisconnectPreservesDisconnectedStateAndSkipsAttach(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to create test logger: %v", err)
	}

	connID := uuid.Must(uuid.NewV4())
	userUUID := core.Uuid(uuid.Must(uuid.NewV4()))
	provider := &mockConnectStatusProvider{
		mockConnectProvider: &mockConnectProvider{
			connection: &connections.Connection{
				ID:     connID,
				Kind:   "kubernetes",
				Status: connections.DISCONNECTED,
			},
		},
	}
	provider.lookup = func() (*connections.Connection, error) {
		stale := *provider.connection
		stale.Status = connections.CONNECTED
		return &stale, nil
	}

	mch := models.NewMesheryControllersHelper(
		log,
		controllers.OperatorDeploymentConfig{},
		nil,
		nil,
		provider,
		nil,
	)
	var libRuns atomic.Int32
	mch.SetLibMeshsyncRunner(func(ctx context.Context, _ logger.Handler, _ ...libmeshsync.OptionsSetter) error {
		libRuns.Add(1)
		<-ctx.Done()
		return nil
	})

	machinectx := &MachineCtx{
		K8sContext: models.K8sContext{
			ID:           "test-ctx-sendevent-discovery-race",
			Name:         "test-cluster",
			ConnectionID: connID.String(),
		},
		MesheryCtrlsHelper: mch,
		log:                log,
		OperatorTracker:    models.NewOperatorTracker(true),
	}
	machinectx.SetDisconnected(true)

	inst := &machines.StateMachine{
		ID:           connID,
		UserID:       userUUID,
		Name:         "kubernetes",
		InitialState: machines.InitialState,
		CurrentState: machines.InitialState,
		Context:      machinectx,
		Log:          log,
		Provider:     provider,
		States: machines.States{
			machines.InitialState: {
				Events: machines.Events{machines.Discovery: machines.DISCOVERED},
			},
			machines.DISCOVERED: {
				Events: machines.Events{machines.Connect: machines.CONNECTED},
				Action: &nextEventAction{next: machines.Connect},
			},
			machines.CONNECTED: {
				Action: &ConnectAction{},
			},
		},
	}

	ctx := context.Background()
	ctx = context.WithValue(ctx, models.ProviderCtxKey, models.Provider(provider))
	ctx = context.WithValue(ctx, models.TokenCtxKey, "test-token")
	ctx = context.WithValue(ctx, models.UserCtxKey, &models.User{ID: userUUID})

	evt, sendErr := inst.SendEvent(ctx, machines.Discovery, nil)
	if sendErr != nil {
		t.Fatalf("expected nil error on rejected background discovery, got: %v", sendErr)
	}
	if evt != nil {
		t.Fatalf("expected nil event on rejected background discovery, got: %+v", evt)
	}

	time.Sleep(50 * time.Millisecond)

	if provider.connection.Status != connections.DISCONNECTED {
		t.Fatalf("expected connection status to stay %s, got %s", connections.DISCONNECTED, provider.connection.Status)
	}
	if !machinectx.IsDisconnected() {
		t.Fatal("expected machine context disconnected flag to stay true")
	}
	if machinectx.LifecycleContext().Err() == nil {
		t.Fatal("expected machine context lifecycle context to remain canceled")
	}
	if inst.CurrentState != machines.InitialState {
		t.Fatalf("expected machine CurrentState to roll back to %s, got %s", machines.InitialState, inst.CurrentState)
	}
	if got := libRuns.Load(); got != 0 {
		t.Fatalf("expected 0 embedded attaches, got %d", got)
	}
}

func TestSendEvent_DiscoveryPrecheckErrorPreservesDisconnectTransition(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to create test logger: %v", err)
	}

	connID := uuid.Must(uuid.NewV4())
	userUUID := core.Uuid(uuid.Must(uuid.NewV4()))
	provider := &mockConnectStatusProvider{
		mockConnectProvider: &mockConnectProvider{
			connection: &connections.Connection{
				ID:     connID,
				Kind:   "kubernetes",
				Status: connections.CONNECTED,
			},
		},
		updateIfErr: errors.New("sqlite busy during precheck"),
	}

	mch := models.NewMesheryControllersHelper(
		log,
		controllers.OperatorDeploymentConfig{},
		nil,
		nil,
		provider,
		nil,
	)

	detached := make(chan struct{}, 1)
	machinectx := &MachineCtx{
		K8sContext: models.K8sContext{
			ID:           "test-ctx-precheck-error-disconnect",
			Name:         "test-cluster",
			ConnectionID: connID.String(),
		},
		MesheryCtrlsHelper: mch,
		log:                log,
		OperatorTracker:    models.NewOperatorTracker(true),
		detachFromClusterFn: func(_ context.Context, _ models.K8sContext) {
			select {
			case detached <- struct{}{}:
			default:
			}
		},
	}
	machinectx.SetDisconnected(false)

	initialState := Initial()
	registeredState := Registered()
	registeredState.Action = &nextEventAction{next: machines.Connect}

	inst := &machines.StateMachine{
		ID:           connID,
		UserID:       userUUID,
		Name:         "kubernetes",
		InitialState: machines.InitialState,
		CurrentState: machines.InitialState,
		Context:      machinectx,
		Log:          log,
		Provider:     provider,
		States: machines.States{
			machines.InitialState: initialState,
			machines.DISCOVERED: {
				Events: machines.Events{machines.Register: machines.REGISTERED},
				Action: &nextEventAction{next: machines.Register},
			},
			machines.REGISTERED:   registeredState,
			machines.CONNECTED:    Connected(),
			machines.DISCONNECTED: Disconnected(),
		},
	}

	ctx := context.Background()
	ctx = context.WithValue(ctx, models.ProviderCtxKey, models.Provider(provider))
	ctx = context.WithValue(ctx, models.TokenCtxKey, "test-token")
	ctx = context.WithValue(ctx, models.UserCtxKey, &models.User{ID: userUUID})

	if _, sendErr := inst.SendEvent(ctx, machines.Discovery, nil); sendErr != nil {
		t.Fatalf("expected deduplicated nil error on halted background discovery, got: %v", sendErr)
	}
	if inst.CurrentState != machines.InitialState {
		t.Fatalf("expected CurrentState to roll back to %s so Disconnect remains reachable, got %s", machines.InitialState, inst.CurrentState)
	}

	provider.updateIfErr = nil
	provider.connection.Status = connections.DISCONNECTED
	if _, discErr := inst.SendEvent(ctx, machines.Disconnect, nil); discErr != nil {
		t.Fatalf("expected queued Disconnect to succeed after precheck error, got: %v", discErr)
	}
	if inst.CurrentState != machines.DISCONNECTED {
		t.Fatalf("expected CurrentState %s after Disconnect, got %s", machines.DISCONNECTED, inst.CurrentState)
	}
	if !machinectx.IsDisconnected() {
		t.Fatal("expected machine context disconnected flag to be true after Disconnect")
	}
	if machinectx.LifecycleContext().Err() == nil {
		t.Fatal("expected machine context lifecycle context to be canceled after Disconnect")
	}
	select {
	case <-detached:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for DisconnectAction detach callback")
	}
	machinectx.detachWG.Wait()
}

func TestSendEvent_DiscoveryRefusalPreservesQueuedConnect(t *testing.T) {
	cases := []struct {
		name          string
		initialStatus connections.ConnectionStatus
		onFetch       func(*mockConnectStatusProvider)
	}{
		{
			name:          "fetched CONNECTED while lifecycle disconnected",
			initialStatus: connections.CONNECTED,
		},
		{
			name:          "fetched DISCONNECTED then operator saved CONNECTED before terminal write",
			initialStatus: connections.DISCONNECTED,
			onFetch: func(p *mockConnectStatusProvider) {
				var calls atomic.Int32
				p.lookup = func() (*connections.Connection, error) {
					snap := *p.connection
					if calls.Add(1) == 1 {
						// Return DISCONNECTED to ConnectAction's initial fetch while
						// advancing stored status to CONNECTED as a concurrent Connect would.
						snap.Status = connections.DISCONNECTED
						p.connection.Status = connections.CONNECTED
					}
					return &snap, nil
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			log, err := logger.New("test", logger.Options{})
			if err != nil {
				t.Fatalf("failed to create test logger: %v", err)
			}
			db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
			if err != nil {
				t.Fatalf("failed to open in-memory database: %v", err)
			}
			if err := db.AutoMigrate(&models.SystemSetting{}); err != nil {
				t.Fatalf("failed to migrate system_settings: %v", err)
			}

			connID := uuid.Must(uuid.NewV4())
			userUUID := core.Uuid(uuid.Must(uuid.NewV4()))
			systemID := core.Uuid(uuid.Must(uuid.NewV4()))
			provider := &mockConnectStatusProvider{
				mockConnectProvider: &mockConnectProvider{
					connection: &connections.Connection{
						ID:     connID,
						Kind:   "kubernetes",
						Status: tc.initialStatus,
						Metadata: core.Map{
							connections.MeshsyncDeploymentModeMetadataKey: string(connections.MeshsyncDeploymentModeEmbedded),
						},
					},
				},
			}
			if tc.onFetch != nil {
				tc.onFetch(provider)
			}

			mch := models.NewMesheryControllersHelper(
				log,
				controllers.OperatorDeploymentConfig{},
				&database.Handler{DB: db, Mutex: &sync.Mutex{}},
				models.NewBroadcaster("test"),
				provider,
				&systemID,
			)
			var libRuns atomic.Int32
			started := make(chan struct{}, 1)
			stopped := make(chan struct{}, 1)
			mch.SetLibMeshsyncRunner(func(ctx context.Context, _ logger.Handler, _ ...libmeshsync.OptionsSetter) error {
				libRuns.Add(1)
				select {
				case started <- struct{}{}:
				default:
				}
				<-ctx.Done()
				select {
				case stopped <- struct{}{}:
				default:
				}
				return nil
			})

			machinectx := &MachineCtx{
				K8sContext: models.K8sContext{
					ID:           "test-ctx-discovery-refusal-queued-connect",
					Name:         "test-cluster",
					ConnectionID: connID.String(),
					Cluster: map[string]interface{}{
						"name":    "test-cluster",
						"cluster": map[string]interface{}{"server": "https://127.0.0.1:6443"},
					},
					Auth: map[string]interface{}{
						"name": "test-user",
						"user": map[string]interface{}{"token": "test-token"},
					},
					Server: "https://127.0.0.1:6443",
				},
				MesheryCtrlsHelper: mch,
				log:                log,
				OperatorTracker:    models.NewOperatorTracker(true),
			}
			machinectx.SetDisconnected(true)

			inst := &machines.StateMachine{
				ID:           connID,
				UserID:       userUUID,
				Name:         "kubernetes",
				InitialState: machines.InitialState,
				CurrentState: machines.InitialState,
				Context:      machinectx,
				Log:          log,
				Provider:     provider,
				States: machines.States{
					machines.InitialState: Initial(),
					machines.DISCOVERED: {
						Events: machines.Events{machines.Connect: machines.CONNECTED},
						Action: &nextEventAction{next: machines.Connect},
					},
					machines.CONNECTED:    Connected(),
					machines.DISCONNECTED: Disconnected(),
				},
			}

			ctx := context.Background()
			ctx = context.WithValue(ctx, models.ProviderCtxKey, models.Provider(provider))
			ctx = context.WithValue(ctx, models.TokenCtxKey, "test-token")
			ctx = context.WithValue(ctx, models.UserCtxKey, &models.User{ID: userUUID})

			evt, sendErr := inst.SendEvent(ctx, machines.Discovery, nil)
			if sendErr != nil {
				t.Fatalf("expected nil error on refused Discovery, got: %v", sendErr)
			}
			if evt != nil {
				t.Fatalf("expected nil event on refused Discovery, got: %+v", evt)
			}
			if inst.CurrentState != machines.InitialState {
				t.Fatalf("expected CurrentState to roll back to %s so queued Connect can run, got %s", machines.InitialState, inst.CurrentState)
			}
			if !machinectx.IsDisconnected() {
				t.Fatal("expected refused Discovery to keep disconnected flag true")
			}
			if machinectx.LifecycleContext().Err() == nil {
				t.Fatal("expected refused Discovery to keep lifecycle context canceled")
			}
			if provider.connection.Status != connections.CONNECTED {
				t.Fatalf("expected stored status to stay %s, got %s", connections.CONNECTED, provider.connection.Status)
			}
			if got := libRuns.Load(); got != 0 {
				t.Fatalf("expected 0 attaches during refused Discovery, got %d", got)
			}

			connEvt, connErr := inst.SendEvent(ctx, machines.Connect, nil)
			if connErr != nil {
				t.Fatalf("expected queued explicit Connect to succeed, got: %v", connErr)
			}
			if connEvt == nil {
				t.Fatal("expected non-nil confirmation event from explicit Connect")
			}
			if inst.CurrentState != machines.CONNECTED {
				t.Fatalf("expected CurrentState %s after explicit Connect, got %s", machines.CONNECTED, inst.CurrentState)
			}
			select {
			case <-started:
			case <-time.After(2 * time.Second):
				t.Fatal("timed out waiting for explicit Connect attach to start")
			}
			if machinectx.IsDisconnected() {
				t.Fatal("expected explicit Connect to clear disconnected flag")
			}
			if machinectx.LifecycleContext().Err() != nil {
				t.Fatal("expected explicit Connect to activate lifecycle context")
			}
			if provider.connection.Status != connections.CONNECTED {
				t.Fatalf("expected stored status %s after explicit Connect, got %s", connections.CONNECTED, provider.connection.Status)
			}

			da := &DisconnectAction{}
			if _, _, err := da.Execute(ctx, machinectx, nil); err != nil {
				t.Fatalf("cleanup disconnect failed: %v", err)
			}
			select {
			case <-stopped:
			case <-time.After(2 * time.Second):
				t.Fatal("timed out waiting for cleanup disconnect stop")
			}
			machinectx.detachWG.Wait()
		})
	}
}

func TestConnectAction_RetriesTransientQueuedLookupFailureWithoutNewConnect(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to create test logger: %v", err)
	}

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	if err := db.AutoMigrate(&models.SystemSetting{}); err != nil {
		t.Fatalf("failed to migrate system_settings: %v", err)
	}

	connID := uuid.Must(uuid.NewV4())
	userUUID := core.Uuid(uuid.Must(uuid.NewV4()))
	systemID := core.Uuid(uuid.Must(uuid.NewV4()))

	connectedConn := &connections.Connection{
		ID:     connID,
		Kind:   "kubernetes",
		Status: connections.CONNECTED,
		Metadata: core.Map{
			connections.MeshsyncDeploymentModeMetadataKey: string(connections.MeshsyncDeploymentModeEmbedded),
		},
	}

	var machinectx *MachineCtx
	var lookupCount atomic.Int32

	failureObserved := make(chan struct{})
	retryObserved := make(chan struct{})

	provider := &mockConnectProvider{
		lookupWithStatus: func() (*connections.Connection, int, error) {
			switch lookupCount.Add(1) {
			case 1, 2:
				return connectedConn, http.StatusOK, nil
			case 3:
				close(failureObserved)
				return nil, http.StatusInternalServerError, errors.New("temporary provider failure")
			case 4:
				close(retryObserved)
				return connectedConn, http.StatusOK, nil
			default:
				return connectedConn, http.StatusOK, nil
			}
		},
	}

	mch := models.NewMesheryControllersHelper(
		log,
		controllers.OperatorDeploymentConfig{},
		&database.Handler{DB: db, Mutex: &sync.Mutex{}},
		models.NewBroadcaster("test"),
		provider,
		&systemID,
	)

	libStarted := make(chan int32, 4)
	libStopped := make(chan int32, 4)
	var libRuns atomic.Int32

	mch.SetLibMeshsyncRunner(func(ctx context.Context, _ logger.Handler, _ ...libmeshsync.OptionsSetter) error {
		n := libRuns.Add(1)
		libStarted <- n
		<-ctx.Done()
		libStopped <- n
		return nil
	})

	machinectx = &MachineCtx{
		K8sContext: models.K8sContext{
			ID:           "test-transient-queued-lookup",
			Name:         "test-cluster",
			ConnectionID: connID.String(),
			Cluster: map[string]interface{}{
				"name":    "test-cluster",
				"cluster": map[string]interface{}{"server": "https://127.0.0.1:6443"},
			},
			Auth: map[string]interface{}{
				"name": "test-user",
				"user": map[string]interface{}{"token": "test-token"},
			},
			Server: "https://127.0.0.1:6443",
		},
		MesheryCtrlsHelper: mch,
		log:                log,
		OperatorTracker:    models.NewOperatorTracker(true),
	}

	ctx := context.Background()
	ctx = context.WithValue(ctx, models.ProviderCtxKey, models.Provider(provider))
	ctx = context.WithValue(ctx, models.TokenCtxKey, "test-token")
	ctx = context.WithValue(ctx, models.UserCtxKey, &models.User{ID: userUUID})

	ca := &ConnectAction{}
	da := &DisconnectAction{}

	t.Cleanup(func() {
		if !machinectx.IsDisconnected() {
			_, _, _ = da.Execute(ctx, machinectx, nil)
		}
		machinectx.detachWG.Wait()

		if libRuns.Load() > 0 {
			select {
			case stopped := <-libStopped:
				if stopped != 1 {
					t.Errorf("expected embedded run 1 to stop, got run %d", stopped)
				}
			case <-time.After(5 * time.Second):
				t.Error("timed out waiting for embedded MeshSync shutdown")
			}
		}
	})

	// Hold controllerLock so the first background setup worker cannot
	// start before the second ConnectAction queues its retry.
	machinectx.controllerLock.Lock()
	lockHeld := true
	defer func() {
		if lockHeld {
			machinectx.controllerLock.Unlock()
		}
	}()

	if _, _, err := ca.Execute(ctx, machinectx, nil); err != nil {
		t.Fatalf("initial connect failed: %v", err)
	}

	if !machinectx.IsSetupInProgress() {
		t.Fatal("expected initial setup worker to be running")
	}

	if machinectx.IsRetryPending() {
		t.Fatal("retryPending was true before the overlapping ConnectAction queued a retry")
	}

	// This is a real overlapping ConnectAction, not a direct mutation
	// of retryPending.
	if _, _, err := ca.Execute(ctx, machinectx, nil); err != nil {
		t.Fatalf("overlapping connect failed: %v", err)
	}

	if !machinectx.IsRetryPending() {
		t.Fatal("expected overlapping ConnectAction to queue a retry")
	}

	// Allow the setup worker to proceed.
	machinectx.controllerLock.Unlock()
	lockHeld = false

	select {
	case <-failureObserved:
	case <-time.After(5 * time.Second):
		t.Fatal("worker never reached the transient provider lookup failure")
	}

	select {
	case <-retryObserved:
	case <-time.After(5 * time.Second):
		t.Fatalf(
			"setup worker did not retry the transient lookup without another ConnectAction; lookups=%d",
			lookupCount.Load(),
		)
	}

	// Wait for the worker to finish its successful recovery pass.
	deadline := time.Now().Add(5 * time.Second)
	for machinectx.IsSetupInProgress() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}

	if machinectx.IsSetupInProgress() {
		t.Fatal("setup worker did not finish after successful retry")
	}

	// Verify that the successful retry actually started embedded MeshSync.
	select {
	case run := <-libStarted:
		if run != 1 {
			t.Fatalf("expected embedded MeshSync run 1, got run %d", run)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("provider retry succeeded but embedded MeshSync never started; lookups=%d", lookupCount.Load())
	}

	if got := libRuns.Load(); got != 1 {
		t.Fatalf("expected exactly one embedded MeshSync run, got %d", got)
	}

	if got := lookupCount.Load(); got != 4 {
		t.Fatalf("expected exactly 4 lookups, got %d", got)
	}

	if machinectx.IsRetryPending() {
		t.Fatal("retryPending remained true after setup completed")
	}

	if machinectx.IsDisconnected() {
		t.Fatal("transient provider failure marked the connection disconnected")
	}
}
func TestConnectAction_QueuedLookupDoesNotRetryTerminalFailures(t *testing.T) {
	cases := []struct {
		name   string
		status int
	}{
		{name: "forbidden", status: http.StatusForbidden},
		{name: "not_found", status: http.StatusNotFound},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			log, err := logger.New("test", logger.Options{})
			if err != nil {
				t.Fatalf("failed to create logger: %v", err)
			}

			connID := uuid.Must(uuid.NewV4())
			userUUID := core.Uuid(uuid.Must(uuid.NewV4()))
			systemID := core.Uuid(uuid.Must(uuid.NewV4()))

			connectedConn := &connections.Connection{
				ID:     connID,
				Kind:   "kubernetes",
				Status: connections.CONNECTED,
			}

			var lookupCount atomic.Int32
			failureObserved := make(chan struct{})

			provider := &mockConnectProvider{
				lookupWithStatus: func() (*connections.Connection, int, error) {
					switch lookupCount.Add(1) {
					case 1, 2:
						return connectedConn, http.StatusOK, nil
					case 3:
						close(failureObserved)
						return nil, tc.status, errors.New("terminal provider failure")
					default:
						return connectedConn, http.StatusOK, nil
					}
				},
			}

			mch := models.NewMesheryControllersHelper(
				log,
				controllers.OperatorDeploymentConfig{},
				nil,
				models.NewBroadcaster("test"),
				provider,
				&systemID,
			)

			machinectx := &MachineCtx{
				K8sContext: models.K8sContext{
					ID:           "test-terminal-lookup",
					Name:         "test-cluster",
					ConnectionID: connID.String(),
				},
				MesheryCtrlsHelper: mch,
				log:                log,
				OperatorTracker:    models.NewOperatorTracker(true),
			}

			ctx := context.Background()
			ctx = context.WithValue(ctx, models.ProviderCtxKey, models.Provider(provider))
			ctx = context.WithValue(ctx, models.TokenCtxKey, "test-token")
			ctx = context.WithValue(ctx, models.UserCtxKey, &models.User{ID: userUUID})

			ca := &ConnectAction{}

			machinectx.controllerLock.Lock()
			lockHeld := true

			defer func() {
				if lockHeld {
					machinectx.controllerLock.Unlock()
				}
			}()

			if _, _, err := ca.Execute(ctx, machinectx, nil); err != nil {
				t.Fatalf("initial connect failed: %v", err)
			}

			if _, _, err := ca.Execute(ctx, machinectx, nil); err != nil {
				t.Fatalf("overlapping connect failed: %v", err)
			}

			if !machinectx.IsRetryPending() {
				t.Fatal("expected overlapping connect to queue a retry")
			}

			machinectx.controllerLock.Unlock()
			lockHeld = false

			select {
			case <-failureObserved:
			case <-time.After(5 * time.Second):
				t.Fatal("worker never reached terminal provider failure")
			}

			deadline := time.Now().Add(5 * time.Second)
			for machinectx.IsSetupInProgress() && time.Now().Before(deadline) {
				time.Sleep(10 * time.Millisecond)
			}

			if machinectx.IsSetupInProgress() {
				t.Fatal("worker did not exit after terminal provider failure")
			}

			if got := lookupCount.Load(); got != 3 {
				t.Fatalf("expected exactly 3 lookups without retry, got %d", got)
			}

			if machinectx.IsDisconnected() {
				t.Fatal("terminal lookup failure unexpectedly disconnected the machine")
			}
		})
	}
}

func TestConnectAction_DisconnectReconnectDuringQueuedLookupDoesNotUseStaleConfig(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to create test logger: %v", err)
	}

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}
	if err := db.AutoMigrate(&models.SystemSetting{}); err != nil {
		t.Fatalf("failed to migrate system_settings: %v", err)
	}

	connID := uuid.Must(uuid.NewV4())
	userUUID := core.Uuid(uuid.Must(uuid.NewV4()))
	systemID := core.Uuid(uuid.Must(uuid.NewV4()))

	var statusMu sync.Mutex

	conn := &connections.Connection{
		ID:     connID,
		Kind:   "kubernetes",
		Status: connections.CONNECTED,
		Metadata: core.Map{
			connections.MeshsyncDeploymentModeMetadataKey: string(connections.MeshsyncDeploymentModeEmbedded),
		},
	}

	var lookupCalls atomic.Int32

	retryLookupEntered := make(chan struct{}, 1)
	releaseRetryLookup := make(chan struct{})
	pass1Attached := make(chan struct{}, 1)
	releasePass1 := make(chan struct{})

	var pass1Held atomic.Bool

	var releasePass1Once sync.Once
	var releaseRetryOnce sync.Once

	unblockPass1 := func() {
		releasePass1Once.Do(func() {
			close(releasePass1)
		})
	}

	unblockRetryLookup := func() {
		releaseRetryOnce.Do(func() {
			close(releaseRetryLookup)
		})
	}

	provider := &mockConnectProvider{
		lookup: func() (*connections.Connection, error) {
			call := lookupCalls.Add(1)

			// Capture the connection snapshot BEFORE blocking.
			statusMu.Lock()
			copyConn := *conn
			copyConn.Metadata = core.Map{}
			for k, v := range conn.Metadata {
				copyConn.Metadata[k] = v
			}
			statusMu.Unlock()

			if call == 3 {
				select {
				case retryLookupEntered <- struct{}{}:
				default:
				}

				// Return the old snapshot only after disconnect/reconnect.
				<-releaseRetryLookup
			}

			return &copyConn, nil
		},
		onSystemEvent: func(ev events.Event) {
			if ev.Description == "MeshSync connected in embedded mode" &&
				pass1Held.CompareAndSwap(false, true) {
				select {
				case pass1Attached <- struct{}{}:
				default:
				}

				<-releasePass1
			}
		},
	}

	mch := models.NewMesheryControllersHelper(
		log,
		controllers.OperatorDeploymentConfig{},
		&database.Handler{DB: db, Mutex: &sync.Mutex{}},
		models.NewBroadcaster("test"),
		provider,
		&systemID,
	)

	var libRuns atomic.Int32
	libStarted := make(chan int32, 4)
	libStopped := make(chan int32, 4)

	var eventsMu sync.Mutex
	var runEvents []string
	runNamespaces := make(map[int32][]string)

	recordEvent := func(ev string) {
		eventsMu.Lock()
		runEvents = append(runEvents, ev)
		eventsMu.Unlock()
	}

	mch.SetLibMeshsyncRunner(
		func(ctx context.Context, _ logger.Handler, opts ...libmeshsync.OptionsSetter) error {

			var effectiveOptions libmeshsync.Options
			for _, setOption := range opts {
				setOption(&effectiveOptions)
			}

			n := libRuns.Add(1)

			eventsMu.Lock()
			runEvents = append(runEvents, fmt.Sprintf("start:%d", n))
			runNamespaces[n] = append([]string(nil), effectiveOptions.OnlyK8sNamespaces...)
			eventsMu.Unlock()

			libStarted <- n
			<-ctx.Done()

			recordEvent(fmt.Sprintf("stop:%d", n))
			libStopped <- n
			return nil
		},
	)

	machinectx := &MachineCtx{
		K8sContext: models.K8sContext{
			ID:           "test-disconnect-reconnect-stale-lookup",
			Name:         "test-cluster",
			ConnectionID: connID.String(),
			Cluster: map[string]interface{}{
				"name":    "test-cluster",
				"cluster": map[string]interface{}{"server": "https://127.0.0.1:6443"},
			},
			Auth: map[string]interface{}{
				"name": "test-user",
				"user": map[string]interface{}{"token": "test-token"},
			},
			Server: "https://127.0.0.1:6443",
		},
		MesheryCtrlsHelper: mch,
		log:                log,
		OperatorTracker:    models.NewOperatorTracker(true),
	}

	ctx := context.Background()
	ctx = context.WithValue(ctx, models.ProviderCtxKey, models.Provider(provider))
	ctx = context.WithValue(ctx, models.TokenCtxKey, "test-token")
	ctx = context.WithValue(ctx, models.UserCtxKey, &models.User{ID: userUUID})

	ca := &ConnectAction{}
	da := &DisconnectAction{}

	t.Cleanup(func() {
		unblockPass1()
		unblockRetryLookup()

		if !machinectx.IsDisconnected() {
			_, _, _ = da.Execute(ctx, machinectx, nil)
		}

		machinectx.detachWG.Wait()
	})

	// 1. Start the initial connection with configuration A.
	if _, _, err := ca.Execute(ctx, machinectx, nil); err != nil {
		t.Fatalf("initial connect failed: %v", err)
	}

	select {
	case <-pass1Attached:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for initial embedded attach")
	}

	select {
	case run := <-libStarted:
		if run != 1 {
			t.Fatalf("expected initial run 1, got %d", run)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for initial MeshSync run")
	}

	// 2. Queue a retry while the first setup pass is held.
	if _, _, err := ca.Execute(ctx, machinectx, nil); err != nil {
		t.Fatalf("overlapping connect failed: %v", err)
	}

	if !machinectx.IsRetryPending() {
		t.Fatal("expected overlapping ConnectAction to queue a retry")
	}

	unblockPass1()

	// 3. The worker captures configuration A in its queued provider lookup.
	select {
	case <-retryLookupEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for queued provider lookup")
	}

	// 4. Perform an actual disconnect while that lookup remains blocked.
	if _, _, err := da.Execute(ctx, machinectx, nil); err != nil {
		t.Fatalf("disconnect failed: %v", err)
	}

	select {
	case stopped := <-libStopped:
		if stopped != 1 {
			t.Fatalf("expected run 1 to stop, got %d", stopped)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for initial MeshSync run to stop")
	}

	machinectx.detachWG.Wait()

	// 5. Change the stored connection to configuration B.
	statusMu.Lock()
	conn.Metadata[connections.ControllersConfigMetadataKey] =
		`{"meshsync":{"outputNamespaces":["default"]}}`
	statusMu.Unlock()

	// 6. Reconnect while the old provider lookup is still blocked.
	if _, _, err := ca.Execute(ctx, machinectx, nil); err != nil {
		t.Fatalf("reconnect failed: %v", err)
	}

	if !machinectx.IsRetryPending() {
		t.Fatal("expected reconnect to queue a new setup retry")
	}

	// 7. Release the old lookup. It returns its captured configuration A.
	unblockRetryLookup()

	select {
	case run := <-libStarted:
		if run != 2 {
			t.Fatalf("expected exactly one new run, got run %d", run)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for reconnect MeshSync run")
	}

	deadline := time.Now().Add(5 * time.Second)
	for machinectx.IsSetupInProgress() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}

	if machinectx.IsSetupInProgress() {
		t.Fatal("setup worker did not finish")
	}

	// Configuration A must not be attached as an intermediate setup pass.
	eventsMu.Lock()
	gotEvents := append([]string(nil), runEvents...)
	eventsMu.Unlock()

	wantEvents := []string{
		"start:1",
		"stop:1",
		"start:2",
	}

	if len(gotEvents) != len(wantEvents) {
		t.Errorf("unexpected MeshSync lifecycle events: got %v, want %v", gotEvents, wantEvents)
	} else {
		for i := range wantEvents {
			if gotEvents[i] != wantEvents[i] {
				t.Errorf("events[%d] = %q, want %q; all events: %v",
					i, gotEvents[i], wantEvents[i], gotEvents)
			}
		}
	}

	eventsMu.Lock()
	run1Namespaces := append([]string(nil), runNamespaces[1]...)
	run2Namespaces := append([]string(nil), runNamespaces[2]...)
	eventsMu.Unlock()

	if len(run1Namespaces) != 0 {
		t.Errorf("expected initial run to use unrestricted namespaces, got %v", run1Namespaces)
	}

	if len(run2Namespaces) != 1 || run2Namespaces[0] != "default" {
		t.Errorf("expected reconnect run to use configuration B outputNamespaces [default], got %v", run2Namespaces)
	}

	if _, _, err := da.Execute(ctx, machinectx, nil); err != nil {
		t.Fatalf("cleanup disconnect failed: %v", err)
	}

	select {
	case stopped := <-libStopped:
		if stopped != 2 {
			t.Fatalf("expected run 2 to stop during cleanup, got %d", stopped)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for cleanup MeshSync stop")
	}

	machinectx.detachWG.Wait()
}
func TestLookupQueuedConnectionAcceptsSuccessfulLookupWithPendingRetry(t *testing.T) {
	connID := uuid.Must(uuid.NewV4())
	connectedConn := &connections.Connection{
		ID:     connID,
		Kind:   "kubernetes",
		Status: connections.CONNECTED,
	}

	lookupStarted := make(chan struct{}, 2)
	releaseLookup := make(chan struct{})
	var calls atomic.Int32

	provider := &mockConnectProvider{
		lookupWithStatus: func() (*connections.Connection, int, error) {
			calls.Add(1)
			lookupStarted <- struct{}{}
			<-releaseLookup
			return connectedConn, http.StatusOK, nil
		},
	}

	machinectx := &MachineCtx{}

	type result struct {
		conn *connections.Connection
		ok   bool
	}
	resultCh := make(chan result, 1)

	go func() {
		conn, _, _, ok := lookupQueuedConnection(
			machinectx, provider, "test-token", connID,
		)
		resultCh <- result{conn: conn, ok: ok}
	}()

	select {
	case <-lookupStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("provider lookup did not start")
	}

	machinectx.setupLock.Lock()
	machinectx.retryPending = true
	machinectx.setupLock.Unlock()

	close(releaseLookup)

	select {
	case got := <-resultCh:
		if !got.ok || got.conn == nil || got.conn.Status != connections.CONNECTED {
			t.Fatal("expected successful connected lookup to be accepted")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("lookup did not finish")
	}

	if got := calls.Load(); got != 1 {
		t.Fatalf("expected one provider lookup, got %d", got)
	}

	if !machinectx.IsRetryPending() {
		t.Fatal("expected pending retry to remain scheduled")
	}
}

func TestQueuedLookupRetryDelay(t *testing.T) {
	tests := []struct {
		name       string
		status     int
		retryAfter string
		retry      int
		want       time.Duration
		wantRetry  bool
	}{
		{
			name:      "request timeout uses exponential backoff",
			status:    http.StatusRequestTimeout,
			retry:     1,
			want:      100 * time.Millisecond,
			wantRetry: true,
		},
		{
			name:       "429 respects provider Retry-After",
			status:     http.StatusTooManyRequests,
			retryAfter: "7",
			retry:      1,
			want:       7 * time.Second,
			wantRetry:  true,
		},
		{
			name:      "429 without metadata uses exponential backoff",
			status:    http.StatusTooManyRequests,
			retry:     2,
			want:      200 * time.Millisecond,
			wantRetry: true,
		},
		{
			name:       "5xx uses exponential backoff",
			status:     http.StatusServiceUnavailable,
			retryAfter: "7",
			retry:      3,
			want:       400 * time.Millisecond,
			wantRetry:  true,
		},
		{
			name:       "oversized provider delay is not shortened",
			status:     http.StatusTooManyRequests,
			retryAfter: "9223372037",
			retry:      1,
			wantRetry:  false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var err error
			if tc.retryAfter != "" {
				err = httputil.WithProviderRetryAfter(
					errors.New("provider rate limited"),
					tc.retryAfter,
				)
			}

			got, canRetry := queuedLookupRetryDelay(
				tc.status,
				err,
				tc.retry,
			)

			if canRetry != tc.wantRetry {
				t.Fatalf("canRetry = %v, want %v", canRetry, tc.wantRetry)
			}

			if got != tc.want {
				t.Errorf("delay = %v, want %v", got, tc.want)
			}
		})
	}
}
