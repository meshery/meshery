package handlers

import (
	"encoding/json"
	stderrors "errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshkit/errors"

	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/httputil"
	workspace "github.com/meshery/schemas/models/v1beta3/workspace"
)

// workspacePayloadWire is a handler-local dual-accept wrapper around
// workspace.WorkspacePayload (now v1beta3, canonical-camelCase). The
// canonical wire form emits `organizationId`; the legacy `organization_id`
// spelling is still accepted for the Phase 5 deprecation window so any
// unmigrated client (e.g. mesheryctl, Meshery UI) keeps working.
// Go's encoding/json case-insensitive tag fallback does NOT match across
// an underscore boundary, so the legacy spelling cannot simply piggy-back
// on the canonical tag. Canonical wins when both are present. Retire once
// every known consumer is on the canonical spelling.
type workspacePayloadWire struct {
	workspace.WorkspacePayload
}

func (p *workspacePayloadWire) UnmarshalJSON(data []byte) error {
	type alias workspace.WorkspacePayload
	aux := struct {
		*alias
		OrganizationIDCamel *uuid.UUID `json:"organizationId,omitempty"`
		OrganizationIDSnake *uuid.UUID `json:"organization_id,omitempty"`
	}{alias: (*alias)(&p.WorkspacePayload)}

	// Zero OrganizationID so a reused receiver does not carry stale data
	// when the next payload omits both spellings.
	p.OrganizationID = uuid.UUID{}

	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	// Canonical wins when both are supplied.
	switch {
	case aux.OrganizationIDCamel != nil:
		p.OrganizationID = *aux.OrganizationIDCamel
	case aux.OrganizationIDSnake != nil:
		p.OrganizationID = *aux.OrganizationIDSnake
	}
	return nil
}

// workspaceUpdatePayloadWire mirrors workspacePayloadWire for the PUT path.
type workspaceUpdatePayloadWire struct {
	workspace.WorkspaceUpdatePayload
}

func (p *workspaceUpdatePayloadWire) UnmarshalJSON(data []byte) error {
	type alias workspace.WorkspaceUpdatePayload
	aux := struct {
		*alias
		OrganizationIDCamel *uuid.UUID `json:"organizationId,omitempty"`
		OrganizationIDSnake *uuid.UUID `json:"organization_id,omitempty"`
	}{alias: (*alias)(&p.WorkspaceUpdatePayload)}

	p.OrganizationID = uuid.UUID{}

	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	switch {
	case aux.OrganizationIDCamel != nil:
		p.OrganizationID = *aux.OrganizationIDCamel
	case aux.OrganizationIDSnake != nil:
		p.OrganizationID = *aux.OrganizationIDSnake
	}
	return nil
}

func (h *Handler) GetWorkspacesHandler(w http.ResponseWriter, req *http.Request, _ *models.Preference, _ *models.User, provider models.Provider) {
	if !h.requireProvider(w, provider) {
		return
	}
	token, ok := req.Context().Value(models.TokenCtxKey).(string)
	if !ok {
		writeMeshkitError(w, ErrFetchToken(fmt.Errorf("token not found in request context")), http.StatusInternalServerError)
		return
	}

	q := req.URL.Query()

	// Canonical form is `orgId`; `orgID` is dual-accepted during the Phase 2
	// deprecation window so mesheryctl and any other legacy client keeps
	// working. Retire the fallback once Phase 3 consumer migration completes.
	orgID := q.Get("orgId")
	if orgID == "" {
		orgID = q.Get("orgID")
	}
	if orgID == "" {
		missingInput := models.ErrWorkspaceMissingInput()
		h.workspaceLogError(missingInput)
		writeMeshkitError(w, missingInput, http.StatusBadRequest)
		return
	}
	resp, err := provider.GetWorkspaces(token, q.Get("page"), q.Get("pagesize"), q.Get("search"), q.Get("order"), q.Get("filter"), orgID)
	if err != nil {
		if isPaginationError(err) {
			writeMeshkitError(w, err, http.StatusBadRequest)
			return
		}
		handlerErr := httputil.PreserveProviderResponseMetadata(ErrGetWorkspaces(err), err)
		h.workspaceLogError(handlerErr)
		writeMeshkitError(w, handlerErr, providerStatus(err))
		return
	}

	w.Header().Set("Content-Type", "application/json")
	if _, err := w.Write(resp); err != nil {
		h.workspaceLogError(err)
	}
}

