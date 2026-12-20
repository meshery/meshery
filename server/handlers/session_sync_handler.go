package handlers

import (
	"net/http"
	"time"

	"encoding/json"

	"github.com/meshery/meshery/server/models"
)

type SessionSyncData struct {
	*models.Preference `json:",inline"`
	K8sConfigs         []SessionSyncDataK8sConfig `json:"k8sConfig,omitempty"`
}

type SessionSyncDataK8sConfig struct {
	ContextID         string     `json:"id,omitempty"`
	ContextName       string     `json:"name,omitempty"`
	ClusterConfigured bool       `json:"clusterConfigured,omitempty"`
	ConfiguredServer  string     `json:"server,omitempty"`
	ClusterID         string     `json:"clusterId,omitempty"`
	CreatedAt         *time.Time `json:"createdAt,omitempty"`
	UpdatedAt         *time.Time `json:"updatedAt,omitempty"`
}

// SessionSyncHandler is used to send session data to the UI for initial sync
func (h *Handler) SessionSyncHandler(w http.ResponseWriter, req *http.Request, prefObj *models.Preference, user *models.User, provider models.Provider) {
	// if req.Method != http.MethodGet {
	// 	w.WriteHeader(http.StatusNotFound)
	// 	return
	// }

	// To get fresh copy of User
	_, _ = provider.GetUserDetails(req)

	meshAdapters := []*models.Adapter{}

	adapters := h.config.AdapterTracker.GetAdapters(req.Context())

	for _, adapter := range adapters {
		meshAdapters, _ = h.addAdapter(req.Context(), meshAdapters, prefObj, adapter.Location, provider)
	}
	h.log.Debug("final list of active adapters: ", meshAdapters)
	prefObj.MeshAdapters = meshAdapters
	respPref := prefObj
	err := provider.RecordPreferences(req, user.ID.String(), prefObj)
	if err != nil { // ignoring errors in this context
		h.log.Error(ErrSaveSession(err))
	} else {
		updated := *prefObj
		updated.UpdatedAt = time.Now()
		respPref = &updated
	}
	s := []SessionSyncDataK8sConfig{}
	k8scontexts, ok := req.Context().Value(models.AllKubeClusterKey).([]*models.K8sContext)
	if ok {
		for _, k8scontext := range k8scontexts {
			if k8scontext == nil {
				continue
			}
			var cid string
			if k8scontext.KubernetesServerID != nil {
				cid = k8scontext.KubernetesServerID.String()
			}
			s = append(s, SessionSyncDataK8sConfig{
				ContextID:         k8scontext.ID,
				ContextName:       k8scontext.Name,
				ClusterConfigured: true,
				ClusterID:         cid,
				ConfiguredServer:  k8scontext.Server,
				CreatedAt:         k8scontext.CreatedAt,
				UpdatedAt:         k8scontext.UpdatedAt,
			})
		}
	}
	data := SessionSyncData{
		Preference: respPref,
		K8sConfigs: s,
	}

	// Marshal before touching the response so an encoding failure can still be
	// reported as a structured error instead of a committed 200 JSON header
	// followed by a truncated body and an error payload.
	body, err := json.Marshal(data)
	if err != nil {
		obj := "user config data"
		h.log.Error(models.ErrMarshal(err, obj))
		writeMeshkitError(w, models.ErrMarshal(err, obj), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	// The status line is sent once Write is called, so a write error is a
	// transport failure that can only be logged, not answered.
	if _, writeErr := w.Write(body); writeErr != nil && h.log != nil {
		h.log.Error(ErrWriteResponse(writeErr))
	}
}
