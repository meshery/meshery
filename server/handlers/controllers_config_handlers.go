package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/meshery/meshery/server/machines"
	"github.com/meshery/meshery/server/machines/kubernetes"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshkit/models/events"
	mesherykube "github.com/meshery/meshkit/utils/kubernetes"
	"github.com/meshery/schemas/models/core"
	controllersconfig "github.com/meshery/schemas/models/v1alpha1/controllers_config"
)

// GetControllersDefaultConfig handles GET /api/system/controllers/config.
// Returns the server-wide default Meshery Operator / MeshSync / Broker
// configuration. Fields that have never been set are absent, meaning the
// built-in defaults apply.
func (h *Handler) GetControllersDefaultConfig(w http.ResponseWriter, _ *http.Request, _ *models.Preference, _ *models.User, _ models.Provider) {
	cfg, err := models.GetControllersConfigDefaults(h.dbHandler)
	if err != nil {
		h.log.Error(err)
		writeMeshkitError(w, err, http.StatusInternalServerError)
		return
	}
	if cfg == nil {
		cfg = &controllersconfig.MesheryControllersConfig{}
	}
	cfg.SchemaVersion = connections.ControllersConfigSchemaVersion

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(cfg); err != nil {
		h.log.Error(models.ErrMarshal(err, "controllers config defaults"))
	}
}

// UpdateControllersDefaultConfig handles PUT /api/system/controllers/config.
// Persists the server-wide defaults, then re-applies the effective
// configuration to every connected Kubernetes connection that inherits the
// changed fields. An empty document clears the stored defaults.
func (h *Handler) UpdateControllersDefaultConfig(w http.ResponseWriter, req *http.Request, _ *models.Preference, user *models.User, provider models.Provider) {
	userID := user.ID
	token, _ := req.Context().Value(models.TokenCtxKey).(string)

	cfg, ok := h.readControllersConfigPayload(w, req)
	if !ok {
		return
	}

	newEvent := func() *events.EventBuilder {
		return events.NewEvent().ActedUpon(userID).FromOwner(userID).FromSystem(*h.SystemID).WithCategory("connection").WithAction("update")
	}

	if err := models.SaveControllersConfigDefaults(h.dbHandler, cfg); err != nil {
		h.log.Error(err)
		event := newEvent().WithSeverity(events.Error).WithDescription("Failed to persist server-wide controllers configuration defaults.").WithMetadata(normalizeEventErrorMetadata(map[string]interface{}{"error": err})).Build()
		h.persistAndPublish(provider, token, userID, event)
		writeMeshkitError(w, err, http.StatusInternalServerError)
		return
	}

	event := newEvent().WithSeverity(events.Informational).WithDescription("Server-wide Meshery Operator, MeshSync, and Broker configuration defaults updated. Re-applying to connected clusters.").Build()
	h.persistAndPublish(provider, token, userID, event)

	// Re-apply the resolved configuration to every tracked Kubernetes
	// connection: per-connection overrides still win, so inheriting
	// connections pick up the new defaults and overriding connections are
	// unaffected for the overridden fields.
	go h.reapplyControllersConfigToTrackedConnections(token, userID, provider)

	stored, err := models.GetControllersConfigDefaults(h.dbHandler)
	if err != nil {
		h.log.Error(err)
		writeMeshkitError(w, err, http.StatusInternalServerError)
		return
	}
	if stored == nil {
		stored = &controllersconfig.MesheryControllersConfig{}
	}
	stored.SchemaVersion = connections.ControllersConfigSchemaVersion
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(stored); err != nil {
		h.log.Error(models.ErrMarshal(err, "controllers config defaults"))
	}
}

