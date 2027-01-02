package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"time"

	"github.com/gofrs/uuid"
	mhelpers "github.com/meshery/meshery/server/machines/helpers"
	"github.com/meshery/meshery/server/machines/kubernetes"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshkit/models/controllers"
	"github.com/meshery/meshkit/utils"
	system "github.com/meshery/schemas/models/v1beta1/system"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// Controller-status SSE + REST handlers.
//
// These replace the former GraphQL surface for controller status:
//   - subscribeMesheryControllersStatus  -> SubscribeMesheryControllersStatusHandler (SSE)
//   - getOperatorStatus                  -> OperatorStatusHandler   (REST)
//   - getMeshsyncStatus                  -> MeshsyncStatusHandler   (REST)
//   - getNatsStatus                      -> BrokerStatusHandler     (REST)
//
// The data source is unchanged: controller status is read on-demand from the
// meshkit controller handlers reached through the per-connection FSM
// (ConnectionToStateMachineInstanceTracker -> kubernetes.MachineCtx ->
// MesheryCtrlsHelper). Missing / not-yet-ready instances degrade to an
// "unknown" status, matching the old resolver behavior.
//
// Wire payloads use canonical camelCase JSON tags (connectionId, not
// connectionID) per the identifier naming guide. The status/controller string
// values are reproduced here to match exactly what the old GraphQL enums put on
// the wire, so the frontend contract is unchanged.

const (
	// controllersStatusKeepAliveInterval bounds how long the SSE connection can
	// sit idle before we write a comment line, so the browser and any proxy in
	// front of Meshery notice a dead peer and don't time the stream out.
	controllersStatusKeepAliveInterval = 15 * time.Second
	// controllersStatusPollInterval is how often the server re-reads controller
	// status behind the single SSE connection. Polling is intentional for this
	// phase; a future phase replaces it with an event-driven source (see the
	// connections-sse migration plan).
	controllersStatusPollInterval = 5 * time.Second
	// controllersStatusWriteTimeout caps how long a single frame write may block
	// on the socket, so a client that stops reading can't wedge this goroutine.
	controllersStatusWriteTimeout = 30 * time.Second
)

// The SSE snapshot element / operator REST response (system.ControllerStatus)
// and the MeshSync / Broker one-shot payload (system.ControllerInfo) are the
// schemas-generated types; the wire contract lives in
// meshery/schemas (v1beta1/system).

// controllersStatusUnknown is the status emitted when a connection has no
// ready FSM instance or its context can't be read. The published "UNKOWN"
// spelling is load-bearing (see the schemas ControllerStatusValue docs).
const controllersStatusUnknown = system.UNKOWN

// internalControllerName reproduces model.GetInternalController: the wire name
// for a controller enum.
func internalControllerName(c models.MesheryController) system.ControllerStatusController {
	switch c {
	case models.MesheryBroker:
		return system.ControllerStatusControllerBROKER
	case models.MesheryOperator:
		return system.ControllerStatusControllerOPERATOR
	case models.Meshsync:
		return system.ControllerStatusControllerMESHSYNC
	}
	return ""
}

// internalControllerStatus reproduces model.GetInternalControllerStatus: the
// wire status value for a meshkit controller status.
func internalControllerStatus(status controllers.MesheryControllerStatus) system.ControllerStatusValue {
	switch status {
	case controllers.Deployed:
		return system.DEPLOYED
	case controllers.NotDeployed:
		return system.NOTDEPLOYED
	case controllers.Deploying:
		return system.DEPLOYING
	case controllers.Unknown:
		return controllersStatusUnknown
	case controllers.Undeployed:
		return system.UNDEPLOYED
	case controllers.Enabled:
		return system.ENABLED
	case controllers.Running:
		return system.RUNNING
	case controllers.Connected:
		return system.CONNECTED
	}
	return ""
}

