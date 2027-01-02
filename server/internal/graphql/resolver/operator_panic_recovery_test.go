package resolver

import (
	"context"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/handlers"
	"github.com/meshery/meshery/server/internal/graphql/model"
	"github.com/meshery/meshery/server/internal/sql"
	"github.com/meshery/meshery/server/machines"
	"github.com/meshery/meshery/server/machines/kubernetes"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/broker"
	"github.com/meshery/meshkit/utils/broadcast"
	mesherykube "github.com/meshery/meshkit/utils/kubernetes"
	"github.com/meshery/schemas/models/core"
)

// awaitErrorBroadcast blocks until an "error" broadcast arrives on ch or the
// deadline passes. It fails the test if the error payload is not a non-nil
// error, and if the deadline passes it fails with a clear message about which
// panic-recovery branch did not broadcast.
func awaitErrorBroadcast(t *testing.T, ch <-chan broadcast.BroadcastMessage, branch string) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case msg := <-ch:
			if msg.Type != "error" {
				continue
			}
			data, ok := msg.Data.(operatorStatusK8sContext)
			if !ok {
				t.Fatalf("%s: error broadcast carried unexpected data type %T: %+v", branch, msg.Data, msg.Data)
			}
			payloadErr, ok := data.processing.(error)
			if !ok || payloadErr == nil {
				t.Fatalf("%s: error broadcast missing non-nil error payload: %+v", branch, data.processing)
			}
			return
		case <-deadline:
			t.Fatalf("%s: timed out waiting for the panicked goroutine to broadcast an error status", branch)
		}
	}
}

// newPanicRecoveryTestK8sCtx builds a K8sContext and the matching handler
// state machine map that both panic-recovery tests share; they need the
// machinectx.MesheryCtrlsHelper to be reachable so the resolver can enter the
// goroutine rather than erroring out early.
func newPanicRecoveryTestK8sCtx(t *testing.T, name string) (models.K8sContext, *handlers.Handler) {
	t.Helper()
	connID := core.Uuid(uuid.Must(uuid.NewV4()))
	k8sCtx := models.K8sContext{
		ID:           name + "-id",
		Name:         name,
		ConnectionID: connID.String(),
		Server:       "https://127.0.0.1:6443",
		Cluster: sql.Map{
			"name":    "cluster",
			"cluster": map[string]interface{}{"server": "https://127.0.0.1:6443"},
		},
		Auth: sql.Map{
			"name": "user",
			"user": map[string]interface{}{"token": "test-token"},
		},
	}
	h := &handlers.Handler{
		ConnectionToStateMachineInstanceTracker: &machines.ConnectionToStateMachineInstanceTracker{
			ConnectToInstanceMap: map[core.Uuid]*machines.StateMachine{
				connID: {
					ID: connID,
					Context: &kubernetes.MachineCtx{
						K8sContext:         k8sCtx,
						MesheryCtrlsHelper: &models.MesheryControllersHelper{},
					},
				},
			},
		},
	}
	return k8sCtx, h
}

