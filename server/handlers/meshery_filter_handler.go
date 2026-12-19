package handlers

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/gofrs/uuid"
	"github.com/gorilla/mux"
	"github.com/meshery/meshery/server/meshes"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/pattern/utils"
	"github.com/meshery/meshkit/errors"
	"github.com/meshery/meshkit/models/events"
	regv1beta1 "github.com/meshery/meshkit/models/meshmodel/registry/v1beta1"
	"github.com/meshery/schemas/models/core"
	"github.com/meshery/schemas/models/v1beta2/model"
	"github.com/meshery/schemas/models/v1beta3/component"
)

func (h *Handler) GetMesheryFilterFileHandler(
	rw http.ResponseWriter,
	r *http.Request,
	_ *models.Preference,
	_ *models.User,
	provider models.Provider,
) {
	if !h.requireProvider(rw, provider) {
		return
	}

	filterID, ok := h.requirePathUUID(rw, r, "id")
	if !ok {
		return
	}

	resp, err := provider.GetMesheryFilterFile(r, filterID)
	if err != nil {
		if h.log != nil {
			h.log.Error(ErrGetFilter(err))
		}
		writeMeshkitError(rw, ErrGetFilter(err), providerStatusOrInternal(err))
		return
	}

	reader := bytes.NewReader(resp)
	rw.Header().Set("Content-Type", "application/wasm")
	_, err = io.Copy(rw, reader)
	if err != nil {
		// Headers were already committed above (Content-Type:
		// application/wasm) and the WASM byte stream has started,
		// so we cannot send a fresh JSON error response here. Log only.
		if h.log != nil {
			h.log.Error(ErrDownloadWASMFile(err, "download"))
		}
	}
}

// FilterFileRequestHandler will handle requests of both type GET and POST
// on the route /api/filter
func (h *Handler) FilterFileRequestHandler(
	rw http.ResponseWriter,
	r *http.Request,
	prefObj *models.Preference,
	user *models.User,
	provider models.Provider,
) {
	if r.Method == http.MethodGet {
		h.GetMesheryFiltersHandler(rw, r, prefObj, user, provider)
		return
	}

	if r.Method == http.MethodPost {
		h.handleFilterPOST(rw, r, prefObj, user, provider)
		return
	}
}

