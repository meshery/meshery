package models

import (
	"context"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshkit/models/controllers"
	"github.com/meshery/schemas/models/core"
)

// TestAttachHonoursExplicitOperatorRemoval pins issue #26471: an operator the
// user removed for a connection was installed again on that connection's next
// attach (a reconnect, or a MeshSync deployment mode change). The removal was
// looked up under a context identifier that was never set, so it never
// matched; the handler then saw no release on the cluster, reported
// NotDeployed, and DeployUndeployedOperators installed it.
//
// Each case runs the two operator steps of attachLocked, in its order:
// UpdateOperatorsStatusMap records the status, then DeployUndeployedOperators
// installs only when that status is NotDeployed. AddCtxControllerHandlers,
// which precedes them, builds real meshkit handlers from a kubeconfig, so the
// handler is attached by operatorModeConsumer instead. In every case the
// cluster has no operator, so the handler reports NotDeployed.
func TestAttachHonoursExplicitOperatorRemoval(t *testing.T) {
	serverID := core.Uuid(uuid.Must(uuid.NewV4()))

	tests := []struct {
		name string
		// arrange records removals for this connection (k8sctx) and for
		// another connection to the same cluster (other), and returns the
		// context the connection attaches with.
		arrange func(ot *OperatorTracker, k8sctx, other K8sContext) K8sContext
		// wantStatus is what UpdateOperatorsStatusMap records, which is
		// what DeployUndeployedOperators decides on.
		wantStatus   controllers.MesheryControllerStatus
		wantInstalls int
	}{
		{
			name: "removed for this connection: reported Undeployed and not installed again",
			arrange: func(ot *OperatorTracker, k8sctx, _ K8sContext) K8sContext {
				ot.Undeployed(k8sctx.ConnectionID, true)
				return k8sctx
			},
			wantStatus:   controllers.Undeployed,
			wantInstalls: 0,
		},
		{
			name: "never removed: installed as before",
			arrange: func(_ *OperatorTracker, k8sctx, _ K8sContext) K8sContext {
				return k8sctx
			},
			wantStatus:   controllers.NotDeployed,
			wantInstalls: 1,
		},
		{
			name: "removed for another connection only: this connection still installs it",
			arrange: func(ot *OperatorTracker, k8sctx, other K8sContext) K8sContext {
				ot.Undeployed(other.ConnectionID, true)
				return k8sctx
			},
			wantStatus:   controllers.NotDeployed,
			wantInstalls: 1,
		},
		{
			// A context ID is a hash over the context's credentials and name,
			// so it can change while the connection, and the state machine
			// tracked under its ID, stays the same.
			name: "removed, then the context ID changes on the same connection: still not installed",
			arrange: func(ot *OperatorTracker, k8sctx, _ K8sContext) K8sContext {
				ot.Undeployed(k8sctx.ConnectionID, true)
				k8sctx.ID = "ctx-after-credential-rotation"
				return k8sctx
			},
			wantStatus:   controllers.Undeployed,
			wantInstalls: 0,
		},
		{
			name: "removed, then deployed again on request: installed on attach",
			arrange: func(ot *OperatorTracker, k8sctx, _ K8sContext) K8sContext {
				ot.Undeployed(k8sctx.ConnectionID, true)
				ot.Undeployed(k8sctx.ConnectionID, false)
				return k8sctx
			},
			wantStatus:   controllers.NotDeployed,
			wantInstalls: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ot := NewOperatorTracker(false)
			cluster := newFakeCluster()
			mch := operatorModeConsumer(t, cluster)
			k8sctx := tt.arrange(ot, connectionTo(serverID, "this"), connectionTo(serverID, "other"))

			mch.UpdateOperatorsStatusMap(ot, k8sctx)
			if got := mch.GetOperatorsStatusMap(); got != tt.wantStatus {
				t.Errorf("operator status after UpdateOperatorsStatusMap = %q, want %q", got, tt.wantStatus)
			}

			mch.DeployUndeployedOperators(ot, k8sctx)
			_, installs, _, _ := cluster.snapshot()
			if installs != tt.wantInstalls {
				t.Errorf("operator installs = %d, want %d", installs, tt.wantInstalls)
			}
		})
	}
}

// TestAttachClusterHonoursExplicitOperatorRemoval drives the reconnect path,
// AttachCluster, end to end, so the K8sContext attachLocked hands
// UpdateOperatorsStatusMap is the one under test rather than one the test
// supplies. The context carries no cluster or credentials, so
// AddCtxControllerHandlers cannot build a kubeconfig and returns early,
// leaving the fake operator handler attached beforehand in place.
func TestAttachClusterHonoursExplicitOperatorRemoval(t *testing.T) {
	tests := []struct {
		name         string
		removed      bool
		wantStatus   controllers.MesheryControllerStatus
		wantInstalls int
	}{
		{
			name:         "removed for this connection: reported Undeployed and not installed again",
			removed:      true,
			wantStatus:   controllers.Undeployed,
			wantInstalls: 0,
		},
		{
			// Proves the fake handler survives AddCtxControllerHandlers and is
			// the one DeployUndeployedOperators would install with, so the
			// removed case's zero installs is not an artifact of a missing
			// handler.
			name:         "never removed: installed through the attached handler",
			removed:      false,
			wantStatus:   controllers.NotDeployed,
			wantInstalls: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ot := NewOperatorTracker(false)
			cluster := newFakeCluster()
			mch := operatorModeConsumer(t, cluster)
			k8sctx := connectionTo(core.Uuid(uuid.Must(uuid.NewV4())), "this")
			if tt.removed {
				ot.Undeployed(k8sctx.ConnectionID, true)
			}

			mch.AttachCluster(context.Background(), ot, k8sctx, nil, connections.MeshsyncDeploymentModeOperator, core.Uuid(uuid.Nil), core.Uuid(uuid.Nil), nil)

			if mch.attachedOperatorHandler() == nil {
				t.Fatal("the fake operator handler was not kept: AddCtxControllerHandlers did not return early")
			}
			if got := mch.GetOperatorsStatusMap(); got != tt.wantStatus {
				t.Errorf("operator status = %q, want %q", got, tt.wantStatus)
			}
			_, installs, _, _ := cluster.snapshot()
			if installs != tt.wantInstalls {
				t.Errorf("operator installs = %d, want %d", installs, tt.wantInstalls)
			}
		})
	}
}
