package kubernetes

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/machines"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/controllers"
	"github.com/meshery/schemas/models/core"
)

type observedAsyncContext struct {
	errAfterCallerCancel error
	hasDeadline          bool
	token                string
	clustersCount        int
}

func observeContext(ctx context.Context) observedAsyncContext {
	_, hasDeadline := ctx.Deadline()
	tok, _ := ctx.Value(models.TokenCtxKey).(string)
	clusters, _ := ctx.Value(models.AllKubeClusterKey).([]*models.K8sContext)
	return observedAsyncContext{
		errAfterCallerCancel: ctx.Err(),
		hasDeadline:          hasDeadline,
		token:                tok,
		clustersCount:        len(clusters),
	}
}

func newLifecycleTestMachine(t *testing.T, initialState machines.StateType, provider models.Provider, mch *models.MesheryControllersHelper) (*machines.StateMachine, *MachineCtx, core.Uuid) {
	t.Helper()

	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to create test logger: %v", err)
	}

	connID := uuid.Must(uuid.NewV4())
	machinectx := &MachineCtx{
		K8sContext: models.K8sContext{
			ID:           "ctx-" + connID.String(),
			Name:         "test-cluster",
			ConnectionID: connID.String(),
		},
		MesheryCtrlsHelper: mch,
		log:                log,
		OperatorTracker:    models.NewOperatorTracker(true),
	}

	sm := &machines.StateMachine{
		ID:            core.Uuid(connID),
		Name:          "kubernetes",
		InitialState:  machines.InitialState,
		CurrentState:  initialState,
		PreviousState: machines.InitialState,
		Log:           log,
		Context:       machinectx,
		States: machines.States{
			machines.REGISTERED:   Registered(),
			machines.CONNECTED:    Connected(),
			machines.DISCONNECTED: Disconnected(),
			machines.DELETED:      Delete(),
		},
	}
	return sm, machinectx, core.Uuid(connID)
}

func TestConnectAction_DetachesAsyncContextFromCallerCancel(t *testing.T) {
	origAdd := addMeshsyncDataHandlersFn
	var wg sync.WaitGroup
	t.Cleanup(func() {
		wg.Wait()
		addMeshsyncDataHandlersFn = origAdd
	})

	callerCancelled := make(chan struct{})
	observedCh := make(chan observedAsyncContext, 1)
	wg.Add(1)
	addMeshsyncDataHandlersFn = func(mch *models.MesheryControllersHelper, ctx context.Context, _ models.K8sContext, _, _ core.Uuid, _ models.Provider) *models.MesheryControllersHelper {
		defer wg.Done()
		select {
		case <-callerCancelled:
		case <-time.After(2 * time.Second):
		}
		observedCh <- observeContext(ctx)
		return mch
	}

	log, _ := logger.New("test", logger.Options{})
	connID := uuid.Must(uuid.NewV4())
	userUUID := core.Uuid(uuid.Must(uuid.NewV4()))
	sysID := core.Uuid(uuid.Must(uuid.NewV4()))

	provider := &mockConnectProvider{
		connection: &connections.Connection{
			ID:   connID,
			Kind: "kubernetes",
		},
	}
	mch := models.NewMesheryControllersHelper(log, controllers.OperatorDeploymentConfig{}, nil, nil, provider, &sysID)
	sm, machinectx, _ := newLifecycleTestMachine(t, machines.REGISTERED, provider, mch)
	machinectx.K8sContext.ConnectionID = connID.String()
	sm.ID = core.Uuid(connID)

	parentCtx, parentCancel := context.WithTimeout(context.Background(), 2*time.Minute)
	parentCtx = context.WithValue(parentCtx, models.ProviderCtxKey, models.Provider(provider))
	parentCtx = context.WithValue(parentCtx, models.TokenCtxKey, "connect-token")
	parentCtx = context.WithValue(parentCtx, models.UserCtxKey, &models.User{ID: userUUID})
	parentCtx = context.WithValue(parentCtx, models.SystemIDKey, &sysID)

	if _, _, err := sm.States[machines.CONNECTED].Action.Execute(parentCtx, machinectx, nil); err != nil {
		t.Fatalf("ConnectAction.Execute failed: %v", err)
	}

	// Simulate NotifySmOfConnectionStatusChange / SaveConnection cancelling the
	// transition/request context immediately after SendEvent returns.
	parentCancel()
	close(callerCancelled)

	var got observedAsyncContext
	select {
	case got = <-observedCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for ConnectAction background setup to call AddMeshsyncDataHandlers")
	}

	if got.errAfterCallerCancel != nil {
		t.Fatalf("expected detached context for AddMeshsyncDataHandlers after caller cancel, got Err=%v", got.errAfterCallerCancel)
	}
	if !got.hasDeadline {
		t.Fatal("expected ConnectAction background context to have a bounded deadline")
	}
	if got.token != "connect-token" {
		t.Fatalf("expected TokenCtxKey to be preserved, got %q", got.token)
	}

	deadline := time.Now().Add(2 * time.Second)
	for machinectx.IsSetupInProgress() && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if machinectx.IsSetupInProgress() {
		t.Fatal("expected setupInProgress to clear after ConnectAction worker finished")
	}
}

