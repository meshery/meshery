// Package handlers :  collection of handlers (aka "HTTP middleware")
package handlers

import (
	"context"
	"encoding/gob"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/helpers"
	"github.com/meshery/meshery/server/meshes"
	"github.com/meshery/meshery/server/models"
)

func init() {
	gob.Register([]*models.Adapter{})
}

// AvailableAdaptersHandler returns the list of available adapters
func (h *Handler) AvailableAdaptersHandler(w http.ResponseWriter, _ *http.Request) {
	err := json.NewEncoder(w).Encode(models.ListAvailableAdapters)
	if err != nil {
		obj := "data"
		// Encode streams to w; failure here means the body has already
		// started — log only, don't double-write.
		if isClientDisconnect(err) {
			h.log.Debug(models.ErrMarshal(err, obj))
		} else {
			h.log.Error(models.ErrMarshal(err, obj))
		}
		return
	}
}

// AdaptersHandler is used to fetch all the adapters
func (h *Handler) AdaptersHandler(w http.ResponseWriter, req *http.Request, prefObj *models.Preference, user *models.User, provider models.Provider) {
	if req.Method != http.MethodGet {
		w.WriteHeader(http.StatusNotFound)
		return
	}

	// if adapter found in query user is trying to ping an adapter
	adapterLoc := req.URL.Query().Get("adapter")
	if adapterLoc != "" {
		h.log.Debug("adapter pinging")
		h.AdapterPingHandler(w, req, prefObj, user, provider)
		return
	}

	err := json.NewEncoder(w).Encode(h.config.AdapterTracker.GetAdapters(req.Context()))
	if err != nil {
		obj := "data"
		// Streaming encode failure — log only.
		if isClientDisconnect(err) {
			h.log.Debug(models.ErrMarshal(err, obj))
		} else {
			h.log.Error(models.ErrMarshal(err, obj))
		}
		return
	}
}

// AdapterPingHandler is used to ping a given adapter
func (h *Handler) AdapterPingHandler(w http.ResponseWriter, req *http.Request, prefObj *models.Preference, _ *models.User, _ models.Provider) {
	// if req.Method != http.MethodGet {
	// 	w.WriteHeader(http.StatusNotFound)
	// 	return
	// }

	meshAdapters := prefObj.MeshAdapters
	if meshAdapters == nil {
		meshAdapters = []*models.Adapter{}
	}

	// adapterLoc := req.PostFormValue("adapter")
	rawAdapterLoc := req.URL.Query().Get("adapter")
	adapterLoc := helpers.NormalizeAdapterLocation(rawAdapterLoc)
	h.log.Debug("Adapter url to ping: ", adapterLoc)
	//logrus.Debug("Adapter url to ping: ", adapterLoc)

	aID := findAdapterIndex(meshAdapters, rawAdapterLoc)
	if aID < 0 {
		h.log.Error(ErrValidAdapter)
		writeMeshkitError(w, ErrValidAdapter, http.StatusBadRequest)
		return
	}

	mClient, err := meshes.CreateClient(req.Context(), meshAdapters[aID].Location)
	if err != nil {
		h.log.Error(ErrMeshClient)
		writeMeshkitError(w, ErrMeshClient, http.StatusInternalServerError)
		return
	}
	defer func() {
		_ = mClient.Close()
	}()
	_, err = mClient.MClient.MeshName(req.Context(), &meshes.MeshNameRequest{})
	if err != nil {
		h.log.Error(ErrMeshClient)
		writeMeshkitError(w, ErrMeshClient, http.StatusInternalServerError)
		return
	}

	writeJSONEmptyObject(w, http.StatusOK)
}

