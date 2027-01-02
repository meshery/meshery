package kubernetes

import (
	"context"
	"github.com/meshery/meshery/server/machines"
	"github.com/meshery/meshkit/models/events"
)

type IgnoreAction struct{}

func (ia *IgnoreAction) ExecuteOnEntry(ctx context.Context, machineCtx interface{}, data interface{}) (machines.EventType, *events.Event, error) {

	return machines.NoOp, nil, nil
}
func (ia *IgnoreAction) Execute(ctx context.Context, machineCtx interface{}, data interface{}) (machines.EventType, *events.Event, error) {
	if machinectx, ok := machineCtx.(*MachineCtx); ok && machinectx != nil {
		k8sCtx, detachEpoch := machinectx.disconnectForDetach()
		machinectx.detachFromClusterAsyncForEpoch(ctx, k8sCtx, detachEpoch)
	}
	// Just pass along, the status is update as we exit from the event.
	return machines.NoOp, nil, nil
}

func (ia *IgnoreAction) ExecuteOnExit(ctx context.Context, machineCtx interface{}, data interface{}) (machines.EventType, *events.Event, error) {
	return machines.NoOp, nil, nil
}
