package kubernetes

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/machines"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshkit/models/events"
	mkkube "github.com/meshery/meshkit/utils/kubernetes"
	"github.com/meshery/schemas/models/core"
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

type probeResult struct {
	context models.K8sContext
	event   *events.Event
	err     error
}

func isUserStoppedState(state machines.StateType) bool {
	switch state {
	case machines.DISCONNECTED, machines.IGNORED, machines.DELETED:
		return true
	default:
		return false
	}
}

// probeK8sReachability performs pure Kubernetes API reachability checks
// (/api/v1/namespaces/kube-system, nonfatal /version, and /livez) outside any
// FSM lock and without performing any database writes.
func probeK8sReachability(ctx context.Context, k8sContext models.K8sContext, handler *mkkube.Client, m *MachineCtx, eventBuilder *events.EventBuilder) probeResult {
	if handler == nil {
		err := fmt.Errorf("kubernetes client handler is nil")
		ev := eventBuilder.WithDescription(fmt.Sprintf("Could not assign server id, skipping context %s", k8sContext.Name)).
			WithMetadata(map[string]interface{}{"error": err}).Build()
		return probeResult{event: ev, err: err}
	}
	if err := k8sContext.AssignServerID(ctx, handler); err != nil {
		eventBuilder.WithDescription(fmt.Sprintf("Could not assign server id, skipping context %s", k8sContext.Name)).
			WithMetadata(map[string]interface{}{})
		return probeResult{event: models.AttachEventError(eventBuilder, err, m.log).Build(), err: err}
	}

	k8sContext.Version = ""
	versionTimeout := 5 * time.Second
	if deadline, ok := ctx.Deadline(); ok {
		if remaining := time.Until(deadline); remaining > 0 && remaining/2 < versionTimeout {
			versionTimeout = remaining / 2
		}
	}
	versionCtx, cancelVersion := context.WithTimeout(ctx, versionTimeout)
	err := k8sContext.AssignVersion(versionCtx, handler)
	cancelVersion()
	if err != nil && m.log != nil {
		m.log.Info("unable to set Kubernetes server version, continuing without assigning version")
	}
	if ctx.Err() != nil {
		return probeResult{err: ctx.Err()}
	}

	if err := k8sContext.PingTest(); err != nil {
		eventBuilder.WithDescription(fmt.Sprintf("Unable to ping kubernetes context %s at %s", k8sContext.Name, k8sContext.Server)).
			WithMetadata(map[string]interface{}{})
		return probeResult{event: models.AttachEventError(eventBuilder, err, m.log).Build(), err: err}
	}
	return probeResult{context: k8sContext}
}