// machineCtxForConnection resolves the kubernetes FSM machine context for a
// connection. Returns (nil, false) when the connection has no ready instance.
func (h *Handler) machineCtxForConnection(connectionID string) (*kubernetes.MachineCtx, bool) {
	connUUID := uuid.FromStringOrNil(connectionID)
	if connUUID == uuid.Nil || h.ConnectionToStateMachineInstanceTracker == nil {
		return nil, false
	}
	inst, ok := h.ConnectionToStateMachineInstanceTracker.Get(connUUID)
	if !ok {
		return nil, false
	}
	// An unassigned Context is an expected "not ready" state, not an error: a
	// non-kubernetes connection carries no MachineCtx, and a kubernetes one whose
	// cluster was unreachable when its machine was created never got its context
	// assigned. Type-casting that nil on every controller-status poll (the ~5s SSE
	// loop) would otherwise spam the log with meshkit-11180 ("nil interface cannot
	// be type casted"). Treat it as not-ready and let the caller degrade to an
	// unknown status; only a genuinely wrong Context type below is a real error
	// worth logging. The Debug line keeps a breadcrumb for an operator debugging a
	// connection stuck at UNKNOWN, without reintroducing Error-severity spam.
	if !mhelpers.HasMachineContext(inst) {
		h.log.Debug(fmt.Sprintf("machine instance for connection %s has no context assigned, treating as not-ready", connectionID))
		return nil, false
	}
	machinectx, err := utils.Cast[*kubernetes.MachineCtx](inst.GetContext())
	if err != nil || machinectx.MesheryCtrlsHelper == nil {
		if err != nil {
			h.log.Error(err)
		}
		return nil, false
	}
	return machinectx, true
}

// controllerHandlersForConnection resolves the per-controller meshkit handlers
// for a connection through its FSM instance. Returns (nil, false) when the
// connection has no ready instance — callers degrade to an unknown status.
func (h *Handler) controllerHandlersForConnection(connectionID string) (map[models.MesheryController]controllers.IMesheryController, bool) {
	machinectx, ok := h.machineCtxForConnection(connectionID)
	if !ok {
		return nil, false
	}
	return machinectx.MesheryCtrlsHelper.GetControllerHandlersForEachContext(), true
}

// mesheryHoldsLiveBrokerConnection reports whether Meshery currently holds a
// live broker connection (via the MeshSync data handler) for this connection —
// i.e. it is actually receiving MeshSync data. This is the authoritative
// "connected" signal for the MeshSync/broker controllers, as opposed to
// meshkit's status which re-probes the broker's monitoring endpoint from Meshery
// and false-negatives when that endpoint isn't reachable even though the data
// path is up (Docker Desktop, cluster-internal broker, etc.).
func (h *Handler) mesheryHoldsLiveBrokerConnection(machinectx *kubernetes.MachineCtx) bool {
	if machinectx == nil || machinectx.MesheryCtrlsHelper == nil {
		return false
	}
	dataHandler := machinectx.MesheryCtrlsHelper.GetMeshSyncDataHandlersForEachContext()
	return dataHandler != nil && dataHandler.IsConnected()
}

// deriveControllerStatus upgrades a MeshSync/broker controller's status to
// CONNECTED when Meshery holds a live broker connection. We only upgrade a
// controller that is already present (running/deployed/enabled) — a
// not-deployed controller is never reported as connected — and the operator's
// status is left untouched (it is unrelated to broker connectivity).
func deriveControllerStatus(controller models.MesheryController, status system.ControllerStatusValue, brokerConnected bool) system.ControllerStatusValue {
	if !brokerConnected {
		return status
	}
	if controller != models.Meshsync && controller != models.MesheryBroker {
		return status
	}
	switch status {
	case system.RUNNING, system.DEPLOYED, system.ENABLED:
		return system.CONNECTED
	}
	return status
}

