// Package handlers :  collection of handlers (aka "HTTP middleware")
package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/machines"
	mhelpers "github.com/meshery/meshery/server/machines/helpers"
	"github.com/meshery/meshery/server/machines/kubernetes"
	"github.com/meshery/meshkit/logger"

	"github.com/meshery/meshery/server/models/connections"
	mcore "github.com/meshery/meshery/server/models/meshmodel/core"

	// for GKE kube API authentication
	"github.com/meshery/meshery/server/helpers"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/schemas/models/core"
	systemv1beta1 "github.com/meshery/schemas/models/v1beta1/system"
	_ "k8s.io/client-go/plugin/pkg/client/auth/gcp"

	"github.com/meshery/meshkit/models/events"

	"github.com/meshery/meshkit/utils"
	"github.com/pkg/errors"
	"github.com/spf13/viper"
)

const MeshsyncDeploymentModeFormKey = "meshsync_deployment_mode"
const ContextsFormKey = "contexts"
const SelectedContextsFormKey = "selectedContexts"

// DiscoveryDetailFormKey opts the discovery response into the object form
// ({contexts, skippedContexts}). Callers that omit it still receive the
// historical JSON array of contexts.
const DiscoveryDetailFormKey = "discoveryDetail"

// ContextOptions represents the configuration options for a specific context
type ContextOptions struct {
	MeshsyncDeploymentMode string `json:"meshsyncDeploymentMode"`
	// Name, when set, overrides the connection name for this context (used by
	// the connection wizard so an imported cluster can be (re)named). It feeds
	// both the connection's display name and its generated identity, so the
	// same context imported under a different name is a distinct connection.
	Name string `json:"name,omitempty"`
}

// SaveK8sContextResponse - struct used as (json marshaled) response to requests
// for saving k8s contexts. Wire-equivalent to the schemas
// AddKubernetesConfigResponse (v1beta1/system); it still carries
// models.K8sContext elements because the schemas K8sContext uses non-pointer
// timestamps that would emit zero-value createdAt/updatedAt for
// freshly-discovered contexts. Swap to the schemas type once its timestamps
// are nullable (tracked follow-up in meshery/schemas).
type SaveK8sContextResponse struct {
	RegisteredContexts []models.K8sContext `json:"registeredContexts"`
	ConnectedContexts  []models.K8sContext `json:"connectedContexts"`
	IgnoredContexts    []models.K8sContext `json:"ignoredContexts"`
	ErroredContexts    []models.K8sContext `json:"erroredContexts"`
}

// getLogger returns h.log if non-nil, falling back to a quiet discard logger when uninitialized
// so downstream operations (context parsing, in-cluster config, registration) never panic.
func (h *Handler) getLogger() logger.Handler {
	if h != nil && h.log != nil {
		return h.log
	}
	l, err := logger.New("k8sconfig", logger.Options{Output: io.Discard, ErrorOutput: io.Discard})
	if err == nil {
		return l
	}
	return h.log
}

// K8SConfigHandler is used for persisting kubernetes config and context info
func (h *Handler) K8SConfigHandler(w http.ResponseWriter, req *http.Request, prefObj *models.Preference, user *models.User, provider models.Provider) {
	// if req.Method != http.MethodPost && req.Method != http.MethodDelete {
	// 	w.WriteHeader(http.StatusNotFound)
	// 	return
	// }
	if req.Method == http.MethodPost {
		h.addK8SConfig(user, prefObj, w, req, provider)
		return
	}
	if req.Method == http.MethodDelete {
		h.deleteK8SConfig(user, prefObj, w, req, provider)
		return
	}
}

