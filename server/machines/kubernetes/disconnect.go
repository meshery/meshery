package kubernetes

import (
	"context"

	"github.com/meshery/meshery/server/machines"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshkit/models/events"
)

type DisconnectAction struct{}

func (da *DisconnectAction) ExecuteOnEntry(ctx context.Context, machineCtx interface{}, data interface{}) (machines.EventType, *events.Event, error) {
	return machines.NoOp, nil, nil

}

// Execute cleanly tears down MeshSync data handlers and disconnects from the Kubernetes cluster.
// It leaves the cluster-scoped Meshery Operator installed.
func (da *DisconnectAction) Execute(ctx context.Context, machineCtx interface{}, data interface{}) (machines.EventType, *events.Event, error) {
	userUUID, systemID := machines.ResolveUserAndSystemID(ctx)

	eventBuilder := events.NewEvent().ActedUpon(userUUID).WithCategory("connection").WithAction("update").FromSystem(systemID).FromOwner(userUUID).WithDescription("Failed to interact with the connection.")

	machinectx, err := GetMachineCtx(machineCtx, eventBuilder)
	if err != nil {
		eventBuilder.WithMetadata(map[string]interface{}{"error": err})
		return machines.NoOp, eventBuilder.Build(), err
	}

	machines.AfterConnectionTransition(ctx, func(accepted *connections.Connection) {
		machinectx.SetDisconnected(true)
		k8sCtx := machinectx.K8sContextSnapshot()
		if accepted == nil {
			machinectx.detachFromClusterAsync(ctx, k8sCtx)
			return
		}
		provider := ctx.Value(models.ProviderCtxKey).(models.Provider)
		go func() {
			unlock, _, current := lockCurrentConnectionTransition(provider, accepted)
			if current {
				defer unlock()
				machinectx.detachFromCluster(ctx, k8sCtx)
			}
		}()
	})

	return machines.NoOp, nil, nil
}

func (da *DisconnectAction) ExecuteOnExit(ctx context.Context, machineCtx interface{}, data interface{}) (machines.EventType, *events.Event, error) {
	return machines.NoOp, nil, nil
}