// collectControllersStatus builds the full status list for the requested
// connections. The result is sorted (connectionId, controller) so callers can
// compare successive snapshots byte-for-byte to detect changes.
//
// A connection with a ready FSM context reports exactly one row per controller
// in models.MesheryControllers - never a partial list. The rows are built from
// that set rather than from the handler map, which is missing entries precisely
// when something went wrong: AddCtxControllerHandlers attaches no handlers at
// all when the kubeconfig is unreadable or the Kubernetes client cannot be
// built. (An unresolvable chart version is not one of those cases - the
// operator handler is still attached and still observes, only installation is
// withheld.) Since the client replaces its controller state with each snapshot
// wholesale, dropping a row makes that controller's card vanish from the UI at
// exactly the moment it has something to report.
//
// A row with no handler behind it carries controllersStatusUnknown - Meshery
// made no observation of the cluster, so any other value would assert something
// it did not check - and no version. Why the handler is missing has its own
// home: the connection diagnostics, including operator_deploy_failed, which is
// fed from GetOperatorError.
func (h *Handler) collectControllersStatus(connectionIDs []string) []system.ControllerStatus {
	items := make([]system.ControllerStatus, 0)
	for _, connectionID := range connectionIDs {
		machinectx, ok := h.machineCtxForConnection(connectionID)
		if !ok {
			continue
		}
		ctrlHandlers := machinectx.MesheryCtrlsHelper.GetControllerHandlersForEachContext()
		brokerConnected := h.mesheryHoldsLiveBrokerConnection(machinectx)
		for _, controller := range models.MesheryControllers {
			item := system.ControllerStatus{
				// machineCtxForConnection only resolves valid UUIDs, so the parse
				// cannot yield the zero UUID here.
				ConnectionId: uuid.FromStringOrNil(connectionID),
				Controller:   internalControllerName(controller),
				Status:       controllersStatusUnknown,
			}
			if ctrlHandler := ctrlHandlers[controller]; ctrlHandler != nil {
				version, err := ctrlHandler.GetVersion()
				if err != nil {
					h.log.Debugf("controllers status: version for %s on %s: %v", internalControllerName(controller), connectionID, err)
				}
				item.Status = deriveControllerStatus(controller, internalControllerStatus(ctrlHandler.GetStatus()), brokerConnected)
				item.Version = version
			}
			items = append(items, item)
		}
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].ConnectionId != items[j].ConnectionId {
			return items[i].ConnectionId.String() < items[j].ConnectionId.String()
		}
		return items[i].Controller < items[j].Controller
	})
	return items
}