// The function is called only when user uploads a kube config.
// Connections which have state as "registered" are the only new ones, hence the GraphQL K8sContext subscription only sends an update to UI if any connection has registered state.
// A registered connection might have been regsitered previously and is not required for K8sContext Subscription to notify, but this case is not considered here.
func (h *Handler) addK8SConfig(user *models.User, _ *models.Preference, w http.ResponseWriter, req *http.Request, provider models.Provider) {
	log := h.getLogger()
	if user == nil {
		writeJSONError(w, "user unauthorized", http.StatusUnauthorized)
		return
	}
	if isNilProvider(provider) {
		log.Error(ErrNilProvider())
		writeMeshkitError(w, ErrNilProvider(), http.StatusInternalServerError)
		return
	}
	userID := user.ID

	token, ok := req.Context().Value(models.TokenCtxKey).(string)
	if !ok {
		err := ErrRetrieveUserToken(fmt.Errorf("failed to retrieve user token"))
		log.Error(err)
		writeMeshkitError(w, err, http.StatusInternalServerError)
		return
	}

	k8sConfigBytes, err := readK8sConfigFromBody(req)
	if err != nil {
		log.Error(err)
		writeMeshkitError(w, err, http.StatusBadRequest)
		return
	}

	// An uploaded kubeconfig is never flattened: FlattenMinifyKubeConfig reads
	// whatever file a value names on the Meshery Server host. Refuse file-path
	// credentials up front instead (issue #24219).
	if err := helpers.RejectKubeConfigFileReferences(*k8sConfigBytes); err != nil {
		writeMeshkitError(w, err, http.StatusBadRequest)
		return
	}

	saveK8sContextResponse := SaveK8sContextResponse{
		RegisteredContexts: make([]models.K8sContext, 0),
		ConnectedContexts:  make([]models.K8sContext, 0),
		IgnoredContexts:    make([]models.K8sContext, 0),
		ErroredContexts:    make([]models.K8sContext, 0),
	}

	sysID := uuid.Nil
	if h.SystemID != nil {
		sysID = *h.SystemID
	}
	// Every event of this import starts from its own builder: the receipt below
	// and each per-context failure are separate events, and a builder built
	// twice would hand both the same event.
	newImportEvent := func() *events.EventBuilder {
		return events.NewEvent().FromOwner(userID).FromSystem(sysID).WithCategory("connection").WithAction("create")
	}
	eventBuilder := newImportEvent().WithDescription("Kubernetes config uploaded.").WithSeverity(events.Informational)
	eventMetadata := map[string]interface{}{}
	// Include unreachable contexts so they are still registered as discovered
	// connections; reachability is only required to transition to connected.
	contexts := models.K8sContextsFromKubeconfigWithContext(req.Context(), provider, user.ID.String(), h.config.EventBroadcaster, *k8sConfigBytes, h.SystemID, eventMetadata, log, models.KubeconfigDiscoveryOptions{IncludeUnreachable: true, Source: models.KubeconfigFromUpload})

	// Parse contexts configuration if provided
	var contextsConfig map[string]ContextOptions
	if contextsJSON := req.FormValue(ContextsFormKey); contextsJSON != "" {
		if err := json.Unmarshal([]byte(contextsJSON), &contextsConfig); err != nil {
			log.Error(ErrInvalidContextsConfig(err))
			writeMeshkitError(w, ErrInvalidContextsConfig(err), http.StatusBadRequest)
			return
		}
	}

	// Parse the optional selection. When provided, only the listed context IDs
	// are imported (keyed by the discovered context ID); when absent every
	// discovered context is imported, preserving the previous behaviour for
	// existing clients.
	var selectedContexts map[string]struct{}
	if selectedJSON := req.FormValue(SelectedContextsFormKey); selectedJSON != "" {
		var ids []string
		if err := json.Unmarshal([]byte(selectedJSON), &ids); err != nil {
			log.Error(ErrInvalidContextsConfig(err))
			writeMeshkitError(w, ErrInvalidContextsConfig(err), http.StatusBadRequest)
			return
		}
		selectedContexts = make(map[string]struct{}, len(ids))
		for _, id := range ids {
			selectedContexts[id] = struct{}{}
		}
	}

	// Discovery recorded a per-context entry (with an "error" for any context
	// that failed) for every context in the file, including the ones the user
	// deselected and the ones Meshery skipped. The receipt below describes only
	// what this import acted on, so drop the entries of contexts outside an
	// explicit selection; otherwise a broken context the user chose not to import would
	// raise the receipt to Error while the wizard reports success (issue #24220).
	retainSelectedContextMetadata(eventMetadata, contexts, selectedContexts)

	// Helper function to get meshsync deployment mode for a context
	// Uses closure pattern to call req.FormValue only once while keeping globalMeshsyncMode scoped
	getMeshsyncModeForContext := func() func(*models.K8sContext) string {
		// Get global meshsync deployment mode for backward compatibility
		globalMeshsyncMode := req.FormValue(MeshsyncDeploymentModeFormKey)
		return func(ctx *models.K8sContext) string {
			// If contexts config is provided and contains this context, use context-specific setting
			if contextOpts, exists := contextsConfig[ctx.ID]; exists {
				if contextOpts.MeshsyncDeploymentMode != "" {
					return contextOpts.MeshsyncDeploymentMode
				}
			}
			// Fall back to global setting
			return globalMeshsyncMode
		}
	}()

	// Read the server-wide defaults once for the whole import: every context
	// resolves its inherited mode against the same layer, and a failure here
	// must not silently become "no default", which would make every context
	// look like it diverges and pin an override on all of them.
	registrationServerDefaults, serverDefaultsErr := models.GetControllersConfigDefaults(h.dbHandler)
	if serverDefaultsErr != nil {
		log.Error(serverDefaultsErr)
	}

	smInstanceTracker := h.ConnectionToStateMachineInstanceTracker
	// TODO:
	// when new api with param "contexts" will be addopted,
	// only take into account contexts from that param
	importedCount := 0
	// Tracks whether any selected context was unreachable. Such contexts still
	// register (as DISCOVERED) but the connection attempt did not succeed, so the
	// receipt event below must be raised to Error severity (issue #20725).
	hasUnreachableContext := false
	for _, ctx := range contexts {
		// Honor an explicit selection: skip contexts the caller did not pick.
		// Matched against the discovered context ID, before any rename below.
		if selectedContexts != nil {
			if _, ok := selectedContexts[ctx.ID]; !ok {
				continue
			}
		}

		metadata := map[string]interface{}{}
		metadata["context"] = models.RedactCredentialsForContext(ctx)
		metadata["description"] = fmt.Sprintf("Connection established with context \"%s\" at %s", ctx.Name, ctx.Server)

		// Create context-specific metadata with appropriate meshsync deployment
		// mode. Resolve the mode before any rename so the lookup still keys off
		// the discovered context ID.
		//
		// A mode that DIVERGES from what this connection would inherit is an
		// explicit per-context choice, so it is stored where every explicit
		// choice is stored - the layered controllers-configuration override -
		// and materialized into meshsync_deployment_mode for the consumers that
		// read that cache.
		//
		// A mode that MATCHES the inherited one is not recorded as an override.
		// The wizard's picker is pre-selected rather than empty, so a mode
		// arrives on every import and the server cannot tell a deliberate choice
		// from an untouched default. Pinning both meant every newly registered
		// connection carried an override, and an override does not follow the
		// server-wide default - which would have made a default set in Settings
		// reach almost nothing. See ShouldRecordDeploymentModeOverride.
		k8sContextsMetadata := make(map[string]any, 2)
		meshsyncMode := connections.MeshsyncDeploymentModeFromString(getMeshsyncModeForContext(ctx))
		inheritedMode := connections.ResolveDeploymentMode(registrationServerDefaults, nil, h.MeshsyncDefaultDeploymentMode).Mode
		if connections.ShouldRecordDeploymentModeOverride(meshsyncMode, inheritedMode) {
			if modeErr := connections.SetDeploymentModeOverride(k8sContextsMetadata, meshsyncMode); modeErr != nil {
				// Recording the choice in only one of the two stores is exactly
				// the divergence this write-through exists to prevent, so the
				// context is reported as errored rather than imported with a
				// mode the controllers editor would contradict.
				log.Error(modeErr)
				ctx.ImportError = modeErr.Error()
				saveK8sContextResponse.ErroredContexts = append(saveK8sContextResponse.ErroredContexts, *ctx)
				metadata["description"] = fmt.Sprintf("Unable to record the MeshSync deployment mode for context \"%s\" at %s", ctx.Name, ctx.Server)
				metadata["error"] = modeErr
				event := newImportEvent().WithSeverity(events.Error).WithDescription(metadata["description"].(string)).WithMetadata(metadata).Build()
				h.persistAndPublish(provider, token, userID, event)
				continue
			}
		}
		// The cache reflects what the connection runs, override or not, so the
		// pre-layered consumers (state machine, header chips, kubeconfig flows)
		// see the truth either way.
		if meshsyncMode != connections.MeshsyncDeploymentModeUndefined {
			connections.MaterializeMeshsyncDeploymentMode(k8sContextsMetadata, meshsyncMode)
		}

		// Apply an optional name override. The identity is derived from the name,
		// so regenerate the context ID to keep the struct's ID in sync with the
		// connection ID SaveK8sContext will mint.
		if opts, ok := contextsConfig[ctx.ID]; ok && opts.Name != "" && opts.Name != ctx.Name {
			// The receipt is keyed by the name the connection is saved under;
			// drop the discovery entry that is keyed by the old name.
			delete(eventMetadata, ctx.Name)
			ctx.Name = opts.Name
			if regeneratedID, idErr := models.K8sContextGenerateID(*ctx); idErr == nil {
				ctx.ID = regeneratedID
			}
		}

		importedCount++
		connection, err := provider.SaveK8sContext(token, *ctx, k8sContextsMetadata)
		if err != nil {
			ctx.ImportError = err.Error()
			saveK8sContextResponse.ErroredContexts = append(saveK8sContextResponse.ErroredContexts, *ctx)
			metadata["description"] = fmt.Sprintf("Unable to establish connection with context \"%s\" at %s", ctx.Name, ctx.Server)
			metadata["error"] = err
		} else {
			ctx.ConnectionID = connection.ID.String()
			eventBuilder.ActedUpon(connection.ID)
			status := connection.Status
			// Guard against a provider returning a saved k8s connection with an
			// empty status (observed when re-importing an already-existing
			// cluster). A persisted context is at least DISCOVERED; normalize and
			// persist the correction so the connection never surfaces without a
			// status.
			if status == "" {
				status = connections.DISCOVERED
				if corrected, _, uerr := provider.UpdateConnectionStatusByID(token, connection.ID, status); uerr != nil {
					log.Warn(uerr)
				} else if corrected != nil {
					connection = *corrected
				}
			}
			machineCtx := &kubernetes.MachineCtx{
				K8sContext:         *ctx,
				MesheryCtrlsHelper: h.MesheryCtrlsHelper,
				K8sCompRegHelper:   h.K8sCompRegHelper,
				OperatorTracker:    h.config.OperatorTracker,
				K8scontextChannel:  h.config.K8scontextChannel,
				EventBroadcaster:   h.config.EventBroadcaster,
				RegistryManager:    h.registryManager,
			}

			switch status {
			case connections.CONNECTED:
				saveK8sContextResponse.ConnectedContexts = append(saveK8sContextResponse.ConnectedContexts, *ctx)
				metadata["description"] = fmt.Sprintf("Connection already exists with Kubernetes context \"%s\" at %s", ctx.Name, ctx.Server)

			case connections.IGNORED:
				ctx.ImportError = fmt.Sprintf("Kubernetes context \"%s\" is ignored.", ctx.Name)
				saveK8sContextResponse.IgnoredContexts = append(saveK8sContextResponse.IgnoredContexts, *ctx)
				metadata["description"] = fmt.Sprintf("Kubernetes context \"%s\" is set to ignored state.", ctx.Name)

			case connections.DISCOVERED:
				saveK8sContextResponse.RegisteredContexts = append(saveK8sContextResponse.RegisteredContexts, *ctx)
				metadata["description"] = fmt.Sprintf("Connection registered with kubernetes context \"%s\" at %s.", ctx.Name, ctx.Server)

			default:
				// SaveConnection returns the row that is already saved, and its
				// status, when the deterministic context ID collides with an
				// existing connection. A re-import of a cluster Meshery already
				// knows therefore arrives here with that stored status
				// (REGISTERED, DISCONNECTED, NOTFOUND, MAINTENANCE, DELETED) or
				// with a status added later. Every one of them is an existing
				// connection and belongs in the registered list: with cases only
				// for CONNECTED, IGNORED and DISCOVERED the context landed in no
				// list at all, the response carried four empty lists, and the UI
				// wizard and `mesheryctl connection create` reported that nothing
				// had been imported for a cluster that is already saved (issue
				// #26856). The description names the stored status so the receipt
				// does not claim a connection that is not connected.
				saveK8sContextResponse.RegisteredContexts = append(saveK8sContextResponse.RegisteredContexts, *ctx)
				metadata["description"] = fmt.Sprintf("Connection with kubernetes context \"%s\" at %s already exists with status \"%s\".", ctx.Name, ctx.Server, status)
			}

			// A context flagged unreachable during discovery still registers as a
			// DISCOVERED connection, but the connection attempt itself did not
			// succeed. Override the per-status description set above and raise a
			// dedicated flag so the receipt event below is raised to Error
			// severity and stays findable under the notification center's Error
			// filter, instead of being reported as a successful registration
			// (issue #20725). A dedicated flag is used rather than
			// metadata["error"] because unreachability is not an error returned by
			// SaveK8sContext, so k8sEventMetadataHasError would not otherwise catch
			// it.
			if !ctx.Reachable {
				hasUnreachableContext = true
				metadata["description"] = fmt.Sprintf("Unable to establish connection with context \"%s\" at %s: the Kubernetes API server was unreachable.", ctx.Name, ctx.Server)
			}

			inst, err := mhelpers.InitializeMachineWithContext(
				machineCtx,
				req.Context(),
				connection.ID,
				userID,
				smInstanceTracker,
				log,
				provider,
				machines.DefaultState,
				"kubernetes",
				kubernetes.AssignInitialCtx,
			)
			if err != nil {
				log.Error(err)
			}

			// When the instance was already present in the tracker (cache hit),
			// InitializeMachineWithContext returns it as-is and drops machineCtx.
			// Refresh its stored context so credential updates are applied and,
			// if the machine previously failed initial startup with a nil Context,
			// its Context is properly initialized.
			var refreshErr error
			if inst != nil {
				inst.UpdateContext(func(oldCtx interface{}) interface{} {
					if oldCtx == nil {
						assigned, _, aerr := kubernetes.AssignInitialCtx(req.Context(), machineCtx, log)
						if aerr != nil {
							refreshErr = aerr
							log.Error(aerr)
							return oldCtx
						}
						return assigned
					}
					if stored, ok := oldCtx.(*kubernetes.MachineCtx); ok && stored != nil {
						if _, rerr := stored.RefreshK8sContext(*ctx, models.NewServerEvent(req.Context()), log); rerr != nil {
							refreshErr = rerr
							log.Error(rerr)
						}
						return stored
					}
					return oldCtx
				})
			}

			// An unreachable context cannot build a client set, so the state
			// machine fails to initialize - either returning a nil instance, or,
			// on a cache hit, one whose Context was never assigned. The connection
			// has still been persisted in the discovered state; just skip the
			// event. See mhelpers.HasMachineContext.
			//
			// If refreshing the stored context failed (e.g. invalid rotation credentials),
			// capture the error on the context metadata and skip the event so we do not
			// probe or report success against the stale credentials.
			if refreshErr != nil {
				ctx.ImportError = fmt.Sprintf("Failed to refresh Kubernetes context \"%s\": %v", ctx.Name, refreshErr)
				metadata["error"] = refreshErr
				if k8sImportReportsAsRegistered(status) && len(saveK8sContextResponse.RegisteredContexts) > 0 {
					saveK8sContextResponse.RegisteredContexts[len(saveK8sContextResponse.RegisteredContexts)-1].ImportError = ctx.ImportError
				} else if status == connections.CONNECTED && len(saveK8sContextResponse.ConnectedContexts) > 0 {
					saveK8sContextResponse.ConnectedContexts[len(saveK8sContextResponse.ConnectedContexts)-1].ImportError = ctx.ImportError
				}
			} else if mhelpers.HasMachineContext(inst) {
				// Import returns before the transition finishes, so keep its values
				// without tying discovery to the request's cancellation.
				transitionCtx, cancel := backgroundDiscoveryContext(req.Context())
				go func(inst *machines.StateMachine) {
					defer cancel()
					event, err := inst.SendEvent(transitionCtx, machines.EventType(mhelpers.StatusToEvent(status)), nil)
					if err != nil || machines.IsRecurrence(event, err) {
						h.reportMachineOutcome(provider, token, userID, event, err)
					}
				}(inst)
			}
		}

		eventMetadata[ctx.Name] = metadata
	}

	if importedCount > 0 {
		h.config.K8scontextChannel.PublishContext()
	}

	// The receipt event below is the durable record of this import that the
	// notification center persists and later filters on. When one or more
	// contexts failed to connect it MUST be raised to Error severity: only
	// Error-severity events are retrievable under the notification center's
	// Error filter, and a receipt kept Informational left failed Kubernetes
	// connections flashing in transiently and then unfindable (issue #20725).
	// The three conditions cover disjoint failure modes: a failed SaveK8sContext
	// (ErroredContexts), a context unreachable at discovery (hasUnreachableContext,
	// which does not set metadata["error"]), and a context whose client could not
	// be built (an "error" recorded in its per-context metadata during discovery).
	if len(saveK8sContextResponse.ErroredContexts) > 0 || hasUnreachableContext || k8sEventMetadataHasError(eventMetadata) {
		eventBuilder.WithSeverity(events.Error).
			WithDescription("Failed to establish one or more Kubernetes connections.")
	}

	event := eventBuilder.WithMetadata(eventMetadata).Build()
	// This receipt is the durable, filterable record of the import;
	// persistAndPublish logs a persistence failure rather than dropping it
	// silently, and still broadcasts the live event.
	h.persistAndPublish(provider, token, userID, event)

	if err := json.NewEncoder(w).Encode(saveK8sContextResponse); err != nil {
		// Response body has already started streaming via json.Encoder —
		// a partial JSON envelope is on the wire and a fresh error
		// response would corrupt it, so log only.
		log.Error(models.ErrMarshal(err, "kubeconfig"))
		return
	}
}

