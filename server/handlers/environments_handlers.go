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

// errInvalidEnvironmentPurpose marks a rejected `purpose` value during JSON
// decoding so SaveEnvironment and UpdateEnvironmentHandler can map it to HTTP
// 400 (ErrInvalidEnvironmentPurpose) instead of HTTP 500 (ErrUnmarshal).
var errInvalidEnvironmentPurpose = errors.New("invalid environment purpose")

func (p *environmentPayloadWire) UnmarshalJSON(data []byte) error {
	type alias environment.EnvironmentPayload
	aux := struct {
		*alias
		OrgIdCamel *uuid.UUID `json:"organizationId,omitempty"`
		OrgIdSnake *uuid.UUID `json:"organization_id,omitempty"`
		PurposeRaw *string    `json:"purpose,omitempty"`
	}{alias: (*alias)(&p.EnvironmentPayload)}

	// Zero OrgID so a reused receiver does not carry stale data when the
	// next payload omits both spellings.
	p.OrgID = uuid.UUID{}
	p.Purpose = nil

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
	if aux.PurposeRaw != nil {
		purpose := environment.EnvironmentPayloadPurpose(*aux.PurposeRaw)
		if !purpose.IsClientSettable() {
			return fmt.Errorf("%w: invalid purpose %q: only %q is allowed", errInvalidEnvironmentPurpose, *aux.PurposeRaw, environment.EnvironmentPayloadPurposeUser)
		}
		p.Purpose = &purpose
	}
	return nil
}

