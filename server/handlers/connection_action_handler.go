package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/gofrs/uuid"
	"github.com/gorilla/mux"
	mhelpers "github.com/meshery/meshery/server/machines/helpers"
	"github.com/meshery/meshery/server/machines/kubernetes"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshkit/models/events"
	"github.com/meshery/schemas/models/core"
	schemasConnection "github.com/meshery/schemas/models/v1beta3/connection"
)

// flushMeshsyncAction is a connection action that is not yet part of the
// published schemas action enum (v1.3.26 defines only setMeshsyncMode). The
// wire field is an open string, so it is handled here by value until the
// schemas enum change is published and this can reference the generated
// constant. Keep in sync with the connection action enum in meshery/schemas.
const flushMeshsyncAction schemasConnection.ConnectionActionRequestAction = "flushMeshsync"

// maxConnectionActionPayloadSize caps connection action request bodies at
// 4 MiB, matching other JSON payload handlers in this package (e.g.
// performance_profiles_handler.go) while leaving ample room for action payloads.
const maxConnectionActionPayloadSize = 4 << 20 // 4 MiB

// PerformConnectionAction handles POST /api/integrations/connections/{connectionId}/actions.
//
// It performs a side-effecting operation on a connection, selected by the
// `action` discriminator in the body, with the server owning any metadata merge
// and cluster-side effects. This is deliberately separate from PUT /{connectionId}
// (which updates resource fields): the old flow overloaded PUT by sniffing
// meshsync_deployment_mode out of the client's metadata, which — combined with a
// body that dropped the connection id — persisted onto a nil-id row (INSERT),
// creating a duplicate connection and never updating the real one. Here the
// client sends only the intent and the server reads the connection by its URL
// id, so persistence always targets the correct row.
func (h *Handler) PerformConnectionAction(w http.ResponseWriter, req *http.Request, _ *models.Preference, user *models.User, provider models.Provider) {
	connectionID, err := uuid.FromString(mux.Vars(req)["connectionId"])
	if err != nil {
		invalidIDErr := models.ErrInvalidUUID(fmt.Errorf("invalid connection ID: %w", err))
		h.log.Error(invalidIDErr)
		writeMeshkitError(w, invalidIDErr, http.StatusBadRequest)
		return
	}
	if connectionID == uuid.Nil {
		invalidIDErr := models.ErrInvalidUUID(fmt.Errorf("invalid connection ID: %s", connectionID))
		h.log.Error(invalidIDErr)
		writeMeshkitError(w, invalidIDErr, http.StatusBadRequest)
		return
	}

	defer func() { _ = req.Body.Close() }()
	body, err := io.ReadAll(http.MaxBytesReader(w, req.Body, maxConnectionActionPayloadSize))
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			limitErr := ErrRequestBody(fmt.Errorf("request body exceeds maximum allowed size of 4 MiB (%d bytes): %w", maxConnectionActionPayloadSize, err))
			h.log.Error(limitErr)
			writeMeshkitError(w, limitErr, http.StatusRequestEntityTooLarge)
			return
		}
		h.log.Error(ErrRequestBody(err))
		writeMeshkitError(w, ErrRequestBody(err), http.StatusBadRequest)
		return
	}

	var actionReq schemasConnection.ConnectionActionRequest
	if err := json.Unmarshal(body, &actionReq); err != nil {
		h.log.Error(models.ErrUnmarshal(err, "connection action"))
		writeMeshkitError(w, models.ErrUnmarshal(err, "connection action"), http.StatusBadRequest)
		return
	}

	switch actionReq.Action {
	case schemasConnection.SetMeshsyncMode:
		if !h.requireProvider(w, provider) {
			return
		}
		h.setMeshsyncDeploymentModeAction(w, req, connectionID, actionReq, user, provider)
	case flushMeshsyncAction:
		if !h.requireProvider(w, provider) {
			return
		}
		h.flushMeshsyncAction(w, req, connectionID, user, provider)
	default:
		writeJSONError(w, fmt.Sprintf("unsupported connection action %q", actionReq.Action), http.StatusBadRequest)
	}
}