// retainSelectedContextMetadata removes from eventMetadata, the per-context
// discovery metadata keyed by context name, the entries of contexts the user
// left out of an explicit selection: discovered contexts outside it, and
// contexts discovery skipped (never importable, so never selected). With no
// selection every context is imported, so nothing is removed and a context that
// failed or was skipped during discovery still shows in the receipt.
func retainSelectedContextMetadata(eventMetadata map[string]interface{}, contexts []*models.K8sContext, selected map[string]struct{}) {
	if selected == nil {
		return
	}
	keep := make(map[string]struct{}, len(selected))
	for _, ctx := range contexts {
		if ctx == nil {
			continue
		}
		if _, ok := selected[ctx.ID]; ok {
			keep[ctx.Name] = struct{}{}
		}
	}
	for name := range eventMetadata {
		if _, ok := keep[name]; !ok {
			delete(eventMetadata, name)
		}
	}
}

// k8sImportReportsAsRegistered reports whether a saved connection is reported in
// the registered list of a Kubernetes import response. Only the connected and
// ignored states have a list of their own; every other status is an existing
// connection that this import did not connect, including the statuses
// SaveConnection preserves when the cluster is already saved.
func k8sImportReportsAsRegistered(status connections.ConnectionStatus) bool {
	return status != connections.CONNECTED && status != connections.IGNORED
}

