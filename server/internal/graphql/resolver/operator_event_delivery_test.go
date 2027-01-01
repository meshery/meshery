package resolver

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/handlers"
	"github.com/meshery/meshery/server/internal/graphql/model"
	"github.com/meshery/meshery/server/internal/sql"
	"github.com/meshery/meshery/server/machines"
	"github.com/meshery/meshery/server/machines/kubernetes"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/models/events"
	"github.com/meshery/meshkit/utils/broadcast"
	"github.com/meshery/schemas/models/core"
	userV1beta3 "github.com/meshery/schemas/models/v1beta3/user"
)

// capturingProvider embeds models.Provider (all methods it does not override
// remain the interface's nil zero value, which will panic if called). It
// implements the persistence methods publishOperatorEvent actually invokes and
// records the event it was handed so the test can assert on the shape.
type capturingProvider struct {
	models.Provider
	persisted atomic.Pointer[events.Event]
}

func (c *capturingProvider) PersistEvent(event events.Event, _ string) (models.PersistedEvent, error) {
	copy := event
	c.persisted.Store(&copy)
	return models.PersistedEvent{Event: &copy, Disposition: models.EventCreated}, nil
}

// PersistClientEvent is required by the Provider interface for some paths; the
// resolver does not hit it, but the interface must be satisfied for static
// type assertions elsewhere. A test that reaches this panics deliberately so
// an accidental wire-up is caught.
func (c *capturingProvider) PersistClientEvent(event events.Event, _ string) (models.PersistedEvent, error) {
	panic("capturingProvider.PersistClientEvent called unexpectedly")
}