// setMeshsyncDeploymentModeAction switches the MeshSync deployment mode
// (operator ↔ embedded) for a kubernetes connection. It merges the mode into the
// existing (server-side) metadata, persists it to the correct connection, then
// redeploys MeshSync asynchronously — controller status streams the progress.
func (h *Handler) setMeshsyncDeploymentModeAction(
	w http.ResponseWriter,
	req *http.Request,
	connectionID core.Uuid,
	actionReq schemasConnection.ConnectionActionRequest,
	user *models.User,
	provider models.Provider,
) {
	var userID core.Uuid
	if user != nil {
		userID = user.ID
	}
	var systemID uuid.UUID
	if h.SystemID != nil {
		systemID = *h.SystemID
	}
	token, _ := req.Context().Value(models.TokenCtxKey).(string)
	eventBuilder := events.NewEvent().ActedUpon(connectionID).FromOwner(userID).FromSystem(systemID).WithCategory("connection").WithAction("update")

	if actionReq.Mode == nil {
		writeJSONError(w, "mode is required for the setMeshsyncMode action", http.StatusBadRequest)
		return
	}
	newMode := connections.MeshsyncDeploymentModeFromString(string(*actionReq.Mode))
	if newMode == connections.MeshsyncDeploymentModeUndefined {
		writeJSONError(w, fmt.Sprintf("invalid meshsync deployment mode %q", *actionReq.Mode), http.StatusBadRequest)
		return
	}

	// Existing connection is the source of truth for identity + metadata.
	existing, ok := h.fetchKubernetesConnectionForAction(
		w,
		provider,
		token,
		connectionID,
		"meshsync deployment mode is only applicable to kubernetes connections",
	)
	if !ok {
		return
	}

	// Resolve the mode this connection is actually running through the same
	// chain the rest of the server uses, rather than trusting the materialized
	// cache alone: a server-wide default changed since the last write would
	// otherwise make this handler compare against a stale value.
	override, err := connections.ControllersConfigFromMetadata(existing.Metadata)
	if err != nil {
		h.log.Error(err)
		writeMeshkitError(w, err, http.StatusBadRequest)
		return
	}
	serverDefaults, err := models.GetControllersConfigDefaults(h.dbHandler)
	if err != nil {
		h.log.Error(err)
		writeMeshkitError(w, err, http.StatusInternalServerError)
		return
	}
	merged, _ := connections.ResolveControllersConfig(override, serverDefaults)
	oldMode := connections.ResolveDeploymentMode(merged, existing.Metadata, h.MeshsyncDefaultDeploymentMode).Mode

	// Idempotent: mode already at target — return current connection unchanged.
	// An inherited mode that already equals the target is still recorded as an
	// explicit override below only when it differs, so pressing "operator" on a
	// connection already inheriting "operator" does not pin it. When an earlier
	// switch failed after its mode was saved, there is nothing to save, but
	// MeshSync still has to be switched.
	modeSaved := oldMode == newMode
	if modeSaved {
		runningMode, running := h.runningMeshsyncDeploymentMode(connectionID)
		stopped := newMode == connections.MeshsyncDeploymentModeEmbedded && h.embeddedMeshsyncStopped(connectionID)
		if !stopped && (!running || runningMode == newMode) {
			writeJSONMessage(w, existing, http.StatusOK)
			return
		}
		oldMode = runningMode
	}

	// Server owns the merge: preserve all existing metadata, set only the mode.
	// The choice is stored once, in the layered controllers-configuration
	// override — the same field the controllers editor writes — so the two
	// entry points can never disagree about what this connection is set to.
	// The meshsync_deployment_mode entry is refreshed purely as the
	// materialization legacy consumers read.
	metadata := existing.Metadata
	if metadata == nil {
		metadata = core.Map{}
	}
	updated := existing
	if !modeSaved {
		if err := connections.SetDeploymentModeOverride(metadata, newMode); err != nil {
			h.log.Error(err)
			writeMeshkitError(w, err, http.StatusBadRequest)
			return
		}
		connections.MaterializeMeshsyncDeploymentMode(metadata, newMode)

		// Persist to the connection identified by the URL id (never a nil id).
		payload := &connections.ConnectionPayload{
			ID:           connectionID,
			Name:         existing.Name,
			Kind:         existing.Kind,
			Type:         existing.ConnectionType,
			SubType:      existing.SubType,
			Status:       existing.Status,
			MetaData:     metadata,
			CredentialID: existing.CredentialID,
		}
		updated, err = provider.UpdateConnectionById(token, payload, connectionID.String())
		if err != nil {
			_err := ErrFailToSave(err, "connection")
			event := eventBuilder.WithSeverity(events.Error).WithDescription("Failed to persist MeshSync deployment mode").WithMetadata(map[string]any{"error": _err}).Build()
			h.persistAndPublish(provider, token, userID, event)
			h.log.Error(_err)
			writeMeshkitError(w, _err, http.StatusInternalServerError)
			return
		}
	}
	// A provider can return (nil, nil) on a 2xx with an empty connection body.
	// Fall back to the merged existing connection (it already carries the new
	// mode) so the response and the downstream name lookups don't nil-deref.
	if updated == nil {
		updated = existing
	}

	// Redeploy MeshSync for the new mode without blocking the response; the
	// controller-status SSE stream reflects the deploy/undeploy progress.
	// Detach from the request lifecycle but keep context values (token, etc.).
	detachedCtx := context.WithoutCancel(req.Context())
	// Keep the failure builder independent from the success builder. Build()
	// returns a pointer into the builder, and both events must retain the
	// operation's shared OperationID without overwriting each other.
	failureBuilder := *eventBuilder
	go func() {
		outcome, rerr := h.reconcileMeshsyncDeploymentMode(detachedCtx, connectionID, newMode, token, userID, provider)
		if rerr != nil {
			h.log.Error(rerr)
			event := failureBuilder.WithSeverity(events.Error).
				WithDescription(fmt.Sprintf("MeshSync mode saved as '%s' but redeploy failed for connection %s", newMode, updated.Name)).
				WithMetadata(map[string]any{"error": rerr, "connectionId": connectionID}).Build()
			h.persistAndPublish(provider, token, userID, event)
			return
		}

		if outcome == modeReconcileSuperseded {
			return
		}

		// A disconnected or untracked connection is a successful skip, not a
		// completed redeploy. The response only says that the mode was saved, so
		// tell the user that the cluster still runs in the old one.
		if outcome == modeReconcileDeferred {
			event := eventBuilder.WithSeverity(events.Informational).
				WithDescription(fmt.Sprintf("MeshSync deployment mode saved as '%s' for connection %s. It will be applied when Meshery Server next connects to the cluster.", newMode, updated.Name)).
				WithMetadata(map[string]any{"connectionId": connectionID}).Build()
			h.persistAndPublish(provider, token, userID, event)
			return
		}

		if outcome == modeReconcileDone {
			description := fmt.Sprintf("MeshSync deployment mode changed from '%s' to '%s' for connection %s", oldMode, newMode, updated.Name)
			event := eventBuilder.WithSeverity(events.Informational).WithDescription(description).WithMetadata(map[string]any{
				"meshsyncDeploymentModeOld": oldMode,
				"meshsyncDeploymentModeNew": newMode,
				"connectionId":              connectionID,
			}).Build()
			h.persistAndPublish(provider, token, userID, event)
			h.log.Info(description)
		}

		// Embedded MeshSync was started with the saved settings. In operator
		// mode they still have to be written to the cluster. Settings may have
		// been saved while the mode switch ran, so read the connection again.
		if newMode == connections.MeshsyncDeploymentModeOperator {
			if current, _, err := provider.GetConnectionByID(token, connectionID); err != nil {
				h.log.Warnf("controllers config: could not re-read connection %s after the mode switch: %v", connectionID, err)
			} else if current != nil {
				metadata = current.Metadata
			}
			h.applyControllersConfigToConnection(detachedCtx, connectionID, metadata, token, userID, provider, func() *events.EventBuilder {
				return events.NewEvent().ActedUpon(connectionID).FromOwner(userID).FromSystem(*h.SystemID).WithCategory("connection").WithAction("update")
			})
		}
	}()

	writeJSONMessage(w, updated, http.StatusOK)
}