func TestDeleteAction_DetachesDetachAndFlushContextsFromCallerCancel(t *testing.T) {
	origDetach := detachFromClusterFn
	origFlush := flushMeshSyncDataFn
	var wg sync.WaitGroup
	t.Cleanup(func() {
		wg.Wait()
		detachFromClusterFn = origDetach
		flushMeshSyncDataFn = origFlush
	})

	callerCancelled := make(chan struct{})
	detachCh := make(chan observedAsyncContext, 1)
	flushCh := make(chan observedAsyncContext, 1)

	wg.Add(2)
	detachFromClusterFn = func(_ *models.MesheryControllersHelper, ctx context.Context, _ *models.OperatorTracker, _ models.K8sContext) {
		defer wg.Done()
		select {
		case <-callerCancelled:
		case <-time.After(2 * time.Second):
		}
		detachCh <- observeContext(ctx)
	}
	flushMeshSyncDataFn = func(ctx context.Context, _ models.K8sContext, _ models.Provider, _ *models.Broadcast, _ string, _ *core.Uuid, _ logger.Handler) {
		defer wg.Done()
		select {
		case <-callerCancelled:
		case <-time.After(2 * time.Second):
		}
		flushCh <- observeContext(ctx)
	}

	log, _ := logger.New("test", logger.Options{})
	mch := models.NewMesheryControllersHelper(log, controllers.OperatorDeploymentConfig{}, nil, nil, nil, nil)
	_, machinectx, _ := newLifecycleTestMachine(t, machines.CONNECTED, nil, mch)

	clusters := []*models.K8sContext{{ID: "ctx-other"}}
	parentCtx, parentCancel := context.WithTimeout(context.Background(), 2*time.Minute)
	parentCtx = context.WithValue(parentCtx, models.TokenCtxKey, "delete-token")
	parentCtx = context.WithValue(parentCtx, models.AllKubeClusterKey, clusters)

	if _, _, err := (&DeleteAction{}).Execute(parentCtx, machinectx, nil); err != nil {
		t.Fatalf("DeleteAction.Execute failed: %v", err)
	}

	// Simulate DeleteContext / DeleteConnection running `defer cancel()` right after SendEvent returns.
	parentCancel()
	close(callerCancelled)

	for _, tc := range []struct {
		name string
		ch   <-chan observedAsyncContext
	}{
		{name: "DetachFromCluster", ch: detachCh},
		{name: "FlushMeshSyncData", ch: flushCh},
	} {
		var got observedAsyncContext
		select {
		case got = <-tc.ch:
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for %s goroutine", tc.name)
		}
		if got.errAfterCallerCancel != nil {
			t.Fatalf("%s received cancelled context after caller cancel: %v", tc.name, got.errAfterCallerCancel)
		}
		if !got.hasDeadline {
			t.Fatalf("%s context must carry a bounded deadline", tc.name)
		}
		if got.token != "delete-token" {
			t.Fatalf("%s lost TokenCtxKey value: got %q", tc.name, got.token)
		}
		if got.clustersCount != 1 {
			t.Fatalf("%s lost AllKubeClusterKey value: got %d", tc.name, got.clustersCount)
		}
	}
}

func TestDisconnectAction_DetachesContextFromCallerCancel(t *testing.T) {
	origDetach := detachFromClusterFn
	var wg sync.WaitGroup
	t.Cleanup(func() {
		wg.Wait()
		detachFromClusterFn = origDetach
	})

	callerCancelled := make(chan struct{})
	detachCh := make(chan observedAsyncContext, 1)
	wg.Add(1)
	detachFromClusterFn = func(_ *models.MesheryControllersHelper, ctx context.Context, _ *models.OperatorTracker, _ models.K8sContext) {
		defer wg.Done()
		select {
		case <-callerCancelled:
		case <-time.After(2 * time.Second):
		}
		detachCh <- observeContext(ctx)
	}

	log, _ := logger.New("test", logger.Options{})
	mch := models.NewMesheryControllersHelper(log, controllers.OperatorDeploymentConfig{}, nil, nil, nil, nil)
	_, machinectx, _ := newLifecycleTestMachine(t, machines.CONNECTED, nil, mch)

	parentCtx, parentCancel := context.WithTimeout(context.Background(), 2*time.Minute)
	parentCtx = context.WithValue(parentCtx, models.TokenCtxKey, "disconnect-token")

	if _, _, err := (&DisconnectAction{}).Execute(parentCtx, machinectx, nil); err != nil {
		t.Fatalf("DisconnectAction.Execute failed: %v", err)
	}

	parentCancel()
	close(callerCancelled)

	var got observedAsyncContext
	select {
	case got = <-detachCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for DisconnectAction DetachFromCluster goroutine")
	}

	if got.errAfterCallerCancel != nil {
		t.Fatalf("expected detached context in DisconnectAction goroutine, got %v", got.errAfterCallerCancel)
	}
	if !got.hasDeadline {
		t.Fatal("expected DisconnectAction goroutine context to have a bounded deadline")
	}
	if got.token != "disconnect-token" {
		t.Fatalf("expected TokenCtxKey to be preserved, got %q", got.token)
	}
}