// MeshAdapterConfigHandler is used to persist adapter config
func (h *Handler) MeshAdapterConfigHandler(w http.ResponseWriter, req *http.Request, prefObj *models.Preference, user *models.User, provider models.Provider) {
	originalMeshAdapters := prefObj.MeshAdapters
	meshAdapters := originalMeshAdapters
	var adapterToAdd *models.Adapter
	var adapterToRemove *models.Adapter
	if meshAdapters == nil {
		meshAdapters = []*models.Adapter{}
	}
	var err error

	switch req.Method {
	case http.MethodPost:
		rawMeshLocationURL := req.FormValue("meshLocationURL")

		h.log.Debug("meshLocationURL: ", rawMeshLocationURL)
		if strings.TrimSpace(rawMeshLocationURL) == "" {
			h.log.Error(ErrAddAdapter)
			writeMeshkitError(w, ErrAddAdapter, http.StatusBadRequest)
			return
		}
		meshLocationURL, err := helpers.CanonicalizeAdapterLocation(rawMeshLocationURL)
		if err != nil {
			h.log.Error(ErrValidAdapter)
			writeMeshkitError(w, ErrValidAdapter, http.StatusBadRequest)
			return
		}
		meshAdapters, adapterToAdd, err = h.resolveAndAppendAdapter(req.Context(), meshAdapters, meshLocationURL)
		if err != nil {
			h.log.Error(ErrRetrieveData(err))
			writeMeshkitError(w, ErrRetrieveData(err), http.StatusInternalServerError)
			return // error is handled appropriately in the relevant method
		}
	case http.MethodDelete:
		adapterLoc := helpers.NormalizeAdapterLocation(req.URL.Query().Get("adapter"))
		for _, adapter := range meshAdapters {
			if helpers.NormalizeAdapterLocation(adapter.Location) == adapterLoc {
				adapterToRemove = adapter
				break
			}
		}
		meshAdapters, err = h.deleteAdapter(meshAdapters, w, req)
		if err != nil {
			return // error is handled appropriately in the relevant method
		}
	default:
		// Correct status is 405 (Method Not Allowed), not 404 — the
		// endpoint exists but the verb is wrong. Fixing alongside JSON.
		writeMeshkitError(w, ErrMethodNotAllowed(req.Method), http.StatusMethodNotAllowed)
		return
	}

	applyTrackerUpdate := func() {
		if h.config == nil || h.config.AdapterTracker == nil {
			return
		}
		if adapterToAdd != nil {
			h.config.AdapterTracker.AddAdapter(req.Context(), *adapterToAdd)
		}
		if adapterToRemove != nil {
			h.config.AdapterTracker.RemoveAdapter(req.Context(), *adapterToRemove)
		}
	}

	prefObj.MeshAdapters = meshAdapters
	err = provider.RecordPreferences(req, user.ID.String(), prefObj)
	if err != nil {
		var notQueuedErr *models.PreferenceSavedButRemoteSyncNotQueuedError
		if !errors.As(err, &notQueuedErr) {
			// The local preference write failed. Restore the original slice
			// and leave the runtime tracker unchanged.
			prefObj.MeshAdapters = originalMeshAdapters
			h.log.Error(ErrRecordPreferences(err))
			writeMeshkitError(w, ErrRecordPreferences(err), http.StatusInternalServerError)
			return
		}

		// The local preference write succeeded, even though remote sync
		// could not be queued. Keep the runtime tracker consistent with it.
		applyTrackerUpdate()
		h.log.Error(ErrRecordPreferences(err))
		if req.Method != http.MethodDelete {
			writeMeshkitError(w, ErrRecordPreferences(err), http.StatusServiceUnavailable)
			return
		}
	} else {
		applyTrackerUpdate()
	}

	err = json.NewEncoder(w).Encode(meshAdapters)
	if err != nil {
		obj := "data"
		// Streaming encode failure — log only.
		if isClientDisconnect(err) {
			h.log.Debug(models.ErrMarshal(err, obj))
		} else {
			h.log.Error(models.ErrMarshal(err, obj))
		}
		return
	}
}

func (h *Handler) addAdapter(ctx context.Context, meshAdapters []*models.Adapter, _ *models.Preference, meshLocationURL string, _ models.Provider) ([]*models.Adapter, error) {
	updatedAdapters, added, err := h.resolveAndAppendAdapter(ctx, meshAdapters, meshLocationURL)
	if err != nil {
		return updatedAdapters, err
	}
	if added != nil && h.config != nil && h.config.AdapterTracker != nil {
		h.config.AdapterTracker.AddAdapter(ctx, *added)
	}
	return updatedAdapters, nil
}