func (h *Handler) handleFilterPOST(
	rw http.ResponseWriter,
	r *http.Request,
	_ *models.Preference,
	user *models.User,
	provider models.Provider,
) {
	if user == nil {
		writeJSONError(rw, "user unauthorized", http.StatusUnauthorized)
		return
	}
	if !h.requireProvider(rw, provider) {
		return
	}

	userID := user.ID
	systemID := uuid.Nil
	if h.SystemID != nil {
		systemID = *h.SystemID
	}
	eventBuilder := events.NewEvent().FromOwner(userID).FromSystem(systemID).WithCategory("filter").WithAction("update")
	token, err := provider.GetProviderToken(r)
	if err != nil {
		if h.log != nil {
			h.log.Error(ErrRetrieveUserToken(err))
		}
		event := eventBuilder.WithSeverity(events.Critical).WithMetadata(map[string]interface{}{
			"error": ErrRetrieveUserToken(err),
		}).WithDescription("No auth token provided in the request.").Build()
		var broadcaster *models.Broadcast
		if h.config != nil {
			broadcaster = h.config.EventBroadcaster
		}
		_ = models.PersistAndPublishSystemEvent(provider, broadcaster, userID, event)
		writeMeshkitError(rw, ErrRetrieveUserToken(err), http.StatusInternalServerError)
		return
	}

	defer func() {
		_ = r.Body.Close()
	}()
	res := meshes.EventsResponse{
		Component:     "core",
		ComponentName: "Filters",
		OperationId:   uuid.Must(uuid.NewV4()).String(),
		EventType:     meshes.EventType_INFO,
	}
	var parsedBody *models.MesheryFilterRequestBody

	actedUpon := &userID
	if err := json.NewDecoder(r.Body).Decode(&parsedBody); err != nil {
		// Wrap the decode error in the operation-level ErrSaveFilter so log,
		// event metadata, wire response, and EventsBuffer publish all carry the
		// same code. Per-reviewer feedback (PR #18919): clients of a save
		// endpoint expect a save-side error code; the underlying decode failure
		// is preserved on the wrapper's LongDescription via err.Error().
		errSaveFilter := ErrSaveFilter(err)
		if h.log != nil {
			h.log.Error(errSaveFilter)
		}

		description := "Filter request body is corrupted."
		if parsedBody != nil && parsedBody.FilterData != nil {
			description = fmt.Sprintf("Filter %s is corrupted.", parsedBody.FilterData.Name)
		}
		event := eventBuilder.WithSeverity(events.Error).WithMetadata(map[string]interface{}{
			"error": errSaveFilter,
		}).WithDescription(description).Build()

		h.persistAndPublish(provider, token, userID, event)

		writeMeshkitError(rw, errSaveFilter, http.StatusBadRequest)
		addMeshkitErr(&res, errSaveFilter)
		if h.EventsBuffer != nil {
			go h.EventsBuffer.Publish(&res)
		}
		return
	}

	if parsedBody == nil {
		err := fmt.Errorf("request body cannot be empty")
		errSaveFilter := ErrSaveFilter(err)
		if h.log != nil {
			h.log.Error(errSaveFilter)
		}
		event := eventBuilder.WithSeverity(events.Error).WithMetadata(map[string]interface{}{
			"error": errSaveFilter,
		}).WithDescription("Filter request body is empty.").Build()
		h.persistAndPublish(provider, token, userID, event)
		writeMeshkitError(rw, errSaveFilter, http.StatusBadRequest)
		addMeshkitErr(&res, errSaveFilter)
		if h.EventsBuffer != nil {
			go h.EventsBuffer.Publish(&res)
		}
		return
	}

	if parsedBody.FilterData != nil && parsedBody.FilterData.ID != nil {
		actedUpon = parsedBody.FilterData.ID
	}

	eventBuilder.ActedUpon(*actedUpon)

	format := r.URL.Query().Get("output")

	// A save that updates an existing filter without sending a configuration,
	// such as a rename, keeps the stored one: the filter resource stays empty,
	// which the local persister treats as not sent, and no component is built.
	existing, err := savesExistingLocalFilter(r, provider, parsedBody)
	if err != nil {
		errGetFilter := ErrGetFilter(err)
		if h.log != nil {
			h.log.Error(errGetFilter)
		}
		writeMeshkitError(rw, errGetFilter, providerStatusOrInternal(err))
		return
	}
	filterResource := ""
	if parsedBody.Config != nil || !existing {
		config := ""
		if parsedBody.Config != nil {
			config = *parsedBody.Config
		}
		filterResource, err = h.generateFilterComponent(config)
		if err == nil && existing && filterResource == "" {
			// An empty resource would keep the stored configuration, so the
			// replacement the request asked for would silently not happen.
			err = fmt.Errorf("the WASMFilter component is unavailable, so the filter configuration cannot be replaced")
		}
		if err != nil {
			if h.log != nil {
				h.log.Error(ErrEncodeFilter(err))
			}
			writeMeshkitError(rw, ErrEncodeFilter(err), http.StatusInternalServerError)
			return
		}
	}

	// If Content is not empty then assume it's a local upload
	if parsedBody.FilterData != nil {
		// Assign a name if no name is provided
		if parsedBody.FilterData.Name == "" {
			parsedBody.FilterData.Name = "meshery-filter-" + utils.GetRandomAlphabetsOfDigit(5)
		}
		// Assign a location if no location is specified. The local default
		// describes a genuinely new upload; an update of an existing filter
		// keeps the location it was saved with, so a config-only save cannot
		// move a GitHub-sourced filter to local and drop its source.
		if len(parsedBody.FilterData.Location) == 0 {
			// A save that carries no id is always a new filter. A save that
			// carries one needs the provider to say whether the filter already
			// exists; a request that does not save needs nothing, and must
			// return the record it was given even when the provider cannot be
			// read.
			newFilter := parsedBody.FilterData.ID == nil
			if !newFilter && parsedBody.Save {
				alreadySaved, lookupErr := filterAlreadySaved(r, provider, parsedBody.FilterData.ID)
				if lookupErr != nil {
					errSaveFilter := ErrSaveFilter(lookupErr)
					if h.log != nil {
						h.log.Error(errSaveFilter)
					}
					event := eventBuilder.WithSeverity(events.Error).WithMetadata(map[string]interface{}{
						"error": errSaveFilter,
					}).WithDescription(fmt.Sprintf("Failed to read filter %s before saving", parsedBody.FilterData.Name)).Build()
					h.persistAndPublish(provider, token, userID, event)
					writeMeshkitError(rw, errSaveFilter, http.StatusInternalServerError)
					addMeshkitErr(&res, errSaveFilter)
					if h.EventsBuffer != nil {
						go h.EventsBuffer.Publish(&res)
					}
					return
				}
				newFilter = !alreadySaved
			}
			if newFilter {
				parsedBody.FilterData.Location = models.LocalFilterLocation()
			}
		}

		mesheryFilter := models.MesheryFilter{
			FilterFile:     parsedBody.FilterData.FilterFile,
			Name:           parsedBody.FilterData.Name,
			ID:             parsedBody.FilterData.ID,
			Owner:          parsedBody.FilterData.Owner,
			UpdatedAt:      parsedBody.FilterData.UpdatedAt,
			Location:       parsedBody.FilterData.Location,
			FilterResource: filterResource,
			CatalogData:    parsedBody.FilterData.CatalogData,
			// Preserve the visibility the caller asked for. Without
			// this the rebuild drops it to "", so even an explicitly
			// sent "private" never reaches the provider.
			Visibility: parsedBody.FilterData.Visibility,
		}

		if parsedBody.Save {
			resp, err := provider.SaveMesheryFilter(token, &mesheryFilter)
			if err != nil {
				errFilterSave := ErrSaveFilter(err)
				if h.log != nil {
					h.log.Error(errFilterSave)
				}
				writeMeshkitError(rw, errFilterSave, http.StatusInternalServerError)

				event := eventBuilder.WithSeverity(events.Error).WithMetadata(map[string]interface{}{
					"error": errFilterSave,
				}).WithDescription(fmt.Sprintf("Failed persisting filter %s", parsedBody.FilterData.Name)).Build()

				h.persistAndPublish(provider, token, userID, event)
				addMeshkitErr(&res, ErrSaveFilter(err))
				if h.EventsBuffer != nil {
					go h.EventsBuffer.Publish(&res)
				}
				return
			}

			eventBuilder.WithDescription(fmt.Sprintf("Filter %s saved", parsedBody.FilterData.Name))
			h.formatFilterOutput(rw, resp, format, &res, eventBuilder)

			h.persistAndPublish(provider, token, userID, eventBuilder.WithSeverity(events.Informational).Build())
			return
		}

		byt, err := json.Marshal([]models.MesheryFilter{mesheryFilter})
		if err != nil {
			if h.log != nil {
				h.log.Error(ErrEncodeFilter(err))
			}
			writeMeshkitError(rw, ErrEncodeFilter(err), http.StatusInternalServerError)
			return
		}

		_, _ = h.writeFilterOutput(rw, byt)
		return
	}

	if parsedBody.URL != "" {
		resp, err := provider.RemoteFilterFile(r, parsedBody.URL, parsedBody.Path, parsedBody.Save, filterResource)

		if err != nil {
			if h.log != nil {
				h.log.Error(ErrImportFilter(err))
			}
			writeMeshkitError(rw, ErrImportFilter(err), http.StatusInternalServerError)
			return
		}

		if parsedBody.Save {
			h.formatFilterOutput(rw, resp, format, &res, eventBuilder)
			h.persistAndPublish(provider, token, userID, eventBuilder.WithSeverity(events.Informational).Build())
			return
		}

		_, _ = h.writeFilterOutput(rw, resp)
		return
	}
}