// SubscribeMesheryControllersStatusHandler streams controller status (operator,
// MeshSync, broker) for the requested connections over Server-Sent Events. It
// replaces the subscribeMesheryControllersStatus GraphQL subscription.
//
// Connections are passed as repeatable camelCase query params:
// ?connectionIds=<id>&connectionIds=<id>. The handler emits the full status
// snapshot once immediately, then re-polls every controllersStatusPollInterval
// and re-emits the full snapshot only when it changed. Sending the full list
// (not per-controller deltas) keeps the client idempotent — it just replaces
// its controller state — removing the fragile client-side merge the old Relay
// path needed.
//
// Each frame is the JSON array framed as an unnamed SSE event
// (data: <json>\n\n) so the browser's EventSource.onmessage receives it. The
// subscription lives for the duration of the request.
func (h *Handler) SubscribeMesheryControllersStatusHandler(w http.ResponseWriter, req *http.Request, _ *models.Preference, user *models.User, _ models.Provider) {
	if user == nil {
		writeJSONError(w, "user unauthorized", http.StatusUnauthorized)
		return
	}

	flusher, ok := w.(http.Flusher)
	if !ok {
		writeJSONError(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}

	connectionIDs := req.URL.Query()["connectionIds"]

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	// X-Accel-Buffering disables buffering at any nginx hop in front of Meshery
	// so events reach the browser immediately.
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	responseController := http.NewResponseController(w)

	writeFrame := func(payload []byte) bool {
		_ = responseController.SetWriteDeadline(time.Now().Add(controllersStatusWriteTimeout))
		if _, err := fmt.Fprintf(w, "data: %s\n\n", payload); err != nil {
			return false
		}
		flusher.Flush()
		return true
	}

	// Initial snapshot so the UI renders current state without waiting a tick.
	last, err := json.Marshal(h.collectControllersStatus(connectionIDs))
	if err != nil {
		h.log.Error(models.ErrMarshal(err, "controllers status"))
		return
	}
	if !writeFrame(last) {
		return
	}

	poll := time.NewTicker(controllersStatusPollInterval)
	defer poll.Stop()
	keepAlive := time.NewTicker(controllersStatusKeepAliveInterval)
	defer keepAlive.Stop()

	ctx := req.Context()
	for {
		select {
		case <-ctx.Done():
			return
		case <-poll.C:
			payload, err := json.Marshal(h.collectControllersStatus(connectionIDs))
			if err != nil {
				h.log.Error(models.ErrMarshal(err, "controllers status"))
				continue
			}
			// Snapshots are sorted, so equal state marshals to equal bytes —
			// suppress no-op frames.
			if string(payload) == string(last) {
				continue
			}
			if !writeFrame(payload) {
				return
			}
			last = payload
		case <-keepAlive.C:
			_ = responseController.SetWriteDeadline(time.Now().Add(controllersStatusWriteTimeout))
			if _, err := fmt.Fprint(w, ": keepalive\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

// requireQueryConnectionID extracts and validates the connectionId query parameter.
// It returns (parsedUUID, true) on success. When the parameter is missing,
// malformed, or the zero UUID, it writes a 400 Bad Request response with
// models.ErrInvalidUUID, safely logs the failure, and returns (uuid.Nil, false).
func (h *Handler) requireQueryConnectionID(w http.ResponseWriter, req *http.Request) (uuid.UUID, bool) {
	connectionID := req.URL.Query().Get("connectionId")
	if connectionID == "" {
		err := models.ErrInvalidUUID(fmt.Errorf("missing query parameter %q", "connectionId"))
		if h != nil && h.log != nil {
			h.log.Error(err)
		}
		writeMeshkitError(w, err, http.StatusBadRequest)
		return uuid.Nil, false
	}
	connectionUUID, err := uuid.FromString(connectionID)
	if err != nil || connectionUUID == uuid.Nil {
		if err == nil {
			err = errors.New("zero UUID is not a valid connection id")
		}
		invalidUUIDErr := models.ErrInvalidUUID(err)
		if h != nil && h.log != nil {
			h.log.Error(invalidUUIDErr)
		}
		writeMeshkitError(w, invalidUUIDErr, http.StatusBadRequest)
		return uuid.Nil, false
	}
	return connectionUUID, true
}

// OperatorStatusHandler returns the operator's current status for a connection.
// Replaces the getOperatorStatus GraphQL query.
// GET /api/system/controllers/operator/status?connectionId=<id>
func (h *Handler) OperatorStatusHandler(w http.ResponseWriter, req *http.Request, _ *models.Preference, _ *models.User, _ models.Provider) {
	connectionUUID, ok := h.requireQueryConnectionID(w, req)
	if !ok {
		return
	}
	connectionID := connectionUUID.String()
	item := system.ControllerStatus{
		ConnectionId: connectionUUID,
		Controller:   internalControllerName(models.MesheryOperator),
		Status:       controllersStatusUnknown,
	}
	if ctrlHandlers, ok := h.controllerHandlersForConnection(connectionID); ok {
		if operator, ok := ctrlHandlers[models.MesheryOperator]; ok {
			item.Status = internalControllerStatus(operator.GetStatus())
			item.Version, _ = operator.GetVersion()
		}
	}
	writeJSONMessage(w, item, http.StatusOK)
}

// MeshsyncStatusHandler returns MeshSync's current status for a connection.
// Replaces the getMeshsyncStatus GraphQL query.
// GET /api/system/controllers/meshsync/status?connectionId=<id>
func (h *Handler) MeshsyncStatusHandler(w http.ResponseWriter, req *http.Request, _ *models.Preference, _ *models.User, _ models.Provider) {
	connectionUUID, ok := h.requireQueryConnectionID(w, req)
	if !ok {
		return
	}
	connectionID := connectionUUID.String()
	info := system.ControllerInfo{
		ConnectionId: connectionUUID,
		Name:         "MeshSync",
		Status:       string(controllersStatusUnknown),
	}
	if machinectx, ok := h.machineCtxForConnection(connectionID); ok {
		ctrlHandlers := machinectx.MesheryCtrlsHelper.GetControllerHandlersForEachContext()
		info = h.meshsyncInfo(ctrlHandlers[models.Meshsync], ctrlHandlers[models.MesheryBroker], h.mesheryHoldsLiveBrokerConnection(machinectx))
		info.ConnectionId = connectionUUID
	}
	writeJSONMessage(w, info, http.StatusOK)
}

// BrokerStatusHandler returns the Meshery Broker (NATS) status for a connection.
// Replaces the getNatsStatus GraphQL query.
// GET /api/system/controllers/broker/status?connectionId=<id>
func (h *Handler) BrokerStatusHandler(w http.ResponseWriter, req *http.Request, _ *models.Preference, _ *models.User, _ models.Provider) {
	connectionUUID, ok := h.requireQueryConnectionID(w, req)
	if !ok {
		return
	}
	connectionID := connectionUUID.String()
	info := system.ControllerInfo{
		ConnectionId: connectionUUID,
		Name:         "MesheryBroker",
		Status:       string(controllersStatusUnknown),
	}
	if machinectx, ok := h.machineCtxForConnection(connectionID); ok {
		ctrlHandlers := machinectx.MesheryCtrlsHelper.GetControllerHandlersForEachContext()
		info = h.brokerInfo(ctrlHandlers[models.MesheryBroker], h.mesheryHoldsLiveBrokerConnection(machinectx))
		info.ConnectionId = connectionUUID
		info.Connections = h.brokerConnectionSummary(req.Context(), machinectx)
	}
	writeJSONMessage(w, info, http.StatusOK)
}

var brokerGVR = schema.GroupVersionResource{
	Group:    "meshery.io",
	Version:  "v1alpha1",
	Resource: "brokers",
}

// brokerConnectionSummary reads status.connections from the meshery-broker CR
// when available. Meshery Server always deploys the managed Broker CR as
// "meshery-broker" in namespace "meshery" (matching models.controllersNamespace
// and models.brokerCRName). Returns nil when the client is unavailable, the CR
// is absent, or the deployed operator does not populate status.connections.
func (h *Handler) brokerConnectionSummary(ctx context.Context, machinectx *kubernetes.MachineCtx) *system.BrokerConnectionSummary {
	k8sClient := machinectx.Clientset()
	if k8sClient == nil || k8sClient.DynamicKubeClient == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	callCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	brokerCR, err := k8sClient.DynamicKubeClient.
		Resource(brokerGVR).
		Namespace("meshery").
		Get(callCtx, "meshery-broker", metav1.GetOptions{})
	if err != nil || brokerCR == nil {
		return nil
	}
	return parseBrokerConnectionSummary(brokerCR.Object)
}

func parseBrokerConnectionSummary(obj map[string]interface{}) *system.BrokerConnectionSummary {
	connMap, found, err := unstructured.NestedMap(obj, "status", "connections")
	if err != nil || !found || len(connMap) == 0 {
		return nil
	}

	totalClients, _, _ := unstructured.NestedInt64(connMap, "totalClients")
	reachableReplicas, _, _ := unstructured.NestedInt64(connMap, "reachableReplicas")
	desiredReplicas, _, _ := unstructured.NestedInt64(connMap, "desiredReplicas")

	summary := &system.BrokerConnectionSummary{
		TotalClients:      int32(totalClients),
		ReachableReplicas: int32(reachableReplicas),
		DesiredReplicas:   int32(desiredReplicas),
	}
	if partial, hasPartial, err := unstructured.NestedBool(connMap, "partial"); err == nil && hasPartial {
		p := partial
		summary.Partial = &p
	} else {
		derived := summary.ReachableReplicas < summary.DesiredReplicas
		summary.Partial = &derived
	}
	return summary
}

// isBrokerReachableStatus reports whether a meshkit status string means the
// controller is present (deployed/running) — the states we upgrade to Connected
// when Meshery already holds a live broker connection.
func isBrokerReachableStatus(status string) bool {
	return status == controllers.Running.String() ||
		status == controllers.Deployed.String() ||
		status == controllers.Enabled.String()
}

// composeConnectedBrokerStatus builds the "Connected <endpoint>" status string,
// appending the broker's public endpoint when it can be resolved.
func composeConnectedBrokerStatus(broker controllers.IMesheryController) string {
	status := controllers.Connected.String()
	if broker != nil {
		if endpoint, err := broker.GetPublicEndpoint(); err == nil && endpoint != "" {
			status = fmt.Sprintf("%s %s", status, endpoint)
		}
	}
	return status
}

// brokerInfo reproduces model.GetBrokerInfo without the gqlgen model dependency
// (handlers cannot import internal/graphql/model — it imports handlers).
// brokerConnected upgrades a present-but-unverified broker to Connected when
// Meshery already holds a live broker connection.
func (h *Handler) brokerInfo(broker controllers.IMesheryController, brokerConnected bool) system.ControllerInfo {
	if broker == nil {
		return system.ControllerInfo{Status: string(controllersStatusUnknown)}
	}
	status := broker.GetStatus().String()
	if status == controllers.Connected.String() {
		endpoint, _ := broker.GetPublicEndpoint()
		status = fmt.Sprintf("%s %s", status, endpoint)
	} else if brokerConnected && isBrokerReachableStatus(status) {
		status = composeConnectedBrokerStatus(broker)
	}
	version, _ := broker.GetVersion()
	return system.ControllerInfo{
		Name:    broker.GetName(),
		Status:  status,
		Version: version,
	}
}

// meshsyncInfo reproduces model.GetMeshSyncInfo without the gqlgen model
// dependency. brokerConnected upgrades a present-but-unverified MeshSync to
// Connected when Meshery already holds a live broker connection.
func (h *Handler) meshsyncInfo(meshsync, broker controllers.IMesheryController, brokerConnected bool) system.ControllerInfo {
	if meshsync == nil {
		return system.ControllerInfo{Status: string(controllersStatusUnknown)}
	}
	status := meshsync.GetStatus().String()
	if broker == nil {
		status = controllers.Unknown.String()
	} else if status == controllers.Connected.String() {
		endpoint, err := broker.GetPublicEndpoint()
		if err != nil {
			h.log.Warn(err)
		} else if endpoint == "" {
			h.log.Warnf("broker public endpoint is empty while composing meshsync status")
		} else {
			status = fmt.Sprintf("%s %s", status, endpoint)
		}
	} else if brokerConnected && isBrokerReachableStatus(status) {
		status = composeConnectedBrokerStatus(broker)
	}
	version, _ := meshsync.GetVersion()
	return system.ControllerInfo{
		Name:    meshsync.GetName(),
		Status:  status,
		Version: version,
	}
}

// ---- Controller diagnostics ----
//
// The diagnostics API turns the raw controller statuses (and Meshery's live
// broker connection) into human-actionable problems with remediation steps, so
// the connection detail view can render a "Diagnostics" section. The wording is
// shared with the connect-time events (models.BrokerUnreachable*), so the same
// guidance appears whether the user reads the notification or the detail view.

// diagnosticControllerPtr maps a Meshery controller to the schemas enum pointer,
// or nil when it doesn't map.
func diagnosticControllerPtr(c models.MesheryController) *system.ControllerDiagnosticController {
	var v system.ControllerDiagnosticController
	switch c {
	case models.MesheryBroker:
		v = system.ControllerDiagnosticControllerBROKER
	case models.Meshsync:
		v = system.ControllerDiagnosticControllerMESHSYNC
	case models.MesheryOperator:
		v = system.ControllerDiagnosticControllerOPERATOR
	default:
		return nil
	}
	return &v
}

func strPtr(s string) *string { return &s }

// computeConnectionDiagnostics derives the diagnostics list for a connection
// from its controller statuses and Meshery's live broker connection. Healthy is
// true when no warning/error diagnostic was raised.
func (h *Handler) computeConnectionDiagnostics(connectionID string) system.ConnectionDiagnostics {
	result := system.ConnectionDiagnostics{
		ConnectionId: uuid.FromStringOrNil(connectionID),
		Healthy:      true,
		Diagnostics:  []system.ControllerDiagnostic{},
	}

	add := func(d system.ControllerDiagnostic) {
		if d.Severity == system.Warning || d.Severity == system.Error {
			result.Healthy = false
		}
		result.Diagnostics = append(result.Diagnostics, d)
	}

	machinectx, ok := h.machineCtxForConnection(connectionID)
	if !ok {
		add(system.ControllerDiagnostic{
			Severity:    system.Info,
			Code:        "connection_inactive",
			Summary:     "Connection is not active",
			Description: strPtr("Meshery has no active session for this connection yet, so its controller status can't be read. Connect the cluster to begin monitoring the operator, MeshSync, and broker."),
		})
		return result
	}

	// Embedded MeshSync runs in-process and does not use the in-cluster operator
	// or broker, so those being undeployed is expected — no diagnostics apply.
	if machinectx.MesheryCtrlsHelper.GetMeshsyncDeploymentMode() == connections.MeshsyncDeploymentModeEmbedded {
		return result
	}

	ctrlHandlers := machinectx.MesheryCtrlsHelper.GetControllerHandlersForEachContext()
	brokerConnected := h.mesheryHoldsLiveBrokerConnection(machinectx)

	// Surface *why* operator setup failed (kubeconfig unreadable, Kubernetes
	// client creation, or a failed Deploy) — not merely that the operator is
	// absent. When client creation fails the controller handlers map is empty, so
	// the status-based checks below are skipped entirely; this error-level
	// diagnostic is what tells the user what actually went wrong. Mirrors the
	// broker diagnostics: an actionable Error carrying the underlying cause and
	// remediation.
	if opErr := machinectx.MesheryCtrlsHelper.GetOperatorError(); opErr != nil {
		add(system.ControllerDiagnostic{
			Severity:    system.Error,
			Controller:  diagnosticControllerPtr(models.MesheryOperator),
			Code:        "operator_deploy_failed",
			Summary:     "Meshery Operator deployment failed",
			Description: strPtr(fmt.Sprintf("Meshery could not deploy the Meshery Operator for this connection, so MeshSync and the Meshery Broker are unavailable. Underlying cause: %s", opErr.Error())),
			Remediation: &[]string{
				"Verify Meshery can read the kubeconfig for this cluster — it needs read permission on the kubeconfig file.",
				"Ensure Meshery has permission to create resources in the 'meshery' namespace.",
				"Re-connect the cluster to retry operator deployment.",
			},
		})
	}

	// Operator must be deployed for operator-mode MeshSync/broker to exist.
	if operator := ctrlHandlers[models.MesheryOperator]; operator != nil {
		switch internalControllerStatus(operator.GetStatus()) {
		case "NOTDEPLOYED", "UNDEPLOYED":
			add(system.ControllerDiagnostic{
				Severity:    system.Warning,
				Controller:  diagnosticControllerPtr(models.MesheryOperator),
				Code:        "operator_not_deployed",
				Summary:     "Meshery Operator is not deployed",
				Description: strPtr("The Meshery Operator manages MeshSync and the Meshery Broker inside the cluster. Without it, Meshery cannot collect cluster state for this connection."),
				Remediation: &[]string{
					"Deploy the operator by re-connecting the cluster, or switch MeshSync to operator mode from the connection's actions.",
					"Ensure Meshery has permission to create resources in the 'meshery' namespace.",
				},
			})
		}
	}

	// Broker present but Meshery holds no live connection => unreachable. This is
	// also why MeshSync would show "running but not connected".
	if broker := ctrlHandlers[models.MesheryBroker]; broker != nil {
		if !brokerConnected && isBrokerReachableStatus(broker.GetStatus().String()) {
			rem := append([]string(nil), models.BrokerUnreachableRemediation...)
			d := system.ControllerDiagnostic{
				Severity:    system.Warning,
				Controller:  diagnosticControllerPtr(models.MesheryBroker),
				Code:        "broker_unreachable",
				Summary:     "Meshery Broker unreachable",
				Description: strPtr(models.BrokerUnreachableLongDescription),
				Remediation: &rem,
			}
			if endpoint, err := broker.GetPublicEndpoint(); err == nil && endpoint != "" {
				d.Endpoint = strPtr(endpoint)
			}
			add(d)
		}

		// Informational: surface HOW Meshery reaches the broker (managed
		// port-forward vs in-cluster ClusterIP vs a direct endpoint) so the
		// networking is visible in the UI.
		if net, ok := h.brokerNetworkingDiagnostic(machinectx, broker); ok {
			add(net)
		}
	}

	return result
}

// brokerNetworkingDiagnostic describes the transport Meshery uses to reach the
// broker. It returns ok=false when the broker isn't deployed yet (nothing to
// describe).
func (h *Handler) brokerNetworkingDiagnostic(
	machinectx *kubernetes.MachineCtx,
	broker controllers.IMesheryController,
) (system.ControllerDiagnostic, bool) {
	// Only describe networking for a broker that is actually present.
	if !isBrokerReachableStatus(broker.GetStatus().String()) &&
		broker.GetStatus() != controllers.Connected {
		return system.ControllerDiagnostic{}, false
	}

	managedAddr := machinectx.MesheryCtrlsHelper.GetBrokerPortForwardAddr()
	endpoint, _ := broker.GetPublicEndpoint()
	// Running in *a* cluster is not the question: only Meshery running in this
	// connection's own cluster reaches the broker's ClusterIP directly.
	sameCluster := machinectx.MesheryCtrlsHelper.TargetsHostCluster(machinectx.K8sContext)

	var transport, description, ep string
	switch {
	case managedAddr != "":
		transport = "Managed port-forward"
		ep = managedAddr
		description = fmt.Sprintf(
			"Meshery reaches the Meshery Broker (NATS) through a managed port-forward at %s, tunneled to the in-cluster NATS pod through the Kubernetes API server. This is automatic whenever Meshery runs outside this connection's cluster (on a host, in Docker, or in a different cluster); set MESHERY_MANAGED_BROKER_PORTFORWARD=false on the server to disable it. The transport follows the connection's MeshSync mode - operator mode uses the in-cluster broker; embedded mode uses none.",
			managedAddr,
		)
	case sameCluster:
		transport = "In-cluster (ClusterIP)"
		ep = endpoint
		description = "Meshery runs inside this connection's cluster and reaches the Meshery Broker (NATS) directly at its cluster-internal (ClusterIP) address."
	default:
		transport = "Direct endpoint"
		ep = endpoint
		description = "Meshery reaches the Meshery Broker (NATS) at the resolved endpoint (e.g. a NodePort/LoadBalancer or a manual port-forward)."
	}

	d := system.ControllerDiagnostic{
		Severity:    system.Info,
		Controller:  diagnosticControllerPtr(models.MesheryBroker),
		Code:        "broker_networking",
		Summary:     fmt.Sprintf("Broker networking: %s", transport),
		Description: strPtr(description),
	}
	if ep != "" {
		d.Endpoint = strPtr(ep)
	}
	return d, true
}

// ControllerDiagnosticsHandler returns human-actionable diagnostics and
// remediation for a kubernetes connection's controllers. It powers the
// "Diagnostics" section of the connection detail view.
// GET /api/system/controllers/diagnostics?connectionId=<id>
func (h *Handler) ControllerDiagnosticsHandler(w http.ResponseWriter, req *http.Request, _ *models.Preference, _ *models.User, _ models.Provider) {
	connectionUUID, ok := h.requireQueryConnectionID(w, req)
	if !ok {
		return
	}
	writeJSONMessage(w, h.computeConnectionDiagnostics(connectionUUID.String()), http.StatusOK)
}