// fetchKubernetesConnectionForAction loads connectionID from provider and
// validates that it exists and targets a Kubernetes connection, writing a
// structured HTTP error response when the lookup fails or the kind mismatches.
func (h *Handler) fetchKubernetesConnectionForAction(
	w http.ResponseWriter,
	provider models.Provider,
	token string,
	connectionID core.Uuid,
	nonKubeMsg string,
) (*connections.Connection, bool) {
	existing, statusCode, err := provider.GetConnectionByID(token, connectionID)
	if err != nil || existing == nil {
		missingErr := err == nil
		if err == nil {
			err = fmt.Errorf("connection %s not found", connectionID)
		}
		if statusCode < http.StatusBadRequest {
			if missingErr {
				statusCode = http.StatusNotFound
			} else {
				statusCode = providerStatusOrInternal(err)
			}
		}
		_err := ErrFailToSave(err, "connection")
		if h != nil && h.log != nil {
			h.log.Error(_err)
		}
		writeMeshkitError(w, _err, statusCode)
		return nil, false
	}
	if existing.Kind != "kubernetes" {
		writeJSONError(w, nonKubeMsg, http.StatusBadRequest)
		return nil, false
	}
	return existing, true
}

// flushMeshsyncAction clears the cached MeshSync resources for a kubernetes
// connection's cluster and triggers a fresh resync from the live cluster. This
// is the connection-scoped equivalent of the old GraphQL resyncCluster
// (clearDB + ReSync, no hard reset): the server resolves the cluster from the
// connection's live machine context, so the flush is always keyed to the right
// cluster without the client passing a k8scontext id.
func (h *Handler) flushMeshsyncAction(
	w http.ResponseWriter,
	req *http.Request,
	connectionID core.Uuid,
	user *models.User,
	provider models.Provider,
) {
	var userID core.Uuid
	if user != nil {
		userID = user.ID
	}
	var systemID uuid.UUID
	if h.SystemID != nil {
		systemID = *h.SystemID
	}
	token, _ := req.Context().Value(models.TokenCtxKey).(string)
	eventBuilder := events.NewEvent().ActedUpon(connectionID).FromOwner(userID).FromSystem(systemID).WithCategory("connection").WithAction("update")

	existing, ok := h.fetchKubernetesConnectionForAction(
		w,
		provider,
		token,
		connectionID,
		"flushing MeshSync data is only applicable to kubernetes connections",
	)
	if !ok {
		return
	}

	tracker := h.ConnectionToStateMachineInstanceTracker
	if tracker == nil {
		writeJSONError(w, "state machine instance tracker is nil", http.StatusInternalServerError)
		return
	}
	machine, ok := tracker.Get(connectionID)
	if !ok || machine == nil {
		writeJSONError(w, fmt.Sprintf("no active session for connection %s; connect the cluster before flushing MeshSync", connectionID), http.StatusConflict)
		return
	}
	machineCtx, err := kubernetes.GetMachineCtx(machine.GetContext(), nil)
	if err != nil || machineCtx == nil {
		writeJSONError(w, fmt.Sprintf("failed to resolve machine context for connection %s", connectionID), http.StatusInternalServerError)
		return
	}

	// Keep the connection lifecycle stable while checking its state,
	// flushing cached resources, and requesting a MeshSync resync.
	var resyncErr error
	connected, flushErr := machineCtx.WithConnectedK8sContext(func(k8sCtx models.K8sContext) error {
		flushCallback := func() error {
			return flushMeshSyncForContext(provider, k8sCtx)
		}
		operationFlushErr, operationResyncErr := mhelpers.FlushAndResyncResources(req.Context(), machine, machineCtx, flushCallback)
		resyncErr = operationResyncErr
		return operationFlushErr
	})
	if !connected {
		writeJSONError(w, fmt.Sprintf("connection %s is disconnected; reconnect the cluster before flushing MeshSync", connectionID), http.StatusConflict)
		return
	}
	if flushErr != nil {
		event := eventBuilder.WithSeverity(events.Error).WithDescription("Failed to flush MeshSync data").WithMetadata(map[string]any{"error": flushErr, "connectionId": connectionID}).Build()
		h.persistAndPublish(provider, token, userID, event)
		h.log.Error(flushErr)
		writeMeshkitError(w, flushErr, http.StatusInternalServerError)
		return
	}

	// The cache flush and resync request have already been performed together.
	if resyncErr != nil {
		event := eventBuilder.WithSeverity(events.Error).WithDescription(fmt.Sprintf("MeshSync resync failed for connection %s", existing.Name)).WithMetadata(map[string]any{"error": resyncErr, "connectionId": connectionID}).Build()
		h.persistAndPublish(provider, token, userID, event)
		h.log.Error(resyncErr)
		writeJSONError(w, fmt.Sprintf("failed to publish MeshSync resync request; cached resources were not flushed: %v", resyncErr), http.StatusInternalServerError)
		return
	}

	description := fmt.Sprintf("MeshSync data flushed and resync requested for connection %s", existing.Name)
	event := eventBuilder.WithSeverity(events.Informational).WithDescription(description).WithMetadata(map[string]any{"connectionId": connectionID}).Build()
	h.persistAndPublish(provider, token, userID, event)
	h.log.Info(description)

	writeJSONMessage(w, existing, http.StatusOK)
}