func (h *Handler) GetWorkspaceByIdHandler(w http.ResponseWriter, r *http.Request, _ *models.Preference, _ *models.User, provider models.Provider) {
	if !h.requireProvider(w, provider) {
		return
	}
	workspaceID, ok := h.requirePathUUID(w, r, "id")
	if !ok {
		return
	}
	q := r.URL.Query()
	// Canonical form is `orgId`; `orgID` is dual-accepted during the Phase 2
	// deprecation window. Retire once Phase 3 consumer migration completes.
	orgID := q.Get("orgId")
	if orgID == "" {
		orgID = q.Get("orgID")
	}
	if orgID == "" {
		missingInput := models.ErrWorkspaceMissingInput()
		h.workspaceLogError(missingInput)
		writeMeshkitError(w, missingInput, http.StatusBadRequest)
		return
	}
	resp, err := provider.GetWorkspaceByID(r, workspaceID, orgID)
	if err != nil {
		handlerErr := httputil.PreserveProviderResponseMetadata(ErrGetWorkspace(err), err)
		h.workspaceLogError(handlerErr)
		writeMeshkitError(w, handlerErr, providerStatus(err))
		return
	}

	w.Header().Set("Content-Type", "application/json")
	if _, err := w.Write(resp); err != nil {
		h.workspaceLogError(err)
	}
}

const maxWorkspacePayloadSize = 4 << 20 // 4 MiB

// readWorkspacePayload reads a workspace create or update body. On failure it
// writes the error response and returns false.
func (h *Handler) readWorkspacePayload(w http.ResponseWriter, req *http.Request) ([]byte, bool) {
	bd, err := io.ReadAll(http.MaxBytesReader(w, req.Body, maxWorkspacePayloadSize))
	if err != nil {
		h.workspaceLogError(ErrRequestBody(err))
		status := http.StatusBadRequest
		var tooLarge *http.MaxBytesError
		if stderrors.As(err, &tooLarge) {
			status = http.StatusRequestEntityTooLarge
		}
		writeMeshkitError(w, ErrRequestBody(err), status)
		return nil, false
	}
	return bd, true
}

func (h *Handler) SaveWorkspaceHandler(w http.ResponseWriter, req *http.Request, _ *models.Preference, user *models.User, provider models.Provider) {
	if !h.requireProvider(w, provider) {
		return
	}
	bd, ok := h.readWorkspacePayload(w, req)
	if !ok {
		return
	}

	wire := workspacePayloadWire{}
	err := json.Unmarshal(bd, &wire)
	obj := "workspace"

	if err != nil {
		h.workspaceLogError(models.ErrUnmarshal(err, obj))
		writeMeshkitError(w, models.ErrUnmarshal(err, obj), http.StatusBadRequest)
		return
	}

	workspace := wire.WorkspacePayload
	workspace.Name = strings.TrimSpace(workspace.Name)
	if workspace.Name == "" {
		invalid := ErrInvalidRequestObject("workspace name is required")
		h.workspaceLogError(invalid)
		writeMeshkitError(w, invalid, http.StatusBadRequest)
		return
	}
	bf, err := provider.SaveWorkspace(req, &workspace, "", false)
	if err != nil {
		handlerErr := httputil.PreserveProviderResponseMetadata(ErrSaveWorkspace(err), err)
		h.workspaceLogError(handlerErr)
		writeMeshkitError(w, handlerErr, providerStatus(err))
		return
	}

	description := fmt.Sprintf("Workspace %s created.", workspace.Name)

	h.workspaceLogInfo(description)
	// Content-Type must be set before WriteHeader; the reverse order silently
	// drops the header, and RTK Query's default baseQuery dispatches on it.
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	if _, err := w.Write(bf); err != nil {
		h.workspaceLogError(err)
	}
}