func (h *Handler) resolveAndAppendAdapter(ctx context.Context, meshAdapters []*models.Adapter, meshLocationURL string) ([]*models.Adapter, *models.Adapter, error) {
	canonicalTarget := helpers.NormalizeAdapterLocation(meshLocationURL)
	alreadyConfigured := false
	for _, adapter := range meshAdapters {
		if helpers.NormalizeAdapterLocation(adapter.Location) == canonicalTarget {
			alreadyConfigured = true
			break
		}
	}

	if alreadyConfigured {
		h.log.Debug("Adapter already configured...")
		return meshAdapters, nil, nil
	}
	mClient, err := meshes.CreateClient(ctx, meshLocationURL)
	if err != nil {
		// Caller decides how loudly to surface this. SessionSyncHandler probes
		// tracked adapters on every page load and these probes routinely fail
		// for stale or never-deployed adapters (e.g., the Meshery Playground),
		// which otherwise floods server logs with ERROR entries.
		//
		// Log both the raw transport `err` and the MeshKit error code so
		// operators can distinguish DNS resolution from TLS handshake from
		// dial timeout when troubleshooting, while still being able to grep
		// the stable error code for cross-referencing with docs or support
		// tickets. The wrapped ErrMeshClient is still what we return — the
		// public error shape stays unchanged.
		h.log.Debugf("adapter unreachable at %s (%s): %v", meshLocationURL, ErrMeshClientCode, err)
		return meshAdapters, nil, ErrMeshClient
	}
	h.log.Debug("created client for adapter: ", meshLocationURL)
	defer func() {
		_ = mClient.Close()
	}()
	respOps, err := mClient.MClient.SupportedOperations(ctx, &meshes.SupportedOperationsRequest{})
	if err != nil {
		h.log.Debugf("adapter %s did not return supported operations: %v", meshLocationURL, err)
		return meshAdapters, nil, err
	}
	h.log.Debug("retrieved supported ops for adapter: ", meshLocationURL)
	meshInfo, err := mClient.MClient.ComponentInfo(ctx, &meshes.ComponentInfoRequest{})
	if err != nil {
		h.log.Debugf("adapter %s did not return component info: %v", meshLocationURL, err)
		return meshAdapters, nil, err
	}
	h.log.Debug("retrieved name for adapter: ", meshLocationURL)
	result := &models.Adapter{
		Location:     meshLocationURL,
		Name:         meshInfo.Name,
		Version:      meshInfo.Version,
		GitCommitSHA: meshInfo.GitSha,
		Ops:          respOps.GetOps(),
	}

	meshAdapters = append(meshAdapters, result)
	return meshAdapters, result, nil
}

func (h *Handler) deleteAdapter(meshAdapters []*models.Adapter, w http.ResponseWriter, req *http.Request) ([]*models.Adapter, error) {
	adapterLoc := helpers.NormalizeAdapterLocation(req.URL.Query().Get("adapter"))
	h.log.Debug("URL of adapter to be removed: ", adapterLoc)

	adaptersLen := len(meshAdapters)

	aID := -1
	for i, ad := range meshAdapters {
		if adapterLoc == helpers.NormalizeAdapterLocation(ad.Location) {
			aID = i
		}
	}
	if aID < 0 {
		h.log.Error(ErrValidAdapter)
		writeMeshkitError(w, ErrValidAdapter, http.StatusBadRequest)
		return meshAdapters, ErrValidAdapter
	}

	newMeshAdapters := []*models.Adapter{}
	switch aID {
	case 0:
		newMeshAdapters = append(newMeshAdapters, meshAdapters[1:]...)

	case adaptersLen - 1:
		newMeshAdapters = append(newMeshAdapters, meshAdapters[:adaptersLen-1]...)

	default:
		newMeshAdapters = append(newMeshAdapters, meshAdapters[0:aID]...)
		newMeshAdapters = append(newMeshAdapters, meshAdapters[aID+1:]...)
	}
	logAdapters := func(label string, adapters []*models.Adapter) {
		b, err := json.Marshal(adapters)
		if err != nil {
			h.log.Debugf("%s: failed to marshal adapter list: %v", label, err)
			return
		}
		h.log.Debug(label+": ", string(b))
	}
	logAdapters("Old adapters", meshAdapters)
	logAdapters("New adapters", newMeshAdapters)
	return newMeshAdapters, nil
}

// parseDeleteOp parses the deleteOp form value as a boolean. Empty, "false",
// "0" and "off" mean apply; "on", "true" and "1" mean delete. Any other value
// is an error, so a typo can never silently become a delete operation.
func parseDeleteOp(value string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", "false", "0", "off":
		return false, nil
	case "on", "true", "1":
		return true, nil
	default:
		return false, ErrInvalidBoolQueryParam("deleteOp", value)
	}
}

