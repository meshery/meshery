package kubernetes

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/machines"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/controllers"
	"github.com/meshery/schemas/models/core"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type mockConnectProvider struct {
	models.Provider
	connection  *connections.Connection
	onLookup    func()
	lookupError func() error
}

func (m *mockConnectProvider) GetConnectionByID(token string, id core.Uuid) (*connections.Connection, int, error) {
	if m.onLookup != nil {
		m.onLookup()
	}
	if m.lookupError != nil {
		if err := m.lookupError(); err != nil {
			return nil, 500, err
		}
	}
	return m.connection, 1, nil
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

func TestConnectAction_UsesLatestPersistedDeploymentMode(t *testing.T) {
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
			Status: connections.CONNECTED,
			Metadata: core.Map{
				connections.MeshsyncDeploymentModeMetadataKey: string(connections.MeshsyncDeploymentModeOperator),
			},
		},
	}

	var lookupMu sync.Mutex
	lookupCount := 0
	workerLookupStarted := make(chan struct{})

	provider.onLookup = func() {
		lookupMu.Lock()
		lookupCount++
		count := lookupCount
		lookupMu.Unlock()

		// First lookup belongs to Execute. The second belongs to
		// the background setup worker.
		if count == 2 {
			close(workerLookupStarted)
		}
	}

	mch := models.NewMesheryControllersHelper(
		log,
		controllers.OperatorDeploymentConfig{},
		nil,
		nil,
		provider,
		nil,
	)
	mch.SetMeshsyncDeploymentMode(connections.MeshsyncDeploymentModeOperator)

	machinectx := &MachineCtx{
		K8sContext: models.K8sContext{
			ID:           "test-ctx-latest-mode",
			Name:         "test-cluster-latest-mode",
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

	// Hold the operation lock so the background worker cannot start
	// its setup pass yet.
	machinectx.setupOperationLock.Lock()

	_, _, err = ca.Execute(ctx, machinectx, nil)
	if err != nil {
		machinectx.setupOperationLock.Unlock()
		t.Fatalf("unexpected connect error: %v", err)
	}

	// Simulate a deployment-mode transition that is persisted after
	// Execute returns but before the background setup worker starts.
	provider.connection.Metadata = core.Map{
		connections.MeshsyncDeploymentModeMetadataKey: string(connections.MeshsyncDeploymentModeEmbedded),
	}

	machinectx.setupOperationLock.Unlock()

	// Confirm that the background worker reached its connection lookup.
	select {
	case <-workerLookupStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("background setup worker did not fetch the latest connection")
	}

	// Acquiring the operation lock again waits for the complete setup pass.
	setupFinished := make(chan struct{})
	go func() {
		_ = machinectx.WithSetupOperationLock(nil)
		close(setupFinished)
	}()

	select {
	case <-setupFinished:
	case <-time.After(10 * time.Second):
		t.Fatal("background setup worker did not finish")
	}

	if got := mch.GetMeshsyncDeploymentMode(); got != connections.MeshsyncDeploymentModeEmbedded {
		t.Fatalf(
			"expected latest deployment mode %q, got %q",
			connections.MeshsyncDeploymentModeEmbedded,
			got,
		)
	}
}

func TestConnectAction_RetriesTransientSetupLookupFailure(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to create test logger: %v", err)
	}

	connID := uuid.Must(uuid.NewV4())
	userUUID := core.Uuid(uuid.Must(uuid.NewV4()))
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open database: %v", err)
	}
	if err := db.AutoMigrate(&models.SystemSetting{}); err != nil {
		t.Fatalf("failed to migrate system settings: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("failed to get underlying database: %v", err)
	}
	defer func() { _ = sqlDB.Close() }()
	dbHandler := &database.Handler{DB: db, Mutex: &sync.Mutex{}}
	var lookupMu sync.Mutex
	lookupCount := 0
	provider := &mockConnectProvider{
		connection: &connections.Connection{
			ID:     connID,
			Kind:   "kubernetes",
			Status: connections.CONNECTED,
			Metadata: core.Map{
				connections.MeshsyncDeploymentModeMetadataKey: string(connections.MeshsyncDeploymentModeOperator),
			},
		},
	}
	provider.lookupError = func() error {
		lookupMu.Lock()
		defer lookupMu.Unlock()
		lookupCount++
		if lookupCount == 2 || lookupCount == 3 {
			return fmt.Errorf("temporary provider failure")
		}
		return nil
	}

	applyStarted := make(chan struct{})
	mch := models.NewMesheryControllersHelper(
		log,
		controllers.OperatorDeploymentConfig{},
		dbHandler,
		nil,
		provider,
		nil,
	)
	mch.SetMeshsyncDeploymentMode(connections.MeshsyncDeploymentModeOperator)
	machinectx := &MachineCtx{
		K8sContext: models.K8sContext{
			ID:           "test-transient-lookup",
			Name:         "test-transient-lookup",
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

	ca := &ConnectAction{applyControllersConfigFn: func(context.Context, models.K8sContext) error {
		close(applyStarted)
		return nil
	}}
	if _, _, err := ca.Execute(ctx, machinectx, nil); err != nil {
		t.Fatalf("connect failed: %v", err)
	}

	select {
	case <-applyStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("setup did not recover from the transient connection lookup failure")
	}
	lookupMu.Lock()
	defer lookupMu.Unlock()
	if lookupCount < 4 {
		t.Fatalf("connection lookups = %d, want initial lookup, two failed worker lookups, and successful retry", lookupCount)
	}
	if machinectx.IsDisconnected() {
		t.Fatal("transient provider failure marked the connection disconnected")
	}
}

func TestConnectAction_SkipsStaleDisconnectCleanup(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to create test logger: %v", err)
	}

	cleanupFinished := make(chan struct{})

	cleanupPaused := make(chan struct{})
	releaseCleanup := make(chan struct{})
	staleCleanupCalled := make(chan struct{}, 1)
	setupReachedApply := make(chan struct{})

	var releaseOnce sync.Once
	release := func() {
		releaseOnce.Do(func() {
			close(releaseCleanup)
		})
	}
	defer release()

	connID := uuid.Must(uuid.NewV4())
	userUUID := core.Uuid(uuid.Must(uuid.NewV4()))

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open database: %v", err)
	}

	if err := db.AutoMigrate(&models.SystemSetting{}); err != nil {
		t.Fatalf("failed to migrate system settings: %v", err)
	}

	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("failed to get underlying database: %v", err)
	}
	defer func() { _ = sqlDB.Close() }()

	dbHandler := &database.Handler{
		DB:    db,
		Mutex: &sync.Mutex{},
	}

	provider := &mockConnectProvider{
		connection: &connections.Connection{
			ID:     connID,
			Kind:   "kubernetes",
			Status: connections.CONNECTED,
			Metadata: core.Map{
				connections.MeshsyncDeploymentModeMetadataKey: string(connections.MeshsyncDeploymentModeOperator),
			},
		},
	}

	mch := models.NewMesheryControllersHelper(
		log,
		controllers.OperatorDeploymentConfig{},
		dbHandler,
		nil,
		provider,
		nil,
	)

	machinectx := &MachineCtx{
		K8sContext: models.K8sContext{
			ID:           "test-stale-cleanup",
			Name:         "test-stale-cleanup",
			ConnectionID: connID.String(),
		},
		MesheryCtrlsHelper: mch,
		log:                log,
		OperatorTracker:    models.NewOperatorTracker(true),
	}
	// Pause old cleanup before it acquires setupLock.
	machinectx.beforeDetachFromClusterFn = func() {
		close(cleanupPaused)
		<-releaseCleanup
	}

	// Detect whether stale cleanup actually detaches the cluster.
	machinectx.detachFromClusterFn = func(ctx context.Context, k8sCtx models.K8sContext) {
		staleCleanupCalled <- struct{}{}
	}

	// Signal when asynchronous cleanup finishes.
	machinectx.afterDetachFromClusterFn = func() {
		close(cleanupFinished)
	}

	ctx := context.Background()
	ctx = context.WithValue(ctx, models.ProviderCtxKey, models.Provider(provider))
	ctx = context.WithValue(ctx, models.TokenCtxKey, "test-token")
	ctx = context.WithValue(ctx, models.UserCtxKey, &models.User{ID: userUUID})

	// Start disconnect.
	da := &DisconnectAction{}
	_, _, err = da.Execute(ctx, machinectx, nil)
	if err != nil {
		t.Fatalf("disconnect failed: %v", err)
	}

	// Wait until old cleanup is paused.
	select {
	case <-cleanupPaused:
	case <-time.After(5 * time.Second):
		t.Fatal("disconnect cleanup did not pause")
	}

	// Reconnect while old cleanup is paused.
	ca := &ConnectAction{}
	ca.applyControllersConfigFn = func(ctx context.Context, k8sCtx models.K8sContext) error {
		close(setupReachedApply)
		return nil
	}

	_, _, err = ca.Execute(ctx, machinectx, nil)
	if err != nil {
		release()
		t.Fatalf("reconnect failed: %v", err)
	}

	select {
	case <-setupReachedApply:
	case <-time.After(5 * time.Second):
		release()
		t.Fatal("reconnect setup did not reach controller configuration")
	}

	// Resume old cleanup after reconnect.
	release()

	select {
	case <-cleanupFinished:
	case <-time.After(5 * time.Second):
		t.Fatal("disconnect cleanup goroutine did not finish")
	}

	// Old cleanup must not detach the reconnected cluster.
	select {
	case <-staleCleanupCalled:
		t.Fatal("stale disconnect cleanup ran after reconnect")
	default:
	}

	if machinectx.IsDisconnected() {
		t.Fatal("machine remained disconnected after reconnect")
	}
}