// k8sEventMetadataHasError reports whether any per-context entry in a Kubernetes
// connection receipt's metadata recorded a failure. Each context's outcome is
// keyed by its name and carries an "error" entry only when that context failed
// (an unreachable API server, an unbuildable client, or a failed save), so the
// presence of any such entry means the receipt describes at least one failed
// connection and the receipt event must be raised to Error severity so it stays
// findable under the notification center's Error filter (issue #20725).
func k8sEventMetadataHasError(eventMetadata map[string]interface{}) bool {
	for _, meta := range eventMetadata {
		if metaMap, ok := meta.(map[string]interface{}); ok {
			// Require a non-nil value: a present-but-nil "error" entry (an
			// explicit nil error or a JSON null) does not indicate a failure and
			// must not raise the receipt to Error severity.
			if errVal, hasErr := metaMap["error"]; hasErr && errVal != nil {
				return true
			}
		}
	}
	return false
}

func (h *Handler) deleteK8SConfig(_ *models.User, _ *models.Preference, w http.ResponseWriter, _ *http.Request, _ models.Provider) {
	// prefObj.K8SConfig = nil
	// err := provider.RecordPreferences(req, user.UserId, prefObj)
	// if err != nil {
	// 	logrus.Error(ErrRecordPreferences(err))
	// 	http.Error(w, ErrRecordPreferences(err).Error(), http.StatusInternalServerError)
	// 	return
	// }

	writeJSONEmptyObject(w, http.StatusOK)
}

