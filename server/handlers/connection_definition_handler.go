package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/gofrs/uuid"
	"github.com/gorilla/mux"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/models/meshmodel/entity"
	"github.com/meshery/meshkit/models/meshmodel/registry"
	regv1beta1 "github.com/meshery/meshkit/models/meshmodel/registry/v1beta1"
	connectionv1beta1 "github.com/meshery/schemas/models/v1beta1/connection"
	connectionv1beta3 "github.com/meshery/schemas/models/v1beta3/connection"
)

const maxConnectionDefinitionPayloadSize = 4 << 20 // 4MB

// decodeConnectionDefinition reads and unmarshals a connection definition
// request body bounded by maxConnectionDefinitionPayloadSize, writing HTTP 413
// when the limit is exceeded and HTTP 400 for malformed JSON.
func (h *Handler) decodeConnectionDefinition(rw http.ResponseWriter, r *http.Request) (connectionv1beta3.ConnectionDefinition, bool) {
	obj := "connection definition"
	def := connectionv1beta3.ConnectionDefinition{}

	body, err := io.ReadAll(http.MaxBytesReader(rw, r.Body, maxConnectionDefinitionPayloadSize))
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		errToReport := models.ErrUnmarshal(err, obj)
		status := http.StatusBadRequest
		if errors.As(err, &maxBytesErr) {
			errToReport = ErrRequestBody(err)
			status = http.StatusRequestEntityTooLarge
		}
		if h != nil && h.log != nil {
			h.log.Error(errToReport)
		}
		writeMeshkitError(rw, errToReport, status)
		return def, false
	}

	if err := json.Unmarshal(body, &def); err != nil {
		errToReport := models.ErrUnmarshal(err, obj)
		if h != nil && h.log != nil {
			h.log.Error(errToReport)
		}
		writeMeshkitError(rw, errToReport, http.StatusBadRequest)
		return def, false
	}

	return def, true
}

// connectionDefinitionsFromEntities narrows the polymorphic registry entities
// returned by the registry manager into concrete connection definitions.
func connectionDefinitionsFromEntities(entities []entity.Entity) []*connectionv1beta3.ConnectionDefinition {
	defs := make([]*connectionv1beta3.ConnectionDefinition, 0, len(entities))
	for _, en := range entities {
		if def, ok := en.(*connectionv1beta3.ConnectionDefinition); ok {
			defs = append(defs, def)
		}
	}
	return defs
}

// GetConnectionDefinitions returns a paginated list of connection definitions
// registered in the registry, optionally filtered by model or kind.
//
// swagger:route GET /api/registry/connections GetConnectionDefinitions
// responses:
//
//	200: ConnectionDefinitionPage
func (h *Handler) GetConnectionDefinitions(rw http.ResponseWriter, r *http.Request) {
	rw.Header().Add("Content-Type", "application/json")
	enc := json.NewEncoder(rw)

	page, offset, limit, search, order, sort, _ := getPaginationParams(r)
	order, sort = sanitizeRegistryOrder(order, sort, connectionDefinitionOrderColumns)
	q := r.URL.Query()

	entities, count, _, err := h.registryManager.GetEntities(&regv1beta1.ConnectionFilter{
		Name:      search,
		Greedy:    search != "",
		Kind:      q.Get("kind"),
		Type:      q.Get("type"),
		ModelName: q.Get("model"),
		Version:   q.Get("version"),
		Status:    q.Get("status"),
		OrderOn:   order,
		Sort:      sort,
		Limit:     limit,
		Offset:    offset,
	})
	if err != nil {
		if h != nil && h.log != nil {
			h.log.Error(ErrQueryGet("connection definitions"))
		}
		writeMeshkitError(rw, ErrQueryGet("connection definitions"), http.StatusInternalServerError)
		return
	}

	pgSize := limit
	if limit == 0 {
		pgSize = int(count)
	}

	response := connectionv1beta3.ConnectionDefinitionPage{
		Page:                  page,
		PageSize:              pgSize,
		TotalCount:            int(count),
		ConnectionDefinitions: connectionDefinitionsFromEntities(entities),
	}

	if err := enc.Encode(response); err != nil {
		if h != nil && h.log != nil {
			h.log.Error(models.ErrEncoding(err, "connection definitions"))
		}
		writeMeshkitError(rw, models.ErrEncoding(err, "connection definitions"), http.StatusInternalServerError)
	}
}