func (h *Handler) GetEnvironments(w http.ResponseWriter, req *http.Request, _ *models.Preference, _ *models.User, provider models.Provider) {
	token, ok := req.Context().Value(models.TokenCtxKey).(string)
	if !ok {
		writeMeshkitError(w, ErrFetchToken(fmt.Errorf("token not found in request context")), http.StatusInternalServerError)
		return
	}

	q := req.URL.Query()

	orgID := q.Get("orgId")
	if orgID == "" {
		h.log.Error(errors.New("orgId is required"))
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
		h.log.Error(handlerErr)
		writeMeshkitError(w, handlerErr, providerStatus(err))
		return
	}

	w.Header().Set("Content-Type", "application/json")
	if _, err := fmt.Fprint(w, string(resp)); err != nil {
		h.log.Error(err)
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
	q := r.URL.Query()
	orgID := q.Get("orgId")
	if orgID == "" {
		h.log.Error(errors.New("orgId is required"))
		writeJSONError(w, "orgId is required", http.StatusBadRequest)
		return
	}
	resp, err := provider.GetEnvironmentByID(r, environmentID, orgID)
	if err != nil {
		handlerErr := ErrGetEnvironment(err)
		h.log.Error(handlerErr)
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
		h.log.Error(err)
	}
}

func (h *Handler) SaveEnvironment(w http.ResponseWriter, req *http.Request, _ *models.Preference, user *models.User, provider models.Provider) {
	bd, err := io.ReadAll(req.Body)
	if err != nil {
		h.log.Error(ErrRequestBody(err))
		writeMeshkitError(w, ErrRequestBody(err), http.StatusInternalServerError)
		return
	}

	wire := environmentPayloadWire{}
	err = json.Unmarshal(bd, &wire)
	obj := "environment"

	if err != nil {
		if errors.Is(err, errInvalidEnvironmentPurpose) {
			purposeErr := ErrInvalidEnvironmentPurpose(err)
			h.log.Error(purposeErr)
			writeMeshkitError(w, purposeErr, http.StatusBadRequest)
			return
		}
		h.log.Error(models.ErrUnmarshal(err, obj))
		writeMeshkitError(w, models.ErrUnmarshal(err, obj), http.StatusInternalServerError)
		return
	}

	envPayload := wire.EnvironmentPayload
	if envPayload.Purpose == nil {
		defaultPurpose := environment.EnvironmentPayloadPurposeUser
		envPayload.Purpose = &defaultPurpose
	}
	resp, err := provider.SaveEnvironment(req, &envPayload, "", false)
	if err != nil {
		handlerErr := ErrSaveEnvironment(err)
		h.log.Error(handlerErr)
		writeMeshkitError(w, handlerErr, providerStatus(err))
		return
	}

	description := fmt.Sprintf("Environment %s created.", envPayload.Name)

	h.log.Info(description)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	if _, err := fmt.Fprint(w, string(resp)); err != nil {
		h.log.Error(err)
	}
}

func (h *Handler) DeleteEnvironmentHandler(w http.ResponseWriter, r *http.Request, _ *models.Preference, _ *models.User, provider models.Provider) {
	environmentID, ok := h.requirePathUUID(w, r, "id")
	if !ok {
		return
	}
	resp, err := provider.DeleteEnvironment(r, environmentID)
	if err != nil {
		handlerErr := ErrDeleteEnvironment(err)
		h.log.Error(handlerErr)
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
		h.log.Error(err)
	}
}

func (h *Handler) UpdateEnvironmentHandler(w http.ResponseWriter, req *http.Request, _ *models.Preference, user *models.User, provider models.Provider) {
	environmentID, ok := h.requirePathUUID(w, req, "id")
	if !ok {
		return
	}
	bd, err := io.ReadAll(req.Body)
	if err != nil {
		h.log.Error(ErrRequestBody(err))
		writeMeshkitError(w, ErrRequestBody(err), http.StatusInternalServerError)
		return
	}

	wire := environmentPayloadWire{}
	err = json.Unmarshal(bd, &wire)
	obj := "environment"

	if err != nil {
		if errors.Is(err, errInvalidEnvironmentPurpose) {
			purposeErr := ErrInvalidEnvironmentPurpose(err)
			h.log.Error(purposeErr)
			writeMeshkitError(w, purposeErr, http.StatusBadRequest)
			return
		}
		h.log.Error(models.ErrUnmarshal(err, obj))
		writeMeshkitError(w, models.ErrUnmarshal(err, obj), http.StatusInternalServerError)
		return
	}

	envPayload := wire.EnvironmentPayload
	resp, err := provider.UpdateEnvironment(req, &envPayload, environmentID)
	if err != nil {
		handlerErr := ErrUpdateEnvironment(err)
		h.log.Error(handlerErr)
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
		h.log.Error(marshalErr)
		writeMeshkitError(w, marshalErr, http.StatusInternalServerError)
		return
	}
	description := fmt.Sprintf("Environment %s updated.", envPayload.Name)
	h.log.Info(description)

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	if _, err = w.Write(respJSON); err != nil {
		// Headers already committed; log only. Writing another body would corrupt the stream.
		h.log.Error(err)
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
	resp, err := provider.AddConnectionToEnvironment(r, environmentID, connectionID)
	if err != nil {
		handlerErr := ErrEnvironmentConnection(err, "assign connection to")
		h.log.Error(handlerErr)
		writeMeshkitError(w, handlerErr, providerStatus(err))
		return
	}

	w.Header().Set("Content-Type", "application/json")
	if _, err := fmt.Fprint(w, string(resp)); err != nil {
		h.log.Error(err)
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
	resp, err := provider.RemoveConnectionFromEnvironment(r, environmentID, connectionID)
	if err != nil {
		handlerErr := ErrEnvironmentConnection(err, "remove connection from")
		h.log.Error(handlerErr)
		writeMeshkitError(w, handlerErr, providerStatus(err))
		return
	}

	w.Header().Set("Content-Type", "application/json")
	if _, err := fmt.Fprint(w, string(resp)); err != nil {
		h.log.Error(err)
	}
}

func (h *Handler) GetConnectionsOfEnvironmentHandler(w http.ResponseWriter, r *http.Request, _ *models.Preference, _ *models.User, provider models.Provider) {
	environmentID, ok := h.requirePathUUID(w, r, "environmentID")
	if !ok {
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
		h.log.Error(handlerErr)
		writeMeshkitError(w, handlerErr, providerStatus(err))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if _, err := fmt.Fprint(w, string(resp)); err != nil {
		h.log.Error(err)
	}
}
