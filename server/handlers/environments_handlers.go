package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/gofrs/uuid"

	"github.com/meshery/meshery/server/models"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/schemas/models/v1beta3/environment"
	"gorm.io/gorm"
)

// environmentPayloadWire is a handler-local dual-accept wrapper around
// environment.EnvironmentPayload (now v1beta3, canonical camelCase). The
// canonical wire form emits `organizationId`; the legacy `organization_id`
// spelling is still accepted for the Phase 2 deprecation window so any
// unmigrated client (e.g. mesheryctl) keeps working. Go's encoding/json
// case-insensitive tag fallback does NOT match across an underscore
// boundary, so the legacy spelling cannot simply piggy-back on the
// canonical tag. Canonical wins when both are present. Retire once every
// known consumer is on the canonical spelling.
type environmentPayloadWire struct {
	environment.EnvironmentPayload
}

func (p *environmentPayloadWire) UnmarshalJSON(data []byte) error {
	type alias environment.EnvironmentPayload
	aux := struct {
		*alias
		OrgIdCamel *uuid.UUID `json:"organizationId,omitempty"`
		OrgIdSnake *uuid.UUID `json:"organization_id,omitempty"`
	}{alias: (*alias)(&p.EnvironmentPayload)}

	// Zero OrgID so a reused receiver does not carry stale data when the
	// next payload omits both spellings.
	p.OrgID = uuid.UUID{}

	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	// Canonical wins when both are supplied.
	switch {
	case aux.OrgIdCamel != nil:
		p.OrgID = *aux.OrgIdCamel
	case aux.OrgIdSnake != nil:
		p.OrgID = *aux.OrgIdSnake
	}
	return nil
}

func (h *Handler) GetEnvironments(w http.ResponseWriter, req *http.Request, _ *models.Preference, _ *models.User, provider models.Provider) {
	token, ok := req.Context().Value(models.TokenCtxKey).(string)
	if !ok {
		writeMeshkitError(w, ErrFetchToken(fmt.Errorf("token not found in request context")), http.StatusInternalServerError)
		return
	}

	if provider == nil {
		nilProviderErr := ErrNilProvider()
		if h != nil && h.log != nil {
			h.log.Error(nilProviderErr)
		}
		writeMeshkitError(w, nilProviderErr, http.StatusInternalServerError)
		return
	}

	q := req.URL.Query()

	orgID := q.Get("orgId")
	if orgID == "" {
		if h != nil && h.log != nil {
			h.log.Error(errors.New("orgId is required"))
		}
		writeJSONError(w, "orgId is required", http.StatusBadRequest)
		return
	}
	resp, err := provider.GetEnvironments(token, q.Get("page"), q.Get("pagesize"), q.Get("search"), q.Get("order"), q.Get("filter"), orgID)
	if err != nil {
		if isPaginationError(err) {
			writeMeshkitError(w, err, http.StatusBadRequest)
			return
		}
		handlerErr := ErrGetEnvironments(err)
		if h != nil && h.log != nil {
			h.log.Error(handlerErr)
		}
		writeMeshkitError(w, handlerErr, providerStatus(err))
		return
	}

	w.Header().Set("Content-Type", "application/json")
	if _, err := fmt.Fprint(w, string(resp)); err != nil {
		if h != nil && h.log != nil {
			h.log.Error(err)
		}
	}
}

// isNotFoundError reports whether err represents a missing record, either by
// MeshKit error code, raw GORM ErrRecordNotFound, or HTTP 404 provider status.
func isNotFoundError(err error, status int) bool {
	return meshkiterrors.GetCode(err) == models.ErrResultNotFoundCode ||
		errors.Is(err, gorm.ErrRecordNotFound) ||
		status == http.StatusNotFound
}

