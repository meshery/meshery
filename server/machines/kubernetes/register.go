package kubernetes

import (
	"context"
	"fmt"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/machines"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/connections"
	meshmodelcore "github.com/meshery/meshery/server/models/meshmodel/core"
	"github.com/meshery/meshkit/models/events"
)

type RegisterAction struct{}

// ExecuteOnEntry is a no-op; RegisterAction performs all of its work in Execute.
//
// TODO: Execute On Entry and Exit should not return next eventtype i suppose, look again.
func (ra *RegisterAction) ExecuteOnEntry(ctx context.Context, machineCtx interface{}, data interface{}) (machines.EventType, *events.Event, error) {
	return machines.NoOp, nil, nil
}

// Execute registers the verified Kubernetes connection and sets up cluster tracking.
func (ra *RegisterAction) Execute(ctx context.Context, machineCtx interface{}, data interface{}) (machines.EventType, *events.Event, error) {
	userUUID, systemID := machines.ResolveUserAndSystemID(ctx)
	provider, _ := ctx.Value(models.ProviderCtxKey).(models.Provider)
	eventBuilder := events.NewEvent().ActedUpon(uuid.Nil).WithCategory("connection").WithAction("register").FromSystem(systemID).FromOwner(userUUID).WithDescription("Failed to interact with the connection.")

	machinectx, err := GetMachineCtx(machineCtx, eventBuilder)
	if err != nil {
		eventBuilder.WithMetadata(map[string]interface{}{"error": err})
		return machines.NoOp, eventBuilder.Build(), err
	}

	k8sContext := machinectx.K8sContextSnapshot()
	if transition := machines.ConnectionTransition(ctx); transition != nil && transition.K8sContext != nil {
		k8sContext = *transition.K8sContext
	}
	if machinectx.log != nil {
		machinectx.log.Debug("executing ping test for connection", k8sContext.ConnectionID)
	}
	err = k8sContext.PingTest()

	if err != nil {
		// Mark the ping/reachability failure as an Error so it is findable under
		// the notification center's Error filter, matching the sibling
		// ConnectAction and DiscoverAction failure events. Without this the event
		// lands with an empty severity and is effectively invisible to users.
		eventBuilder.WithSeverity(events.Error).WithDescription(fmt.Sprintf("Unable to ping kubernetes context %s at %s", k8sContext.Name, k8sContext.Server)).WithMetadata(map[string]interface{}{"error": err})
		if machinectx.log != nil {
			machinectx.log.Error(err)
		}
		return machines.NotFound, eventBuilder.Build(), err
	}

	machines.AfterConnectionTransition(ctx, func(accepted *connections.Connection) {
		contexts := []*models.K8sContext{&k8sContext}
		helper := machinectx.K8sCompRegHelper.UpdateContexts(contexts)
		register := []models.K8sRegistrationFunction{meshmodelcore.RegisterK8sMeshModelComponents}
		if accepted == nil {
			helper.RegisterComponents(contexts, register, machinectx.RegistryManager, machinectx.EventBroadcaster, provider, userUUID.String(), true)
			return
		}
		helper.RegisterComponentsWithStart(contexts, register, machinectx.RegistryManager, machinectx.EventBroadcaster, provider, userUUID.String(), true, func() context.Context {
			unlock, current := lockCurrentConnectionTransition(provider, accepted)
			if !current {
				return nil
			}
			defer unlock()
			return machinectx.LifecycleContext()
		})
	})

	return machines.Connect, nil, nil
}

func (ra *RegisterAction) ExecuteOnExit(ctx context.Context, machineCtx interface{}, data interface{}) (machines.EventType, *events.Event, error) {
	return machines.NoOp, nil, nil
}
