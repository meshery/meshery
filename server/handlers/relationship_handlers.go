package handlers

import (
	"encoding/json"
	"net/http"

	"github.com/gorilla/mux"
	"github.com/meshery/meshery/server/helpers"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/models/meshmodel/entity"
	"github.com/meshery/meshkit/models/meshmodel/registry"
	regv1alpha3 "github.com/meshery/meshkit/models/meshmodel/registry/v1alpha3"
	regv1beta1 "github.com/meshery/meshkit/models/meshmodel/registry/v1beta1"
	"github.com/meshery/schemas/models/core"
	"github.com/meshery/schemas/models/v1alpha3/relationship"
	"github.com/meshery/schemas/models/v1beta1/model"
)

func (h *Handler) GetMeshmodelRelationshipByName(rw http.ResponseWriter, r *http.Request) {
	rw.Header().Add("Content-Type", "application/json")
	enc := json.NewEncoder(rw)
	page, offset, limit, search, order, sort, _ := getPaginationParams(r)
	typ := mux.Vars(r)["model"]
	name := mux.Vars(r)["name"]
	var greedy bool
	if search == queryParamTrue {
		greedy = true
	}

	order, sort = sanitizeRegistryOrder(order, sort, relationshipOrderColumns)
	entities, count, _, err := h.registryManager.GetEntities(&regv1alpha3.RelationshipFilter{
		Version:   r.URL.Query().Get("version"),
		Kind:      name,
		ModelName: typ,
		Greedy:    greedy,
		Limit:     limit,
		Offset:    offset,
		OrderOn:   order,
		Sort:      sort,
	})
	if err != nil {
		wrappedErr := ErrGetMeshModels(err)
		h.log.Error(wrappedErr)
		writeMeshkitError(rw, wrappedErr, http.StatusInternalServerError)
		return
	}

	var pgSize int64
	if limit == 0 {
		pgSize = count
	} else {
		pgSize = int64(limit)
	}

	response := models.MeshmodelRelationshipsAPIResponse{
		Page:          page,
		PageSize:      int(pgSize),
		TotalCount:    count,
		Relationships: entities,
	}

	if err := enc.Encode(response); err != nil {
		if isClientDisconnect(err) {
			h.log.Debug(ErrEncodeResponse(err))
		} else {
			h.log.Error(ErrEncodeResponse(err))
		}
	}
}

func (h *Handler) GetAllMeshmodelRelationships(rw http.ResponseWriter, r *http.Request) {
	rw.Header().Add("Content-Type", "application/json")
	enc := json.NewEncoder(rw)
	page, offset, limit, _, order, sort, _ := getPaginationParams(r)
	typ := mux.Vars(r)["model"]

	order, sort = sanitizeRegistryOrder(order, sort, relationshipOrderColumns)
	entities, count, _, err := h.registryManager.GetEntities(&regv1alpha3.RelationshipFilter{
		Id:               r.URL.Query().Get("id"),
		Version:          r.URL.Query().Get("version"),
		ModelName:        typ,
		Limit:            limit,
		Offset:           offset,
		OrderOn:          order,
		Sort:             sort,
		Kind:             r.URL.Query().Get("kind"),
		SubType:          r.URL.Query().Get("subType"),
		RelationshipType: r.URL.Query().Get("type"),
	})
	if err != nil {
		wrappedErr := ErrGetMeshModels(err)
		h.log.Error(wrappedErr)
		writeMeshkitError(rw, wrappedErr, http.StatusInternalServerError)
		return
	}

	var pgSize int64
	if limit == 0 {
		pgSize = count
	} else {
		pgSize = int64(limit)
	}

	response := models.MeshmodelRelationshipsAPIResponse{
		Page:          page,
		PageSize:      int(pgSize),
		TotalCount:    count,
		Relationships: entities,
	}

	if err := enc.Encode(response); err != nil {
		if isClientDisconnect(err) {
			h.log.Debug(ErrEncodeResponse(err))
		} else {
			h.log.Error(ErrEncodeResponse(err))
		}
	}
}

// registeredModelID returns the ID of the registered model that ref names, or
// nil when there is none. The ID in ref is only a hint: when it is not in this
// registry, the model is looked up by name, model version and registrant kind.
func (h *Handler) registeredModelID(ref model.ModelReference) (*core.Uuid, error) {
	var filters []*regv1beta1.ModelFilter
	if ref.ID != (core.Uuid{}) {
		filters = append(filters, &regv1beta1.ModelFilter{Id: ref.ID.String()})
	}
	// ModelFilter ignores empty fields, so a partial reference would match an
	// arbitrary model.
	if ref.Name != "" && ref.Model.Version != "" {
		filters = append(filters, &regv1beta1.ModelFilter{
			Name:       ref.Name,
			Version:    string(ref.Model.Version),
			Registrant: ref.Registrant.Kind,
		})
	}
	for _, filter := range filters {
		// Several hosts can register the same model; the earliest one wins.
		filter.OrderOn = "model_dbs.created_at, model_dbs.id"
		filter.Limit = 1
		filter.Trim = true
		entities, _, _, err := h.registryManager.GetEntities(filter)
		if err != nil {
			return nil, err
		}
		if len(entities) > 0 {
			id := entities[0].GetID()
			return &id, nil
		}
	}
	return nil, nil
}

func (h *Handler) RegisterMeshmodelRelationships(rw http.ResponseWriter, r *http.Request) {
	dec := json.NewDecoder(r.Body)
	var cc registry.MeshModelRegistrantData
	err := dec.Decode(&cc)
	if err != nil {
		writeMeshkitError(rw, ErrRequestBody(err), http.StatusBadRequest)
		return
	}
	var registrationErr error
	switch cc.EntityType {
	case entity.RelationshipDefinition:
		var isModelError bool
		var isRegistranError bool
		var r relationship.RelationshipDefinition
		err = json.Unmarshal(cc.Entity, &r)
		if err != nil {
			writeMeshkitError(rw, ErrRequestBody(err), http.StatusBadRequest)
			return
		}
		// ModelId is not part of the wire format, and relationships are only read
		// back through it, so resolve it from the model reference.
		r.ModelId, err = h.registeredModelID(r.Model)
		if err != nil {
			wrappedErr := ErrGetMeshModels(err)
			h.log.Error(wrappedErr)
			writeMeshkitError(rw, wrappedErr, http.StatusInternalServerError)
			return
		}
		if r.ModelId == nil {
			writeMeshkitError(rw, ErrRelationshipModelNotRegistered(r.Model.Name, string(r.Model.Model.Version)), http.StatusBadRequest)
			return
		}
		isRegistranError, isModelError, registrationErr = h.registryManager.RegisterEntity(cc.Connection, &r)
		helpers.HandleError(registry.RegistrantHostToV1beta1(cc.Connection), &r, registrationErr, isModelError, isRegistranError)
	}
	err = helpers.WriteLogsToFiles()
	if err != nil {
		// WriteLogsToFiles is an internal flush of registry-attempt
		// state — surface a 500 with MeshKit metadata so the JSON
		// envelope carries a code and remediation, not just the raw
		// stdlib message.
		wrappedErr := ErrWriteRegistryLogs(err)
		h.log.Error(wrappedErr)
		writeMeshkitError(rw, wrappedErr, http.StatusInternalServerError)
		return
	}
	if registrationErr != nil {
		wrappedErr := ErrRegisterRelationship(registrationErr)
		h.log.Error(wrappedErr)
		writeMeshkitError(rw, wrappedErr, http.StatusInternalServerError)
	}
}