func (h *Handler) GetMesheryFiltersHandler(
	rw http.ResponseWriter,
	r *http.Request,
	_ *models.Preference,
	_ *models.User,
	provider models.Provider,
) {
	if !h.requireProvider(rw, provider) {
		return
	}

	q := r.URL.Query()
	tokenString, ok := r.Context().Value(models.TokenCtxKey).(string)
	if !ok {
		writeMeshkitError(rw, ErrFetchToken(fmt.Errorf("token not found in request context")), http.StatusInternalServerError)
		return
	}

	filter := struct {
		Visibility []string `json:"visibility"`
	}{}

	visibility := q.Get("visibility")
	if visibility != "" {
		err := json.Unmarshal([]byte(visibility), &filter.Visibility)
		if err != nil {
			// Visibility is a URL query string — unmarshal failure is a
			// client-side bad request, not a 500.
			if h.log != nil {
				h.log.Error(ErrFetchFilter(err))
			}
			writeMeshkitError(rw, ErrFetchFilter(err), http.StatusBadRequest)
			return
		}
	}

	resp, err := provider.GetMesheryFilters(tokenString, q.Get("page"), q.Get("pagesize"), q.Get("search"), q.Get("order"), filter.Visibility)
	if err != nil {
		if isPaginationError(err) {
			writeMeshkitError(rw, err, http.StatusBadRequest)
			return
		}
		if h.log != nil {
			h.log.Error(ErrFetchFilter(err))
		}
		writeMeshkitError(rw, ErrFetchFilter(err), http.StatusInternalServerError)
		return
	}

	rw.Header().Set("Content-Type", "application/json")
	if _, err := fmt.Fprint(rw, string(resp)); err != nil {
		if h.log != nil {
			h.log.Error(err)
		}
	}
}