// TestChangeOperatorStatusContainsDeployPanic pins the recovery contract for
// the background goroutine started by changeOperatorStatus: a panic in
// deployOperator (in real deployments, the Helm install path can panic) must
// not crash the server process, and the failure must reach the initiating
// client through an "error" broadcast so the UI does not hang on
// StatusProcessing forever.
//
// Regression for #28000. Before the fix, the bare `go func` had no
// defer recover() and a panic in the Helm install path took the whole server
// down after the 202 had already gone to the client.
func TestChangeOperatorStatusContainsDeployPanic(t *testing.T) {
	k8sCtx, h := newPanicRecoveryTestK8sCtx(t, "deploy-panic-ctx")

	b := broadcast.NewBroadcaster(10)
	ch := make(chan broadcast.BroadcastMessage, 10)
	b.Register(ch)
	t.Cleanup(func() {
		b.Unregister(ch)
		_ = b.Close()
	})

	r := &Resolver{
		Broadcast: b,
		Config:    &models.HandlerConfig{OperatorTracker: models.NewOperatorTracker(false)},
		setOperatorDeploymentFn: func(_ *models.MesheryControllersHelper, _ *models.OperatorTracker, _ models.K8sContext, _ bool) error {
			panic("simulated helm install panic")
		},
	}

	ctx := context.WithValue(context.Background(), models.HandlerKey, h)
	ctx = context.WithValue(ctx, models.KubeClustersKey, []models.K8sContext{k8sCtx})
	ctx = context.WithValue(ctx, models.AllKubeClusterKey, []*models.K8sContext{&k8sCtx})

	status, err := r.changeOperatorStatus(ctx, &stubTestProvider{}, model.StatusDisabled, k8sCtx.ID)
	if err != nil {
		t.Fatalf("unexpected synchronous error: %v", err)
	}
	if status != model.StatusProcessing {
		t.Fatalf("status = %v, want %v", status, model.StatusProcessing)
	}

	// Reaching this point without the test binary dying is itself part of
	// the contract: the panic stayed inside Guard. The broadcast assertion
	// pins the user-facing half.
	awaitErrorBroadcast(t, ch, "deployOperator")

	// Tracker state after a deploy panic: Undeployed was never called
	// before the panic, so the tracker still reports the connection as not
	// explicitly undeployed (the default). Pinning this so a future change
	// that starts mutating the tracker before the Helm call has to update
	// the assertion deliberately.
	if r.Config.OperatorTracker.IsUndeployed(k8sCtx.ConnectionID) {
		t.Errorf("IsUndeployed(%q) = true after deploy panic; want false (no tracker mutation before the panic)", k8sCtx.ConnectionID)
	}
}

// TestChangeOperatorStatusContainsSubscribeBrokerPanic pins the recovery
// contract for the second panic-reachable call in the same goroutine: a panic
// in subscribeBroker (in real deployments, the kube dynamic client path can
// panic on an unexpected API server response) must also be contained and must
// still reach the initiating client through an "error" broadcast.
//
// Regression for #28000.
func TestChangeOperatorStatusContainsSubscribeBrokerPanic(t *testing.T) {
	k8sCtx, h := newPanicRecoveryTestK8sCtx(t, "broker-panic-ctx")

	b := broadcast.NewBroadcaster(10)
	ch := make(chan broadcast.BroadcastMessage, 10)
	b.Register(ch)
	t.Cleanup(func() {
		b.Unregister(ch)
		_ = b.Close()
	})

	r := &Resolver{
		Broadcast: b,
		Config:    &models.HandlerConfig{OperatorTracker: models.NewOperatorTracker(false)},
		setOperatorDeploymentFn: func(_ *models.MesheryControllersHelper, _ *models.OperatorTracker, _ models.K8sContext, _ bool) error {
			// Deploy succeeds so the goroutine progresses to subscribeBroker.
			return nil
		},
		subscribeToBrokerFn: func(_ models.Provider, _ *mesherykube.Client, _ broker.Handler, _ *model.K8sConnectionTracker, _ string) (string, error) {
			panic("simulated kube dynamic client panic")
		},
	}

	ctx := context.WithValue(context.Background(), models.HandlerKey, h)
	ctx = context.WithValue(ctx, models.KubeClustersKey, []models.K8sContext{k8sCtx})
	ctx = context.WithValue(ctx, models.AllKubeClusterKey, []*models.K8sContext{&k8sCtx})

	// StatusEnabled drives the deploy branch, which is the only branch that
	// calls subscribeBroker.
	status, err := r.changeOperatorStatus(ctx, &stubTestProvider{}, model.StatusEnabled, k8sCtx.ID)
	if err != nil {
		t.Fatalf("unexpected synchronous error: %v", err)
	}
	if status != model.StatusProcessing {
		t.Fatalf("status = %v, want %v", status, model.StatusProcessing)
	}

	awaitErrorBroadcast(t, ch, "subscribeBroker")

	// Tracker state after a subscribe-broker panic: Undeployed(connID,
	// false) already ran before the panic, so the tracker records the
	// connection as deployed (not undeployed). This matches the
	// pre-existing non-panic subscribe-error path, which also does not
	// roll back the earlier Undeployed call or the earlier health(false)
	// broadcast. A broader subscribe-error consistency fix would change
	// this; pinning the current behaviour so such a change updates the
	// assertion deliberately rather than by accident.
	if r.Config.OperatorTracker.IsUndeployed(k8sCtx.ConnectionID) {
		t.Errorf("IsUndeployed(%q) = true after subscribe-broker panic; want false (Undeployed(connID, false) ran before the panic)", k8sCtx.ConnectionID)
	}
}