// ProbeReachability runs a decoupled background reachability probe without
// calling StateMachine.ResetState or driving lifecycle transitions via SendEvent.
// It preserves ConditionUnreachable correlation, atomic conditional status
// writes, and startup/recovery component registration and MeshSync setup.
func (m *MachineCtx) ProbeReachability(
	ctx context.Context,
	inst *machines.StateMachine,
	provider models.Provider,
	token string,
	userUUID core.Uuid,
	systemID core.Uuid,
) (*events.Event, error) {
	if m == nil || inst == nil || provider == nil {
		return nil, nil
	}
	if isUserStoppedState(inst.GetCurrentState()) {
		return nil, nil
	}

	m.setupLock.Lock()
	snapshot, handler, epoch, connectGen := m.K8sContext, m.clientset, m.lifecycleEpoch, m.explicitConnectGen
	disconnected := m.disconnected
	m.setupLock.Unlock()
	connectionID := uuid.FromStringOrNil(snapshot.ConnectionID)
	if disconnected || connectionID.IsNil() || (!inst.ID.IsNil() && inst.ID != connectionID) {
		return nil, nil
	}

	// Pre-check persisted status before hitting the cluster. Only connections
	// in a discovery-managed status are probed, and the exact observed status
	// becomes the sole predicate for the conditional write below.
	preConn, statusCode, err := provider.GetConnectionByID(token, connectionID)
	if err != nil || preConn == nil || statusCode == http.StatusNotFound {
		return nil, nil
	}
	if preConn.Kind != "kubernetes" || !machines.IsDiscoveryManagedStatus(preConn.Status) {
		return nil, nil
	}
	observedPreStatus := preConn.Status

	eventBuilder := models.NewServerEvent(ctx).
		ActedUpon(connectionID).
		WithCategory("connection").
		WithAction("update").
		FromSystem(systemID).
		FromOwner(userUUID).
		WithDescription("Failed to interact with the connection.").
		WithSeverity(events.Error)

	res := probeK8sReachability(ctx, snapshot, handler, m, eventBuilder)
	if ctx.Err() != nil {
		return nil, nil
	}

	preProbeFSMState := inst.GetCurrentState()
	if isUserStoppedState(preProbeFSMState) {
		return nil, nil
	}

	targetStatus := connections.CONNECTED
	targetFSMState := machines.CONNECTED
	if res.err != nil {
		targetStatus = connections.NOTFOUND
		targetFSMState = machines.NOTFOUND
	}

	// Hold probeCommitLock across snapshot revalidation, conditional status
	// write, and metadata persistence so a concurrent RefreshK8sContext cannot
	// land between the check and either write. Bound I/O with ctx.Err().
	m.probeCommitLock.Lock()
	m.setupLock.Lock()
	current := m.isProbeSnapshotCurrentLocked(epoch, connectGen, handler, snapshot)
	m.setupLock.Unlock()
	if !current || ctx.Err() != nil {
		m.probeCommitLock.Unlock()
		return nil, nil
	}

	applied, _, updateErr := provider.UpdateConnectionStatusIf(
		token, connectionID, []connections.ConnectionStatus{observedPreStatus}, targetStatus,
	)
	if updateErr != nil && ctx.Err() == nil {
		if stored, _, err := provider.GetConnectionByID(token, connectionID); err == nil && stored != nil && stored.Status == targetStatus {
			applied, updateErr = true, nil
		}
	}
	if updateErr != nil {
		m.probeCommitLock.Unlock()
		return events.NewEvent().
			WithDescription(fmt.Sprintf("Operation succeeded but failed to update the status of the connection to %s.", targetStatus)).
			WithSeverity(events.Error).
			WithMetadata(map[string]interface{}{
				"error":         updateErr,
				"currentStatus": observedPreStatus,
			}).
			FromSystem(systemID).
			FromOwner(userUUID).
			ActedUpon(connectionID).
			WithCategory("connection").
			WithAction("update").
			Build(), updateErr
	}
	if !applied {
		m.probeCommitLock.Unlock()
		return nil, nil
	}
	commitGen := m.probeCommitGen.Add(1)

	var stopConnID string
	var setupPending bool
	if res.err == nil {
		m.setupLock.Lock()
		prev := m.K8sContext
		if res.context.KubernetesServerID != nil && (prev.KubernetesServerID == nil || *prev.KubernetesServerID != *res.context.KubernetesServerID) {
			m.K8sContext.KubernetesServerID = res.context.KubernetesServerID
		}
		if res.context.Version != "" {
			m.K8sContext.Version = res.context.Version
		}
		stopConnID = m.applyClusterMoveLocked(prev, m.K8sContext)
		m.OperatorTracker.ReleaseOperatorClaimOnRefresh(prev, m.K8sContext)
		if observedPreStatus == connections.NOTFOUND || (preProbeFSMState != machines.CONNECTED && m.probeSetupStatus == "") {
			m.probeSetupStatus = observedPreStatus
		}
		setupPending = m.probeSetupStatus != ""
		m.setupLock.Unlock()

		if err := models.UpdateK8sContextMetadataIfManaged(provider, token, res.context); err != nil && m.log != nil {
			m.log.Warn(err)
		}
	}
	if stopConnID != "" {
		m.stopMeshSyncHandler(stopConnID)
	}
	m.probeCommitLock.Unlock()

	synced := inst.SyncStateIfIn([]machines.StateType{
		machines.InitialState, machines.DISCOVERED, machines.REGISTERED, machines.NOTFOUND, machines.CONNECTED,
	}, targetFSMState, func(_ machines.StateType) bool {
		return m.probeCommitGen.Load() == commitGen
	})
	if synced && res.err == nil && ctx.Err() == nil {
		m.runReachableProbeSideEffects(ctx, provider, token, connectionID, userUUID, systemID, res.context, setupPending, epoch, connectGen, handler, snapshot)
	}

	condKey := UnreachableConditionKey(connectionID)

	if res.err != nil {
		errEvent := res.event
		if errEvent == nil {
			errEvent = events.NewEvent().
				WithDescription(fmt.Sprintf("%s connection action failed.", machineName)).
				ActedUpon(connectionID).
				FromOwner(userUUID).
				FromSystem(systemID).
				WithCategory("connection").
				WithAction("update").
				WithSeverity(events.Error).
				WithMetadata(map[string]interface{}{"error": res.err}).
				Build()
		}
		if condKey != "" {
			errEvent.CorrelationKey = &condKey
		}
		if errEvent.Metadata == nil {
			errEvent.Metadata = map[string]interface{}{}
		}
		errEvent.Metadata["currentStatus"] = machines.NOTFOUND
		if observedPreStatus == connections.NOTFOUND {
			// Recurrence on an already-open ConditionUnreachable.
			return errEvent, nil
		}
		return errEvent, res.err
	}

	ev := events.NewEvent().
		WithDescription(fmt.Sprintf("%s connection changed to %s", machineName, machines.CONNECTED)).
		FromSystem(systemID).
		FromOwner(userUUID).
		ActedUpon(connectionID).
		WithCategory("connection").
		WithAction("update").
		WithMetadata(map[string]interface{}{
			"previousStatus": observedPreStatus,
			"currentStatus":  machines.CONNECTED,
		}).
		WithSeverity(events.Informational).
		Build()

	if observedPreStatus == connections.NOTFOUND && condKey != "" {
		resolvedAt := time.Now().UTC()
		ev.CorrelationKey = &condKey
		ev.ResolvedAt = &resolvedAt
		ev.Category = "connection"
		ev.Severity = events.Success
		ev.Description = fmt.Sprintf("%s connection is reachable again and changed to %s", machineName, machines.CONNECTED)
	}

	return ev, nil
}

