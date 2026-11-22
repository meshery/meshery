package kubernetes

import (
	"context"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/machines"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/schemas/models/core"
)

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

func TestWithSetupLock_WaitsForConnectionSetup(t *testing.T) {
	machinectx := &MachineCtx{
		K8sContext: models.K8sContext{ID: "ctx-1"},
	}

	// Simulate connection setup holding the lock.
	machinectx.setupLock.Lock()

	started := make(chan struct{})
	callbackDone := make(chan struct{})
	result := make(chan bool, 1)
	errResult := make(chan error, 1)

	go func() {
		close(started)

		connected, err := machinectx.WithSetupLock(func(ctx models.K8sContext) error {
			if machinectx.setupLock.TryLock() {
				machinectx.setupLock.Unlock()
				t.Errorf("setupLock should remain held during callback")
			}
			if ctx.ID != "ctx-1" {
				t.Errorf("context ID = %q, want ctx-1", ctx.ID)
			}
			close(callbackDone)
			return nil
		})
		if !machinectx.setupLock.TryLock() {
			t.Error("setupLock should be released after callback")
		} else {
			machinectx.setupLock.Unlock()
		}

		result <- connected
		errResult <- err
	}()

	<-started

	// The callback must remain blocked while setupLock is held.
	select {
	case <-callbackDone:
		t.Fatal("callback ran while connection setup held setupLock")
	case <-time.After(50 * time.Millisecond):
		// Expected: callback is waiting for setupLock.
	}

	// Allow the reconciliation operation to proceed.
	machinectx.setupLock.Unlock()

	select {
	case <-callbackDone:
	case <-time.After(2 * time.Second):
		t.Fatal("callback did not run after setupLock was released")
	}

	if err := <-errResult; err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !<-result {
		t.Fatal("connected = false, want true")
	}
}

func TestWithSetupLock_SkipsDisconnectedMachine(t *testing.T) {
	machinectx := &MachineCtx{}
	machinectx.SetDisconnected(true)

	called := false

	connected, err := machinectx.WithSetupLock(func(models.K8sContext) error {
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
		t.Fatal("callback ran for a disconnected machine")
	}
}