// GetContextsFromK8SConfig returns the context list for a given k8s config
// kubeconfigDiscoveryPayload keeps the discovery response backward compatible.
// Without the detail flag the body is the historical JSON array of contexts
// (what mesheryctl unmarshals). With the flag it is an object that also lists
// skipped contexts and their reasons. Nil slices encode as empty arrays so an
// empty kubeconfig is `[]`, not `null`.
func kubeconfigDiscoveryPayload(detail bool, discovery models.KubeconfigDiscovery) any {
	contexts := discovery.Contexts
	if contexts == nil {
		contexts = []*models.K8sContext{}
	}
	if !detail {
		return contexts
	}
	skipped := discovery.SkippedContexts
	if skipped == nil {
		skipped = []models.SkippedKubeContext{}
	}
	return models.KubeconfigDiscovery{
		Contexts:        contexts,
		SkippedContexts: skipped,
	}
}

func (h *Handler) GetContextsFromK8SConfig(w http.ResponseWriter, req *http.Request, _ *models.Preference, user *models.User, provider models.Provider) {
	log := h.getLogger()
	if user == nil {
		writeJSONError(w, "user unauthorized", http.StatusUnauthorized)
		return
	}
	if isNilProvider(provider) {
		log.Error(ErrNilProvider())
		writeMeshkitError(w, ErrNilProvider(), http.StatusInternalServerError)
		return
	}
	token, err := provider.GetProviderToken(req)
	if err != nil {
		log.Error(ErrRetrieveUserToken(err))
		writeMeshkitError(w, ErrRetrieveUserToken(err), http.StatusInternalServerError)
		return
	}

	k8sConfigBytes, err := readK8sConfigFromBody(req)
	if err != nil {
		log.Error(err)
		writeMeshkitError(w, err, http.StatusBadRequest)
		return
	}
	userUUID := user.ID
	sysID := uuid.Nil
	if h.SystemID != nil {
		sysID = *h.SystemID
	}
	eventBuilder := events.NewEvent().FromOwner(userUUID).FromSystem(sysID).WithCategory("connection").WithAction("discovered").
		WithDescription("Kubernetes config uploaded.").WithSeverity(events.Informational)

	eventMetadata := map[string]interface{}{}

	// An uploaded kubeconfig is never flattened (see addK8SConfig): it may not
	// name server-side files, so there is nothing to inline, and discovery and
	// registration both derive context IDs from the bytes exactly as uploaded.
	if err := helpers.RejectKubeConfigFileReferences(*k8sConfigBytes); err != nil {
		writeMeshkitError(w, err, http.StatusBadRequest)
		return
	}

	// Discovery surfaces unreachable contexts too (flagged Reachable=false) so
	// the wizard can let the user register them as discovered connections;
	// reachability only gates connecting. Skipped contexts (unsupported auth,
	// unreadable credentials) are reported only when the client asks for the
	// detailed payload; the default body stays a JSON array.
	discovery, err := models.DiscoverKubeconfigContexts(req.Context(), provider, user.ID.String(), h.config.EventBroadcaster, *k8sConfigBytes, h.SystemID, eventMetadata, log, models.KubeconfigDiscoveryOptions{IncludeUnreachable: true, Source: models.KubeconfigFromUpload})
	if err != nil {
		log.Error(err)
		writeMeshkitError(w, ErrInvalidKubeConfig(err, ""), http.StatusBadRequest)
		return
	}

	event := eventBuilder.WithMetadata(eventMetadata).Build()
	h.persistAndPublish(provider, token, userUUID, event)

	detail := req.FormValue(DiscoveryDetailFormKey) == "true"
	err = json.NewEncoder(w).Encode(kubeconfigDiscoveryPayload(detail, discovery))
	if err != nil {
		// Response body has already started streaming via json.Encoder —
		// a partial JSON envelope is on the wire and a fresh error
		// response would corrupt it, so log only.
		log.Error(models.ErrMarshal(err, "kube-context"))
		return
	}
}

