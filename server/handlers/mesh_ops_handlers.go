// Package handlers :  collection of handlers (aka "HTTP middleware")
package handlers

import (
	"context"
	"encoding/gob"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/meshes"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/models/events"
	"github.com/spf13/viper"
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
	adapterLoc := req.URL.Query().Get("adapter")
	h.log.Debug("Adapter url to ping: ", adapterLoc)
	//logrus.Debug("Adapter url to ping: ", adapterLoc)

	aID := -1
	for i, ad := range meshAdapters {
		if adapterLoc == ad.Location {
			aID = i
		}
	}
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
	meshAdapters := prefObj.MeshAdapters
	if meshAdapters == nil {
		meshAdapters = []*models.Adapter{}
	}
	var err error

	switch req.Method {
	case http.MethodPost:
		meshLocationURL := req.FormValue("meshLocationURL")

		h.log.Debug("meshLocationURL: ", meshLocationURL)
		if strings.TrimSpace(meshLocationURL) == "" {
			h.log.Error(ErrAddAdapter)
			writeMeshkitError(w, ErrAddAdapter, http.StatusBadRequest)
			return
		}
		meshAdapters, err = h.addAdapter(req.Context(), meshAdapters, prefObj, meshLocationURL, provider)
		if err != nil {
			// The event gets the same MeshKit error as the response: a raw gRPC
			// status error serializes to an empty object and loses the reason.
			retrieveErr := ErrRetrieveData(err)
			h.publishAdapterFailure(req, provider, user, "connect", fmt.Sprintf("Unable to connect the adapter at %s", meshLocationURL), retrieveErr)
			h.log.Error(retrieveErr)
			writeMeshkitError(w, retrieveErr, http.StatusInternalServerError)
			return // error is handled appropriately in the relevant method
		}
	case http.MethodDelete:
		meshAdapters, err = h.deleteAdapter(meshAdapters, w, req)
		if err != nil {
			h.publishAdapterFailure(req, provider, user, "disconnect", fmt.Sprintf("Unable to disconnect the adapter at %s", req.URL.Query().Get("adapter")), err)
			return // error is handled appropriately in the relevant method
		}
	default:
		// Correct status is 405 (Method Not Allowed), not 404 — the
		// endpoint exists but the verb is wrong. Fixing alongside JSON.
		writeMeshkitError(w, ErrMethodNotAllowed(req.Method), http.StatusMethodNotAllowed)
		return
	}

	prefObj.MeshAdapters = meshAdapters
	err = provider.RecordPreferences(req, user.ID.String(), prefObj)
	if err != nil {
		recordErr := ErrRecordPreferences(err)
		// The adapter was already added to or removed from the tracker, but the
		// request still fails, so it is recorded like any other failed action.
		if req.Method == http.MethodPost {
			h.publishAdapterFailure(req, provider, user, "connect", fmt.Sprintf("Unable to save the adapter at %s", req.FormValue("meshLocationURL")), recordErr)
		} else {
			h.publishAdapterFailure(req, provider, user, "disconnect", fmt.Sprintf("Unable to save the removal of the adapter at %s", req.URL.Query().Get("adapter")), recordErr)
		}
		h.log.Error(recordErr)
		writeMeshkitError(w, recordErr, http.StatusInternalServerError)
		return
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

// publishAdapterFailure records a failed adapter action as an error event, so it
// reaches the user's notification center instead of only the HTTP response.
func (h *Handler) publishAdapterFailure(req *http.Request, provider models.Provider, user *models.User, action, description string, err error) {
	if provider == nil || user == nil {
		return
	}
	token, tokenErr := provider.GetProviderToken(req)
	if tokenErr != nil {
		h.log.Debugf("not recording adapter %s failure: %v", action, tokenErr)
		return
	}
	systemID := uuid.Nil
	if h.SystemID != nil {
		systemID = *h.SystemID
	}
	event := models.AttachEventError(events.NewEvent().
		ActedUpon(user.ID).
		FromOwner(user.ID).
		FromSystem(systemID).
		WithCategory("adapter").
		WithAction(action).
		WithSeverity(events.Error).
		WithDescription(description), err, h.log).Build()
	h.persistAndPublish(provider, token, user.ID, event)
}

func (h *Handler) addAdapter(ctx context.Context, meshAdapters []*models.Adapter, _ *models.Preference, meshLocationURL string, _ models.Provider) ([]*models.Adapter, error) {
	alreadyConfigured := false
	for _, adapter := range meshAdapters {
		if adapter.Location == meshLocationURL {
			alreadyConfigured = true
			break
		}
	}

	if alreadyConfigured {
		h.log.Debug("Adapter already configured...")
		return meshAdapters, nil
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
		return meshAdapters, ErrMeshClient
	}
	h.log.Debug("created client for adapter: ", meshLocationURL)
	defer func() {
		_ = mClient.Close()
	}()
	respOps, err := mClient.MClient.SupportedOperations(ctx, &meshes.SupportedOperationsRequest{})
	if err != nil {
		h.log.Debugf("adapter %s did not return supported operations: %v", meshLocationURL, err)
		return meshAdapters, err
	}
	h.log.Debug("retrieved supported ops for adapter: ", meshLocationURL)
	meshInfo, err := mClient.MClient.ComponentInfo(ctx, &meshes.ComponentInfoRequest{})
	if err != nil {
		h.log.Debugf("adapter %s did not return component info: %v", meshLocationURL, err)
		return meshAdapters, err
	}
	h.log.Debug("retrieved name for adapter: ", meshLocationURL)
	result := &models.Adapter{
		Location:     meshLocationURL,
		Name:         meshInfo.Name,
		Version:      meshInfo.Version,
		GitCommitSHA: meshInfo.GitSha,
		Ops:          respOps.GetOps(),
	}

	h.config.AdapterTracker.AddAdapter(ctx, *result)
	meshAdapters = append(meshAdapters, result)
	return meshAdapters, nil
}

func (h *Handler) deleteAdapter(meshAdapters []*models.Adapter, w http.ResponseWriter, req *http.Request) ([]*models.Adapter, error) {
	adapterLoc := req.URL.Query().Get("adapter")
	h.log.Debug("URL of adapter to be removed: ", adapterLoc)

	adaptersLen := len(meshAdapters)

	aID := -1
	for i, ad := range meshAdapters {
		if adapterLoc == ad.Location {
			aID = i
		}
	}
	if aID < 0 {
		h.log.Error(ErrValidAdapter)
		writeMeshkitError(w, ErrValidAdapter, http.StatusBadRequest)
		return meshAdapters, ErrValidAdapter
	}

	if h.config != nil && h.config.AdapterTracker != nil {
		h.config.AdapterTracker.RemoveAdapter(req.Context(), *meshAdapters[aID])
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
	b, _ := json.Marshal(meshAdapters)
	h.log.Debug("Old adapters: ", b)
	b, _ = json.Marshal(newMeshAdapters)
	h.log.Debug("New adapters: ", b)
	return newMeshAdapters, nil
}

// MeshOpsHandler is used to send operations to the adapters
func (h *Handler) MeshOpsHandler(w http.ResponseWriter, req *http.Request, prefObj *models.Preference, user *models.User, provider models.Provider) {
	// if req.Method != http.MethodPost {
	// 	w.WriteHeader(http.StatusNotFound)
	// 	return
	// }

	if provider.GetProviderType() == models.RemoteProviderType {
		token, err := provider.GetProviderToken(req)

		if err == nil {
			viper.SetDefault("opt-token", token)
		}
	}

	meshAdapters := prefObj.MeshAdapters
	if meshAdapters == nil {
		meshAdapters = []*models.Adapter{}
	}

	adapterLoc := req.PostFormValue("adapter")
	h.log.Debug("Adapter URL to execute operations on: ", adapterLoc)

	aID := -1
	for i, ad := range meshAdapters {
		if adapterLoc == ad.Location {
			aID = i
		}
	}
	if aID < 0 {
		h.log.Error(ErrValidAdapter)
		writeMeshkitError(w, ErrValidAdapter, http.StatusBadRequest)
		return
	}

	opName := req.PostFormValue("query")
	customBody := req.PostFormValue("customBody")
	namespace := req.PostFormValue("namespace")
	deleteOp := req.PostFormValue("deleteOp")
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
	// Record the owner first: the adapter may send the operation's events
	// before ApplyOperation returns.
	h.adapterOperations.record(operationID.String(), user.ID.String())
	_, err = mClient.MClient.ApplyOperation(req.Context(), &meshes.ApplyRuleRequest{
		OperationId: operationID.String(),
		OpName:      opName,
		Username:    user.ID.String(),
		Namespace:   namespace,
		CustomBody:  customBody,
		DeleteOp:    (deleteOp != ""),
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

// adapterOperationResponse is the response to POST /api/system/adapter/operation.
type adapterOperationResponse struct {
	OperationID string `json:"operationId"`
}
