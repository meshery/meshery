package kubernetes

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/machines"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/events"
	"github.com/meshery/schemas/models/core"
	"github.com/stretchr/testify/require"
)

type pausedDisconnectAction struct {
	DisconnectAction
	entered chan struct{}
	release <-chan struct{}
}

func (a *pausedDisconnectAction) Execute(ctx context.Context, machineCtx interface{}, data interface{}) (machines.EventType, *events.Event, error) {
	next, event, err := a.DisconnectAction.Execute(ctx, machineCtx, data)
	close(a.entered)
	<-a.release
	return next, event, err
}

func TestLocalDisconnectEffectsFollowCommittedTransition(t *testing.T) {
	for _, superseded := range []bool{true, false} {
		name := "accepted detach serializes reactivation"
		if superseded {
			name = "superseded disconnect leaves controllers running"
		}
		t.Run(name, func(t *testing.T) {
			db, err := database.New(database.Options{Engine: database.SQLITE, Filename: filepath.Join(t.TempDir(), "meshery.db")})
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, db.DBClose()) })
			require.NoError(t, db.AutoMigrate(&connections.Connection{}))
			provider := &models.DefaultLocalProvider{ConnectionPersister: &models.ConnectionPersister{DB: &db}}
			conn, err := provider.ConnectionPersister.SaveConnection(&connections.Connection{Kind: "kubernetes", Status: connections.CONNECTED})
			require.NoError(t, err)
			log, err := logger.New("test", logger.Options{})
			require.NoError(t, err)
			sm, err := New(conn.ID.String(), uuid.Nil, log)
			require.NoError(t, err)
			start, release := make(chan struct{}), make(chan struct{})
			unblock := sync.OnceFunc(func() { close(release) })
			defer unblock()
			machineCtx := &MachineCtx{}
			lifecycle := machineCtx.LifecycleContext()
			if superseded {
				sm.States[machines.DISCONNECTED] = machines.State{Action: &pausedDisconnectAction{entered: start, release: release}}
			} else {
				machineCtx.detachFromClusterFn = func(context.Context, models.K8sContext) {
					close(start)
					<-release
				}
			}
			sm.Provider = provider
			sm.Context = machineCtx
			sm.CurrentState = machines.CONNECTED
			sm.ConnectionCreatedAt = &conn.CreatedAt
			actionDone := make(chan error, 1)
			go func() {
				_, err := sm.SendQueuedEvent(context.Background(), machines.Disconnect, conn)
				actionDone <- err
			}()
			select {
			case <-start:
			case <-time.After(5 * time.Second):
				t.Fatal("disconnect did not start")
			}
			if superseded {
				_, _, err := provider.UpdateConnectionStatusByID("", conn.ID, connections.DISCOVERED)
				require.NoError(t, err)
				unblock()
				require.NoError(t, <-actionDone)
				require.False(t, machineCtx.IsDisconnected())
				require.NoError(t, lifecycle.Err())
				return
			}
			require.NoError(t, <-actionDone)
			writeStarted, writeDone := make(chan struct{}), make(chan error, 1)
			go func() {
				close(writeStarted)
				_, _, err := provider.UpdateConnectionStatusByID("", conn.ID, connections.CONNECTED)
				writeDone <- err
			}()
			<-writeStarted
			select {
			case err := <-writeDone:
				t.Fatalf("reactivation crossed an accepted detach: %v", err)
			case <-time.After(200 * time.Millisecond):
			}
			unblock()
			require.NoError(t, <-writeDone)
			require.ErrorIs(t, lifecycle.Err(), context.Canceled)
		})
	}
}