func (h *Handler) DeleteWorkspaceHandler(w http.ResponseWriter, r *http.Request, _ *models.Preference, _ *models.User, provider models.Provider) {
	if !h.requireProvider(w, provider) {
		return
	}
	workspaceID, ok := h.requirePathUUID(w, r, "id")
	if !ok {
		return
	}
	_, err := provider.DeleteWorkspace(r, workspaceID)
	if err != nil {
		// Deleting an id the provider never issued is "not found", not a
		// failure to write. The local provider says so with
		// ErrResultNotFound; the remote provider says so with its own 404.
		// Answer 404 for either instead of the 502 providerStatus default.
		if errors.GetCode(err) == models.ErrResultNotFoundCode || providerStatus(err) == http.StatusNotFound {
			writeMeshkitError(w, err, http.StatusNotFound)
			return
		}
		handlerErr := httputil.PreserveProviderResponseMetadata(ErrDeleteWorkspace(err), err)
		h.workspaceLogError(handlerErr)
		writeMeshkitError(w, handlerErr, providerStatus(err))
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) UpdateWorkspaceHandler(w http.ResponseWriter, req *http.Request, _ *models.Preference, user *models.User, provider models.Provider) {
	if !h.requireProvider(w, provider) {
		return
	}
	workspaceID, ok := h.requirePathUUID(w, req, "id")
	if !ok {
		return
	}
	bd, ok := h.readWorkspacePayload(w, req)
	if !ok {
		return
	}

	wire := workspaceUpdatePayloadWire{}
	err := json.Unmarshal(bd, &wire)
	obj := "workspace"

	if err != nil {
		h.workspaceLogError(models.ErrUnmarshal(err, obj))
		writeMeshkitError(w, models.ErrUnmarshal(err, obj), http.StatusBadRequest)
		return
	}

	workspacePayload := wire.WorkspaceUpdatePayload
	// A blank name is treated as omitted, so it cannot overwrite the stored one.
	workspacePayload.Name = strings.TrimSpace(workspacePayload.Name)
	resp, err := provider.UpdateWorkspace(req, &workspacePayload, workspaceID)
	if err != nil {
		handlerErr := httputil.PreserveProviderResponseMetadata(ErrUpdateWorkspace(err), err)
		h.workspaceLogError(handlerErr)
		writeMeshkitError(w, handlerErr, providerStatus(err))
		return
	}
	if resp == nil {
		handlerErr := ErrUpdateWorkspace(fmt.Errorf("provider returned no workspace for id %s", workspaceID))
		h.workspaceLogError(handlerErr)
		writeMeshkitError(w, handlerErr, http.StatusInternalServerError)
		return
	}

	respJSON, err := json.Marshal(resp)
	if err != nil {
		marshalErr := models.ErrMarshal(err, "workspace update response")
		h.workspaceLogError(marshalErr)
		writeMeshkitError(w, marshalErr, http.StatusInternalServerError)
		return
	}
	description := fmt.Sprintf("Workspace %s updated.", resp.Name)
	h.workspaceLogInfo(description)

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	if _, err = w.Write(respJSON); err != nil {
		// Headers already committed; log only. Writing another body would corrupt the stream.
		h.workspaceLogError(err)
		return
	}
}

func (h *Handler) GetEnvironmentsOfWorkspaceHandler(w http.ResponseWriter, req *http.Request, _ *models.Preference, _ *models.User, provider models.Provider) {
	if !h.requireProvider(w, provider) {
		return
	}
	workspaceID, ok := h.requirePathUUID(w, req, "id")
	if !ok {
		return
	}
	q := req.URL.Query()
	resp, err := provider.GetEnvironmentsOfWorkspace(req, workspaceID, q.Get("page"), q.Get("pagesize"), q.Get("search"), q.Get("order"), q.Get("filter"))
	if err != nil {
		if isPaginationError(err) {
			writeMeshkitError(w, err, http.StatusBadRequest)
			return
		}
		handlerErr := httputil.PreserveProviderResponseMetadata(ErrWorkspaceResource(err, "list the environments of"), err)
		h.workspaceLogError(handlerErr)
		writeMeshkitError(w, handlerErr, providerStatus(err))
		return
	}

	w.Header().Set("Content-Type", "application/json")
	if _, err := w.Write(resp); err != nil {
		h.workspaceLogError(err)
	}
}

func (h *Handler) GetDesignsOfWorkspaceHandler(w http.ResponseWriter, req *http.Request, _ *models.Preference, _ *models.User, provider models.Provider) {
	if !h.requireProvider(w, provider) {
		return
	}
	workspaceID, ok := h.requirePathUUID(w, req, "id")
	if !ok {
		return
	}
	q := req.URL.Query()
	resp, err := provider.GetDesignsOfWorkspace(req, workspaceID, q.Get("page"), q.Get("pagesize"), q.Get("search"), q.Get("order"), q.Get("filter"), q["visibility"])
	if err != nil {
		if isPaginationError(err) {
			writeMeshkitError(w, err, http.StatusBadRequest)
			return
		}
		handlerErr := httputil.PreserveProviderResponseMetadata(ErrWorkspaceResource(err, "list the designs of"), err)
		h.workspaceLogError(handlerErr)
		writeMeshkitError(w, handlerErr, providerStatus(err))
		return
	}

	w.Header().Set("Content-Type", "application/json")
	if _, err := w.Write(resp); err != nil {
		h.workspaceLogError(err)
	}
}

func (h *Handler) AddEnvironmentToWorkspaceHandler(w http.ResponseWriter, req *http.Request, _ *models.Preference, _ *models.User, provider models.Provider) {
	if !h.requireProvider(w, provider) {
		return
	}
	workspaceID, ok := h.requirePathUUID(w, req, "id")
	if !ok {
		return
	}
	environmentID, ok := h.requirePathUUID(w, req, "environmentID")
	if !ok {
		return
	}
	resp, err := provider.AddEnvironmentToWorkspace(req, workspaceID, environmentID)
	if err != nil {
		handlerErr := httputil.PreserveProviderResponseMetadata(ErrWorkspaceResource(err, "assign an environment to"), err)
		h.workspaceLogError(handlerErr)
		writeMeshkitError(w, handlerErr, providerStatus(err))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if _, err := w.Write(resp); err != nil {
		h.workspaceLogError(err)
	}
}

func (h *Handler) RemoveEnvironmentFromWorkspaceHandler(w http.ResponseWriter, req *http.Request, _ *models.Preference, _ *models.User, provider models.Provider) {
	if !h.requireProvider(w, provider) {
		return
	}
	workspaceID, ok := h.requirePathUUID(w, req, "id")
	if !ok {
		return
	}
	environmentID, ok := h.requirePathUUID(w, req, "environmentID")
	if !ok {
		return
	}
	resp, err := provider.RemoveEnvironmentFromWorkspace(req, workspaceID, environmentID)
	if err != nil {
		handlerErr := httputil.PreserveProviderResponseMetadata(ErrWorkspaceResource(err, "remove an environment from"), err)
		h.workspaceLogError(handlerErr)
		writeMeshkitError(w, handlerErr, providerStatus(err))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if _, err := w.Write(resp); err != nil {
		h.workspaceLogError(err)
	}
}

func (h *Handler) AddDesignToWorkspaceHandler(w http.ResponseWriter, req *http.Request, _ *models.Preference, _ *models.User, provider models.Provider) {
	if !h.requireProvider(w, provider) {
		return
	}
	workspaceID, ok := h.requirePathUUID(w, req, "id")
	if !ok {
		return
	}
	designID, ok := h.requirePathUUID(w, req, "designID")
	if !ok {
		return
	}
	resp, err := provider.AddDesignToWorkspace(req, workspaceID, designID)
	if err != nil {
		handlerErr := httputil.PreserveProviderResponseMetadata(ErrWorkspaceResource(err, "assign a design to"), err)
		h.workspaceLogError(handlerErr)
		writeMeshkitError(w, handlerErr, providerStatus(err))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if _, err := w.Write(resp); err != nil {
		h.workspaceLogError(err)
	}
}

func (h *Handler) RemoveDesignFromWorkspaceHandler(w http.ResponseWriter, req *http.Request, _ *models.Preference, _ *models.User, provider models.Provider) {
	if !h.requireProvider(w, provider) {
		return
	}
	workspaceID, ok := h.requirePathUUID(w, req, "id")
	if !ok {
		return
	}
	designID, ok := h.requirePathUUID(w, req, "designID")
	if !ok {
		return
	}
	resp, err := provider.RemoveDesignFromWorkspace(req, workspaceID, designID)
	if err != nil {
		handlerErr := httputil.PreserveProviderResponseMetadata(ErrWorkspaceResource(err, "remove a design from"), err)
		h.workspaceLogError(handlerErr)
		writeMeshkitError(w, handlerErr, providerStatus(err))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if _, err := w.Write(resp); err != nil {
		h.workspaceLogError(err)
	}
}

func (h *Handler) GetViewsOfWorkspaceHandler(w http.ResponseWriter, req *http.Request, _ *models.Preference, _ *models.User, provider models.Provider) {
	if !h.requireProvider(w, provider) {
		return
	}
	workspaceID, ok := h.requirePathUUID(w, req, "id")
	if !ok {
		return
	}
	q := req.URL.Query()
	resp, err := provider.GetViewsOfWorkspace(req, workspaceID, q.Get("page"), q.Get("pagesize"), q.Get("search"), q.Get("order"), q.Get("filter"))
	if err != nil {
		if isPaginationError(err) {
			writeMeshkitError(w, err, http.StatusBadRequest)
			return
		}
		handlerErr := httputil.PreserveProviderResponseMetadata(ErrWorkspaceResource(err, "list the views of"), err)
		h.workspaceLogError(handlerErr)
		writeMeshkitError(w, handlerErr, providerStatus(err))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if _, err := w.Write(resp); err != nil {
		h.workspaceLogError(err)
	}
}

func (h *Handler) AddViewToWorkspaceHandler(w http.ResponseWriter, req *http.Request, _ *models.Preference, _ *models.User, provider models.Provider) {
	if !h.requireProvider(w, provider) {
		return
	}
	workspaceID, ok := h.requirePathUUID(w, req, "id")
	if !ok {
		return
	}
	viewID, ok := h.requirePathUUID(w, req, "viewID")
	if !ok {
		return
	}
	resp, err := provider.AddViewToWorkspace(req, workspaceID, viewID)
	if err != nil {
		handlerErr := httputil.PreserveProviderResponseMetadata(ErrWorkspaceResource(err, "assign a view to"), err)
		h.workspaceLogError(handlerErr)
		writeMeshkitError(w, handlerErr, providerStatus(err))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if _, err := w.Write(resp); err != nil {
		h.workspaceLogError(err)
	}
}

func (h *Handler) RemoveViewFromWorkspaceHandler(w http.ResponseWriter, req *http.Request, _ *models.Preference, _ *models.User, provider models.Provider) {
	if !h.requireProvider(w, provider) {
		return
	}
	workspaceID, ok := h.requirePathUUID(w, req, "id")
	if !ok {
		return
	}
	viewID, ok := h.requirePathUUID(w, req, "viewID")
	if !ok {
		return
	}
	resp, err := provider.RemoveViewFromWorkspace(req, workspaceID, viewID)
	if err != nil {
		handlerErr := httputil.PreserveProviderResponseMetadata(ErrWorkspaceResource(err, "remove a view from"), err)
		h.workspaceLogError(handlerErr)
		writeMeshkitError(w, handlerErr, providerStatus(err))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if _, err := w.Write(resp); err != nil {
		h.workspaceLogError(err)
	}
}

func (h *Handler) GetTeamsOfWorkspaceHandler(w http.ResponseWriter, req *http.Request, _ *models.Preference, _ *models.User, provider models.Provider) {
	if !h.requireProvider(w, provider) {
		return
	}
	workspaceID, ok := h.requirePathUUID(w, req, "id")
	if !ok {
		return
	}
	q := req.URL.Query()
	resp, err := provider.GetTeamsOfWorkspace(req, workspaceID, q.Get("page"), q.Get("pagesize"), q.Get("search"), q.Get("order"), q.Get("filter"))
	if err != nil {
		if isPaginationError(err) {
			writeMeshkitError(w, err, http.StatusBadRequest)
			return
		}
		handlerErr := httputil.PreserveProviderResponseMetadata(ErrWorkspaceResource(err, "list the teams of"), err)
		h.workspaceLogError(handlerErr)
		writeMeshkitError(w, handlerErr, providerStatus(err))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if _, err := w.Write(resp); err != nil {
		h.workspaceLogError(err)
	}
}

func (h *Handler) AddTeamToWorkspaceHandler(w http.ResponseWriter, req *http.Request, _ *models.Preference, _ *models.User, provider models.Provider) {
	if !h.requireProvider(w, provider) {
		return
	}
	workspaceID, ok := h.requirePathUUID(w, req, "id")
	if !ok {
		return
	}
	teamID, ok := h.requirePathUUID(w, req, "teamID")
	if !ok {
		return
	}
	resp, err := provider.AddTeamToWorkspace(req, workspaceID, teamID)
	if err != nil {
		handlerErr := httputil.PreserveProviderResponseMetadata(ErrWorkspaceResource(err, "assign a team to"), err)
		h.workspaceLogError(handlerErr)
		writeMeshkitError(w, handlerErr, providerStatus(err))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if _, err := w.Write(resp); err != nil {
		h.workspaceLogError(err)
	}
}

func (h *Handler) RemoveTeamFromWorkspaceHandler(w http.ResponseWriter, req *http.Request, _ *models.Preference, _ *models.User, provider models.Provider) {
	if !h.requireProvider(w, provider) {
		return
	}
	workspaceID, ok := h.requirePathUUID(w, req, "id")
	if !ok {
		return
	}
	teamID, ok := h.requirePathUUID(w, req, "teamID")
	if !ok {
		return
	}
	resp, err := provider.RemoveTeamFromWorkspace(req, workspaceID, teamID)
	if err != nil {
		handlerErr := httputil.PreserveProviderResponseMetadata(ErrWorkspaceResource(err, "remove a team from"), err)
		h.workspaceLogError(handlerErr)
		writeMeshkitError(w, handlerErr, providerStatus(err))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if _, err := w.Write(resp); err != nil {
		h.workspaceLogError(err)
	}
}

// workspaceLogError logs err when the handler and its logger are initialised.
// A nil Handler or logger must not turn an error response into a panic.
func (h *Handler) workspaceLogError(err error) {
	if h != nil && h.log != nil {
		h.log.Error(err)
	}
}

// workspaceLogInfo is the Info counterpart of workspaceLogError.
func (h *Handler) workspaceLogInfo(msg string) {
	if h != nil && h.log != nil {
		h.log.Info(msg)
	}
}