func (h *Handler) GetCatalogMesheryFiltersHandler(
	rw http.ResponseWriter,
	r *http.Request,
	_ *models.Preference,
	_ *models.User,
	provider models.Provider,
) {
	if !h.requireProvider(rw, provider) {
		return
	}

	q := r.URL.Query()
	tokenString, ok := r.Context().Value(models.TokenCtxKey).(string)
	if !ok {
		writeMeshkitError(rw, ErrFetchToken(fmt.Errorf("token not found in request context")), http.StatusInternalServerError)
		return
	}

	resp, err := provider.GetCatalogMesheryFilters(tokenString, q.Get("page"), q.Get("pagesize"), q.Get("search"), q.Get("order"))
	if err != nil {
		if h.log != nil {
			h.log.Error(ErrFetchFilter(err))
		}
		writeMeshkitError(rw, ErrFetchFilter(err), http.StatusInternalServerError)
		return
	}

	rw.Header().Set("Content-Type", "application/json")
	if _, err := fmt.Fprint(rw, string(resp)); err != nil {
		if h.log != nil {
			h.log.Error(err)
		}
	}
}

func (h *Handler) DeleteMesheryFilterHandler(
	rw http.ResponseWriter,
	r *http.Request,
	_ *models.Preference,
	user *models.User,
	provider models.Provider,
) {
	if user == nil {
		writeJSONError(rw, "user unauthorized", http.StatusUnauthorized)
		return
	}
	if !h.requireProvider(rw, provider) {
		return
	}

	filterID := mux.Vars(r)["id"]
	filterUUID, err := uuid.FromString(filterID)
	if err != nil || filterUUID == uuid.Nil {
		invalidIDErr := models.ErrInvalidUUID(fmt.Errorf("invalid filter ID: %s", filterID))
		if h.log != nil {
			h.log.Warn(invalidIDErr)
		}
		writeMeshkitError(rw, invalidIDErr, http.StatusBadRequest)
		return
	}

	resp, err := provider.DeleteMesheryFilter(r, filterID)
	if err != nil {
		if errors.GetCode(err) == models.ErrResultNotFoundCode || providerStatus(err) == http.StatusNotFound {
			if h.log != nil {
				h.log.Warnf("No filter with ID %q found to delete", filterID)
			}
			writeMeshkitError(rw, err, http.StatusNotFound)
			return
		}

		if h.log != nil {
			h.log.Error(ErrDeleteFilter(err))
		}
		writeMeshkitError(rw, ErrDeleteFilter(err), providerStatusOrInternal(err))
		return
	}

	rw.Header().Set("Content-Type", "application/json")
	if _, err := fmt.Fprint(rw, string(resp)); err != nil {
		if h.log != nil {
			h.log.Error(err)
		}
	}
}