func (m *MachineCtx) isProbeSnapshotCurrentLocked(epoch, connectGen uint64, handler *mkkube.Client, snapshot models.K8sContext) bool {
	return !m.disconnected &&
		m.lifecycleEpoch == epoch &&
		m.explicitConnectGen == connectGen &&
		m.clientset == handler &&
		m.K8sContext.ConnectionID == snapshot.ConnectionID &&
		m.K8sContext.KubernetesServerID == snapshot.KubernetesServerID &&
		m.K8sContext.Version == snapshot.Version &&
		k8sContextCredentialsEqual(m.K8sContext, snapshot)
}

func (m *MachineCtx) runReachableProbeSideEffects(ctx context.Context, provider models.Provider, token string, connectionID, userUUID, systemID core.Uuid, observed models.K8sContext, setupPending bool, epoch, connectGen uint64, handler *mkkube.Client, snapshot models.K8sContext) {
	if !setupPending && m.K8sCompRegHelper == nil {
		return
	}
	m.setupLock.Lock()
	stillCurrent := !m.disconnected &&
		m.lifecycleEpoch == epoch &&
		m.explicitConnectGen == connectGen &&
		m.clientset == handler &&
		m.K8sContext.ConnectionID == snapshot.ConnectionID &&
		k8sContextCredentialsEqual(m.K8sContext, snapshot)
	m.setupLock.Unlock()
	if !stillCurrent || ctx.Err() != nil {
		return
	}
	connection, _, err := provider.GetConnectionByID(token, connectionID)
	if err != nil {
		if m.log != nil {
			m.log.Warn(err)
		}
		return
	}
	if connection == nil || connection.Status != connections.CONNECTED || connection.Kind != "kubernetes" {
		return
	}
	m.probeCommitLock.Lock()
	m.setupLock.Lock()
	stillCurrent = !m.disconnected &&
		m.lifecycleEpoch == epoch &&
		m.explicitConnectGen == connectGen &&
		m.clientset == handler &&
		m.K8sContext.ConnectionID == snapshot.ConnectionID &&
		k8sContextCredentialsEqual(m.K8sContext, snapshot)
	m.setupLock.Unlock()
	if !stillCurrent || ctx.Err() != nil {
		m.probeCommitLock.Unlock()
		return
	}
	registerK8sComponents(m, observed, provider, userUUID)
	m.probeCommitLock.Unlock()
	if setupPending {
		ctx = context.WithValue(ctx, models.TokenCtxKey, token)
		ctx = context.WithValue(ctx, models.ProviderCtxKey, provider)
		if _, _, err := startConnectSetup(ctx, m, provider, token, connectionID, connection, userUUID, systemID, false); err != nil && m.log != nil {
			m.log.Warn(err)
		}
	}
}