// TestChangeOperatorStatusPublishesEventOnDeployPanic pins the delivery path
// added in #28040: when the operator-deploy goroutine panics (contained by
// Guard since #28011), the recovery event must persist through the provider
// AND land on the handler-wide EventBroadcaster, because the UI subscribes
// to the events stream - not to broadcast.OperatorSyncChannel, whose only
// subscriber (the retired operator GraphQL subscription) no longer exists.
//
// Before #28040, only the dead-channel broadcast happened. This test fails
// at head without the publishOperatorEvent call in the panicked branch.
func TestChangeOperatorStatusPublishesEventOnDeployPanic(t *testing.T) {
	userID := uuid.Must(uuid.NewV4())
	systemID := uuid.Must(uuid.NewV4())
	connID := core.Uuid(uuid.Must(uuid.NewV4()))
	k8sCtx := models.K8sContext{
		ID:           "event-panic-ctx-id",
		Name:         "event-panic-ctx",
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

	// The handler struct carries SystemID (via pointer) that the resolver reads
	// through ctx.Value(models.HandlerKey) inside resolveOperatorEventEnv.
	// ConnectionToStateMachineInstanceTracker wiring is what the rest of the
	// resolver needs to reach MesheryCtrlsHelper; mirrors the setup in
	// operator_panic_recovery_test.go.
	h := &handlers.Handler{
		SystemID: &systemID,
		ConnectionToStateMachineInstanceTracker: &machines.ConnectionToStateMachineInstanceTracker{
			ConnectToInstanceMap: map[core.Uuid]*machines.StateMachine{
				core.Uuid(uuid.Must(uuid.FromString(k8sCtx.ConnectionID))): {
					ID: core.Uuid(uuid.Must(uuid.FromString(k8sCtx.ConnectionID))),
					Context: &kubernetes.MachineCtx{
						K8sContext:         k8sCtx,
						MesheryCtrlsHelper: &models.MesheryControllersHelper{},
					},
				},
			},
		},
	}

	// Real EventBroadcaster with a test subscriber keyed on userID: this is
	// the transport the events stream handler subscribes to in production.
	// A message reaching this channel proves the fix routes through the same
	// path the UI consumes, not the dead operator-sync channel.
	eb := models.NewBroadcaster("operator-delivery-test")
	evCh, unsub := eb.Subscribe(core.Uuid(userID))
	t.Cleanup(unsub)

	// Legacy broadcaster is kept because the resolver still calls it in
	// parallel (by design - cheap no-op in production, preserves the hook if
	// the operator subscription is ever revived).
	legacy := broadcast.NewBroadcaster(10)
	legacyCh := make(chan broadcast.BroadcastMessage, 10)
	legacy.Register(legacyCh)
	t.Cleanup(func() {
		legacy.Unregister(legacyCh)
		_ = legacy.Close()
	})

	prov := &capturingProvider{}

	r := &Resolver{
		Broadcast: legacy,
		Config: &models.HandlerConfig{
			OperatorTracker:  models.NewOperatorTracker(false),
			EventBroadcaster: eb,
		},
		setOperatorDeploymentFn: func(_ *models.MesheryControllersHelper, _ *models.OperatorTracker, _ models.K8sContext, _ bool) error {
			panic("simulated helm install panic")
		},
	}

	ctx := context.WithValue(context.Background(), models.HandlerKey, h)
	ctx = context.WithValue(ctx, models.KubeClustersKey, []models.K8sContext{k8sCtx})
	ctx = context.WithValue(ctx, models.AllKubeClusterKey, []*models.K8sContext{&k8sCtx})
	ctx = context.WithValue(ctx, models.TokenCtxKey, "test-token")
	ctx = context.WithValue(ctx, models.UserCtxKey, &userV1beta3.User{ID: core.Uuid(userID)})

	status, err := r.changeOperatorStatus(ctx, prov, model.StatusDisabled, k8sCtx.ID)
	if err != nil {
		t.Fatalf("unexpected synchronous error: %v", err)
	}
	if status != model.StatusProcessing {
		t.Fatalf("status = %v, want %v", status, model.StatusProcessing)
	}

	// Wait for the event to arrive on the broadcaster. The goroutine runs
	// asynchronously; 5s is generous (the existing panic-recovery tests use
	// the same budget for broadcast delivery).
	select {
	case msg := <-evCh:
		ev, ok := msg.(*events.Event)
		if !ok {
			t.Fatalf("broadcaster delivered unexpected type %T: %+v", msg, msg)
		}
		// Shape assertions: future readers of this test should be able to
		// see exactly what the UI will receive on a deploy panic.
		if ev.Category != "operator" {
			t.Errorf("event.Category = %q, want %q", ev.Category, "operator")
		}
		if ev.Action != "undeploy" {
			t.Errorf("event.Action = %q, want %q (StatusDisabled drives undeploy)", ev.Action, "undeploy")
		}
		if ev.Severity != events.Error {
			t.Errorf("event.Severity = %q, want %q", ev.Severity, events.Error)
		}
		if ev.Description == "" {
			t.Error("event.Description is empty; want the ErrOperatorDeployPanic message")
		}
		if _, ok := ev.Metadata["error"]; !ok {
			t.Error("event.Metadata[\"error\"] missing; AttachEventError did not attach the MeshKit error")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for the panic recovery event on the EventBroadcaster")
	}

	// PersistEvent must have fired too: the broadcaster publish only happens
	// after provider.PersistEvent returns a persisted event. Asserting on the
	// capturing provider pins the remote-persistence side of the contract,
	// separately from the in-process broadcast side.
	persistedEv := prov.persisted.Load()
	if persistedEv == nil {
		t.Fatal("capturingProvider.PersistEvent was never called; publishOperatorEvent skipped the provider path")
	}
	if persistedEv.Category != "operator" {
		t.Errorf("persisted event.Category = %q, want %q", persistedEv.Category, "operator")
	}
}

// TestChangeOperatorStatusPublishesEventOnOperatorDisabledSyncPath pins the
// delivery path for one of the synchronous (pre-goroutine) error branches:
// without a state-machine entry for the connection, operatorMachineCtx
// fails synchronously and changeOperatorStatus returns StatusUnknown with
// the machinectx error, never starting the background goroutine. The resolver must still persist and
// publish an event so the UI surfaces the failure on the events stream.
//
// This also pins the synchronous-path ActedUpon behaviour after the review
// round for #28040: syncConnUUID is parsed from k8scontext.ConnectionID
// before the sync error branches fire, so a connection-filtered events
// query (which matches on acted_upon, not metadata.contextID) still sees
// the event.
func TestChangeOperatorStatusPublishesEventOnOperatorDisabledSyncPath(t *testing.T) {
	userID := uuid.Must(uuid.NewV4())
	systemID := uuid.Must(uuid.NewV4())
	connUUID := uuid.Must(uuid.NewV4())
	connID := core.Uuid(connUUID)
	k8sCtx := models.K8sContext{
		ID:           "sync-disabled-ctx-id",
		Name:         "sync-disabled-ctx",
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

	h := &handlers.Handler{SystemID: &systemID}

	eb := models.NewBroadcaster("operator-delivery-sync-test")
	evCh, unsub := eb.Subscribe(core.Uuid(userID))
	t.Cleanup(unsub)

	prov := &capturingProvider{}

	r := &Resolver{
		Config: &models.HandlerConfig{
			// OperatorTracker is wired so the nil-tracker branch does not fire;
			// the test targets the operatorMachineCtx-failure branch instead,
			// reached because h.ConnectionToStateMachineInstanceTracker has no
			// entry for the connection ID above.
			OperatorTracker:  models.NewOperatorTracker(false),
			EventBroadcaster: eb,
		},
	}

	ctx := context.WithValue(context.Background(), models.HandlerKey, h)
	ctx = context.WithValue(ctx, models.KubeClustersKey, []models.K8sContext{k8sCtx})
	ctx = context.WithValue(ctx, models.AllKubeClusterKey, []*models.K8sContext{&k8sCtx})
	ctx = context.WithValue(ctx, models.TokenCtxKey, "test-token")
	ctx = context.WithValue(ctx, models.UserCtxKey, &userV1beta3.User{ID: core.Uuid(userID)})

	status, err := r.changeOperatorStatus(ctx, prov, model.StatusEnabled, k8sCtx.ID)
	if err == nil {
		t.Fatal("expected operatorMachineCtx error from the unwired state machine, got nil")
	}
	if status != model.StatusUnknown {
		t.Fatalf("status = %v, want %v", status, model.StatusUnknown)
	}

	select {
	case msg := <-evCh:
		ev, ok := msg.(*events.Event)
		if !ok {
			t.Fatalf("broadcaster delivered unexpected type %T: %+v", msg, msg)
		}
		if ev.Category != "operator" {
			t.Errorf("event.Category = %q, want %q", ev.Category, "operator")
		}
		if ev.Action != "deploy" {
			t.Errorf("event.Action = %q, want %q (StatusEnabled drives deploy)", ev.Action, "deploy")
		}
		if ev.Severity != events.Error {
			t.Errorf("event.Severity = %q, want %q", ev.Severity, events.Error)
		}
		// This is the review-round contract: ActedUpon must match the
		// k8scontext ConnectionID so a connection-filtered events query
		// (which matches on acted_upon, not metadata.contextID) returns
		// this event.
		if ev.ActedUpon != connID {
			t.Errorf("event.ActedUpon = %s, want %s (the k8scontext ConnectionID)", ev.ActedUpon, connID)
		}
		if _, ok := ev.Metadata["error"]; !ok {
			t.Error("event.Metadata[\"error\"] missing; AttachEventError did not attach the MeshKit error")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for the sync-path event on the EventBroadcaster")
	}

	if prov.persisted.Load() == nil {
		t.Fatal("capturingProvider.PersistEvent was never called on the sync-path error branch")
	}
}

// TestChangeOperatorStatusPublishesEventOnDisabledOperatorSyncPath pins
// the delivery path for the DisableOperator synchronous branch
// (operator.go ~L220): when OperatorTracker is created with disabled=true,
// changeOperatorStatus returns StatusDisabled synchronously with
// ErrOperatorSubscription, never starting the background goroutine.
//
// Unlike TestChangeOperatorStatusPublishesEventOnOperatorDisabledSyncPath
// above (which targets the operatorMachineCtx-failure branch and coincidentally
// skips DisableOperator because the tracker is unwired), this test wires up
// the state-machine tracker so operatorMachineCtx succeeds and execution
// reaches the explicit DisableOperator check. Removing the publishOperatorEvent
// call from the disabled branch fails this test.
func TestChangeOperatorStatusPublishesEventOnDisabledOperatorSyncPath(t *testing.T) {
	userID := uuid.Must(uuid.NewV4())
	systemID := uuid.Must(uuid.NewV4())
	k8sCtx, h := newPanicRecoveryTestK8sCtx(t, "disabled-operator-sync-ctx")
	h.SystemID = &systemID
	connID := core.Uuid(uuid.Must(uuid.FromString(k8sCtx.ConnectionID)))

	eb := models.NewBroadcaster("operator-delivery-disabled-test")
	evCh, unsub := eb.Subscribe(core.Uuid(userID))
	t.Cleanup(unsub)

	prov := &capturingProvider{}

	r := &Resolver{
		Config: &models.HandlerConfig{
			// disabled=true drives the DisableOperator branch at operator.go ~L220
			// once operatorMachineCtx succeeds (the state-machine tracker is
			// wired by newPanicRecoveryTestK8sCtx).
			OperatorTracker:  models.NewOperatorTracker(true),
			EventBroadcaster: eb,
		},
	}

	ctx := context.WithValue(context.Background(), models.HandlerKey, h)
	ctx = context.WithValue(ctx, models.KubeClustersKey, []models.K8sContext{k8sCtx})
	ctx = context.WithValue(ctx, models.AllKubeClusterKey, []*models.K8sContext{&k8sCtx})
	ctx = context.WithValue(ctx, models.TokenCtxKey, "test-token")
	ctx = context.WithValue(ctx, models.UserCtxKey, &userV1beta3.User{ID: core.Uuid(userID)})

	status, err := r.changeOperatorStatus(ctx, prov, model.StatusEnabled, k8sCtx.ID)
	if err == nil {
		t.Fatal("expected ErrOperatorSubscription from the DisableOperator branch, got nil")
	}
	if status != model.StatusDisabled {
		t.Fatalf("status = %v, want %v (DisableOperator returns StatusDisabled)", status, model.StatusDisabled)
	}

	select {
	case msg := <-evCh:
		ev, ok := msg.(*events.Event)
		if !ok {
			t.Fatalf("broadcaster delivered unexpected type %T: %+v", msg, msg)
		}
		if ev.Category != "operator" {
			t.Errorf("event.Category = %q, want %q", ev.Category, "operator")
		}
		if ev.Action != "deploy" {
			t.Errorf("event.Action = %q, want %q (StatusEnabled request drives deploy)", ev.Action, "deploy")
		}
		if ev.Severity != events.Error {
			t.Errorf("event.Severity = %q, want %q", ev.Severity, events.Error)
		}
		if ev.ActedUpon != connID {
			t.Errorf("event.ActedUpon = %s, want %s (the k8scontext ConnectionID)", ev.ActedUpon, connID)
		}
		if _, ok := ev.Metadata["error"]; !ok {
			t.Error("event.Metadata[\"error\"] missing; AttachEventError did not attach the MeshKit error")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for the disabled-operator event on the EventBroadcaster")
	}

	if prov.persisted.Load() == nil {
		t.Fatal("capturingProvider.PersistEvent was never called on the DisableOperator branch")
	}
}