// modeReconcileOutcome tells what became of a deployment mode switch that did not
// fail.
type modeReconcileOutcome int

const (
	// modeReconcileDeferred: not connected or not tracked, applies on next connect.
	modeReconcileDeferred modeReconcileOutcome = iota
	// modeReconcileSuperseded: a newer save changed the mode again.
	modeReconcileSuperseded
	// modeReconcileUnchanged: MeshSync was already running in the new mode.
	modeReconcileUnchanged
	// modeReconcileDone: this switch brought MeshSync into the new mode.
	modeReconcileDone
)

// reconcileMeshsyncDeploymentMode drives the FSM's controller helper to tear
// down the previous MeshSync setup and (re)deploy it for newMode. Teardown
// never uninstalls the cluster-scoped Meshery Operator. It reads the live
// machine context, and skips reconciliation, returning modeReconcileDeferred
// instead of reporting completion, when the connection's FSM is not in the
// tracker (as after a server restart) or, via WithConnectedK8sContext, when the
// connection is disconnected. Safe to run in a detached goroutine.
//
// newMode has to be saved on the connection before the call. The configuration
// is read from the connection when the switch has its turn, so a save that landed
// after the mode was saved is included. If that newer save changed the mode as
// well, this switch does nothing and returns modeReconcileSuperseded. If MeshSync
// already runs in newMode by then, it is left alone and modeReconcileUnchanged is
// returned.
func (h *Handler) reconcileMeshsyncDeploymentMode(ctx context.Context, connectionID core.Uuid, newMode connections.MeshsyncDeploymentMode, token string, userID core.Uuid, provider models.Provider) (modeReconcileOutcome, error) {
	if h.SystemID == nil {
		return modeReconcileDeferred, ErrMeshsyncReconcile("system id is not configured")
	}
	mesheryInstanceID := *h.SystemID

	tracker := h.ConnectionToStateMachineInstanceTracker
	if tracker == nil {
		return modeReconcileDeferred, ErrMeshsyncReconcile("state machine instance tracker is nil")
	}
	machine, ok := tracker.Get(connectionID)
	if !ok || machine == nil {
		// Not tracked in this server session, for example right after a restart.
		// The mode is already saved, and ConnectAction deploys it once the
		// connection is picked up again, as for a disconnected connection.
		h.log.Debugf("controllers config: connection %s is not tracked yet; MeshSync deployment mode applies on next connect", connectionID)
		return modeReconcileDeferred, nil
	}
	machineCtx, err := kubernetes.GetMachineCtx(machine.GetContext(), nil)
	if err != nil {
		return modeReconcileDeferred, ErrMeshsyncReconcile(err.Error())
	}
	if machineCtx == nil || machineCtx.MesheryCtrlsHelper == nil {
		return modeReconcileDeferred, ErrMeshsyncReconcile(fmt.Sprintf("machine context or controllers helper is nil for connection %s", connectionID))
	}

	ctrlHelper := machineCtx.MesheryCtrlsHelper
	var connected, superseded, unchanged bool
	// Wait for an embedded restart that is in flight. It has already read the
	// mode, so it would otherwise apply the older settings after this switch.
	machineCtx.RunEmbeddedRestart(func() {
		if machineCtx.IsDisconnected() {
			return
		}
		saved, savedMode, readErr := h.savedControllersConfig(provider, token, connectionID, ctrlHelper)
		if readErr != nil {
			err = readErr
			return
		}
		if savedMode != newMode {
			superseded = true
			return
		}
		if applied, ok := ctrlHelper.AppliedMeshsyncDeploymentMode(); ok && applied == newMode && !ctrlHelper.EmbeddedMeshsyncStopped() {
			unchanged = true
			return
		}
		// A retry left from the previous mode must not write to the cluster anymore.
		// A switch that ends above leaves it running, MeshSync stays in that mode.
		machineCtx.StopControllersConfigRetry()
		connected, err = machineCtx.WithConnectedK8sContext(func(k8sCtx models.K8sContext) error {
			// Tear down the previous MeshSync setup and deploy it for the new mode.
			// Meshery Operator stays installed: it is cluster-scoped, and switching this
			// connection to embedded mode does not speak for the others using it.
			// The resolved configuration is stashed first: AddCtxControllerHandlers
			// constructs the operator controller handler with the Helm chart version
			// it resolves to (operator.version).
			reconcileCtx := models.WithLifecycleContext(ctx, machineCtx.LifecycleContext())
			ctrlHelper.ReconcileDeploymentMode(reconcileCtx, machineCtx.OperatorTracker, k8sCtx, saved, newMode, userID, mesheryInstanceID, provider)
			return nil
		})
	})
	if err != nil {
		return modeReconcileDeferred, ErrMeshsyncReconcile(err.Error())
	}
	if superseded {
		// The save that changed the mode again runs its own switch and reports it.
		h.log.Debugf("controllers config: skipped switching connection %s to %s MeshSync, a newer save changed the mode again", connectionID, newMode)
		return modeReconcileSuperseded, nil
	}
	if unchanged {
		h.log.Debugf("controllers config: connection %s already runs MeshSync in %s mode", connectionID, newMode)
		return modeReconcileUnchanged, nil
	}
	if !connected {
		h.log.Debugf("controllers config: skipped MeshSync deployment mode reconciliation for disconnected connection %s; configuration applies on next connect", connectionID)
		return modeReconcileDeferred, nil
	}

	return modeReconcileDone, nil
}

