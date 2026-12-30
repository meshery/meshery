package kubernetes

import (
	"context"
	"errors"
	"fmt"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/machines"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/models/events"
)

type DiscoverAction struct{}

// ExecuteOnEntry is a no-op; DiscoverAction performs all of its work in Execute.
//
// TODO: Execute On Entry and Exit should not return next eventtype i suppose, look again.
func (da *DiscoverAction) ExecuteOnEntry(ctx context.Context, machineCtx interface{}, data interface{}) (machines.EventType, *events.Event, error) {
	return machines.NoOp, nil, nil
}

// Execute queries the Kubernetes server version and assigns server ID for the discovered context.
func (da *DiscoverAction) Execute(ctx context.Context, machineCtx interface{}, data interface{}) (machines.EventType, *events.Event, error) {
	userUUID, systemID := machines.ResolveUserAndSystemID(ctx)
	provider, _ := ctx.Value(models.ProviderCtxKey).(models.Provider)

	eventBuilder := models.NewServerEvent(ctx).ActedUpon(userUUID).WithCategory("connection").WithAction("update").FromSystem(systemID).FromOwner(userUUID).WithDescription("Failed to interact with the connection.").WithSeverity(events.Error)

	machinectx, err := GetMachineCtx(machineCtx, eventBuilder)
	if err != nil {
		eventBuilder.WithMetadata(map[string]interface{}{"error": err})
		return machines.NoOp, eventBuilder.Build(), err
	}

	// Snapshot k8sContext and handler under setupLock to prevent
	// races with concurrent RefreshK8sContext writes.
	machinectx.setupLock.Lock()
	k8sContext := machinectx.K8sContext
	handler := machinectx.clientset
	machinectx.setupLock.Unlock()

	// The event is about the connection, so it names the connection once the
	// machine context says which one it is.
	if connectionID := uuid.FromStringOrNil(k8sContext.ConnectionID); !connectionID.IsNil() {
		eventBuilder.ActedUpon(connectionID)
	}

	if handler == nil {
		err := fmt.Errorf("kubernetes client handler is nil")
		return machines.NotFound, eventBuilder.WithDescription(fmt.Sprintf("Could not assign server id, skipping context %s", k8sContext.Name)).WithMetadata(map[string]interface{}{
			"error": err,
		}).Build(), err
	}

	err = k8sContext.AssignServerID(ctx, handler)
	if err != nil {
		if ctx.Err() != nil {
			return machines.NoOp, nil, ctx.Err()
		}
		// The cluster's API server did not answer: the connection moves to
		// NOTFOUND, and SendEvent reports that as its unreachable condition.
		// metadata.error carries the error with its nested causes and the cause
		// the client error points at (models.ErrUnreachableKubeAPI).
		eventBuilder.WithDescription(fmt.Sprintf("Could not assign server id, skipping context %s", k8sContext.Name)).WithMetadata(map[string]interface{}{})
		return machines.NotFound, models.AttachEventError(eventBuilder, err, machinectx.log).Build(), err
	}

	err = k8sContext.AssignVersion(ctx, handler)
	if err != nil {
		if ctx.Err() != nil {
			return machines.NoOp, nil, ctx.Err()
		}
		machinectx.log.Info("unable to set kubernes server version, continuing without assigning version")
	}
	token, _ := ctx.Value(models.TokenCtxKey).(string)

	if provider == nil {
		errProvider := ErrDiscoverAction(fmt.Errorf("failed to retrieve provider from context"))
		eventBuilder.WithMetadata(map[string]interface{}{"error": errProvider})
		return machines.NoOp, eventBuilder.Build(), errProvider
	}

	// Guard against stale snapshot before the save: if the stored context changed
	// between the snapshot and now, discard this discovery result to avoid
	// writing the old cluster's ID onto a refreshed context.
	machinectx.setupLock.Lock()
	if machinectx.K8sContext.ConnectionID != k8sContext.ConnectionID ||
		machinectx.K8sContext.Server != k8sContext.Server ||
		machinectx.clientset != handler ||
		!k8sContextCredentialsEqual(machinectx.K8sContext, k8sContext) {
		machinectx.setupLock.Unlock()
		return machines.NoOp, nil, nil
	}
	machinectx.setupLock.Unlock()

	// Persist the freshly-resolved context (k8sContext, which now carries the
	// server ID and version assigned above) only after the guard verified the
	// snapshot is still current, so a stale discovery never writes to the
	// connection.
	// Automatic discovery carries no user intent to recreate: a context the
	// user deleted stays deleted when discovery finds it again. Only an
	// explicit re-import resurrects it.
	_, skippedDeleted, err := models.SaveK8sContextUnlessDeleted(provider, token, k8sContext, nil)
	if skippedDeleted {
		machinectx.log.Info(fmt.Sprintf("context %q was deleted; leaving it deleted on rediscovery", k8sContext.Name))
		return machines.NoOp, nil, nil
	}
	if errors.Is(err, models.ErrContextAlreadyPersisted) {
		machinectx.log.Info(fmt.Sprintf("context already persisted (\"%s\" at %s)", k8sContext.Name, k8sContext.Server))
		// The connection already exists, but its persisted kubernetesServerId can
		// be empty or stale: a connection first registered while its cluster's API
		// server was unreachable (or one migrated from an older Meshery that never
		// stored the server ID) is saved with no server ID, and neither
		// SaveK8sContext (it early-returns above) nor the FSM status update (it
		// rewrites the existing metadata verbatim) ever corrects it. Back-fill it
		// now from the server ID just resolved from the reachable cluster so the
		// dashboard's cluster_id filter matches the MeshSync data this cluster
		// streams under its real ID; without this the connection ingests data yet
		// the dashboard shows none. The reconcile lives in the models layer
		// alongside the rest of the connection/context persistence logic.
		if rerr := models.ReconcileK8sContextServerID(provider, token, k8sContext); rerr != nil {
			machinectx.log.Warn(rerr)
		}
	} else if err != nil {
		return machines.NoOp, eventBuilder.WithDescription(fmt.Sprintf("Unable to establish connection with context \"%s\" at %s", k8sContext.Name, k8sContext.Server)).WithMetadata(map[string]interface{}{"error": err}).Build(), err
	}

	// Apply the enriched fields and release the claim on the old cluster only
	// after the save succeeds. Re-check under setupLock that the snapshot is
	// still current, so a refresh racing the save does not apply stale fields.
	machinectx.setupLock.Lock()
	if machinectx.K8sContext.ConnectionID != k8sContext.ConnectionID ||
		machinectx.K8sContext.Server != k8sContext.Server ||
		machinectx.clientset != handler ||
		!k8sContextCredentialsEqual(machinectx.K8sContext, k8sContext) {
		machinectx.setupLock.Unlock()
		return machines.NoOp, nil, nil
	}
	prev := machinectx.K8sContext
	machinectx.K8sContext.KubernetesServerID = k8sContext.KubernetesServerID
	machinectx.K8sContext.Version = k8sContext.Version
	stopConnID := machinectx.applyClusterMoveLocked(prev, machinectx.K8sContext)
	if stopConnID != "" && machinectx.MesheryCtrlsHelper != nil {
		machinectx.MesheryCtrlsHelper.RemoveCtxControllerHandler(context.Background(), stopConnID)
	}
	machinectx.OperatorTracker.ReleaseOperatorClaimOnRefresh(prev, machinectx.K8sContext)
	machinectx.setupLock.Unlock()
	if stopConnID != "" {
		machinectx.stopMeshSyncHandler(stopConnID)
	}

	// machinectx.log.Debug("exiting execute func from discovered state", connection)

	return machines.Register, nil, nil
}

func (da *DiscoverAction) ExecuteOnExit(ctx context.Context, machineCtx interface{}, data interface{}) (machines.EventType, *events.Event, error) {
	return machines.NoOp, nil, nil
}