// TestAssignInitialCtx_AttachesLoggerBeforeClientSetAssignment guards against
// a nil-pointer panic on login when a persisted K8s context can't be reached:
// GenerateKubeHandler errors → GenerateK8sClientSet hits its log.Warn path →
// interface-method-on-nil panic.
//
// The bug was an ordering mistake in AssignInitialCtx: machinectx.log was
// assigned AFTER AssignClientSetToContext, which threaded the still-nil
// log through GenerateClientSetAction → GenerateK8sClientSet. Any persisted
// context whose API server wasn't reachable (common: stale contexts from a
// remote provider pointing at clusters this host can't route to) produced
// the panic on every /api request that went through K8sFSMMiddleware.
//
// This test exercises AssignInitialCtx with a K8sContext whose API server
// is unreachable, which forces the error path previously responsible for
// the nil-deref panic. The assertions:
//   - no panic on the error path
//   - AssignInitialCtx surfaces the underlying AssignClientSetToContext error
//     (so the caller can handle it) and does not return a populated context
//   - machinectx.log is the exact logger we passed (proving the attach
//     happened before any action could consume it)
func TestAssignInitialCtx_AttachesLoggerBeforeClientSetAssignment(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to build test logger: %v", err)
	}

	// Fail fast on UUID generation so the event builder always sees a valid
	// user ID and the test setup is deterministic; silently leaving user.ID
	// unset would change the code path we're exercising.
	userID, err := uuid.NewV4()
	if err != nil {
		t.Fatalf("failed to generate user UUID: %v", err)
	}
	user := &models.User{ID: core.Uuid(userID)}

	sysID := core.Uuid(uuid.FromStringOrNil("00000000-0000-0000-0000-000000000000"))

	ctx := context.Background()
	ctx = context.WithValue(ctx, models.UserCtxKey, user)
	ctx = context.WithValue(ctx, models.SystemIDKey, &sysID)
	// ProviderCtxKey: a typed-nil is fine — AssignControllerHandlers is only
	// reached after AssignClientSetToContext, and that's the point we want
	// to defend. If AssignClientSetToContext returns an error we never reach
	// controller setup, which matches the production scenario.
	var provider models.Provider
	ctx = context.WithValue(ctx, models.ProviderCtxKey, provider)

	machinectx := &MachineCtx{
		K8sContext: models.K8sContext{
			// Deliberately empty: any unreachable/invalid kubeconfig is fine.
			// The point is to force GenerateKubeHandler to fail so the
			// previously panicking log.Warn path runs.
			Name:         "unreachable-test-context",
			Server:       "https://127.0.0.1:1", // RFC-reserved, refused instantly
			ConnectionID: uuid.Must(uuid.NewV4()).String(),
		},
		// clientset left nil to force AssignClientSetToContext to attempt
		// GenerateClientSetAction (the panicking path).
	}

	result, _, err := AssignInitialCtx(ctx, machinectx, log)

	// AssignClientSetToContext must fail for an unreachable/invalid context —
	// that's the exact production regression we're guarding. If this ever
	// returns nil here, either the test lost its repro or GenerateK8sClientSet
	// started tolerating unreachable servers, both of which invalidate this
	// guard.
	if err == nil {
		t.Fatal("expected AssignInitialCtx to return an error for an unreachable K8s context, got nil — the regression guard is no longer exercising the panicking path")
	}
	if result != nil {
		t.Fatalf("expected nil machine context on AssignClientSetToContext error, got %#v", result)
	}

	// Logger must be the exact instance we passed in: equality (not just
	// non-nil) proves the attach happened before AssignClientSetToContext
	// ran, which is the invariant the ordering fix establishes.
	if machinectx.log != log {
		t.Fatal("expected machinectx.log to be the logger passed into AssignInitialCtx and assigned before AssignClientSetToContext; a different or nil value reintroduces the login-panic ordering bug")
	}
}

func TestRegisteredState_HasNotFoundTransition(t *testing.T) {
	state := Registered()

	next, ok := state.Events[machines.NotFound]
	if !ok {
		t.Fatal("expected Registered state to define a NotFound transition")
	}

	if next != machines.NOTFOUND {
		t.Fatalf("expected NotFound transition to go to %q, got %q", machines.NOTFOUND, next)
	}
}