func (h *Handler) CloneMesheryFilterHandler(
	rw http.ResponseWriter,
	r *http.Request,
	_ *models.Preference,
	user *models.User,
	provider models.Provider,
) {
	if user == nil {
		writeJSONError(rw, "user unauthorized", http.StatusUnauthorized)
		return
	}
	if !h.requireProvider(rw, provider) {
		return
	}

	if r.Body == nil {
		if h.log != nil {
			h.log.Error(ErrRequestBody(fmt.Errorf("request body is nil")))
		}
		writeMeshkitError(rw, ErrRequestBody(fmt.Errorf("request body is nil")), http.StatusBadRequest)
		return
	}

	defer func() {
		_ = r.Body.Close()
	}()

	filterID, ok := h.requirePathUUID(rw, r, "id")
	if !ok {
		return
	}
	if parsedUUID, _ := uuid.FromString(filterID); parsedUUID == uuid.Nil {
		invalidIDErr := models.ErrInvalidUUID(fmt.Errorf("invalid filter ID: %s", filterID))
		if h.log != nil {
			h.log.Warn(invalidIDErr)
		}
		writeMeshkitError(rw, invalidIDErr, http.StatusBadRequest)
		return
	}

	var parsedBody *models.MesheryCloneFilterRequestBody
	if err := json.NewDecoder(r.Body).Decode(&parsedBody); err != nil || parsedBody == nil {
		if h.log != nil {
			h.log.Error(ErrRequestBody(err))
		}
		writeMeshkitError(rw, ErrRequestBody(err), http.StatusBadRequest)
		return
	}

	if parsedBody.Name == "" {
		cloneErr := ErrCloneFilter(fmt.Errorf("filter name is required"))
		if h.log != nil {
			h.log.Error(cloneErr)
		}
		writeMeshkitError(rw, cloneErr, http.StatusBadRequest)
		return
	}

	resp, err := provider.CloneMesheryFilter(r, filterID, parsedBody)
	if err != nil {
		if errors.GetCode(err) == models.ErrResultNotFoundCode || providerStatus(err) == http.StatusNotFound {
			if h.log != nil {
				h.log.Warnf("No filter with ID %q found to clone", filterID)
			}
			writeMeshkitError(rw, err, http.StatusNotFound)
			return
		}

		if h.log != nil {
			h.log.Error(ErrCloneFilter(err))
		}
		writeMeshkitError(rw, ErrCloneFilter(err), providerStatusOrInternal(err))
		return
	}

	rw.Header().Set("Content-Type", "application/json")
	if _, err := fmt.Fprint(rw, string(resp)); err != nil {
		if h.log != nil {
			h.log.Error(err)
		}
	}
}

func (h *Handler) PublishCatalogFilterHandler(
	rw http.ResponseWriter,
	r *http.Request,
	_ *models.Preference,
	user *models.User,
	provider models.Provider,
) {
	if user == nil {
		writeJSONError(rw, "user unauthorized", http.StatusUnauthorized)
		return
	}
	if !h.requireProvider(rw, provider) {
		return
	}

	defer func() {
		_ = r.Body.Close()
	}()

	userID := user.ID
	systemID := uuid.Nil
	if h.SystemID != nil {
		systemID = *h.SystemID
	}
	eventBuilder := events.NewEvent().
		FromOwner(userID).
		FromSystem(systemID).
		WithCategory("filter").
		WithAction("publish").
		ActedUpon(userID)
	token, err := provider.GetProviderToken(r)
	if err != nil {
		if h.log != nil {
			h.log.Error(ErrRetrieveUserToken(err))
		}
		writeMeshkitError(rw, ErrRetrieveUserToken(err), http.StatusInternalServerError)
		return
	}

	var parsedBody *models.MesheryCatalogFilterRequestBody
	if err := json.NewDecoder(r.Body).Decode(&parsedBody); err != nil {
		if h.log != nil {
			h.log.Error(ErrRequestBody(err))
		}
		e := eventBuilder.WithSeverity(events.Error).
			WithMetadata(map[string]interface{}{
				"error": ErrRequestBody(err),
			}).
			WithDescription("Error parsing filter payload.").Build()
		h.persistAndPublish(provider, token, userID, e)
		writeMeshkitError(rw, ErrRequestBody(err), http.StatusBadRequest)
		return
	}

	if parsedBody == nil {
		err := fmt.Errorf("request body cannot be empty")
		if h.log != nil {
			h.log.Error(ErrRequestBody(err))
		}
		e := eventBuilder.WithSeverity(events.Error).
			WithMetadata(map[string]interface{}{
				"error": ErrRequestBody(err),
			}).
			WithDescription("Filter payload cannot be empty.").Build()
		h.persistAndPublish(provider, token, userID, e)
		writeMeshkitError(rw, ErrRequestBody(err), http.StatusBadRequest)
		return
	}

	resp, err := provider.PublishCatalogFilter(r, parsedBody)
	if err != nil {
		if h.log != nil {
			h.log.Error(ErrPublishCatalogFilter(err))
		}
		e := eventBuilder.WithSeverity(events.Error).
			WithMetadata(map[string]interface{}{
				"error": ErrPublishCatalogFilter(err),
			}).
			WithDescription("Error publishing filter.").Build()
		h.persistAndPublish(provider, token, userID, e)
		writeMeshkitError(rw, ErrPublishCatalogFilter(err), http.StatusInternalServerError)
		return
	}

	var respBody *models.CatalogRequest
	err = json.Unmarshal(resp, &respBody)
	if err != nil {
		if h.log != nil {
			h.log.Error(ErrPublishCatalogFilter(err))
		}
		e := eventBuilder.WithSeverity(events.Error).WithMetadata(map[string]interface{}{
			"error": ErrPublishCatalogFilter(err),
		}).WithDescription("Error parsing response.").Build()
		h.persistAndPublish(provider, token, userID, e)
		writeMeshkitError(rw, ErrPublishCatalogFilter(err), http.StatusInternalServerError)
		return
	}

	e := eventBuilder.WithSeverity(events.Informational).ActedUpon(parsedBody.ID).WithDescription(fmt.Sprintf("Request to publish '%s' filter submitted with status: %s", respBody.ContentName, respBody.Status)).Build()
	h.persistAndPublish(provider, token, userID, e)

	rw.Header().Set("Content-Type", "application/json")
	rw.WriteHeader(http.StatusAccepted)
	if _, err := fmt.Fprint(rw, string(resp)); err != nil {
		if h.log != nil {
			h.log.Error(err)
		}
	}
}