// GetConnectionControllersConfig handles
// GET /api/integrations/connections/{connectionId}/controllers/config.
// Returns the layered controllers configuration for the connection: the
// per-connection override, the server-wide default, and the resolved
// effective configuration.
func (h *Handler) GetConnectionControllersConfig(w http.ResponseWriter, req *http.Request, _ *models.Preference, _ *models.User, provider models.Provider) {
	token, _ := req.Context().Value(models.TokenCtxKey).(string)

	connection, ok := h.fetchKubernetesConnection(w, req, token, provider)
	if !ok {
		return
	}

	response, err := h.buildConnectionControllersConfig(connection)
	if err != nil {
		h.log.Error(err)
		writeMeshkitError(w, err, http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(response); err != nil {
		h.log.Error(models.ErrMarshal(err, "connection controllers config"))
	}
}

// UpdateConnectionControllersConfig handles
// PUT /api/integrations/connections/{connectionId}/controllers/config.
// Persists the override into the connection's metadata and applies the
// resolved effective configuration to that connection's cluster. Absent
// fields inherit the server-wide default; an empty document removes the
// override entirely.
func (h *Handler) UpdateConnectionControllersConfig(w http.ResponseWriter, req *http.Request, _ *models.Preference, user *models.User, provider models.Provider) {
	userID := user.ID
	token, _ := req.Context().Value(models.TokenCtxKey).(string)

	override, ok := h.readControllersConfigPayload(w, req)
	if !ok {
		return
	}

	connection, ok := h.fetchKubernetesConnection(w, req, token, provider)
	if !ok {
		return
	}
	connectionID := connection.ID

	newEvent := func() *events.EventBuilder {
		return events.NewEvent().ActedUpon(connectionID).FromOwner(userID).FromSystem(*h.SystemID).WithCategory("connection").WithAction("update")
	}

	metadata := connection.Metadata
	if metadata == nil {
		metadata = core.Map{}
	}
	previousMode := connections.MeshsyncDeploymentModeFromMetadata(metadata)
	if err := connections.SetControllersConfigToMetadata(metadata, override); err != nil {
		h.log.Error(err)
		writeMeshkitError(w, err, http.StatusBadRequest)
		return
	}
	// Refresh the materialized meshsync_deployment_mode cache so every consumer
	// that predates the layered document (state machine, header chips,
	// kubeconfig flows) keeps seeing the truth. The cache is recomputed from
	// the layered document on every update, not only when the override sets a
	// mode: returning the field to Inherit therefore replaces a stale
	// materialization with the inherited mode, and the mode-change machinery
	// below sees the correct desired mode. Resolution deliberately reads the
	// *pre-update* cache only as a compatibility floor, so it can never mask
	// the value the user just saved.
	serverDefaults, err := models.GetControllersConfigDefaults(h.dbHandler)
	if err != nil {
		h.log.Error(err)
		writeMeshkitError(w, err, http.StatusInternalServerError)
		return
	}
	mergedForMode, _ := connections.ResolveControllersConfig(override, serverDefaults)
	desiredMode := connections.ResolveDeploymentMode(mergedForMode, metadata, h.MeshsyncDefaultDeploymentMode)
	connections.MaterializeMeshsyncDeploymentMode(metadata, desiredMode.Mode)

	payload := &connections.ConnectionPayload{
		ID:           connection.ID,
		Kind:         connection.Kind,
		SubType:      connection.SubType,
		Type:         connection.ConnectionType,
		Name:         connection.Name,
		MetaData:     metadata,
		Status:       connection.Status,
		CredentialID: connection.CredentialID,
	}

	if _, err := provider.UpdateConnectionById(token, payload, connectionID.String()); err != nil {
		h.log.Error(err)
		event := newEvent().WithSeverity(events.Error).WithDescription("Failed to persist the connection's controllers configuration override.").WithMetadata(normalizeEventErrorMetadata(map[string]interface{}{"error": err})).Build()
		h.persistAndPublish(provider, token, userID, event)
		writeMeshkitError(w, err, http.StatusInternalServerError)
		return
	}

	// Persist the requested mode before reconciling it. Reconciliation may
	// take time and must never announce a mode change that was not saved. When an
	// earlier switch failed, the saved mode is already the requested one while
	// MeshSync still runs in the previous mode, so compare with that one too.
	if runningMode, running := h.runningMeshsyncDeploymentMode(connectionID); running && runningMode != desiredMode.Mode {
		previousMode = runningMode
	}
	if previousMode != desiredMode.Mode {
		outcome, reconcileErr := h.reconcileMeshsyncDeploymentMode(
			req.Context(), connectionID, desiredMode.Mode, token, userID, provider,
		)
		if reconcileErr != nil {
			h.log.Error(reconcileErr)
			event := newEvent().WithSeverity(events.Error).
				WithDescription("MeshSync deployment mode was saved, but reconciliation failed.").
				WithMetadata(normalizeEventErrorMetadata(map[string]interface{}{"error": reconcileErr, "connectionId": connectionID})).Build()
			h.persistAndPublish(provider, token, userID, event)
			writeMeshkitError(w, reconcileErr, http.StatusInternalServerError)
			return
		}
		switch outcome {
		case modeReconcileDone:
			event := newEvent().WithSeverity(events.Informational).
				WithDescription("MeshSync deployment mode changed and reconciled as part of the controllers configuration update.").
				WithMetadata(map[string]interface{}{
					"meshsyncDeploymentModeOld": previousMode,
					"meshsyncDeploymentModeNew": desiredMode.Mode,
					"connectionId":              connectionID,
				}).Build()
			h.persistAndPublish(provider, token, userID, event)
		case modeReconcileDeferred:
			h.log.Debugf("controllers config: persisted MeshSync deployment mode for connection %s, which is disconnected or not tracked yet; reconciliation deferred until next connect", connectionID)
		}
	}

	// Apply the resolved configuration to this connection's cluster (or
	// restart the embedded run so it picks the new knobs up).
	deferred := h.applyControllersConfigToConnection(req.Context(), connectionID, metadata, token, userID, provider, newEvent)
	if deferred {
		// The response only says that the settings were saved. Tell the user that
		// the cluster does not run with them yet.
		h.emitControllersConfigApplyEvent(newEvent, provider, token, userID, events.Informational,
			fmt.Sprintf("Controllers configuration saved for connection %s. It will be applied when Meshery Server next connects to the cluster.", connection.Name),
			map[string]interface{}{"connectionId": connectionID})
	}

	connection.Metadata = metadata
	response, err := h.buildConnectionControllersConfig(connection)
	if err != nil {
		h.log.Error(err)
		writeMeshkitError(w, err, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(response); err != nil {
		h.log.Error(models.ErrMarshal(err, "connection controllers config"))
	}
}

// readControllersConfigPayload decodes and validates a controllers
// configuration write payload. On failure it writes the HTTP error response
// and returns ok=false.
func (h *Handler) readControllersConfigPayload(w http.ResponseWriter, req *http.Request) (*controllersconfig.MesheryControllersConfig, bool) {
	body, ok := h.readConnectionPayload(w, req)
	if !ok {
		return nil, false
	}
	payload := &controllersconfig.MesheryControllersConfigPayload{}
	if err := json.Unmarshal(body, payload); err != nil {
		h.log.Error(models.ErrUnmarshal(err, "controllers config"))
		writeMeshkitError(w, models.ErrUnmarshal(err, "controllers config"), http.StatusBadRequest)
		return nil, false
	}
	cfg := &controllersconfig.MesheryControllersConfig{
		SchemaVersion: connections.ControllersConfigSchemaVersion,
		Operator:      payload.Operator,
		Meshsync:      payload.Meshsync,
		Broker:        payload.Broker,
	}
	if err := connections.ValidateControllersConfig(cfg); err != nil {
		h.log.Error(err)
		writeMeshkitError(w, err, http.StatusBadRequest)
		return nil, false
	}
	return cfg, true
}

// fetchKubernetesConnection resolves the {connectionId} path parameter into a
// Kubernetes connection. On failure it writes the HTTP error response and
// returns ok=false.
func (h *Handler) fetchKubernetesConnection(w http.ResponseWriter, req *http.Request, token string, provider models.Provider) (*connections.Connection, bool) {
	connection, status, err := fetchConnection(req, token, provider)
	if err != nil {
		h.log.Error(err)
		writeMeshkitError(w, err, status)
		return nil, false
	}
	if connection.Kind != "kubernetes" {
		err := connections.ErrControllersConfigInvalid("controllers configuration applies to Kubernetes connections only")
		h.log.Error(err)
		writeMeshkitError(w, err, http.StatusBadRequest)
		return nil, false
	}
	return connection, true
}

// buildConnectionControllersConfig assembles the layered view (override,
// server default, effective) for a connection.
//
// The effective document reports the deployment mode the connection actually
// runs, not just the one the two editable layers set: clients decide from it
// which settings can reach anything on this cluster (Meshery Operator manages
// MeshSync and Meshery Broker, so in embedded mode most of the document is
// inert), and that decision has to be made against the mode the apply path
// resolves.
func (h *Handler) buildConnectionControllersConfig(connection *connections.Connection) (*controllersconfig.ConnectionControllersConfig, error) {
	override, err := connections.ControllersConfigFromMetadata(connection.Metadata)
	if err != nil {
		return nil, err
	}
	serverDefaults, err := models.GetControllersConfigDefaults(h.dbHandler)
	if err != nil {
		return nil, err
	}
	_, effective, _ := connections.ResolveConnectionControllersConfig(
		override, serverDefaults, connection.Metadata, h.MeshsyncDefaultDeploymentMode,
	)
	return &controllersconfig.ConnectionControllersConfig{
		Override:  override,
		Default:   serverDefaults,
		Effective: *effective,
	}, nil
}

// applyControllersConfigToConnection propagates the resolved configuration
// for one connection: operator mode patches the cluster's custom resources
// and the MeshSync deployment overlay; embedded mode restarts the in-process
// MeshSync run so it picks up the new knobs. Failures are surfaced as events
// rather than failing the request: the override is already persisted and
// re-applies on the next connect.
//
// It returns true when nothing was applied because the connection is not tracked
// or is disconnected, so the settings wait for the next connect. It emits no event
// for that: whether to tell the user is up to the caller.
func (h *Handler) applyControllersConfigToConnection(
	ctx context.Context,
	connectionID core.Uuid,
	metadata core.Map,
	token string,
	userID core.Uuid,
	provider models.Provider,
	newEvent func() *events.EventBuilder,
) (deferred bool) {
	if h.ConnectionToStateMachineInstanceTracker == nil {
		return true
	}
	machine, ok := h.ConnectionToStateMachineInstanceTracker.Get(connectionID)
	if !ok || machine == nil {
		// Not currently tracked (never connected in this server session):
		// nothing to apply now; ConnectAction applies on connect.
		return true
	}
	machineCtx, err := kubernetes.GetMachineCtx(machine.GetContext(), nil)
	if err != nil || machineCtx == nil {
		h.log.Warnf("controllers config: no machine context for connection %s; configuration applies on next connect", connectionID)
		return true
	}
	ctrlHelper := machineCtx.MesheryCtrlsHelper
	if ctrlHelper == nil {
		return true
	}

	merged, _, err := ctrlHelper.ResolveControllersConfigForConnection(metadata)
	if err != nil {
		h.emitControllersConfigApplyEvent(newEvent, provider, token, userID, events.Error, "Failed to resolve the connection's controllers configuration.", map[string]interface{}{"error": err, "connectionId": connectionID})
		return false
	}

	// The layered document outranks the materialized meshsync_deployment_mode
	// cache, so a server-wide default change reaches connections that inherit
	// it (see connections.ResolveDeploymentMode).
	resolvedMode := connections.ResolveDeploymentMode(merged, metadata, h.MeshsyncDefaultDeploymentMode)

	switch resolvedMode.Mode {
	case connections.MeshsyncDeploymentModeEmbedded:
		var systemID core.Uuid
		if h.SystemID != nil {
			systemID = *h.SystemID
		}
		// Restart the in-process run so libmeshsync options (output
		// filters) and, when the target cluster carries a MeshSync CR, the
		// watch-list are re-read. Serialize the restart with disconnect so
		// a config reapply cannot attach a new handler after teardown.
		var (
			restarted, handlerRestarted, leftEmbedded bool
			notSetUp                                  bool
			readErr                                   error
		)
		machineCtx.RunEmbeddedRestart(func() {
			if machineCtx.IsDisconnected() {
				return
			}
			// metadata may be older than what is saved by now, so read the
			// connection again. Restarting with older settings would undo a newer
			// save that has already been applied.
			saved, savedMode, err := h.savedControllersConfig(provider, token, connectionID, ctrlHelper)
			if err != nil {
				readErr = err
				return
			}
			if savedMode != connections.MeshsyncDeploymentModeEmbedded {
				leftEmbedded = true
				return
			}
			restarted = restartEmbeddedMeshSyncIfConnected(machineCtx, func(k8sCtx models.K8sContext) {
				// The mode can change between the read and this lock.
				mode, applied := ctrlHelper.AppliedMeshsyncDeploymentMode()
				if !applied {
					// The first setup has not chosen a mode yet.
					notSetUp = true
					return
				}
				if mode != connections.MeshsyncDeploymentModeEmbedded {
					leftEmbedded = true
					return
				}
				restartCtx := models.WithLifecycleContext(ctx, machineCtx.LifecycleContext())
				handlerRestarted = ctrlHelper.RestartMeshSyncDataHandlers(restartCtx, k8sCtx, saved, userID, systemID, provider)
			})
		})
		if readErr != nil {
			h.emitControllersConfigApplyEvent(newEvent, provider, token, userID, events.Error, "Failed to read the saved controllers configuration. Embedded MeshSync keeps running with its current configuration.", map[string]interface{}{"error": readErr, "connectionId": connectionID})
			return false
		}
		if leftEmbedded {
			// The mode switch that is in progress reads the saved settings when it
			// has its turn, so it applies this save too.
			h.log.Debugf("controllers config: skipped embedded MeshSync restart for connection %s, which left embedded mode", connectionID)
			return false
		}
		if notSetUp {
			h.log.Debugf("controllers config: MeshSync is not set up yet for connection %s; configuration applies on next connect", connectionID)
			return true
		}
		if !restarted {
			h.log.Debugf("controllers config: skipped embedded MeshSync restart for disconnected connection %s; configuration applies on next connect", connectionID)
			return true
		}
		if !handlerRestarted {
			h.log.Debugf("controllers config: embedded MeshSync restart deferred or failed for connected connection %s; handler is not yet attached", connectionID)
			return false
		}
		h.emitControllersConfigApplyEvent(newEvent, provider, token, userID, events.Informational, "Controllers configuration applied: embedded MeshSync restarted with the updated configuration.", map[string]interface{}{"connectionId": connectionID})
	case connections.MeshsyncDeploymentModeOperator:
		// operator.version fixes the Helm chart version the operator is
		// deployed at, and the controller handler captures it at construction,
		// so a changed version has to be redeployed here rather than waiting
		// for the connection to reconnect. It runs in turn with the applies, so an
		// older one can't put the previous version back.
		failure := "Failed to apply the controllers configuration to the cluster."
		lifecycleCtx := machineCtx.LifecycleContext()
		prepare := func(merged *controllersconfig.MesheryControllersConfig) (*mesherykube.Client, error) {
			var (
				k8sCtx       models.K8sContext
				chartVersion string
				redeployed   bool
				verr         error
			)
			connected, _ := machineCtx.WithConnectedK8sContext(func(snap models.K8sContext) error {
				// A reconnect that landed during the read owns the cluster now.
				if lifecycleCtx.Err() != nil {
					return nil
				}
				k8sCtx = snap
				ctrlHelper.SetControllersConfig(merged)
				chartVersion, redeployed, verr = ctrlHelper.ReconcileOperatorChartVersion(snap, machineCtx.OperatorTracker)
				return nil
			})
			if !connected || lifecycleCtx.Err() != nil {
				// The apply is skipped, its lifecycle has ended.
				return nil, nil
			}
			if verr != nil {
				h.log.Error(verr)
				h.emitControllersConfigApplyEvent(newEvent, provider, token, userID, events.Error, "Failed to deploy Meshery Operator at the configured chart version.", map[string]interface{}{"error": verr, "connectionId": connectionID, "operatorChartVersion": chartVersion})
			} else if redeployed {
				h.emitControllersConfigApplyEvent(newEvent, provider, token, userID, events.Informational, fmt.Sprintf("Meshery Operator redeployed at chart version %q.", chartVersion), map[string]interface{}{"connectionId": connectionID, "operatorChartVersion": chartVersion})
			}
			kubeClient, err := k8sCtx.GenerateKubeHandler()
			if err != nil {
				failure = "Failed to reach the connection's cluster to apply the controllers configuration."
			}
			return kubeClient, err
		}
		// metadata may be older than what is saved by now, so the apply reads the
		// connection again when its turn comes.
		readSaved := kubernetes.SavedControllersConfig(provider, token, connectionID, ctrlHelper)
		result, err := machineCtx.ApplyControllersConfig(context.Background(), lifecycleCtx, prepare, readSaved, h.applyControllersConfigToCluster)
		if err != nil {
			h.emitControllersConfigApplyEvent(newEvent, provider, token, userID, events.Error, failure, map[string]interface{}{"error": err, "connectionId": connectionID, "result": result})
			return false
		}
		if result == nil {
			h.log.Debugf("controllers config: skipped operator controllers config apply for connection %s, which was disconnected or left operator mode", connectionID)
			return machineCtx.IsDisconnected()
		}
		// Cluster apply intentionally runs outside the lifecycle lock. Guard
		// success publication separately so a disconnect during the apply
		// cannot produce a misleading completion event.
		description := "Controllers configuration applied to the cluster."
		if result.Pending {
			description = "Controllers configuration saved. The remaining settings will be applied when Meshery Operator has finished deploying."
		}
		stillConnected, guardErr := machineCtx.WithConnectedK8sContext(func(_ models.K8sContext) error {
			h.emitControllersConfigApplyEvent(newEvent, provider, token, userID, events.Informational, description, map[string]interface{}{"connectionId": connectionID, "result": result})
			return nil
		})
		if guardErr != nil {
			h.log.Errorf("controllers config: failed to publish cluster apply success event for connection %s: %v", connectionID, guardErr)
			return false
		}
		if !stillConnected {
			h.log.Debugf("controllers config: cluster apply completed after disconnect for connection %s; configuration will be reconciled on next connect", connectionID)
		}
	}
	return false
}

// savedControllersConfig reads the connection again and returns the settings and
// the deployment mode that are saved on it now.
func (h *Handler) savedControllersConfig(
	provider models.Provider,
	token string,
	connectionID core.Uuid,
	ctrlHelper *models.MesheryControllersHelper,
) (*controllersconfig.MesheryControllersConfig, connections.MeshsyncDeploymentMode, error) {
	connection, _, err := provider.GetConnectionByID(token, connectionID)
	if err != nil {
		return nil, connections.MeshsyncDeploymentModeUndefined, err
	}
	if connection == nil {
		return nil, connections.MeshsyncDeploymentModeUndefined, fmt.Errorf("connection %s not found", connectionID)
	}
	merged, _, err := ctrlHelper.ResolveControllersConfigForConnection(connection.Metadata)
	if err != nil {
		return nil, connections.MeshsyncDeploymentModeUndefined, err
	}
	return merged, connections.ResolveDeploymentMode(merged, connection.Metadata, h.MeshsyncDefaultDeploymentMode).Mode, nil
}

// restartEmbeddedMeshSyncIfConnected prevents a config reapply from
// reattaching MeshSync after disconnect has started. The callback runs while
// MachineCtx holds its lifecycle lock and receives a consistent context
// snapshot.
func restartEmbeddedMeshSyncIfConnected(
	machineCtx *kubernetes.MachineCtx,
	restart func(models.K8sContext),
) bool {
	if machineCtx == nil || restart == nil {
		return false
	}
	connected, err := machineCtx.WithConnectedK8sContext(func(k8sCtx models.K8sContext) error {
		restart(k8sCtx)
		return nil
	})
	return connected && err == nil
}

// reapplyControllersConfigToTrackedConnections fans a server-wide defaults
// change out to every tracked Kubernetes connection.
func (h *Handler) reapplyControllersConfigToTrackedConnections(token string, userID core.Uuid, provider models.Provider) {
	if h.ConnectionToStateMachineInstanceTracker == nil {
		return
	}
	serverDefaults, err := models.GetControllersConfigDefaults(h.dbHandler)
	if err != nil {
		h.log.Error(err)
		return
	}
	h.ConnectionToStateMachineInstanceTracker.Range(func(connectionID core.Uuid, _ *machines.StateMachine) bool {
		connection, _, err := provider.GetConnectionByID(token, connectionID)
		if err != nil {
			h.log.Warnf("controllers config: skipping re-apply for connection %s: %v", connectionID, err)
			return true
		}
		if connection.Kind != "kubernetes" {
			return true
		}
		newEvent := func() *events.EventBuilder {
			return events.NewEvent().ActedUpon(connectionID).FromOwner(userID).FromSystem(*h.SystemID).WithCategory("connection").WithAction("update")
		}
		// A deployment-mode change is not just a document to re-apply: it
		// deploys the operator (or releases this connection's claim on it,
		// never uninstalling it) and re-attaches the MeshSync data pipeline. Reconcile it first so the subsequent apply targets the
		// cluster shape the new mode implies.
		h.reconcileInheritedDeploymentMode(connection, serverDefaults, token, userID, provider, newEvent)
		// No event for a deferred apply here, it would be one per disconnected
		// connection for a single change of the defaults.
		_ = h.applyControllersConfigToConnection(context.Background(), connectionID, connection.Metadata, token, userID, provider, newEvent)
		return true
	})
}

// reconcileInheritedDeploymentMode brings one connection into line with the
// server-wide defaults after they change. A connection that overrides the
// deployment mode is untouched (its override still wins); a connection that
// inherits follows the new default, which means persisting the refreshed
// materialization and actually tearing down and re-attaching the controller
// machinery. Without this, a server-wide mode change reached the document but
// never the cluster.
func (h *Handler) reconcileInheritedDeploymentMode(
	connection *connections.Connection,
	serverDefaults *controllersconfig.MesheryControllersConfig,
	token string,
	userID core.Uuid,
	provider models.Provider,
	newEvent func() *events.EventBuilder,
) {
	metadata := connection.Metadata
	if metadata == nil {
		metadata = core.Map{}
		connection.Metadata = metadata
	}

	override, err := connections.ControllersConfigFromMetadata(metadata)
	if err != nil {
		// An unreadable override is unknown intent, not absent intent. Treating
		// it as absent used to resolve the connection to the server-wide
		// default, find that it differed from the materialized mode, and
		// reconcile - tearing down and redeploying MeshSync into a mode the
		// user never chose, on the strength of corrupt data. Skip this
		// connection instead and leave it exactly as it is; the per-connection
		// GET surfaces the parse failure so it can be corrected deliberately.
		h.log.Error(err)
		h.emitControllersConfigApplyEvent(
			newEvent, provider, token, userID, events.Error,
			"Skipped reconciling this connection's MeshSync deployment mode: its stored controllers configuration could not be parsed.",
			map[string]interface{}{"error": err, "connectionId": connection.ID},
		)
		return
	}
	merged, _ := connections.ResolveControllersConfig(override, serverDefaults)
	desired := connections.ResolveDeploymentMode(merged, metadata, h.MeshsyncDefaultDeploymentMode)

	previous := connections.MeshsyncDeploymentModeFromMetadata(metadata)
	if previous != desired.Mode {
		connections.MaterializeMeshsyncDeploymentMode(metadata, desired.Mode)

		payload := &connections.ConnectionPayload{
			ID:           connection.ID,
			Kind:         connection.Kind,
			SubType:      connection.SubType,
			Type:         connection.ConnectionType,
			Name:         connection.Name,
			MetaData:     metadata,
			Status:       connection.Status,
			CredentialID: connection.CredentialID,
		}
		if _, err := provider.UpdateConnectionById(token, payload, connection.ID.String()); err != nil {
			h.log.Error(err)
			h.emitControllersConfigApplyEvent(newEvent, provider, token, userID, events.Error, "Failed to persist the MeshSync deployment mode inherited from the server-wide default.", map[string]interface{}{"error": err, "connectionId": connection.ID})
			return
		}
	}
	// An earlier switch can have failed after its mode was saved.
	if runningMode, running := h.runningMeshsyncDeploymentMode(connection.ID); running && runningMode != desired.Mode {
		previous = runningMode
	}
	if previous == desired.Mode {
		return
	}

	outcome, err := h.reconcileMeshsyncDeploymentMode(context.Background(), connection.ID, desired.Mode, token, userID, provider)
	if err != nil {
		h.log.Error(err)
		h.emitControllersConfigApplyEvent(newEvent, provider, token, userID, events.Error, "Failed to redeploy MeshSync for the deployment mode inherited from the server-wide default.", map[string]interface{}{"error": err, "connectionId": connection.ID})
		return
	}
	if outcome == modeReconcileSuperseded || outcome == modeReconcileUnchanged {
		return
	}
	if outcome == modeReconcileDeferred {
		h.log.Debugf("controllers config: persisted inherited MeshSync deployment mode for connection %s, which is disconnected or not tracked yet; reconciliation deferred until next connect", connection.ID)
		return
	}
	h.emitControllersConfigApplyEvent(newEvent, provider, token, userID, events.Informational, fmt.Sprintf("MeshSync deployment mode changed from '%s' to '%s' following the server-wide default.", previous, desired.Mode), map[string]interface{}{
		"meshsyncDeploymentModeOld": previous,
		"meshsyncDeploymentModeNew": desired.Mode,
		"connectionId":              connection.ID,
	})
}

// emitControllersConfigApplyEvent persists and broadcasts a controllers
// configuration apply event.
func (h *Handler) emitControllersConfigApplyEvent(
	newEvent func() *events.EventBuilder,
	provider models.Provider,
	token string,
	userID core.Uuid,
	severity events.EventSeverity,
	description string,
	metadata map[string]interface{},
) {
	event := newEvent().WithSeverity(severity).WithDescription(description).WithMetadata(normalizeEventErrorMetadata(metadata)).Build()
	h.persistAndPublish(provider, token, userID, event)
}

// normalizeEventErrorMetadata converts errors under the "error" key that fail
// to JSON-marshal or marshal to {} (such as errors.New or fmt.Errorf values
// without exported fields) to their message string. Errors that marshal
// without error to any other JSON value (such as MeshKit ErrorV2) are
// preserved unchanged. It mutates metadata in place.
func normalizeEventErrorMetadata(metadata map[string]interface{}) map[string]interface{} {
	if metadata == nil {
		return nil
	}
	errVal, ok := metadata["error"].(error)
	if !ok || errVal == nil {
		return metadata
	}
	if encoded, err := json.Marshal(errVal); err != nil || string(encoded) == "{}" {
		metadata["error"] = errVal.Error()
	}
	return metadata
}