// GetConnectionDefinitionByID returns a single connection definition by its ID.
//
// swagger:route GET /api/registry/connections/{connectionDefinitionId} GetConnectionDefinitionByID
// responses:
//
//	200: ConnectionDefinition
func (h *Handler) GetConnectionDefinitionByID(rw http.ResponseWriter, r *http.Request) {
	rw.Header().Add("Content-Type", "application/json")
	connectionDefinitionID := mux.Vars(r)["connectionDefinitionId"]
	parsedID, err := uuid.FromString(connectionDefinitionID)
	if err != nil || parsedID == uuid.Nil {
		var invalidErr error
		if err != nil {
			invalidErr = models.ErrInvalidUUID(fmt.Errorf("invalid connection definition ID %q: %w", connectionDefinitionID, err))
		} else {
			invalidErr = models.ErrInvalidUUID(fmt.Errorf("invalid connection definition ID %q: must not be the nil UUID", connectionDefinitionID))
		}
		if h != nil && h.log != nil {
			h.log.Error(invalidErr)
		}
		writeMeshkitError(rw, invalidErr, http.StatusBadRequest)
		return
	}

	entities, _, _, err := h.registryManager.GetEntities(&regv1beta1.ConnectionFilter{
		Id:    connectionDefinitionID,
		Limit: 1,
	})
	if err != nil {
		if h != nil && h.log != nil {
			h.log.Error(ErrQueryGet("connection definition"))
		}
		writeMeshkitError(rw, ErrQueryGet("connection definition"), http.StatusInternalServerError)
		return
	}
	defs := connectionDefinitionsFromEntities(entities)
	if len(defs) == 0 {
		writeJSONError(rw, fmt.Sprintf("connection definition with id %s not found", connectionDefinitionID), http.StatusNotFound)
		return
	}

	if err := json.NewEncoder(rw).Encode(defs[0]); err != nil {
		if h != nil && h.log != nil {
			h.log.Error(models.ErrEncoding(err, "connection definition"))
		}
		writeMeshkitError(rw, models.ErrEncoding(err, "connection definition"), http.StatusInternalServerError)
	}
}

// RegisterConnectionDefinition registers a new connection definition into the
// registry under the model (and registrant) carried in the request body.
//
// swagger:route POST /api/registry/connections RegisterConnectionDefinition
// responses:
//
//	201: ConnectionDefinition
func (h *Handler) RegisterConnectionDefinition(rw http.ResponseWriter, r *http.Request, _ *models.Preference, _ *models.User, _ models.Provider) {
	obj := "connection definition"

	def, ok := h.decodeConnectionDefinition(rw, r)
	if !ok {
		return
	}

	if def.ModelReference == nil {
		err := ErrFailToSave(fmt.Errorf("a modelReference (with registrant) is required to register a connection definition"), obj)
		if h != nil && h.log != nil {
			h.log.Error(err)
		}
		writeMeshkitError(rw, err, http.StatusBadRequest)
		return
	}

	registrant := connectionv1beta1.Connection{Kind: def.ModelReference.Registrant.Kind}
	if _, _, err := h.registryManager.RegisterEntity(registry.RegistrantHostToV1beta3(registrant), &def); err != nil {
		_err := ErrFailToSave(err, obj)
		if h != nil && h.log != nil {
			h.log.Error(_err)
		}
		writeMeshkitError(rw, _err, http.StatusInternalServerError)
		return
	}

	rw.Header().Add("Content-Type", "application/json")
	rw.WriteHeader(http.StatusCreated)
	if err := json.NewEncoder(rw).Encode(def); err != nil {
		if h != nil && h.log != nil {
			h.log.Error(models.ErrEncoding(err, obj))
		}
	}
}