func (h *Handler) UnPublishCatalogFilterHandler(
	rw http.ResponseWriter,
	r *http.Request,
	_ *models.Preference,
	user *models.User,
	provider models.Provider,
) {
	if user == nil {
		writeJSONError(rw, "user unauthorized", http.StatusUnauthorized)
		return
	}
	if !h.requireProvider(rw, provider) {
		return
	}

	defer func() {
		_ = r.Body.Close()
	}()

	userID := user.ID
	systemID := uuid.Nil
	if h.SystemID != nil {
		systemID = *h.SystemID
	}
	eventBuilder := events.NewEvent().
		FromOwner(userID).
		FromSystem(systemID).
		WithCategory("filter").
		WithAction("unpublish_request").
		ActedUpon(userID)
	token, err := provider.GetProviderToken(r)
	if err != nil {
		if h.log != nil {
			h.log.Error(ErrRetrieveUserToken(err))
		}
		writeMeshkitError(rw, ErrRetrieveUserToken(err), http.StatusInternalServerError)
		return
	}

	var parsedBody *models.MesheryCatalogFilterRequestBody
	if err := json.NewDecoder(r.Body).Decode(&parsedBody); err != nil {
		if h.log != nil {
			h.log.Error(ErrRequestBody(err))
		}
		e := eventBuilder.WithSeverity(events.Error).
			WithMetadata(map[string]interface{}{
				"error": ErrRequestBody(err),
			}).
			WithDescription("Error parsing filter payload.").Build()
		h.persistAndPublish(provider, token, userID, e)
		writeMeshkitError(rw, ErrRequestBody(err), http.StatusBadRequest)
		return
	}

	if parsedBody == nil {
		err := fmt.Errorf("request body cannot be empty")
		if h.log != nil {
			h.log.Error(ErrRequestBody(err))
		}
		e := eventBuilder.WithSeverity(events.Error).
			WithMetadata(map[string]interface{}{
				"error": ErrRequestBody(err),
			}).
			WithDescription("Filter payload cannot be empty.").Build()
		h.persistAndPublish(provider, token, userID, e)
		writeMeshkitError(rw, ErrRequestBody(err), http.StatusBadRequest)
		return
	}

	resp, err := provider.UnPublishCatalogFilter(r, parsedBody)
	if err != nil {
		if h.log != nil {
			h.log.Error(ErrPublishCatalogFilter(err))
		}
		e := eventBuilder.WithSeverity(events.Error).
			WithMetadata(map[string]interface{}{
				"error": ErrPublishCatalogFilter(err),
			}).
			WithDescription("Error publishing filter.").Build()
		h.persistAndPublish(provider, token, userID, e)
		writeMeshkitError(rw, ErrPublishCatalogFilter(err), http.StatusInternalServerError)
		return
	}

	var respBody *models.CatalogRequest
	err = json.Unmarshal(resp, &respBody)
	if err != nil {
		if h.log != nil {
			h.log.Error(ErrPublishCatalogFilter(err))
		}
		e := eventBuilder.WithSeverity(events.Error).WithMetadata(map[string]interface{}{
			"error": ErrPublishCatalogFilter(err),
		}).WithDescription("Error parsing response.").Build()
		h.persistAndPublish(provider, token, userID, e)
		writeMeshkitError(rw, ErrPublishCatalogFilter(err), http.StatusInternalServerError)
		return
	}

	e := eventBuilder.WithSeverity(events.Informational).ActedUpon(parsedBody.ID).WithDescription(fmt.Sprintf("'%s' filter unpublished", respBody.ContentName)).Build()
	h.persistAndPublish(provider, token, userID, e)

	rw.Header().Set("Content-Type", "application/json")
	if _, err := fmt.Fprint(rw, string(resp)); err != nil {
		if h.log != nil {
			h.log.Error(err)
		}
	}
}