// embeddedMeshsyncStopped reports whether a connected cluster is set up for
// embedded MeshSync while no run of it is live.
func (h *Handler) embeddedMeshsyncStopped(connectionID core.Uuid) bool {
	tracker := h.ConnectionToStateMachineInstanceTracker
	if tracker == nil {
		return false
	}
	machine, tracked := tracker.Get(connectionID)
	if !tracked || machine == nil {
		return false
	}
	machineCtx, err := kubernetes.GetMachineCtx(machine.GetContext(), nil)
	if err != nil || machineCtx == nil || machineCtx.MesheryCtrlsHelper == nil || machineCtx.IsDisconnected() {
		return false
	}
	return machineCtx.MesheryCtrlsHelper.EmbeddedMeshsyncStopped()
}

// runningMeshsyncDeploymentMode returns the mode MeshSync was last set up in on a
// connected cluster. It differs from the saved mode while a switch is running and
// after one failed. ok is false when the connection is not connected or not set up
// yet: the saved mode applies on the next connect then.
func (h *Handler) runningMeshsyncDeploymentMode(connectionID core.Uuid) (mode connections.MeshsyncDeploymentMode, ok bool) {
	tracker := h.ConnectionToStateMachineInstanceTracker
	if tracker == nil {
		return connections.MeshsyncDeploymentModeUndefined, false
	}
	machine, tracked := tracker.Get(connectionID)
	if !tracked || machine == nil {
		return connections.MeshsyncDeploymentModeUndefined, false
	}
	machineCtx, err := kubernetes.GetMachineCtx(machine.GetContext(), nil)
	if err != nil || machineCtx == nil || machineCtx.MesheryCtrlsHelper == nil || machineCtx.IsDisconnected() {
		return connections.MeshsyncDeploymentModeUndefined, false
	}
	return machineCtx.MesheryCtrlsHelper.AppliedMeshsyncDeploymentMode()
}

// flushMeshSyncForContext flushes cached MeshSync resources for the given
// Kubernetes context's cluster. Returns ErrObtainDatabaseHandler when the
// provider has no persister, so the caller surfaces a clean error instead
// of panicking inside a gorm call against a nil DB handle.
func flushMeshSyncForContext(provider models.Provider, k8sCtx models.K8sContext) error {
	serverID := k8sCtx.KubernetesServerID
	if serverID == nil {
		return nil
	}
	persister := provider.GetGenericPersister()
	if persister == nil {
		return fmt.Errorf("k8s context %q (server %q): %w", k8sCtx.Name, k8sCtx.Server, ErrObtainDatabaseHandler())
	}
	if perr := models.FlushMeshSyncResourcesForCluster(persister, serverID.String()); perr != nil {
		return models.ErrFlushMeshSyncData(perr, k8sCtx.Name, k8sCtx.Server)
	}
	return nil
}