func TestAssignInitialCtx_NilContextDoesNotPanic(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to build test logger: %v", err)
	}

	machinectx := &MachineCtx{
		K8sContext: models.K8sContext{
			Name:         "unreachable-test-context",
			Server:       "https://127.0.0.1:1",
			ConnectionID: uuid.Must(uuid.NewV4()).String(),
		},
	}

	// Calling AssignInitialCtx with context.Background() where UserCtxKey and SystemIDKey are absent.
	// Previously this caused a nil-pointer dereference panic immediately when extracting user.ID or *sysID.
	result, _, err := AssignInitialCtx(context.Background(), machinectx, log)
	if err == nil {
		t.Fatal("expected AssignInitialCtx to return an error for an unreachable K8s context, got nil")
	}
	if result != nil {
		t.Fatalf("expected nil machine context on AssignClientSetToContext error, got %#v", result)
	}
}

// TestK8sContextSnapshot_ReturnsConsistentCopy guards the snapshot accessor
// the handlers use after GetContext: the copy must hold the stored values at
// snapshot time, and a later refresh (which replaces the whole struct under
// setupLock) must not change a snapshot taken earlier.
func TestK8sContextSnapshot_ReturnsConsistentCopy(t *testing.T) {
	machinectx := &MachineCtx{
		K8sContext: models.K8sContext{
			ID:     "ctx-1",
			Name:   "old",
			Server: "https://old:6443",
		},
	}

	snap := machinectx.K8sContextSnapshot()
	if snap.ID != "ctx-1" || snap.Name != "old" || snap.Server != "https://old:6443" {
		t.Fatalf("snapshot = %+v, want the stored context", snap)
	}

	// A refresh replaces the stored context under setupLock; the earlier
	// snapshot must keep the old values.
	machinectx.setupLock.Lock()
	machinectx.K8sContext = models.K8sContext{
		ID:     "ctx-2",
		Name:   "new",
		Server: "https://new:6443",
	}
	machinectx.setupLock.Unlock()

	if snap.Name != "old" || snap.Server != "https://old:6443" {
		t.Fatalf("earlier snapshot changed after a refresh: %+v", snap)
	}
	if got := machinectx.K8sContextSnapshot(); got.ID != "ctx-2" || got.Server != "https://new:6443" {
		t.Fatalf("snapshot after refresh = %+v, want the new context", got)
	}
}

// TestK8sContextSnapshot_ConcurrentRefreshDoesNotRace pins the race the
// accessor exists to close: a credential refresh replaces K8sContext under
// setupLock while a handler reads it. Reading through the snapshot must stay
// race-free under -race; reading the field directly (the old code) does not.
func TestK8sContextSnapshot_ConcurrentRefreshDoesNotRace(t *testing.T) {
	machinectx := &MachineCtx{
		K8sContext: models.K8sContext{
			ID:     "ctx-1",
			Server: "https://old:6443",
		},
	}
	newCtx := models.K8sContext{
		ID:     "ctx-2",
		Server: "https://new:6443",
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 500; i++ {
			machinectx.setupLock.Lock()
			machinectx.K8sContext = newCtx
			machinectx.setupLock.Unlock()
			machinectx.setupLock.Lock()
			machinectx.K8sContext = models.K8sContext{
				ID:     "ctx-1",
				Server: "https://old:6443",
			}
			machinectx.setupLock.Unlock()
		}
	}()
	for i := 0; i < 500; i++ {
		_ = machinectx.K8sContextSnapshot()
	}
	<-done
}

// TestWithConnectedK8sContext_HoldsLifecycleLock verifies that the
// lifecycle lock remains held throughout a connected operation.
func TestWithConnectedK8sContext_HoldsLifecycleLock(t *testing.T) {
	machinectx := &MachineCtx{
		K8sContext: models.K8sContext{ID: "ctx-1"},
	}

	connected, err := machinectx.WithConnectedK8sContext(func(ctx models.K8sContext) error {
		if ctx.ID != "ctx-1" {
			t.Errorf("context ID = %q, want ctx-1", ctx.ID)
		}

		if machinectx.lifecycleLock.TryLock() {
			machinectx.lifecycleLock.Unlock()
			t.Error("lifecycle lock was available during the connected operation")
		}
		return nil
	})
	if err != nil {
		t.Fatalf("connected operation failed: %v", err)
	}
	if !connected {
		t.Fatal("connected = false, want true")
	}

	if !machinectx.lifecycleLock.TryLock() {
		t.Fatal("lifecycle lock remained held after the connected operation")
	}
	machinectx.lifecycleLock.Unlock()

	machinectx.SetDisconnected(true)
	if !machinectx.IsDisconnected() {
		t.Fatal("expected machine to be disconnected after the connected operation")
	}
}

