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
	_, err = provider.SaveK8sContext(token, k8sContext, nil)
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

type probeOutcome int

const (
	probeOutcomeReachable probeOutcome = iota
	probeOutcomeUnreachable
	probeOutcomeCancelled
	probeOutcomeStale
)

type probeResult struct {
	outcome  probeOutcome
	snapshot models.K8sContext
	handler  *mkkube.Client
	event    *events.Event
	err      error
}

func isUserStoppedState(state machines.StateType) bool {
	switch state {
	case machines.DISCONNECTED, machines.IGNORED, machines.DELETED:
		return true
	default:
		return false
	}
}

func (m *MachineCtx) isSnapshotCurrentLocked(snapshot models.K8sContext, handler *mkkube.Client) bool {
	return m.K8sContext.ConnectionID == snapshot.ConnectionID &&
		m.K8sContext.Server == snapshot.Server &&
		m.clientset == handler &&
		k8sContextCredentialsEqual(m.K8sContext, snapshot)
}

// probeK8sReachability performs pure Kubernetes API reachability checks
// (/api/v1/namespaces/kube-system, nonfatal /version, and /livez) outside any
// FSM lock and without performing any database writes.
func probeK8sReachability(ctx context.Context, m *MachineCtx, eventBuilder *events.EventBuilder) probeResult {
	m.setupLock.Lock()
	k8sContext := m.K8sContext
	handler := m.clientset
	m.setupLock.Unlock()

	if connectionID := uuid.FromStringOrNil(k8sContext.ConnectionID); !connectionID.IsNil() {
		eventBuilder.ActedUpon(connectionID)
	}

	checkStale := func() bool {
		m.setupLock.Lock()
		stale := !m.isSnapshotCurrentLocked(k8sContext, handler)
		m.setupLock.Unlock()
		return stale
	}

	if handler == nil {
		if checkStale() {
			return probeResult{outcome: probeOutcomeStale}
		}
		err := fmt.Errorf("kubernetes client handler is nil")
		ev := eventBuilder.WithDescription(fmt.Sprintf("Could not assign server id, skipping context %s", k8sContext.Name)).
			WithMetadata(map[string]interface{}{"error": err}).Build()
		return probeResult{outcome: probeOutcomeUnreachable, snapshot: k8sContext, handler: handler, event: ev, err: err}
	}

	if err := k8sContext.AssignServerID(ctx, handler); err != nil {
		if ctx.Err() != nil {
			return probeResult{outcome: probeOutcomeCancelled, err: ctx.Err()}
		}
		if checkStale() {
			return probeResult{outcome: probeOutcomeStale}
		}
		eventBuilder.WithDescription(fmt.Sprintf("Could not assign server id, skipping context %s", k8sContext.Name)).
			WithMetadata(map[string]interface{}{})
		return probeResult{
			outcome:  probeOutcomeUnreachable,
			snapshot: k8sContext,
			handler:  handler,
			event:    models.AttachEventError(eventBuilder, err, m.log).Build(),
			err:      err,
		}
	}

	if err := k8sContext.AssignVersion(ctx, handler); err != nil {
		if ctx.Err() != nil {
			return probeResult{outcome: probeOutcomeCancelled, err: ctx.Err()}
		}
		if m.log != nil {
			m.log.Info("unable to set kubernes server version, continuing without assigning version")
		}
	}

	if err := k8sContext.PingTest(); err != nil {
		if ctx.Err() != nil {
			return probeResult{outcome: probeOutcomeCancelled, err: ctx.Err()}
		}
		if checkStale() {
			return probeResult{outcome: probeOutcomeStale}
		}
		eventBuilder.WithDescription(fmt.Sprintf("Unable to ping kubernetes context %s at %s", k8sContext.Name, k8sContext.Server)).
			WithMetadata(map[string]interface{}{})
		return probeResult{
			outcome:  probeOutcomeUnreachable,
			snapshot: k8sContext,
			handler:  handler,
			event:    models.AttachEventError(eventBuilder, err, m.log).Build(),
			err:      err,
		}
	}

	if checkStale() {
		return probeResult{outcome: probeOutcomeStale}
	}

	return probeResult{
		outcome:  probeOutcomeReachable,
		snapshot: k8sContext,
		handler:  handler,
	}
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
	if isUserStoppedState(inst.GetCurrentState()) || m.IsDisconnected() {
		return nil, nil
	}

	connectionID := inst.ID
	if connectionID.IsNil() {
		connectionID = uuid.FromStringOrNil(m.K8sContextSnapshot().ConnectionID)
	}
	if connectionID.IsNil() {
		return nil, nil
	}

	// Pre-check persisted status before hitting the cluster. Only connections
	// in a discovery-managed status are probed, and the exact observed status
	// becomes the sole predicate for the conditional write below.
	preConn, statusCode, err := provider.GetConnectionByID(token, connectionID)
	if err != nil || preConn == nil || statusCode == http.StatusNotFound {
		return nil, nil
	}
	if !machines.IsDiscoveryManagedStatus(preConn.Status) {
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

	res := probeK8sReachability(ctx, m, eventBuilder)
	switch res.outcome {
	case probeOutcomeCancelled, probeOutcomeStale:
		return nil, nil
	}

	targetStatus := connections.CONNECTED
	if res.outcome == probeOutcomeUnreachable {
		targetStatus = connections.NOTFOUND
	}

	// Check FSM state before acquiring probeCommitLock so we never nest
	// probeCommitLock -> inst.mx (RefreshK8sContext runs under inst.mx and
	// acquires probeCommitLock).
	if isUserStoppedState(inst.GetCurrentState()) {
		return nil, nil
	}

	// Serialize credential-freshness validation with the conditional status
	// write under probeCommitLock (lock order: probeCommitLock -> setupLock) so
	// a concurrent RefreshK8sContext cannot rotate credentials between the
	// freshness check and the DB write.
	m.probeCommitLock.Lock()
	m.setupLock.Lock()
	disconnected := m.disconnected
	stale := !m.isSnapshotCurrentLocked(res.snapshot, res.handler)
	m.setupLock.Unlock()
	if disconnected || stale {
		m.probeCommitLock.Unlock()
		return nil, nil
	}

	// Use the exact observed status as the sole predicate so any concurrent
	// transition (including user Disconnect/Delete/Ignore or another probe)
	// causes the local store to reject a stale write.
	applied, _, uerr := provider.UpdateConnectionStatusIf(
		token,
		connectionID,
		[]connections.ConnectionStatus{observedPreStatus},
		targetStatus,
	)
	m.probeCommitLock.Unlock()
	if uerr != nil {
		if reconciled, _, getErr := provider.GetConnectionByID(token, connectionID); getErr == nil && reconciled != nil && reconciled.Status == targetStatus {
			applied = true
		} else {
			return events.NewEvent().
				WithDescription(fmt.Sprintf("Operation succeeded but failed to update the status of the connection to %s.", targetStatus)).
				WithSeverity(events.Error).
				WithMetadata(map[string]interface{}{"error": uerr}).
				FromSystem(systemID).
				FromOwner(userUUID).
				ActedUpon(connectionID).
				WithCategory("connection").
				WithAction("update").
				Build(), uerr
		}
	}
	if !applied {
		return nil, nil
	}

	condKey := UnreachableConditionKey(connectionID)

	if res.outcome == probeOutcomeUnreachable {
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
		if observedPreStatus == connections.NOTFOUND {
			// Recurrence on an already-open ConditionUnreachable.
			return errEvent, nil
		}
		return errEvent, res.err
	}

	// Reachable: update in-memory MachineCtx metadata and handle cluster move.
	var stopConnID string
	var clusterMoved bool
	m.setupLock.Lock()
	if !m.isSnapshotCurrentLocked(res.snapshot, res.handler) {
		m.setupLock.Unlock()
		return nil, nil
	}
	prev := m.K8sContext
	m.K8sContext.KubernetesServerID = res.snapshot.KubernetesServerID
	m.K8sContext.Version = res.snapshot.Version
	stopConnID = m.applyClusterMoveLocked(prev, m.K8sContext)
	if stopConnID != "" {
		m.clusterMovePending = true
	}
	clusterMoved = m.clusterMovePending
	m.clusterMovePending = false
	m.OperatorTracker.ReleaseOperatorClaimOnRefresh(prev, m.K8sContext)
	m.setupLock.Unlock()
	if stopConnID != "" {
		m.stopMeshSyncHandler(stopConnID)
	}

	// Persist observed server ID and version without creating a connection or
	// overwriting status.
	if rerr := models.UpdateK8sContextMetadataIfManaged(provider, token, res.snapshot, machines.DiscoveryManagedStatuses); rerr != nil && m.log != nil {
		m.log.Warn(rerr)
	}

	// Preserve startup, recovery, and cluster-move component registration and
	// MeshSync setup without clearing the disconnected flag. Pass the observed
	// prior status so executeConnectSetup sees NOTFOUND on recovery and
	// restarts embedded MeshSync instead of reusing a stale session.
	prevFSMState := inst.GetCurrentState()
	if !m.IsDisconnected() && !isUserStoppedState(prevFSMState) {
		if observedPreStatus == connections.NOTFOUND || prevFSMState == machines.InitialState || clusterMoved {
			inst.SyncStateIfIn([]machines.StateType{machines.InitialState, machines.NOTFOUND}, machines.CONNECTED)
			registerK8sComponents(m, res.snapshot, provider, userUUID)
			setupCtx := context.WithValue(ctx, models.ProviderCtxKey, provider)
			setupCtx = context.WithValue(setupCtx, models.TokenCtxKey, token)
			setupCtx = machines.WithPriorStatus(setupCtx, observedPreStatus)
			if _, _, serr := executeConnectSetup(setupCtx, m, provider, false); serr != nil && m.log != nil {
				m.log.Warn(serr)
			}
		}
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