// MeshOpsHandler is used to send operations to the adapters
func (h *Handler) MeshOpsHandler(w http.ResponseWriter, req *http.Request, prefObj *models.Preference, user *models.User, provider models.Provider) {
	// if req.Method != http.MethodPost {
	// 	w.WriteHeader(http.StatusNotFound)
	// 	return
	// }

	deleteOp, err := parseDeleteOp(req.PostFormValue("deleteOp"))
	if err != nil {
		h.log.Error(err)
		writeMeshkitError(w, err, http.StatusBadRequest)
		return
	}

	meshAdapters := prefObj.MeshAdapters
	if meshAdapters == nil {
		meshAdapters = []*models.Adapter{}
	}

	rawAdapterLoc := req.PostFormValue("adapter")
	adapterLoc := helpers.NormalizeAdapterLocation(rawAdapterLoc)
	h.log.Debug("Adapter URL to execute operations on: ", adapterLoc)

	aID := findAdapterIndex(meshAdapters, rawAdapterLoc)
	if aID < 0 {
		h.log.Error(ErrValidAdapter)
		writeMeshkitError(w, ErrValidAdapter, http.StatusBadRequest)
		return
	}

	opName := req.PostFormValue("query")
	customBody := req.PostFormValue("customBody")
	namespace := req.PostFormValue("namespace")
	version := req.PostFormValue("version")
	if namespace == "" {
		namespace = "default"
	}
	mk8sContexts, ok := req.Context().Value(models.KubeClustersKey).([]models.K8sContext)
	if !ok || len(mk8sContexts) == 0 {
		h.log.Error(ErrInvalidK8SConfigNil)
		writeMeshkitError(w, ErrInvalidK8SConfigNil, http.StatusBadRequest)
		return
	}
	var configs []string
	for _, c := range mk8sContexts {
		// Generate Kube Handler
		kc, err := c.GenerateKubeConfig()
		if err != nil {
			h.log.Error(ErrInvalidKubeConfig(err, c.Name))
			writeMeshkitError(w, ErrInvalidKubeConfig(err, c.Name), http.StatusBadRequest)
			return
		}
		configs = append(configs, string(kc))
	}
	mClient, err := meshes.CreateClient(req.Context(), meshAdapters[aID].Location)
	if err != nil {
		h.log.Error(ErrMeshClient)
		writeMeshkitError(w, ErrMeshClient, http.StatusInternalServerError)
		return
	}
	defer func() {
		_ = mClient.Close()
	}()
	operationID, err := uuid.NewV4()

	if err != nil {
		h.log.Error(ErrGenerateUUID(err))
		writeMeshkitError(w, ErrGenerateUUID(err), http.StatusInternalServerError)
		return
	}
	token, _ := req.Context().Value(models.TokenCtxKey).(string)
	// Record the owner and start listening first: the adapter may send the
	// operation's events before ApplyOperation returns.
	h.adapterOperations.record(operationID.String(), adapterOperationOwner{
		userID:   user.ID.String(),
		location: meshAdapters[aID].Location,
		provider: provider,
		token:    token,
	})
	// Without a listener the result would be lost, so don't start the operation.
	if err := h.listenForAdapterResults(req.Context(), meshAdapters[aID].Location); err != nil {
		h.adapterOperations.forget(operationID.String())
		h.log.Error(ErrApplyChange(err))
		writeMeshkitError(w, ErrApplyChange(err), http.StatusInternalServerError)
		return
	}
	_, err = mClient.MClient.ApplyOperation(req.Context(), &meshes.ApplyRuleRequest{
		OperationId: operationID.String(),
		OpName:      opName,
		Username:    user.ID.String(),
		Namespace:   namespace,
		CustomBody:  customBody,
		DeleteOp:    deleteOp,
		KubeConfigs: configs,
		Version:     version,
	})
	if err != nil {
		h.adapterOperations.forget(operationID.String())
		h.log.Error(ErrApplyChange(err))
		writeMeshkitError(w, ErrApplyChange(err), http.StatusInternalServerError)
		return
	}

	// Return the operation ID, so a client can pick its own operation's events
	// out of the event stream.
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(adapterOperationResponse{OperationID: operationID.String()}); err != nil {
		h.log.Error(ErrEncodeResponse(err))
	}
}

// findAdapterIndex returns the index of the adapter matching rawLoc.
// It prefers an exact match and falls back to the first normalized match.
func findAdapterIndex(meshAdapters []*models.Adapter, rawLoc string) int {
	normalizedTarget := helpers.NormalizeAdapterLocation(rawLoc)
	normalizedIdx := -1
	for i, ad := range meshAdapters {
		if ad.Location == rawLoc {
			return i
		}
		if normalizedIdx < 0 && helpers.NormalizeAdapterLocation(ad.Location) == normalizedTarget {
			normalizedIdx = i
		}
	}
	return normalizedIdx
}

// adapterOperationResponse is the response to POST /api/system/adapter/operation.
type adapterOperationResponse struct {
	OperationID string `json:"operationId"`
}
