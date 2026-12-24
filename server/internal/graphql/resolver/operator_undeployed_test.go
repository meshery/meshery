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
	"github.com/meshery/meshkit/utils/broadcast"
	"github.com/meshery/schemas/models/core"
)

// TestChangeOperatorStatusRecordsRemovalUnderConnectionID pins the key a
// removal is recorded under (issue #26471). The connection's next attach reads
// it back with the K8sContext's ConnectionID, so that is the key the resolver
// must write - not the request's contextID, which may be empty (the first
// context is then used), and not the context's ID.
func TestChangeOperatorStatusRecordsRemovalUnderConnectionID(t *testing.T) {
	connID := core.Uuid(uuid.Must(uuid.NewV4()))
	k8sCtx := models.K8sContext{
		ID:           "resolved-ctx-id",
		Name:         "test-ctx",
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

	tests := []struct {
		name string
		// contextID is the mutation's input; "" makes the resolver use the
		// first context in KubeClustersKey.
		contextID string
	}{
		{name: "empty contextID: recorded under the resolved context's connection ID", contextID: ""},
		{name: "contextID given: recorded under its connection ID, not the context ID", contextID: k8sCtx.ID},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := broadcast.NewBroadcaster(10)
			ch := make(chan broadcast.BroadcastMessage, 10)
			b.Register(ch)
			t.Cleanup(func() {
				b.Unregister(ch)
				_ = b.Close()
			})

			ot := models.NewOperatorTracker(false)
			var removeCalls int
			var deployArg bool
			r := &Resolver{
				Broadcast: b,
				Config:    &models.HandlerConfig{OperatorTracker: ot},
				setOperatorDeploymentFn: func(_ *models.MesheryControllersHelper, _ *models.OperatorTracker, _ models.K8sContext, deploy bool) error {
					removeCalls++
					deployArg = deploy
					return nil
				},
			}

			ctx := context.WithValue(context.Background(), models.HandlerKey, h)
			ctx = context.WithValue(ctx, models.KubeClustersKey, []models.K8sContext{k8sCtx})
			ctx = context.WithValue(ctx, models.AllKubeClusterKey, []*models.K8sContext{&k8sCtx})

			status, err := r.changeOperatorStatus(ctx, &stubTestProvider{}, model.StatusDisabled, tt.contextID)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if status != model.StatusProcessing {
				t.Fatalf("status = %v, want %v", status, model.StatusProcessing)
			}

			// The removal runs asynchronously; it is recorded before the
			// "processing: false" health broadcast is sent.
			deadline := time.After(5 * time.Second)
			for done := false; !done; {
				select {
				case msg := <-ch:
					if msg.Type == "error" {
						t.Fatalf("unexpected error broadcast: %+v", msg.Data)
					}
					if data, ok := msg.Data.(operatorStatusK8sContext); ok && data.processing == false {
						done = true
					}
				case <-deadline:
					t.Fatal("timed out waiting for the removal to complete")
				}
			}

			if removeCalls != 1 || deployArg {
				t.Fatalf("setOperatorDeploymentFn: calls = %d, deploy = %v; want 1 call with deploy = false", removeCalls, deployArg)
			}
			if !ot.IsUndeployed(k8sCtx.ConnectionID) {
				t.Errorf("IsUndeployed(connection ID %q) = false, want true", k8sCtx.ConnectionID)
			}
			if ot.IsUndeployed(k8sCtx.ID) {
				t.Errorf("IsUndeployed(context ID %q) = true, want false: the removal must be keyed by connection ID", k8sCtx.ID)
			}
			if ot.IsUndeployed("") {
				t.Error(`IsUndeployed("") = true, want false`)
			}
		})
	}
}