// KubernetesPingHandler - fetches server version to simulate ping
func (h *Handler) KubernetesPingHandler(w http.ResponseWriter, req *http.Request, _ *models.Preference, _ *models.User, provider models.Provider) {
	log := h.getLogger()
	if isNilProvider(provider) {
		log.Error(ErrNilProvider())
		writeMeshkitError(w, ErrNilProvider(), http.StatusInternalServerError)
		return
	}
	token, ok := req.Context().Value(models.TokenCtxKey).(string)
	if !ok {
		writeMeshkitError(w, ErrRetrieveUserToken(fmt.Errorf("no token for user")), http.StatusUnauthorized)
		return
	}

	// Canonical query param is `connectionId`; `connection_id` is
	// dual-accepted during the Phase 2 deprecation window so any legacy
	// client (mesheryctl, older UI bundles) keeps working. Retire the
	// fallback once Phase 3 consumer migration completes.
	q := req.URL.Query()
	connectionID := q.Get("connectionId")
	if connectionID == "" {
		connectionID = q.Get("connection_id")
	}
	if connectionID != "" {
		// Get the context associated with this ID
		k8sContext, err := provider.GetK8sContext(token, connectionID)
		if err != nil {
			writeMeshkitError(w, ErrInvalidKubeContext(err, connectionID), http.StatusNotFound)
			return
		}

		// Create handler for the context
		kubeclient, err := k8sContext.GenerateKubeHandler()
		if err != nil {
			writeMeshkitError(w, ErrInvalidKubeConfig(err, ""), http.StatusBadRequest)
			return
		}
		pingCtx, cancel := context.WithTimeout(req.Context(), models.DefaultK8sDiscoveryTimeout)
		defer cancel()
		if err := k8sContext.AssignVersion(pingCtx, kubeclient); err != nil {
			log.Error(ErrKubeVersion(err))
			writeMeshkitError(w, ErrKubeVersion(err), http.StatusInternalServerError)
			return
		}
		// The schemas KubernetesPingResponse preserves this endpoint's published
		// snake_case `server_version` wire field.
		if err = json.NewEncoder(w).Encode(systemv1beta1.KubernetesPingResponse{
			ServerVersion: k8sContext.Version,
		}); err != nil {
			// Response body has already started streaming via json.Encoder —
			// a partial JSON envelope is on the wire and a fresh error
			// response would corrupt it, so log only.
			err = errors.Wrap(err, "unable to marshal the payload")
			log.Error(models.ErrMarshal(err, "kube-server-version"))
		}
		return
	}
	log.Error(ErrEmptyConnectionID())
	writeMeshkitError(w, ErrEmptyConnectionID(), http.StatusBadRequest)
}