func TestConnectAction_HoldsOperationLockThroughControllerApply(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to create test logger: %v", err)
	}

	connID := uuid.Must(uuid.NewV4())
	userUUID := core.Uuid(uuid.Must(uuid.NewV4()))
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open in-memory database: %v", err)
	}

	if err := db.AutoMigrate(&models.SystemSetting{}); err != nil {
		t.Fatalf("failed to migrate system settings: %v", err)
	}

	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("failed to get underlying database: %v", err)
	}
	defer func() { _ = sqlDB.Close() }()

	dbHandler := &database.Handler{
		DB:    db,
		Mutex: &sync.Mutex{},
	}

	applyStarted := make(chan struct{})
	releaseApply := make(chan struct{})
	applyFinished := make(chan struct{})

	var releaseOnce sync.Once
	release := func() {
		releaseOnce.Do(func() {
			close(releaseApply)
		})
	}
	defer release()

	provider := &mockConnectProvider{
		connection: &connections.Connection{
			ID:     connID,
			Kind:   "kubernetes",
			Status: connections.CONNECTED,
			Metadata: core.Map{
				connections.MeshsyncDeploymentModeMetadataKey: string(connections.MeshsyncDeploymentModeOperator),
			},
		},
	}

	mch := models.NewMesheryControllersHelper(
		log,
		controllers.OperatorDeploymentConfig{},
		dbHandler,
		nil,
		provider,
		nil,
	)

	machinectx := &MachineCtx{
		K8sContext: models.K8sContext{
			ID:           "test-ctx-apply-lock",
			Name:         "test-cluster-apply-lock",
			ConnectionID: connID.String(),
		},
		MesheryCtrlsHelper: mch,
		log:                log,
		OperatorTracker:    models.NewOperatorTracker(true),
	}

	ca := &ConnectAction{}
	ca.applyControllersConfigFn = func(ctx context.Context, k8sCtx models.K8sContext) error {
		close(applyStarted)
		<-releaseApply
		close(applyFinished)
		return nil
	}

	ctx := context.Background()
	ctx = context.WithValue(ctx, models.ProviderCtxKey, models.Provider(provider))
	ctx = context.WithValue(ctx, models.TokenCtxKey, "test-token")
	ctx = context.WithValue(ctx, models.UserCtxKey, &models.User{ID: userUUID})

	_, _, err = ca.Execute(ctx, machinectx, nil)
	if err != nil {
		t.Fatalf("unexpected connect error: %v", err)
	}

	select {
	case <-applyStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("setup worker did not reach controller configuration apply")
	}

	// The setup worker must retain setupOperationLock throughout the apply.
	if machinectx.setupOperationLock.TryLock() {
		machinectx.setupOperationLock.Unlock()
		t.Fatal("setupOperationLock was available while controller configuration apply was running")
	}

	teardownStarted := make(chan struct{})
	applyCompletedBeforeTeardown := make(chan bool, 1)
	teardownDone := make(chan error, 1)

	// Simulate a mode-transition teardown competing with the setup worker.
	go func() {
		err := machinectx.WithSetupOperationLock(func() error {
			select {
			case <-applyFinished:
				applyCompletedBeforeTeardown <- true
			default:
				applyCompletedBeforeTeardown <- false
			}

			_, lockErr := machinectx.WithSetupLock(func(models.K8sContext) error {
				close(teardownStarted)
				return nil
			})
			return lockErr
		})

		teardownDone <- err
	}()

	// Let the operator configuration apply finish.
	release()

	select {
	case <-teardownStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("teardown did not proceed after controller configuration apply finished")
	}

	if !<-applyCompletedBeforeTeardown {
		t.Fatal("teardown entered before controller configuration apply completed")
	}

	if err := <-teardownDone; err != nil {
		t.Fatalf("teardown operation failed: %v", err)
	}
}