func (h *Handler) GetEnvironmentByIDHandler(w http.ResponseWriter, r *http.Request, _ *models.Preference, _ *models.User, provider models.Provider) {
	environmentID, ok := h.requirePathUUID(w, r, "id")
	if !ok {
		return
	}

	if provider == nil {
		nilProviderErr := ErrNilProvider()
		if h != nil && h.log != nil {
			h.log.Error(nilProviderErr)
		}
		writeMeshkitError(w, nilProviderErr, http.StatusInternalServerError)
		return
	}

	q := r.URL.Query()
	orgID := q.Get("orgId")
	if orgID == "" {
		if h != nil && h.log != nil {
			h.log.Error(errors.New("orgId is required"))
		}
		writeJSONError(w, "orgId is required", http.StatusBadRequest)
		return
	}
	resp, err := provider.GetEnvironmentByID(r, environmentID, orgID)
	if err != nil {
		handlerErr := ErrGetEnvironment(err)
		if h != nil && h.log != nil {
			h.log.Error(handlerErr)
		}
		status := providerStatus(err)
		if isNotFoundError(err, status) {
			writeMeshkitError(w, handlerErr, http.StatusNotFound)
			return
		}
		writeMeshkitError(w, handlerErr, status)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	if _, err := fmt.Fprint(w, string(resp)); err != nil {
		if h != nil && h.log != nil {
			h.log.Error(err)
		}
	}
}

func (h *Handler) SaveEnvironment(w http.ResponseWriter, req *http.Request, _ *models.Preference, user *models.User, provider models.Provider) {
	if provider == nil {
		nilProviderErr := ErrNilProvider()
		if h != nil && h.log != nil {
			h.log.Error(nilProviderErr)
		}
		writeMeshkitError(w, nilProviderErr, http.StatusInternalServerError)
		return
	}

	bd, err := io.ReadAll(req.Body)
	if err != nil {
		if h != nil && h.log != nil {
			h.log.Error(ErrRequestBody(err))
		}
		writeMeshkitError(w, ErrRequestBody(err), http.StatusInternalServerError)
		return
	}

	wire := environmentPayloadWire{}
	err = json.Unmarshal(bd, &wire)
	obj := "environment"

	if err != nil {
		if h != nil && h.log != nil {
			h.log.Error(models.ErrUnmarshal(err, obj))
		}
		writeMeshkitError(w, models.ErrUnmarshal(err, obj), http.StatusInternalServerError)
		return
	}

	environment := wire.EnvironmentPayload
	resp, err := provider.SaveEnvironment(req, &environment, "", false)
	if err != nil {
		handlerErr := ErrSaveEnvironment(err)
		if h != nil && h.log != nil {
			h.log.Error(handlerErr)
		}
		writeMeshkitError(w, handlerErr, providerStatus(err))
		return
	}

	description := fmt.Sprintf("Environment %s created.", environment.Name)

	if h != nil && h.log != nil {
		h.log.Info(description)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	if _, err := fmt.Fprint(w, string(resp)); err != nil {
		if h != nil && h.log != nil {
			h.log.Error(err)
		}
	}
}

func (h *Handler) DeleteEnvironmentHandler(w http.ResponseWriter, r *http.Request, _ *models.Preference, _ *models.User, provider models.Provider) {
	environmentID, ok := h.requirePathUUID(w, r, "id")
	if !ok {
		return
	}

	if provider == nil {
		nilProviderErr := ErrNilProvider()
		if h != nil && h.log != nil {
			h.log.Error(nilProviderErr)
		}
		writeMeshkitError(w, nilProviderErr, http.StatusInternalServerError)
		return
	}

	resp, err := provider.DeleteEnvironment(r, environmentID)
	if err != nil {
		handlerErr := ErrDeleteEnvironment(err)
		if h != nil && h.log != nil {
			h.log.Error(handlerErr)
		}
		status := providerStatus(err)
		if isNotFoundError(err, status) {
			writeMeshkitError(w, handlerErr, http.StatusNotFound)
			return
		}
		writeMeshkitError(w, handlerErr, status)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	if _, err := fmt.Fprint(w, string(resp)); err != nil {
		if h != nil && h.log != nil {
			h.log.Error(err)
		}
	}
}

func (h *Handler) UpdateEnvironmentHandler(w http.ResponseWriter, req *http.Request, _ *models.Preference, user *models.User, provider models.Provider) {
	environmentID, ok := h.requirePathUUID(w, req, "id")
	if !ok {
		return
	}

	if provider == nil {
		nilProviderErr := ErrNilProvider()
		if h != nil && h.log != nil {
			h.log.Error(nilProviderErr)
		}
		writeMeshkitError(w, nilProviderErr, http.StatusInternalServerError)
		return
	}

	bd, err := io.ReadAll(req.Body)
	if err != nil {
		if h != nil && h.log != nil {
			h.log.Error(ErrRequestBody(err))
		}
		writeMeshkitError(w, ErrRequestBody(err), http.StatusInternalServerError)
		return
	}

	wire := environmentPayloadWire{}
	err = json.Unmarshal(bd, &wire)
	obj := "environment"

	if err != nil {
		if h != nil && h.log != nil {
			h.log.Error(models.ErrUnmarshal(err, obj))
		}
		writeMeshkitError(w, models.ErrUnmarshal(err, obj), http.StatusInternalServerError)
		return
	}

	environment := wire.EnvironmentPayload
	resp, err := provider.UpdateEnvironment(req, &environment, environmentID)
	if err != nil {
		handlerErr := ErrUpdateEnvironment(err)
		if h != nil && h.log != nil {
			h.log.Error(handlerErr)
		}
		status := providerStatus(err)
		if isNotFoundError(err, status) {
			writeMeshkitError(w, handlerErr, http.StatusNotFound)
			return
		}
		writeMeshkitError(w, handlerErr, status)
		return
	}

	respJSON, err := json.Marshal(resp)
	if err != nil {
		marshalErr := models.ErrMarshal(err, "environment update response")
		if h != nil && h.log != nil {
			h.log.Error(marshalErr)
		}
		writeMeshkitError(w, marshalErr, http.StatusInternalServerError)
		return
	}
	description := fmt.Sprintf("Environment %s updated.", environment.Name)
	if h != nil && h.log != nil {
		h.log.Info(description)
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	if _, err = w.Write(respJSON); err != nil {
		// Headers already committed; log only. Writing another body would corrupt the stream.
		if h != nil && h.log != nil {
			h.log.Error(err)
		}
		return
	}
}

func (h *Handler) AddConnectionToEnvironmentHandler(w http.ResponseWriter, r *http.Request, _ *models.Preference, _ *models.User, provider models.Provider) {
	environmentID, ok := h.requirePathUUID(w, r, "environmentID")
	if !ok {
		return
	}
	connectionID, ok := h.requirePathUUID(w, r, "connectionID")
	if !ok {
		return
	}

	if provider == nil {
		nilProviderErr := ErrNilProvider()
		if h != nil && h.log != nil {
			h.log.Error(nilProviderErr)
		}
		writeMeshkitError(w, nilProviderErr, http.StatusInternalServerError)
		return
	}

	resp, err := provider.AddConnectionToEnvironment(r, environmentID, connectionID)
	if err != nil {
		handlerErr := ErrEnvironmentConnection(err, "assign connection to")
		if h != nil && h.log != nil {
			h.log.Error(handlerErr)
		}
		writeMeshkitError(w, handlerErr, providerStatus(err))
		return
	}

	w.Header().Set("Content-Type", "application/json")
	if _, err := fmt.Fprint(w, string(resp)); err != nil {
		if h != nil && h.log != nil {
			h.log.Error(err)
		}
	}
}

func (h *Handler) RemoveConnectionFromEnvironmentHandler(w http.ResponseWriter, r *http.Request, _ *models.Preference, _ *models.User, provider models.Provider) {
	environmentID, ok := h.requirePathUUID(w, r, "environmentID")
	if !ok {
		return
	}
	connectionID, ok := h.requirePathUUID(w, r, "connectionID")
	if !ok {
		return
	}

	if provider == nil {
		nilProviderErr := ErrNilProvider()
		if h != nil && h.log != nil {
			h.log.Error(nilProviderErr)
		}
		writeMeshkitError(w, nilProviderErr, http.StatusInternalServerError)
		return
	}

	resp, err := provider.RemoveConnectionFromEnvironment(r, environmentID, connectionID)
	if err != nil {
		handlerErr := ErrEnvironmentConnection(err, "remove connection from")
		if h != nil && h.log != nil {
			h.log.Error(handlerErr)
		}
		writeMeshkitError(w, handlerErr, providerStatus(err))
		return
	}

	w.Header().Set("Content-Type", "application/json")
	if _, err := fmt.Fprint(w, string(resp)); err != nil {
		if h != nil && h.log != nil {
			h.log.Error(err)
		}
	}
}

func (h *Handler) GetConnectionsOfEnvironmentHandler(w http.ResponseWriter, r *http.Request, _ *models.Preference, _ *models.User, provider models.Provider) {
	environmentID, ok := h.requirePathUUID(w, r, "environmentID")
	if !ok {
		return
	}

	if provider == nil {
		nilProviderErr := ErrNilProvider()
		if h != nil && h.log != nil {
			h.log.Error(nilProviderErr)
		}
		writeMeshkitError(w, nilProviderErr, http.StatusInternalServerError)
		return
	}

	q := r.URL.Query()
	resp, err := provider.GetConnectionsOfEnvironment(r, environmentID, q.Get("page"), q.Get("pagesize"), q.Get("search"), q.Get("order"), q.Get("filter"))
	if err != nil {
		if isPaginationError(err) {
			writeMeshkitError(w, err, http.StatusBadRequest)
			return
		}
		handlerErr := ErrEnvironmentConnection(err, "list the connections of")
		if h != nil && h.log != nil {
			h.log.Error(handlerErr)
		}
		writeMeshkitError(w, handlerErr, providerStatus(err))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if _, err := fmt.Fprint(w, string(resp)); err != nil {
		if h != nil && h.log != nil {
			h.log.Error(err)
		}
	}
}