func (h *Handler) K8sRegistrationHandler(w http.ResponseWriter, req *http.Request, _ *models.Preference, user *models.User, provider models.Provider) {
	log := h.getLogger()
	if user == nil {
		writeJSONError(w, "user unauthorized", http.StatusUnauthorized)
		return
	}
	if isNilProvider(provider) {
		log.Error(ErrNilProvider())
		writeMeshkitError(w, ErrNilProvider(), http.StatusInternalServerError)
		return
	}
	k8sConfigBytes, err := readK8sConfigFromBody(req)
	if err != nil {
		log.Error(err)
		writeMeshkitError(w, err, http.StatusBadRequest)
		return
	}

	// client-go reads certificate, key and token files named by the kubeconfig
	// when it builds the client, so a path-bearing upload must not reach it.
	if err := helpers.RejectKubeConfigFileReferences(*k8sConfigBytes); err != nil {
		writeMeshkitError(w, err, http.StatusBadRequest)
		return
	}

	contexts := models.K8sContextsFromKubeconfig(provider, user.ID.String(), h.config.EventBroadcaster, *k8sConfigBytes, h.SystemID, map[string]interface{}{}, log) // here we are not concerned for the events becuase inside the middleware the contexts would have been verified.
	h.K8sCompRegHelper.UpdateContexts(contexts).RegisterComponents(contexts, []models.K8sRegistrationFunction{mcore.RegisterK8sMeshModelComponents}, h.registryManager, h.config.EventBroadcaster, provider, user.ID.String(), false)
	writeJSONMessage(w, map[string]string{"status": "accepted"}, http.StatusAccepted)
}