// UpdateConnectionDefinition updates an existing connection definition.
//
// swagger:route PUT /api/registry/connections/{connectionDefinitionId} UpdateConnectionDefinition
// responses:
//
//	200: ConnectionDefinition
func (h *Handler) UpdateConnectionDefinition(rw http.ResponseWriter, r *http.Request, _ *models.Preference, _ *models.User, _ models.Provider) {
	obj := "connection definition"
	connectionDefinitionID := mux.Vars(r)["connectionDefinitionId"]
	id, err := uuid.FromString(connectionDefinitionID)
	if err != nil || id == uuid.Nil {
		var invalidErr error
		if err != nil {
			invalidErr = models.ErrInvalidUUID(fmt.Errorf("invalid connection definition ID %q: %w", connectionDefinitionID, err))
		} else {
			invalidErr = models.ErrInvalidUUID(fmt.Errorf("invalid connection definition ID %q: must not be the nil UUID", connectionDefinitionID))
		}
		if h != nil && h.log != nil {
			h.log.Error(invalidErr)
		}
		writeMeshkitError(rw, invalidErr, http.StatusBadRequest)
		return
	}

	def, ok := h.decodeConnectionDefinition(rw, r)
	if !ok {
		return
	}
	def.ID = id

	var existing connectionv1beta3.ConnectionDefinition
	if err := h.dbHandler.First(&existing, "id = ?", id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			writeJSONError(rw, fmt.Sprintf("connection definition with id %s not found", id), http.StatusNotFound)
			return
		}
		_err := ErrQueryGet(obj)
		if h != nil && h.log != nil {
			h.log.Error(_err)
		}
		writeMeshkitError(rw, _err, http.StatusInternalServerError)
		return
	}
	def.CreatedAt = existing.CreatedAt

	// Persist only the connection definition row; associations (e.g. model) are
	// managed through registration, not this update.
	result := h.dbHandler.Model(&connectionv1beta3.ConnectionDefinition{}).Where("id = ?", id).
		Select("*").Omit(clause.Associations, "created_at").Updates(&def)
	if result.Error != nil {
		_err := ErrFailToSave(result.Error, obj)
		if h != nil && h.log != nil {
			h.log.Error(_err)
		}
		writeMeshkitError(rw, _err, http.StatusInternalServerError)
		return
	}
	if result.RowsAffected == 0 {
		writeJSONError(rw, fmt.Sprintf("connection definition with id %s not found", id), http.StatusNotFound)
		return
	}

	rw.Header().Add("Content-Type", "application/json")
	if err := json.NewEncoder(rw).Encode(def); err != nil {
		if h != nil && h.log != nil {
			h.log.Error(models.ErrEncoding(err, obj))
		}
	}
}

// DeleteConnectionDefinition removes a connection definition and its registry
// entry. Mirrors the registry-cleanup approach used by DeleteModel.
//
// swagger:route DELETE /api/registry/connections/{connectionDefinitionId} DeleteConnectionDefinition
// responses:
//
//	204:
//	400:
//	404:
//	500:
func (h *Handler) DeleteConnectionDefinition(rw http.ResponseWriter, r *http.Request, _ *models.Preference, _ *models.User, _ models.Provider) {
	connectionDefinitionID := mux.Vars(r)["connectionDefinitionId"]
	id, err := uuid.FromString(connectionDefinitionID)
	if err != nil || id == uuid.Nil {
		var invalidErr error
		if err != nil {
			invalidErr = models.ErrInvalidUUID(fmt.Errorf("invalid connection definition ID %q: %w", connectionDefinitionID, err))
		} else {
			invalidErr = models.ErrInvalidUUID(fmt.Errorf("invalid connection definition ID %q: must not be the nil UUID", connectionDefinitionID))
		}
		if h != nil && h.log != nil {
			h.log.Error(invalidErr)
		}
		writeMeshkitError(rw, invalidErr, http.StatusBadRequest)
		return
	}

	err = h.dbHandler.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("entity = ? AND type = ?", id, entity.ConnectionDefinition).
			Delete(&registry.Registry{}).Error; err != nil {
			return err
		}
		res := tx.Delete(&connectionv1beta3.ConnectionDefinition{}, "id = ?", id)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return gorm.ErrRecordNotFound
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			writeJSONError(rw, fmt.Sprintf("connection definition with id %s not found", id), http.StatusNotFound)
			return
		}
		_err := ErrFailToDelete(err, "connection definition")
		if h != nil && h.log != nil {
			h.log.Error(_err)
		}
		writeMeshkitError(rw, _err, http.StatusInternalServerError)
		return
	}

	rw.WriteHeader(http.StatusNoContent)
}