// GetMesheryFilterHandler fetched the filter with the given id
func (h *Handler) GetMesheryFilterHandler(
	rw http.ResponseWriter,
	r *http.Request,
	_ *models.Preference,
	_ *models.User,
	provider models.Provider,
) {
	if !h.requireProvider(rw, provider) {
		return
	}

	filterID, ok := h.requirePathUUID(rw, r, "id")
	if !ok {
		return
	}

	resp, err := provider.GetMesheryFilter(r, filterID)
	if err != nil {
		if h.log != nil {
			h.log.Error(ErrGetFilter(err))
		}
		writeMeshkitError(rw, ErrGetFilter(err), providerStatusOrInternal(err))
		return
	}

	rw.Header().Set("Content-Type", "application/json")
	if _, err := fmt.Fprint(rw, string(resp)); err != nil {
		if h.log != nil {
			h.log.Error(err)
		}
	}
}

// writeFilterOutput validates, normalizes, and writes a filter JSON payload to rw.
func (h *Handler) writeFilterOutput(rw http.ResponseWriter, content []byte) ([]models.MesheryFilter, error) {
	contentMesheryFilterSlice := make([]models.MesheryFilter, 0)
	if err := json.Unmarshal(content, &contentMesheryFilterSlice); err != nil {
		writeMeshkitError(rw, ErrDecodeFilter(err), http.StatusInternalServerError)
		return nil, err
	}
	// A provider answering null decodes to a nil slice; keep the wire shape a list.
	if contentMesheryFilterSlice == nil {
		contentMesheryFilterSlice = []models.MesheryFilter{}
	}

	data, err := json.Marshal(contentMesheryFilterSlice)
	if err != nil {
		obj := "filter file"
		writeMeshkitError(rw, models.ErrMarshal(err, obj), http.StatusInternalServerError)
		return nil, err
	}

	rw.Header().Set("Content-Type", "application/json")
	if _, err := fmt.Fprint(rw, string(data)); err != nil {
		if h.log != nil {
			h.log.Error(err)
		}
	}
	return contentMesheryFilterSlice, nil
}

func (h *Handler) formatFilterOutput(rw http.ResponseWriter, content []byte, _ string, res *meshes.EventsResponse, eventBuilder *events.EventBuilder) {
	filters, err := h.writeFilterOutput(rw, content)
	if err != nil {
		return
	}
	names := []string{}
	for _, filter := range filters {
		names = append(names, filter.Name)
		if filter.ID != nil {
			eventBuilder.ActedUpon(*filter.ID)
		}
	}
	res.Details = "filters saved"
	res.Summary = "following filters were saved: " + strings.Join(names, ",")
	if h.EventsBuffer != nil {
		go h.EventsBuffer.Publish(res)
	}
	eventBuilder.WithDescription(fmt.Sprintf("Filter %s saved", strings.Join(names, ",")))
}