// TestWithConnectedK8sContext_SkipsDisconnectedMachine verifies that the
// callback is not invoked when the connection is already disconnected.
func TestWithConnectedK8sContext_SkipsDisconnectedMachine(t *testing.T) {
	machinectx := &MachineCtx{}
	machinectx.SetDisconnected(true)

	called := false
	connected, err := machinectx.WithConnectedK8sContext(func(models.K8sContext) error {
		called = true
		return nil
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if connected {
		t.Fatal("connected = true, want false")
	}
	if called {
		t.Fatal("callback was called for a disconnected machine")
	}
}

func TestMachineCtxLifecycleContextCancelledOnDisconnect(t *testing.T) {
	m := &MachineCtx{}

	ctx1 := m.LifecycleContext()
	if ctx1.Err() != nil {
		t.Fatalf("expected initial LifecycleContext to be active, got %v", ctx1.Err())
	}

	// Calling SetDisconnected(false) while already connected must NOT cancel active ctx1.
	m.SetDisconnected(false)
	if ctx1.Err() != nil {
		t.Fatalf("expected active LifecycleContext to stay active on SetDisconnected(false), got %v", ctx1.Err())
	}

	// Derived applyCtx simulates ConnectAction's 2m apply context.
	applyCtx, cancelApply := context.WithTimeout(ctx1, 2*time.Minute)
	defer cancelApply()

	m.SetDisconnected(true)
	select {
	case <-applyCtx.Done():
	case <-time.After(1 * time.Second):
		t.Fatal("expected applyCtx derived from LifecycleContext to cancel immediately on SetDisconnected(true)")
	}

	// Subsequent LifecycleContext while disconnected stays cancelled.
	if err := m.LifecycleContext().Err(); err == nil {
		t.Fatal("expected LifecycleContext while disconnected to be cancelled")
	}

	// Reconnecting issues a fresh active context distinct from ctx1 while ctx1 stays cancelled.
	m.SetDisconnected(false)
	ctx2 := m.LifecycleContext()
	if ctx2.Err() != nil {
		t.Fatalf("expected fresh LifecycleContext after SetDisconnected(false), got %v", ctx2.Err())
	}
	if ctx2 == ctx1 {
		t.Fatal("expected reconnected LifecycleContext to be a new context instance")
	}
	if ctx1.Err() == nil {
		t.Fatal("expected previous epoch lifecycle context to remain cancelled after reconnect")
	}
}

type mockFlushProvider struct {
	models.Provider
	tokenCh chan string
}

func (m *mockFlushProvider) LoadAllK8sContext(token string) ([]*models.K8sContext, error) {
	m.tokenCh <- token
	return nil, errors.New("stop flush")
}

func TestDisconnectAndDeleteDetachHTTPCancellation(t *testing.T) {
	type detachObservation struct {
		err         error
		token       string
		hasDeadline bool
		k8sCtxID    string
	}

	flushTokenCh := make(chan string, 1)
	provider := &mockFlushProvider{tokenCh: flushTokenCh}

	reqCtx, cancelReq := context.WithCancel(
		context.WithValue(
			context.WithValue(context.Background(), models.TokenCtxKey, "test-token"),
			models.ProviderCtxKey,
			models.Provider(provider),
		),
	)
	// Simulate HTTP handler returning and cancelling reqCtx immediately.
	cancelReq()

	// 1. DisconnectAction on a fresh connected MachineCtx
	discObservedCh := make(chan detachObservation, 1)
	mDisc := &MachineCtx{
		K8sContext: models.K8sContext{ID: "ctx-disconnect-test"},
		detachFromClusterFn: func(detachCtx context.Context, k8sCtx models.K8sContext) {
			tok, _ := detachCtx.Value(models.TokenCtxKey).(string)
			_, ok := detachCtx.Deadline()
			discObservedCh <- detachObservation{
				err:         detachCtx.Err(),
				token:       tok,
				hasDeadline: ok,
				k8sCtxID:    k8sCtx.ID,
			}
		},
	}
	discLifecycle := mDisc.LifecycleContext()
	da := &DisconnectAction{}
	if _, _, err := da.Execute(reqCtx, mDisc, nil); err != nil {
		t.Fatalf("DisconnectAction.Execute failed: %v", err)
	}
	if !mDisc.IsDisconnected() {
		t.Fatal("expected MachineCtx to be marked disconnected after DisconnectAction")
	}
	if discLifecycle.Err() == nil {
		t.Fatal("expected LifecycleContext to be cancelled after DisconnectAction")
	}

	select {
	case obs := <-discObservedCh:
		if obs.err != nil {
			t.Fatalf("expected DisconnectAction detach context to remain active after reqCtx cancellation, got %v", obs.err)
		}
		if obs.token != "test-token" {
			t.Fatalf("expected DisconnectAction detach context to preserve TokenCtxKey, got %q", obs.token)
		}
		if !obs.hasDeadline {
			t.Fatal("expected DisconnectAction detach context to have a bounded timeout")
		}
		if obs.k8sCtxID != "ctx-disconnect-test" {
			t.Fatalf("expected DisconnectAction detach k8sCtx.ID %q, got %q", "ctx-disconnect-test", obs.k8sCtxID)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for DisconnectAction async detach goroutine")
	}

	// 2. DeleteAction on a fresh connected MachineCtx
	delObservedCh := make(chan detachObservation, 1)
	mDel := &MachineCtx{
		K8sContext: models.K8sContext{ID: "ctx-delete-test"},
		detachFromClusterFn: func(detachCtx context.Context, k8sCtx models.K8sContext) {
			tok, _ := detachCtx.Value(models.TokenCtxKey).(string)
			_, ok := detachCtx.Deadline()
			delObservedCh <- detachObservation{
				err:         detachCtx.Err(),
				token:       tok,
				hasDeadline: ok,
				k8sCtxID:    k8sCtx.ID,
			}
		},
	}
	delLifecycle := mDel.LifecycleContext()
	del := &DeleteAction{}
	if _, _, err := del.Execute(reqCtx, mDel, nil); err != nil {
		t.Fatalf("DeleteAction.Execute failed: %v", err)
	}
	if !mDel.IsDisconnected() {
		t.Fatal("expected MachineCtx to be marked disconnected after DeleteAction")
	}
	if delLifecycle.Err() == nil {
		t.Fatal("expected LifecycleContext to be cancelled after DeleteAction")
	}

	select {
	case obs := <-delObservedCh:
		if obs.err != nil {
			t.Fatalf("expected DeleteAction detach context to remain active after reqCtx cancellation, got %v", obs.err)
		}
		if obs.token != "test-token" {
			t.Fatalf("expected DeleteAction detach context to preserve TokenCtxKey, got %q", obs.token)
		}
		if !obs.hasDeadline {
			t.Fatal("expected DeleteAction detach context to have a bounded timeout")
		}
		if obs.k8sCtxID != "ctx-delete-test" {
			t.Fatalf("expected DeleteAction detach k8sCtx.ID %q, got %q", "ctx-delete-test", obs.k8sCtxID)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for DeleteAction async detach goroutine")
	}

	select {
	case gotToken := <-flushTokenCh:
		if gotToken != "test-token" {
			t.Fatalf("expected FlushMeshSyncData to receive preserved TokenCtxKey %q, got %q", "test-token", gotToken)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for DeleteAction FlushMeshSyncData goroutine")
	}
}
