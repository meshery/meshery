package kubernetes

import (
	"context"
	"fmt"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/machines"
	"github.com/meshery/meshery/server/models"
	meshmodelcore "github.com/meshery/meshery/server/models/meshmodel/core"
	"github.com/meshery/meshkit/models/events"
	"github.com/meshery/schemas/models/core"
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

	// Reopen the lifecycle on explicit user registration so a ping failure
	// (transitioning IGNORED -> NOTFOUND) remains eligible for background recovery.
	machinectx.SetDisconnected(false)

	k8sContext := machinectx.K8sContextSnapshot()
	eventBuilder.ActedUpon(uuid.FromStringOrNil(k8sContext.ConnectionID))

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

	registerK8sComponents(machinectx, k8sContext, provider, userUUID)

	return machines.Connect, nil, nil
}

func registerK8sComponents(machinectx *MachineCtx, k8sContext models.K8sContext, provider models.Provider, userUUID core.Uuid) {
	if helper := machinectx.K8sCompRegHelper; helper != nil {
		contexts := []*models.K8sContext{&k8sContext}
		helper.UpdateContexts(contexts).RegisterComponents(contexts, []models.K8sRegistrationFunction{meshmodelcore.RegisterK8sMeshModelComponents}, machinectx.RegistryManager, machinectx.EventBroadcaster, provider, userUUID.String(), true)
	}
}

func (ra *RegisterAction) ExecuteOnExit(ctx context.Context, machineCtx interface{}, data interface{}) (machines.EventType, *events.Event, error) {
	return machines.NoOp, nil, nil
}