// DiscoverK8SContextFromKubeConfig attempts to discover Kubernetes contexts from the filesystem
// kubeconfig, falling back to in-cluster configuration discovery when unavailable.
func (h *Handler) DiscoverK8SContextFromKubeConfig(userID string, token string, prov models.Provider) ([]*models.K8sContext, error) {
	log := h.getLogger()
	var contexts []*models.K8sContext
	// userUUID := uuid.FromStringOrNil(userID)

	// Get meshery instance ID
	mid, ok := viper.Get("INSTANCE_ID").(*core.Uuid)
	if !ok || mid == nil {
		return contexts, models.ErrMesheryInstanceID
	}

	// Attempt to get kubeconfig from the filesystem
	if h.config == nil {
		return contexts, ErrInvalidK8SConfigNil
	}
	kubeconfigSource := fmt.Sprintf("file://%s", filepath.Join(h.config.KubeConfigFolder, "config"))
	data, err := utils.ReadFileSource(kubeconfigSource)

	eventMetadata := map[string]interface{}{}
	metadata := map[string]interface{}{}
	if err != nil {
		// Could be an in-cluster deployment
		ctxName := "in-cluster"

		cc, err := models.NewK8sContextFromInClusterConfig(ctxName, mid, log)
		if err != nil {
			metadata["description"] = "Failed to import in-cluster kubeconfig."
			metadata["error"] = err
			log.Warn(ErrGenerateClusterContext(err))
			return contexts, err
		}
		if cc == nil {
			metadata["description"] = "No contexts detected in the in-cluster kubeconfig."
			nilContextErr := ErrNilClusterContext(nil)
			metadata["error"] = nilContextErr
			log.Warn(nilContextErr)
			return contexts, nilContextErr
		}
		cc.DeploymentType = "in_cluster"
		conn, err := prov.SaveK8sContext(token, *cc, nil)
		if err != nil {
			metadata["description"] = fmt.Sprintf("Unable to establish connection with context \"%s\" at %s", cc.Name, cc.Server)
			metadata["error"] = err
			log.Warn(ErrFailToSaveContext(err))
			return contexts, err
		}
		log.Debug(conn)
		if connections.ShouldConnectionBeManaged(conn) {
			cc.ConnectionID = conn.ID.String()
			contexts = append(contexts, cc)
			metadata["context"] = models.RedactCredentialsForContext(cc)
			eventMetadata["in-cluster"] = metadata
		}
		return contexts, nil
	}

	cfg, err := helpers.FlattenMinifyKubeConfig([]byte(data))
	if err != nil {
		return contexts, err
	}

	// This is the server operator's own kubeconfig, not an upload, so its
	// exec plugins and auth-provider blocks keep working.
	ctxs := models.K8sContextsFromKubeconfigWithOptions(prov, userID, h.config.EventBroadcaster, cfg, mid, eventMetadata, log, models.KubeconfigDiscoveryOptions{Source: models.KubeconfigFromServer})

	// Do not persist the generated contexts
	// consolidate this func and addK8sConfig. In this we explicitly updated status as well as this func perfomr greeedy upload so while consolidating make sure to handle the case.
	for _, ctx := range ctxs {
		metadata := map[string]interface{}{}
		metadata["context"] = models.RedactCredentialsForContext(ctx)
		metadata["description"] = fmt.Sprintf("K8S context \"%s\" discovered with cluster at %s", ctx.Name, ctx.Server)
		metadata["description"] = fmt.Sprintf("Connection established with context \"%s\" at %s", ctx.Name, ctx.Server)
		ctx.DeploymentType = "out_of_cluster"
		conn, err := prov.SaveK8sContext(token, *ctx, nil)
		if err != nil {
			log.Warn(ErrFailToSaveContext(err))
			metadata["description"] = fmt.Sprintf("Unable to establish connection with context \"%s\" at %s", ctx.Name, ctx.Server)
			metadata["error"] = err
			continue
		}
		ctx.ConnectionID = conn.ID.String()
		log.Debug(conn)
		if connections.ShouldConnectionBeManaged(conn) {
			contexts = append(contexts, ctx)
		}
	}
	return contexts, nil
}

func readK8sConfigFromBody(req *http.Request) (*[]byte, error) {
	_ = req.ParseMultipartForm(1 << 20)

	k8sfile, _, err := req.FormFile("k8sfile")
	if err != nil {
		return nil, ErrFormFile(err)
	}
	defer func() {
		_ = k8sfile.Close()
	}()

	k8sConfigBytes, err := io.ReadAll(k8sfile)
	if err != nil {
		return nil, ErrReadConfig(err)
	}
	return &k8sConfigBytes, nil
}