// FilterFileHandler handles the requested related to filter files
func (h *Handler) FilterFileHandler(
	rw http.ResponseWriter,
	r *http.Request,
	prefObj *models.Preference,
	user *models.User,
	provider models.Provider,
) {
	// Filter files are just pattern files
	h.PatternFileHandler(rw, r, prefObj, user, provider)
}

// savesExistingLocalFilter reports whether the request saves over a filter
// that the local provider already stores. Only the local persister treats
// an empty filter resource as "keep the stored one", and a caller-chosen ID
// can also name a new filter, so the filter is looked up. Only a not-found
// result means a new filter: any other lookup failure is returned, so it
// cannot fall through to overwriting the stored configuration.
func savesExistingLocalFilter(r *http.Request, provider models.Provider, body *models.MesheryFilterRequestBody) (bool, error) {
	if !body.Save || body.FilterData == nil || body.FilterData.ID == nil ||
		provider.GetProviderType() != models.LocalProviderType {
		return false, nil
	}
	_, err := provider.GetMesheryFilter(r, body.FilterData.ID.String())
	if err == nil {
		return true, nil
	}
	if errors.GetCode(err) == models.ErrResultNotFoundCode || providerStatus(err) == http.StatusNotFound {
		return false, nil
	}
	return false, err
}

// wasmFilterModelName is the model that ships the WASMFilter component.
const wasmFilterModelName = "meshery-core"

// filterAlreadySaved reports whether the provider already holds a filter with
// this id, and reports a lookup failure that is not a plain "no such filter".
// A save that carries no id is always a new filter.
func filterAlreadySaved(r *http.Request, provider models.Provider, id *core.Uuid) (bool, error) {
	if id == nil {
		return false, nil
	}
	_, err := provider.GetMesheryFilter(r, id.String())
	switch {
	case err == nil:
		return true, nil
	case errors.GetCode(err) == models.ErrResultNotFoundCode, providerStatus(err) == http.StatusNotFound:
		return false, nil
	default:
		// Any other failure must not be read as "not saved": the local default
		// would then be written over the stored location, which is the silent
		// overwrite this save path exists to prevent.
		return false, err
	}
}

// generateFilterComponent wraps a filter's configuration in a WASMFilter
// component, which is what a filter save persists as its filterResource.
func (h *Handler) generateFilterComponent(config string) (string, error) {
	if h.registryManager == nil {
		if config == "" {
			return "", nil
		}
		return "", fmt.Errorf("the registry manager is unavailable, so the filter configuration cannot be stored")
	}

	// Look the component up by kind and model. ComponentFilter matches
	// APIVersion against the component's own version
	// (core.meshery.io/v1alpha1) and Version against its model's version, so
	// constraining them to the component schema version never matched and
	// every filter configuration was silently dropped.
	res, _, _, err := h.registryManager.GetEntities(&regv1beta1.ComponentFilter{
		Name:      "WASMFilter",
		ModelName: wasmFilterModelName,
		Trim:      false,
		Limit:     1,
	})

	var filterCompDef *component.ComponentDefinition
	if len(res) > 0 {
		filterCompDef, _ = res[0].(*component.ComponentDefinition)
	}
	if filterCompDef == nil {
		// Without the component there is nowhere to keep a configuration.
		// Report that rather than saving the filter without it.
		if config == "" {
			return "", nil
		}
		if err != nil {
			return "", err
		}
		return "", fmt.Errorf("the registry manager is unavailable, so the filter configuration cannot be stored")
	}

	filterSvc := component.ComponentDefinition{
		ID:          uuid.Must(uuid.NewV4()),
		DisplayName: strings.ToLower(filterCompDef.Component.Kind) + utils.GetRandomAlphabetsOfDigit(5),
		Component: component.Component{
			Kind:    filterCompDef.Component.Kind,
			Version: filterCompDef.Component.Version,
		},
		Model: &model.ModelDefinition{
			Name: filterCompDef.Model.Name,
			Model: model.Model{
				Version: filterCompDef.Model.Model.Version,
			},
		},
		Metadata: component.ComponentDefinition_Metadata{
			IsAnnotation: true,
		},
		Configuration: map[string]interface{}{
			"config": config,
		},
	}
	marshalledFilter, err := json.Marshal(filterSvc)
	if err != nil {
		return string(marshalledFilter), err
	}
	return string(marshalledFilter), nil
}
